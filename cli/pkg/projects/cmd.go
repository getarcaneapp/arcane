package projects

import (
	"bufio"
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/cli/v3/pkg/backups"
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
		confirm        func(*cobra.Command, string) (bool, error)
		failureMessage string
		successMessage string
		unbounded      bool
	}

	projectDeployFlags struct {
		types.ProjectDeployOptions
		force bool
	}

	projectTransferOptions struct {
		to      string
		name    string
		volumes bool
		start   bool
		force   bool
		check   bool
		create  bool
	}

	projectListOptions struct {
		projectsUpdatesFilter  string
		projectsStatusFilter   string
		projectsArchivedFilter string
		projectsLabelFilter    string
		search                 string
		sort                   string
		order                  string
		tags                   []string
		names                  []string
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
	ListCmd:           "arcane-cli projects list",
	GetPath:           clitypes.Project,
	IdentifierOf:      func(data types.Project) string { return data.ID },
	CanFetchDirectly: func(identifier string) bool {
		if strings.HasPrefix(identifier, types.DiscoveredProjectIDPrefix) {
			return true
		}
		_, err := uuid.Parse(identifier)
		return err == nil
	},
	SearchCandidates: searchProjects,
	Label: func(match types.Project) string {
		return fmt.Sprintf("%s (%s, %s, %s)", match.Name, match.ID, match.Status, match.Path)
	},
	Promote: func(match types.Project) *types.Project { return &match },
	Exact: func(item types.Project, identifierLower, original string) bool {
		return strings.EqualFold(item.Name, original) || strings.ToLower(item.ID) == identifierLower
	},
}

func Command() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "projects",
		Aliases: []string{"project", "proj", "p"},
		Short:   "Manage projects",
	}
	cmd.AddCommand(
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
		newStartCmd(),
		newStopCmd(),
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
		newLogsCmd(),
		newMetricsCmd(),
		newBackupsCmd(),
		newComposeCmd(),
		newDirectoriesCmd(),
		newJobsCmd(),
		newReferencesCmd(),
		newRevisionsCmd(),
		newServicesCmd(),
	)
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newListCmd() *cobra.Command {
	var opts projectListOptions
	cmd := &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List projects",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE:         func(cmd *cobra.Command, args []string) error { return runProjectList(cmd, opts) },
	}
	cmd.Flags().IntVarP(&opts.limitFlag, "limit", "n", 20, "Number of projects to show")
	cmd.Flags().IntVar(&opts.startFlag, "start", 0, cmdutil.StartFlagUsage)
	cmd.Flags().BoolVarP(&opts.allFlag, "all", "a", false, cmdutil.AllFlagUsage+", including archived projects")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.projectsUpdatesFilter, "updates", "", "", "Filter by update status", "has_update", "up_to_date", "error", "unknown")
	cmd.Flags().StringVar(&opts.projectsStatusFilter, "status", "", "Only show projects with this status (comma-separated: running, stopped, partially running)")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.projectsArchivedFilter, "archived", "", "", "Archived filter", "true", "false", "all")
	cmd.Flags().StringVar(&opts.projectsLabelFilter, "label", "", "Only show projects that have a container with this label (key or key=value)")
	cmd.Flags().StringVar(&opts.search, "search", "", "Only show projects whose name, folder, status or tag contains this text")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.sort, "sort", "", "", "Field to sort by", "name", "path", "status", "createdAt", "serviceCount")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.order, "order", "", "", "Sort order", "asc", "desc")
	cmd.Flags().StringSliceVar(&opts.tags, "tag", nil, "Only projects with one of these tags (repeatable)")
	cmd.Flags().StringSliceVar(&opts.names, "name", nil, "Only projects with exactly one of these names (repeatable)")
	cmdutil.SetScope(cmdutil.ScopeMerged, cmd)
	return cmd
}

func newUpdatesCmd() *cobra.Command {
	var opts projectListOptions
	cmd := &cobra.Command{
		Use:          "updates",
		Short:        "List projects with available updates",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE:         func(cmd *cobra.Command, args []string) error { return runProjectList(cmd, opts) },
	}
	cmd.Flags().IntVarP(&opts.limitFlag, "limit", "n", 20, "Number of projects to show")
	cmd.Flags().IntVar(&opts.startFlag, "start", 0, cmdutil.StartFlagUsage)
	cmd.Flags().BoolVarP(&opts.allFlag, "all", "a", false, cmdutil.AllFlagUsage)
	cmd.AddCommand(newUpdatesGetCmd())
	cmdutil.SetScope(cmdutil.ScopeMerged, cmd)
	return cmd
}

