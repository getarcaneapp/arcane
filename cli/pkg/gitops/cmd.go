package gitops

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	listOptions struct {
		cmdutil.SearchFlags
		mode         string
		repo         string
		project      string
		parentSyncID string
		autoSync     string
		limit        int
		start        int
		all          bool
	}
)

var (
	SyncRef = cmdutil.ResourceRef[types.GitOpsSync, types.GitOpsSync]{
		EnvironmentScoped: true,
		Singular:          "gitops sync",
		Plural:            "gitops syncs",
		IDHint:            "the sync ID",
		ListCmd:           "arcane-cli gitops list",
		GetPath:           clitypes.GitOpsSync,
		IdentifierOf:      func(item types.GitOpsSync) string { return item.ID },
		ListPath:          clitypes.GitOpsSyncs,
		Matches: func(item types.GitOpsSync, identifierLower, original string) bool {
			return strings.Contains(strings.ToLower(item.ID), identifierLower) ||
				strings.Contains(strings.ToLower(item.Name), identifierLower) || strings.EqualFold(item.Name, original)
		},
		Exact: func(item types.GitOpsSync, _, original string) bool {
			return strings.EqualFold(item.Name, original) || strings.EqualFold(item.ID, original)
		},
		Label: func(match types.GitOpsSync) string {
			return fmt.Sprintf("%s (%s, %s)", match.Name, match.ID, cmp.Or(kit.FromPtr(match.LastSyncStatus), "-"))
		},
		Promote: func(match types.GitOpsSync) *types.GitOpsSync { return &match },
	}

	syncModes = []string{types.GitOpsSyncModeDeploy, types.GitOpsSyncModeBackup, types.GitOpsSyncModeBidirectional, types.GitOpsSyncModeDiscover}
)

func Command() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "gitops",
		Aliases: []string{"gitops-syncs", "gs"},
		Short:   "Manage GitOps syncs",
	}
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	cmd.AddCommand(newListCmd())
	cmd.AddCommand(newCreateCmd())
	cmd.AddCommand(newGetCmd())
	cmd.AddCommand(newUpdateCmd())
	cmd.AddCommand(newDeleteCmd())
	cmd.AddCommand(newStatusCmd())
	cmd.AddCommand(newSyncCmd())
	cmd.AddCommand(newFilesCmd())
	cmd.AddCommand(newImportCmd())
	cmd.AddCommand(newPreviewCmd())
	cmd.AddCommand(newHistoryCmd())
	cmd.AddCommand(newRevisionCmd())
	cmd.AddCommand(newResolveCmd())
	return cmd
}

func newListCmd() *cobra.Command {
	var opts listOptions
	cmd := &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List GitOps syncs",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE:         opts.run,
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.mode, "mode", "", "", "Only show syncs with this mode", syncModes...)
	cmd.Flags().StringVar(&opts.repo, "repo-id", "", "Only show syncs that use this repository (ID or name)")
	cmd.Flags().StringVar(&opts.project, "project-id", "", "Only show syncs linked to this project ID")
	cmd.Flags().StringVar(&opts.parentSyncID, "parent-sync-id", "", "Only show syncs managed by this discovery sync ID")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.autoSync, "auto-sync", "", "", "Only show syncs with automatic sync on (true) or off (false)", "true", "false")
	opts.Register(cmd, "name, branch or path", "name", "repositoryId", "branch", "composePath", "projectName", "syncInterval", "autoSync", "lastSyncAt")
	cmd.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of syncs to show")
	cmd.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	cmd.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	return cmd
}

func newGetCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "get <sync-id|name>",
		Short:        "Get GitOps sync details",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE:         runGet,
	}
	cmdutil.SetResource(SyncRef, cmd)
	return cmd
}

func (o *listOptions) run(cmd *cobra.Command, _ []string) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}

	repositoryID, err := findRepository(cmd, c, o.repo)
	if err != nil {
		return err
	}
	query := o.Query()
	for name, value := range map[string]string{
		"mode":         o.mode,
		"repositoryId": repositoryID,
		"projectId":    o.project,
		"parentSyncId": o.parentSyncID,
		"autoSync":     o.autoSync,
	} {
		if value != "" {
			query.Set(name, value)
		}
	}

	return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.GitOpsSync]{
		Query:    query,
		Resource: "GitOps syncs",
		Endpoint: clitypes.GitOpsSyncs(c.EnvID()),
		Params:   cmdutil.ListParams{Resource: "gitops-syncs", Limit: o.limit, FallbackDefault: 20, Start: o.start, All: o.all},
		Headers:  []string{"ID", "NAME", "MODE", "REPOSITORY", "BRANCH", "AUTO-SYNC", "LAST STATUS", "LAST SYNC"},
		Row: func(sync types.GitOpsSync) []string {
			return []string{
				sync.ID,
				sync.Name,
				cmp.Or(sync.Mode, types.GitOpsSyncModeDeploy),
				kit.FromPtr(sync.Repository).Name,
				sync.Branch,
				kit.Ternary(sync.AutoSync, "Yes", "No"),
				cmp.Or(kit.FromPtr(sync.LastSyncStatus), "-"),
				output.Time(kit.FromPtr(sync.LastSyncAt)),
			}
		},
	})
}

