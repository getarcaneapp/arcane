package backups

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type projectScopeOptions struct {
	selection       types.SystemVolumeSelectionMode
	volumeSelection types.SystemVolumeSelectionMode
	projects        []string
	volumes         []string
}

func newProjectsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "projects",
		Aliases: []string{"project"},
		Short:   "Manage scheduled backups that cover many projects",
		Long: `Back up all or selected projects of every agent with one policy. A project's own enabled backup policy
replaces these for that project. To back up or restore a single project, see "arcane-cli projects backups".`,
	}
	cmd.AddCommand(
		newProjectsPoliciesCmd(),
		newProjectsOptionsCmd(),
		newProjectsRunCmd(),
		newProjectsDiscoverCmd(),
	)
	return cmd
}

func newProjectsPoliciesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "policies",
		Aliases: []string{"policy"},
		Short:   "Manage the policies that back up many projects",
	}
	cmd.AddCommand(
		newProjectsPoliciesListCmd(),
		newProjectsPoliciesCreateCmd(),
		newProjectsPoliciesUpdateCmd(),
		newProjectsPoliciesDeleteCmd(),
	)
	return cmd
}

func newProjectsPoliciesListCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List the policies that back up many projects",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.GlobalProjectBackupPolicyCollection]{
				Method:         http.MethodGet,
				Path:           clitypes.BackupsProjectsConfig(),
				FailureMessage: "failed to get project backup policies",
				Render:         renderProjectPolicies,
			})
		},
	}
}

func newProjectsPoliciesCreateCmd() *cobra.Command {
	var (
		opts  PolicyOptions
		scope projectScopeOptions
	)
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Schedule backups of all or selected projects",
		Example: `  arcane-cli admin backups projects policies create --schedule "0 3 * * *"
  arcane-cli admin backups projects policies create --schedule "0 3 * * *" --project demo --project edge1:web
  arcane-cli admin backups projects policies create --schedule "0 3 * * *" --volume-selection blocklist --volume demo=cache`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			policies, _, err := currentProjectPolicies(cmd, c)
			if err != nil {
				return err
			}
			settings, err := opts.Apply(cmd, c, NewPolicy())
			if err != nil {
				return err
			}
			policy, err := scope.apply(cmd, c, types.UpdateGlobalProjectBackupPolicy{
				SelectionMode:      types.SystemVolumeSelectionAll,
				VolumeSelection:    types.SystemVolumeSelectionAll,
				UpdateBackupPolicy: settings,
			})
			if err != nil {
				return err
			}
			return saveProjectPolicies(cmd, c, "Project backup policy added", append(policies, policy))
		},
	}
	opts.AddFlags(cmd)
	scope.addFlags(cmd)
	_ = cmd.MarkFlagRequired("schedule")
	return cmd
}

func newProjectsPoliciesUpdateCmd() *cobra.Command {
	var (
		opts  PolicyOptions
		scope projectScopeOptions
		file  string
	)
	cmd := &cobra.Command{
		Use:   "update [policy-id]",
		Short: "Update a policy that backs up many projects",
		Example: `  arcane-cli admin backups projects policies update --retention 30
  arcane-cli admin backups projects policies list --json > policies.json
  arcane-cli admin backups projects policies update --file policies.json`,
		Long: `Change one policy. The policy ID can be left out when there is a single policy.

--file replaces every policy instead. It takes the output of "policies list --json"; policies left out of
the file are removed.`,
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if file != "" && len(args) == 1 {
				return errors.New("--file replaces every policy and cannot be combined with a policy ID")
			}
			if !FlagsChanged(cmd) {
				return errors.New(NothingToChange)
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			if file != "" {
				replacement, readErr := readPoliciesFile[types.UpdateGlobalProjectBackupPolicies](cmd, file)
				if readErr != nil {
					return readErr
				}
				return saveProjectPolicies(cmd, c, "Project backup policies replaced", replacement.Policies)
			}

			policies, ids, err := currentProjectPolicies(cmd, c)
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
			policies[index].UpdateBackupPolicy, err = opts.Apply(cmd, c, policies[index].UpdateBackupPolicy)
			if err != nil {
				return err
			}
			policies[index], err = scope.apply(cmd, c, policies[index])
			if err != nil {
				return err
			}
			return saveProjectPolicies(cmd, c, "Project backup policy updated", policies)
		},
	}
	opts.AddFlags(cmd)
	scope.addFlags(cmd)
	cmd.Flags().StringVar(&file, "file", "", "Path to a JSON file with every policy (use - for stdin)")
	MarkPolicyFileExclusive(cmd, "selection", "project", "volume-selection", "volume")
	return cmd
}

func newProjectsPoliciesDeleteCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          "delete <policy-id>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete a policy that backs up many projects",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			policies, ids, err := currentProjectPolicies(cmd, c)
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
			return saveProjectPolicies(cmd, c, "Project backup policy deleted", slices.Delete(policies, index, index+1))
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")
	return cmd
}

func newProjectsOptionsCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "options",
		Short:        "List the projects and volumes a policy can select",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.GlobalProjectBackupOption]{
				Method:         http.MethodGet,
				Path:           clitypes.BackupsProjectsOptions(),
				FailureMessage: "failed to list projects",
				Render: func(data []types.GlobalProjectBackupOption) error {
					rows := make([][]string, len(data))
					for i, option := range data {
						keys := make([]string, len(option.Volumes))
						for j, volume := range option.Volumes {
							keys[j] = volume.Key
						}
						rows[i] = []string{
							cmp.Or(option.EnvironmentName, option.EnvironmentID),
							option.ID,
							option.Name,
							strings.Join(keys, ", "),
							kit.Ternary(option.Available, "Yes", "No"),
						}
					}
					if len(rows) == 0 {
						output.Info("There are no projects to back up")
						return nil
					}
					return output.Table([]string{"AGENT", "ID", "NAME", "VOLUMES", "AVAILABLE"}, rows)
				},
			})
		},
	}
}

func newProjectsRunCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "run [policy-id]",
		Short:        "Back up the projects a policy selects now",
		Long:         "Back up the projects an enabled policy selects now, as its schedule does. The policy ID can be left out when there is a single policy.",
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			_, ids, err := currentProjectPolicies(cmd, c)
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

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.BackupRunAccepted]{
				Method:         http.MethodPost,
				Path:           clitypes.BackupsProjectsRun(),
				Body:           types.RunGlobalProjectBackupsRequest{PolicyID: ids[index]},
				FailureMessage: "failed to run project backups",
				Render: func(data types.BackupRunAccepted) error {
					output.Success("Project backups started")
					PrintActivity(data.ActivityID, "0")
					return nil
				},
			})
		},
	}
}

func newProjectsDiscoverCmd() *cobra.Command {
	var (
		remoteDestination string
		local             bool
	)
	cmd := &cobra.Command{
		Use:          "discover",
		Short:        "Find project backups in local storage or a remote destination",
		Example:      `  arcane-cli admin backups projects discover --s3-destination offsite`,
		Long:         "Scan a destination for project backups this Arcane instance stored but no longer lists, such as after a system restore. Nothing is deleted.",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			destination, err := ResolveRemoteDestination(cmd, c, remoteDestination)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.DiscoverVolumeBackupsResponse]{
				Method: http.MethodPost,
				Path:   clitypes.BackupsProjectsDiscover(),
				Body: types.DiscoverBackupsRequest{
					Destination:     kit.Ternary(local, types.VolumeBackupDestinationLocal, types.VolumeBackupDestinationS3),
					S3DestinationID: destination.ID,
				},
				FailureMessage: "failed to discover project backups",
				Render: func(data types.DiscoverVolumeBackupsResponse) error {
					PrintDiscovered(data.Count, data.Errors)
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&remoteDestination, "s3-destination", "", "Remote destination name or ID to search")
	cmd.Flags().BoolVar(&local, "local", false, "Search local backup storage instead of a remote destination")
	cmd.MarkFlagsOneRequired("s3-destination", "local")
	cmd.MarkFlagsMutuallyExclusive("s3-destination", "local")
	return cmd
}

func (scope *projectScopeOptions) addFlags(cmd *cobra.Command) {
	modes := []types.SystemVolumeSelectionMode{
		types.SystemVolumeSelectionAll,
		types.SystemVolumeSelectionAllowlist,
		types.SystemVolumeSelectionBlocklist,
	}
	cmdutil.EnumVarP(cmd, cmd.Flags(), &scope.selection, "selection", "", "", "Which projects to back up", modes...)
	cmd.Flags().StringArrayVar(&scope.projects, "project", nil, "Project to include or exclude, as name, ID or agent:project (repeatable; replaces the list; implies an allowlist)")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &scope.volumeSelection, "volume-selection", "", "", "Which volumes of each project to include", modes...)
	cmd.Flags().StringArrayVar(&scope.volumes, "volume", nil, "Volume to include or exclude, as project=key (repeatable; replaces the list; implies a volume allowlist)")
}

