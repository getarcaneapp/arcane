package backups

import (
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	scopeOptions struct {
		mode  types.SystemVolumeSelectionMode
		names []string
	}

	policyOptions struct {
		schedule          string
		remoteDestination string
		retention         int
		enabled           bool
		stopContainers    bool
		local             bool
		s3                bool
	}

	policiesUpdateOptions struct {
		file  string
		id    string
		scope scopeOptions
		policyOptions
	}
)

func Command() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "backups",
		Aliases: []string{"backup"},
		Short:   "Manage Arcane system backups (admin only)",
		Long: `System backups snapshot Arcane's database and configuration, encrypted with the recovery key.
Backups are stored in the local repository, a saved remote destination, or both; policies schedule automatic runs.`,
	}
	cmd.AddCommand(newListCmd())
	cmd.AddCommand(newHistoryCmd())
	cmd.AddCommand(newGetCmd())
	cmd.AddCommand(newBrowseCmd())
	cmd.AddCommand(newStatsCmd())
	cmd.AddCommand(newOptionsCmd())
	cmd.AddCommand(newVolumesCmd())
	cmd.AddCommand(newCreateCmd())
	cmd.AddCommand(newDeleteCmd())
	cmd.AddCommand(newRestoreCmd())
	cmd.AddCommand(newUploadCmd())
	cmd.AddCommand(newDiscoverCmd())
	cmd.AddCommand(newPoliciesCmd())
	cmd.AddCommand(newRecoveryKeyCmd())
	cmd.AddCommand(newDestinationCmd())
	cmd.AddCommand(newProjectsCmd())
	return cmd
}

func newListCmd() *cobra.Command {
	var opts struct {
		search string
		sort   string
		order  string
		limit  int
		start  int
		all    bool
	}
	cmd := &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List Arcane system backups",
		Long:         "List the system backups of the Arcane server. See `arcane-cli admin backups history` for the backups of every agent, volume and project.",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			query := url.Values{"includeTotal": {"true"}}
			for name, value := range map[string]string{"search": opts.search, "sort": opts.sort, "order": opts.order} {
				if value != "" {
					query.Set(name, value)
				}
			}
			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.SystemBackupRun]{
				Resource: "backups",
				Query:    query,
				Endpoint: clitypes.Backups(),
				Params:   cmdutil.ListParams{Resource: "backups", Limit: opts.limit, FallbackDefault: 20, Start: opts.start, All: opts.all},
				Headers:  []string{"ID", "STATUS", "TRIGGER", "STORED IN", "SIZE", "CREATED"},
				Row: func(run types.SystemBackupRun) []string {
					return []string{
						ShortID(run.ID),
						run.Status,
						run.Trigger,
						StoredIn(run.Destination, run.S3DestinationName),
						kit.Ternary(run.Size > 0, output.Bytes(run.Size), ""),
						output.Time(run.CreatedAt),
					}
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.search, "search", "", "Only show backups whose status, trigger, destination or error contains this text")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.sort, "sort", "", "", "Field to sort by", "createdAt", "status", "trigger", "destination", "size")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.order, "order", "", "", "Sort order", "asc", "desc")
	cmd.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of backups to show")
	cmd.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	cmd.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	return cmd
}

