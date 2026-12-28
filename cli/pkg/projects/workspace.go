package projects

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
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
	workspaceUpload struct {
		name    string
		content []byte
	}

	workspaceRequest struct {
		project        any
		manifest       any
		method         string
		path           string
		failureMessage string
		uploads        []workspaceUpload
	}

	workspaceChange struct {
		done    string
		uploads []workspaceUpload
		change  types.WorkspaceFileChange
	}
)

func newWorkspaceListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list <project-id|name> [folder]",
		Aliases: []string{"ls"},
		Short:   "List the files in a project folder",
		Long:    "List the files next to a project's Compose files. The Compose and .env files are not listed; print them with `arcane-cli projects compose`.",
		Example: `  arcane-cli projects workspace list demo
  arcane-cli projects workspace list demo config/nginx`,
		Args:         cobra.RangeArgs(1, 2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, project, err := resolveProject(cmd, args[0])
			if err != nil {
				return err
			}
			folder := ""
			if len(args) == 2 {
				folder = strings.Trim(filepath.ToSlash(args[1]), "/")
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Workspace]{
				Method:         http.MethodGet,
				Path:           cmdutil.AppendQuery(clitypes.ProjectWorkspace(c.EnvID(), project.ID), url.Values{"path": {folder}}),
				FailureMessage: "failed to list project files",
				Render: func(data types.Workspace) error {
					if len(data.Files) == 0 {
						output.Info("There are no files here")
						return nil
					}
					rows := make([][]string, len(data.Files))
					for i, entry := range data.Files {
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
							entry.ModTime.Format(time.RFC3339),
							strings.ReplaceAll(entry.ReadOnlyReason, "_", " "),
						}
					}
					if tableErr := output.Table([]string{"PATH", "TYPE", "SIZE", "MODIFIED", "READ-ONLY"}, rows); tableErr != nil {
						return tableErr
					}
					if data.FileTreeTruncated {
						output.Warning("The folder holds more files than the server lists")
					}
					return nil
				},
			})
		},
	}
}

func newWorkspacePutCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "put <project-id|name> <local-file> <path>",
		Short: "Write a local file into a project folder",
		Example: `  arcane-cli projects workspace put demo ./nginx.conf config/nginx.conf
  echo hello | arcane-cli projects workspace put demo - motd.txt --force`,
		Args:         cobra.ExactArgs(3),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			relativePath := strings.Trim(filepath.ToSlash(args[2]), "/")
			if relativePath == "" {
				return errors.New("the path in the project cannot be empty")
			}
			content, err := cmdutil.ReadInput(cmd, args[1], "local file")
			if err != nil {
				return err
			}
			c, project, err := resolveProject(cmd, args[0])
			if err != nil {
				return err
			}

			_, lookupErr := c.GetJSON[types.WorkspaceFileContent](cmd.Context(), cmdutil.AppendQuery(
				clitypes.ProjectWorkspaceFile(c.EnvID(), project.ID),
				url.Values{"relativePath": {relativePath}},
			))
			if statusErr, ok := errors.AsType[*client.StatusError](lookupErr); lookupErr != nil && (!ok || statusErr.StatusCode != http.StatusNotFound) {
				return fmt.Errorf("failed to look up %s: %w", relativePath, lookupErr)
			}
			if lookupErr == nil {
				confirmed, confirmErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
					Label: fmt.Sprintf("Overwrite %s in project %s?", relativePath, project.Name),
					Force: force,
				})
				if confirmErr != nil || !confirmed {
					return confirmErr
				}
			}

			return changeWorkspace(cmd, c, project, workspaceChange{
				change: types.WorkspaceFileChange{
					Operation:    kit.Ternary(lookupErr == nil, types.FileOpUpdateFile, types.FileOpCreateFile),
					RelativePath: relativePath,
					UploadIndex:  new(0),
				},
				uploads: []workspaceUpload{{name: path.Base(relativePath), content: content}},
				done:    fmt.Sprintf("Wrote %s (%s) to project %s", relativePath, output.Bytes(int64(len(content))), project.Name),
			})
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt before overwriting a file")
	return cmd
}

func newWorkspaceMkdirCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "mkdir <project-id|name> <folder>",
		Short:        "Create a folder in a project",
		Example:      `  arcane-cli projects workspace mkdir demo config/nginx`,
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, project, err := resolveProject(cmd, args[0])
			if err != nil {
				return err
			}
			return changeWorkspace(cmd, c, project, workspaceChange{
				change: types.WorkspaceFileChange{
					Operation:    types.FileOpCreateFolder,
					RelativePath: args[1],
				},
				done: fmt.Sprintf("Created folder %s in project %s", args[1], project.Name),
			})
		},
	}
}

func newWorkspaceRenameCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "rename <project-id|name> <path> <new-name>",
		Short:        "Rename a file or folder in a project",
		Example:      `  arcane-cli projects workspace rename demo config/nginx.conf default.conf`,
		Args:         cobra.ExactArgs(3),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, project, err := resolveProject(cmd, args[0])
			if err != nil {
				return err
			}
			return changeWorkspace(cmd, c, project, workspaceChange{
				change: types.WorkspaceFileChange{
					Operation:    types.FileOpRename,
					RelativePath: args[1],
					NewName:      args[2],
				},
				done: fmt.Sprintf("Renamed %s to %s in project %s", args[1], args[2], project.Name),
			})
		},
	}
}

func newWorkspaceMoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "move <project-id|name> <path> <folder>",
		Short: "Move a file or folder to another folder in a project",
		Example: `  arcane-cli projects workspace move demo nginx.conf config
  arcane-cli projects workspace move demo config/nginx.conf /`,
		Args:         cobra.ExactArgs(3),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, project, err := resolveProject(cmd, args[0])
			if err != nil {
				return err
			}
			folder := strings.Trim(filepath.ToSlash(args[2]), "/")
			return changeWorkspace(cmd, c, project, workspaceChange{
				change: types.WorkspaceFileChange{
					Operation:     types.FileOpMove,
					RelativePath:  args[1],
					NewParentPath: folder,
				},
				done: fmt.Sprintf("Moved %s to %s in project %s", args[1], kit.Ternary(folder == "", "the top folder", folder), project.Name),
			})
		},
	}
}

func newWorkspaceDeleteCmd() *cobra.Command {
	var force, recursive bool
	cmd := &cobra.Command{
		Use:     "delete <project-id|name> <path>",
		Aliases: []string{"rm", "remove"},
		Short:   "Delete a file or folder from a project",
		Example: `  arcane-cli projects workspace delete demo motd.txt
  arcane-cli projects workspace delete demo config --recursive`,
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, project, err := resolveProject(cmd, args[0])
			if err != nil {
				return err
			}
			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: fmt.Sprintf("Delete %s%s from project %s?", args[1], kit.Ternary(recursive, " and everything in it", ""), project.Name),
				Force: force,
			})
			if err != nil || !confirmed {
				return err
			}
			return changeWorkspace(cmd, c, project, workspaceChange{
				change: types.WorkspaceFileChange{
					Operation:    types.FileOpDelete,
					RelativePath: args[1],
					Recursive:    recursive,
				},
				done: fmt.Sprintf("Deleted %s from project %s", args[1], project.Name),
			})
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")
	cmd.Flags().BoolVarP(&recursive, "recursive", "r", false, "Delete a folder with everything in it")
	return cmd
}

func changeWorkspace(cmd *cobra.Command, c *client.Client, project *types.Project, change workspaceChange) error {
	data, err := sendWorkspace(cmd, c, workspaceRequest{
		method:         http.MethodPatch,
		path:           clitypes.ProjectWorkspace(c.EnvID(), project.ID),
		manifest:       types.ProjectWorkspaceUpdateManifest{FileChanges: []types.WorkspaceFileChange{change.change}},
		uploads:        change.uploads,
		failureMessage: "failed to change project files",
	})
	if err != nil {
		return err
	}
	if cmdutil.JSONOutputEnabled(cmd) {
		return cmdutil.PrintJSON(data)
	}
	output.Success("%s", change.done)
	return nil
}

func sendWorkspace(cmd *cobra.Command, c *client.Client, request workspaceRequest) (jsontext.Value, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for _, field := range []struct {
		value any
		name  string
	}{
		{name: "project", value: request.project},
		{name: "manifest", value: request.manifest},
	} {
		if field.value == nil {
			continue
		}
		encoded, err := json.Marshal(field.value)
		if err != nil {
			return nil, fmt.Errorf("failed to encode %s: %w", field.name, err)
		}
		if err = writer.WriteField(field.name, string(encoded)); err != nil {
			return nil, fmt.Errorf("failed to write %s: %w", field.name, err)
		}
	}
	for _, upload := range request.uploads {
		part, err := writer.CreateFormFile("files", upload.name)
		if err != nil {
			return nil, fmt.Errorf("failed to add file %s: %w", upload.name, err)
		}
		if _, err = part.Write(upload.content); err != nil {
			return nil, fmt.Errorf("failed to add file %s: %w", upload.name, err)
		}
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("failed to finish the request: %w", err)
	}

	resp, err := c.RequestRaw(cmd.Context(), request.method, request.path, &body, map[string]string{"Content-Type": writer.FormDataContentType()})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", request.failureMessage, err)
	}
	defer func() { _ = resp.Body.Close() }()
	responseBody, err := cmdutil.ReadJSONBody(resp)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", request.failureMessage, err)
	}
	var result types.ApiResponse[jsontext.Value]
	if err = json.Unmarshal(responseBody, &result); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	return result.Data, nil
}

func collectIncludes(cmd *cobra.Command, includes []string) ([]types.WorkspaceFileChange, []workspaceUpload, error) {
	changes := []types.WorkspaceFileChange{}
	var uploads []workspaceUpload
	for _, include := range includes {
		root, err := filepath.Abs(include)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to read %s: %w", include, err)
		}
		walkErr := filepath.WalkDir(root, func(localPath string, entry fs.DirEntry, entryErr error) error {
			if entryErr != nil {
				return entryErr
			}
			relative, relErr := filepath.Rel(filepath.Dir(root), localPath)
			if relErr != nil {
				return relErr
			}
			relative = filepath.ToSlash(relative)
			if entry.IsDir() {
				changes = append(changes, types.WorkspaceFileChange{
					Operation:    types.FileOpCreateFolder,
					RelativePath: relative,
				})
				return nil
			}
			if localPath != root && !entry.Type().IsRegular() {
				return fmt.Errorf("%s is a link or special file; only regular files and folders can be included", relative)
			}
			content, readErr := cmdutil.ReadInput(cmd, localPath, relative)
			if readErr != nil {
				return readErr
			}
			changes = append(changes, types.WorkspaceFileChange{
				Operation:    types.FileOpCreateFile,
				RelativePath: relative,
				UploadIndex:  new(len(uploads)),
			})
			uploads = append(uploads, workspaceUpload{name: path.Base(relative), content: content})
			return nil
		})
		if walkErr != nil {
			return nil, nil, fmt.Errorf("failed to include %s: %w", include, walkErr)
		}
	}
	return changes, uploads, nil
}
