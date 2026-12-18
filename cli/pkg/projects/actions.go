package projects

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/cli/v3/pkg/updater"
	"getarcane.dev/types/v3"
)

func newTagsCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "tags",
		Synopsis: "List project tags for the agent",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.ProjectTagOption]{
				Method:         http.MethodGet,
				Path:           clitypes.ProjectsTags(c.EnvID()),
				FailureMessage: "failed to list project tags",
				Render: func(data []types.ProjectTagOption) error {
					headers := []string{"NAME", "COLOR"}
					rows := make([][]string, len(data))
					for i, tag := range data {
						rows[i] = []string{tag.Name, string(tag.Color)}
					}
					return cmdutil.PrintTable(cmd, headers, rows)
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeMerged, cmd)
	return cmd
}

func newTagCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "tag",
		Synopsis: "Attach or detach a project tag",
		Usage:    "<project-id|name>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "add", Usage: "Tag name to attach"},
			cli.Flag[string]{Name: "remove", Usage: "Tag name to detach"},
			cli.Flag[string]{Name: "color", Usage: "Tag color (used with --add)"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				tagAdd    string
				tagRemove string
				tagColor  string
			}{
				tagAdd:    cmd.Flag[string]("add"),
				tagRemove: cmd.Flag[string]("remove"),
				tagColor:  cmd.Flag[string]("color"),
			}

			if (opts.tagAdd == "") == (opts.tagRemove == "") {
				return errors.New("exactly one of --add or --remove is required")
			}
			if opts.tagRemove != "" && opts.tagColor != "" {
				return errors.New("--color can only be used with --add")
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ProjectRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}

			body := types.UpdateProjectTag{
				Name:     cmp.Or(opts.tagRemove, opts.tagAdd),
				Attached: opts.tagAdd != "",
				Color:    types.ProjectTagColor(opts.tagColor),
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.UpdateProjectTagResponse]{
				Method:         http.MethodPatch,
				Path:           clitypes.ProjectTags(c.EnvID(), resolved.ID),
				Body:           body,
				FailureMessage: "failed to update project tag",
				Render: func(data types.UpdateProjectTagResponse) error {
					names := make([]string, len(data.Tags))
					for i, tag := range data.Tags {
						names[i] = tag.Name
					}
					output.Success("Tags updated for project %s", resolved.Name)
					output.KeyValue("Tags", strings.Join(names, ", "))
					return nil
				},
			})
		},
	}
	return cmd
}

func newArchiveCmd() *cli.Command {
	return &cli.Command{
		Name:     "archive",
		Synopsis: "Archive a stopped project",
		Usage:    "<project-id|name>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			resolved, _, err := ProjectRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.ProjectAction(c.EnvID(), resolved.ID, "archive", nil),
				FailureMessage: "failed to archive project",
				Render: func(types.MessageResponse) error {
					output.Success("%s", fmt.Sprintf("Project %s archived successfully", resolved.Name))
					return nil
				},
			})
		},
	}
}

func newUnarchiveCmd() *cli.Command {
	return &cli.Command{
		Name:     "unarchive",
		Synopsis: "Unarchive a project",
		Usage:    "<project-id|name>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			resolved, _, err := ProjectRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.ProjectAction(c.EnvID(), resolved.ID, "unarchive", nil),
				FailureMessage: "failed to unarchive project",
				Render: func(types.MessageResponse) error {
					output.Success("%s", fmt.Sprintf("Project %s unarchived successfully", resolved.Name))
					return nil
				},
			})
		},
	}
}

func newBuildCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "build",
		Synopsis: "Build project images",
		Usage:    "<project-id|name>",
		Flags: cli.Flags{
			cli.Flag[[]string]{Name: "service", Usage: "Service to build (repeatable; all services with build directives when omitted)"},
			cmdutil.Enum(cli.Flag[string]{Name: "provider", Usage: "Build provider override"}, "local", "depot"),
			cli.Flag[bool]{Name: "push", Usage: "Push built images"},
			cli.Flag[bool]{Name: "load", Usage: "Load built images into Docker"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				buildProvider string
				buildServices []string
				buildPush     bool
				buildLoad     bool
			}{
				buildServices: cmd.Flag[[]string]("service"),
				buildProvider: cmd.Flag[string]("provider"),
				buildPush:     cmd.Flag[bool]("push"),
				buildLoad:     cmd.Flag[bool]("load"),
			}

			return runProjectStreamAction(cmd, cmd.Args[0], projectStreamActionConfig{
				endpoint:       clitypes.ProjectBuild,
				failureMessage: "failed to build project images",
				successMessage: "Images built successfully for project %s",
				body: types.ProjectBuildRequest{
					Services: opts.buildServices,
					Provider: opts.buildProvider,
					Push:     kit.Ternary(cmd.Flags.IsSet("push"), &opts.buildPush, nil),
					Load:     kit.Ternary(cmd.Flags.IsSet("load"), &opts.buildLoad, nil),
				},
			})
		},
	}
	return cmd
}

