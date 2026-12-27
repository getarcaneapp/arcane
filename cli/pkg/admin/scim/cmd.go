package scim

import (
	"cmp"
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func Command() *cobra.Command {
	command := &cobra.Command{
		Use:   "scim",
		Short: "Let an identity provider manage users over SCIM",
		Long:  "Let an identity provider create, change and disable Arcane users and groups over SCIM 2.0. It needs the base URL and a token.",
	}
	command.AddCommand(newStatusCmd(), newRotateCmd(), newRevokeCmd())
	return command
}

func newStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "status",
		Aliases:      []string{"get"},
		Short:        "Show the SCIM base URL and token status",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ScimConfig]{
				Method:         http.MethodGet,
				Path:           clitypes.ScimConfig(),
				FailureMessage: "failed to get the SCIM configuration",
				Render: func(data types.ScimConfig) error {
					output.Header("SCIM")
					output.KeyValue("Base URL", data.BaseURL)
					if data.Token == nil {
						output.KeyValue("Token", "None")
						output.Info("Create one with `arcane-cli admin scim rotate`")
						return nil
					}
					output.KeyValue("Token", data.Token.KeyPrefix+"...")
					output.KeyValue("Created", data.Token.CreatedAt)
					output.KeyValue("Last used", cmp.Or(output.Time(kit.FromPtr(data.Token.LastUsedAt)), "Never"))
					return nil
				},
			})
		},
	}
}

func newRotateCmd() *cobra.Command {
	var force bool
	command := &cobra.Command{
		Use:          "rotate",
		Aliases:      []string{"generate"},
		Short:        "Create the SCIM token, or replace it",
		Long:         "Create the SCIM token, or replace it. The new token is shown once. The old token stops working immediately, so your identity provider stops syncing until you give it the new one.",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			current, err := c.GetJSON[types.ScimConfig](cmd.Context(), clitypes.ScimConfig())
			if err != nil {
				return fmt.Errorf("failed to get the SCIM configuration: %w", err)
			}
			if current.Data.Token != nil {
				confirmed, confirmErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
					Label: "Replace the SCIM token? The current token stops working. Your identity provider stops syncing users until you give it the new one.",
					Force: force,
				})
				if confirmErr != nil || !confirmed {
					return confirmErr
				}
			}
			return cmdutil.SessionError(cmd, cmdutil.Run(cmd, c, cmdutil.Spec[types.ApiKeyCreatedDto]{
				Method:         http.MethodPost,
				Path:           clitypes.ScimToken(),
				FailureMessage: "failed to create the SCIM token",
				Render: func(data types.ApiKeyCreatedDto) error {
					output.Success("SCIM token created")
					output.Warning("Copy the token now. It will not be shown again.")
					output.KeyValue("Token", data.Key)
					output.KeyValue("Base URL", current.Data.BaseURL)
					return nil
				},
			}))
		},
	}
	command.Flags().BoolVarP(&force, "force", "f", false, "Replace the token without confirmation")
	return command
}

func newRevokeCmd() *cobra.Command {
	var force bool
	command := &cobra.Command{
		Use:          "revoke",
		Short:        "Delete the SCIM token",
		Long:         "Delete the SCIM token. Your identity provider can no longer create, change or disable users until you create a new token. Existing users and groups stay.",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          force,
				Prompt:         "Revoke the SCIM token? Your identity provider can no longer create, change or disable users until you create a new token.",
				Path:           clitypes.ScimToken(),
				FailureMessage: "failed to revoke the SCIM token",
				SuccessMessage: "SCIM token revoked. Existing users and groups stay.",
			})
		},
	}
	command.Flags().BoolVarP(&force, "force", "f", false, "Revoke the token without confirmation")
	return command
}