func runGet(cmd *cobra.Command, args []string) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}

	resolved, err := SyncRef.Fetch(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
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
	if parentID := kit.FromPtr(resolved.ParentSyncID); parentID != "" {
		output.KeyValue("Parent Sync", parentID)
	}
	output.KeyValue("Repository", cmp.Or(kit.FromPtr(resolved.Repository).Name, resolved.RepositoryID))
	output.KeyValue("Branch", resolved.Branch)
	if resolved.Mode == types.GitOpsSyncModeDiscover {
		output.KeyValue("Discover Path", cmp.Or(resolved.DiscoverPath, "/"))
		output.KeyValue("Discover Include", resolved.DiscoverInclude)
		output.KeyValue("Discover Exclude", resolved.DiscoverExclude)
		output.KeyValue("Discover Prune", resolved.DiscoverPrune)
		output.KeyValue("Target Type", cmp.Or(resolved.TargetType, "project"))
	} else {
		output.KeyValue("Compose Path", resolved.ComposePath)
		output.KeyValue("Override Path", resolved.ComposeOverridePath)
		output.KeyValue(kit.Ternary(resolved.TargetType == targetSwarmStack, "Swarm Stack", "Project Name"), resolved.ProjectName)
	}
	if resolved.Mode == types.GitOpsSyncModeBackup || resolved.Mode == types.GitOpsSyncModeBidirectional {
		output.KeyValue("Backup Directory", resolved.BackupDirectory)
		output.KeyValue("Backup Paths", resolved.BackupPaths)
		output.KeyValue("Commit Message", resolved.CommitMessage)
		output.KeyValue("Backup On Save", resolved.BackupOnSave)
		output.KeyValue("Backup State", resolved.BackupState)
		output.KeyValue("Backup Problem", kit.FromPtr(resolved.BackupFailureReason))
	}
	if resolved.Mode != types.GitOpsSyncModeBackup {
		output.KeyValue("Redeploy", resolved.RedeployPolicy)
		output.KeyValue("Whole Directory", resolved.SyncDirectory)
		output.KeyValue("Pull Images", resolved.PullImageAfterSync)
	}
	output.KeyValue("Max Files", kit.Ternary(resolved.MaxSyncFiles > 0, strconv.Itoa(resolved.MaxSyncFiles), "Unlimited"))
	output.KeyValue("Max Total Size", kit.Ternary(resolved.MaxSyncTotalSize > 0, output.Bytes(resolved.MaxSyncTotalSize), "Unlimited"))
	output.KeyValue("Max Binary Size", kit.Ternary(resolved.MaxSyncBinarySize > 0, output.Bytes(resolved.MaxSyncBinarySize), "Unlimited"))
	if script := kit.FromPtr(resolved.PreDeployScriptPath); script != "" {
		output.KeyValue("Pre-deploy Script", script)
		output.KeyValue("Pre-deploy Image", kit.FromPtr(resolved.PreDeployRunnerImage))
		output.KeyValue("Pre-deploy Network", resolved.PreDeployNetworkMode)
		output.KeyValue("Pre-deploy Timeout", fmt.Sprintf("%d sec", resolved.PreDeployTimeoutSec))
		output.KeyValue("Pre-deploy Result", kit.FromPtr(resolved.PreDeployLastRunStatus))
	}
	output.KeyValue("Auto Sync", resolved.AutoSync)
	output.KeyValue("Sync Interval", fmt.Sprintf("%d min", resolved.SyncInterval))
	output.KeyValue("Last Status", kit.FromPtr(resolved.LastSyncStatus))
	output.KeyValue("Last Sync", resolved.LastSyncAt)
	output.KeyValue("Last Error", kit.FromPtr(resolved.LastSyncError))
	output.KeyValue("Last Commit", kit.FromPtr(resolved.LastSyncCommit))
	return nil
}