func newRunJobCmd() *cli.Command {
	return &cli.Command{
		Name:     "run-job",
		Synopsis: "Run a Compose job and stream its output",
		Usage:    "<project-id|name> <job>",
		Before:   cmdutil.ExactArgs(2),
		Run: func(cmd *cli.Context) error {
			return runProjectStreamAction(cmd, cmd.Args[0], projectStreamActionConfig{
				endpoint: func(envID, projectID string) string {
					return clitypes.ProjectJobRun(envID, projectID, cmd.Args[1])
				},
				failureMessage: "failed to run job " + cmd.Args[1],
				successMessage: "Job " + cmd.Args[1] + " completed successfully in project %s",
				unbounded:      true,
			})
		},
	}
}

func newUpdateServicesCmd() *cli.Command {
	return &cli.Command{
		Name:     "upgrade",
		Synopsis: "Update services that have a newer image (all services when none are given)",
		Usage:    "<project-id|name> [services...]",
		Before:   cmdutil.MinimumNArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ProjectRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}

			c.SetTimeout(30 * time.Minute)
			options, err := upgradeOptions(cmd, c, resolved.ID, cmd.Args[1:])
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.UpdaterResult]{
				Method:         http.MethodPost,
				Path:           clitypes.UpdaterRun(c.EnvID()),
				Body:           options,
				FailureMessage: "failed to update project services",
				Timeout:        30 * time.Minute,
				Render:         updater.RenderResult,
				Check:          updater.CheckResult,
			})
		},
	}
}

// upgradeOptions scopes the updater run like the UI: a project update runs after the project's update check,
// and named services are updated through their containers.
func upgradeOptions(cmd *cli.Context, c *client.Client, projectID string, services []string) (types.UpdaterOptions, error) {
	if len(services) == 0 {
		check, err := c.PostJSON[types.ProjectUpdateInfo](cmd.Ctx, clitypes.UpdaterProjectCheck(c.EnvID(), projectID), struct{}{})
		if err != nil {
			return types.UpdaterOptions{}, fmt.Errorf("failed to check project updates: %w", err)
		}
		if check.Data.ErrorCount > 0 {
			output.Warning("Update check failed for %d image(s): %s", check.Data.ErrorCount, kit.FromPtr(check.Data.ErrorMessage))
		}
		return types.UpdaterOptions{Type: "project", ResourceIds: []string{projectID}}, nil
	}

	type runtimeService struct {
		Name        string `json:"name"`
		ContainerID string `json:"containerId"`
	}
	// Decode only the service containers: compose service configs in this payload do not decode back into their types.
	runtime, err := c.GetJSON[struct {
		Name            string           `json:"name"`
		RuntimeServices []runtimeService `json:"runtimeServices"`
	}](cmd.Ctx, clitypes.ProjectRuntime(c.EnvID(), projectID))
	if err != nil {
		return types.UpdaterOptions{}, fmt.Errorf("failed to load project services: %w", err)
	}
	containerIDs := make([]string, 0, len(services))
	for _, name := range kit.Unique(services) {
		// One container per service: updating it recreates every replica of the service.
		index := slices.IndexFunc(runtime.Data.RuntimeServices, func(service runtimeService) bool {
			return service.Name == name && service.ContainerID != ""
		})
		if index < 0 {
			return types.UpdaterOptions{}, fmt.Errorf("service %s has no container in project %s", name, runtime.Data.Name)
		}
		containerIDs = append(containerIDs, runtime.Data.RuntimeServices[index].ContainerID)
	}
	return types.UpdaterOptions{Type: "container", ResourceIds: containerIDs}, nil
}

func newWorkspaceCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "workspace",
		Synopsis: "Work with project workspace files",
		Commands: cli.Commands{
			newWorkspaceCatCmd(),
			newWorkspaceDownloadCmd(),
			newUpdateIncludesCmd(),
		},
	}
	return cmd
}

