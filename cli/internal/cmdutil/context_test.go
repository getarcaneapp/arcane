package cmdutil

import (
	"bytes"
	"context"
	"io"
	"os"
	"testing"

	"github.com/creack/pty"
	"github.com/go-openapi/testify/v2/require"
	"github.com/ofkm/cli"

	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/internal/runtime"
)

// setStdin points os.Stdin at answer, through a terminal when requested, and returns a reader of the unread input.
func setStdin(t *testing.T, answer string, terminal bool) func() string {
	t.Helper()
	stdin := os.Stdin
	t.Cleanup(func() { os.Stdin = stdin })
	if terminal {
		master, tty, openErr := pty.Open()
		require.NoError(t, openErr)
		t.Cleanup(func() { _ = master.Close(); _ = tty.Close() })
		t.Setenv("TERM", "xterm")
		_, writeErr := master.WriteString(answer)
		require.NoError(t, writeErr)
		os.Stdin = tty
		return func() string { return "" }
	}
	reader, writer, pipeErr := os.Pipe()
	require.NoError(t, pipeErr)
	_, writeErr := writer.WriteString(answer)
	require.NoError(t, writeErr)
	require.NoError(t, writer.Close())
	t.Cleanup(func() { _ = reader.Close() })
	os.Stdin = reader
	return func() string {
		rest, _ := io.ReadAll(reader)
		return string(rest)
	}
}

func TestConfirmOrCancel(t *testing.T) {
	for _, tt := range []struct {
		name       string
		answer     string
		wantErr    string
		force      bool
		yes        bool
		json       bool
		terminal   bool
		all        bool
		runtimeYes bool
		confirmed  bool
	}{
		{name: "force", force: true, json: true, confirmed: true},
		{name: "global yes", yes: true, confirmed: true},
		{name: "global yes in JSON", yes: true, json: true, confirmed: true},
		{name: "runtime yes", runtimeYes: true, confirmed: true},
		{name: "all agents consent", all: true, confirmed: true},
		{name: "JSON refuses prompt", json: true, wantErr: "confirmation required: re-run with --yes"},
		{name: "piped yes is not consent", answer: "yes\n", wantErr: "confirmation required: re-run with --yes"},
		{name: "terminal yes", terminal: true, answer: "yes\n", confirmed: true},
		{name: "terminal no", terminal: true, answer: "no\n"},
		{name: "terminal blank", terminal: true, answer: "\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			unread := setStdin(t, tt.answer, tt.terminal)
			oldOut, oldErr := output.Stdout(), output.Stderr()
			output.Configure(&stdout, &stderr, tt.json, true, "Delete record")
			defer output.Configure(oldOut, oldErr, false, true, "Loading")
			cmd := &cli.Context{
				Ctx: context.WithValue(t.Context(), runtime.AppContextKey, &runtime.AppContext{
					Options: runtime.Options{AssumeYes: tt.runtimeYes}, AllConfirmed: tt.all,
				}),
				Command: &cli.Command{Name: "delete"},
				Flags:   cli.NewFlagSet(cli.Flag[bool]{Name: "json", Default: tt.json}, cli.Flag[bool]{Name: "yes", Default: tt.yes}),
			}
			confirmed, confirmErr := ConfirmOrCancel(cmd, ConfirmOptions{Label: "Delete record?", Force: tt.force})
			require.Equal(t, tt.confirmed, confirmed)
			if tt.wantErr != "" {
				require.ErrorContains(t, confirmErr, tt.wantErr)
			} else {
				require.NoError(t, confirmErr)
			}
			require.Empty(t, stdout.String())
			if !tt.terminal {
				require.Equal(t, tt.answer, unread(), "confirmation must not read noninteractive input")
				require.Empty(t, stderr.String())
			}
			if tt.terminal && !tt.confirmed {
				require.Contains(t, stderr.String(), "Cancelled\n")
			}
		})
	}
}