func newDestroyCmd() *cobra.Command {
	var opts struct {
		forceFlag            bool
		destroyRemoveFiles   bool
		destroyRemoveVolumes bool
	}
	cmd := &cobra.Command{
		Use:          "destroy <project-id|name>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Destroy project and remove all containers",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ProjectRef.Resolve(cmd.Context(), c, args[0], false)
			if err != nil {
				return err
			}

			removed := "its containers"
			switch {
			case opts.destroyRemoveFiles && opts.destroyRemoveVolumes:
				removed = "its containers, its files and the data in its volumes"
			case opts.destroyRemoveFiles:
				removed = "its containers and files"
			case opts.destroyRemoveVolumes:
				removed = "its containers and the data in its volumes"
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.forceFlag,
				Prompt:         fmt.Sprintf("Are you sure you want to destroy project %s? This removes %s.", resolved.Name, removed),
				Path:           clitypes.Project(c.EnvID(), resolved.ID),
				Body:           types.ProjectDestroy{RemoveFiles: &opts.destroyRemoveFiles, RemoveVolumes: opts.destroyRemoveVolumes},
				FailureMessage: "failed to destroy project",
				SuccessMessage: fmt.Sprintf("Project %s destroyed", resolved.Name),
			})
		},
	}
	cmd.Flags().BoolVarP(&opts.forceFlag, "force", "f", false, "Skip the confirmation prompt")
	cmd.Flags().BoolVar(&opts.destroyRemoveFiles, "remove-files", true, "Remove the project's files from disk")
	cmd.Flags().BoolVar(&opts.destroyRemoveVolumes, "remove-volumes", false, "Remove the project's volumes")
	return cmd
}

func newTransferCmd(mode types.ProjectTransferMode) *cobra.Command {
	var opts projectTransferOptions
	cmd := &cobra.Command{
		Use:   string(mode) + " <project-id|name>",
		Short: kit.Ternary(mode == types.ProjectTransferModeMove, "Move project to another agent", "Copy project to another agent"),
		Example: fmt.Sprintf(`  arcane-cli projects %[1]s demo --to edge1 --check
  arcane-cli projects %[1]s demo --to edge1 --create-missing`, mode),
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runProjectTransfer(cmd, args[0], mode, opts)
		},
	}
	cmd.Flags().StringVar(&opts.to, "to", "", "Target agent name or ID")
	cmd.Flags().StringVar(&opts.name, "name", "", "Project name on the target agent (default: the source project's name)")
	cmd.Flags().BoolVar(&opts.volumes, "volumes", mode == types.ProjectTransferModeMove, "Copy the data of the project's named volumes (stops the source while copying)")
	cmd.Flags().BoolVar(&opts.start, "start", false, "Deploy the project on the target agent (default: whether the source is running)")
	cmd.Flags().BoolVar(&opts.create, "create-missing", false, "Create the external volumes and networks that are missing on the target agent")
	cmd.Flags().BoolVar(&opts.check, "check", false, "Only show what stands in the way, without changing anything")
	cmd.MarkFlagsMutuallyExclusive("check", "create-missing")
	if mode == types.ProjectTransferModeMove {
		cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	}
	_ = cmd.MarkFlagRequired("to")
	return cmd
}

