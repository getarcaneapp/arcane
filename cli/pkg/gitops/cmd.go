package gitops

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/cli/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

type (
	listOptions struct {
		mode  string
		limit int
		start int
		all   bool
	}

	createOptions struct {
		name            string
		mode            string
		repoID          string
		branch          string
		composePath     string
		projectName     string
		project         string
		backupDirectory string
		commitMessage   string
		backupPaths     []string
		backupOnSave    bool
		autoSync        bool
		interval        int
	}

	updateOptions struct {
		name          string
		repoID        string
		branch        string
		composePath   string
		projectName   string
		commitMessage string
		backupPaths   []string
		backupOnSave  bool
		autoSync      bool
		interval      int
	}
)

var (
	gitopsSyncRef = cmdutil.ResourceRef[types.GitOpsSync, types.GitOpsSync]{
		EnvironmentScoped: true,
		Singular:          "gitops sync",
		Plural:            "gitops syncs",
		IDHint:            "the sync ID",
		ListCmd:           "arcane gitops list",
		GetPath:           clitypes.GitOpsSync,
		IdentifierOf:      func(item types.GitOpsSync) string { return item.ID },
		ListPath:          clitypes.GitOpsSyncs,
		Matches: func(item types.GitOpsSync, identifierLower, original string) bool {
			return strings.Contains(strings.ToLower(item.ID), identifierLower) ||
				strings.Contains(strings.ToLower(item.Name), identifierLower) || strings.EqualFold(item.Name, original)
		},
		Label: func(match types.GitOpsSync) string {
			return fmt.Sprintf("%s (%s, %s)", match.Name, match.ID, cmp.Or(kit.FromPtr(match.LastSyncStatus), "-"))
		},
		Promote: func(match types.GitOpsSync) *types.GitOpsSync { return &match },
	}

	syncModes = []string{types.GitOpsSyncModeDeploy, types.GitOpsSyncModeBackup, types.GitOpsSyncModeBidirectional}
)

func Command() *cli.Command {
	cmd := &cli.Command{
		Name:     "gitops",
		Aliases:  []string{"gitops-syncs", "gs"},
		Synopsis: "Manage GitOps syncs",
		Commands: cli.Commands{
			newListCmd(),
			newCreateCmd(),
			newGetCmd(),
			newUpdateCmd(),
			newDeleteCmd(),
			newStatusCmd(),
			newSyncCmd(),
			newFilesCmd(),
			newImportCmd(),
			newPreviewCmd(),
			newHistoryCmd(),
			newResolveCmd(),
		},
	}
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newListCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List GitOps syncs",
		Flags: cli.Flags{
			cmdutil.Enum(cli.Flag[string]{Name: "mode", Usage: "Only show syncs with this mode"}, syncModes...),
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of syncs to show"},
			cli.Flag[int]{Name: "start", Usage: cmdutil.StartFlagUsage},
			cli.Flag[bool]{Name: "all", Short: "a", Usage: cmdutil.AllFlagUsage},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			return (&listOptions{
				mode:  cmd.Flag[string]("mode"),
				limit: cmd.Flag[int]("limit"),
				start: cmd.Flag[int]("start"),
				all:   cmd.Flag[bool]("all"),
			}).run(cmd)
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newCreateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "create",
		Synopsis: "Create a new GitOps sync",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "name", Usage: "Name of the sync configuration", Required: true},
			cmdutil.Enum(cli.Flag[string]{Name: "mode", Default: types.GitOpsSyncModeDeploy, Usage: "Sync direction: pull from Git, push to Git, or both"}, syncModes...),
			cli.Flag[string]{Name: "repo-id", Usage: "Repository ID", Required: true},
			cli.Flag[string]{Name: "branch", Usage: "Branch to sync from", Required: true},
			cli.Flag[string]{Name: "compose-path", Usage: "Path to docker-compose file (required for deploy mode)"},
			cli.Flag[bool]{Name: "auto-sync", Usage: "Enable automatic sync"},
			cli.Flag[int]{Name: "interval", Usage: "Sync interval in minutes"},
			cli.Flag[string]{Name: "project-name", Usage: "Project name for the sync"},
			cli.Flag[string]{Name: "project", Usage: "Existing project ID or name to link (required for backup mode; bidirectional mode creates a new project when omitted)"},
			cli.Flag[string]{Name: "backup-directory", Usage: "Repository directory that project files are pushed to (backup and bidirectional modes)"},
			cli.Flag[[]string]{Name: "backup-path", Usage: "Extra project path to push besides the compose files (repeatable; backup and bidirectional modes)"},
			cli.Flag[string]{Name: "commit-message", Usage: "Commit subject Arcane pushes, with {project} and {user} placeholders; empty uses the default (backup and bidirectional modes)"},
			cli.Flag[bool]{Name: "backup-on-save", Default: true, Usage: "Push to Git whenever project files are saved in Arcane (backup and bidirectional modes)"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			return (&createOptions{
				name:            cmd.Flag[string]("name"),
				mode:            cmd.Flag[string]("mode"),
				repoID:          cmd.Flag[string]("repo-id"),
				branch:          cmd.Flag[string]("branch"),
				composePath:     cmd.Flag[string]("compose-path"),
				projectName:     cmd.Flag[string]("project-name"),
				project:         cmd.Flag[string]("project"),
				backupDirectory: cmd.Flag[string]("backup-directory"),
				commitMessage:   cmd.Flag[string]("commit-message"),
				backupPaths:     cmd.Flag[[]string]("backup-path"),
				backupOnSave:    cmd.Flag[bool]("backup-on-save"),
				autoSync:        cmd.Flag[bool]("auto-sync"),
				interval:        cmd.Flag[int]("interval"),
			}).run(cmd)
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func newGetCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "get",
		Synopsis: "Get GitOps sync details",
		Usage:    "<sync-id|name>",
		Before:   cmdutil.ExactArgs(1),
		Run:      runGet,
	}
	cmdutil.SetResource(gitopsSyncRef, cmd)
	return cmd
}

func newUpdateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "update",
		Synopsis: "Update a GitOps sync",
		Usage:    "<sync-id|name>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "name", Usage: "Name of the sync configuration"},
			cli.Flag[string]{Name: "repo-id", Usage: "Repository ID"},
			cli.Flag[string]{Name: "branch", Usage: "Branch to sync from"},
			cli.Flag[string]{Name: "compose-path", Usage: "Path to docker-compose file"},
			cli.Flag[string]{Name: "project-name", Usage: "Project name for the sync"},
			cli.Flag[bool]{Name: "auto-sync", Usage: "Enable automatic sync"},
			cli.Flag[int]{Name: "interval", Usage: "Sync interval in minutes"},
			cli.Flag[[]string]{Name: "backup-path", Usage: "Extra project path to push besides the compose files; replaces the current list (repeatable; backup and bidirectional modes)"},
			cli.Flag[string]{Name: "commit-message", Usage: "Commit subject Arcane pushes, with {project} and {user} placeholders; empty uses the default (backup and bidirectional modes)"},
			cli.Flag[bool]{Name: "backup-on-save", Usage: "Push to Git whenever project files are saved in Arcane (backup and bidirectional modes)"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			return (&updateOptions{
				name:          cmd.Flag[string]("name"),
				repoID:        cmd.Flag[string]("repo-id"),
				branch:        cmd.Flag[string]("branch"),
				composePath:   cmd.Flag[string]("compose-path"),
				projectName:   cmd.Flag[string]("project-name"),
				commitMessage: cmd.Flag[string]("commit-message"),
				backupPaths:   cmd.Flag[[]string]("backup-path"),
				backupOnSave:  cmd.Flag[bool]("backup-on-save"),
				autoSync:      cmd.Flag[bool]("auto-sync"),
				interval:      cmd.Flag[int]("interval"),
			}).run(cmd)
		},
	}
	cmdutil.SetResource(gitopsSyncRef, cmd)
	return cmd
}

func (o *listOptions) run(cmd *cli.Context) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}

	return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.GitOpsSync]{
		Query:    kit.Ternary(o.mode != "", url.Values{"mode": []string{o.mode}}, nil),
		Resource: "gitops syncs",
		Endpoint: clitypes.GitOpsSyncs(c.EnvID()),
		Params:   cmdutil.ListParams{Resource: "gitops-syncs", Limit: o.limit, FallbackDefault: 20, Start: o.start, All: o.all},
		Headers:  []string{"ID", "NAME", "MODE", "BRANCH", "AUTO-SYNC", "LAST STATUS", "LAST SYNC"},
		Row: func(sync types.GitOpsSync) []string {
			return []string{
				sync.ID,
				sync.Name,
				cmp.Or(sync.Mode, types.GitOpsSyncModeDeploy),
				sync.Branch,
				strconv.FormatBool(sync.AutoSync),
				cmp.Or(kit.FromPtr(sync.LastSyncStatus), "-"),
				kit.Ternary(sync.LastSyncAt != nil, kit.FromPtr(sync.LastSyncAt).Format("2006-01-02 15:04:05"), "-"),
			}
		},
	})
}

