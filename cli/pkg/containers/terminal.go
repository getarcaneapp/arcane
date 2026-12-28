package containers

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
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
	"getarcane.dev/types/v3"
)

type (
	terminalSpec struct {
		path string
		name string
		raw  bool
	}

	terminalLine struct {
		Output string `json:"output"`
	}
)

const detachKey = 0x1d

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
	conn, err := c.DialWebSocket(ctx, spec.path, nil)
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
			return struct{}{}, sendInput(input, spec.raw, cancel, func(data []byte) error {
				return conn.Write(ctx, websocket.MessageBinary, data)
			})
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

func sendInput(input io.Reader, raw bool, detach func(), send func([]byte) error) error {
	buffer := make([]byte, 32<<10)
	for {
		n, readErr := input.Read(buffer)
		data := buffer[:n]
		detachAt := -1
		if raw {
			detachAt = bytes.IndexByte(data, detachKey)
		}
		if detachAt >= 0 {
			data = data[:detachAt]
		}
		if len(data) > 0 {
			if sendErr := send(data); sendErr != nil {
				return sendErr
			}
		}
		if detachAt >= 0 {
			detach()
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

func syncTerminalSize(ctx context.Context, conn *websocket.Conn) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	var sent types.ContainerExecControl
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		width, height, err := term.GetSize(os.Stdout.Fd())
		size := types.ContainerExecControl{
			Type: types.ContainerExecTypeResize,
			Cols: uint(max(width, 0)),
			Rows: uint(max(height, 0)),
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
