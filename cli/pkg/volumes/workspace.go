package volumes

import (
	"bytes"
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"strings"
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

type workspaceChange struct {
	done    string
	content []byte
	change  types.VolumeWorkspaceFileChange
}

func newWorkspaceCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "workspace <volume-name> [path]",
		Short:        "Browse volume workspace files",
		Args:         cobra.RangeArgs(1, 2),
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

			folder := ""
			if len(args) == 2 {
				folder = strings.Trim(filepath.ToSlash(args[1]), "/")
			}
			result, err := c.GetJSON[types.Workspace](cmd.Context(), cmdutil.AppendQuery(
				clitypes.VolumeWorkspace(c.EnvID(), resolved.Name),
				url.Values{"path": []string{folder}},
			))
			if err != nil {
				return fmt.Errorf("failed to get volume workspace: %w", err)
			}

			entries := result.Data.Files

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(entries)
			}

			headers := []string{"PATH", "TYPE", "SIZE", "MODIFIED"}
			rows := make([][]string, len(entries))
			for i, entry := range entries {
				entryType := "file"
				switch {
				case entry.IsDirectory:
					entryType = "folder"
				case entry.IsSymlink:
					entryType = "link to " + entry.LinkTarget
				}
				rows[i] = []string{
					entry.RelativePath,
					entryType,
					kit.Ternary(entry.IsDirectory, "", output.Bytes(entry.Size)),
					output.Time(entry.ModTime),
				}
			}
			if tableErr := cmdutil.PrintTable(cmd, headers, rows, cmdutil.TableSummary{Resource: "files"}); tableErr != nil {
				return tableErr
			}
			if result.Data.FileTreeTruncated {
				output.Warning("The folder has more files than shown. Pass a subfolder to narrow the list.")
			}
			return nil
		},
	}
	cmd.AddCommand(
		newWorkspaceCatCmd(),
		newWorkspaceDownloadCmd(),
		newWorkspacePutCmd(),
		newWorkspaceMkdirCmd(),
		newWorkspaceRenameCmd(),
		newWorkspaceMoveCmd(),
		newWorkspaceDeleteCmd(),
		newWorkspaceRestoreCmd(),
	)
	return cmd
}

func newWorkspaceCatCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "cat <volume-name> <path>",
		Short:        "Print a volume workspace file",
		Args:         cobra.ExactArgs(2),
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

			filePath := cmdutil.AppendQuery(
				clitypes.VolumeWorkspaceFile(c.EnvID(), resolved.Name),
				url.Values{"relativePath": []string{args[1]}},
			)
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.WorkspaceFileContent]{
				Method:         http.MethodGet,
				Path:           filePath,
				FailureMessage: "failed to get workspace file",
				Render: func(data types.WorkspaceFileContent) error {
					if data.Content == "" && data.ReadOnlyReason != "" {
						return fmt.Errorf("file %s has no printable content (%s); use `arcane-cli volumes workspace download` instead", args[1], data.ReadOnlyReason)
					}
					_, _ = fmt.Fprint(output.Stdout(), data.Content)
					return nil
				},
			})
		},
	}
}

func newWorkspaceDownloadCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "download <volume-name> <path> [output-file]",
		Short: "Download a volume workspace file",
		Long:  "Download a file from a volume. Use - as the output file to write it to stdout.",
		Example: `  arcane-cli volumes workspace download app-data conf/nginx.conf ./nginx.conf
  arcane-cli volumes workspace download app-data conf/nginx.conf - | grep listen`,
		Args:         cobra.RangeArgs(2, 3),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 3 && args[2] == "-" {
				if err := checkStdoutTarget(cmd); err != nil {
					return err
				}
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			allowPrompt := cmdutil.AllowPrompt(cmd)
			resolved, _, err := volumeRef.Resolve(cmd.Context(), c, args[0], allowPrompt)
			if err != nil {
				return err
			}

			// Downloading large files can take a long time
			c.SetTimeout(30 * time.Minute)

			downloadPath := cmdutil.AppendQuery(
				clitypes.VolumeWorkspaceFileDownload(c.EnvID(), resolved.Name),
				url.Values{"relativePath": []string{args[1]}},
			)
			resp, err := c.Request(cmd.Context(), http.MethodGet, downloadPath, nil)
			if err != nil {
				return fmt.Errorf("failed to download workspace file: %w", err)
			}
			defer func() { _ = resp.Body.Close() }()
			if ensureSuccessStatusErr := cmdutil.EnsureSuccessStatus(resp); ensureSuccessStatusErr != nil {
				return fmt.Errorf("failed to download workspace file: %w", ensureSuccessStatusErr)
			}

			outputFile := ""
			if len(args) == 3 {
				outputFile = args[2]
			}
			if outputFile == "-" {
				if _, copyErr := output.Copy(cmd.Context(), output.Stdout(), resp.Body, output.TransferOptions{}); copyErr != nil {
					return fmt.Errorf("failed to download workspace file: %w", copyErr)
				}
				return nil
			}
			if outputFile == "" {
				outputFile = path.Base(args[1])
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
				Label:        "Downloading workspace file",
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
}

func newWorkspacePutCmd() *cobra.Command {
	var opts struct {
		forceFlag bool
	}
	cmd := &cobra.Command{
		Use:          "put <volume-name> <local-file> <path>",
		Short:        "Write a local file into a volume workspace",
		Example:      `  arcane-cli volumes workspace put app-data ./nginx.conf conf/nginx.conf`,
		Args:         cobra.ExactArgs(3),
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

			localPath, err := filepath.Abs(args[1])
			if err != nil {
				return fmt.Errorf("failed to read local file: %w", err)
			}
			content, err := acfs.Host{Special: true}.ReadFile(cmd.Context(), localPath)
			if err != nil {
				return fmt.Errorf("failed to read local file: %w", err)
			}

			relativePath := strings.Trim(filepath.ToSlash(args[2]), "/")
			if relativePath == "" {
				return errors.New("destination path is required")
			}

			_, lookupErr := c.GetJSON[types.WorkspaceFileContent](cmd.Context(), cmdutil.AppendQuery(
				clitypes.VolumeWorkspaceFile(c.EnvID(), resolved.Name),
				url.Values{"relativePath": []string{relativePath}},
			))
			if statusErr, ok := errors.AsType[*client.StatusError](lookupErr); lookupErr != nil && (!ok || statusErr.StatusCode != http.StatusNotFound) {
				return fmt.Errorf("failed to inspect volume workspace file: %w", lookupErr)
			}

			if lookupErr == nil {
				confirmed, confirmationErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
					Label: fmt.Sprintf("Overwrite %s in volume %s?", relativePath, resolved.Name),
					Force: opts.forceFlag,
				})
				if confirmationErr != nil || !confirmed {
					return confirmationErr
				}
			}

			return changeVolumeWorkspace(cmd, c, resolved.Name, workspaceChange{
				done:    fmt.Sprintf("File %s written to volume %s", relativePath, resolved.Name),
				content: content,
				change: types.VolumeWorkspaceFileChange{
					Operation:    kit.Ternary(lookupErr == nil, types.FileOpUpdateFile, types.FileOpCreateFile),
					RelativePath: relativePath,
					UploadIndex:  new(0),
				},
			})
		},
	}
	cmd.Flags().BoolVarP(&opts.forceFlag, "force", "f", false, "Overwrite an existing file without confirmation")
	return cmd
}

func newWorkspaceMkdirCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "mkdir <volume-name> <folder>",
		Short:        "Create a folder in a volume",
		Example:      `  arcane-cli volumes workspace mkdir app-data conf/sites`,
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, volume, err := resolveVolume(cmd, args[0])
			if err != nil {
				return err
			}
			return changeVolumeWorkspace(cmd, c, volume.Name, workspaceChange{
				done: fmt.Sprintf("Created folder %s in volume %s", args[1], volume.Name),
				change: types.VolumeWorkspaceFileChange{
					Operation:    types.FileOpCreateFolder,
					RelativePath: args[1],
				},
			})
		},
	}
}

func newWorkspaceRenameCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "rename <volume-name> <path> <new-name>",
		Short:        "Rename a file or folder in a volume",
		Example:      `  arcane-cli volumes workspace rename app-data conf/nginx.conf default.conf`,
		Args:         cobra.ExactArgs(3),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, volume, err := resolveVolume(cmd, args[0])
			if err != nil {
				return err
			}
			return changeVolumeWorkspace(cmd, c, volume.Name, workspaceChange{
				done: fmt.Sprintf("Renamed %s to %s in volume %s", args[1], args[2], volume.Name),
				change: types.VolumeWorkspaceFileChange{
					Operation:    types.FileOpRename,
					RelativePath: args[1],
					NewName:      args[2],
				},
			})
		},
	}
}

func newWorkspaceMoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "move <volume-name> <path> <folder>",
		Short: "Move a file or folder to another folder in a volume",
		Example: `  arcane-cli volumes workspace move app-data nginx.conf conf
  arcane-cli volumes workspace move app-data conf/nginx.conf /`,
		Args:         cobra.ExactArgs(3),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, volume, err := resolveVolume(cmd, args[0])
			if err != nil {
				return err
			}
			folder := strings.Trim(filepath.ToSlash(args[2]), "/")
			return changeVolumeWorkspace(cmd, c, volume.Name, workspaceChange{
				done: fmt.Sprintf("Moved %s to %s in volume %s", args[1], cmp.Or(folder, "the top folder"), volume.Name),
				change: types.VolumeWorkspaceFileChange{
					Operation:     types.FileOpMove,
					RelativePath:  args[1],
					NewParentPath: folder,
				},
			})
		},
	}
}