func (scope *projectScopeOptions) apply(cmd *cobra.Command, c *client.Client, current types.UpdateGlobalProjectBackupPolicy) (types.UpdateGlobalProjectBackupPolicy, error) {
	projectIDs, volumes := current.ProjectIDs, current.Volumes
	if len(scope.projects)+len(scope.volumes) > 0 {
		options, optionsErr := c.GetJSON[[]types.GlobalProjectBackupOption](cmd.Context(), clitypes.BackupsProjectsOptions())
		if optionsErr != nil {
			return current, fmt.Errorf("failed to list projects: %w", optionsErr)
		}
		if len(scope.projects) > 0 {
			projectIDs = nil
		}
		for _, name := range scope.projects {
			option, matchErr := matchProject(options.Data, name)
			if matchErr != nil {
				return current, matchErr
			}
			projectIDs = append(projectIDs, option.EnvironmentID+":"+option.ID)
		}
		if len(scope.volumes) > 0 {
			volumes = nil
		}
		for _, value := range scope.volumes {
			name, key, found := strings.Cut(value, "=")
			if !found || key == "" {
				return current, fmt.Errorf("invalid --volume %q: expected project=key", value)
			}
			option, matchErr := matchProject(options.Data, name)
			if matchErr != nil {
				return current, matchErr
			}
			if !slices.ContainsFunc(option.Volumes, func(volume types.ProjectVolume) bool { return volume.Key == key }) {
				return current, fmt.Errorf("project %s has no volume %s; run `arcane-cli admin backups projects options`", option.Name, key)
			}
			volumes = append(volumes, types.GlobalProjectVolume{
				EnvironmentID: option.EnvironmentID,
				ProjectID:     option.ID,
				Key:           key,
			})
		}
	}
	return types.UpdateGlobalProjectBackupPolicy{
		StopContainers:     &current.UpdateBackupPolicy.StopContainers,
		SelectionMode:      selectionMode(scope.selection, current.SelectionMode, len(scope.projects) > 0),
		ProjectIDs:         projectIDs,
		VolumeSelection:    selectionMode(scope.volumeSelection, current.VolumeSelection, len(scope.volumes) > 0),
		Volumes:            volumes,
		UpdateBackupPolicy: current.UpdateBackupPolicy,
	}, nil
}

func selectionMode(requested, current types.SystemVolumeSelectionMode, listed bool) types.SystemVolumeSelectionMode {
	if requested == "" && listed && current == types.SystemVolumeSelectionAll {
		return types.SystemVolumeSelectionAllowlist
	}
	return cmp.Or(requested, current, types.SystemVolumeSelectionAll)
}

func matchProject(options []types.GlobalProjectBackupOption, identifier string) (types.GlobalProjectBackupOption, error) {
	var matches []types.GlobalProjectBackupOption
	for _, option := range options {
		if slices.ContainsFunc([]string{
			option.ID,
			option.Name,
			option.EnvironmentID + ":" + option.ID,
			option.EnvironmentID + ":" + option.Name,
			option.EnvironmentName + ":" + option.ID,
			option.EnvironmentName + ":" + option.Name,
		}, func(candidate string) bool { return strings.EqualFold(candidate, identifier) }) {
			matches = append(matches, option)
		}
	}
	switch len(matches) {
	case 0:
		return types.GlobalProjectBackupOption{}, fmt.Errorf("project %q not found; run `arcane-cli admin backups projects options`", identifier)
	case 1:
		return matches[0], nil
	}
	return types.GlobalProjectBackupOption{}, fmt.Errorf("%d projects match %q; use agent:project-id", len(matches), identifier)
}