func newCreateCmd() *cobra.Command {
	var opts struct {
		key               recoveryKeyOptions
		destination       types.SystemBackupDestination
		remoteDestination string
		policyID          string
		scope             scopeOptions
		local             bool
	}
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an Arcane system backup",
		Long: `Create a system backup. With no flags the backup is stored locally; --s3-destination
alone stores it remotely, and --local together with --s3-destination stores it in both.

The backup holds the data of Arcane itself on the server and on every agent. Use --target to back up only
some of them, or --policy to use the destination and agents of a saved policy.`,
		Example: `  arcane-cli admin backups create
  arcane-cli admin backups create --s3-destination offsite --local
  arcane-cli admin backups create --selection blocklist --target edge1`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			remoteDestination, err := ResolveRemoteDestination(cmd, c, opts.remoteDestination)
			if err != nil {
				return err
			}
			s3DestinationID := remoteDestination.ID

			destination := opts.destination
			if cmd.Flags().Changed("destination") && destination == "" {
				return fmt.Errorf("invalid --destination %q: must be local, s3, or local_s3", opts.destination)
			}
			if !cmd.Flags().Changed("destination") {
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

			recoveryKey, err := opts.key.read(cmd)
			if err != nil {
				return err
			}
			agents, err := resolveBackupAgents(cmd, c, opts.scope.names)
			if err != nil {
				return err
			}
			mode, agents, err := opts.scope.apply("target", types.SystemVolumeSelectionAll, nil, agents)
			if err != nil {
				return err
			}
			policyID := opts.policyID
			if policyID != "" {
				_, ids, policiesErr := currentSystemPolicies(cmd, c)
				if policiesErr != nil {
					return policiesErr
				}
				index, findErr := FindPolicy(ids, policyID)
				if findErr != nil {
					return findErr
				}
				policyID = ids[index]
			}

			req := types.CreateSystemBackupRequest{
				Destination:     destination,
				S3DestinationID: s3DestinationID,
				RecoveryKey:     recoveryKey,
				PolicyID:        policyID,
				SelectionMode:   kit.Ternary(mode == types.SystemVolumeSelectionAll, "", mode),
				EnvironmentIDs:  agents,
			}

			run, err := c.DoJSON[types.SystemBackupRun](cmd.Context(), http.MethodPost, clitypes.Backups(), req)
			if err != nil {
				return fmt.Errorf("failed to create backup: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(run)
			}

			output.Success("Backup %s started", ShortID(run.ID))
			output.KeyValue("Stored In", StoredIn(run.Destination, cmp.Or(run.S3DestinationName, remoteDestination.Name)))
			PrintActivity(run.ActivityID, "0")
			return nil
		},
	}
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.destination, "destination", "", "",
		"Backup destination (inferred from --local/--s3-destination when omitted)",
		types.SystemBackupDestinationLocal, types.SystemBackupDestinationS3, types.SystemBackupDestinationLocalS3)
	cmd.Flags().StringVar(&opts.remoteDestination, "s3-destination", "", "Remote destination name or ID")
	cmd.Flags().BoolVar(&opts.local, "local", false, "Also keep a local copy when backing up to a remote destination")
	opts.key.addFlags(cmd)
	opts.scope.addFlags(cmd, "target", "agents", "Agent to include or leave out, by name or ID")
	cmd.Flags().StringVar(&opts.policyID, "policy", "", "Use the destination and agents of this backup policy")
	cmd.MarkFlagsMutuallyExclusive("policy", "target")
	cmd.MarkFlagsMutuallyExclusive("policy", "selection")
	return cmd
}

func newDeleteCmd() *cobra.Command {
	var opts struct {
		key   recoveryKeyOptions
		force bool
	}
	cmd := &cobra.Command{
		Use:          "delete <backup-id>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete an Arcane system backup",
		Long:         "Delete a system backup from every place it is stored. Use --agent for a backup that another agent keeps.",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, backup, err := resolveSystemBackup(cmd, args[0])
			if err != nil {
				return err
			}
			recoveryKey, err := opts.key.read(cmd)
			if err != nil {
				return err
			}

			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         DeletePrompt(backup),
				Path:           clitypes.Backup(c.EnvID(), backup.ID),
				Body:           types.DeleteSystemBackupRequest{RecoveryKey: recoveryKey},
				FailureMessage: "failed to delete backup",
				SuccessMessage: fmt.Sprintf("Backup %s deleted", ShortID(backup.ID)),
			})
		},
	}
	opts.key.addFlags(cmd)
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return cmd
}