func runProjectTransfer(cmd *cobra.Command, identifier string, mode types.ProjectTransferMode, opts projectTransferOptions) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}

	resolved, _, err := ProjectRef.Resolve(cmd.Context(), c, identifier, false)
	if err != nil {
		return err
	}

	transferred := kit.Ternary(mode == types.ProjectTransferModeMove, "moved", "copied")
	target, err := resolveAgent(cmd, opts.to)
	if err != nil {
		return err
	}
	request := types.ProjectTransferRequest{
		TargetEnvironmentID: target.ID,
		Mode:                mode,
		Name:                cmp.Or(opts.name, resolved.Name),
		IncludeVolumes:      opts.volumes,
		Start:               kit.Ternary(cmd.Flags().Changed("start"), opts.start, resolved.RunningCount > 0),
	}
	preflight, err := c.PostJSON[types.ProjectTransferPreflight](cmd.Context(), clitypes.ProjectTransferPreflight(c.EnvID(), resolved.ID), request)
	if err != nil {
		return fmt.Errorf("failed to check project %s: %w", mode, err)
	}
	missing := missingTransferResources(preflight.Data.Checks, target.ID)
	if opts.create && len(missing) > 0 {
		for _, resource := range missing {
			if _, createErr := c.PostJSON[types.MessageResponse](cmd.Context(), clitypes.ProjectTransferResources(c.EnvID(), resolved.ID), resource); createErr != nil {
				return fmt.Errorf("failed to create %s %s on agent %s: %w", resource.Kind, resource.Name, target.Name, createErr)
			}
			_, _ = fmt.Fprintf(output.Stderr(), "Created %s %s on agent %s\n", resource.Kind, resource.Name, target.Name)
		}
		preflight, err = c.PostJSON[types.ProjectTransferPreflight](cmd.Context(), clitypes.ProjectTransferPreflight(c.EnvID(), resolved.ID), request)
		if err != nil {
			return fmt.Errorf("failed to check project %s: %w", mode, err)
		}
		missing = missingTransferResources(preflight.Data.Checks, target.ID)
	}

	if cmdutil.JSONOutputEnabled(cmd) && (opts.check || !preflight.Data.Allowed) {
		if printErr := cmdutil.PrintJSON(preflight.Data); printErr != nil {
			return printErr
		}
	}
	if !cmdutil.JSONOutputEnabled(cmd) {
		for _, check := range preflight.Data.Checks {
			output.Warning("%s: %s", kit.Ternary(check.Severity == types.ProjectTransferSeverityError, "Blocked", "Warning"), check.Message)
		}
	}
	if !preflight.Data.Allowed && len(missing) > 0 {
		return fmt.Errorf("project %s cannot be %s to agent %s yet; --create-missing creates the missing volumes and networks", resolved.Name, transferred, target.Name)
	}
	if !preflight.Data.Allowed {
		return fmt.Errorf("project %s cannot be %s to agent %s", resolved.Name, transferred, target.Name)
	}
	if opts.check {
		if !cmdutil.JSONOutputEnabled(cmd) {
			output.Success("Project %s can be %s to agent %s", resolved.Name, transferred, target.Name)
		}
		return nil
	}

	if mode == types.ProjectTransferModeMove {
		confirmed, confirmErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
			Label: fmt.Sprintf("Are you sure you want to move project %s to agent %s? The source is stopped after the target succeeds; its files and volumes are kept.", resolved.Name, target.Name),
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
			output.Success("Started %s of project %s to agent %s", mode, resolved.Name, target.Name)
			backups.PrintActivity(data.ActivityID, c.EnvID())
			return nil
		},
	})
}

func missingTransferResources(checks []types.ProjectTransferCheck, targetID string) []types.ProjectTransferResource {
	kinds := map[string]types.ProjectTransferResourceKind{
		types.ProjectTransferExternalMissing: types.ProjectTransferResourceVolume,
		types.ProjectTransferNetworkMissing:  types.ProjectTransferResourceNetwork,
	}
	var missing []types.ProjectTransferResource
	for _, check := range checks {
		if kind, ok := kinds[check.Code]; ok && check.Resource != "" {
			missing = append(missing, types.ProjectTransferResource{
				TargetEnvironmentID: targetID,
				Kind:                kind,
				Name:                check.Resource,
			})
		}
	}
	return missing
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "get <project-id|name>",
		Short:        "Get project details",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			allowPrompt := cmdutil.AllowPrompt(cmd)
			resolved, err := ProjectRef.Fetch(cmd.Context(), c, args[0], allowPrompt)
			if err != nil {
				return err
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(resolved)
			}

			tags := make([]string, len(resolved.Tags))
			for i, tag := range resolved.Tags {
				tags[i] = tag.Name
			}
			urls := make([]string, len(resolved.URLs))
			for i, link := range resolved.URLs {
				urls[i] = link.URL
			}
			output.Header("Project Details")
			for _, field := range []struct{ name, value string }{
				{name: "Name", value: resolved.Name},
				{name: "ID", value: resolved.ID},
				{name: "Status", value: resolved.Status},
				{name: "Reason", value: kit.FromPtr(resolved.StatusReason)},
				{name: "Services", value: fmt.Sprintf("%d of %d running", resolved.RunningCount, resolved.ServiceCount)},
				{name: "Tags", value: strings.Join(tags, ", ")},
				{name: "URLs", value: strings.Join(urls, ", ")},
				{name: "Path", value: resolved.Path},
				{name: "Compose File", value: resolved.ComposeFileName},
				{name: "Git Repository", value: resolved.GitRepositoryURL},
				{name: "Git Commit", value: kit.FromPtr(resolved.LastSyncCommit)},
				{name: "Managed", value: kit.Ternary(resolved.IsDiscovered, "External (limited)", "")},
				{name: "Archived", value: kit.Ternary(resolved.IsArchived, "Yes", "")},
				{name: "Created", value: resolved.CreatedAt},
				{name: "Updated", value: resolved.UpdatedAt},
			} {
				if field.value != "" {
					output.KeyValue(field.name, field.value)
				}
			}
			return nil
		},
	}
}