func (o *createOptions) run(cmd *cli.Context) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}

	req := map[string]any{
		"name":         o.name,
		"mode":         o.mode,
		"repositoryId": o.repoID,
		"branch":       o.branch,
		"autoSync":     o.autoSync,
	}
	if o.project != "" {
		resolved, _, resolveErr := projects.ProjectRef.Resolve(cmd.Ctx, c, o.project, cmdutil.AllowPrompt(cmd))
		if resolveErr != nil {
			return resolveErr
		}
		req["projectId"] = resolved.ID
	}
	for _, field := range []struct {
		value any
		flag  string
		key   string
	}{
		{flag: "compose-path", key: "composePath", value: o.composePath},
		{flag: "project-name", key: "projectName", value: o.projectName},
		{flag: "interval", key: "syncInterval", value: o.interval},
		{flag: "backup-directory", key: "backupDirectory", value: o.backupDirectory},
		{flag: "commit-message", key: "commitMessage", value: o.commitMessage},
		{flag: "backup-path", key: "backupPaths", value: o.backupPaths},
		{flag: "backup-on-save", key: "backupOnSave", value: o.backupOnSave},
	} {
		if cmd.Flags.IsSet(field.flag) {
			req[field.key] = field.value
		}
	}

	return cmdutil.Run(cmd, c, cmdutil.Spec[types.GitOpsSync]{
		Method:         http.MethodPost,
		Path:           clitypes.GitOpsSyncs(c.EnvID()),
		Body:           req,
		FailureMessage: "failed to create gitops sync",
		Render: func(data types.GitOpsSync) error {
			output.Success("GitOps sync %s created successfully (ID: %s)", data.Name, data.ID)
			return nil
		},
	})
}

func runGet(cmd *cli.Context) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}

	resolved, err := gitopsSyncRef.Fetch(cmd.Ctx, c, cmd.Args[0], cmdutil.AllowPrompt(cmd))
	if err != nil {
		return err
	}

	if cmdutil.JSONOutputEnabled(cmd) {
		return cmdutil.PrintJSON(resolved)
	}

	output.Header("GitOps Sync Details")
	output.KeyValue("ID", resolved.ID)
	output.KeyValue("Name", resolved.Name)
	output.KeyValue("Mode", cmp.Or(resolved.Mode, types.GitOpsSyncModeDeploy))
	output.KeyValue("Branch", resolved.Branch)
	output.KeyValue("Compose Path", resolved.ComposePath)
	output.KeyValue("Project Name", resolved.ProjectName)
	if resolved.Mode == types.GitOpsSyncModeBackup || resolved.Mode == types.GitOpsSyncModeBidirectional {
		output.KeyValue("Backup Directory", resolved.BackupDirectory)
		output.KeyValue("Backup Paths", cmp.Or(strings.Join(resolved.BackupPaths, ", "), "-"))
		output.KeyValue("Commit Message", cmp.Or(resolved.CommitMessage, "-"))
		output.KeyValue("Backup On Save", resolved.BackupOnSave)
		output.KeyValue("Backup State", cmp.Or(resolved.BackupState, "-"))
	}
	output.KeyValue("Auto Sync", resolved.AutoSync)
	output.KeyValue("Sync Interval", fmt.Sprintf("%d min", resolved.SyncInterval))
	if resolved.LastSyncStatus != nil {
		output.KeyValue("Last Status", *resolved.LastSyncStatus)
	}
	if resolved.LastSyncAt != nil {
		output.KeyValue("Last Sync", resolved.LastSyncAt.Format("2006-01-02 15:04:05"))
	}
	if resolved.LastSyncCommit != nil {
		output.KeyValue("Last Commit", *resolved.LastSyncCommit)
	}
	return nil
}