func newWorkspaceDeleteCmd() *cobra.Command {
	var force, recursive bool
	cmd := &cobra.Command{
		Use:     "delete <volume-name> <path>",
		Aliases: []string{"rm", "remove"},
		Short:   "Delete a file or folder from a volume",
		Example: `  arcane-cli volumes workspace delete app-data old.conf
  arcane-cli volumes workspace delete app-data conf --recursive`,
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, volume, err := resolveVolume(cmd, args[0])
			if err != nil {
				return err
			}
			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: fmt.Sprintf("Delete %s%s from volume %s? This cannot be undone.", args[1], kit.Ternary(recursive, " and everything in it", ""), volume.Name),
				Force: force,
			})
			if err != nil || !confirmed {
				return err
			}
			return changeVolumeWorkspace(cmd, c, volume.Name, workspaceChange{
				done: fmt.Sprintf("Deleted %s from volume %s", args[1], volume.Name),
				change: types.VolumeWorkspaceFileChange{
					Operation:    types.FileOpDelete,
					RelativePath: args[1],
					Recursive:    recursive,
				},
			})
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Delete without confirmation")
	cmd.Flags().BoolVarP(&recursive, "recursive", "r", false, "Delete a folder with everything in it")
	return cmd
}

func newWorkspaceRestoreCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "restore <volume-name> <backup-id> <path>",
		Short: "Bring back one file from a volume backup",
		Long: `Restore one file from a backup while the containers that use the volume keep running. The current file is
overwritten and no safety backup is taken; "arcane-cli volumes backups restore --path" takes one.`,
		Example:      `  arcane-cli volumes workspace restore app-data 1a2b3c4d conf/nginx.conf`,
		Args:         cobra.ExactArgs(3),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, volume, err := resolveVolume(cmd, args[0])
			if err != nil {
				return err
			}
			backup, _, err := backupRef.Resolve(cmd.Context(), c, args[1], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}
			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: fmt.Sprintf("Overwrite %s in volume %s with the copy from %s? No safety backup is taken.", args[2], volume.Name, output.Time(backup.CreatedAt)),
				Force: force,
			})
			if err != nil || !confirmed {
				return err
			}
			return changeVolumeWorkspace(cmd, c, volume.Name, workspaceChange{
				done: fmt.Sprintf("Restored %s in volume %s from backup %s", args[2], volume.Name, backups.ShortID(backup.ID)),
				change: types.VolumeWorkspaceFileChange{
					Operation:    types.FileOpRestoreFile,
					RelativePath: args[2],
					BackupID:     backup.ID,
				},
			})
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Restore without confirmation")
	return cmd
}

func resolveVolume(cmd *cobra.Command, identifier string) (*client.Client, *types.Volume, error) {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return nil, nil, err
	}
	volume, _, err := volumeRef.Resolve(cmd.Context(), c, identifier, cmdutil.AllowPrompt(cmd))
	return c, volume, err
}

func changeVolumeWorkspace(cmd *cobra.Command, c *client.Client, volumeName string, change workspaceChange) error {
	manifest, err := json.Marshal(types.VolumeWorkspaceUpdateManifest{FileChanges: []types.VolumeWorkspaceFileChange{change.change}})
	if err != nil {
		return fmt.Errorf("failed to encode workspace manifest: %w", err)
	}
	var requestBody bytes.Buffer
	writer := multipart.NewWriter(&requestBody)
	if writeFieldErr := writer.WriteField("manifest", string(manifest)); writeFieldErr != nil {
		return fmt.Errorf("failed to write workspace manifest: %w", writeFieldErr)
	}
	if change.change.UploadIndex != nil {
		filePart, createErr := writer.CreateFormFile("files", path.Base(change.change.RelativePath))
		if createErr != nil {
			return fmt.Errorf("failed to create workspace upload: %w", createErr)
		}
		if _, writeErr := filePart.Write(change.content); writeErr != nil {
			return fmt.Errorf("failed to write workspace upload: %w", writeErr)
		}
	}
	if closeErr := writer.Close(); closeErr != nil {
		return fmt.Errorf("failed to finalize workspace upload: %w", closeErr)
	}

	resp, err := c.RequestRaw(cmd.Context(), http.MethodPatch, clitypes.VolumeWorkspace(c.EnvID(), volumeName), &requestBody, map[string]string{"Content-Type": writer.FormDataContentType()})
	if err != nil {
		return fmt.Errorf("failed to update volume workspace: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	responseBody, err := cmdutil.ReadJSONBody(resp)
	if err != nil {
		return fmt.Errorf("failed to update volume workspace: %w", err)
	}
	var result types.ApiResponse[jsontext.Value]
	if decodeErr := json.Unmarshal(responseBody, &result); decodeErr != nil {
		return fmt.Errorf("failed to parse response: %w", decodeErr)
	}
	if cmdutil.JSONOutputEnabled(cmd) {
		return cmdutil.PrintJSON(result.Data)
	}
	output.Success("%s", change.done)
	return nil
}
