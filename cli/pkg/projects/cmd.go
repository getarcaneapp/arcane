package projects

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	projectStreamFrame struct {
		Log   string `json:"log"`
		Error string `json:"error"`
		Done  bool   `json:"done"`
	}

	projectStreamActionConfig struct {
		body           any
		endpoint       func(string, string) string
		failureMessage string
		successMessage string
		unbounded      bool
	}

	projectTransferOptions struct {
		to      string
		name    string
		volumes bool
		start   bool
		force   bool
	}

	projectListOptions struct {
		projectsUpdatesFilter  string
		projectsStatusFilter   string
		projectsArchivedFilter string
		projectsLabelFilter    string
		limitFlag              int
		startFlag              int
		allFlag                bool
	}
)

var ProjectRef = cmdutil.ResourceRef[types.Project, types.Project]{
	EnvironmentScoped: true,
	Singular:          "project",
	Plural:            "projects",
	IDHint:            "the project ID",
	ListCmd:           "arcane projects list",
	GetPath:           clitypes.Project,
	IdentifierOf:      func(data types.Project) string { return data.ID },
	ListPath:          clitypes.Projects,
	Matches: func(item types.Project, identifierLower, original string) bool {
		return strings.Contains(strings.ToLower(item.ID), identifierLower) ||
			strings.Contains(strings.ToLower(item.Name), identifierLower) || strings.EqualFold(item.Name, original) ||
			strings.Contains(strings.ToLower(item.Path), identifierLower)
	},
	Label: func(match types.Project) string {
		return fmt.Sprintf("%s (%s, %s, %s)", match.Name, match.ID, match.Status, match.Path)
	},
	Promote: func(match types.Project) *types.Project { return &match },
}

func Command() *cli.Command {
	cmd := &cli.Command{
		Name:     "projects",
		Aliases:  []string{"project", "proj", "p"},
		Synopsis: "Manage projects",
		Commands: cli.Commands{
			newTagsCmd(),
			newTagCmd(),
			newArchiveCmd(),
			newUnarchiveCmd(),
			newBuildCmd(),
			newRunJobCmd(),
			newUpdateServicesCmd(),
			newWorkspaceCmd(),
			newListCmd(),
			newUpdatesCmd(),
			newGetCmd(),
			newUpCmd(),
			newDownCmd(),
			newRestartCmd(),
			newRedeployCmd(),
			newPullCmd(),
			newCountsCmd(),
			newDestroyCmd(),
			newTransferCmd(types.ProjectTransferModeCopy),
			newTransferCmd(types.ProjectTransferModeMove),
			newCreateCmd(),
			newUpdateCmd(),
			newExportCmd(),
			newImportCmd(),
		},
	}
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newListCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List projects",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of projects to show"},
			cli.Flag[int]{Name: "start", Usage: cmdutil.StartFlagUsage},
			cli.Flag[bool]{Name: "all", Short: "a", Usage: cmdutil.AllFlagUsage + ", including archived projects"},
			cmdutil.Enum(cli.Flag[string]{Name: "updates", Usage: "Filter by update status"}, "has_update", "up_to_date", "error", "unknown"),
			cli.Flag[string]{Name: "status", Usage: "Filter by status (comma-separated: running, stopped, partially running)"},
			cmdutil.Enum(cli.Flag[string]{Name: "archived", Usage: "Archived filter"}, "true", "false", "all"),
			cli.Flag[string]{Name: "label", Usage: "Filter by container label (key or key=value)"},
		},
		Before: cmdutil.NoArgs,
		Run:    runProjectList,
	}
	cmdutil.SetScope(cmdutil.ScopeMerged, cmd)
	return cmd
}

func newUpdatesCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "updates",
		Synopsis: "List projects with available updates",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of projects to show"},
			cli.Flag[int]{Name: "start", Usage: cmdutil.StartFlagUsage},
			cli.Flag[bool]{Name: "all", Short: "a", Usage: cmdutil.AllFlagUsage},
		},
		Before: cmdutil.NoArgs,
		Run:    runProjectList,
	}
	cmdutil.SetScope(cmdutil.ScopeMerged, cmd)
	return cmd
}

func newDestroyCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "destroy",
		Aliases:  []string{"rm", "remove"},
		Synopsis: "Destroy project and remove all containers",
		Usage:    "<project-id|name>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Force destroy without confirmation"},
			cli.Flag[bool]{Name: "remove-files", Default: true, Usage: "Remove the project's files from disk"},
			cli.Flag[bool]{Name: "remove-volumes", Usage: "Remove the project's volumes"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				forceFlag            bool
				destroyRemoveFiles   bool
				destroyRemoveVolumes bool
			}{
				forceFlag:            cmd.Flag[bool]("force"),
				destroyRemoveFiles:   cmd.Flag[bool]("remove-files"),
				destroyRemoveVolumes: cmd.Flag[bool]("remove-volumes"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ProjectRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}

			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.forceFlag,
				Prompt:         fmt.Sprintf("Are you sure you want to destroy project %s? This will remove all containers!", cmp.Or(resolved.Name, resolved.ID)),
				Path:           clitypes.Project(c.EnvID(), resolved.ID),
				Body:           types.ProjectDestroy{RemoveFiles: &opts.destroyRemoveFiles, RemoveVolumes: opts.destroyRemoveVolumes},
				FailureMessage: "failed to destroy project",
				SuccessMessage: fmt.Sprintf("Project %s destroyed successfully", resolved.Name),
			})
		},
	}
	return cmd
}

func newTransferCmd(mode types.ProjectTransferMode) *cli.Command {
	flags := cli.Flags{
		cli.Flag[string]{Name: "to", Usage: "Target agent ID", Required: true},
		cli.Flag[string]{Name: "name", Usage: "Project name on the target agent (default: the source project's name)"},
		cli.Flag[bool]{Name: "volumes", Default: mode == types.ProjectTransferModeMove, Usage: "Copy the data of the project's named volumes (stops the source while copying)"},
		cli.Flag[bool]{Name: "start", Usage: "Deploy the project on the target agent (default: whether the source is running)"},
	}
	if mode == types.ProjectTransferModeMove {
		flags = append(flags, cli.Flag[bool]{Name: "force", Short: "f", Usage: "Force move without confirmation"})
	}
	return &cli.Command{
		Name:     string(mode),
		Usage:    "<project-id|name>",
		Synopsis: kit.Ternary(mode == types.ProjectTransferModeMove, "Move project to another agent", "Copy project to another agent"),
		Flags:    flags,
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := projectTransferOptions{
				to:      cmd.Flag[string]("to"),
				name:    cmd.Flag[string]("name"),
				volumes: cmd.Flag[bool]("volumes"),
				start:   cmd.Flag[bool]("start"),
				force:   cmd.Flag[bool]("force"),
			}

			return runProjectTransfer(cmd, cmd.Args[0], mode, opts)
		},
	}
}

