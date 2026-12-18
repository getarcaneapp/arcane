package backups

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	policiesUpdateOptions struct {
		file          string
		id            string
		schedule      string
		s3Destination string
		retention     int
		enabled       bool
		local         bool
		s3            bool
	}
)

func Command() *cli.Command {
	cmd := &cli.Command{
		Name:     "backups",
		Aliases:  []string{"backup"},
		Synopsis: "Manage Arcane system backups (admin only)",
		Help: `System backups snapshot Arcane's database and configuration, encrypted with the recovery key.
Backups are stored in the local repository, a saved S3 destination, or both; policies schedule automatic runs.`,
		Commands: cli.Commands{
			newListCmd(),
			newCreateCmd(),
			newDeleteCmd(),
			newRestoreCmd(),
			newUploadCmd(),
			newDiscoverCmd(),
			newPoliciesCmd(),
			newRecoveryKeyCmd(),
			newS3Cmd(),
		},
	}
	return cmd
}

func newListCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List Arcane system backups",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of backups to show"},
			cli.Flag[int]{Name: "start", Usage: cmdutil.StartFlagUsage},
			cli.Flag[bool]{Name: "all", Short: "a", Usage: cmdutil.AllFlagUsage},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				limit int
				start int
				all   bool
			}{
				limit: cmd.Flag[int]("limit"),
				start: cmd.Flag[int]("start"),
				all:   cmd.Flag[bool]("all"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.SystemBackupRun]{
				Resource: "backups",
				Endpoint: clitypes.Backups(),
				Params:   cmdutil.ListParams{Resource: "backups", Limit: opts.limit, FallbackDefault: 20, Start: opts.start, All: opts.all},
				Headers:  []string{"ID", "STATUS", "TRIGGER", "DESTINATION", "SIZE", "S3 DESTINATION", "CREATED"},
				Row: func(run types.SystemBackupRun) []string {
					return []string{
						run.ID,
						run.Status,
						run.Trigger,
						string(run.Destination),
						kit.Ternary(run.Size > 0, output.Bytes(run.Size), ""),
						run.S3DestinationName,
						run.CreatedAt.Format("2006-01-02 15:04"),
					}
				},
			})
		},
	}
	return cmd
}

func newCreateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "create",
		Synopsis: "Create an Arcane system backup",
		Help: `Create a system backup. With no flags the backup is stored locally; --s3-destination
alone stores it in S3, and --local together with --s3-destination stores it in both.`,
		Flags: cli.Flags{
			cmdutil.Enum(cli.Flag[types.SystemBackupDestination]{Name: "destination", Usage: "Backup destination (inferred from --local/--s3-destination when omitted)"},
				types.SystemBackupDestinationLocal, types.SystemBackupDestinationS3, types.SystemBackupDestinationLocalS3,
			),
			cli.Flag[string]{Name: "s3-destination", Usage: "S3 destination name or ID"},
			cli.Flag[bool]{Name: "local", Usage: "Also keep a local copy when backing up to S3"},
			cli.Flag[string]{Name: "recovery-key", Usage: "Recovery key used to encrypt the backup"},
			cli.Flag[string]{Name: "policy", Usage: "Backup policy ID to associate with the run"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				destination   types.SystemBackupDestination
				s3Destination string
				recoveryKey   string
				policyID      string
				local         bool
			}{
				destination:   cmd.Flag[types.SystemBackupDestination]("destination"),
				s3Destination: cmd.Flag[string]("s3-destination"),
				local:         cmd.Flag[bool]("local"),
				recoveryKey:   cmd.Flag[string]("recovery-key"),
				policyID:      cmd.Flag[string]("policy"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			s3DestinationID := ""
			if opts.s3Destination != "" {
				resolved, _, resolveErr := s3DestinationRef.Resolve(cmd.Ctx, c, opts.s3Destination, cmdutil.AllowPrompt(cmd))
				if resolveErr != nil {
					return resolveErr
				}
				s3DestinationID = resolved.ID
			}

			destination := opts.destination
			if cmd.Flags.IsSet("destination") && destination == "" {
				return fmt.Errorf("invalid --destination %q: must be local, s3, or local_s3", opts.destination)
			}
			if !cmd.Flags.IsSet("destination") {
				switch {
				case s3DestinationID != "" && opts.local:
					destination = types.SystemBackupDestinationLocalS3
				case s3DestinationID != "":
					destination = types.SystemBackupDestinationS3
				default:
					destination = types.SystemBackupDestinationLocal
				}
			}
			if (destination == types.SystemBackupDestinationS3 || destination == types.SystemBackupDestinationLocalS3) && s3DestinationID == "" {
				return fmt.Errorf("--destination %s requires --s3-destination", destination)
			}

			req := types.CreateSystemBackupRequest{
				Destination:     destination,
				S3DestinationID: s3DestinationID,
				RecoveryKey:     opts.recoveryKey,
				PolicyID:        opts.policyID,
			}

			run, err := c.DoJSON[types.SystemBackupRun](cmd.Ctx, http.MethodPost, clitypes.Backups(), req)
			if err != nil {
				return fmt.Errorf("failed to create backup: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(run)
			}

			output.Success("Backup %s created successfully", run.ID)
			output.KeyValue("ID", run.ID)
			output.KeyValue("Status", run.Status)
			output.KeyValue("Destination", string(run.Destination))
			if run.Size > 0 {
				output.KeyValue("Size", output.Bytes(run.Size))
			}
			if run.S3DestinationName != "" {
				output.KeyValue("S3 Destination", run.S3DestinationName)
			}
			return nil
		},
	}
	return cmd
}

func newDeleteCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "delete",
		Aliases:  []string{"rm", "remove"},
		Synopsis: "Delete an Arcane system backup",
		Usage:    "<backup-id>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "recovery-key", Usage: "Recovery key (required to delete remote snapshots)"},
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Delete without confirmation"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				recoveryKey string
				force       bool
			}{
				recoveryKey: cmd.Flag[string]("recovery-key"),
				force:       cmd.Flag[bool]("force"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Are you sure you want to delete backup %s?", cmd.Args[0]),
				Path:           clitypes.Backup(cmd.Args[0]),
				Body:           types.DeleteSystemBackupRequest{RecoveryKey: opts.recoveryKey},
				FailureMessage: "failed to delete backup",
				SuccessMessage: fmt.Sprintf("Backup %s deleted successfully", cmd.Args[0]),
			})
		},
	}
	return cmd
}

func newRestoreCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "restore",
		Synopsis: "Restore Arcane from a system backup",
		Usage:    "<backup-id>",
		Help:     `Restore overwrites the current Arcane database and configuration with the backup contents, then restarts Arcane.`,
		Flags: cli.Flags{
			cli.Flag[string]{Name: "recovery-key", Usage: "Recovery key the backup was encrypted with (prompted for when omitted)"},
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Restore without confirmation"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				recoveryKey string
				force       bool
			}{
				recoveryKey: cmd.Flag[string]("recovery-key"),
				force:       cmd.Flag[bool]("force"),
			}

			if !opts.force {
				output.Warning("Restoring backup %s will OVERWRITE the current Arcane database and configuration, then restart Arcane. This cannot be undone.", cmd.Args[0])
			}
			confirmed, confirmErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: "Are you absolutely sure you want to restore this backup?", Force: opts.force})
			if confirmErr != nil || !confirmed {
				return confirmErr
			}

			key := opts.recoveryKey
			if key == "" {
				var err error
				if key, err = output.Secret(cmd.Ctx, os.Stdin, output.Stderr(), "Recovery key", "recovery-key"); err != nil {
					return fmt.Errorf("failed to read recovery key: %w", err)
				}
				if key == "" {
					return errors.New("recovery key is required")
				}
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.BackupAction(cmd.Args[0], "restore"),
				Body:           types.RestoreSystemBackupFilesRequest{RecoveryKey: key},
				FailureMessage: "failed to restore backup",
				Render: func(data types.MessageResponse) error {
					output.Success("%s", data.Message)
					output.Warning("Arcane will restart while the restore is applied; the server may be unavailable for a short time.")
					return nil
				},
			})
		},
	}
	return cmd
}

func newUploadCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "upload",
		Synopsis: "Upload an Arcane system backup to an S3 destination",
		Usage:    "<backup-id>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "s3-destination", Usage: "S3 destination name or ID to upload to", Required: true},
			cli.Flag[string]{Name: "recovery-key", Usage: "Recovery key the backup was encrypted with"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				s3Destination string
				recoveryKey   string
			}{
				s3Destination: cmd.Flag[string]("s3-destination"),
				recoveryKey:   cmd.Flag[string]("recovery-key"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := s3DestinationRef.Resolve(cmd.Ctx, c, opts.s3Destination, cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}

			req := types.UploadSystemBackupRequest{
				S3DestinationID: resolved.ID,
				RecoveryKey:     opts.recoveryKey,
			}

			run, err := c.DoJSON[types.SystemBackupRun](cmd.Ctx, http.MethodPost, clitypes.BackupUpload(cmd.Args[0]), req)
			if err != nil {
				return fmt.Errorf("failed to upload backup: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(run)
			}

			output.Success("Backup %s uploaded successfully", run.ID)
			output.KeyValue("Destination", string(run.Destination))
			if run.S3DestinationName != "" {
				output.KeyValue("S3 Destination", run.S3DestinationName)
			}
			return nil
		},
	}
	return cmd
}

func newDiscoverCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "discover",
		Synopsis: "Discover Arcane system backups in local storage or an S3 destination",
		Help:     `Discover scans local backup storage or an S3 destination and imports records for backups this Arcane instance does not know, such as after its data volume was lost.`,
		Flags: cli.Flags{
			cli.Flag[string]{Name: "s3-destination", Usage: "S3 destination name or ID to search"},
			cli.Flag[bool]{Name: "local", Usage: "Search local backup storage instead of an S3 destination"},
			cli.Flag[string]{Name: "recovery-key", Usage: "Recovery key the backups were encrypted with"},
		},
		Before: func(cmd *cli.Context) error {
			if err := cmdutil.NoArgs(cmd); err != nil {
				return err
			}
			if !cmd.Flags.IsSet("s3-destination") && !cmd.Flags.IsSet("local") {
				return errors.New("at least one of the flags in the group [s3-destination local] is required")
			}
			return cmdutil.ExclusiveFlags(cmd, "s3-destination", "local")
		},
		Run: func(cmd *cli.Context) error {
			opts := struct {
				s3Destination string
				recoveryKey   string
				local         bool
			}{
				s3Destination: cmd.Flag[string]("s3-destination"),
				local:         cmd.Flag[bool]("local"),
				recoveryKey:   cmd.Flag[string]("recovery-key"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			req := types.DiscoverSystemBackupsRequest{
				Destination: types.SystemBackupDestinationLocal,
				RecoveryKey: opts.recoveryKey,
			}
			if !opts.local {
				resolved, _, resolveErr := s3DestinationRef.Resolve(cmd.Ctx, c, opts.s3Destination, cmdutil.AllowPrompt(cmd))
				if resolveErr != nil {
					return resolveErr
				}
				req = types.DiscoverSystemBackupsRequest{
					Destination:     types.SystemBackupDestinationS3,
					S3DestinationID: resolved.ID,
					RecoveryKey:     opts.recoveryKey,
				}
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[int]{
				Method:         http.MethodPost,
				Path:           clitypes.BackupsDiscover(),
				Body:           req,
				FailureMessage: "failed to discover backups",
				Render: func(data int) error {
					output.Success("Discovered %d backup(s)", data)
					return nil
				},
			})
		},
	}
	return cmd
}

func newPoliciesCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "policies",
		Synopsis: "Show Arcane system backup policies",
		Commands: cli.Commands{
			newPoliciesUpdateCmd(),
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			result, err := c.DoJSON[types.SystemBackupPolicyCollection](cmd.Ctx, http.MethodGet, clitypes.BackupsPolicies(), nil)
			if err != nil {
				return fmt.Errorf("failed to get backup policies: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(result)
			}

			return renderSystemPolicies(result)
		},
	}
	return cmd
}

func newPoliciesUpdateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "update",
		Synopsis: "Update Arcane system backup policies",
		Help: `Update a system backup policy with flags: the current policies are fetched, the targeted
policy is modified, and the whole set is saved back. A new policy is created when none exist.
Alternatively, --file replaces all policies from a raw JSON payload.`,
		Flags: cli.Flags{
			cli.Flag[string]{Name: "file", Usage: "JSON file with the full policies payload (use - for stdin); replaces all policies"},
			cli.Flag[string]{Name: "policy-id", Usage: "Policy ID to update (defaults to the sole policy)"},
			cli.Flag[bool]{Name: "enabled", Usage: "Enable the policy"},
			cli.Flag[string]{Name: "schedule", Usage: "Cron schedule for automatic backups"},
			cli.Flag[int]{Name: "retention", Usage: "Number of backups to retain"},
			cli.Flag[bool]{Name: "local", Usage: "Store backups in the local repository"},
			cli.Flag[bool]{Name: "s3", Usage: "Store backups in the S3 destination"},
			cli.Flag[string]{Name: "s3-destination", Usage: "S3 destination name or ID (implies --s3)"},
		},
		Before: func(cmd *cli.Context) error {
			if err := cmdutil.NoArgs(cmd); err != nil || !cmd.Flags.IsSet("file") {
				return err
			}
			for _, name := range []string{"policy-id", "enabled", "schedule", "retention", "local", "s3", "s3-destination"} {
				if cmd.Flags.IsSet(name) {
					return fmt.Errorf("--file cannot be combined with --%s", name)
				}
			}
			return nil
		},
		Run: func(cmd *cli.Context) error {
			opts := policiesUpdateOptions{
				file:          cmd.Flag[string]("file"),
				id:            cmd.Flag[string]("policy-id"),
				enabled:       cmd.Flag[bool]("enabled"),
				schedule:      cmd.Flag[string]("schedule"),
				retention:     cmd.Flag[int]("retention"),
				local:         cmd.Flag[bool]("local"),
				s3:            cmd.Flag[bool]("s3"),
				s3Destination: cmd.Flag[string]("s3-destination"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			var req types.UpdateSystemBackupPolicies
			if opts.file != "" {
				req, err = opts.requestFromFile(cmd.Ctx)
			} else {
				req, err = opts.requestFromFlags(cmd, c)
			}
			if err != nil {
				return err
			}

			result, err := c.DoJSON[types.SystemBackupPolicyCollection](cmd.Ctx, http.MethodPut, clitypes.BackupsPolicies(), req)
			if err != nil {
				return fmt.Errorf("failed to update backup policies: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(result)
			}

			output.Success("Backup policies updated successfully")
			return renderSystemPolicies(result)
		},
	}
	return cmd
}

func newRecoveryKeyCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "recovery",
		Synopsis: "Manage the Arcane system backup recovery key",
		Commands: cli.Commands{
			newRecoveryKeyGenerateCmd(),
			newRecoveryKeySetCmd(),
		},
	}
	return cmd
}

func newRecoveryKeyGenerateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "generate",
		Synopsis: "Generate a new Arcane system backup recovery key",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "save", Usage: "Store the generated recovery key on the server"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				save bool
			}{
				save: cmd.Flag[bool]("save"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			result, err := c.DoJSON[types.SystemBackupRecoveryKey](cmd.Ctx, http.MethodPost, clitypes.BackupsRecoveryKeyGenerate(), nil)
			if err != nil {
				return fmt.Errorf("failed to generate recovery key: %w", err)
			}

			jsonMode := cmdutil.JSONOutputEnabled(cmd)
			if !jsonMode {
				output.Header("Generated Recovery Key")
				_, _ = fmt.Fprintln(output.Stdout(), result.RecoveryKey)
				output.Warning("Store this recovery key somewhere safe. Backups encrypted with it cannot be restored without it.")
			}

			save := opts.save
			if !save && cmdutil.AllowPrompt(cmd) {
				save, err = cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: "Store this recovery key on the server now?"})
				if err != nil {
					return err
				}
			}
			if !save {
				if jsonMode {
					return cmdutil.PrintJSON(result)
				}
				_, _ = fmt.Fprintln(output.Stdout(), "Run `arcane admin backups recovery set` to store it on the server later.")
				return nil
			}
			storeRequest := types.SystemBackupRecoveryKey{RecoveryKey: result.RecoveryKey}
			if _, storeErr := c.DoJSON[types.SystemBackupRecoveryKeyStatus](cmd.Ctx, http.MethodPut, clitypes.BackupsRecoveryKey(), storeRequest); storeErr != nil {
				return fmt.Errorf("failed to store recovery key: %w", storeErr)
			}
			if jsonMode {
				return cmdutil.PrintJSON(result)
			}
			output.Success("Recovery key stored on the server")
			return nil
		},
	}
	return cmd
}

func newRecoveryKeySetCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "set",
		Synopsis: "Configure the Arcane system backup recovery key",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "recovery-key", Usage: "Recovery key to store (prompted for when omitted)"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				recoveryKey string
			}{
				recoveryKey: cmd.Flag[string]("recovery-key"),
			}

			key := opts.recoveryKey
			if key == "" {
				var err error
				if key, err = output.Secret(cmd.Ctx, os.Stdin, output.Stderr(), "Recovery key", "recovery-key"); err != nil {
					return fmt.Errorf("failed to read recovery key: %w", err)
				}
			}
			if key == "" {
				return errors.New("recovery key is required; use --recovery-key")
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			status, err := c.DoJSON[types.SystemBackupRecoveryKeyStatus](cmd.Ctx, http.MethodPut, clitypes.BackupsRecoveryKey(), types.SystemBackupRecoveryKey{RecoveryKey: key})
			if err != nil {
				return fmt.Errorf("failed to set recovery key: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(status)
			}

			output.Success("Recovery key configured successfully")
			return nil
		},
	}
	return cmd
}

func renderSystemPolicies(policies types.SystemBackupPolicyCollection) error {
	output.Header("System Backup Policies")
	output.KeyValue("Recovery Key", kit.Ternary(policies.RecoveryKeyStored, "Configured", "Not configured"))

	headers := []string{"ID", "ENABLED", "SCHEDULE", "RETENTION", "LOCAL", "S3", "S3 DESTINATION", "LAST RUN"}
	rows := make([][]string, len(policies.Policies))
	for i, policy := range policies.Policies {
		lastRun := ""
		if policy.LastRun != nil {
			lastRun = fmt.Sprintf("%s (%s)", policy.LastRun.CreatedAt.Format("2006-01-02 15:04"), policy.LastRun.Status)
		}
		rows[i] = []string{
			policy.ID,
			strconv.FormatBool(policy.Enabled),
			policy.Schedule,
			strconv.Itoa(policy.RetentionCount),
			strconv.FormatBool(policy.LocalEnabled),
			strconv.FormatBool(policy.S3Enabled),
			policy.S3DestinationName,
			lastRun,
		}
	}
	return output.Table(headers, rows)
}