func newRestoreCmd() *cobra.Command {
	var opts struct {
		key       recoveryKeyOptions
		selection RestoreSelection
		force     bool
	}
	cmd := &cobra.Command{
		Use:   "restore <backup-id>",
		Short: "Restore Arcane from a system backup",
		Long: `Without a file flag, restore replaces the whole Arcane database and configuration with the backup and
restarts Arcane. Changes made since the backup are lost.

With --path, --search or --all-files only project files are restored, over the current ones, and Arcane keeps
running. "arcane-cli admin backups browse" lists the files. These also work with --agent, for a backup that
another agent keeps.

Arcane takes a safety backup first in both cases.`,
		Example: `  arcane-cli admin backups restore 1a2b3c4d
  arcane-cli admin backups restore 1a2b3c4d --path demo/compose.yaml`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, backup, err := resolveSystemBackup(cmd, args[0])
			if err != nil {
				return err
			}
			if !opts.selection.Selected() && c.EnvID() != "0" {
				return errors.New("only the Arcane server itself can be restored in full; use --path, --search or --all-files to restore files on an agent")
			}

			label := fmt.Sprintf("Overwrite the current project files with %s from backup %s (%s)?", &opts.selection, ShortID(backup.ID), output.Time(backup.CreatedAt))
			if !opts.selection.Selected() {
				if !opts.force {
					output.Warning(
						"Restoring backup %s will OVERWRITE the current Arcane database and configuration, then restart Arcane. Changes made since %s are lost.",
						ShortID(backup.ID), output.Time(backup.CreatedAt),
					)
				}
				label = "Are you absolutely sure you want to restore this backup?"
			}
			confirmed, confirmErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: label, Force: opts.force})
			if confirmErr != nil || !confirmed {
				return confirmErr
			}

			recoveryKey, err := opts.key.readOrPrompt(cmd, c)
			if err != nil {
				return err
			}
			spec := cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.BackupAction(c.EnvID(), backup.ID, "restore"),
				Body:           types.RestoreSystemBackupFilesRequest{RecoveryKey: recoveryKey},
				FailureMessage: "failed to restore backup",
				Timeout:        30 * time.Minute,
				Render: func(types.MessageResponse) error {
					output.Success("Restore of backup %s started", ShortID(backup.ID))
					output.Warning("Arcane restarts while the restore is applied; the server may be unavailable for a short time.")
					return nil
				},
			}
			if opts.selection.Selected() {
				spec.Path = clitypes.BackupAction(c.EnvID(), backup.ID, "restorefiles")
				spec.Body = types.RestoreSystemBackupFilesRequest{
					RecoveryKey:            recoveryKey,
					BackupRestoreSelection: opts.selection.Request(),
				}
				spec.FailureMessage = "failed to restore backup files"
				spec.Render = func(types.MessageResponse) error {
					output.Success("Restored %s from backup %s", &opts.selection, ShortID(backup.ID))
					output.Info("The previous files are in the safety backup at the top of `arcane-cli admin backups list`")
					return nil
				}
			}
			return cmdutil.Run(cmd, c, spec)
		},
	}
	opts.selection.AddFlags(cmd)
	opts.key.addFlags(cmd)
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return cmd
}

func newUploadCmd() *cobra.Command {
	var opts struct {
		remoteDestination string
		key               recoveryKeyOptions
	}
	cmd := &cobra.Command{
		Use:          "upload <backup-id>",
		Short:        "Upload an Arcane system backup to a remote destination",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, backup, err := resolveSystemBackup(cmd, args[0])
			if err != nil {
				return err
			}
			resolved, err := ResolveRemoteDestination(cmd, c, opts.remoteDestination)
			if err != nil {
				return err
			}
			recoveryKey, err := opts.key.read(cmd)
			if err != nil {
				return err
			}

			req := types.UploadSystemBackupRequest{
				S3DestinationID: resolved.ID,
				RecoveryKey:     recoveryKey,
			}

			c.SetTimeout(30 * time.Minute)
			run, err := c.DoJSON[types.SystemBackupRun](cmd.Context(), http.MethodPost, clitypes.BackupUpload(c.EnvID(), backup.ID), req)
			if err != nil {
				return fmt.Errorf("failed to upload backup: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(run)
			}

			output.Success("Backup %s uploaded to %s", ShortID(run.ID), resolved.Name)
			return nil
		},
	}
	cmd.Flags().StringVar(&opts.remoteDestination, "s3-destination", "", "Remote destination name or ID to upload to")
	opts.key.addFlags(cmd)
	_ = cmd.MarkFlagRequired("s3-destination")
	return cmd
}

