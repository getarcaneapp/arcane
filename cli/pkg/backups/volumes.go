package backups

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type volumePolicyOptions struct {
	scope scopeOptions
	policyOptions
	ignoreAnonymous bool
}

func newVolumesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "volumes",
		Aliases: []string{"volume"},
		Short:   "Manage backups that cover many volumes",
		Long: `Back up all or selected volumes on the Arcane server's own Docker host. A volume that has its own enabled
backup policy is skipped. For one volume, or a volume on another agent, see "arcane-cli volumes backups".`,
	}
	cmd.AddCommand(
		newVolumesPoliciesCmd(),
		newVolumesOptionsCmd(),
		newVolumesRunCmd(),
	)
	return cmd
}

func newVolumesPoliciesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "policies",
		Aliases: []string{"policy"},
		Short:   "Manage the policies that back up many volumes",
	}
	cmd.AddCommand(
		newVolumesPoliciesListCmd(),
		newVolumesPoliciesCreateCmd(),
		newVolumesPoliciesUpdateCmd(),
		newVolumesPoliciesDeleteCmd(),
	)
	return cmd
}

func newVolumesPoliciesListCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List the policies that back up many volumes",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			result, err := c.DoJSON[types.SystemVolumeBackupPolicyCollection](cmd.Context(), http.MethodGet, clitypes.BackupsVolumesConfig(), nil)
			if err != nil {
				return fmt.Errorf("failed to get volume backup policies: %w", err)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(result)
			}
			return renderVolumePolicies(cmd, result)
		},
	}
}

func newVolumesPoliciesCreateCmd() *cobra.Command {
	var opts volumePolicyOptions
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Schedule backups of all or selected volumes",
		Example: `  arcane-cli admin backups volumes policies create --schedule "0 2 * * *"
  arcane-cli admin backups volumes policies create --schedule "0 2 * * *" --volume app-data --volume db-data
  arcane-cli admin backups volumes policies create --schedule "0 2 * * *" --selection blocklist --volume cache`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			policies, _, err := currentVolumePolicies(cmd, c)
			if err != nil {
				return err
			}
			policy := types.UpdateSystemVolumeBackupPolicy{
				UpdateBackupPolicy: opts.newPolicy(),
				IgnoreAnonymous:    opts.ignoreAnonymous,
			}
			if applyErr := opts.apply(cmd, c, &policy); applyErr != nil {
				return applyErr
			}
			return saveVolumePolicies(cmd, c, "Volume backup policy created", append(policies, policy))
		},
	}
	opts.addPolicyFlags(cmd)
	_ = cmd.MarkFlagRequired("schedule")
	return cmd
}

func newVolumesPoliciesUpdateCmd() *cobra.Command {
	var (
		opts volumePolicyOptions
		file string
	)
	cmd := &cobra.Command{
		Use:   "update [policy-id]",
		Short: "Update a policy that backs up many volumes",
		Long: `Change one policy. The policy ID can be left out when there is a single policy.

--file replaces every policy instead. It takes the output of "policies list --json"; policies left out of
the file are deleted.`,
		Example: `  arcane-cli admin backups volumes policies update --retention 30
  arcane-cli admin backups volumes policies update 1a2b3c4d --enabled=false
  arcane-cli admin backups volumes policies list --json > policies.json
  arcane-cli admin backups volumes policies update --file policies.json`,
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			if file != "" {
				if len(args) > 0 {
					return errors.New("--file replaces every policy and cannot be combined with a policy ID")
				}
				replacement, readErr := readPoliciesFile[types.UpdateSystemVolumeBackupPolicies](cmd, file)
				if readErr != nil {
					return readErr
				}
				return saveVolumePolicies(cmd, c, "Volume backup policies replaced", replacement.Policies)
			}
			if !FlagsChanged(cmd) {
				return errors.New(NothingToChange)
			}

			policies, ids, err := currentVolumePolicies(cmd, c)
			if err != nil {
				return err
			}
			id := ""
			if len(args) == 1 {
				id = args[0]
			}
			index, err := FindPolicy(ids, id)
			if err != nil {
				return err
			}
			if applyErr := opts.apply(cmd, c, &policies[index]); applyErr != nil {
				return applyErr
			}
			return saveVolumePolicies(cmd, c, "Volume backup policy updated", policies)
		},
	}
	opts.addPolicyFlags(cmd)
	cmd.Flags().StringVar(&file, "file", "", "Path to a JSON file with every policy (use - for stdin)")
	for _, name := range []string{"schedule", "enabled", "retention", "local", "s3", "s3-destination", "stop-containers", "ignore-anonymous", "selection", "volume"} {
		cmd.MarkFlagsMutuallyExclusive("file", name)
	}
	return cmd
}

func newVolumesPoliciesDeleteCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          "delete <policy-id>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete a policy that backs up many volumes",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			policies, ids, err := currentVolumePolicies(cmd, c)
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
			return saveVolumePolicies(cmd, c, "Volume backup policy deleted", slices.Delete(policies, index, index+1))
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")
	return cmd
}

func newVolumesOptionsCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "options",
		Short:        "List the volumes a policy can select",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			options, err := volumeBackupOptions(cmd, c)
			if err != nil {
				return err
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(options)
			}
			rows := make([][]string, len(options))
			for i, option := range options {
				rows[i] = []string{option.Name, kit.Ternary(option.Anonymous, "Yes", "No"), kit.Ternary(option.Available, "Yes", "No")}
			}
			return cmdutil.PrintTable(cmd, []string{"NAME", "ANONYMOUS", "AVAILABLE"}, rows, cmdutil.TableSummary{Resource: "volumes"})
		},
	}
}

func newVolumesRunCmd() *cobra.Command {
	var opts struct {
		remoteDestination string
		scope             scopeOptions
		local             bool
		stopContainers    bool
		ignoreAnonymous   bool
	}
	cmd := &cobra.Command{
		Use:   "run [policy-id]",
		Short: "Back up many volumes now",
		Long: `Back up the volumes a policy selects, or choose them with flags.

Without a policy ID or flags, every volume that has a name is backed up to local storage. --s3-destination
alone stores the backups remotely, and --local together with --s3-destination stores them in both.`,
		Example: `  arcane-cli admin backups volumes run
  arcane-cli admin backups volumes run 1a2b3c4d
  arcane-cli admin backups volumes run --volume app-data --volume db-data --s3-destination offsite`,
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			var request types.RunSystemVolumeBackupsRequest
			if len(args) == 1 {
				if FlagsChanged(cmd) {
					return errors.New("a policy decides what to back up and where; leave out the flags or the policy ID")
				}
				policies, ids, policiesErr := currentVolumePolicies(cmd, c)
				if policiesErr != nil {
					return policiesErr
				}
				index, findErr := FindPolicy(ids, args[0])
				if findErr != nil {
					return findErr
				}
				request.PolicyID = policies[index].ID
			} else {
				destination, resolveErr := ResolveRemoteDestination(cmd, c, opts.remoteDestination)
				if resolveErr != nil {
					return resolveErr
				}
				if namesErr := checkVolumeNames(cmd, c, opts.scope.names); namesErr != nil {
					return namesErr
				}
				mode, names, scopeErr := opts.scope.apply("volume", types.SystemVolumeSelectionAll, nil, opts.scope.names)
				if scopeErr != nil {
					return scopeErr
				}
				remote := kit.Ternary(opts.local, types.SystemBackupDestinationLocalS3, types.SystemBackupDestinationS3)
				request.Custom = &types.SystemVolumeBackupCustomRun{
					Destination:     kit.Ternary(destination.ID == "", types.SystemBackupDestinationLocal, remote),
					S3DestinationID: destination.ID,
					SelectionMode:   mode,
					VolumeNames:     names,
					StopContainers:  opts.stopContainers,
					IgnoreAnonymous: opts.ignoreAnonymous,
				}
			}

			accepted, err := c.DoJSON[types.BackupRunAccepted](cmd.Context(), http.MethodPost, clitypes.BackupsVolumesRun(), request)
			if err != nil {
				return fmt.Errorf("failed to run volume backups: %w", err)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(accepted)
			}
			output.Success("Volume backups started")
			PrintActivity(accepted.ActivityID, "0")
			return nil
		},
	}
	opts.scope.addFlags(cmd, "volume", "volumes", "Volume to include or leave out")
	cmd.Flags().StringVar(&opts.remoteDestination, "s3-destination", "", "Remote destination name or ID")
	cmd.Flags().BoolVar(&opts.local, "local", false, "Also keep a local copy when backing up to a remote destination")
	cmd.Flags().BoolVar(&opts.stopContainers, "stop-containers", false, "Stop the containers that use a volume while it is backed up")
	cmd.Flags().BoolVar(&opts.ignoreAnonymous, "ignore-anonymous", true, "Skip volumes without a name of their own")
	return cmd
}

func (opts *volumePolicyOptions) addPolicyFlags(cmd *cobra.Command) {
	opts.addFlags(cmd)
	cmd.Flags().BoolVar(&opts.stopContainers, "stop-containers", false, "Stop the containers that use a volume while it is backed up")
	cmd.Flags().BoolVar(&opts.ignoreAnonymous, "ignore-anonymous", true, "Skip volumes without a name of their own")
	opts.scope.addFlags(cmd, "volume", "volumes", "Volume to include or leave out")
}

