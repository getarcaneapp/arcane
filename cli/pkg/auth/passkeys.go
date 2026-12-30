package auth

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

var passkeyResource = cmdutil.NamedResource[types.PasskeySummary]{
	Singular: "passkey",
	Plural:   "passkeys",
	ListPath: clitypes.AuthMePasskeys(),
	ListCmd:  "arcane-cli auth passkeys list",
	Identify: func(passkey types.PasskeySummary) (string, string) { return passkey.ID, passkey.Name },
}

func newPasskeysCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "passkeys",
		Aliases: []string{"passkey"},
		Short:   "Manage your passkeys",
		Long:    "Manage your passkeys. Adding a passkey needs a browser, so do that on the Account page of the web UI.",
	}
	cmd.AddCommand(newPasskeysListCmd(), newPasskeysStatusCmd(), newPasskeysRenameCmd(), newPasskeysDeleteCmd())
	return cmd
}

func newPasskeysListCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List your passkeys",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			err = cmdutil.Run(cmd, c, cmdutil.Spec[[]types.PasskeySummary]{
				Method:         http.MethodGet,
				Path:           clitypes.AuthMePasskeys(),
				FailureMessage: "failed to list passkeys",
				Render: func(data []types.PasskeySummary) error {
					if len(data) == 0 {
						output.Info("You have no passkeys. Add one on the Account page of the web UI.")
						return nil
					}
					rows := make([][]string, len(data))
					for i, passkey := range data {
						rows[i] = []string{
							passkey.ID,
							passkey.Name,
							kit.Ternary(passkey.BackupState, "Yes", "No"),
							cmp.Or(output.Time(kit.FromPtr(passkey.LastUsedAt)), "Never"),
							output.Time(passkey.CreatedAt),
						}
					}
					return output.Table([]string{"ID", "NAME", "SYNCED", "LAST USED", "CREATED"}, rows)
				},
			})
			return cmdutil.SessionError(cmd, err)
		},
	}
}

func newPasskeysStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "status",
		Short:        "Show how you can sign in and whether your last passkey can be deleted",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			err = cmdutil.Run(cmd, c, cmdutil.Spec[types.PasskeyCapabilities]{
				Method:         http.MethodGet,
				Path:           clitypes.AuthMePasskeyCapabilities(),
				FailureMessage: "failed to get the passkey status",
				Render: func(data types.PasskeyCapabilities) error {
					output.Header("Sign-in methods")
					output.KeyValue("Passkeys", data.PasskeyCount)
					output.KeyValue("Password", data.HasLocalPassword)
					output.KeyValue("Identity Provider", data.HasOIDCFallback)
					output.KeyValue("MFA", kit.Ternary(data.PasskeyMFAEnabled, "On", "Off"))
					if data.PasskeyCount == 1 {
						output.KeyValue("Can Delete Last Passkey", data.CanDeleteLastPasskey)
					}
					return nil
				},
			})
			return cmdutil.SessionError(cmd, err)
		},
	}
}

func newPasskeysRenameCmd() *cobra.Command {
	var passwordFile string
	cmd := &cobra.Command{
		Use:          "rename <passkey-id|name> <new-name>",
		Short:        "Rename one of your passkeys",
		Long:         "Rename one of your passkeys.\n\n" + stepUpNote,
		Example:      `  arcane-cli auth passkeys rename "Passkey" "Work laptop"`,
		SilenceUsage: true,
		Args:         cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			passkey, err := passkeyResource.Find(cmd, c, args[0])
			if err != nil {
				return cmdutil.SessionError(cmd, err)
			}
			return runWithStepUp(cmd, c, stepUpSpec[types.PasskeySummary]{
				Method:         http.MethodPatch,
				Path:           clitypes.AuthMePasskey(passkey.ID),
				Body:           map[string]string{"name": args[1]},
				PasswordFile:   passwordFile,
				FailureMessage: "failed to rename the passkey",
				Render: func(data types.PasskeySummary) error {
					output.Success("Passkey %s renamed to %s", passkey.Name, data.Name)
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&passwordFile, "password-file", "", passwordFileUsage)
	return cmd
}

func newPasskeysDeleteCmd() *cobra.Command {
	var opts struct {
		passwordFile string
		force        bool
	}
	cmd := &cobra.Command{
		Use:          "delete <passkey-id|name>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete one of your passkeys",
		Long:         "Delete one of your passkeys. If MFA is on and you have no authenticator app, turn MFA off before you delete the last one.\n\n" + stepUpNote,
		SilenceUsage: true,
		Args:         cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			passkey, err := passkeyResource.Find(cmd, c, args[0])
			if err != nil {
				return cmdutil.SessionError(cmd, err)
			}
			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: fmt.Sprintf("Delete passkey %s? You can no longer sign in with it.", passkey.Name),
				Force: opts.force,
			})
			if err != nil || !confirmed {
				return err
			}
			return runWithStepUp(cmd, c, stepUpSpec[types.MessageResponse]{
				Method:         http.MethodDelete,
				Path:           clitypes.AuthMePasskey(passkey.ID),
				PasswordFile:   opts.passwordFile,
				FailureMessage: "failed to delete the passkey",
				Render: func(types.MessageResponse) error {
					output.Success("Passkey %s deleted", passkey.Name)
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.passwordFile, "password-file", "", passwordFileUsage)
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return cmd
}