func (o *updateOptions) run(cmd *cli.Context) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}

	resolved, _, err := gitopsSyncRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
	if err != nil {
		return err
	}

	req := map[string]any{}
	for _, field := range []struct {
		value any
		flag  string
		key   string
	}{
		{flag: "name", key: "name", value: o.name},
		{flag: "repo-id", key: "repositoryId", value: o.repoID},
		{flag: "branch", key: "branch", value: o.branch},
		{flag: "compose-path", key: "composePath", value: o.composePath},
		{flag: "project-name", key: "projectName", value: o.projectName},
		{flag: "auto-sync", key: "autoSync", value: o.autoSync},
		{flag: "commit-message", key: "commitMessage", value: o.commitMessage},
		{flag: "interval", key: "syncInterval", value: o.interval},
		{flag: "backup-path", key: "backupPaths", value: o.backupPaths},
		{flag: "backup-on-save", key: "backupOnSave", value: o.backupOnSave},
	} {
		if cmd.Flags.IsSet(field.flag) {
			req[field.key] = field.value
		}
	}

	return cmdutil.Run(cmd, c, cmdutil.Spec[types.GitOpsSync]{
		Method:         http.MethodPatch,
		Path:           clitypes.GitOpsSync(c.EnvID(), resolved.ID),
		Body:           req,
		FailureMessage: "failed to update gitops sync",
		Render: func(types.GitOpsSync) error {
			output.Success("GitOps sync %s updated successfully", resolved.Name)
			return nil
		},
	})
}

func newDeleteCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "delete",
		Aliases:  []string{"rm", "remove"},
		Synopsis: "Delete a GitOps sync",
		Usage:    "<sync-id|name>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Force delete without confirmation"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				force bool
			}{
				force: cmd.Flag[bool]("force"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := gitopsSyncRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}

			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Are you sure you want to delete gitops sync %s?", cmp.Or(resolved.Name, resolved.ID)),
				Path:           clitypes.GitOpsSync(c.EnvID(), resolved.ID),
				Body:           nil,
				FailureMessage: "failed to delete gitops sync",
				SuccessMessage: fmt.Sprintf("GitOps sync %s deleted successfully", resolved.Name),
			})
		},
	}
	cmdutil.SetResource(gitopsSyncRef, cmd)
	return cmd
}

func newStatusCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "status",
		Synopsis: "Get GitOps sync status",
		Usage:    "<sync-id|name>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "check-drift", Usage: "Check local files and runtime before showing status"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			checkDrift := cmd.Flag[bool]("check-drift")

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := gitopsSyncRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}

			path := clitypes.GitOpsSyncStatus(c.EnvID(), resolved.ID)
			if checkDrift {
				path += "?checkDrift=true"
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.GitOpsSyncStatus]{
				Method:         http.MethodGet,
				Path:           path,
				FailureMessage: "failed to get gitops sync status",
				Render: func(data types.GitOpsSyncStatus) error {
					output.Header("GitOps Sync Status")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Auto Sync", data.AutoSync)
					if data.NextSyncAt != nil {
						output.KeyValue("Next Sync", data.NextSyncAt.Format("2006-01-02 15:04:05"))
					}
					if data.LastSyncAt != nil {
						output.KeyValue("Last Sync", data.LastSyncAt.Format("2006-01-02 15:04:05"))
					}
					if data.LastSyncStatus != nil {
						output.KeyValue("Last Status", *data.LastSyncStatus)
					}
					if data.LastSyncError != nil {
						output.KeyValue("Last Error", *data.LastSyncError)
					}
					if data.LastSyncCommit != nil {
						output.KeyValue("Last Commit", *data.LastSyncCommit)
					}
					if drift := data.Drift; drift != nil {
						output.KeyValue("Drift", drift.Status)
						output.KeyValue("Last Checked", drift.CheckedAt.Format("2006-01-02 15:04:05"))
						for _, change := range drift.Configuration {
							output.KeyValue("Configuration", change)
						}
						for _, change := range drift.Runtime {
							output.KeyValue("Runtime", change)
						}
					} else if data.Mode != types.GitOpsSyncModeBackup {
						output.KeyValue("Drift", "unknown")
					}
					return nil
				},
			})
		},
	}
	cmdutil.SetResource(gitopsSyncRef, cmd)
	return cmd
}

func newSyncCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "sync",
		Synopsis: "Trigger a GitOps sync",
		Usage:    "<sync-id|name>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := gitopsSyncRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.GitOpsSyncResult]{
				Method:         http.MethodPost,
				Path:           clitypes.GitOpsSyncAction(c.EnvID(), resolved.ID, "sync"),
				Body:           nil,
				FailureMessage: "failed to trigger gitops sync",
				Render: func(data types.GitOpsSyncResult) error {
					if data.Success {
						output.Success("Sync triggered successfully: %s", data.Message)
						return nil
					}
					return fmt.Errorf("sync failed: %s %s", data.Message, kit.FromPtr(data.Error))
				},
			})
		},
	}
	cmdutil.SetResource(gitopsSyncRef, cmd)
	return cmd
}

func newFilesCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "files",
		Synopsis: "List files from GitOps sync repository",
		Usage:    "<sync-id|name>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "path", Usage: "Path within the repository to browse"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				path string
			}{
				path: cmd.Flag[string]("path"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := gitopsSyncRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}

			filesPath := clitypes.GitOpsSyncFiles(c.EnvID(), resolved.ID)
			if opts.path != "" {
				filesPath = cmdutil.AppendQuery(filesPath, url.Values{"path": []string{opts.path}})
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.GitOpsBrowseResponse]{
				Method:         http.MethodGet,
				Path:           filesPath,
				FailureMessage: "failed to get gitops sync files",
				Render: func(data types.GitOpsBrowseResponse) error {
					headers := []string{"NAME", "TYPE", "PATH", "SIZE"}
					return output.Table(headers, flattenFileTree(data.Files, 0))
				},
			})
		},
	}
	cmdutil.SetResource(gitopsSyncRef, cmd)
	return cmd
}

func newImportCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "import",
		Synopsis: "Import a GitOps sync configuration",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "name", Usage: "Name of the sync configuration", Required: true},
			cli.Flag[string]{Name: "repo-url", Usage: "Git repository URL", Required: true},
			cli.Flag[string]{Name: "branch", Usage: "Branch to sync from", Required: true},
			cli.Flag[string]{Name: "compose-path", Usage: "Path to docker-compose file", Required: true},
			cli.Flag[bool]{Name: "auto-sync", Usage: "Enable automatic sync"},
			cli.Flag[int]{Name: "interval", Default: 5, Usage: "Sync interval in minutes"},
			cli.Flag[string]{Name: "project-name", Usage: "Project name for the sync"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				name        string
				repoURL     string
				branch      string
				composePath string
				projectName string
				interval    int
				autoSync    bool
			}{
				name:        cmd.Flag[string]("name"),
				repoURL:     cmd.Flag[string]("repo-url"),
				branch:      cmd.Flag[string]("branch"),
				composePath: cmd.Flag[string]("compose-path"),
				autoSync:    cmd.Flag[bool]("auto-sync"),
				interval:    cmd.Flag[int]("interval"),
				projectName: cmd.Flag[string]("project-name"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			req := types.ImportGitOpsSyncRequest{
				SyncName:          opts.name,
				GitRepo:           opts.repoURL,
				Branch:            opts.branch,
				DockerComposePath: opts.composePath,
				AutoSync:          opts.autoSync,
				SyncInterval:      opts.interval,
				ProjectName:       opts.projectName,
			}

			// The endpoint accepts a batch, so a single sync still has to be wrapped
			// in an array.
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ImportGitOpsSyncResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.GitOpsSyncsImport(c.EnvID()),
				Body:           []types.ImportGitOpsSyncRequest{req},
				FailureMessage: "failed to import gitops sync",
				Render: func(data types.ImportGitOpsSyncResponse) error {
					output.Success("Import completed: %d succeeded, %d failed", data.SuccessCount, data.FailedCount)
					if len(data.Errors) > 0 {
						output.Warning("Errors:")
						for _, e := range data.Errors {
							_, _ = fmt.Fprintf(output.Stdout(), "  - %s\n", e)
						}
					}
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func flattenFileTree(nodes []types.FileTreeNode, depth int) [][]string {
	var rows [][]string
	for _, node := range nodes {
		rows = append(rows, []string{
			strings.Repeat("  ", depth) + node.Name,
			string(node.Type),
			node.Path,
			kit.Ternary(node.Type == types.FileTreeNodeTypeFile, output.Bytes(node.Size), "-"),
		})
		if len(node.Children) > 0 {
			rows = append(rows, flattenFileTree(node.Children, depth+1)...)
		}
	}
	return rows
}
