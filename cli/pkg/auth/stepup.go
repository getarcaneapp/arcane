package auth

import (
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type stepUpSpec[T any] struct {
	Body           any
	Render         func(T) error
	Method         string
	Path           string
	PasswordFile   string
	FailureMessage string
}

const (
	passwordFileUsage = "Read your password from this file, or - for stdin (default: hidden prompt, or one line of stdin)"
	stepUpNote        = "Arcane asks for your password again. Accounts without a password must use the web UI."
)

func runWithStepUp[T any](cmd *cobra.Command, c *client.Client, spec stepUpSpec[T]) error {
	password, err := cmdutil.ReadSecret(cmd, spec.PasswordFile, "Current password", "password-file")
	if err != nil {
		return err
	}
	grant, err := c.DoJSON[types.ApiResponse[types.StepUpGrant]](cmd.Context(), http.MethodPost, clitypes.AuthMePasswordStepUp(), map[string]string{"password": password})
	if err != nil {
		return fmt.Errorf("failed to confirm your password: %w", cmdutil.SessionError(cmd, err))
	}
	result, err := c.DoJSON[types.ApiResponse[T]](cmd.Context(), spec.Method, spec.Path, spec.Body, http.Header{"X-Step-Up-Token": {grant.Data.Token}})
	if err != nil {
		return fmt.Errorf("%s: %w", spec.FailureMessage, err)
	}
	if cmdutil.JSONOutputEnabled(cmd) {
		return cmdutil.PrintJSON(result.Data)
	}
	return spec.Render(result.Data)
}
