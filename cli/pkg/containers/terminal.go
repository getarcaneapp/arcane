package containers

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/coder/websocket"
	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
)

type (
	terminalSpec struct {
		query    url.Values
		path     string
		name     string
		endInput bool
		raw      bool
	}

	terminalResize struct {
		Type string `json:"type"`
		Cols int    `json:"cols"`
		Rows int    `json:"rows"`
	}

	terminalLine struct {
		Output string `json:"output"`
	}
)

const (
	detachKey        = 0x1d
	endInputKeys     = "\x15\x04"
	endInputInterval = 500 * time.Millisecond
)

func newExecCmd() *cobra.Command {
	var opts struct {
		shell string
		user  string
	}
	command := &cobra.Command{
		Use:   "exec <container-id|name>",
		Short: "Open a shell in a container",
		Long: "Open a shell in a running container. Press Ctrl+] to leave a shell that does not respond.\n\n" +
			"Piped input is typed into the shell, which then exits. The server does not report the shell's exit status.",
		Example:      "  arcane-cli containers exec web\n  echo 'ls -la /' | arcane-cli containers exec web",
		SilenceUsage: true,
		Args: func(_ *cobra.Command, args []string) error {
			switch len(args) {
			case 0:
				return errors.New("a container ID or name is required")
			case 1:
				return nil
			default:
				return fmt.Errorf("exec opens a shell and takes no command; pipe the command instead: echo %q | arcane-cli containers exec %s", strings.Join(args[1:], " "), args[0])
			}
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			resolved, _, err := ContainerRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}
			raw := interactiveTerminal(cmd)
			query := url.Values{
				"shell": {cmp.Or(opts.shell, kit.Ternary(raw, "auto", "/bin/sh"))},
				"user":  {opts.user},
			}
			if width, height, sizeErr := term.GetSize(os.Stdout.Fd()); raw && sizeErr == nil {
				query.Set("cols", strconv.Itoa(width))
				query.Set("rows", strconv.Itoa(height))
			}
			return runTerminal(cmd, c, terminalSpec{
				path:     clitypes.ContainerExecStream(c.EnvID(), resolved.ID),
				query:    query,
				raw:      raw,
				endInput: true,
			})
		},
	}
	command.Flags().StringVar(&opts.shell, "shell", "", "Shell to start (default bash when the container has it, otherwise sh; piped input uses sh)")
	command.Flags().StringVarP(&opts.user, "user", "u", "", "User to run the shell as (name, UID, or UID:GID)")
	return command
}

func newAttachCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "attach <container-id|name>",
		Short: "Attach to a container's main process",
		Long: "Show the output of a container's main process and send it input when the container accepts any.\n\n" +
			"Press Ctrl+] to detach from a container that has a terminal, or Ctrl+C from one that has not. The container keeps running.",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			resolved, err := ContainerRef.Fetch(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}
			raw := resolved.Config.Tty && interactiveTerminal(cmd)
			return runTerminal(cmd, c, terminalSpec{
				path: clitypes.ContainerAttachStream(c.EnvID(), resolved.ID),
				raw:  raw,
				name: containerDisplayName(resolved),
			})
		},
	}
}

func interactiveTerminal(cmd *cobra.Command) bool {
	return !cmdutil.JSONOutputEnabled(cmd) && output.IsTerminal(cmd.InOrStdin()) && output.IsTerminal(output.Stdout())
}

