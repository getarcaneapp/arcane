package cmdutil

import (
	"errors"
	"fmt"
	"os"

	"github.com/ofkm/cli"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/internal/prompt"
	"getarcane.dev/cli/v3/internal/runtime"
)

type (
	ConfirmOptions struct {
		Label string
		Force bool
	}
)

func ClientFromCommand(cmd *cli.Context) (*client.Client, error) {
	if cmd == nil {
		return nil, errors.New("nil command")
	}
	if app, ok := runtime.From(cmd.Ctx); ok {
		return app.Client()
	}
	return client.NewFromConfig(cmd.Ctx)
}

func UnauthClientFromCommand(cmd *cli.Context) (*client.Client, error) {
	if cmd == nil {
		return nil, errors.New("nil command")
	}
	if app, ok := runtime.From(cmd.Ctx); ok {
		return app.UnauthClient()
	}
	return client.NewFromConfigUnauthenticated(cmd.Ctx)
}

// Runtime JSON mode includes --output json, even when --json is explicitly false.
func JSONOutputEnabled(cmd *cli.Context) bool {
	if cmd == nil {
		return false
	}
	if cmd.Flag[bool]("json") {
		return true
	}
	if app, ok := runtime.From(cmd.Ctx); ok {
		return app.IsJSON()
	}
	return false
}

func AssumeYes(cmd *cli.Context) bool {
	if cmd == nil {
		return false
	}
	app, ok := runtime.From(cmd.Ctx)
	return cmd.Flag[bool]("yes") || ok && app.AssumeYes
}

func AllowPrompt(cmd *cli.Context) bool {
	return !JSONOutputEnabled(cmd) && prompt.IsInteractive()
}

func ConfirmOrCancel(cmd *cli.Context, opts ConfirmOptions) (bool, error) {
	app, _ := runtime.From(cmd.Ctx)
	if opts.Force || AssumeYes(cmd) || app != nil && app.AllConfirmed {
		return true, nil
	}
	if JSONOutputEnabled(cmd) {
		return false, fmt.Errorf("confirmation required: re-run with --yes (%s)", opts.Label)
	}
	confirmed, err := output.Confirm(cmd.Ctx, os.Stdin, output.Stderr(), opts.Label)
	if err == nil && !confirmed {
		_, _ = fmt.Fprintln(output.Stderr(), "Cancelled")
	}
	return confirmed, err
}