func (opts *volumePolicyOptions) apply(cmd *cobra.Command, c *client.Client, policy *types.UpdateSystemVolumeBackupPolicy) error {
	if err := opts.applyFlags(cmd, c, &policy.UpdateBackupPolicy); err != nil {
		return err
	}
	if cmd.Flags().Changed("ignore-anonymous") {
		policy.IgnoreAnonymous = opts.ignoreAnonymous
	}
	if err := checkVolumeNames(cmd, c, opts.scope.names); err != nil {
		return err
	}
	var err error
	policy.SelectionMode, policy.VolumeNames, err = opts.scope.apply("volume", policy.SelectionMode, policy.VolumeNames, opts.scope.names)
	return err
}

func volumeBackupOptions(cmd *cobra.Command, c *client.Client) ([]types.SystemVolumeBackupOption, error) {
	options, err := c.DoJSON[[]types.SystemVolumeBackupOption](cmd.Context(), http.MethodGet, clitypes.BackupsVolumesOptions(), nil)
	if err != nil {
		return nil, fmt.Errorf("failed to list volumes: %w", err)
	}
	return options, nil
}

func checkVolumeNames(cmd *cobra.Command, c *client.Client, names []string) error {
	if len(names) == 0 {
		return nil
	}
	options, err := volumeBackupOptions(cmd, c)
	if err != nil {
		return err
	}
	for _, name := range names {
		if !slices.ContainsFunc(options, func(option types.SystemVolumeBackupOption) bool { return option.Name == name }) {
			return fmt.Errorf("volume %q not found; run `arcane-cli admin backups volumes options`", name)
		}
	}
	return nil
}

func currentVolumePolicies(cmd *cobra.Command, c *client.Client) ([]types.UpdateSystemVolumeBackupPolicy, []string, error) {
	current, err := c.DoJSON[types.SystemVolumeBackupPolicyCollection](cmd.Context(), http.MethodGet, clitypes.BackupsVolumesConfig(), nil)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get volume backup policies: %w", err)
	}
	policies := make([]types.UpdateSystemVolumeBackupPolicy, len(current.Policies))
	ids := make([]string, len(current.Policies))
	for i, policy := range current.Policies {
		ids[i] = policy.ID
		policies[i] = types.UpdateSystemVolumeBackupPolicy{
			SelectionMode:   policy.SelectionMode,
			VolumeNames:     policy.VolumeNames,
			IgnoreAnonymous: policy.IgnoreAnonymous,
			UpdateBackupPolicy: types.UpdateBackupPolicy{
				ID:              policy.ID,
				Enabled:         policy.Enabled,
				Schedule:        policy.Schedule,
				RetentionCount:  policy.RetentionCount,
				StopContainers:  policy.StopContainers,
				LocalEnabled:    policy.LocalEnabled,
				S3Enabled:       policy.S3Enabled,
				S3DestinationID: policy.S3DestinationID,
			},
		}
	}
	return policies, ids, nil
}

func saveVolumePolicies(cmd *cobra.Command, c *client.Client, done string, policies []types.UpdateSystemVolumeBackupPolicy) error {
	result, err := c.DoJSON[types.SystemVolumeBackupPolicyCollection](cmd.Context(), http.MethodPut, clitypes.BackupsVolumesConfig(), types.UpdateSystemVolumeBackupPolicies{Policies: policies})
	if err != nil {
		return fmt.Errorf("failed to save volume backup policies: %w", err)
	}
	if cmdutil.JSONOutputEnabled(cmd) {
		return cmdutil.PrintJSON(result)
	}
	output.Success("%s", done)
	return renderVolumePolicies(cmd, result)
}

func renderVolumePolicies(cmd *cobra.Command, collection types.SystemVolumeBackupPolicyCollection) error {
	rows := make([][]string, len(collection.Policies))
	for i, policy := range collection.Policies {
		volumes := scopeText(policy.SelectionMode, policy.VolumeNames)
		if policy.IgnoreAnonymous && policy.SelectionMode != types.SystemVolumeSelectionAllowlist {
			volumes += " (named only)"
		}
		rows[i] = []string{
			ShortID(policy.ID),
			kit.Ternary(policy.Enabled, "Yes", "No"),
			policy.Schedule,
			kit.Ternary(policy.RetentionCount == 0, "all", strconv.Itoa(policy.RetentionCount)),
			policyStorage(policy.LocalEnabled, policy.S3Enabled, policy.S3DestinationName),
			volumes,
			kit.Ternary(policy.StopContainers, "Yes", "No"),
			lastRunText(policy.LastRun),
		}
	}
	return cmdutil.PrintTable(cmd, []string{"ID", "ENABLED", "SCHEDULE", "KEEP", "STORED IN", "VOLUMES", "STOPS CONTAINERS", "LAST RUN"}, rows, cmdutil.TableSummary{Resource: "volume backup policies"})
}