func runTerminal(cmd *cobra.Command, c *client.Client, spec terminalSpec) error {
	ctx, cancel := context.WithCancel(cmd.Context())
	defer cancel()
	conn, err := c.DialWebSocket(ctx, spec.path, spec.query)
	if err != nil {
		return fmt.Errorf("failed to open terminal: %w", err)
	}
	defer func() { _ = conn.CloseNow() }()
	if spec.name != "" && output.IsTerminal(cmd.InOrStdin()) {
		_, _ = fmt.Fprintf(output.Stderr(), "Attached to %s. Press %s to detach.\n", spec.name, kit.Ternary(spec.raw, "Ctrl+]", "Ctrl+C"))
	}

	out := output.Stdout()
	if spec.raw {
		out = os.Stdout
		state, rawErr := term.MakeRaw(os.Stdin.Fd())
		if rawErr != nil {
			return fmt.Errorf("failed to prepare the terminal: %w", rawErr)
		}
		defer func() { _ = term.Restore(os.Stdin.Fd(), state) }()
		go syncTerminalSize(ctx, conn)
	}
	inputDone := make(chan struct{})
	go func() {
		defer close(inputDone)
		_, _ = output.ReadWithContext(ctx, cmd.InOrStdin(), func(input io.Reader) (struct{}, error) {
			return struct{}{}, sendInput(ctx, cancel, conn, input, spec)
		})
	}()

	jsonMode := cmdutil.JSONOutputEnabled(cmd)
	var pending []byte
	var failure string
	streamErr := cmdutil.ReadStream(ctx, conn, func(kind websocket.MessageType, data []byte) error {
		if kind == websocket.MessageText {
			failure = strings.TrimSpace(string(data))
			return nil
		}
		if !jsonMode {
			_, writeErr := out.Write(data)
			return writeErr
		}
		pending = append(pending, data...)
		for {
			line, rest, found := bytes.Cut(pending, []byte("\n"))
			if !found {
				return nil
			}
			if printErr := cmdutil.PrintJSONLine(terminalLine{Output: strings.TrimSuffix(string(line), "\r")}); printErr != nil {
				return printErr
			}
			pending = rest
		}
	})
	cancel()
	<-inputDone
	if len(pending) > 0 {
		streamErr = errors.Join(streamErr, cmdutil.PrintJSONLine(terminalLine{Output: string(pending)}))
	}
	if failure != "" {
		return errors.New(failure)
	}
	if streamErr == nil && spec.name != "" && output.IsTerminal(cmd.InOrStdin()) {
		_, _ = fmt.Fprint(output.Stderr(), "\r\nDetached from "+spec.name+"\r\n")
	}
	return streamErr
}

func sendInput(ctx context.Context, detach func(), conn *websocket.Conn, input io.Reader, spec terminalSpec) error {
	buffer := make([]byte, 4096)
	unfinishedLine := false
	for {
		n, readErr := input.Read(buffer)
		data := buffer[:n]
		detachAt := -1
		if spec.raw {
			detachAt = bytes.IndexByte(data, detachKey)
		}
		if detachAt >= 0 {
			data = data[:detachAt]
		}
		if len(data) > 0 {
			unfinishedLine = data[len(data)-1] != '\n'
		}
		ending := errors.Is(readErr, io.EOF) && spec.endInput
		if ending && unfinishedLine {
			data = append(data, '\n')
		}
		if len(data) > 0 {
			if writeErr := conn.Write(ctx, websocket.MessageBinary, data); writeErr != nil {
				return writeErr
			}
		}
		if detachAt >= 0 {
			detach()
			return nil
		}
		if ending {
			return endShell(ctx, conn)
		}
		if readErr != nil {
			return readErr
		}
	}
}

func endShell(ctx context.Context, conn *websocket.Conn) error {
	ticker := time.NewTicker(endInputInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
		if err := conn.Write(ctx, websocket.MessageBinary, []byte(endInputKeys)); err != nil {
			return err
		}
	}
}

func syncTerminalSize(ctx context.Context, conn *websocket.Conn) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	var sent terminalResize
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		width, height, err := term.GetSize(os.Stdout.Fd())
		size := terminalResize{
			Type: "resize",
			Cols: width,
			Rows: height,
		}
		if err != nil || size == sent {
			continue
		}
		body, err := json.Marshal(size)
		if err != nil || conn.Write(ctx, websocket.MessageText, body) != nil {
			return
		}
		sent = size
	}
}