func newUpCmd() *cobra.Command {
	var opts projectDeployFlags
	cmd := &cobra.Command{
		Use:   "up <project-id|name>",
		Short: "Start project services",
		Example: `  arcane-cli projects up demo
  arcane-cli projects up demo --build --remove-orphans`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runProjectStreamAction(cmd, args[0], projectStreamActionConfig{
				endpoint: func(envID, projectID string) string {
					return clitypes.ProjectDeploy(envID, projectID, "up")
				},
				confirm:        opts.confirm,
				body:           opts.ProjectDeployOptions,
				failureMessage: "failed to start project",
				successMessage: "Project %s started",
			})
		},
	}
	opts.addFlags(cmd)
	return cmd
}

func (opts *projectDeployFlags) addFlags(cmd *cobra.Command) {
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.PullPolicy, "pull", "", "", "When to pull images (default: the agent's setting)", "missing", "always", "never")
	cmd.Flags().BoolVar(&opts.Build, "build", false, "Build images before starting containers")
	cmd.Flags().BoolVar(&opts.ForceRecreate, "force-recreate", false, "Recreate containers even if nothing changed")
	cmd.Flags().BoolVar(&opts.RemoveOrphans, "remove-orphans", false, "Remove containers of services that are no longer in the Compose file")
	cmd.Flags().BoolVar(&opts.RecreateVolumes, "recreate-volumes", false, "Recreate volumes whose configuration changed, which deletes their data")
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
}

func (opts *projectDeployFlags) confirm(cmd *cobra.Command, project string) (bool, error) {
	if !opts.RecreateVolumes {
		return true, nil
	}
	return cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
		Label: fmt.Sprintf("Deploy project %s and recreate volumes whose configuration changed? The data in those volumes is deleted.", project),
		Force: opts.force,
	})
}

func newStartCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "start <project-id|name> [services...]",
		Short: "Start existing project containers (all services when none are given)",
		Example: `  arcane-cli projects start demo
  arcane-cli projects start demo web worker`,
		Args:         cobra.MinimumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ProjectRef.Resolve(cmd.Context(), c, args[0], false)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.ProjectAction(c.EnvID(), resolved.ID, "start", args[1:]),
				FailureMessage: "failed to start project",
				Render: func(types.MessageResponse) error {
					if len(args) > 1 {
						output.Success("%s started in project %s", strings.Join(args[1:], ", "), resolved.Name)
						return nil
					}
					output.Success("Project %s started", resolved.Name)
					return nil
				},
			})
		},
	}
}

func newStopCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stop <project-id|name> [services...]",
		Short: "Stop running project containers without removing them (all services when none are given)",
		Example: `  arcane-cli projects stop demo
  arcane-cli projects stop demo web worker`,
		Args:         cobra.MinimumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ProjectRef.Resolve(cmd.Context(), c, args[0], false)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.ProjectAction(c.EnvID(), resolved.ID, "stop", args[1:]),
				FailureMessage: "failed to stop project",
				Render: func(types.MessageResponse) error {
					if len(args) > 1 {
						output.Success("%s stopped in project %s", strings.Join(args[1:], ", "), resolved.Name)
						return nil
					}
					output.Success("Project %s stopped", resolved.Name)
					return nil
				},
			})
		},
	}
}

func newDownCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "down <project-id|name>",
		Short:        "Stop project services",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ProjectRef.Resolve(cmd.Context(), c, args[0], false)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.ProjectAction(c.EnvID(), resolved.ID, "down", nil),
				FailureMessage: "failed to stop project",
				Render: func(types.MessageResponse) error {
					output.Success("%s", fmt.Sprintf("Project %s stopped", resolved.Name))
					return nil
				},
			})
		},
	}
}

func newRestartCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "restart <project-id|name> [services...]",
		Short: "Restart project services (all services when none are given)",
		Example: `  arcane-cli projects restart demo
  arcane-cli projects restart demo web worker`,
		Args:         cobra.MinimumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ProjectRef.Resolve(cmd.Context(), c, args[0], false)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.ProjectAction(c.EnvID(), resolved.ID, "restart", args[1:]),
				FailureMessage: "failed to restart project",
				Render: func(types.MessageResponse) error {
					if len(args) > 1 {
						output.Success("%s restarted in project %s", strings.Join(args[1:], ", "), resolved.Name)
						return nil
					}
					output.Success("Project %s restarted", resolved.Name)
					return nil
				},
			})
		},
	}
}

func newRedeployCmd() *cobra.Command {
	var opts projectDeployFlags
	cmd := &cobra.Command{
		Use:   "redeploy <project-id|name>",
		Short: "Redeploy project (pull images and restart)",
		Example: `  arcane-cli projects redeploy demo
  arcane-cli projects redeploy demo --pull always --force-recreate`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runProjectStreamAction(cmd, args[0], projectStreamActionConfig{
				endpoint: func(envID, projectID string) string {
					return clitypes.ProjectDeploy(envID, projectID, "redeploy")
				},
				confirm:        opts.confirm,
				body:           opts.ProjectDeployOptions,
				failureMessage: "failed to redeploy project",
				successMessage: "Project %s redeployed",
			})
		},
	}
	opts.addFlags(cmd)
	return cmd
}

func newPullCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "pull <project-id|name>",
		Short:        "Pull latest images for project",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runProjectStreamAction(cmd, args[0], projectStreamActionConfig{
				endpoint: func(envID, projectID string) string {
					return clitypes.ProjectDeploy(envID, projectID, "pull")
				},
				failureMessage: "failed to pull images",
				successMessage: "Images pulled for project %s",
			})
		},
	}
}

func runProjectStreamAction(cmd *cobra.Command, identifier string, cfg projectStreamActionConfig) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}

	resolved, _, err := ProjectRef.Resolve(cmd.Context(), c, identifier, false)
	if err != nil {
		return err
	}

	if cfg.confirm != nil {
		if confirmed, confirmErr := cfg.confirm(cmd, resolved.Name); confirmErr != nil || !confirmed {
			return confirmErr
		}
	}

	// Streamed actions can take a long time as they may pull images.
	c.SetTimeout(kit.Ternary(cfg.unbounded, 0, 30*time.Minute))

	resp, err := c.Request(cmd.Context(), http.MethodPost, cfg.endpoint(c.EnvID(), resolved.ID), cfg.body)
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
			_, _ = fmt.Fprintln(kit.Ternary(cfg.unbounded, output.Stdout(), output.Stderr()), frame.Log)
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

