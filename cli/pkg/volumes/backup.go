package volumes

import (
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/cli/v3/pkg/backups"
	"getarcane.dev/types/v3"
)

type (
	backupListOptions struct {
		searchFlag  string
		sortFlag    string
		orderFlag   string
		managedFlag types.BackupManagementType
		limitFlag   int
		startFlag   int
		allFlag     bool
	}

	backupPolicyOptions struct {
		policySchedule       string
		policyS3Destination  string
		policyID             string
		policyFile           string
		policyRetention      int
		policyEnabled        bool
		policyStopContainers bool
		policyLocal          bool
		policyS3             bool
		create               bool
	}

	backupHasPath struct {
		Exists bool `json:"exists"`
	}
)

var backupRef = backups.HistoryRef(types.BackupManagementTypeVolume, "the backup ID", "arcane-cli volumes backups list <volume-name>")

func newRenameCmd() *cobra.Command {
	var opts struct {
		forceFlag bool
	}
	cmd := &cobra.Command{
		Use:          "rename <volume-name> <new-name>",
		Short:        "Rename an unused volume",
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			allowPrompt := !opts.forceFlag && cmdutil.AllowPrompt(cmd)
			resolved, _, err := volumeRef.Resolve(cmd.Context(), c, args[0], allowPrompt)
			if err != nil {
				return err
			}

			confirmed, confirmationErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: fmt.Sprintf("Rename volume %s to %s? The volume is copied and the source is removed.", resolved.Name, args[1]),
				Force: opts.forceFlag,
			})
			if confirmationErr != nil || !confirmed {
				return confirmationErr
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Volume]{
				Method:         http.MethodPost,
				Path:           clitypes.VolumeRename(c.EnvID(), resolved.Name),
				Body:           types.VolumeRename{Name: args[1]},
				FailureMessage: "failed to rename volume",
				Render: func(data types.Volume) error {
					output.Success("Volume %s renamed to %s", resolved.Name, data.Name)
					return nil
				},
			})
		},
	}
	cmd.Flags().BoolVarP(&opts.forceFlag, "force", "f", false, "Rename without confirmation")
	return cmd
}

func newExportCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "export <volume-name> [output-file]",
		Short: "Download everything in a volume as a tar.gz archive",
		Long: `Download the current contents of a volume as a .tar.gz archive, without creating a backup. Containers that use the
volume keep running, so stop them first if they write to it. Use - as the output file to write the archive to stdout.`,
		Example: `  arcane-cli volumes export app-data
  arcane-cli volumes export app-data app-data.tar.gz
  arcane-cli volumes export app-data - | tar -tz`,
		Args:         cobra.RangeArgs(1, 2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			toStdout := len(args) == 2 && args[1] == "-"
			if toStdout {
				if err := checkStdoutTarget(cmd); err != nil {
					return err
				}
			}
			c, volume, err := resolveVolume(cmd, args[0])
			if err != nil {
				return err
			}
			c.SetTimeout(30 * time.Minute)

			outputFile := volume.Name + ".tar.gz"
			if len(args) == 2 {
				outputFile = args[1]
			}
			info, statErr := os.Stat(outputFile)
			if !toStdout && statErr == nil && info.IsDir() {
				return fmt.Errorf("output path %s is a directory", outputFile)
			}
			exported, err := c.PostJSON[types.UploadSession](cmd.Context(), clitypes.VolumeExport(c.EnvID(), volume.Name), nil)
			if err != nil {
				return fmt.Errorf("failed to export volume: %w", err)
			}
			if exported.Data.Source == "" {
				cmdutil.AbortUploadSession(cmd.Context(), c, exported.Data.Kind, exported.Data.ID)
				return errors.New("this version of Arcane cannot download volume exports; update the agent or server that owns the volume")
			}
			if toStdout {
				return cmdutil.StreamUploadSession(cmd.Context(), c, exported.Data)
			}
			special := statErr == nil && !info.Mode().IsRegular()
			written, err := cmdutil.DownloadUploadSession(cmd.Context(), c, exported.Data, cmdutil.DownloadOptions{
				OutputPath:   outputFile,
				Special:      special,
				ShowProgress: !cmdutil.JSONOutputEnabled(cmd),
			})
			if err != nil || special {
				return err
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(struct {
					Path  string `json:"path"`
					Bytes int64  `json:"bytes"`
				}{outputFile, written})
			}
			output.Success("Saved %s (%s)", outputFile, output.Bytes(written))
			return nil
		},
	}
}

func newBackupsPolicyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "policy <volume-name>",
		Aliases:      []string{"policies"},
		Short:        "Show volume backup policies",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			allowPrompt := cmdutil.AllowPrompt(cmd)
			resolved, _, err := volumeRef.Resolve(cmd.Context(), c, args[0], allowPrompt)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.VolumeBackupPolicyCollection]{
				Method:         http.MethodGet,
				Path:           clitypes.VolumeBackupPolicy(c.EnvID(), resolved.Name),
				FailureMessage: "failed to get backup policies",
				Render: func(data types.VolumeBackupPolicyCollection) error {
					return renderVolumePolicies(resolved.Name, data)
				},
			})
		},
	}
	cmd.AddCommand(
		newBackupsPolicyCreateCmd(),
		newBackupsPolicyUpdateCmd(),
		newBackupsPolicyDeleteCmd(),
	)
	return cmd
}

func newBackupsPolicyCreateCmd() *cobra.Command {
	opts := backupPolicyOptions{create: true}
	cmd := &cobra.Command{
		Use:   "create <volume-name>",
		Short: "Schedule backups of a volume",
		Example: `  arcane-cli volumes backups policy create app-data --schedule "0 3 * * *"
  arcane-cli volumes backups policy create app-data --schedule "0 3 * * 0" --s3-destination offsite --local=false`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runPolicyChange(cmd, args[0], "Backup policy added to volume %s", opts)
		},
	}
	cmd.Flags().BoolVar(&opts.policyEnabled, "enabled", true, "Enable or disable the policy")
	cmd.Flags().BoolVar(&opts.policyLocal, "local", true, "Store backups locally")
	opts.addFlags(cmd)
	_ = cmd.MarkFlagRequired("schedule")
	return cmd
}

func newBackupsPolicyUpdateCmd() *cobra.Command {
	var opts backupPolicyOptions
	cmd := &cobra.Command{
		Use:   "update <volume-name>",
		Short: "Update volume backup policies",
		Long: `Change one backup policy of a volume. --policy-id can be left out when the volume has a single policy.

--file replaces every policy of the volume instead. It takes the output of "policy <volume-name> --json";
policies left out of the file are deleted.`,
		Example:      `  arcane-cli volumes backups policy update app-data --enabled --schedule "0 3 * * *" --retention 14`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !backups.FlagsChanged(cmd) {
				return errors.New("no updates provided (set at least one flag)")
			}
			return runPolicyChange(cmd, args[0], "Backup policies for volume %s saved", opts)
		},
	}
	cmd.Flags().BoolVar(&opts.policyEnabled, "enabled", false, "Enable or disable the policy")
	cmd.Flags().BoolVar(&opts.policyLocal, "local", false, "Store backups locally")
	opts.addFlags(cmd)
	cmd.Flags().StringVar(&opts.policyID, "policy-id", "", "Policy to update when the volume has multiple policies")
	cmd.Flags().StringVar(&opts.policyFile, "file", "", "JSON file with every policy of the volume")
	return cmd
}

func newBackupsPolicyDeleteCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          "delete <volume-name> <policy-id>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete a backup policy of a volume",
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			resolved, _, err := volumeRef.Resolve(cmd.Context(), c, args[0], !force && cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}
			policies, ids, err := currentVolumePolicies(cmd, c, resolved.Name)
			if err != nil {
				return err
			}
			index, err := backups.FindPolicy(ids, args[1])
			if err != nil {
				return err
			}
			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: backups.DeletePolicyPrompt(policies[index]),
				Force: force,
			})
			if err != nil || !confirmed {
				return err
			}
			return saveVolumePolicies(cmd, c, resolved.Name, "Backup policy deleted from volume "+resolved.Name, slices.Delete(policies, index, index+1))
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Delete without confirmation")
	return cmd
}

func (opts *backupPolicyOptions) addFlags(cmd *cobra.Command) {
	cmd.Flags().StringVar(&opts.policySchedule, "schedule", "", "Backup schedule (cron expression)")
	cmd.Flags().IntVar(&opts.policyRetention, "retention", 7, "Number of backups to retain (0 keeps all)")
	cmd.Flags().BoolVar(&opts.policyStopContainers, "stop-containers", false, "Stop containers using the volume during backup")
	cmd.Flags().BoolVar(&opts.policyS3, "s3", false, "Store backups in S3")
	cmd.Flags().StringVar(&opts.policyS3Destination, "s3-destination", "", "S3 destination name or ID (implies --s3)")
}

func (opts *backupListOptions) addFlags(cmd *cobra.Command) {
	cmd.Flags().StringVar(&opts.searchFlag, "search", "", "Show only backups whose status, trigger, destination or error contains this text")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.sortFlag, "sort", "", "", "Field to sort by", "createdAt", "status", "trigger", "destination", "size")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.orderFlag, "order", "", "", "Sort order", "asc", "desc")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.managedFlag, "managed-by", "", "", "Show only backups made by this kind of policy",
		types.BackupManagementTypeSystem, types.BackupManagementTypeVolume, types.BackupManagementTypeProject)
	cmd.Flags().IntVarP(&opts.limitFlag, "limit", "n", 20, "Number of backups to show")
	cmd.Flags().IntVar(&opts.startFlag, "start", 0, cmdutil.StartFlagUsage)
	cmd.Flags().BoolVarP(&opts.allFlag, "all", "a", false, cmdutil.AllFlagUsage)
}