func newDiscoverCmd() *cobra.Command {
	var opts struct {
		remoteDestination string
		key               recoveryKeyOptions
		local             bool
	}
	cmd := &cobra.Command{
		Use:          "discover",
		Short:        "Discover Arcane system backups in local storage or a remote destination",
		Long:         `Discover scans local backup storage or a remote destination and imports records for backups this Arcane instance does not know, such as after its data volume was lost.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, err := ResolveRemoteDestination(cmd, c, opts.remoteDestination)
			if err != nil {
				return err
			}
			recoveryKey, err := opts.key.read(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[int]{
				Method: http.MethodPost,
				Path:   clitypes.BackupsDiscover(),
				Body: types.DiscoverSystemBackupsRequest{
					Destination:     kit.Ternary(opts.local, types.SystemBackupDestinationLocal, types.SystemBackupDestinationS3),
					S3DestinationID: resolved.ID,
					RecoveryKey:     recoveryKey,
				},
				FailureMessage: "failed to discover backups",
				Render: func(data int) error {
					PrintDiscovered(data, nil)
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.remoteDestination, "s3-destination", "", "Remote destination name or ID to search")
	cmd.Flags().BoolVar(&opts.local, "local", false, "Search local backup storage instead of a remote destination")
	opts.key.addFlags(cmd)
	cmd.MarkFlagsOneRequired("s3-destination", "local")
	cmd.MarkFlagsMutuallyExclusive("s3-destination", "local")
	return cmd
}

func newPoliciesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "policies",
		Aliases:      []string{"policy"},
		Short:        "Show Arcane system backup policies",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE:         runPoliciesList,
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:          "list",
			Aliases:      []string{"ls"},
			Short:        "List Arcane system backup policies",
			Args:         cobra.NoArgs,
			SilenceUsage: true,
			RunE:         runPoliciesList,
		},
		newPoliciesCreateCmd(),
		newPoliciesUpdateCmd(),
		newPoliciesDeleteCmd(),
	)
	return cmd
}

func runPoliciesList(cmd *cobra.Command, _ []string) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}

	result, err := c.DoJSON[types.SystemBackupPolicyCollection](cmd.Context(), http.MethodGet, clitypes.BackupsPolicies(), nil)
	if err != nil {
		return fmt.Errorf("failed to get backup policies: %w", err)
	}

	if cmdutil.JSONOutputEnabled(cmd) {
		return cmdutil.PrintJSON(result)
	}

	return renderSystemPolicies(cmd, c, result)
}

func newPoliciesCreateCmd() *cobra.Command {
	var (
		opts  policyOptions
		scope scopeOptions
	)
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Schedule Arcane system backups",
		Example: `  arcane-cli admin backups policies create --schedule "0 3 * * *"
  arcane-cli admin backups policies create --schedule "0 3 * * 0" --s3-destination offsite --local=false --target edge1`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			policies, _, err := currentSystemPolicies(cmd, c)
			if err != nil {
				return err
			}
			policy := types.UpdateSystemBackupPolicy{UpdateBackupPolicy: opts.newPolicy()}
			if applyErr := opts.applyFlags(cmd, c, &policy.UpdateBackupPolicy); applyErr != nil {
				return applyErr
			}
			if applyErr := scope.applyAgents(cmd, c, &policy); applyErr != nil {
				return applyErr
			}
			return saveSystemPolicies(cmd, c, "Backup policy created", append(policies, policy))
		},
	}
	opts.addFlags(cmd)
	scope.addFlags(cmd, "target", "agents", "Agent to include or leave out, by name or ID")
	_ = cmd.MarkFlagRequired("schedule")
	return cmd
}

func newPoliciesDeleteCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          "delete <policy-id>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete an Arcane system backup policy",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			policies, ids, err := currentSystemPolicies(cmd, c)
			if err != nil {
				return err
			}
			index, err := FindPolicy(ids, args[0])
			if err != nil {
				return err
			}
			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: DeletePolicyPrompt(policies[index].UpdateBackupPolicy),
				Force: force,
			})
			if err != nil || !confirmed {
				return err
			}
			return saveSystemPolicies(cmd, c, "Backup policy deleted", slices.Delete(policies, index, index+1))
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")
	return cmd
}

func newPoliciesUpdateCmd() *cobra.Command {
	var opts policiesUpdateOptions
	cmd := &cobra.Command{
		Use:   "update [policy-id]",
		Short: "Update Arcane system backup policies",
		Example: `  arcane-cli admin backups policies update --enabled --schedule "0 3 * * *" --retention 14
  arcane-cli admin backups policies update 1a2b3c4d --enabled=false`,
		Long: `Update a system backup policy with flags: the current policies are fetched, the targeted
policy is modified, and the whole set is saved back. A new policy is created when none exist.
Alternatively, --file replaces all policies with those in a JSON file, such as the output of
"policies list --json"; policies left out of the file are deleted.`,
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			if len(args) == 1 {
				if opts.id != "" && opts.id != args[0] {
					return errors.New("pass the policy ID once, as an argument or with --policy-id")
				}
				if opts.file != "" {
					return errors.New("--file replaces every policy and cannot be combined with a policy ID")
				}
				opts.id = args[0]
			}
			if !FlagsChanged(cmd) {
				return errors.New(NothingToChange)
			}

			var req types.UpdateSystemBackupPolicies
			if opts.file != "" {
				req, err = readPoliciesFile[types.UpdateSystemBackupPolicies](cmd, opts.file)
			} else {
				req, err = opts.requestFromFlags(cmd, c)
			}
			if err != nil {
				return err
			}

			return saveSystemPolicies(cmd, c, "Backup policies updated", req.Policies)
		},
	}
	cmd.Flags().StringVar(&opts.file, "file", "", "Path to a JSON file with the full policies payload (use - for stdin); replaces all policies")
	cmd.Flags().StringVar(&opts.id, "policy-id", "", "Same as the policy-id argument")
	cmd.Flags().BoolVar(&opts.enabled, "enabled", false, "Enable the policy")
	cmd.Flags().StringVar(&opts.schedule, "schedule", "", "Cron schedule for automatic backups")
	cmd.Flags().IntVar(&opts.retention, "retention", 0, "Number of backups to retain (0 keeps all)")
	cmd.Flags().BoolVar(&opts.local, "local", false, "Store backups in the local repository")
	cmd.Flags().BoolVar(&opts.s3, "s3", false, "Store backups in the remote destination")
	cmd.Flags().StringVar(&opts.remoteDestination, "s3-destination", "", "Remote destination name or ID (implies --s3)")
	opts.scope.addFlags(cmd, "target", "agents", "Agent to include or leave out, by name or ID")
	cmd.PreRunE = func(cmd *cobra.Command, _ []string) error {
		if !cmd.Flags().Changed("file") {
			return nil
		}
		for _, name := range []string{"policy-id", "enabled", "schedule", "retention", "local", "s3", "s3-destination", "selection", "target"} {
			if cmd.Flags().Changed(name) {
				return fmt.Errorf("--file cannot be combined with --%s", name)
			}
		}
		return nil
	}
	return cmd
}

func newRecoveryKeyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "recovery",
		Short: "Manage the Arcane system backup recovery key",
	}
	cmd.AddCommand(newRecoveryKeyGenerateCmd())
	cmd.AddCommand(newRecoveryKeySetCmd())
	cmd.AddCommand(newRecoveryKeyVerifyCmd())
	return cmd
}

func newRecoveryKeyGenerateCmd() *cobra.Command {
	var opts struct {
		save bool
	}
	cmd := &cobra.Command{
		Use:          "generate",
		Short:        "Generate a new Arcane system backup recovery key",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			result, err := c.DoJSON[types.SystemBackupRecoveryKey](cmd.Context(), http.MethodPost, clitypes.BackupsRecoveryKeyGenerate(), nil)
			if err != nil {
				return fmt.Errorf("failed to generate recovery key: %w", err)
			}

			jsonMode := cmdutil.JSONOutputEnabled(cmd)
			if !jsonMode {
				output.Header("Generated Recovery Key")
				_, _ = fmt.Fprintf(output.Stdout(), "\n%s\n", result.RecoveryKey)
				output.Warning("Store this recovery key somewhere safe. Backups encrypted with it cannot be restored without it.")
			}

			save := opts.save
			if !save && cmdutil.AllowPrompt(cmd) {
				save, err = cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: "Store this recovery key on the server now? It replaces the key saved there, if any."})
				if err != nil {
					return err
				}
			}
			if !save {
				if jsonMode {
					return cmdutil.PrintJSON(result)
				}
				output.Info("To save it on the server later, run `arcane-cli admin backups recovery set`")
				return nil
			}
			storeRequest := types.SystemBackupRecoveryKey{RecoveryKey: result.RecoveryKey}
			if _, storeErr := c.DoJSON[types.SystemBackupRecoveryKeyStatus](cmd.Context(), http.MethodPut, clitypes.BackupsRecoveryKey(), storeRequest); storeErr != nil {
				return fmt.Errorf("failed to store recovery key: %w", storeErr)
			}
			if jsonMode {
				return cmdutil.PrintJSON(result)
			}
			output.Success("Recovery key saved on the server")
			return nil
		},
	}
	cmd.Flags().BoolVar(&opts.save, "save", false, "Store the generated recovery key on the server")
	return cmd
}

func newRecoveryKeySetCmd() *cobra.Command {
	var key recoveryKeyOptions
	cmd := &cobra.Command{
		Use:   "set",
		Short: "Configure the Arcane system backup recovery key",
		Long: `Save a recovery key on the server. It is prompted for when no flag is set.

A new key replaces the saved one, and the stored backups that open with the saved key are changed to open
with the new one. Keep a copy of the key outside Arcane.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			recoveryKey, err := key.read(cmd)
			if err != nil {
				return err
			}
			if recoveryKey == "" {
				if recoveryKey, err = output.Secret(cmd.Context(), cmd.InOrStdin(), cmd.ErrOrStderr(), "Recovery key", "recovery-key"); err != nil {
					return fmt.Errorf("failed to read recovery key: %w", err)
				}
			}
			if recoveryKey == "" {
				return errors.New("recovery key is required; use --recovery-key-file")
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			status, err := c.DoJSON[types.SystemBackupRecoveryKeyStatus](cmd.Context(), http.MethodPut, clitypes.BackupsRecoveryKey(), types.SystemBackupRecoveryKey{RecoveryKey: recoveryKey})
			if err != nil {
				return fmt.Errorf("failed to set recovery key: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(status)
			}

			output.Success("Recovery key saved on the server")
			output.Info("Run `arcane-cli admin backups discover --local` to list backups that are already in local storage")
			return nil
		},
	}
	key.addFlags(cmd)
	return cmd
}

func (opts *policyOptions) addFlags(cmd *cobra.Command) {
	cmd.Flags().StringVar(&opts.schedule, "schedule", "", "Cron schedule for automatic backups")
	cmd.Flags().BoolVar(&opts.enabled, "enabled", true, "Enable the policy")
	cmd.Flags().IntVar(&opts.retention, "retention", 7, "Number of backups to retain (0 keeps all)")
	cmd.Flags().BoolVar(&opts.local, "local", true, "Store backups in the local repository")
	cmd.Flags().BoolVar(&opts.s3, "s3", false, "Store backups in the remote destination")
	cmd.Flags().StringVar(&opts.remoteDestination, "s3-destination", "", "Remote destination name or ID (implies --s3)")
}

func (opts *policyOptions) newPolicy() types.UpdateBackupPolicy {
	return types.UpdateBackupPolicy{
		Enabled:        opts.enabled,
		RetentionCount: opts.retention,
		LocalEnabled:   opts.local,
	}
}

func (opts *policyOptions) applyFlags(cmd *cobra.Command, c *client.Client, target *types.UpdateBackupPolicy) error {
	if cmd.Flags().Changed("enabled") {
		target.Enabled = opts.enabled
	}
	if cmd.Flags().Changed("schedule") {
		target.Schedule = opts.schedule
	}
	if cmd.Flags().Changed("retention") {
		target.RetentionCount = opts.retention
	}
	if cmd.Flags().Changed("stop-containers") {
		target.StopContainers = opts.stopContainers
	}
	if cmd.Flags().Changed("local") {
		target.LocalEnabled = opts.local
	}
	if cmd.Flags().Changed("s3") {
		target.S3Enabled = opts.s3
	}
	if cmd.Flags().Changed("s3-destination") {
		resolved, err := ResolveRemoteDestination(cmd, c, opts.remoteDestination)
		if err != nil {
			return err
		}
		target.S3DestinationID = resolved.ID
		if !cmd.Flags().Changed("s3") {
			target.S3Enabled = true
		}
	}
	return nil
}

func (scope *scopeOptions) addFlags(cmd *cobra.Command, name, plural, usage string) {
	cmdutil.EnumVarP(cmd, cmd.Flags(), &scope.mode, "selection", "", "", "Which "+plural+" to back up: all, only the listed ones, or all but the listed ones",
		types.SystemVolumeSelectionAll, types.SystemVolumeSelectionAllowlist, types.SystemVolumeSelectionBlocklist)
	cmd.Flags().StringArrayVar(&scope.names, name, nil, usage+" (repeatable; replaces the list; implies --selection allowlist)")
}

func (scope *scopeOptions) apply(flag string, currentMode types.SystemVolumeSelectionMode, current, listed []string) (types.SystemVolumeSelectionMode, []string, error) {
	mode := cmp.Or(scope.mode, currentMode, types.SystemVolumeSelectionAll)
	if len(listed) == 0 {
		listed = current
	} else if scope.mode == "" && mode == types.SystemVolumeSelectionAll {
		mode = types.SystemVolumeSelectionAllowlist
	}
	switch {
	case mode != types.SystemVolumeSelectionAll && len(listed) == 0:
		return mode, nil, fmt.Errorf("--selection %s needs at least one --%s", mode, flag)
	case mode == types.SystemVolumeSelectionAll && len(scope.names) > 0:
		return mode, nil, fmt.Errorf("--%s cannot be combined with --selection all", flag)
	case mode == types.SystemVolumeSelectionAll:
		return mode, nil, nil
	}
	return mode, listed, nil
}

func (scope *scopeOptions) applyAgents(cmd *cobra.Command, c *client.Client, policy *types.UpdateSystemBackupPolicy) error {
	agents, err := resolveBackupAgents(cmd, c, scope.names)
	if err != nil {
		return err
	}
	policy.SelectionMode, policy.EnvironmentIDs, err = scope.apply("target", policy.SelectionMode, policy.EnvironmentIDs, agents)
	return err
}

func scopeText(mode types.SystemVolumeSelectionMode, names []string) string {
	switch mode {
	case types.SystemVolumeSelectionAllowlist:
		return cmp.Or(strings.Join(names, ", "), "none")
	case types.SystemVolumeSelectionBlocklist:
		return strings.TrimSuffix("all but "+strings.Join(names, ", "), " but ")
	}
	return "all"
}

func renderSystemPolicies(cmd *cobra.Command, c *client.Client, collection types.SystemBackupPolicyCollection) error {
	output.Header("System Backup Policies")
	output.KeyValue("Recovery Key", kit.Ternary(collection.RecoveryKeyStored, "Saved on the server", "Not configured; run `arcane-cli admin backups recovery generate`"))

	names := map[string]string{}
	if slices.ContainsFunc(collection.Policies, func(policy types.SystemBackupPolicy) bool { return len(policy.EnvironmentIDs) > 0 }) {
		options, err := c.DoJSON[[]types.SystemBackupOption](cmd.Context(), http.MethodGet, clitypes.BackupsOptions(), nil)
		if err != nil {
			return fmt.Errorf("failed to list agents: %w", err)
		}
		for _, option := range options {
			names[option.ID] = option.Name
		}
	}
	rows := make([][]string, len(collection.Policies))
	for i, policy := range collection.Policies {
		agents := make([]string, len(policy.EnvironmentIDs))
		for j, id := range policy.EnvironmentIDs {
			agents[j] = cmp.Or(names[id], id)
		}
		rows[i] = []string{
			ShortID(policy.ID),
			kit.Ternary(policy.Enabled, "Yes", "No"),
			policy.Schedule,
			kit.Ternary(policy.RetentionCount == 0, "all", strconv.Itoa(policy.RetentionCount)),
			policyStorage(policy.LocalEnabled, policy.S3Enabled, policy.S3DestinationName),
			scopeText(policy.SelectionMode, agents),
			lastRunText(policy.LastRun),
		}
	}
	return cmdutil.PrintTable(cmd, []string{"ID", "ENABLED", "SCHEDULE", "KEEP", "STORED IN", "AGENTS", "LAST RUN"}, rows, cmdutil.TableSummary{Resource: "backup policies"})
}

func policyStorage(local, s3 bool, s3Name string) string {
	remote := kit.Ternary(local, types.SystemBackupDestinationLocalS3, types.SystemBackupDestinationS3)
	return StoredIn(kit.Ternary(s3, remote, types.SystemBackupDestinationLocal), s3Name)
}

func lastRunText(run *types.SystemBackupRun) string {
	if run == nil {
		return "never"
	}
	return fmt.Sprintf("%s (%s)", output.Time(run.CreatedAt), run.Status)
}

func DeletePrompt(backup *types.SystemVolumeBackupHistoryEntry) string {
	return fmt.Sprintf("Delete the backup of %s from %s? Its copies (%s) are deleted for good.",
		backup.ResourceName, output.Time(backup.CreatedAt), StoredIn(backup.Destination, backup.S3DestinationName))
}

func DeletePolicyPrompt(policy types.UpdateBackupPolicy) string {
	return fmt.Sprintf("Delete policy %s (%s)? Its scheduled backups stop, and the backups it made are deleted once the unmanaged backup retention has passed.",
		ShortID(policy.ID), policy.Schedule)
}

func PrintActivity(activityID, agent string) {
	if activityID != "" {
		output.Info("Follow it with `arcane-cli activities get %s --agent %s`", activityID, agent)
	}
}

func PrintDiscovered(count int, failures []string) {
	if count == 0 {
		output.Info("No new backups found")
	} else {
		output.Success("Found and added %s", output.Count(count, "backups"))
	}
	for _, failure := range failures {
		output.Warning("%s", failure)
	}
}

func readPoliciesFile[T any](cmd *cobra.Command, path string) (T, error) {
	var req T
	data, err := cmdutil.ReadInput(cmd, path, "policies file")
	if err != nil {
		return req, err
	}
	if err = json.Unmarshal(data, &req); err != nil {
		return req, fmt.Errorf("failed to parse policies file: %w", err)
	}
	return req, nil
}

func currentSystemPolicies(cmd *cobra.Command, c *client.Client) ([]types.UpdateSystemBackupPolicy, []string, error) {
	current, err := c.DoJSON[types.SystemBackupPolicyCollection](cmd.Context(), http.MethodGet, clitypes.BackupsPolicies(), nil)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get current backup policies: %w", err)
	}
	policies := make([]types.UpdateSystemBackupPolicy, len(current.Policies))
	ids := make([]string, len(current.Policies))
	for i, p := range current.Policies {
		ids[i] = p.ID
		policies[i] = types.UpdateSystemBackupPolicy{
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
	}
	return policies, ids, nil
}

func saveSystemPolicies(cmd *cobra.Command, c *client.Client, done string, policies []types.UpdateSystemBackupPolicy) error {
	result, err := c.DoJSON[types.SystemBackupPolicyCollection](cmd.Context(), http.MethodPut, clitypes.BackupsPolicies(), types.UpdateSystemBackupPolicies{Policies: policies})
	if err != nil {
		return fmt.Errorf("failed to save backup policies: %w", err)
	}
	if cmdutil.JSONOutputEnabled(cmd) {
		return cmdutil.PrintJSON(result)
	}
	output.Success("%s", done)
	return renderSystemPolicies(cmd, c, result)
}

func (opts *policiesUpdateOptions) requestFromFlags(cmd *cobra.Command, c *client.Client) (types.UpdateSystemBackupPolicies, error) {
	policies, ids, err := currentSystemPolicies(cmd, c)
	if err != nil {
		return types.UpdateSystemBackupPolicies{}, err
	}
	var index int
	if len(policies) == 0 && opts.id == "" {
		if !cmd.Flags().Changed("schedule") {
			return types.UpdateSystemBackupPolicies{}, errors.New("--schedule is required when creating a new backup policy")
		}
		// New policies default to local storage unless --local was set explicitly.
		policies = append(policies, types.UpdateSystemBackupPolicy{
			UpdateBackupPolicy: types.UpdateBackupPolicy{LocalEnabled: true},
		})
	} else if index, err = FindPolicy(ids, opts.id); err != nil {
		return types.UpdateSystemBackupPolicies{}, fmt.Errorf("%w; run `arcane-cli admin backups policies` and pass the policy ID", err)
	}
	if applyErr := opts.applyFlags(cmd, c, &policies[index].UpdateBackupPolicy); applyErr != nil {
		return types.UpdateSystemBackupPolicies{}, applyErr
	}
	return types.UpdateSystemBackupPolicies{Policies: policies}, opts.scope.applyAgents(cmd, c, &policies[index])
}
