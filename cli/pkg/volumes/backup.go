package volumes

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"time"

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
	backupListOptions struct {
		limitFlag int
		startFlag int
		allFlag   bool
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
	}
)

var backupRef = cmdutil.ResourceRef[types.VolumeBackupEntry, types.VolumeBackupEntry]{
	EnvironmentScoped: true, Singular: "backup", Plural: "backups", IDHint: "the backup ID", ListCmd: "arcane-cli volumes backups list <volume-name>",
	SearchCandidates: func(ctx context.Context, c *client.Client, identifier string) ([]types.VolumeBackupEntry, error) {
		volumes, err := c.GetJSON[[]types.Volume](ctx, clitypes.Volumes(c.EnvID())+"?limit=-1")
		if err != nil {
			return nil, err
		}
		var matches []types.VolumeBackupEntry
		var failures []error
		for _, item := range volumes.Data {
			backups, listErr := c.GetJSON[[]types.VolumeBackupEntry](ctx, clitypes.VolumeBackups(c.EnvID(), item.Name)+"?limit=-1")
			if listErr != nil {
				failures = append(failures, fmt.Errorf("%s: %w", item.Name, listErr))
				continue
			}
			matches = append(matches, slices.DeleteFunc(backups.Data, func(entry types.VolumeBackupEntry) bool { return entry.ID != identifier })...)
		}
		return matches, errors.Join(failures...)
	},
	Label:   func(item types.VolumeBackupEntry) string { return item.VolumeName + " (" + item.ID + ")" },
	Promote: func(item types.VolumeBackupEntry) *types.VolumeBackupEntry { return &item },
}

func newRenameCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "rename",
		Synopsis: "Rename an unused volume",
		Usage:    "<volume-name> <new-name>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Rename without confirmation"},
		},
		Before: cmdutil.ExactArgs(2),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				forceFlag bool
			}{
				forceFlag: cmd.Flag[bool]("force"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			allowPrompt := !opts.forceFlag && cmdutil.AllowPrompt(cmd)
			resolved, _, err := volumeRef.Resolve(cmd.Ctx, c, cmd.Args[0], allowPrompt)
			if err != nil {
				return err
			}

			confirmed, confirmationErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: fmt.Sprintf("Rename volume %s to %s? The volume is copied and the source is removed.", resolved.Name, cmd.Args[1]),
				Force: opts.forceFlag,
			})
			if confirmationErr != nil || !confirmed {
				return confirmationErr
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Volume]{
				Method:         http.MethodPost,
				Path:           clitypes.VolumeRename(c.EnvID(), resolved.Name),
				Body:           types.VolumeRename{Name: cmd.Args[1]},
				FailureMessage: "failed to rename volume",
				Render: func(data types.Volume) error {
					output.Success("Volume %s renamed to %s", resolved.Name, data.Name)
					return nil
				},
			})
		},
	}
	return cmd
}

func newBackupsPolicyCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "policy",
		Synopsis: "Show volume backup policies",
		Usage:    "<volume-name>",
		Commands: cli.Commands{
			newBackupsPolicyUpdateCmd(),
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			allowPrompt := cmdutil.AllowPrompt(cmd)
			resolved, _, err := volumeRef.Resolve(cmd.Ctx, c, cmd.Args[0], allowPrompt)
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
	return cmd
}

func newBackupsPolicyUpdateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "update",
		Synopsis: "Update volume backup policies",
		Usage:    "<volume-name>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "enabled", Usage: "Enable or disable the policy"},
			cli.Flag[string]{Name: "schedule", Usage: "Backup schedule (cron expression)"},
			cli.Flag[int]{Name: "retention", Default: 7, Usage: "Number of backups to retain"},
			cli.Flag[bool]{Name: "stop-containers", Usage: "Stop containers using the volume during backup"},
			cli.Flag[bool]{Name: "local", Usage: "Store backups locally"},
			cli.Flag[bool]{Name: "s3", Usage: "Store backups in S3"},
			cli.Flag[string]{Name: "s3-destination", Usage: "Saved S3 destination ID"},
			cli.Flag[string]{Name: "policy-id", Usage: "Policy to update when the volume has multiple policies"},
			cli.Flag[string]{Name: "file", Usage: "JSON file with the full policy collection to PUT"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := backupPolicyOptions{
				policyEnabled:        cmd.Flag[bool]("enabled"),
				policySchedule:       cmd.Flag[string]("schedule"),
				policyRetention:      cmd.Flag[int]("retention"),
				policyStopContainers: cmd.Flag[bool]("stop-containers"),
				policyLocal:          cmd.Flag[bool]("local"),
				policyS3:             cmd.Flag[bool]("s3"),
				policyS3Destination:  cmd.Flag[string]("s3-destination"),
				policyID:             cmd.Flag[string]("policy-id"),
				policyFile:           cmd.Flag[string]("file"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			allowPrompt := cmdutil.AllowPrompt(cmd)
			resolved, _, err := volumeRef.Resolve(cmd.Ctx, c, cmd.Args[0], allowPrompt)
			if err != nil {
				return err
			}

			payload, policyErr := volumeBackupPolicies(cmd, c, resolved.Name, opts)
			if policyErr != nil {
				return policyErr
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.VolumeBackupPolicyCollection]{
				Method:         http.MethodPut,
				Path:           clitypes.VolumeBackupPolicy(c.EnvID(), resolved.Name),
				Body:           payload,
				FailureMessage: "failed to update backup policies",
				Render: func(data types.VolumeBackupPolicyCollection) error {
					output.Success("Backup policies for volume %s saved successfully", resolved.Name)
					return renderVolumePolicies(resolved.Name, data)
				},
			})
		},
	}
	return cmd
}

func newBackupsCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "backups",
		Synopsis: "Manage volume backups",
		Usage:    "<volume-name>",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of backups to show"},
			cli.Flag[int]{Name: "start", Usage: cmdutil.StartFlagUsage},
			cli.Flag[bool]{Name: "all", Short: "a", Usage: cmdutil.AllFlagUsage},
		},
		Commands: cli.Commands{
			newBackupsListCmd(),
			newBackupsPolicyCmd(),
			newBackupsCreateCmd(),
			newBackupsRestoreCmd(),
			newBackupsDeleteCmd(),
			newBackupsUploadCmd(),
			newBackupsDownloadCmd(),
			newBackupsFilesCmd(),
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := backupListOptions{
				limitFlag: cmd.Flag[int]("limit"),
				startFlag: cmd.Flag[int]("start"),
				allFlag:   cmd.Flag[bool]("all"),
			}
			return runBackupList(cmd, cmd.Args, opts)
		},
	}
	return cmd
}

func newBackupsListCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List volume backups",
		Usage:    "<volume-name>",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of backups to show"},
			cli.Flag[int]{Name: "start", Usage: cmdutil.StartFlagUsage},
			cli.Flag[bool]{Name: "all", Short: "a", Usage: cmdutil.AllFlagUsage},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := backupListOptions{
				limitFlag: cmd.Flag[int]("limit"),
				startFlag: cmd.Flag[int]("start"),
				allFlag:   cmd.Flag[bool]("all"),
			}
			return runBackupList(cmd, cmd.Args, opts)
		},
	}
	return cmd
}

func newBackupsCreateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "create",
		Synopsis: "Create a volume backup",
		Usage:    "<volume-name>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "destination", Usage: "Backup destination (local, s3, local_s3)"},
			cli.Flag[string]{Name: "s3-destination", Usage: "Saved S3 destination ID for a remote backup"},
			cli.Flag[string]{Name: "policy-id", Usage: "Backup policy whose settings should be used"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				backupCreateDestination   string
				backupCreateS3Destination string
				backupCreatePolicyID      string
			}{
				backupCreateDestination:   cmd.Flag[string]("destination"),
				backupCreateS3Destination: cmd.Flag[string]("s3-destination"),
				backupCreatePolicyID:      cmd.Flag[string]("policy-id"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			allowPrompt := cmdutil.AllowPrompt(cmd)
			resolved, _, err := volumeRef.Resolve(cmd.Ctx, c, cmd.Args[0], allowPrompt)
			if err != nil {
				return err
			}

			req := types.CreateVolumeBackupRequest{
				Destination:     types.VolumeBackupDestination(opts.backupCreateDestination),
				PolicyID:        opts.backupCreatePolicyID,
				S3DestinationID: opts.backupCreateS3Destination,
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.VolumeBackupEntry]{
				Method:         http.MethodPost,
				Path:           clitypes.VolumeBackups(c.EnvID(), resolved.Name),
				Body:           req,
				FailureMessage: "failed to create backup",
				Render: func(data types.VolumeBackupEntry) error {
					output.Success("Backup started for volume %s", resolved.Name)
					output.KeyValue("ID", data.ID)
					output.KeyValue("Status", data.Status)
					output.KeyValue("Destination", string(data.Destination))
					if data.Size > 0 {
						output.KeyValue("Size", output.Bytes(data.Size))
					}
					return nil
				},
			})
		},
	}
	return cmd
}

func newBackupsRestoreCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "restore",
		Synopsis: "Restore a volume from a backup",
		Usage:    "<volume-name> [backup-id]",
		Help: `Restore a volume from an existing backup, or from a local tar.gz archive.

With a backup ID the whole backup is restored; add one or more --path flags to
restore only those paths. With --file a local tar.gz backup archive is uploaded
and restored instead (no backup ID).`,
		Flags: cli.Flags{
			cli.Flag[[]string]{Name: "path", Usage: "Restore only this path from the backup (repeatable)"},
			cli.Flag[string]{Name: "file", Usage: "Local tar.gz backup archive to upload and restore"},
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Restore without confirmation"},
		},
		Before: func(cmd *cli.Context) error {
			if err := cmdutil.RangeArgs(1, 2)(cmd); err != nil {
				return err
			}
			return cmdutil.ExclusiveFlags(cmd, "file", "path")
		},
		Run: func(cmd *cli.Context) error {
			opts := struct {
				restoreArchiveFile string
				restorePaths       []string
				forceFlag          bool
			}{
				restorePaths:       cmd.Flag[[]string]("path"),
				restoreArchiveFile: cmd.Flag[string]("file"),
				forceFlag:          cmd.Flag[bool]("force"),
			}

			if opts.restoreArchiveFile != "" && len(cmd.Args) == 2 {
				return errors.New("--file and a backup ID are mutually exclusive")
			}
			if opts.restoreArchiveFile == "" && len(cmd.Args) < 2 {
				return errors.New("a backup ID or --file is required")
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			allowPrompt := !opts.forceFlag && cmdutil.AllowPrompt(cmd)
			resolved, _, err := volumeRef.Resolve(cmd.Ctx, c, cmd.Args[0], allowPrompt)
			if err != nil {
				return err
			}

			backupID := ""
			confirmation := fmt.Sprintf("Restore volume %s from %s? Current volume contents will be replaced.", resolved.Name, opts.restoreArchiveFile)
			if opts.restoreArchiveFile == "" {
				backupID = cmd.Args[1]
				confirmation = fmt.Sprintf("Restore volume %s from backup %s? Current volume contents will be replaced.", resolved.Name, backupID)
				if len(opts.restorePaths) > 0 {
					confirmation = fmt.Sprintf("Restore %d path(s) into volume %s from backup %s?", len(opts.restorePaths), resolved.Name, backupID)
				}
			}
			confirmed, confirmationErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: confirmation, Force: opts.forceFlag})
			if confirmationErr != nil || !confirmed {
				return confirmationErr
			}
			if opts.restoreArchiveFile != "" {
				c.SetTimeout(30 * time.Minute)
				sessionID, uploadErr := cmdutil.UploadFileInChunks(cmd.Ctx, c, cmdutil.UploadOptions{
					Kind:         types.UploadKindVolumeBackup,
					FilePath:     opts.restoreArchiveFile,
					Target:       resolved.Name,
					ShowProgress: !cmdutil.JSONOutputEnabled(cmd),
				})
				if uploadErr != nil {
					return uploadErr
				}
				restoreErr := cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
					Method:         http.MethodPost,
					Path:           clitypes.VolumeBackupUploadRestore(c.EnvID(), resolved.Name),
					Body:           types.UploadConsumeRequest{UploadID: sessionID},
					FailureMessage: "failed to upload and restore backup",
					Render: func(types.MessageResponse) error {
						output.Success("Backup uploaded and restored into volume %s successfully", resolved.Name)
						return nil
					},
				})
				if restoreErr != nil {
					cmdutil.AbortUploadSession(cmd.Ctx, c, types.UploadKindVolumeBackup, sessionID)
				}
				return restoreErr
			}
			spec := cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.VolumeBackupAction(c.EnvID(), resolved.Name, backupID, "restore"),
				FailureMessage: "failed to restore backup",
				Render: func(types.MessageResponse) error {
					output.Success("%s", fmt.Sprintf("Restore of volume %s from backup %s initiated", resolved.Name, backupID))
					return nil
				},
			}
			if len(opts.restorePaths) > 0 {
				spec.Path = clitypes.VolumeBackupAction(c.EnvID(), resolved.Name, backupID, "restorefiles")
				spec.Body = types.BackupRestoreSelection{Paths: opts.restorePaths}
				spec.FailureMessage = "failed to restore backup files"
				spec.Render = func(types.MessageResponse) error {
					output.Success("Restore of %d path(s) into volume %s initiated", len(opts.restorePaths), resolved.Name)
					return nil
				}
			}
			return cmdutil.Run(cmd, c, spec)
		},
	}
	return cmd
}

func newBackupsDeleteCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "delete",
		Aliases:  []string{"rm", "remove"},
		Synopsis: "Delete a volume backup",
		Usage:    "<backup-id>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Delete without confirmation"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				forceFlag bool
			}{
				forceFlag: cmd.Flag[bool]("force"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.forceFlag,
				Prompt:         fmt.Sprintf("Are you sure you want to delete backup %s?", cmd.Args[0]),
				Path:           clitypes.VolumeBackup(c.EnvID(), cmd.Args[0]),
				FailureMessage: "failed to delete backup",
				SuccessMessage: fmt.Sprintf("Backup %s deleted successfully", cmd.Args[0]),
			})
		},
	}
	cmdutil.SetResource(backupRef, cmd)
	return cmd
}

func newBackupsUploadCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "upload",
		Synopsis: "Upload an existing local backup to an S3 destination",
		Usage:    "<backup-id>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "s3-destination", Usage: "S3 destination for the uploaded backup", Required: true},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				backupUploadS3Destination string
			}{
				backupUploadS3Destination: cmd.Flag[string]("s3-destination"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			// Uploading large backups can take a long time
			c.SetTimeout(30 * time.Minute)

			req := types.UploadVolumeBackupRequest{S3DestinationID: opts.backupUploadS3Destination}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.VolumeBackupEntry]{
				Method:         http.MethodPost,
				Path:           clitypes.VolumeBackupUpload(c.EnvID(), cmd.Args[0]),
				Body:           req,
				FailureMessage: "failed to upload backup",
				Render: func(types.VolumeBackupEntry) error {
					output.Success("Backup %s uploaded to S3 successfully", cmd.Args[0])
					return nil
				},
			})
		},
	}
	cmdutil.SetResource(backupRef, cmd)
	return cmd
}

func newBackupsDownloadCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "download",
		Synopsis: "Download a volume backup archive",
		Usage:    "<backup-id> [output-file]",
		Before:   cmdutil.RangeArgs(1, 2),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			// Downloading large backups can take a long time
			c.SetTimeout(30 * time.Minute)

			resp, err := c.Request(cmd.Ctx, http.MethodGet, clitypes.VolumeBackupDownload(c.EnvID(), cmd.Args[0]), nil)
			if err != nil {
				return fmt.Errorf("failed to download backup: %w", err)
			}
			defer func() { _ = resp.Body.Close() }()
			if ensureSuccessStatusErr := cmdutil.EnsureSuccessStatus(resp); ensureSuccessStatusErr != nil {
				return fmt.Errorf("failed to download backup: %w", ensureSuccessStatusErr)
			}

			outputFile := ""
			if len(cmd.Args) == 2 {
				outputFile = cmd.Args[1]
			}
			if outputFile == "" {
				outputFile = cmd.Args[0] + ".tar.gz"
				if _, params, parseErr := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); parseErr == nil {
					outputFile = cmp.Or(params["filename"], outputFile)
				}
			}

			outputPath, openErr := filepath.Abs(outputFile)
			if openErr != nil {
				return fmt.Errorf("failed to create file %s: %w", outputFile, openErr)
			}
			file, openErr := acfs.Host{Special: true}.OpenFile(cmd.Ctx, outputPath, acfs.OpenOptions{
				Mode:     0o600,
				Write:    true,
				Create:   true,
				Truncate: true,
			})
			if openErr != nil {
				return fmt.Errorf("failed to create file %s: %w", outputFile, openErr)
			}
			written, copyErr := output.Copy(cmd.Ctx, file, resp.Body, output.TransferOptions{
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
			output.Success("Backup downloaded to %s", outputFile)
			return nil
		},
	}
	cmdutil.SetResource(backupRef, cmd)
	return cmd
}

func newBackupsFilesCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "files",
		Synopsis: "List files in a volume backup",
		Usage:    "<backup-id>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[[]string]{
				Method:         http.MethodGet,
				Path:           clitypes.VolumeBackupFiles(c.EnvID(), cmd.Args[0]),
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
	cmdutil.SetResource(backupRef, cmd)
	return cmd
}

func runBackupList(cmd *cli.Context, args []string, opts backupListOptions) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}

	allowPrompt := cmdutil.AllowPrompt(cmd)
	resolved, _, err := volumeRef.Resolve(cmd.Ctx, c, args[0], allowPrompt)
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

	resp, err := c.Request(cmd.Ctx, http.MethodGet, path, nil)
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

	headers := []string{"ID", "SIZE", "CREATED", "STATUS", "TRIGGER", "DESTINATION", "FORMAT"}
	rows := make([][]string, len(result.Data))
	for i, backup := range result.Data {
		rows[i] = []string{
			backup.ID,
			output.Bytes(backup.Size),
			backup.CreatedAt.Format(time.RFC3339Nano),
			output.TintStatus(backup.Status),
			backup.Trigger,
			string(backup.Destination),
			string(backup.Format),
		}
	}

	if tableErr := output.Table(headers, rows); tableErr != nil {
		return tableErr
	}
	if result.Pagination.TotalItems >= 0 {
		output.Showing(len(result.Data), result.Pagination.TotalItems, "backups")
	}
	for _, warning := range result.Warnings {
		output.Warning("%s", warning)
	}
	return nil
}