func newBackupsCmd() *cobra.Command {
	var opts backupListOptions
	cmd := &cobra.Command{
		Use:          "backups <volume-name>",
		Short:        "Manage volume backups",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE:         func(cmd *cobra.Command, args []string) error { return runBackupList(cmd, args, opts) },
	}
	opts.addFlags(cmd)
	cmd.AddCommand(
		newBackupsListCmd(),
		newBackupsPolicyCmd(),
		newBackupsCreateCmd(),
		newBackupsRestoreCmd(),
		newBackupsDeleteCmd(),
		newBackupsUploadCmd(),
		newBackupsDownloadCmd(),
		newBackupsFilesCmd(),
		newBackupsGetCmd(),
		newBackupsBrowseCmd(),
		newBackupsContainsCmd(),
		newBackupsDiscoverCmd(),
	)
	return cmd
}

func newBackupsListCmd() *cobra.Command {
	var opts backupListOptions
	cmd := &cobra.Command{
		Use:          "list <volume-name>",
		Aliases:      []string{"ls"},
		Short:        "List volume backups",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE:         func(cmd *cobra.Command, args []string) error { return runBackupList(cmd, args, opts) },
	}
	opts.addFlags(cmd)
	return cmd
}

func newBackupsCreateCmd() *cobra.Command {
	var opts struct {
		backupCreateDestination   types.VolumeBackupDestination
		backupCreateS3Destination string
		backupCreatePolicyID      string
		backupCreateLocal         bool
	}
	cmd := &cobra.Command{
		Use:   "create <volume-name>",
		Short: "Create a volume backup",
		Long: `Back up a volume. With no flags the backup is stored locally; --s3-destination alone stores it in S3, and
--local together with --s3-destination stores it in both. --policy-id uses the settings of a saved policy.`,
		Example: `  arcane-cli volumes backups create app-data
  arcane-cli volumes backups create app-data --s3-destination offsite --local`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			allowPrompt := cmdutil.AllowPrompt(cmd)
			resolved, _, err := volumeRef.Resolve(cmd.Context(), c, args[0], allowPrompt)
			if err != nil {
				return err
			}
			s3Destination, err := backups.ResolveS3Destination(cmd, c, opts.backupCreateS3Destination)
			if err != nil {
				return err
			}
			destination := opts.backupCreateDestination
			if destination == "" && s3Destination.ID != "" {
				destination = kit.Ternary(opts.backupCreateLocal, types.VolumeBackupDestinationLocalS3, types.VolumeBackupDestinationS3)
			}
			policyID := opts.backupCreatePolicyID
			if policyID != "" {
				_, ids, policyErr := currentVolumePolicies(cmd, c, resolved.Name)
				if policyErr != nil {
					return policyErr
				}
				index, findErr := backups.FindPolicy(ids, policyID)
				if findErr != nil {
					return findErr
				}
				policyID = ids[index]
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.VolumeBackupEntry]{
				Method: http.MethodPost,
				Path:   clitypes.VolumeBackups(c.EnvID(), resolved.Name),
				Body: types.CreateVolumeBackupRequest{
					Destination:     destination,
					PolicyID:        policyID,
					S3DestinationID: s3Destination.ID,
				},
				FailureMessage: "failed to create backup",
				Render: func(data types.VolumeBackupEntry) error {
					output.Success("Backup %s of volume %s started", backups.ShortID(data.ID), resolved.Name)
					output.KeyValue("Stored In", backups.StoredIn(data.Destination, cmp.Or(data.S3DestinationName, s3Destination.Name)))
					backups.PrintActivity(kit.FromPtr(data.ActivityID), c.EnvID())
					return nil
				},
			})
		},
	}
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.backupCreateDestination, "destination", "", "",
		"Backup destination (inferred from --local/--s3-destination when omitted)",
		types.VolumeBackupDestinationLocal, types.VolumeBackupDestinationS3, types.VolumeBackupDestinationLocalS3)
	cmd.Flags().StringVar(&opts.backupCreateS3Destination, "s3-destination", "", "S3 destination name or ID")
	cmd.Flags().BoolVar(&opts.backupCreateLocal, "local", false, "Also keep a local copy when backing up to S3")
	cmd.Flags().StringVar(&opts.backupCreatePolicyID, "policy-id", "", "Backup policy whose settings should be used")
	return cmd
}

