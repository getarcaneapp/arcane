package projects

import (
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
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
	"getarcane.dev/cli/v3/pkg/backups"
	"getarcane.dev/types/v3"
)

type policyVolumeOptions struct {
	volumes []string
	all     bool
	none    bool
}

func newBackupsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "backups",
		Aliases: []string{"backup"},
		Short:   "Manage project backups",
		Long: `Back up a project's files and the data of its volumes as one snapshot, and restore it later.
Policies back a project up on a schedule. For policies that cover many projects, see "arcane-cli admin backups projects".`,
	}
	cmd.AddCommand(
		newBackupsListCmd(),
		newBackupsGetCmd(),
		newBackupsCreateCmd(),
		newBackupsRestoreCmd(),
		newBackupsCloneCmd(),
		newBackupsDeleteCmd(),
		newBackupsOptionsCmd(),
		newPoliciesCmd(),
	)
	return cmd
}

func newBackupsListCmd() *cobra.Command {
	var opts struct {
		limit int
		start int
		all   bool
	}
	cmd := &cobra.Command{
		Use:          "list <project-id|name>",
		Aliases:      []string{"ls"},
		Short:        "List a project's backups, newest first",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, project, err := resolveProject(cmd, args[0])
			if err != nil {
				return err
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.ProjectBackup]{
				Resource: "backups",
				Endpoint: clitypes.ProjectBackups(c.EnvID(), project.ID) + "?includeTotal=true",
				Params: cmdutil.ListParams{
					Resource:        "backups",
					Limit:           opts.limit,
					FallbackDefault: 20,
					Start:           opts.start,
					All:             opts.all,
				},
				Headers: []string{"ID", "CREATED", "STATUS", "TRIGGER", "STORED IN", "SIZE", "VOLUMES"},
				Row: func(backup types.ProjectBackup) []string {
					return []string{
						backup.ID[:min(len(backup.ID), 8)],
						backup.CreatedAt.Format(time.RFC3339),
						output.TintStatus(backup.Status),
						backup.Trigger,
						backups.StoredIn(backup.Destination, backup.S3DestinationName),
						kit.Ternary(backup.Size > 0, output.Bytes(backup.Size), ""),
						cmp.Or(strings.Join(includedVolumes(backup), ", "), "files only"),
					}
				},
			})
		},
	}
	cmd.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of backups to show")
	cmd.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	cmd.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	return cmd
}

func newBackupsGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "get <project-id|name> <backup-id>",
		Short:        "Show a project backup",
		Example:      `  arcane-cli projects backups get demo 1a2b3c4d`,
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, project, err := resolveProject(cmd, args[0])
			if err != nil {
				return err
			}
			backupID, err := resolveListedID(cmd, c, clitypes.ProjectBackups(c.EnvID(), project.ID), args[1])
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ProjectBackup]{
				Method:         http.MethodGet,
				Path:           clitypes.ProjectBackup(c.EnvID(), project.ID, backupID),
				FailureMessage: "failed to get project backup",
				Render: func(data types.ProjectBackup) error {
					output.Header("Project Backup")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Project", data.ProjectName)
					output.KeyValue("Status", data.Status)
					output.KeyValue("Trigger", data.Trigger)
					output.KeyValue("Created", data.CreatedAt.Format(time.RFC3339))
					if data.CompletedAt != nil {
						output.KeyValue("Completed", data.CompletedAt.Format(time.RFC3339))
					}
					output.KeyValue("Size", output.Bytes(data.Size))
					output.KeyValue("Destination", backups.StoredIn(data.Destination, data.S3DestinationName))
					if data.RemoteAvailable != nil {
						output.KeyValue("Remote Copy", kit.Ternary(*data.RemoteAvailable, "Yes", "No"))
					}
					if data.PolicyID != "" {
						output.KeyValue("Policy", data.PolicyID)
					}
					output.KeyValue("Project Files", kit.Ternary(data.Files, "Yes", "No"))
					output.KeyValue("Stopped", kit.Ternary(data.StoppedContainers, "Yes", "No"))
					if data.Error != "" {
						output.KeyValue("Error", data.Error)
					}
					if len(data.Volumes) == 0 {
						return nil
					}
					rows := make([][]string, len(data.Volumes))
					for i, volume := range data.Volumes {
						rows[i] = []string{
							volume.Key,
							volume.Name,
							string(volume.Kind),
							kit.Ternary(volume.Included, "Yes", "No"),
						}
					}
					return output.Table([]string{"VOLUME", "NAME", "KIND", "INCLUDED"}, rows)
				},
			})
		},
	}
}

