package images

import (
	"bytes"
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type workspaceChange struct {
	revision string
	done     string
	content  []byte
	change   types.WorkspaceFileChange
}

func newWorkspaceCmd() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"arcane:scope": cmdutil.ScopeDestination},
		Use:         "workspace",
		Short:       "Manage the files that images are built from",
		Long: `Manage the build workspace: the folder on an agent that holds build contexts. Paths are relative to that folder,
which is /builds unless the agent's settings name another one.`,
		Example: `  arcane-cli images builds workspace put ./Dockerfile app/Dockerfile
  arcane-cli images build /builds/app --tag app:1.0 --load`,
	}
	cmd.AddCommand(
		newWorkspaceListCmd(),
		newWorkspaceCatCmd(),
		newWorkspacePutCmd(),
		newWorkspaceUploadCmd(),
		newWorkspaceDownloadCmd(),
		newWorkspaceMkdirCmd(),
		newWorkspaceRenameCmd(),
		newWorkspaceMoveCmd(),
		newWorkspaceDeleteCmd(),
	)
	return cmd
}

func newWorkspaceListCmd() *cobra.Command {
	return &cobra.Command{
		Annotations: map[string]string{"arcane:scope": cmdutil.ScopeRead},
		Use:         "list [folder]",
		Aliases:     []string{"ls"},
		Short:       "List the files in the build workspace",
		Example: `  arcane-cli images builds workspace list
  arcane-cli images builds workspace list app/src`,
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			result, err := c.GetJSON[types.Workspace](cmd.Context(), clitypes.BuildWorkspace(c.EnvID()))
			if err != nil {
				return fmt.Errorf("failed to list build files: %w", err)
			}
			workspace := result.Data
			if folder := strings.Trim(filepath.ToSlash(slices.Concat(args, []string{""})[0]), "/"); folder != "" {
				if !workspace.FileTreeTruncated && !slices.ContainsFunc(workspace.Files, func(entry types.WorkspaceFileEntry) bool { return entry.RelativePath == folder && entry.IsDirectory }) {
					return fmt.Errorf("the build workspace has no folder %q", folder)
				}
				workspace.Files = slices.DeleteFunc(workspace.Files, func(entry types.WorkspaceFileEntry) bool {
					return !strings.HasPrefix(entry.RelativePath, folder+"/")
				})
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(workspace)
			}

			rows := make([][]string, len(workspace.Files))
			for i, entry := range workspace.Files {
				kind := "file"
				switch {
				case entry.IsDirectory:
					kind = "folder"
				case entry.IsSymlink:
					kind = "link to " + entry.LinkTarget
				}
				rows[i] = []string{
					entry.RelativePath,
					kind,
					kit.Ternary(entry.IsDirectory, "", output.Bytes(entry.Size)),
					output.Time(entry.ModTime),
				}
			}
			if tableErr := cmdutil.PrintTable(cmd, []string{"PATH", "TYPE", "SIZE", "MODIFIED"}, rows, cmdutil.TableSummary{Resource: "files"}); tableErr != nil {
				return tableErr
			}
			if workspace.FileTreeTruncated {
				output.Warning("The build workspace has more files than the server lists")
			}
			return nil
		},
	}
}

func newWorkspaceCatCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "cat <path>",
		Short:        "Print a file from the build workspace",
		Example:      `  arcane-cli images builds workspace cat app/Dockerfile`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.WorkspaceFileContent]{
				Method:         http.MethodGet,
				Path:           cmdutil.AppendQuery(clitypes.BuildWorkspaceFile(c.EnvID()), url.Values{"relativePath": {args[0]}}),
				FailureMessage: "failed to read build file",
				Render: func(data types.WorkspaceFileContent) error {
					if data.Content == "" && data.ReadOnlyReason != "" {
						return fmt.Errorf("%s cannot be printed (%s); use `arcane-cli images builds workspace download`", args[0], strings.ReplaceAll(data.ReadOnlyReason, "_", " "))
					}
					content := data.Content
					if output.IsTerminal(output.Stdout()) {
						content = WithoutControlCodes(content)
					}
					_, printErr := fmt.Fprint(output.Stdout(), content)
					return printErr
				},
			})
		},
	}
}

func newWorkspacePutCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "put <local-file> <path>",
		Short: "Write a local file to a path in the build workspace",
		Example: `  arcane-cli images builds workspace put ./Dockerfile app/Dockerfile
  echo 'FROM alpine' | arcane-cli images builds workspace put - app/Dockerfile --force`,
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			target := strings.Trim(filepath.ToSlash(args[1]), "/")
			if target == "" {
				return errors.New("the path in the build workspace cannot be empty")
			}
			content, err := cmdutil.ReadInput(cmd, args[0], "local file")
			if err != nil {
				return err
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			revision, exists, err := inspectBuildWorkspace(cmd, c, target)
			if err != nil {
				return err
			}
			if exists {
				confirmed, confirmErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
					Label: fmt.Sprintf("Overwrite %s in the build workspace?", target),
					Force: force,
				})
				if confirmErr != nil || !confirmed {
					return confirmErr
				}
			}
			return changeBuildWorkspace(cmd, c, workspaceChange{
				revision: revision,
				done:     fmt.Sprintf("Wrote %s (%s)", target, output.Bytes(int64(len(content)))),
				content:  content,
				change: types.WorkspaceFileChange{
					Operation:    kit.Ternary(exists, types.FileOpUpdateFile, types.FileOpCreateFile),
					RelativePath: target,
					UploadIndex:  new(0),
				},
			})
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Overwrite an existing file without confirmation")
	return cmd
}

func newWorkspaceUploadCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          "upload <local-file> [folder]",
		Short:        "Upload a file of any size to a build workspace folder",
		Long:         "Upload a file in chunks and keep its name. Use this for files that are too large for `put`.",
		Example:      `  arcane-cli images builds workspace upload ./model.bin app/assets`,
		Args:         cobra.RangeArgs(1, 2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			folder := strings.Trim(filepath.ToSlash(slices.Concat(args, []string{""})[1]), "/")
			target := path.Join(folder, filepath.Base(args[0]))
			_, exists, err := inspectBuildWorkspace(cmd, c, target)
			if err != nil {
				return err
			}
			if exists {
				confirmed, confirmErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
					Label: fmt.Sprintf("Overwrite %s in the build workspace?", target),
					Force: force,
				})
				if confirmErr != nil || !confirmed {
					return confirmErr
				}
			}

			c.SetTimeout(30 * time.Minute)
			sessionID, err := cmdutil.UploadFileInChunks(cmd.Context(), c, cmdutil.UploadOptions{
				Kind:         types.UploadKindBuildWorkspace,
				FilePath:     args[0],
				ShowProgress: !cmdutil.JSONOutputEnabled(cmd),
			})
			if err != nil {
				return err
			}
			uploadErr := cmdutil.Run(cmd, c, cmdutil.Spec[types.Workspace]{
				Method: http.MethodPost,
				Path:   clitypes.BuildWorkspaceUpload(c.EnvID()),
				Body: types.WorkspaceUploadRequest{
					UploadID:   sessionID,
					ParentPath: folder,
				},
				FailureMessage: "failed to save the uploaded file",
				Render: func(types.Workspace) error {
					output.Success("Uploaded %s", target)
					return nil
				},
			})
			if uploadErr != nil {
				cmdutil.AbortUploadSession(cmd.Context(), c, types.UploadKindBuildWorkspace, sessionID)
			}
			return uploadErr
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Overwrite an existing file without confirmation")
	return cmd
}

func newWorkspaceDownloadCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "download <path> [output-file]",
		Short:        "Download a file from the build workspace",
		Example:      `  arcane-cli images builds workspace download app/Dockerfile ./Dockerfile`,
		Long:         "Download a file from the build workspace. Pass - to write to stdout.",
		Args:         cobra.RangeArgs(1, 2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			outputFile := cmp.Or(slices.Concat(args, []string{""})[1], path.Base(args[0]))
			if outputFile == "-" {
				if targetErr := checkStdoutTarget(cmd); targetErr != nil {
					return targetErr
				}
			}
			c.SetTimeout(30 * time.Minute)
			resp, err := c.Request(cmd.Context(), http.MethodGet, cmdutil.AppendQuery(clitypes.BuildWorkspaceFileDownload(c.EnvID()), url.Values{"relativePath": {args[0]}}), nil)
			if err != nil {
				return fmt.Errorf("failed to download build file: %w", err)
			}
			defer func() { _ = resp.Body.Close() }()
			if statusErr := cmdutil.EnsureSuccessStatus(resp); statusErr != nil {
				return fmt.Errorf("failed to download build file: %w", statusErr)
			}

			if outputFile == "-" {
				if _, copyErr := output.Copy(cmd.Context(), output.Stdout(), resp.Body, output.TransferOptions{}); copyErr != nil {
					return fmt.Errorf("failed to download build file: %w", copyErr)
				}
				return nil
			}
			outputPath, err := filepath.Abs(outputFile)
			if err != nil {
				return fmt.Errorf("failed to create %s: %w", outputFile, err)
			}
			file, err := acfs.Host{Special: true}.OpenFile(cmd.Context(), outputPath, acfs.OpenOptions{
				Mode:     0o600,
				Write:    true,
				Create:   true,
				Truncate: true,
			})
			if err != nil {
				return fmt.Errorf("failed to create %s: %w", outputFile, err)
			}
			written, copyErr := output.Copy(cmd.Context(), file, resp.Body, output.TransferOptions{
				Total:        resp.ContentLength,
				Label:        "Downloading " + path.Base(args[0]),
				ShowProgress: !cmdutil.JSONOutputEnabled(cmd),
			})
			if writeErr := errors.Join(copyErr, file.Close()); writeErr != nil {
				return fmt.Errorf("failed to write %s: %w", outputFile, writeErr)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(struct {
					Path  string `json:"path"`
					Bytes int64  `json:"bytes"`
				}{Path: outputFile, Bytes: written})
			}
			output.Success("Saved %s (%s)", outputFile, output.Bytes(written))
			return nil
		},
	}
}

func newWorkspaceMkdirCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "mkdir <folder>",
		Short:        "Create a folder in the build workspace",
		Example:      `  arcane-cli images builds workspace mkdir app/src`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return editBuildWorkspace(cmd, "Created folder "+args[0], types.WorkspaceFileChange{
				Operation:    types.FileOpCreateFolder,
				RelativePath: args[0],
			})
		},
	}
}

func newWorkspaceRenameCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "rename <path> <new-name>",
		Short:        "Rename a file or folder in the build workspace",
		Example:      `  arcane-cli images builds workspace rename app/Dockerfile Dockerfile.old`,
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return editBuildWorkspace(cmd, fmt.Sprintf("Renamed %s to %s", args[0], args[1]), types.WorkspaceFileChange{
				Operation:    types.FileOpRename,
				RelativePath: args[0],
				NewName:      args[1],
			})
		},
	}
}

func newWorkspaceMoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "move <path> <folder>",
		Short: "Move a file or folder to another build workspace folder",
		Example: `  arcane-cli images builds workspace move Dockerfile app
  arcane-cli images builds workspace move app/Dockerfile /`,
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			folder := strings.Trim(filepath.ToSlash(args[1]), "/")
			return editBuildWorkspace(cmd, fmt.Sprintf("Moved %s to %s", args[0], cmp.Or(folder, "the top folder")), types.WorkspaceFileChange{
				Operation:     types.FileOpMove,
				RelativePath:  args[0],
				NewParentPath: folder,
			})
		},
	}
}