func newWorkspaceCatCmd() *cli.Command {
	return &cli.Command{
		Name:     "cat",
		Synopsis: "Print a project workspace file",
		Usage:    "<project-id|name> <path>",
		Before:   cmdutil.ExactArgs(2),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ProjectRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}

			reqPath := clitypes.ProjectWorkspaceFile(c.EnvID(), resolved.ID) + "?relativePath=" + url.QueryEscape(cmd.Args[1])
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.WorkspaceFileContent]{
				Method:         http.MethodGet,
				Path:           reqPath,
				FailureMessage: "failed to get workspace file",
				Render: func(data types.WorkspaceFileContent) error {
					if data.Content == "" && data.ReadOnlyReason != "" {
						return fmt.Errorf("file %s has no inline content (%s); use `arcane projects workspace download` instead", cmd.Args[1], data.ReadOnlyReason)
					}
					_, _ = fmt.Fprint(output.Stdout(), data.Content)
					return nil
				},
			})
		},
	}
}

func newWorkspaceDownloadCmd() *cli.Command {
	return &cli.Command{
		Name:     "download",
		Synopsis: "Download a project workspace file",
		Usage:    "<project-id|name> <path> [output-file]",
		Before:   cmdutil.RangeArgs(2, 3),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ProjectRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}

			reqPath := clitypes.ProjectWorkspaceFileDownload(c.EnvID(), resolved.ID) + "?relativePath=" + url.QueryEscape(cmd.Args[1])
			resp, err := c.Request(cmd.Ctx, http.MethodGet, reqPath, nil)
			if err != nil {
				return fmt.Errorf("failed to download workspace file: %w", err)
			}
			defer func() { _ = resp.Body.Close() }()
			if ensureSuccessStatusErr := cmdutil.EnsureSuccessStatus(resp); ensureSuccessStatusErr != nil {
				return fmt.Errorf("failed to download workspace file: %w", ensureSuccessStatusErr)
			}

			outputFile := path.Base(cmd.Args[1])
			if len(cmd.Args) == 3 {
				outputFile = cmd.Args[2]
			}

			outputPath, err := filepath.Abs(outputFile)
			if err != nil {
				return fmt.Errorf("failed to create file %s: %w", outputFile, err)
			}
			file, err := acfs.Host{Special: true}.OpenFile(cmd.Ctx, outputPath, acfs.OpenOptions{
				Mode:     0o666,
				Write:    true,
				Create:   true,
				Truncate: true,
			})
			if err != nil {
				return fmt.Errorf("failed to create file %s: %w", outputFile, err)
			}
			written, copyErr := output.Copy(cmd.Ctx, file, resp.Body, output.TransferOptions{
				Total:        resp.ContentLength,
				Label:        "Downloading workspace file",
				ShowProgress: !cmdutil.JSONOutputEnabled(cmd),
			})
			closeErr := file.Close()
			if copyErr != nil {
				return fmt.Errorf("failed to write workspace file: %w", copyErr)
			}
			if closeErr != nil {
				return fmt.Errorf("failed to write workspace file: %w", closeErr)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(struct {
					Path  string `json:"path"`
					Bytes int64  `json:"bytes"`
				}{outputFile, written})
			}
			output.Success("Downloaded %s (%d bytes) to %s", cmd.Args[1], written, outputFile)
			return nil
		},
	}
}

func newExportCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "export",
		Synopsis: "Download a project, optionally with the data of its Docker-managed volumes, as a tar.gz archive",
		Usage:    "<project-id|name> [output-file]",
		Flags: cli.Flags{
			cli.Flag[[]string]{Name: "volume", Usage: "Compose key of a named or local external volume whose data to include (repeatable)"},
			cli.Flag[bool]{Name: "all-volumes", Usage: "Include the data of every volume the export includes by default"},
			cli.Flag[bool]{Name: "stop", Usage: "Stop a running project while its volumes are exported, then start it again"},
		},
		Before: cmdutil.RangeArgs(1, 2),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				volumes    []string
				allVolumes bool
				stop       bool
			}{
				volumes:    cmd.Flag[[]string]("volume"),
				allVolumes: cmd.Flag[bool]("all-volumes"),
				stop:       cmd.Flag[bool]("stop"),
			}

			if opts.stop && !opts.allVolumes && len(opts.volumes) == 0 {
				return errors.New("--stop requires --volume or --all-volumes")
			}
			if len(cmd.Args) == 2 {
				if info, statErr := os.Stat(cmd.Args[1]); statErr == nil && info.IsDir() {
					return fmt.Errorf("output path %s is a directory", cmd.Args[1])
				}
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			c.SetTimeout(30 * time.Minute)

			resolved, _, err := ProjectRef.Resolve(cmd.Ctx, c, cmd.Args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}
			volumes := opts.volumes
			if opts.allVolumes {
				options, optionsErr := c.GetJSON[types.ProjectExportOptions](cmd.Ctx, clitypes.ProjectExport(c.EnvID(), resolved.ID))
				if optionsErr != nil {
					return fmt.Errorf("failed to list project volumes: %w", optionsErr)
				}
				for _, volume := range options.Data.Volumes {
					if volume.Included && !slices.Contains(volumes, volume.Key) {
						volumes = append(volumes, volume.Key)
					}
				}
			}
			exported, err := c.PostJSON[types.UploadSession](cmd.Ctx, clitypes.ProjectExport(c.EnvID(), resolved.ID), types.ExportProjectArchive{
				Volumes:     volumes,
				StopProject: opts.stop,
			})
			if err != nil {
				return fmt.Errorf("failed to export project: %w", err)
			}
			if len(volumes) > 0 && !strings.HasSuffix(exported.Data.Filename, types.ProjectBundleExtension) {
				cmdutil.AbortUploadSession(cmd.Ctx, c, exported.Data.Kind, exported.Data.ID)
				return errors.New("the server does not support exporting volumes; upgrade Arcane")
			}

			outputFile := filepath.Base(exported.Data.Filename)
			if len(cmd.Args) == 2 {
				outputFile = cmd.Args[1]
			}
			info, statErr := os.Stat(outputFile)
			if statErr == nil && info.IsDir() {
				cmdutil.AbortUploadSession(cmd.Ctx, c, exported.Data.Kind, exported.Data.ID)
				return fmt.Errorf("output path %s is a directory", outputFile)
			}
			special := statErr == nil && !info.Mode().IsRegular()
			written, err := cmdutil.DownloadUploadSession(cmd.Ctx, c, exported.Data, cmdutil.DownloadOptions{
				OutputPath:   outputFile,
				Special:      special,
				ShowProgress: !cmdutil.JSONOutputEnabled(cmd),
			})
			if err != nil {
				return fmt.Errorf("failed to download project archive: %w", err)
			}
			if special {
				return nil
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(struct {
					Path    string   `json:"path"`
					Volumes []string `json:"volumes"`
					Bytes   int64    `json:"bytes"`
				}{
					Path:    outputFile,
					Volumes: volumes,
					Bytes:   written,
				})
			}
			output.Success("Saved %s (%s)", outputFile, output.Bytes(written))
			return nil
		},
	}
	return cmd
}

func newImportCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "import",
		Synopsis: "Create a project from an exported archive, restoring the volume data it holds",
		Usage:    "<file>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "name", Usage: "Name of the new project (default: the archive's file name)"},
			cli.Flag[bool]{Name: "start", Usage: "Deploy the project after the import"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				name  string
				start bool
			}{
				name:  cmd.Flag[string]("name"),
				start: cmd.Flag[bool]("start"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			c.SetTimeout(30 * time.Minute)

			name := filepath.Base(cmd.Args[0])
			for _, suffix := range []string{types.ProjectBundleExtension, ".tar.gz", ".tgz"} {
				if trimmed, ok := strings.CutSuffix(name, suffix); ok {
					name = trimmed
					break
				}
			}
			name = cmp.Or(opts.name, name)

			sessionID, err := cmdutil.UploadFileInChunks(cmd.Ctx, c, cmdutil.UploadOptions{
				Kind:         types.UploadKindProjectArchive,
				FilePath:     cmd.Args[0],
				ShowProgress: !cmdutil.JSONOutputEnabled(cmd),
			})
			if err != nil {
				return err
			}
			importErr := cmdutil.Run(cmd, c, cmdutil.Spec[types.CreateProjectResponse]{
				Method: http.MethodPost,
				Path:   clitypes.ProjectImport(c.EnvID()),
				Body: types.ImportProjectArchive{
					UploadID: sessionID,
					Name:     name,
					Start:    opts.start,
				},
				FailureMessage: "failed to import project",
				Render: func(data types.CreateProjectResponse) error {
					output.Success("Project %s imported%s", data.Name, kit.Ternary(opts.start, " and started", ""))
					output.KeyValue("ID", data.ID)
					return nil
				},
			})
			if importErr != nil {
				cmdutil.AbortUploadSession(cmd.Ctx, c, types.UploadKindProjectArchive, sessionID)
			}
			return importErr
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}