func runProjectTransfer(cmd *cli.Context, identifier string, mode types.ProjectTransferMode, opts projectTransferOptions) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}

	resolved, _, err := ProjectRef.Resolve(cmd.Ctx, c, identifier, false)
	if err != nil {
		return err
	}

	request := types.ProjectTransferRequest{
		TargetEnvironmentID: opts.to,
		Mode:                mode,
		Name:                cmp.Or(opts.name, resolved.Name),
		IncludeVolumes:      opts.volumes,
		Start:               kit.Ternary(cmd.Flags.IsSet("start"), opts.start, resolved.RunningCount > 0),
	}
	preflight, err := c.PostJSON[types.ProjectTransferPreflight](cmd.Ctx, clitypes.ProjectTransferPreflight(c.EnvID(), resolved.ID), request)
	if err != nil {
		return fmt.Errorf("failed to check project %s: %w", mode, err)
	}

	if cmdutil.JSONOutputEnabled(cmd) && !preflight.Data.Allowed {
		if printErr := cmdutil.PrintJSON(preflight.Data); printErr != nil {
			return printErr
		}
	}
	if !cmdutil.JSONOutputEnabled(cmd) {
		for _, check := range preflight.Data.Checks {
			output.Warning("%s: %s", check.Severity, check.Message)
		}
	}
	if !preflight.Data.Allowed {
		return fmt.Errorf("project %s %s blocked by preflight checks", mode, resolved.Name)
	}

	if mode == types.ProjectTransferModeMove {
		confirmed, confirmErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
			Label: fmt.Sprintf("Are you sure you want to move project %s to agent %s? The source is stopped after the target succeeds; its files and volumes are kept.", resolved.Name, opts.to),
			Force: opts.force,
		})
		if confirmErr != nil || !confirmed {
			return confirmErr
		}
	}

	return cmdutil.Run(cmd, c, cmdutil.Spec[types.ProjectTransferStarted]{
		Method:         http.MethodPost,
		Path:           clitypes.ProjectTransfer(c.EnvID(), resolved.ID),
		Body:           request,
		FailureMessage: fmt.Sprintf("failed to start project %s", mode),
		Render: func(data types.ProjectTransferStarted) error {
			output.Success("Started %s of project %s to agent %s", mode, resolved.Name, opts.to)
			output.KeyValue("Activity", data.ActivityID)
			output.Info("Progress is in the activity log: arcane activities get %s --agent %s", data.ActivityID, c.EnvID())
			return nil
		},
	})
}

func newGetCmd() *cli.Command {
	return &cli.Command{
		Name:     "get",
		Synopsis: "Get project details",
		Usage:    "<project-id|name>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			allowPrompt := cmdutil.AllowPrompt(cmd)
			resolved, err := ProjectRef.Fetch(cmd.Ctx, c, cmd.Args[0], allowPrompt)
			if err != nil {
				return err
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(resolved)
			}

			output.Header("Project Details")
			output.KeyValue("ID", resolved.ID)
			output.KeyValue("Name", resolved.Name)
			output.KeyValue("Status", resolved.Status)
			output.KeyValue("Services", resolved.ServiceCount)
			output.KeyValue("Running", resolved.RunningCount)
			return nil
		},
	}
}

func newUpCmd() *cli.Command {
	return &cli.Command{
		Name:     "up",
		Synopsis: "Start project services",
		Usage:    "<project-id|name>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			return runProjectStreamAction(cmd, cmd.Args[0], projectStreamActionConfig{
				endpoint: func(envID, projectID string) string {
					return clitypes.ProjectDeploy(envID, projectID, "up")
				},
				failureMessage: "failed to start project",
				successMessage: "Project %s started successfully",
			})
		},
	}
}

func newDownCmd() *cli.Command {
	return &cli.Command{
		Name:     "down",
		Synopsis: "Stop project services",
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
				Path:           clitypes.ProjectAction(c.EnvID(), resolved.ID, "down", nil),
				FailureMessage: "failed to stop project",
				Render: func(types.MessageResponse) error {
					output.Success("%s", fmt.Sprintf("Project %s stopped successfully", resolved.Name))
					return nil
				},
			})
		},
	}
}

func newRestartCmd() *cli.Command {
	return &cli.Command{
		Name:     "restart",
		Synopsis: "Restart project services",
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
				Path:           clitypes.ProjectAction(c.EnvID(), resolved.ID, "restart", nil),
				FailureMessage: "failed to restart project",
				Render: func(types.MessageResponse) error {
					output.Success("%s", fmt.Sprintf("Project %s restarted successfully", resolved.Name))
					return nil
				},
			})
		},
	}
}