func newBackupsRestoreCmd() *cobra.Command {
	var opts struct {
		restoreArchiveFile string
		selection          backups.RestoreSelection
		forceFlag          bool
	}
	cmd := &cobra.Command{
		Use:   "restore <volume-name> [backup-id]",
		Short: "Restore a volume from a backup",
		Example: `  arcane-cli volumes backups restore app-data <backup-id>
  arcane-cli volumes backups restore app-data <backup-id> --path conf/nginx.conf
  arcane-cli volumes backups restore app-data --file app-data.tar.gz`,
		Long: `Restore a volume from an existing backup, or from a local tar.gz archive.

With a backup ID everything in the volume is replaced, and a deleted volume is created again. Add --path,
--search or --all-files to restore only those files over the current ones. With --file a local tar.gz backup
archive is uploaded and replaces the contents of the volume (no backup ID).

Containers that use the volume are stopped during the restore. Arcane takes a safety backup of an existing
volume first.`,
		Args:         cobra.RangeArgs(1, 2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.restoreArchiveFile != "" && len(args) == 2 {
				return errors.New("--file and a backup ID are mutually exclusive")
			}
			if opts.restoreArchiveFile == "" && len(args) < 2 {
				return errors.New("a backup ID or --file is required")
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			allowPrompt := !opts.forceFlag && cmdutil.AllowPrompt(cmd)
			volumeName, backupID := args[0], ""
			if opts.restoreArchiveFile == "" {
				backup, _, resolveErr := backupRef.Resolve(cmd.Context(), c, args[1], allowPrompt)
				if resolveErr != nil {
					return resolveErr
				}
				volumeName, backupID = backup.ResourceName, backup.ID
			}
			if args[0] != volumeName || opts.restoreArchiveFile != "" {
				resolved, _, resolveErr := volumeRef.Resolve(cmd.Context(), c, args[0], allowPrompt)
				if resolveErr != nil {
					return resolveErr
				}
				if opts.restoreArchiveFile == "" && resolved.Name != volumeName {
					return fmt.Errorf("backup %s belongs to volume %s, not %s", args[1], volumeName, resolved.Name)
				}
				volumeName = resolved.Name
			}

			confirmation := fmt.Sprintf("Replace everything in volume %s with %s?", volumeName, kit.Ternary(backupID == "", opts.restoreArchiveFile, "backup "+backups.ShortID(backupID)))
			if opts.selection.Selected() {
				confirmation = fmt.Sprintf("Overwrite files in volume %s with %s from backup %s?", volumeName, &opts.selection, backups.ShortID(backupID))
			}
			confirmed, confirmationErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: confirmation + " Containers that use the volume are stopped meanwhile, and a safety backup is taken first.",
				Force: opts.forceFlag,
			})
			if confirmationErr != nil || !confirmed {
				return confirmationErr
			}
			if opts.restoreArchiveFile != "" {
				c.SetTimeout(30 * time.Minute)
				sessionID, uploadErr := cmdutil.UploadFileInChunks(cmd.Context(), c, cmdutil.UploadOptions{
					Kind:         types.UploadKindVolumeBackup,
					FilePath:     opts.restoreArchiveFile,
					Target:       volumeName,
					ShowProgress: !cmdutil.JSONOutputEnabled(cmd),
				})
				if uploadErr != nil {
					return uploadErr
				}
				restoreErr := cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
					Method:         http.MethodPost,
					Path:           clitypes.VolumeBackupUploadRestore(c.EnvID(), volumeName),
					Body:           types.UploadConsumeRequest{UploadID: sessionID},
					FailureMessage: "failed to upload and restore backup",
					Render: func(types.MessageResponse) error {
						output.Success("Volume %s restored from %s", volumeName, opts.restoreArchiveFile)
						return nil
					},
				})
				if restoreErr != nil {
					cmdutil.AbortUploadSession(cmd.Context(), c, types.UploadKindVolumeBackup, sessionID)
				}
				return restoreErr
			}
			spec := cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.VolumeBackupAction(c.EnvID(), volumeName, backupID, "restore"),
				FailureMessage: "failed to restore backup",
				Timeout:        30 * time.Minute,
				Render: func(types.MessageResponse) error {
					output.Success("Volume %s restored from backup %s", volumeName, backups.ShortID(backupID))
					return nil
				},
			}
			if opts.selection.Selected() {
				spec.Path = clitypes.VolumeBackupAction(c.EnvID(), volumeName, backupID, "restorefiles")
				spec.Body = opts.selection.Request()
				spec.FailureMessage = "failed to restore backup files"
				spec.Render = func(types.MessageResponse) error {
					output.Success("Restored %s into volume %s from backup %s", &opts.selection, volumeName, backups.ShortID(backupID))
					return nil
				}
			}
			return cmdutil.Run(cmd, c, spec)
		},
	}
	opts.selection.AddFlags(cmd)
	cmd.Flags().StringVar(&opts.restoreArchiveFile, "file", "", "Local tar.gz backup archive to upload and restore")
	cmd.Flags().BoolVarP(&opts.forceFlag, "force", "f", false, "Restore without confirmation")
	for _, name := range []string{"path", "search", "all-files"} {
		cmd.MarkFlagsMutuallyExclusive("file", name)
	}
	return cmd
}