func newBackupsCreateCmd() *cobra.Command {
	var opts struct {
		remoteDestination string
		volumes           []string
		noVolumes         bool
		local             bool
		stopContainers    bool
	}
	cmd := &cobra.Command{
		Use:   "create <project-id|name>",
		Short: "Back up a project",
		Example: `  arcane-cli projects backups create demo
  arcane-cli projects backups create demo --volume data --s3-destination offsite --local`,
		Long: `Back up a project's files and the data of its volumes. With no flags the backup is stored locally;
--s3-destination alone stores it remotely, and --local together with --s3-destination stores it in both.

Every volume that keeps its data in Docker is included unless --volume or --no-volumes narrows the selection.
Bind mounts are only included when --volume names their path; "backups options" lists them.`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, project, err := resolveProject(cmd, args[0])
			if err != nil {
				return err
			}
			destination, err := backups.ResolveRemoteDestination(cmd, c, opts.remoteDestination)
			if err != nil {
				return err
			}
			remote := kit.Ternary(opts.local, types.VolumeBackupDestinationLocalS3, types.VolumeBackupDestinationS3)

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ProjectBackup]{
				Method: http.MethodPost,
				Path:   clitypes.ProjectBackups(c.EnvID(), project.ID),
				Body: types.CreateProjectBackupRequest{
					StopContainers:  &opts.stopContainers,
					Destination:     kit.Ternary(destination.ID == "", types.VolumeBackupDestinationLocal, remote),
					S3DestinationID: destination.ID,
					Volumes:         kit.Ternary(opts.noVolumes, []string{}, opts.volumes),
				},
				FailureMessage: "failed to back up project",
				Render: func(data types.ProjectBackup) error {
					output.Success("Backup of project %s started", project.Name)
					output.KeyValue("ID", data.ID)
					output.KeyValue("Status", data.Status)
					output.KeyValue("Destination", backups.StoredIn(data.Destination, data.S3DestinationName))
					backups.PrintActivity(kit.FromPtr(data.ActivityID), c.EnvID())
					return nil
				},
			})
		},
	}
	cmd.Flags().StringArrayVar(&opts.volumes, "volume", nil, "Compose key of a volume, or path of a bind mount, to include (repeatable)")
	cmd.Flags().BoolVar(&opts.noVolumes, "no-volumes", false, "Back up only the project files")
	cmd.Flags().StringVar(&opts.remoteDestination, "s3-destination", "", "Remote destination name or ID")
	cmd.Flags().BoolVar(&opts.local, "local", false, "Also keep a local copy when backing up to a remote destination")
	cmd.Flags().BoolVar(&opts.stopContainers, "stop-containers", true, "Stop the project's running containers during the backup")
	cmd.MarkFlagsMutuallyExclusive("volume", "no-volumes")
	return cmd
}

