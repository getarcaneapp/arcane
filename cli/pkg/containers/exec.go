package containers

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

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

type execOutput struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode int    `json:"exitCode"`
}

func newExecCmd() *cobra.Command {
	var opts struct {
		shell string
		user  string
	}
	command := &cobra.Command{
		Use:   "exec <container-id|name> [command] [args...]",
		Short: "Run a command or open a shell in a container",
		Long: "Run a command in a running container and exit with its exit code. Without a command, open a shell.\n\n" +
			"Put flags before the container; everything after it belongs to the command. Piped input reaches the command. " +
			"In a terminal, press Ctrl+] to leave a command that does not respond.",
		Example: "  arcane-cli containers exec web ls -la /app\n" +
			"  arcane-cli containers exec web -- sh -c 'exit 3'\n" +
			"  arcane-cli containers exec --user postgres db psql < dump.sql\n" +
			"  arcane-cli containers exec web",
		SilenceUsage: true,
		Args: func(cmd *cobra.Command, args []string) error {
			switch {
			case len(args) == 0:
				return errors.New("a container ID or name is required")
			case len(args) > 1 && args[1] != "--" && strings.HasPrefix(args[1], "-"):
				return fmt.Errorf("put %s before the container; everything after the container is the command to run", args[1])
			case len(args) > 1 && cmd.Flags().Changed("shell"):
				return errors.New("--shell opens a shell and cannot be combined with a command")
			}
			return nil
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
			arguments := args[1:]
			if len(arguments) > 0 && arguments[0] == "--" {
				arguments = arguments[1:]
			}
			request := types.ContainerExecRequest{
				User:    opts.user,
				Command: arguments,
				TTY:     interactiveTerminal(cmd) && (len(arguments) == 0 || output.IsTerminal(output.Stderr())),
			}
			if len(arguments) == 0 {
				request.Shell = cmp.Or(opts.shell, kit.Ternary(request.TTY, "auto", "/bin/sh"))
			}
			if width, height, sizeErr := term.GetSize(os.Stdout.Fd()); request.TTY && sizeErr == nil {
				request.Cols, request.Rows = uint(max(width, 0)), uint(max(height, 0))
			}
			return runExec(cmd, c, resolved.ID, request)
		},
	}
	command.Flags().SetInterspersed(false)
	command.Flags().StringVar(&opts.shell, "shell", "", "Shell to start (default bash when the container has it, otherwise sh; piped input uses sh)")
	command.Flags().StringVarP(&opts.user, "user", "u", "", "User to run as (name, UID, or UID:GID)")
	return command
}

func runExec(cmd *cobra.Command, c *client.Client, containerID string, request types.ContainerExecRequest) error {
	ctx, cancel := context.WithCancel(cmd.Context())
	defer cancel()
	body, err := json.Marshal(request)
	if err != nil {
		return fmt.Errorf("failed to encode the command: %w", err)
	}
	conn, err := c.DialWebSocket(ctx, clitypes.ContainerExecStream(c.EnvID(), containerID), nil)
	if statusErr, ok := errors.AsType[*client.StatusError](err); ok && statusErr.StatusCode == http.StatusNotFound {
		return errors.New("this Arcane server is too old to run commands in containers; update the server")
	}
	if err != nil {
		return fmt.Errorf("failed to run the command: %w", err)
	}
	defer func() { _ = conn.CloseNow() }()
	if writeErr := conn.Write(ctx, websocket.MessageText, body); writeErr != nil {
		return fmt.Errorf("failed to send the command: %w", writeErr)
	}

	stdout, stderr := output.Stdout(), output.Stderr()
	var captured struct{ stdout, stderr bytes.Buffer }
	if cmdutil.JSONOutputEnabled(cmd) {
		stdout, stderr = &captured.stdout, &captured.stderr
	}
	if request.TTY {
		stdout = os.Stdout
		state, rawErr := term.MakeRaw(os.Stdin.Fd())
		if rawErr != nil {
			return fmt.Errorf("failed to prepare the terminal: %w", rawErr)
		}
		defer func() { _ = term.Restore(os.Stdin.Fd(), state) }()
		go syncTerminalSize(ctx, conn)
	}

	window := make(chan struct{}, types.ContainerExecWindow)
	inputDone := make(chan struct{})
	go func() {
		defer close(inputDone)
		_, _ = output.ReadWithContext(ctx, cmd.InOrStdin(), func(input io.Reader) (struct{}, error) {
			inputErr := sendInput(input, request.TTY, cancel, func(data []byte) error {
				select {
				case window <- struct{}{}:
					return conn.Write(ctx, websocket.MessageBinary, data)
				case <-ctx.Done():
					return ctx.Err()
				}
			})
			if errors.Is(inputErr, io.EOF) {
				return struct{}{}, writeExecControl(ctx, conn, types.ContainerExecTypeEOF)
			}
			return struct{}{}, inputErr
		})
	}()

	frames := make(chan []byte, types.ContainerExecWindow)
	outputDone := make(chan error, 1)
	go func() {
		var outputErr error
		for frame := range frames {
			if outputErr == nil {
				_, outputErr = kit.Ternary(frame[0] == types.ContainerExecStderr, stderr, stdout).Write(frame[1:])
			}
			if outputErr != nil {
				cancel()
				continue
			}
			_ = writeExecControl(ctx, conn, types.ContainerExecTypeAck)
		}
		outputDone <- outputErr
	}()

	var result *types.ContainerExecResult
	streamErr := cmdutil.ReadStream(ctx, conn, func(kind websocket.MessageType, data []byte) error {
		if kind == websocket.MessageBinary {
			if len(data) > 1 {
				frames <- data
			}
			return nil
		}
		var message types.ContainerExecResult
		if decodeErr := json.Unmarshal(data, &message); decodeErr != nil {
			return fmt.Errorf("failed to read the server's message: %w", decodeErr)
		}
		switch message.Type {
		case types.ContainerExecTypeAck:
			select {
			case <-window:
			default:
			}
		case types.ContainerExecTypeExit:
			result = &message
		}
		return nil
	})
	close(frames)
	outputErr := <-outputDone
	detached := ctx.Err() != nil
	cancel()
	<-inputDone

	switch {
	case outputErr != nil:
		return fmt.Errorf("failed to write the command's output: %w", outputErr)
	case cmd.Context().Err() != nil:
		return &cmdutil.ExitError{
			Code: 130,
			Err:  cmd.Context().Err(),
		}
	case result == nil && detached:
		return nil
	case result == nil:
		return cmp.Or(streamErr, errors.New("the connection closed before the command finished"))
	case result.Error != "":
		return &cmdutil.ExitError{
			Code: result.ExitCode,
			Err:  errors.New(result.Error),
		}
	}
	if cmdutil.JSONOutputEnabled(cmd) {
		if printErr := cmdutil.PrintJSON(execOutput{
			Stdout:   strings.ToValidUTF8(captured.stdout.String(), "\uFFFD"),
			Stderr:   strings.ToValidUTF8(captured.stderr.String(), "\uFFFD"),
			ExitCode: result.ExitCode,
		}); printErr != nil {
			return printErr
		}
	}
	if result.ExitCode != 0 {
		return &cmdutil.ExitError{Code: result.ExitCode}
	}
	return nil
}

func writeExecControl(ctx context.Context, conn *websocket.Conn, kind string) error {
	body, err := json.Marshal(types.ContainerExecControl{Type: kind})
	if err != nil {
		return err
	}
	return conn.Write(ctx, websocket.MessageText, body)
}