func (opts policiesUpdateOptions) requestFromFile(ctx context.Context) (types.UpdateSystemBackupPolicies, error) {
	var req types.UpdateSystemBackupPolicies
	var data []byte
	var err error
	if opts.file == "-" {
		data, err = io.ReadAll(os.Stdin)
		if err != nil {
			return req, fmt.Errorf("failed to read policies from stdin: %w", err)
		}
	} else {
		filePath, absErr := filepath.Abs(opts.file)
		if absErr != nil {
			return req, fmt.Errorf("failed to read file %s: %w", opts.file, absErr)
		}
		data, err = acfs.Host{Special: true}.ReadFile(ctx, filePath)
		if err != nil {
			return req, fmt.Errorf("failed to read file %s: %w", opts.file, err)
		}
	}
	if err = json.Unmarshal(data, &req); err != nil {
		return req, fmt.Errorf("failed to parse policies file: %w", err)
	}
	return req, nil
}

func (opts policiesUpdateOptions) requestFromFlags(cmd *cli.Context, c *client.Client) (types.UpdateSystemBackupPolicies, error) {
	var req types.UpdateSystemBackupPolicies
	current, err := c.DoJSON[types.SystemBackupPolicyCollection](cmd.Ctx, http.MethodGet, clitypes.BackupsPolicies(), nil)
	if err != nil {
		return req, fmt.Errorf("failed to get current backup policies: %w", err)
	}

	req.Policies = make([]types.UpdateSystemBackupPolicy, len(current.Policies))
	targetIndex := -1
	for i, p := range current.Policies {
		req.Policies[i] = types.UpdateSystemBackupPolicy{
			SelectionMode:  p.SelectionMode,
			EnvironmentIDs: p.EnvironmentIDs,
			UpdateBackupPolicy: types.UpdateBackupPolicy{
				ID:              p.ID,
				Enabled:         p.Enabled,
				Schedule:        p.Schedule,
				RetentionCount:  p.RetentionCount,
				LocalEnabled:    p.LocalEnabled,
				S3Enabled:       p.S3Enabled,
				S3DestinationID: p.S3DestinationID,
			},
		}
		if opts.id != "" && p.ID == opts.id {
			targetIndex = i
		}
	}

	switch {
	case opts.id != "" && targetIndex == -1:
		return req, fmt.Errorf("policy %q not found; run `arcane admin backups policies`", opts.id)
	case opts.id == "" && len(req.Policies) > 1:
		return req, fmt.Errorf("%d backup policies exist; select one with --policy-id", len(req.Policies))
	case opts.id == "" && len(req.Policies) == 1:
		targetIndex = 0
	case targetIndex == -1:
		if !cmd.Flags.IsSet("schedule") {
			return req, errors.New("--schedule is required when creating a new backup policy")
		}
		// New policies default to local storage unless --local was set explicitly.
		req.Policies = append(req.Policies, types.UpdateSystemBackupPolicy{
			UpdateBackupPolicy: types.UpdateBackupPolicy{LocalEnabled: !cmd.Flags.IsSet("local") || opts.local},
		})
		targetIndex = len(req.Policies) - 1
	}

	return req, opts.applyFlags(cmd, c, &req.Policies[targetIndex].UpdateBackupPolicy)
}

func (opts policiesUpdateOptions) applyFlags(cmd *cli.Context, c *client.Client, target *types.UpdateBackupPolicy) error {
	if cmd.Flags.IsSet("enabled") {
		target.Enabled = opts.enabled
	}
	if cmd.Flags.IsSet("schedule") {
		target.Schedule = opts.schedule
	}
	if cmd.Flags.IsSet("retention") {
		target.RetentionCount = opts.retention
	}
	if cmd.Flags.IsSet("local") {
		target.LocalEnabled = opts.local
	}
	if cmd.Flags.IsSet("s3") {
		target.S3Enabled = opts.s3
	}
	if cmd.Flags.IsSet("s3-destination") {
		resolved, _, err := s3DestinationRef.Resolve(cmd.Ctx, c, opts.s3Destination, cmdutil.AllowPrompt(cmd))
		if err != nil {
			return err
		}
		target.S3DestinationID = resolved.ID
		if !cmd.Flags.IsSet("s3") {
			target.S3Enabled = true
		}
	}
	return nil
}