func newBackupsRestoreCmd() *cobra.Command {
	var opts struct {
		volumes   []string
		noVolumes bool
		files     bool
		redeploy  bool
		force     bool
	}
	cmd := &cobra.Command{
		Use:   "restore <project-id|name> <backup-id>",
		Short: "Restore a project from a backup",
		Example: `  arcane-cli projects backups restore demo 1f0c2a9b
  arcane-cli projects backups restore demo 1f0c2a9b --files=false --volume data`,
		Long: `Put a project's files and volume data back to the backup's point in time. A running project is stopped
first, and a local safety backup is taken that a failed restore is rolled back to.

Everything in the backup except bind mounts is restored unless a flag narrows the selection.`,
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, project, err := resolveProject(cmd, args[0])
			if err != nil {
				return err
			}
			backupID, err := resolveListedID(cmd, c, clitypes.ProjectBackups(c.EnvID(), project.ID), args[1])
			if err != nil {
				return err
			}
			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: fmt.Sprintf("Restore project %s from backup %s? The files and volume data being restored replace the current ones.", project.Name, backupID),
				Force: opts.force,
			})
			if err != nil || !confirmed {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method: http.MethodPost,
				Path:   clitypes.ProjectBackupRestore(c.EnvID(), project.ID, backupID),
				Body: types.RestoreProjectBackupRequest{
					Files:    kit.Ternary(cmd.Flags().Changed("files"), &opts.files, nil),
					Redeploy: kit.Ternary(cmd.Flags().Changed("redeploy"), &opts.redeploy, nil),
					Volumes:  kit.Ternary(opts.noVolumes, []string{}, opts.volumes),
				},
				FailureMessage: "failed to restore project backup",
				Render: func(data types.MessageResponse) error {
					output.Success("Restore of project %s started", project.Name)
					backups.PrintActivity(kit.FromPtr(data.ActivityID), c.EnvID())
					return nil
				},
			})
		},
	}
	cmd.Flags().StringArrayVar(&opts.volumes, "volume", nil, "Compose key of a volume, or path of a bind mount, to restore (repeatable)")
	cmd.Flags().BoolVar(&opts.noVolumes, "no-volumes", false, "Restore only the project files")
	cmd.Flags().BoolVar(&opts.files, "files", true, "Restore the project files (default: whether the backup has them)")
	cmd.Flags().BoolVar(&opts.redeploy, "redeploy", true, "Deploy the project after the restore (default: whether it is running)")
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	cmd.MarkFlagsMutuallyExclusive("volume", "no-volumes")
	return cmd
}

func newBackupsCloneCmd() *cobra.Command {
	var opts struct {
		name          string
		volumes       []string
		noVolumes     bool
		start         bool
		shareExternal bool
	}
	cmd := &cobra.Command{
		Use:     "clone <project-id|name> <backup-id>",
		Short:   "Restore a backup as a new project",
		Example: `  arcane-cli projects backups clone demo 1f0c2a9b --name demo2 --start`,
		Long: `Create a project from a backup's files and volume data. The data goes into new volumes, and the project
that was backed up is left as it is.`,
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, project, err := resolveProject(cmd, args[0])
			if err != nil {
				return err
			}
			backupID, err := resolveListedID(cmd, c, clitypes.ProjectBackups(c.EnvID(), project.ID), args[1])
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.CreateProjectResponse]{
				Method: http.MethodPost,
				Path:   clitypes.ProjectBackupRestoreAsNew(c.EnvID(), project.ID, backupID),
				Body: types.RestoreProjectBackupAsNewRequest{
					Name:                 opts.name,
					Volumes:              kit.Ternary(opts.noVolumes, []string{}, opts.volumes),
					Start:                opts.start,
					ShareExternalVolumes: opts.shareExternal,
				},
				FailureMessage: "failed to restore backup as a new project",
				Timeout:        30 * time.Minute,
				Render: func(data types.CreateProjectResponse) error {
					output.Success("Project %s created from a backup of %s%s", data.Name, project.Name, kit.Ternary(opts.start, " and started", ""))
					output.KeyValue("ID", data.ID)
					output.KeyValue("Path", data.Path)
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.name, "name", "", "Name of the new project")
	cmd.Flags().StringArrayVar(&opts.volumes, "volume", nil, "Compose key of a volume to restore into a new volume (repeatable; default: every included volume except external ones)")
	cmd.Flags().BoolVar(&opts.noVolumes, "no-volumes", false, "Restore only the project files")
	cmd.Flags().BoolVar(&opts.start, "start", false, "Deploy the new project after the restore")
	cmd.Flags().BoolVar(&opts.shareExternal, "share-external", false, "Let the new project use the original's external volumes and bind mounts that were not restored")
	_ = cmd.MarkFlagRequired("name")
	cmd.MarkFlagsMutuallyExclusive("volume", "no-volumes")
	return cmd
}

func newBackupsDeleteCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          "delete <project-id|name> <backup-id>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete a project backup",
		Example:      `  arcane-cli projects backups delete demo 1a2b3c4d`,
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, project, err := resolveProject(cmd, args[0])
			if err != nil {
				return err
			}
			backupID, err := resolveListedID(cmd, c, clitypes.ProjectBackups(c.EnvID(), project.ID), args[1])
			if err != nil {
				return err
			}

			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          force,
				Prompt:         fmt.Sprintf("Are you sure you want to delete backup %s of project %s?", backupID, project.Name),
				Path:           clitypes.ProjectBackup(c.EnvID(), project.ID, backupID),
				FailureMessage: "failed to delete project backup",
				SuccessMessage: fmt.Sprintf("Backup %s of project %s deleted", backupID, project.Name),
			})
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")
	return cmd
}

func newBackupsOptionsCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "options <project-id|name>",
		Short:        "List the volumes and bind mounts a project backup can include",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, project, err := resolveProject(cmd, args[0])
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ProjectExportOptions]{
				Method:         http.MethodGet,
				Path:           clitypes.ProjectBackupOptions(c.EnvID(), project.ID),
				FailureMessage: "failed to get project backup options",
				Render: func(data types.ProjectExportOptions) error {
					rows := make([][]string, len(data.Volumes))
					for i, volume := range data.Volumes {
						note := ""
						switch {
						case volume.BackupStore:
							note = "holds Arcane's backups"
						case volume.Missing:
							note = "not created yet"
						case volume.Kind == types.ProjectVolumeBind:
							note = "pass --volume to include"
						case !volume.Included:
							note = "data is outside Docker"
						case volume.InUse:
							note = "used by a running container"
						}
						rows[i] = []string{
							volume.Key,
							volume.Name,
							string(volume.Kind),
							kit.Ternary(volume.Included, "Yes", "No"),
							note,
						}
					}
					if len(rows) == 0 {
						output.Info("Project %s has no volumes; a backup holds its files", project.Name)
						return nil
					}
					if tableErr := output.Table([]string{"VOLUME", "NAME", "KIND", "INCLUDED", "NOTE"}, rows); tableErr != nil {
						return tableErr
					}
					if data.Running {
						output.Info("Project %s is running; a backup stops its containers unless --stop-containers=false is set", project.Name)
					}
					return nil
				},
			})
		},
	}
}

func newPoliciesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "policies",
		Aliases: []string{"policy"},
		Short:   "Manage a project's scheduled backups",
	}
	cmd.AddCommand(
		newPoliciesListCmd(),
		newPoliciesCreateCmd(),
		newPoliciesUpdateCmd(),
		newPoliciesDeleteCmd(),
	)
	return cmd
}

func newPoliciesListCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "list <project-id|name>",
		Aliases:      []string{"ls"},
		Short:        "List a project's backup policies",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, project, err := resolveProject(cmd, args[0])
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ProjectBackupPolicyCollection]{
				Method:         http.MethodGet,
				Path:           clitypes.ProjectBackupPolicies(c.EnvID(), project.ID),
				FailureMessage: "failed to get project backup policies",
				Render:         renderPolicies,
			})
		},
	}
}