func renderVolumePolicies(name string, data types.VolumeBackupPolicyCollection) error {
	output.Header("Backup Policies: %s", name)
	output.KeyValue("S3 Available", data.S3Available)
	if len(data.Policies) == 0 {
		_, writeErr := fmt.Fprintln(output.Stdout(), "No backup policies configured")
		return writeErr
	}

	headers := []string{"ID", "ENABLED", "SCHEDULE", "RETENTION", "STOP CONTAINERS", "LOCAL", "S3", "S3 DESTINATION"}
	rows := make([][]string, len(data.Policies))
	for i, p := range data.Policies {
		rows[i] = []string{
			p.ID,
			output.TintEnabled(kit.Ternary(p.Enabled, "Yes", "No")),
			p.Schedule,
			strconv.Itoa(p.RetentionCount),
			kit.Ternary(p.StopContainers, "Yes", "No"),
			kit.Ternary(p.LocalEnabled, "Yes", "No"),
			kit.Ternary(p.S3Enabled, "Yes", "No"),
			cmp.Or(p.S3DestinationName, p.S3DestinationID),
		}
	}
	return output.Table(headers, rows)
}

func volumeBackupPolicies(cmd *cli.Context, c *client.Client, name string, opts backupPolicyOptions) (types.UpdateVolumeBackupPolicies, error) {
	var payload types.UpdateVolumeBackupPolicies
	if opts.policyFile != "" {
		policyPath, readFileErr := filepath.Abs(opts.policyFile)
		if readFileErr != nil {
			return payload, fmt.Errorf("failed to read policy file: %w", readFileErr)
		}
		raw, readFileErr := acfs.Host{Special: true}.ReadFile(cmd.Ctx, policyPath)
		if readFileErr != nil {
			return payload, fmt.Errorf("failed to read policy file: %w", readFileErr)
		}
		if unmarshalErr := json.Unmarshal(raw, &payload); unmarshalErr != nil {
			return payload, fmt.Errorf("failed to parse policy file: %w", unmarshalErr)
		}
	} else {
		current, policyErr := c.GetJSON[types.VolumeBackupPolicyCollection](cmd.Ctx, clitypes.VolumeBackupPolicy(c.EnvID(), name))
		if policyErr != nil {
			return payload, fmt.Errorf("failed to get current backup policies: %w", policyErr)
		}

		payload.Policies = make([]types.UpdateBackupPolicy, len(current.Data.Policies))
		for i, p := range current.Data.Policies {
			payload.Policies[i] = types.UpdateBackupPolicy{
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

		targetIndex := slices.IndexFunc(payload.Policies, func(policy types.UpdateBackupPolicy) bool { return opts.policyID != "" && policy.ID == opts.policyID })
		switch {
		case opts.policyID != "" && targetIndex == -1:
			return payload, fmt.Errorf("policy %q not found for volume %q", opts.policyID, name)
		case opts.policyID == "" && len(payload.Policies) > 1:
			return payload, fmt.Errorf("volume %q has %d backup policies; select one with --policy-id", name, len(payload.Policies))
		case opts.policyID == "" && len(payload.Policies) == 1:
			targetIndex = 0
		case targetIndex == -1:
			if opts.policySchedule == "" {
				return payload, errors.New("--schedule is required when creating a new backup policy")
			}
			// New policies default to local storage unless --local was set explicitly.
			payload.Policies = append(payload.Policies, types.UpdateBackupPolicy{
				RetentionCount: opts.policyRetention,
				LocalEnabled:   !cmd.Flags.IsSet("local") || opts.policyLocal,
			})
			targetIndex = len(payload.Policies) - 1
		}

		target := &payload.Policies[targetIndex]
		if cmd.Flags.IsSet("enabled") {
			target.Enabled = opts.policyEnabled
		}
		if cmd.Flags.IsSet("schedule") {
			target.Schedule = opts.policySchedule
		}
		if cmd.Flags.IsSet("retention") {
			target.RetentionCount = opts.policyRetention
		}
		if cmd.Flags.IsSet("stop-containers") {
			target.StopContainers = opts.policyStopContainers
		}
		if cmd.Flags.IsSet("local") {
			target.LocalEnabled = opts.policyLocal
		}
		if cmd.Flags.IsSet("s3") {
			target.S3Enabled = opts.policyS3
		}
		if cmd.Flags.IsSet("s3-destination") {
			target.S3DestinationID = opts.policyS3Destination
		}
	}

	return payload, nil
}