func newRedeployCmd() *cli.Command {
	return &cli.Command{
		Name:     "redeploy",
		Synopsis: "Redeploy project (pull images and restart)",
		Usage:    "<project-id|name>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			return runProjectStreamAction(cmd, cmd.Args[0], projectStreamActionConfig{
				endpoint: func(envID, projectID string) string {
					return clitypes.ProjectDeploy(envID, projectID, "redeploy")
				},
				failureMessage: "failed to redeploy project",
				successMessage: "Project %s redeployed successfully",
			})
		},
	}
}

func newPullCmd() *cli.Command {
	return &cli.Command{
		Name:     "pull",
		Synopsis: "Pull latest images for project",
		Usage:    "<project-id|name>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			return runProjectStreamAction(cmd, cmd.Args[0], projectStreamActionConfig{
				endpoint: func(envID, projectID string) string {
					return clitypes.ProjectDeploy(envID, projectID, "pull")
				},
				failureMessage: "failed to pull images",
				successMessage: "Images pulled successfully for project %s",
			})
		},
	}
}

func runProjectStreamAction(cmd *cli.Context, identifier string, cfg projectStreamActionConfig) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}

	resolved, _, err := ProjectRef.Resolve(cmd.Ctx, c, identifier, false)
	if err != nil {
		return err
	}

	// Streamed actions can take a long time as they may pull images.
	c.SetTimeout(kit.Ternary(cfg.unbounded, 0, 30*time.Minute))

	resp, err := c.Request(cmd.Ctx, http.MethodPost, cfg.endpoint(c.EnvID(), resolved.ID), cfg.body)
	if err != nil {
		return fmt.Errorf("%s: %w", cfg.failureMessage, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if ensureSuccessStatusErr := cmdutil.EnsureSuccessStatus(resp); ensureSuccessStatusErr != nil {
		return fmt.Errorf("%s: %w", cfg.failureMessage, ensureSuccessStatusErr)
	}

	jsonMode := cmdutil.JSONOutputEnabled(cmd)
	frames := make([]jsontext.Value, 0)
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		var frame projectStreamFrame
		if json.Unmarshal([]byte(line), &frame) != nil {
			continue
		}
		if jsonMode {
			frames = append(frames, jsontext.Value(line))
		}
		if frame.Error != "" {
			return fmt.Errorf("%s: %s", cfg.failureMessage, frame.Error)
		}
		if frame.Done {
			break
		}
		if !jsonMode && frame.Log != "" {
			_, _ = fmt.Fprintln(output.Stdout(), frame.Log)
		}
	}

	if scanErr := scanner.Err(); scanErr != nil {
		return fmt.Errorf("%s: %w", cfg.failureMessage, scanErr)
	}

	if jsonMode {
		return cmdutil.PrintJSON(frames)
	}
	output.Success(cfg.successMessage, resolved.Name)
	return nil
}

func newCreateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "create",
		Synopsis: "Create a new project from a Docker Compose file",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "name", Usage: "Project name", Required: true},
			cli.Flag[string]{Name: "file", Short: "f", Usage: "Docker Compose file", Required: true},
			cli.Flag[string]{Name: "env-file", Usage: "Environment file"},
			cli.Flag[string]{Name: "directory", Usage: "Container path of the projects directory to create the project in (defaults to the primary projects directory)"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				createName      string
				createFile      string
				createEnvFile   string
				createDirectory string
			}{
				createName:      cmd.Flag[string]("name"),
				createFile:      cmd.Flag[string]("file"),
				createEnvFile:   cmd.Flag[string]("env-file"),
				createDirectory: cmd.Flag[string]("directory"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			createPath, err := filepath.Abs(opts.createFile)
			if err != nil {
				return fmt.Errorf("failed to read compose file: %w", err)
			}
			composeBytes, err := acfs.Host{Special: true}.ReadFile(cmd.Ctx, createPath)
			if err != nil {
				return fmt.Errorf("failed to read compose file: %w", err)
			}

			body := types.CreateProject{
				Name:           opts.createName,
				ComposeContent: string(composeBytes),
				Directory:      opts.createDirectory,
			}

			if opts.createEnvFile != "" {
				createEnvPath, readFileErr := filepath.Abs(opts.createEnvFile)
				if readFileErr != nil {
					return fmt.Errorf("failed to read env file: %w", readFileErr)
				}
				envBytes, readFileErr := acfs.Host{Special: true}.ReadFile(cmd.Ctx, createEnvPath)
				if readFileErr != nil {
					return fmt.Errorf("failed to read env file: %w", readFileErr)
				}
				body.EnvContent = new(string(envBytes))
			}

			// Creating can take a long time as it may pull images
			c.SetTimeout(30 * time.Minute)

			projectJSON, err := json.Marshal(body)
			if err != nil {
				return fmt.Errorf("failed to encode project configuration: %w", err)
			}
			manifestJSON, err := json.Marshal(types.CreateProjectWorkspaceManifest{FileChanges: []types.WorkspaceFileChange{}})
			if err != nil {
				return fmt.Errorf("failed to encode project workspace manifest: %w", err)
			}
			var requestBody bytes.Buffer
			writer := multipart.NewWriter(&requestBody)
			if writeFieldErr := writer.WriteField("project", string(projectJSON)); writeFieldErr != nil {
				return fmt.Errorf("failed to write project configuration: %w", writeFieldErr)
			}
			if writeManifestErr := writer.WriteField("manifest", string(manifestJSON)); writeManifestErr != nil {
				return fmt.Errorf("failed to write project workspace manifest: %w", writeManifestErr)
			}
			if closeErr := writer.Close(); closeErr != nil {
				return fmt.Errorf("failed to finalize project request: %w", closeErr)
			}

			resp, err := c.RequestRaw(cmd.Ctx, http.MethodPost, clitypes.Projects(c.EnvID()), &requestBody, map[string]string{"Content-Type": writer.FormDataContentType()})
			if err != nil {
				return fmt.Errorf("failed to create project: %w", err)
			}
			defer func() { _ = resp.Body.Close() }()
			responseBody, readErr := cmdutil.ReadJSONBody(resp)
			if readErr != nil {
				return fmt.Errorf("failed to create project: %w", readErr)
			}
			var result types.ApiResponse[jsontext.Value]
			if decodeErr := json.Unmarshal(responseBody, &result); decodeErr != nil {
				return fmt.Errorf("failed to parse response: %w", decodeErr)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(result.Data)
			}
			var data types.CreateProjectResponse
			if decodeErr := json.Unmarshal(result.Data, &data); decodeErr != nil {
				return fmt.Errorf("failed to parse response: %w", decodeErr)
			}

			output.Success("Project %s created successfully", data.Name)
			output.Header("Project Details")
			output.KeyValue("ID", data.ID)
			output.KeyValue("Name", data.Name)
			output.KeyValue("Status", data.Status)
			output.KeyValue("Path", data.Path)
			return nil
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func newUpdateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "update",
		Synopsis: "Update an existing project",
		Usage:    "<project-id|name>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "name", Usage: "New project name"},
			cli.Flag[string]{Name: "file", Short: "f", Usage: "Docker Compose file"},
			cli.Flag[string]{Name: "env-file", Usage: "Environment file"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				updateName    string
				updateFile    string
				updateEnvFile string
			}{
				updateName:    cmd.Flag[string]("name"),
				updateFile:    cmd.Flag[string]("file"),
				updateEnvFile: cmd.Flag[string]("env-file"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ProjectRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}

			req := map[string]any{}
			if cmd.Flags.IsSet("name") {
				req["name"] = opts.updateName
			}
			if cmd.Flags.IsSet("file") {
				updatePath, readFileErr := filepath.Abs(opts.updateFile)
				if readFileErr != nil {
					return fmt.Errorf("failed to read compose file: %w", readFileErr)
				}
				composeBytes, readFileErr := acfs.Host{Special: true}.ReadFile(cmd.Ctx, updatePath)
				if readFileErr != nil {
					return fmt.Errorf("failed to read compose file: %w", readFileErr)
				}
				req["composeContent"] = string(composeBytes)
			}
			if cmd.Flags.IsSet("env-file") {
				updateEnvPath, readEnvFileErr := filepath.Abs(opts.updateEnvFile)
				if readEnvFileErr != nil {
					return fmt.Errorf("failed to read env file: %w", readEnvFileErr)
				}
				envBytes, readEnvFileErr := acfs.Host{Special: true}.ReadFile(cmd.Ctx, updateEnvPath)
				if readEnvFileErr != nil {
					return fmt.Errorf("failed to read env file: %w", readEnvFileErr)
				}
				req["envContent"] = string(envBytes)
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Project]{
				Method:         http.MethodPatch,
				Path:           clitypes.Project(c.EnvID(), resolved.ID),
				Body:           req,
				FailureMessage: "failed to update project",
				Render: func(types.Project) error {
					output.Success("Project %s updated successfully", resolved.Name)
					return nil
				},
			})
		},
	}
	return cmd
}

func newUpdateIncludesCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "update",
		Aliases:  []string{"update-includes"},
		Synopsis: "Update an include file in a project workspace",
		Usage:    "<project-id|name>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "file", Short: "f", Usage: "Include file", Required: true},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				includesFile string
			}{
				includesFile: cmd.Flag[string]("file"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ProjectRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}

			includesPath, err := filepath.Abs(opts.includesFile)
			if err != nil {
				return fmt.Errorf("failed to read include file: %w", err)
			}
			content, err := acfs.Host{Special: true}.ReadFile(cmd.Ctx, includesPath)
			if err != nil {
				return fmt.Errorf("failed to read include file: %w", err)
			}

			current, err := c.GetJSON[types.Workspace](cmd.Ctx, clitypes.ProjectWorkspace(c.EnvID(), resolved.ID))
			if err != nil {
				return fmt.Errorf("failed to get project workspace: %w", err)
			}

			relativePath := filepath.ToSlash(filepath.Base(opts.includesFile))
			operation := types.FileOpCreateFile
			if slices.ContainsFunc(current.Data.Files, func(entry types.WorkspaceFileEntry) bool {
				return entry.RelativePath == relativePath && !entry.IsDirectory
			}) {
				operation = types.FileOpUpdateFile
			}
			manifest := types.ProjectWorkspaceUpdateManifest{
				FileChanges: []types.WorkspaceFileChange{
					{
						Operation:    operation,
						RelativePath: relativePath,
						UploadIndex:  new(0),
					},
				},
			}
			manifestJSON, err := json.Marshal(manifest)
			if err != nil {
				return fmt.Errorf("failed to encode workspace manifest: %w", err)
			}
			var requestBody bytes.Buffer
			writer := multipart.NewWriter(&requestBody)
			if writeFieldErr := writer.WriteField("manifest", string(manifestJSON)); writeFieldErr != nil {
				return fmt.Errorf("failed to write workspace manifest: %w", writeFieldErr)
			}
			filePart, err := writer.CreateFormFile("files", filepath.Base(opts.includesFile))
			if err != nil {
				return fmt.Errorf("failed to create workspace upload: %w", err)
			}
			if _, writeErr := filePart.Write(content); writeErr != nil {
				return fmt.Errorf("failed to write workspace upload: %w", writeErr)
			}
			if closeErr := writer.Close(); closeErr != nil {
				return fmt.Errorf("failed to finalize workspace upload: %w", closeErr)
			}

			resp, err := c.RequestRaw(cmd.Ctx, http.MethodPatch, clitypes.ProjectWorkspace(c.EnvID(), resolved.ID), &requestBody, map[string]string{"Content-Type": writer.FormDataContentType()})
			if err != nil {
				return fmt.Errorf("failed to update include file: %w", err)
			}
			defer func() { _ = resp.Body.Close() }()
			responseBody, readErr := cmdutil.ReadJSONBody(resp)
			if readErr != nil {
				return fmt.Errorf("failed to update include file: %w", readErr)
			}
			var result types.ApiResponse[jsontext.Value]
			if decodeErr := json.Unmarshal(responseBody, &result); decodeErr != nil {
				return fmt.Errorf("failed to parse response: %w", decodeErr)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(result.Data)
			}

			output.Success("Include file %s updated successfully for project %s", filepath.Base(opts.includesFile), resolved.Name)
			return nil
		},
	}
	return cmd
}

func newCountsCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "counts",
		Synopsis: "Get project counts",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[map[string]any]{
				Method:         http.MethodGet,
				Path:           clitypes.ProjectsCounts(c.EnvID()),
				FailureMessage: "failed to get project counts",
				Render: func(data map[string]any) error {
					output.Header("Project Counts")
					for k, v := range data {
						output.KeyValue(k, v)
					}
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeMerged, cmd)
	return cmd
}

func runProjectList(cmd *cli.Context) error {
	opts := projectListOptions{
		projectsUpdatesFilter:  cmd.Flag[string]("updates"),
		projectsStatusFilter:   cmd.Flag[string]("status"),
		projectsArchivedFilter: cmd.Flag[string]("archived"),
		projectsLabelFilter:    cmd.Flag[string]("label"),
		limitFlag:              cmd.Flag[int]("limit"),
		startFlag:              cmd.Flag[int]("start"),
		allFlag:                cmd.Flag[bool]("all"),
	}
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}

	query := url.Values{}
	updatesFilter := kit.Ternary(cmd.Command.Name == "updates", "has_update", strings.TrimSpace(opts.projectsUpdatesFilter))
	if updatesFilter != "" {
		query.Set("updates", updatesFilter)
	}
	if opts.projectsStatusFilter != "" {
		query.Set("status", opts.projectsStatusFilter)
	}
	if labelFilter := strings.TrimSpace(opts.projectsLabelFilter); labelFilter != "" {
		query.Set("label", labelFilter)
	}
	// The server excludes archived projects unless asked, so --all has to opt
	// into them explicitly to actually mean "everything".
	switch {
	case opts.projectsArchivedFilter != "":
		query.Set("archived", opts.projectsArchivedFilter)
	case opts.allFlag:
		query.Set("archived", "all")
	}

	if updatesFilter != "" && !cmdutil.JSONOutputEnabled(cmd) {
		output.Header("Project Updates")
	}

	return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.Project]{
		Resource: "projects",
		Endpoint: clitypes.Projects(c.EnvID()),
		Params:   cmdutil.ListParams{Resource: "projects", Limit: opts.limitFlag, FallbackDefault: 20, Start: opts.startFlag, All: opts.allFlag},
		Query:    query,
		Headers:  kit.Ternary(updatesFilter != "", []string{"ID", "NAME", "STATUS", "UPDATES", "IMAGES", "UPDATED"}, []string{"ID", "NAME", "STATUS", "SERVICES", "RUNNING", "CREATED"}),
		Row: func(proj types.Project) []string {
			if updatesFilter == "" {
				return []string{
					proj.ID,
					proj.Name,
					proj.Status,
					strconv.Itoa(proj.ServiceCount),
					strconv.Itoa(proj.RunningCount),
					proj.CreatedAt,
				}
			}
			imageCount := 0
			updatedCount := 0
			status := "unknown"
			if proj.UpdateInfo != nil {
				imageCount = proj.UpdateInfo.ImageCount
				updatedCount = proj.UpdateInfo.ImagesWithUpdates
				if strings.TrimSpace(proj.UpdateInfo.Status) != "" {
					status = proj.UpdateInfo.Status
				}
			}
			return []string{
				proj.ID,
				proj.Name,
				proj.Status,
				status,
				strconv.Itoa(imageCount),
				strconv.Itoa(updatedCount),
			}
		},
	})
}