func newBackupsDeleteCmd() *cobra.Command {
	var opts struct {
		forceFlag bool
	}
	cmd := &cobra.Command{
		Use:          "delete <backup-id>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete a volume backup",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, backup, err := resolveBackup(cmd, args[0])
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.forceFlag,
				Prompt:         backups.DeletePrompt(backup),
				Path:           clitypes.VolumeBackup(c.EnvID(), backup.ID),
				FailureMessage: "failed to delete backup",
				SuccessMessage: fmt.Sprintf("Backup %s of volume %s deleted", backups.ShortID(backup.ID), backup.ResourceName),
			})
		},
	}
	cmd.Flags().BoolVarP(&opts.forceFlag, "force", "f", false, "Delete without confirmation")
	return cmd
}

func newBackupsUploadCmd() *cobra.Command {
	var opts struct {
		backupUploadS3Destination string
	}
	cmd := &cobra.Command{
		Use:          "upload <backup-id>",
		Short:        "Upload an existing local backup to an S3 destination",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, backup, err := resolveBackup(cmd, args[0])
			if err != nil {
				return err
			}

			// Uploading large backups can take a long time
			c.SetTimeout(30 * time.Minute)

			s3Destination, err := backups.ResolveS3Destination(cmd, c, opts.backupUploadS3Destination)
			if err != nil {
				return err
			}
			req := types.UploadVolumeBackupRequest{S3DestinationID: s3Destination.ID}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.VolumeBackupEntry]{
				Method:         http.MethodPost,
				Path:           clitypes.VolumeBackupUpload(c.EnvID(), backup.ID),
				Body:           req,
				FailureMessage: "failed to upload backup",
				Render: func(types.VolumeBackupEntry) error {
					output.Success("Backup %s of volume %s uploaded to %s", backups.ShortID(backup.ID), backup.ResourceName, s3Destination.Name)
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.backupUploadS3Destination, "s3-destination", "", "S3 destination name or ID to upload to")
	_ = cmd.MarkFlagRequired("s3-destination")
	return cmd
}

func newBackupsDownloadCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "download <backup-id> [output-file]",
		Short: "Download a volume backup archive",
		Long:  "Download a volume backup as a .tar.gz archive. Use - as the output file to write it to stdout.",
		Example: `  arcane-cli volumes backups download <backup-id> app-data.tar.gz
  arcane-cli volumes backups download <backup-id> - | tar -tz`,
		Args:         cobra.RangeArgs(1, 2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 2 && args[1] == "-" {
				if err := checkStdoutTarget(cmd); err != nil {
					return err
				}
			}
			c, backup, err := resolveBackup(cmd, args[0])
			if err != nil {
				return err
			}

			// Downloading large backups can take a long time
			c.SetTimeout(30 * time.Minute)

			resp, err := c.Request(cmd.Context(), http.MethodGet, clitypes.VolumeBackupDownload(c.EnvID(), backup.ID), nil)
			if err != nil {
				return fmt.Errorf("failed to download backup: %w", err)
			}
			defer func() { _ = resp.Body.Close() }()
			if ensureSuccessStatusErr := cmdutil.EnsureSuccessStatus(resp); ensureSuccessStatusErr != nil {
				return fmt.Errorf("failed to download backup: %w", ensureSuccessStatusErr)
			}

			outputFile := ""
			if len(args) == 2 {
				outputFile = args[1]
			}
			if outputFile == "-" {
				if _, copyErr := output.Copy(cmd.Context(), output.Stdout(), resp.Body, output.TransferOptions{}); copyErr != nil {
					return fmt.Errorf("failed to download backup: %w", copyErr)
				}
				return nil
			}
			if outputFile == "" {
				outputFile = backup.ID + ".tar.gz"
				if _, params, parseErr := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); parseErr == nil {
					outputFile = cmp.Or(params["filename"], outputFile)
				}
			}

			outputPath, openErr := filepath.Abs(outputFile)
			if openErr != nil {
				return fmt.Errorf("failed to create file %s: %w", outputFile, openErr)
			}
			file, openErr := acfs.Host{Special: true}.OpenFile(cmd.Context(), outputPath, acfs.OpenOptions{
				Mode:     0o600,
				Write:    true,
				Create:   true,
				Truncate: true,
			})
			if openErr != nil {
				return fmt.Errorf("failed to create file %s: %w", outputFile, openErr)
			}
			written, copyErr := output.Copy(cmd.Context(), file, resp.Body, output.TransferOptions{
				Total:        resp.ContentLength,
				Label:        "Downloading backup",
				ShowProgress: !cmdutil.JSONOutputEnabled(cmd),
			})
			if copyErr != nil {
				_ = file.Close()
				return fmt.Errorf("failed to write file %s: %w", outputFile, copyErr)
			}
			if closeErr := file.Close(); closeErr != nil {
				return fmt.Errorf("failed to write file %s: %w", outputFile, closeErr)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(struct {
					Path  string `json:"path"`
					Bytes int64  `json:"bytes"`
				}{outputFile, written})
			}
			output.Success("Saved %s (%s)", outputFile, output.Bytes(written))
			return nil
		},
	}
	return cmd
}

func newBackupsFilesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "files <backup-id>",
		Short:        "List every file in a volume backup",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, backup, err := resolveBackup(cmd, args[0])
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[[]string]{
				Method:         http.MethodGet,
				Path:           clitypes.VolumeBackupFiles(c.EnvID(), backup.ID),
				FailureMessage: "failed to list backup files",
				Render: func(data []string) error {
					for _, file := range data {
						_, _ = fmt.Fprintln(output.Stdout(), file)
					}
					return nil
				},
			})
		},
	}
	return cmd
}

func newBackupsGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "get <backup-id>",
		Short:        "Show a volume backup",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			_, backup, err := resolveBackup(cmd, args[0])
			if err != nil {
				return err
			}
			return backups.PrintBackup(cmd, backup)
		},
	}
}

func newBackupsBrowseCmd() *cobra.Command {
	var opts backups.BrowseOptions
	cmd := &cobra.Command{
		Use:   "browse <backup-id> [folder]",
		Short: "List one folder of a volume backup, or search it",
		Example: `  arcane-cli volumes backups browse 1a2b3c4d
  arcane-cli volumes backups browse 1a2b3c4d conf
  arcane-cli volumes backups browse 1a2b3c4d --search nginx`,
		Args:         cobra.RangeArgs(1, 2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, backup, err := resolveBackup(cmd, args[0])
			if err != nil {
				return err
			}
			folder := ""
			if len(args) == 2 {
				folder = args[1]
			}
			return opts.Run(cmd, c, backups.BrowseRequest{
				Method: http.MethodGet,
				Path:   clitypes.VolumeBackupFilesBrowse(c.EnvID(), backup.ID),
				Folder: folder,
			})
		},
	}
	opts.AddFlags(cmd)
	return cmd
}

func newBackupsContainsCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "contains <backup-id> <path>",
		Short:        "Check whether a volume backup holds a file or folder",
		Long:         "Check whether a volume backup holds a file or folder. The command fails when it does not, so scripts can test for it.",
		Example:      `  arcane-cli volumes backups contains 1a2b3c4d conf/nginx.conf`,
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, backup, err := resolveBackup(cmd, args[0])
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[backupHasPath]{
				Method:         http.MethodGet,
				Path:           cmdutil.AppendQuery(clitypes.VolumeBackupFilesExists(c.EnvID(), backup.ID), url.Values{"path": {args[1]}}),
				FailureMessage: "failed to check the backup",
				Render: func(data backupHasPath) error {
					if data.Exists {
						output.Success("Backup %s holds %s", backups.ShortID(backup.ID), args[1])
					}
					return nil
				},
				Check: func(data backupHasPath) error {
					if !data.Exists {
						return fmt.Errorf("backup %s does not hold %s", backups.ShortID(backup.ID), args[1])
					}
					return nil
				},
			})
		},
	}
}

