package auth

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func newMFACmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mfa",
		Short: "Manage MFA for your account",
		Long: "Manage MFA for your account. With MFA on, signing in needs your password plus a passkey, an authenticator app code or a recovery code. " +
			"Set up an authenticator app on the Account page of the web UI.\n\n" + stepUpNote,
	}
	cmd.AddCommand(newMFAStatusCmd(), newMFAEnableCmd(), newMFADisableCmd(), newMFARecoveryCmd())
	return cmd
}

func newMFAStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "status",
		Short:        "Show whether MFA is on, whether you use an authenticator app, and how many recovery codes are left",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			status, err := mfaStatus(cmd, c)
			if err != nil {
				return err
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(status)
			}
			output.Header("MFA")
			output.KeyValue("MFA", kit.Ternary(status.Enabled, "On", "Off"))
			output.KeyValue("Authenticator App", kit.Ternary(status.TOTPEnabled, "Set up", "Not set up"))
			output.KeyValue("Passkeys", status.PasskeyCount)
			switch {
			case status.Enabled:
				output.KeyValue("Recovery Codes Left", status.RecoveryCodesRemaining)
				if status.RecoveryCodesRemaining < 3 {
					output.Info("Create new recovery codes with `arcane-cli auth mfa recovery`")
				}
			case status.PasskeyCount == 0:
				output.Info("Set up an authenticator app or add a passkey on the Account page of the web UI first")
			default:
				output.Info("Turn it on with `arcane-cli auth mfa enable`")
			}
			return nil
		},
	}
}

func newMFAEnableCmd() *cobra.Command {
	var passwordFile string
	cmd := &cobra.Command{
		Use:   "enable",
		Short: "Turn on MFA and get recovery codes",
		Long: "Turn on MFA with your passkeys and get 10 recovery codes. From then on, signing in needs a passkey or a recovery code. This command line cannot use passkeys.\n\n" +
			"To use an authenticator app instead, set it up on the Account page of the web UI. That also turns MFA on.\n\n" + stepUpNote,
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			status, err := mfaStatus(cmd, c)
			if err != nil {
				return err
			}
			if status.Enabled {
				return errors.New("MFA is already on; create new recovery codes with `arcane-cli auth mfa recovery`")
			}
			if status.PasskeyCount == 0 {
				return errors.New("you have no passkeys; add one or set up an authenticator app on the Account page of the web UI")
			}
			return runWithStepUp(cmd, c, stepUpSpec[types.RecoveryCodesResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.AuthMeMFAEnable(),
				PasswordFile:   passwordFile,
				FailureMessage: "failed to turn on MFA",
				Render: func(data types.RecoveryCodesResponse) error {
					output.Success("MFA is on")
					return printRecoveryCodes(data.Codes)
				},
			})
		},
	}
	cmd.Flags().StringVar(&passwordFile, "password-file", "", passwordFileUsage)
	return cmd
}

func newMFADisableCmd() *cobra.Command {
	var opts struct {
		passwordFile string
		force        bool
	}
	cmd := &cobra.Command{
		Use:   "disable",
		Short: "Turn off MFA, remove your authenticator app and delete your recovery codes",
		Long: "Turn off MFA. Signing in then needs only your password or identity provider. " +
			"Your authenticator app is removed, your recovery codes stop working and your other sessions are signed out. Your passkeys stay registered.\n\n" + stepUpNote,
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			status, err := mfaStatus(cmd, c)
			if err != nil {
				return err
			}
			if !status.Enabled {
				return errors.New("MFA is already off")
			}
			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: "Turn off MFA? Signing in will need only your password or identity provider. Your authenticator app is removed, your recovery codes stop working and your other sessions are signed out.",
				Force: opts.force,
			})
			if err != nil || !confirmed {
				return err
			}
			return runWithStepUp(cmd, c, stepUpSpec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.AuthMeMFADisable(),
				PasswordFile:   opts.passwordFile,
				FailureMessage: "failed to turn off MFA",
				Render: func(types.MessageResponse) error {
					output.Success("MFA is off. Your authenticator app is removed, your recovery codes no longer work and your other sessions are signed out.")
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.passwordFile, "password-file", "", passwordFileUsage)
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return cmd
}

func newMFARecoveryCmd() *cobra.Command {
	var opts struct {
		passwordFile string
		force        bool
	}
	cmd := &cobra.Command{
		Use:          "recovery",
		Short:        "Replace your recovery codes",
		Long:         "Create 10 new recovery codes. All earlier codes stop working.\n\n" + stepUpNote,
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			status, err := mfaStatus(cmd, c)
			if err != nil {
				return err
			}
			if !status.Enabled {
				return errors.New("MFA is off, so there are no recovery codes; turn it on with `arcane-cli auth mfa enable`")
			}
			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: fmt.Sprintf("Replace your recovery codes? The %d codes you have left stop working.", status.RecoveryCodesRemaining),
				Force: opts.force,
			})
			if err != nil || !confirmed {
				return err
			}
			return runWithStepUp(cmd, c, stepUpSpec[types.RecoveryCodesResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.AuthMeMFARecovery(),
				PasswordFile:   opts.passwordFile,
				FailureMessage: "failed to replace the recovery codes",
				Render: func(data types.RecoveryCodesResponse) error {
					output.Success("New recovery codes created. The old ones no longer work.")
					return printRecoveryCodes(data.Codes)
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.passwordFile, "password-file", "", passwordFileUsage)
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return cmd
}

func mfaStatus(cmd *cobra.Command, c *client.Client) (types.MFAStatus, error) {
	status, err := c.DoJSON[types.ApiResponse[types.MFAStatus]](cmd.Context(), http.MethodGet, clitypes.AuthMeMFA(), nil)
	if err != nil {
		return types.MFAStatus{}, fmt.Errorf("failed to get the MFA status: %w", cmdutil.SessionError(cmd, err))
	}
	return status.Data, nil
}

func printRecoveryCodes(codes []string) error {
	output.Warning("Save these recovery codes now. They will not be shown again. Each code works once.")
	rows := make([][]string, len(codes))
	for i, code := range codes {
		rows[i] = []string{strconv.Itoa(i + 1), code}
	}
	return output.Table([]string{"#", "RECOVERY CODE"}, rows)
}