func newWorkspaceDeleteCmd() *cobra.Command {
	var force, recursive bool
	cmd := &cobra.Command{
		Use:     "delete <path>",
		Aliases: []string{"rm", "remove"},
		Short:   "Delete a file or folder from the build workspace",
		Example: `  arcane-cli images builds workspace delete app/old.txt
  arcane-cli images builds workspace delete app --recursive`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: fmt.Sprintf("Delete %s%s from the build workspace? This cannot be undone.", args[0], kit.Ternary(recursive, " and everything in it", "")),
				Force: force,
			})
			if err != nil || !confirmed {
				return err
			}
			return editBuildWorkspace(cmd, "Deleted "+args[0], types.WorkspaceFileChange{
				Operation:    types.FileOpDelete,
				RelativePath: args[0],
				Recursive:    recursive,
			})
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Delete without confirmation")
	cmd.Flags().BoolVarP(&recursive, "recursive", "r", false, "Delete a folder with everything in it")
	return cmd
}

func inspectBuildWorkspace(cmd *cobra.Command, c *client.Client, target string) (revision string, exists bool, err error) {
	workspace, err := c.GetJSON[types.Workspace](cmd.Context(), clitypes.BuildWorkspace(c.EnvID()))
	if err != nil {
		return "", false, fmt.Errorf("failed to read the build workspace: %w", err)
	}
	_, lookupErr := c.GetJSON[types.WorkspaceFileContent](cmd.Context(), cmdutil.AppendQuery(clitypes.BuildWorkspaceFile(c.EnvID()), url.Values{"relativePath": {target}}))
	if statusErr, ok := errors.AsType[*client.StatusError](lookupErr); lookupErr != nil && (!ok || statusErr.StatusCode != http.StatusNotFound) {
		return "", false, fmt.Errorf("failed to look up %s: %w", target, lookupErr)
	}
	return workspace.Data.FileTreeRevision, lookupErr == nil, nil
}

func editBuildWorkspace(cmd *cobra.Command, done string, change types.WorkspaceFileChange) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}
	workspace, err := c.GetJSON[types.Workspace](cmd.Context(), clitypes.BuildWorkspace(c.EnvID()))
	if err != nil {
		return fmt.Errorf("failed to read the build workspace: %w", err)
	}
	return changeBuildWorkspace(cmd, c, workspaceChange{
		revision: workspace.Data.FileTreeRevision,
		done:     done,
		change:   change,
	})
}

func changeBuildWorkspace(cmd *cobra.Command, c *client.Client, change workspaceChange) error {
	manifest, err := json.Marshal(types.WorkspaceUpdateManifest{
		FileTreeRevision: change.revision,
		FileChanges:      []types.WorkspaceFileChange{change.change},
	})
	if err != nil {
		return fmt.Errorf("failed to encode the change: %w", err)
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err = writer.WriteField("manifest", string(manifest)); err != nil {
		return fmt.Errorf("failed to write the change: %w", err)
	}
	if change.change.UploadIndex != nil {
		part, partErr := writer.CreateFormFile("files", path.Base(change.change.RelativePath))
		if partErr != nil {
			return fmt.Errorf("failed to add the file: %w", partErr)
		}
		if _, partErr = part.Write(change.content); partErr != nil {
			return fmt.Errorf("failed to add the file: %w", partErr)
		}
	}
	if err = writer.Close(); err != nil {
		return fmt.Errorf("failed to finish the request: %w", err)
	}

	resp, err := c.RequestRaw(cmd.Context(), http.MethodPatch, clitypes.BuildWorkspace(c.EnvID()), &body, map[string]string{"Content-Type": writer.FormDataContentType()})
	if err != nil {
		return fmt.Errorf("failed to change the build workspace: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	responseBody, err := cmdutil.ReadJSONBody(resp)
	if err != nil {
		return fmt.Errorf("failed to change the build workspace: %w", err)
	}
	if cmdutil.JSONOutputEnabled(cmd) {
		var result types.ApiResponse[types.Workspace]
		if err = json.Unmarshal(responseBody, &result); err != nil {
			return fmt.Errorf("failed to parse response: %w", err)
		}
		return cmdutil.PrintJSON(result.Data)
	}
	output.Success("%s", change.done)
	return nil
}