func newDeleteCmd() *cobra.Command {
	var opts struct {
		force       bool
		removeStack bool
	}
	cmd := &cobra.Command{
		Use:          "delete <sync-id|name>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete a GitOps sync",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := SyncRef.Resolve(cmd.Context(), c, args[0], false)
			if err != nil {
				return err
			}

			if opts.removeStack && resolved.Mode == types.GitOpsSyncModeDiscover {
				return errors.New("a discovery sync has no stack of its own to remove; delete the stacks it discovered separately")
			}

			name := cmp.Or(resolved.Name, resolved.ID)
			prompt := fmt.Sprintf("Delete GitOps sync %s? Its project and files stay, but no longer follow the Git repository.", name)
			switch resolved.Mode {
			case types.GitOpsSyncModeBackup:
				prompt = fmt.Sprintf("Delete GitOps sync %s? Its project is no longer backed up to Git. The files already pushed stay there.", name)
			case types.GitOpsSyncModeDiscover:
				prompt = fmt.Sprintf("Delete GitOps discovery sync %s? Its discovered child syncs and projects stay, detached from automatic discovery.", name)
			}
			path := clitypes.GitOpsSync(c.EnvID(), resolved.ID)
			if opts.removeStack {
				prompt = fmt.Sprintf("Delete GitOps sync %s and the swarm stack %s it deployed, with all of the stack's services?", name, resolved.ProjectName)
				path += "?removeStack=true"
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         prompt,
				Path:           path,
				Body:           nil,
				FailureMessage: "failed to delete gitops sync",
				SuccessMessage: fmt.Sprintf("GitOps sync %s deleted", resolved.Name),
			})
		},
	}
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	cmd.Flags().BoolVar(&opts.removeStack, "remove-stack", false, "Also delete the swarm stack the sync deployed")
	cmdutil.SetResource(SyncRef, cmd)
	return cmd
}

func newStatusCmd() *cobra.Command {
	var checkDrift bool
	cmd := &cobra.Command{
		Use:          "status <sync-id|name>",
		Short:        "Show the last result and next run of a GitOps sync",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := SyncRef.Resolve(cmd.Context(), c, args[0], false)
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
					output.KeyValue("Next Sync", data.NextSyncAt)
					output.KeyValue("Last Sync", data.LastSyncAt)
					output.KeyValue("Last Status", kit.FromPtr(data.LastSyncStatus))
					output.KeyValue("Last Error", kit.FromPtr(data.LastSyncError))
					output.KeyValue("Last Commit", kit.FromPtr(data.LastSyncCommit))
					output.KeyValue("Backup State", strings.ReplaceAll(data.BackupState, "_", " "))
					output.KeyValue("Backup Problem", kit.FromPtr(data.BackupFailureReason))
					output.KeyValue("Last Backup", data.LastBackupAt)
					if drift := data.Drift; drift != nil {
						output.KeyValue("Drift", strings.ReplaceAll(drift.Status, "_", " "))
						output.KeyValue("Last Checked", drift.CheckedAt)
						for _, change := range drift.Configuration {
							output.KeyValue("Configuration", change)
						}
						for _, change := range drift.Runtime {
							output.KeyValue("Runtime", change)
						}
					} else if data.Mode != types.GitOpsSyncModeBackup && data.Mode != types.GitOpsSyncModeDiscover {
						output.KeyValue("Drift", "unknown")
					}
					return nil
				},
			})
		},
	}
	cmd.Flags().BoolVar(&checkDrift, "check-drift", false, "Check local files and runtime before showing status")
	cmdutil.SetResource(SyncRef, cmd)
	return cmd
}

func newSyncCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "sync <sync-id|name>",
		Short:        "Run a GitOps sync now",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := SyncRef.Resolve(cmd.Context(), c, args[0], false)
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
						output.Success("GitOps sync %s ran: %s", resolved.Name, data.Message)
						return nil
					}
					return fmt.Errorf("sync failed: %s %s", data.Message, kit.FromPtr(data.Error))
				},
			})
		},
	}
	cmdutil.SetResource(SyncRef, cmd)
	return cmd
}

func newFilesCmd() *cobra.Command {
	var opts struct {
		path string
	}
	cmd := &cobra.Command{
		Use:          "files <sync-id|name>",
		Short:        "List files from GitOps sync repository",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := SyncRef.Resolve(cmd.Context(), c, args[0], false)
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
					return cmdutil.PrintTable(cmd, headers, flattenFileTree(data.Files, 0), cmdutil.TableSummary{Resource: "files"})
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.path, "path", "", "Path within the repository to browse")
	cmdutil.SetResource(SyncRef, cmd)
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