func newBackupsDiscoverCmd() *cobra.Command {
	var opts struct {
		s3Destination string
		local         bool
	}
	cmd := &cobra.Command{
		Use:   "discover",
		Short: "Find volume backups in local storage or an S3 destination",
		Long: `Scan a storage location for volume backups that Arcane does not list, such as after a reinstall, and add them.
S3 destinations are also searched for the backups of other Arcane instances. Nothing is deleted.`,
		Example:      `  arcane-cli volumes backups discover --s3-destination offsite --agent 0`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			s3Destination, err := backups.ResolveS3Destination(cmd, c, opts.s3Destination)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.DiscoverVolumeBackupsResponse]{
				Method: http.MethodPost,
				Path:   clitypes.VolumeBackupsDiscover(c.EnvID()),
				Body: types.DiscoverBackupsRequest{
					Destination:     kit.Ternary(opts.local, types.VolumeBackupDestinationLocal, types.VolumeBackupDestinationS3),
					S3DestinationID: s3Destination.ID,
				},
				FailureMessage: "failed to discover volume backups",
				Render: func(data types.DiscoverVolumeBackupsResponse) error {
					backups.PrintDiscovered(data.Count, data.Errors)
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.s3Destination, "s3-destination", "", "S3 destination name or ID to search")
	cmd.Flags().BoolVar(&opts.local, "local", false, "Search local backup storage instead of an S3 destination")
	cmd.MarkFlagsOneRequired("s3-destination", "local")
	cmd.MarkFlagsMutuallyExclusive("s3-destination", "local")
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func checkStdoutTarget(cmd *cobra.Command) error {
	if cmdutil.JSONOutputEnabled(cmd) {
		return errors.New("- writes the file itself to stdout; pass a file name with --json, or drop --json")
	}
	if output.IsTerminal(output.Stdout()) {
		return errors.New("the file would be printed to the terminal; redirect the output or pass a file name")
	}
	return nil
}

func resolveBackup(cmd *cobra.Command, identifier string) (*client.Client, *types.SystemVolumeBackupHistoryEntry, error) {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return nil, nil, err
	}
	backup, _, err := backupRef.Resolve(cmd.Context(), c, identifier, cmdutil.AllowPrompt(cmd))
	return c, backup, err
}

func runBackupList(cmd *cobra.Command, args []string, opts backupListOptions) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}

	allowPrompt := cmdutil.AllowPrompt(cmd)
	resolved, _, err := volumeRef.Resolve(cmd.Context(), c, args[0], allowPrompt)
	if err != nil {
		return err
	}

	path, err := cmdutil.ApplyPaginationParams(cmd, clitypes.VolumeBackups(c.EnvID(), resolved.Name), cmdutil.ListParams{
		Resource:        "backups",
		Limit:           opts.limitFlag,
		FallbackDefault: 20,
		Start:           opts.startFlag,
		All:             opts.allFlag,
	})
	if err != nil {
		return fmt.Errorf("failed to build pagination query: %w", err)
	}

	query := url.Values{"includeTotal": {"true"}}
	for name, value := range map[string]string{
		"search": opts.searchFlag,
		"sort":   opts.sortFlag,
		"order":  opts.orderFlag,
		"type":   string(opts.managedFlag),
	} {
		if value != "" {
			query.Set(name, value)
		}
	}

	resp, err := c.Request(cmd.Context(), http.MethodGet, cmdutil.AppendQuery(path, query), nil)
	if err != nil {
		return fmt.Errorf("failed to list backups: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, readErr := cmdutil.ReadJSONBody(resp)
	if readErr != nil {
		return fmt.Errorf("failed to list backups: %w", readErr)
	}
	if cmdutil.JSONOutputEnabled(cmd) {
		return cmdutil.PrintRawJSON(body)
	}
	var result types.PaginatedWithWarnings[types.VolumeBackup]
	if decodeErr := json.Unmarshal(body, &result); decodeErr != nil {
		return fmt.Errorf("failed to list backups: failed to decode response: %w", decodeErr)
	}

	headers := []string{"ID", "SIZE", "CREATED", "STATUS", "TRIGGER", "STORED IN"}
	rows := make([][]string, len(result.Data))
	for i, backup := range result.Data {
		rows[i] = []string{
			backups.ShortID(backup.ID),
			output.Bytes(backup.Size),
			output.Time(backup.CreatedAt),
			backup.Status,
			backup.Trigger,
			backups.StoredIn(backup.Destination, backup.S3DestinationName),
		}
	}

	if tableErr := cmdutil.PrintTable(cmd, headers, rows, cmdutil.TableSummary{Resource: "backups", Total: result.Pagination.TotalItems, Paginated: true}); tableErr != nil {
		return tableErr
	}
	for _, warning := range result.Warnings {
		output.Warning("%s", warning)
	}
	return nil
}

func renderVolumePolicies(name string, data types.VolumeBackupPolicyCollection) error {
	output.Header("Backup Policies: %s", name)
	if len(data.Policies) == 0 {
		output.Info("No backup policies. Create one with `arcane-cli volumes backups policy create %s --schedule <cron>`", name)
		return nil
	}

	headers := []string{"ID", "ENABLED", "SCHEDULE", "KEEP", "STORED IN", "STOPS CONTAINERS", "LAST RUN"}
	rows := make([][]string, len(data.Policies))
	for i, p := range data.Policies {
		remote := kit.Ternary(p.LocalEnabled, types.VolumeBackupDestinationLocalS3, types.VolumeBackupDestinationS3)
		lastRun := "never"
		if p.LastRun != nil {
			lastRun = p.LastRun.CreatedAt
			if created, err := time.Parse(time.RFC3339, p.LastRun.CreatedAt); err == nil {
				lastRun = output.Time(created)
			}
			lastRun += " (" + p.LastRun.Status + ")"
		}
		rows[i] = []string{
			backups.ShortID(p.ID),
			kit.Ternary(p.Enabled, "Yes", "No"),
			p.Schedule,
			kit.Ternary(p.RetentionCount == 0, "all", strconv.Itoa(p.RetentionCount)),
			backups.StoredIn(kit.Ternary(p.S3Enabled, remote, types.VolumeBackupDestinationLocal), p.S3DestinationName),
			kit.Ternary(p.StopContainers, "Yes", "No"),
			lastRun,
		}
	}
	return output.Table(headers, rows)
}

func currentVolumePolicies(cmd *cobra.Command, c *client.Client, name string) ([]types.UpdateBackupPolicy, []string, error) {
	current, err := c.GetJSON[types.VolumeBackupPolicyCollection](cmd.Context(), clitypes.VolumeBackupPolicy(c.EnvID(), name))
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get current backup policies: %w", err)
	}
	policies := make([]types.UpdateBackupPolicy, len(current.Data.Policies))
	ids := make([]string, len(current.Data.Policies))
	for i, p := range current.Data.Policies {
		ids[i] = p.ID
		policies[i] = types.UpdateBackupPolicy{
			ID:              p.ID,
			Enabled:         p.Enabled,
			Schedule:        p.Schedule,
			RetentionCount:  p.RetentionCount,
			StopContainers:  p.StopContainers,
			LocalEnabled:    p.LocalEnabled,
			S3Enabled:       p.S3Enabled,
			S3DestinationID: p.S3DestinationID,
		}
	}
	return policies, ids, nil
}