func newCreateCmd() *cobra.Command {
	var opts struct {
		createName      string
		createFile      string
		createEnvFile   string
		createDirectory string
		tags            []string
		includes        []string
	}
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a new project from a Docker Compose file",
		Example: `  arcane-cli projects create --name demo --file compose.yaml --env-file .env
  arcane-cli projects create --name demo --file compose.yaml --include ./config --tag web --tag prod=red
  cat compose.yaml | arcane-cli projects create --name demo --file -`,
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			composeBytes, err := cmdutil.ReadInput(cmd, opts.createFile, "compose file")
			if err != nil {
				return err
			}
			var envContent *string
			if opts.createEnvFile != "" {
				envBytes, readErr := cmdutil.ReadInput(cmd, opts.createEnvFile, "env file")
				if readErr != nil {
					return readErr
				}
				envContent = new(string(envBytes))
			}
			tags := make([]string, len(opts.tags))
			colors := make(map[string]types.ProjectTagColor)
			for i, tag := range opts.tags {
				name, color, colored := strings.Cut(tag, "=")
				tags[i] = name
				if colored {
					colors[name] = types.ProjectTagColor(color)
				}
			}
			changes, uploads, err := collectIncludes(cmd, opts.includes)
			if err != nil {
				return err
			}

			// Creating can take a long time as it may pull images
			c.SetTimeout(30 * time.Minute)
			result, err := sendWorkspace(cmd, c, workspaceRequest{
				method: http.MethodPost,
				path:   clitypes.Projects(c.EnvID()),
				project: types.CreateProject{
					Name:           opts.createName,
					ComposeContent: string(composeBytes),
					EnvContent:     envContent,
					Directory:      opts.createDirectory,
					Tags:           tags,
					TagColors:      colors,
				},
				manifest:       types.CreateProjectWorkspaceManifest{FileChanges: changes},
				uploads:        uploads,
				failureMessage: "failed to create project",
			})
			if err != nil {
				return err
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(result)
			}
			var data types.CreateProjectResponse
			if decodeErr := json.Unmarshal(result, &data); decodeErr != nil {
				return fmt.Errorf("failed to parse response: %w", decodeErr)
			}

			output.Success("Project %s created", data.Name)
			output.KeyValue("ID", data.ID)
			output.KeyValue("Status", data.Status)
			output.KeyValue("Path", data.Path)
			output.Info("Start it with `arcane-cli projects up %s`", data.Name)
			return nil
		},
	}
	cmd.Flags().StringVar(&opts.createName, "name", "", "Project name")
	cmd.Flags().StringVarP(&opts.createFile, "file", "f", "", "Docker Compose file (use - for stdin)")
	cmd.Flags().StringVar(&opts.createEnvFile, "env-file", "", "Environment file")
	cmd.Flags().StringVar(&opts.createDirectory, "directory", "", "Container path of the projects directory to create the project in (default: the primary one; \"projects directories\" lists them)")
	cmd.Flags().StringSliceVar(&opts.tags, "tag", nil, "Tag to attach, as name or name=color (repeatable; colors: gray, purple, blue, green, yellow, orange, red, pink)")
	cmd.Flags().StringArrayVar(&opts.includes, "include", nil, "Local file or folder to put next to the Compose file (repeatable)")
	_ = cmd.MarkFlagRequired("name")
	_ = cmd.MarkFlagRequired("file")
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func newUpdateCmd() *cobra.Command {
	var opts struct {
		updateName         string
		updateFile         string
		updateEnvFile      string
		updateOverrideFile string
		expectedHash       string
		removeOverride     bool
	}
	cmd := &cobra.Command{
		Use:   "update <project-id|name>",
		Short: "Change a project's name, Compose files or .env file",
		Example: `  arcane-cli projects update demo --file compose.yaml
  arcane-cli projects update demo --override-file compose.override.yaml --env-file .env`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ProjectRef.Resolve(cmd.Context(), c, args[0], false)
			if err != nil {
				return err
			}

			edit := make(map[string]any)
			if cmd.Flags().Changed("name") {
				edit["name"] = opts.updateName
			}
			if opts.expectedHash != "" {
				edit["expectedComposeHash"] = opts.expectedHash
			}
			if opts.removeOverride {
				edit["removeOverride"] = true
			}
			for _, file := range []struct{ flag, path, label, field string }{
				{
					flag:  "file",
					path:  opts.updateFile,
					label: "compose file",
					field: "composeContent",
				},
				{
					flag:  "override-file",
					path:  opts.updateOverrideFile,
					label: "compose override file",
					field: "overrideContent",
				},
				{
					flag:  "env-file",
					path:  opts.updateEnvFile,
					label: "env file",
					field: "envContent",
				},
			} {
				if !cmd.Flags().Changed(file.flag) {
					continue
				}
				content, readErr := cmdutil.ReadInput(cmd, file.path, file.label)
				if readErr != nil {
					return readErr
				}
				edit[file.field] = string(content)
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.CreateProjectResponse]{
				Method:         http.MethodPatch,
				Path:           clitypes.Project(c.EnvID(), resolved.ID),
				Body:           edit,
				FailureMessage: "failed to update project",
				Render: func(types.CreateProjectResponse) error {
					output.Success("Project %s updated", resolved.Name)
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.updateName, "name", "", "New project name (the project must be stopped)")
	cmd.Flags().StringVarP(&opts.updateFile, "file", "f", "", "Docker Compose file (use - for stdin)")
	cmd.Flags().StringVar(&opts.updateEnvFile, "env-file", "", "Environment file")
	cmd.Flags().StringVar(&opts.updateOverrideFile, "override-file", "", "Docker Compose override file")
	cmd.Flags().BoolVar(&opts.removeOverride, "remove-override", false, "Delete the project's Compose override file")
	cmd.Flags().StringVar(&opts.expectedHash, "expected-hash", "", "Fail if the Compose files changed since this composeHash was read with \"projects compose --json\"")
	cmd.MarkFlagsOneRequired("name", "file", "env-file", "override-file", "remove-override")
	cmd.MarkFlagsMutuallyExclusive("override-file", "remove-override")
	return cmd
}

func newUpdateIncludesCmd() *cobra.Command {
	var opts struct {
		includesFile string
	}
	cmd := &cobra.Command{
		Use:          "update <project-id|name>",
		Aliases:      []string{"update-includes"},
		Short:        "Update an include file in a project workspace",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ProjectRef.Resolve(cmd.Context(), c, args[0], false)
			if err != nil {
				return err
			}

			content, err := cmdutil.ReadInput(cmd, opts.includesFile, "include file")
			if err != nil {
				return err
			}

			current, err := c.GetJSON[types.Workspace](cmd.Context(), clitypes.ProjectWorkspace(c.EnvID(), resolved.ID))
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
			return changeWorkspace(cmd, c, resolved, workspaceChange{
				change: types.WorkspaceFileChange{
					Operation:    operation,
					RelativePath: relativePath,
					UploadIndex:  new(0),
				},
				uploads: []workspaceUpload{{name: relativePath, content: content}},
				done:    fmt.Sprintf("Include file %s updated for project %s", relativePath, resolved.Name),
			})
		},
	}
	cmd.Flags().StringVarP(&opts.includesFile, "file", "f", "", "Include file")
	_ = cmd.MarkFlagRequired("file")
	return cmd
}

func newCountsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "counts",
		Short:        "Get project counts",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ProjectStatusCounts]{
				Method:         http.MethodGet,
				Path:           clitypes.ProjectsCounts(c.EnvID()),
				FailureMessage: "failed to get project counts",
				Render: func(data types.ProjectStatusCounts) error {
					output.Header("Project Counts")
					output.KeyValue("Running", data.RunningProjects)
					output.KeyValue("Stopped", data.StoppedProjects)
					output.KeyValue("Total", data.TotalProjects)
					output.KeyValue("Archived", data.ArchivedProjects)
					output.KeyValue("With Updates", data.UpdatesAvailable)
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeMerged, cmd)
	return cmd
}

