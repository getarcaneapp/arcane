package cmdutil

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/config"
	"getarcane.dev/cli/v3/internal/output"
)

func ReadSecret(cmd *cobra.Command, path, label, flagName string) (string, error) {
	var value string
	if path == "" || path == "-" && output.IsTerminal(cmd.InOrStdin()) {
		typed, err := output.Secret(cmd.Context(), cmd.InOrStdin(), cmd.ErrOrStderr(), label, flagName)
		if err != nil {
			return "", fmt.Errorf("failed to read the %s: %w", strings.ToLower(label), err)
		}
		value = typed
	} else {
		data, err := ReadInput(cmd, path, "the "+strings.ToLower(label))
		if err != nil {
			return "", err
		}
		value = strings.TrimRight(string(data), "\r\n")
	}
	if value == "" {
		return "", fmt.Errorf("the %s is empty", strings.ToLower(label))
	}
	return value, nil
}

func ReadNewPassword(cmd *cobra.Command, path, flagName string) (string, error) {
	password, err := ReadSecret(cmd, path, "New password", flagName)
	if err != nil || path != "" || !output.IsTerminal(cmd.InOrStdin()) {
		return password, err
	}
	repeated, err := ReadSecret(cmd, "", "Repeat new password", flagName)
	if err != nil {
		return "", err
	}
	if repeated != password {
		return "", errors.New("the passwords do not match")
	}
	return password, nil
}

func SessionError(cmd *cobra.Command, err error) error {
	statusErr, ok := errors.AsType[*client.StatusError](err)
	if !ok {
		return err
	}
	cfg, loadErr := config.Load(cmd.Context())
	rejectedKey := loadErr == nil && cfg.APIKey != "" && statusErr.StatusCode == http.StatusUnauthorized
	if !rejectedKey && !strings.Contains(statusErr.Body, "interactive session") {
		return err
	}
	return errors.New("an API key or CI token cannot do this; sign in as a user with `arcane-cli auth login --username <name>` first (this replaces the API key in your config)")
}