func saveVolumePolicies(cmd *cobra.Command, c *client.Client, name, done string, policies []types.UpdateBackupPolicy) error {
	return cmdutil.Run(cmd, c, cmdutil.Spec[types.VolumeBackupPolicyCollection]{
		Method:         http.MethodPut,
		Path:           clitypes.VolumeBackupPolicy(c.EnvID(), name),
		Body:           types.UpdateVolumeBackupPolicies{Policies: policies},
		FailureMessage: "failed to update backup policies",
		Render: func(data types.VolumeBackupPolicyCollection) error {
			output.Success("%s", done)
			return renderVolumePolicies(name, data)
		},
	})
}

func runPolicyChange(cmd *cobra.Command, volumeName, done string, opts backupPolicyOptions) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}
	resolved, _, err := volumeRef.Resolve(cmd.Context(), c, volumeName, cmdutil.AllowPrompt(cmd))
	if err != nil {
		return err
	}
	policies, err := volumeBackupPolicies(cmd, c, resolved.Name, opts)
	if err != nil {
		return err
	}
	return saveVolumePolicies(cmd, c, resolved.Name, fmt.Sprintf(done, resolved.Name), policies)
}

func volumeBackupPolicies(cmd *cobra.Command, c *client.Client, name string, opts backupPolicyOptions) ([]types.UpdateBackupPolicy, error) {
	if opts.policyFile != "" {
		policyPath, readFileErr := filepath.Abs(opts.policyFile)
		if readFileErr != nil {
			return nil, fmt.Errorf("failed to read policy file: %w", readFileErr)
		}
		raw, readFileErr := acfs.Host{Special: true}.ReadFile(cmd.Context(), policyPath)
		if readFileErr != nil {
			return nil, fmt.Errorf("failed to read policy file: %w", readFileErr)
		}
		var payload types.UpdateVolumeBackupPolicies
		if unmarshalErr := json.Unmarshal(raw, &payload); unmarshalErr != nil {
			return nil, fmt.Errorf("failed to parse policy file: %w", unmarshalErr)
		}
		return payload.Policies, nil
	}

	policies, ids, err := currentVolumePolicies(cmd, c, name)
	if err != nil {
		return nil, err
	}
	var targetIndex int
	if opts.create || (len(policies) == 0 && opts.policyID == "") {
		if opts.policySchedule == "" {
			return nil, errors.New("--schedule is required when creating a new backup policy")
		}
		// New policies default to local storage unless --local was set explicitly.
		policies = append(policies, types.UpdateBackupPolicy{
			Enabled:        opts.create,
			RetentionCount: opts.policyRetention,
			LocalEnabled:   true,
		})
		targetIndex = len(policies) - 1
	} else if targetIndex, err = backups.FindPolicy(ids, opts.policyID); err != nil {
		return nil, fmt.Errorf("volume %s: %w; run `arcane-cli volumes backups policy %s` and use --policy-id", name, err, name)
	}

	target := &policies[targetIndex]
	if cmd.Flags().Changed("enabled") {
		target.Enabled = opts.policyEnabled
	}
	if cmd.Flags().Changed("schedule") {
		target.Schedule = opts.policySchedule
	}
	if cmd.Flags().Changed("retention") {
		target.RetentionCount = opts.policyRetention
	}
	if cmd.Flags().Changed("stop-containers") {
		target.StopContainers = opts.policyStopContainers
	}
	if cmd.Flags().Changed("local") {
		target.LocalEnabled = opts.policyLocal
	}
	if cmd.Flags().Changed("s3") {
		target.S3Enabled = opts.policyS3
	}
	if cmd.Flags().Changed("s3-destination") {
		s3Destination, resolveErr := backups.ResolveS3Destination(cmd, c, opts.policyS3Destination)
		if resolveErr != nil {
			return nil, resolveErr
		}
		target.S3DestinationID = s3Destination.ID
		if !cmd.Flags().Changed("s3") {
			target.S3Enabled = true
		}
	}
	return policies, nil
}