func runProjectList(cmd *cobra.Command, opts projectListOptions) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}

	query := url.Values{}
	updatesFilter := kit.Ternary(cmd.Name() == "updates", "has_update", strings.TrimSpace(opts.projectsUpdatesFilter))
	if updatesFilter != "" {
		query.Set("updates", updatesFilter)
	}
	if opts.projectsStatusFilter != "" {
		allowed := []string{
			types.ProjectStatusRunning,
			types.ProjectStatusStopped,
			types.ProjectStatusPartiallyRunning,
			types.ProjectStatusDeploying,
			types.ProjectStatusStopping,
			types.ProjectStatusRestarting,
			types.ProjectStatusUnknown,
		}
		statuses := strings.Split(strings.ToLower(opts.projectsStatusFilter), ",")
		for i, status := range statuses {
			statuses[i] = strings.TrimSpace(status)
			if !slices.Contains(allowed, statuses[i]) {
				return fmt.Errorf("invalid --status %q (allowed: %s)", status, strings.Join(allowed, ", "))
			}
		}
		query.Set("status", strings.Join(statuses, ","))
	}
	if labelFilter := strings.TrimSpace(opts.projectsLabelFilter); labelFilter != "" {
		query.Set("label", labelFilter)
	}
	for key, value := range map[string]string{
		"search": opts.search,
		"sort":   opts.sort,
		"order":  opts.order,
		"tags":   strings.Join(opts.tags, ","),
		"name":   strings.Join(opts.names, ","),
	} {
		if value != "" {
			query.Set(key, value)
		}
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
		Headers:  kit.Ternary(updatesFilter != "", []string{"ID", "NAME", "STATUS", "UPDATES", "IMAGES", "OUTDATED"}, []string{"ID", "NAME", "STATUS", "SERVICES", "RUNNING", "CREATED"}),
		Row: func(proj types.Project) []string {
			displayID := kit.Ternary(proj.IsDiscovered, proj.ID, proj.ID[:min(len(proj.ID), 8)])
			if updatesFilter == "" {
				return []string{
					displayID,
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
				displayID,
				proj.Name,
				proj.Status,
				strings.ReplaceAll(status, "_", " "),
				strconv.Itoa(imageCount),
				strconv.Itoa(updatedCount),
			}
		},
	})
}