func newPoliciesCreateCmd() *cobra.Command {
	var (
		opts    backups.PolicyOptions
		volumes policyVolumeOptions
	)
	cmd := &cobra.Command{
		Use:   "create <project-id|name>",
		Short: "Schedule backups of a project",
		Example: `  arcane-cli projects backups policies create demo --schedule "0 3 * * *" --retention 14
  arcane-cli projects backups policies create demo --schedule "0 3 * * 0" --local=false --s3-destination offsite`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, project, err := resolveProject(cmd, args[0])
			if err != nil {
				return err
			}
			policies, _, err := currentPolicies(cmd, c, project.ID)
			if err != nil {
				return err
			}
			policy, err := opts.Apply(cmd, c, backups.NewPolicy())
			if err != nil {
				return err
			}

			return savePolicies(cmd, c, project, "Backup policy added to project "+project.Name, append(policies, types.UpdateProjectBackupPolicy{
				StopContainers:     &policy.StopContainers,
				Volumes:            volumes.apply(nil),
				UpdateBackupPolicy: policy,
			}))
		},
	}
	opts.AddFlags(cmd)
	volumes.addFlags(cmd)
	_ = cmd.MarkFlagRequired("schedule")
	return cmd
}

func newPoliciesUpdateCmd() *cobra.Command {
	var (
		opts    backups.PolicyOptions
		volumes policyVolumeOptions
		file    string
	)
	cmd := &cobra.Command{
		Use:   "update <project-id|name> [policy-id]",
		Short: "Update a project's backup policy",
		Example: `  arcane-cli projects backups policies update demo --enabled=false
  arcane-cli projects backups policies list demo --json > policies.json
  arcane-cli projects backups policies update demo --file policies.json`,
		Long: `Change one backup policy. The policy ID can be left out when the project has a single policy.

--file replaces every policy of the project instead. It takes the output of "policies list --json"; policies
left out of the file are removed.`,
		Args:         cobra.RangeArgs(1, 2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if file != "" && len(args) == 2 {
				return errors.New("--file replaces every policy and cannot be combined with a policy ID")
			}
			if !backups.FlagsChanged(cmd) {
				return errors.New(backups.NothingToChange)
			}
			c, project, err := resolveProject(cmd, args[0])
			if err != nil {
				return err
			}
			if file != "" {
				content, readErr := cmdutil.ReadInput(cmd, file, "policies file")
				if readErr != nil {
					return readErr
				}
				var replacement types.UpdateProjectBackupPolicies
				if decodeErr := json.Unmarshal(content, &replacement); decodeErr != nil {
					return fmt.Errorf("failed to parse policies file: %w", decodeErr)
				}
				return savePolicies(cmd, c, project, "Backup policies replaced for project "+project.Name, replacement.Policies)
			}

			policies, ids, err := currentPolicies(cmd, c, project.ID)
			if err != nil {
				return err
			}
			id := ""
			if len(args) == 2 {
				id = args[1]
			}
			index, err := backups.FindPolicy(ids, id)
			if err != nil {
				return err
			}
			policy, err := opts.Apply(cmd, c, policies[index].UpdateBackupPolicy)
			if err != nil {
				return err
			}
			policies[index] = types.UpdateProjectBackupPolicy{
				StopContainers:     &policy.StopContainers,
				Volumes:            volumes.apply(policies[index].Volumes),
				UpdateBackupPolicy: policy,
			}
			return savePolicies(cmd, c, project, "Backup policy updated for project "+project.Name, policies)
		},
	}
	opts.AddFlags(cmd)
	volumes.addFlags(cmd)
	cmd.Flags().StringVar(&file, "file", "", "Path to a JSON file with every policy of the project (use - for stdin)")
	backups.MarkPolicyFileExclusive(cmd, "volume", "all-volumes", "no-volumes")
	return cmd
}

func newPoliciesDeleteCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          "delete <project-id|name> <policy-id>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete a project's backup policy",
		Example:      `  arcane-cli projects backups policies delete demo 1a2b3c4d`,
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, project, err := resolveProject(cmd, args[0])
			if err != nil {
				return err
			}
			policies, ids, err := currentPolicies(cmd, c, project.ID)
			if err != nil {
				return err
			}
			index, err := backups.FindPolicy(ids, args[1])
			if err != nil {
				return err
			}
			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: backups.DeletePolicyPrompt(policies[index].UpdateBackupPolicy),
				Force: force,
			})
			if err != nil || !confirmed {
				return err
			}
			return savePolicies(cmd, c, project, "Backup policy deleted from project "+project.Name, slices.Delete(policies, index, index+1))
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")
	return cmd
}

