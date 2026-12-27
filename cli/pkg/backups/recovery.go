package backups

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type recoveryKeyOptions struct {
	value string
	file  string
}

func (opts *recoveryKeyOptions) addFlags(cmd *cobra.Command) {
	cmd.Flags().StringVar(&opts.value, "recovery-key", "", "Recovery key of the backup (default: the key saved on the server)")
	cmd.Flags().StringVar(&opts.file, "recovery-key-file", "", "File that holds the recovery key (use - for stdin)")
	cmd.MarkFlagsMutuallyExclusive("recovery-key", "recovery-key-file")
}

func (opts *recoveryKeyOptions) read(cmd *cobra.Command) (string, error) {
	var data []byte
	var err error
	switch opts.file {
	case "":
		return opts.value, nil
	case "-":
		data, err = output.ReadWithContext(cmd.Context(), cmd.InOrStdin(), io.ReadAll)
	default:
		var path string
		if path, err = filepath.Abs(opts.file); err == nil {
			data, err = acfs.Host{Special: true}.ReadFile(cmd.Context(), path)
		}
	}
	if err != nil {
		return "", fmt.Errorf("failed to read recovery key: %w", err)
	}
	key := strings.TrimSpace(string(data))
	if key == "" {
		return "", errors.New("the recovery key file is empty")
	}
	return key, nil
}

func (opts *recoveryKeyOptions) readOrPrompt(cmd *cobra.Command, c *client.Client) (string, error) {
	key, err := opts.read(cmd)
	if err != nil || key != "" {
		return key, err
	}
	policies, err := c.DoJSON[types.SystemBackupPolicyCollection](cmd.Context(), http.MethodGet, clitypes.BackupsPolicies(), nil)
	if err != nil {
		return "", fmt.Errorf("failed to check for a saved recovery key: %w", err)
	}
	label := kit.Ternary(policies.RecoveryKeyStored, "Recovery key (leave empty to use the saved key)", "Recovery key")
	key, err = output.Secret(cmd.Context(), cmd.InOrStdin(), cmd.ErrOrStderr(), label, "recovery-key")
	if key == "" && policies.RecoveryKeyStored && !errors.Is(err, context.Canceled) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("failed to read recovery key: %w", err)
	}
	if key == "" {
		return "", errors.New("recovery key is required")
	}
	return key, nil
}

func newRecoveryKeyVerifyCmd() *cobra.Command {
	var key recoveryKeyOptions
	cmd := &cobra.Command{
		Use:   "verify",
		Short: "Check that a recovery key opens the stored backups",
		Long: `Try a recovery key on every place that holds backups, locally and in S3. Nothing is changed.
The command fails when the key does not open one of them, or one cannot be reached.`,
		Example: `  arcane-cli admin backups recovery verify
  arcane-cli admin backups recovery verify --recovery-key-file ./arcane-recovery.key`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			recoveryKey, err := key.readOrPrompt(cmd, c)
			if err != nil {
				return err
			}

			check, err := c.DoJSON[types.SystemBackupRecoveryKeyCheck](cmd.Context(), http.MethodPost, clitypes.BackupsRecoveryKeyVerify(), types.SystemBackupRecoveryKey{RecoveryKey: recoveryKey})
			if err != nil {
				return fmt.Errorf("failed to verify recovery key: %w", err)
			}

			opened, rejected, unreachable := 0, 0, 0
			rows := make([][]string, len(check.Repositories))
			for i, repository := range check.Repositories {
				result, backups := "", ""
				switch repository.Status {
				case types.RecoveryKeyCheckValid:
					opened++
					result, backups = "Key opens it", strconv.Itoa(repository.Snapshots)
				case types.RecoveryKeyCheckInvalid:
					rejected++
					result = "Wrong key"
				case types.RecoveryKeyCheckMissing:
					result = "No backups"
				case types.RecoveryKeyCheckError:
					unreachable++
					result = "Unreachable: " + repository.Error
				}
				rows[i] = []string{
					repositoryName(repository.Kind),
					StoredIn(repository.Destination, repository.S3DestinationName),
					repository.InstanceID,
					result,
					backups,
				}
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				err = cmdutil.PrintJSON(check)
			} else {
				err = cmdutil.PrintTable(cmd, []string{"BACKUPS OF", "STORED IN", "OTHER INSTANCE", "RESULT", "COUNT"}, rows, cmdutil.TableSummary{Resource: "storage locations"})
			}
			switch {
			case err != nil:
				return err
			case rejected > 0:
				return fmt.Errorf("the recovery key does not open %d of the backup locations", rejected)
			case unreachable > 0:
				return fmt.Errorf("%d of the backup locations could not be checked", unreachable)
			case opened == 0:
				output.Info("There are no backups to check the key against yet")
			default:
				output.Success("The recovery key opens every stored backup")
			}
			return nil
		},
	}
	key.addFlags(cmd)
	return cmd
}