func currentProjectPolicies(cmd *cobra.Command, c *client.Client) ([]types.UpdateGlobalProjectBackupPolicy, []string, error) {
	current, err := c.GetJSON[types.GlobalProjectBackupPolicyCollection](cmd.Context(), clitypes.BackupsProjectsConfig())
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get project backup policies: %w", err)
	}
	policies := make([]types.UpdateGlobalProjectBackupPolicy, len(current.Data.Policies))
	ids := make([]string, len(current.Data.Policies))
	for i, policy := range current.Data.Policies {
		ids[i] = policy.ID
		policies[i] = types.UpdateGlobalProjectBackupPolicy{
			StopContainers:  &policy.StopContainers,
			SelectionMode:   cmp.Or(policy.SelectionMode, types.SystemVolumeSelectionAll),
			ProjectIDs:      policy.ProjectIDs,
			VolumeSelection: policy.VolumeSelection,
			Volumes:         policy.Volumes,
			UpdateBackupPolicy: types.UpdateBackupPolicy{
				ID:              policy.ID,
				Schedule:        policy.Schedule,
				S3DestinationID: policy.S3DestinationID,
				RetentionCount:  policy.RetentionCount,
				Enabled:         policy.Enabled,
				StopContainers:  policy.StopContainers,
				LocalEnabled:    policy.LocalEnabled,
				S3Enabled:       policy.S3Enabled,
			},
		}
	}
	return policies, ids, nil
}

func saveProjectPolicies(cmd *cobra.Command, c *client.Client, done string, policies []types.UpdateGlobalProjectBackupPolicy) error {
	return cmdutil.Run(cmd, c, cmdutil.Spec[types.GlobalProjectBackupPolicyCollection]{
		Method:         http.MethodPut,
		Path:           clitypes.BackupsProjectsConfig(),
		Body:           types.UpdateGlobalProjectBackupPolicies{Policies: policies},
		FailureMessage: "failed to save project backup policies",
		Render: func(data types.GlobalProjectBackupPolicyCollection) error {
			output.Success("%s", done)
			return renderProjectPolicies(data)
		},
	})
}

func renderProjectPolicies(data types.GlobalProjectBackupPolicyCollection) error {
	rows := make([][]string, len(data.Policies))
	for i, policy := range data.Policies {
		lastRun, lastStatus := LastRun(policy.LastRun)
		projects := string(cmp.Or(policy.SelectionMode, types.SystemVolumeSelectionAll))
		if projects != string(types.SystemVolumeSelectionAll) {
			projects = fmt.Sprintf("%s (%d)", projects, len(policy.ProjectIDs))
		}
		volumes := string(cmp.Or(policy.VolumeSelection, types.SystemVolumeSelectionAll))
		if volumes != string(types.SystemVolumeSelectionAll) {
			volumes = fmt.Sprintf("%s (%d)", volumes, len(policy.Volumes))
		}
		rows[i] = []string{
			ShortID(policy.ID),
			output.TintEnabled(kit.Ternary(policy.Enabled, "Yes", "No")),
			policy.Schedule,
			kit.Ternary(policy.RetentionCount == 0, "all", strconv.Itoa(policy.RetentionCount)),
			kit.Ternary(policy.StopContainers, "Yes", "No"),
			policyStorage(policy.LocalEnabled, policy.S3Enabled, cmp.Or(policy.S3DestinationName, policy.S3DestinationID)),
			projects,
			volumes,
			lastRun,
			lastStatus,
		}
	}
	if len(rows) == 0 {
		output.Info("There are no policies that back up many projects")
		return nil
	}
	return output.Table([]string{"ID", "ENABLED", "SCHEDULE", "KEEP", "STOPS CONTAINERS", "STORED IN", "PROJECTS", "VOLUMES", "LAST RUN", "LAST STATUS"}, rows)
}