func (opts *policyVolumeOptions) addFlags(cmd *cobra.Command) {
	cmd.Flags().StringArrayVar(&opts.volumes, "volume", nil, "Compose key of a volume, or path of a bind mount, to include (repeatable)")
	cmd.Flags().BoolVar(&opts.all, "all-volumes", false, "Include every volume that keeps its data in Docker, even ones added later (the default for a new policy)")
	cmd.Flags().BoolVar(&opts.none, "no-volumes", false, "Back up only the project files")
	cmd.MarkFlagsMutuallyExclusive("volume", "all-volumes", "no-volumes")
}

func (opts *policyVolumeOptions) apply(current []string) []string {
	switch {
	case opts.none:
		return []string{}
	case opts.all:
		return nil
	case len(opts.volumes) > 0:
		return opts.volumes
	}
	return current
}

func currentPolicies(cmd *cobra.Command, c *client.Client, projectID string) ([]types.UpdateProjectBackupPolicy, []string, error) {
	current, err := c.GetJSON[types.ProjectBackupPolicyCollection](cmd.Context(), clitypes.ProjectBackupPolicies(c.EnvID(), projectID))
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get project backup policies: %w", err)
	}
	policies := make([]types.UpdateProjectBackupPolicy, len(current.Data.Policies))
	ids := make([]string, len(current.Data.Policies))
	for i, policy := range current.Data.Policies {
		ids[i] = policy.ID
		policies[i] = types.UpdateProjectBackupPolicy{
			StopContainers: &policy.StopContainers,
			Volumes:        policy.Volumes,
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

func savePolicies(cmd *cobra.Command, c *client.Client, project *types.Project, done string, policies []types.UpdateProjectBackupPolicy) error {
	return cmdutil.Run(cmd, c, cmdutil.Spec[types.ProjectBackupPolicyCollection]{
		Method:         http.MethodPut,
		Path:           clitypes.ProjectBackupPolicies(c.EnvID(), project.ID),
		Body:           types.UpdateProjectBackupPolicies{Policies: policies},
		FailureMessage: "failed to save project backup policies",
		Render: func(data types.ProjectBackupPolicyCollection) error {
			output.Success("%s", done)
			return renderPolicies(data)
		},
	})
}

func renderPolicies(data types.ProjectBackupPolicyCollection) error {
	rows := make([][]string, len(data.Policies))
	for i, policy := range data.Policies {
		lastRun, lastStatus := backups.LastRun(policy.LastRun)
		remote := kit.Ternary(policy.LocalEnabled, types.VolumeBackupDestinationLocalS3, types.VolumeBackupDestinationS3)
		volumes := cmp.Or(strings.Join(policy.Volumes, ", "), "none")
		if policy.Volumes == nil {
			volumes = "all"
		}
		rows[i] = []string{
			backups.ShortID(policy.ID),
			output.TintEnabled(kit.Ternary(policy.Enabled, "Yes", "No")),
			policy.Schedule,
			kit.Ternary(policy.RetentionCount == 0, "all", strconv.Itoa(policy.RetentionCount)),
			kit.Ternary(policy.StopContainers, "Yes", "No"),
			backups.StoredIn(kit.Ternary(policy.S3Enabled, remote, types.VolumeBackupDestinationLocal), cmp.Or(policy.S3DestinationName, policy.S3DestinationID)),
			volumes,
			lastRun,
			lastStatus,
		}
	}
	if len(rows) == 0 {
		output.Info("This project has no backup policies")
		return nil
	}
	return output.Table([]string{"ID", "ENABLED", "SCHEDULE", "KEEP", "STOPS CONTAINERS", "STORED IN", "VOLUMES", "LAST RUN", "LAST STATUS"}, rows)
}

func includedVolumes(backup types.ProjectBackup) []string {
	var keys []string
	for _, volume := range backup.Volumes {
		if volume.Included {
			keys = append(keys, volume.Key)
		}
	}
	return keys
}
