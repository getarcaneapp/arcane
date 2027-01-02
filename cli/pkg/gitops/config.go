package gitops

import (
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"time"
	"uuid"

	"github.com/docker/go-units"
	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/cli/v3/pkg/projects"
	"getarcane.dev/cli/v3/pkg/repos"
	"getarcane.dev/types/v3"
)

type (
	syncFlags struct {
		name             string
		repo             string
		branch           string
		composePath      string
		overridePath     string
		envFile          string
		targetType       string
		projectName      string
		commitMessage    string
		discoverPath     string
		redeployPolicy   string
		maxTotalSize     string
		maxBinarySize    string
		preDeployScript  string
		preDeployImage   string
		preDeployEnvFile string
		preDeployNetwork string
		preDeployMounts  []string
		backupPaths      []string
		discoverInclude  []string
		discoverExclude  []string
		preDeployTimeout time.Duration
		interval         int
		maxFiles         int
		backupOnSave     bool
		autoSync         bool
		syncDirectory    bool
		pullImages       bool
		discoverPrune    bool
	}

	flagField struct {
		value any
		flag  string
		key   string
	}
)

const targetSwarmStack = "swarm_stack"

func findRepository(cmd *cobra.Command, c *client.Client, identifier string) (string, error) {
	if _, err := uuid.Parse(identifier); err == nil || identifier == "" {
		return identifier, nil
	}
	repository, _, err := repos.RepoRef.Resolve(cmd.Context(), c, identifier, cmdutil.AllowPrompt(cmd))
	if err != nil {
		return "", err
	}
	return repository.ID, nil
}

func (o *syncFlags) registerDeploy(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.StringVar(&o.branch, "branch", "", "Branch to sync")
	flags.StringVar(&o.composePath, "compose-path", "", "Path of the Compose file in the repository")
	flags.StringVar(&o.projectName, "project-name", "", "Name of the project or swarm stack to deploy (default: the sync's name)")
	flags.BoolVar(&o.autoSync, "auto-sync", false, "Sync on a schedule")
	flags.BoolVar(&o.syncDirectory, "sync-directory", false, "Copy the Compose file's whole directory instead of only the Compose and .env files")
	flags.BoolVar(&o.pullImages, "pull-images", false, "Pull the project's images after a sync that changed files, when no redeploy follows")
	cmdutil.EnumVarP(cmd, flags, &o.redeployPolicy, "redeploy", "", "", "When to redeploy after a sync: only if running, always, or never",
		types.GitOpsRedeployPolicyRunning, types.GitOpsRedeployPolicyAlways, types.GitOpsRedeployPolicyNever)
	flags.IntVar(&o.maxFiles, "max-files", 0, "Most files to copy (0 for no limit)")
	flags.StringVar(&o.maxTotalSize, "max-total-size", "", "Most data to copy, such as 50m (0 for no limit)")
	flags.StringVar(&o.maxBinarySize, "max-binary-size", "", "Largest binary file to copy, such as 10m (0 for no limit)")
	flags.StringVar(&o.preDeployScript, "predeploy-script", "", "Script to run in a throwaway container before each deploy, relative to the project (needs --sync-directory)")
	flags.StringVar(&o.preDeployImage, "predeploy-image", "", "Image that runs the pre-deploy script")
	flags.StringVar(&o.preDeployEnvFile, "predeploy-env-file", "", "Local file with KEY=VALUE lines for the pre-deploy script (- for stdin)")
	flags.StringArrayVar(&o.preDeployMounts, "predeploy-mount", nil, "Bind mount for the pre-deploy script (SOURCE:TARGET[:ro|:rw], repeatable)")
	flags.DurationVar(&o.preDeployTimeout, "predeploy-timeout", time.Minute, "Time the pre-deploy script may take")
	flags.StringVar(&o.preDeployNetwork, "predeploy-network", "", "Network of the pre-deploy script: none, bridge, host or a network name (default none)")
}

func (o *syncFlags) register(cmd *cobra.Command) {
	o.registerDeploy(cmd)
	flags := cmd.Flags()
	flags.StringVar(&o.name, "name", "", "Name of the sync")
	flags.StringVar(&o.repo, "repo-id", "", "Repository ID or name")
	flags.IntVar(&o.interval, "interval", 0, "Minutes between automatic syncs")
	flags.StringVar(&o.overridePath, "override-path", "", "Path of a Compose override file in the repository (default: the one beside the Compose file)")
	flags.StringVar(&o.envFile, "env-file", "", "Local file with KEY=VALUE lines that override the repository's .env on every deploy (- for stdin, empty to clear)")
	cmdutil.EnumVarP(cmd, flags, &o.targetType, "target-type", "", "", "What to deploy", "project", targetSwarmStack)
	flags.StringArrayVar(&o.backupPaths, "backup-path", nil, "Extra project path to push besides the Compose files; replaces the current list (repeatable; backup and bidirectional modes)")
	flags.StringVar(&o.commitMessage, "commit-message", "", "Commit subject Arcane pushes, with {project} and {user} placeholders; empty uses the default (backup and bidirectional modes)")
	flags.BoolVar(&o.backupOnSave, "backup-on-save", true, "Push to Git whenever project files are saved in Arcane (backup and bidirectional modes)")
	flags.StringVar(&o.discoverPath, "discover-path", "", "Repository directory to scan for Compose files; empty scans the repository root (discover mode)")
	flags.StringArrayVar(&o.discoverInclude, "discover-include", nil, "Relative path or glob pattern to include during discovery; replaces the current list (repeatable; discover mode)")
	flags.StringArrayVar(&o.discoverExclude, "discover-exclude", nil, "Relative path or glob pattern to exclude during discovery; replaces the current list (repeatable; discover mode)")
	flags.BoolVar(&o.discoverPrune, "discover-prune", false, "Destroy managed projects or swarm stacks when their Compose file is removed from the repository (discover mode)")
}

func changedFields(cmd *cobra.Command, fields []flagField) map[string]any {
	changed := make(map[string]any, len(fields))
	for _, field := range fields {
		if cmd.Flags().Changed(field.flag) {
			changed[field.key] = field.value
		}
	}
	return changed
}

func (o *syncFlags) deployFields(cmd *cobra.Command) (map[string]any, error) {
	totalSize, err := units.RAMInBytes(cmp.Or(o.maxTotalSize, "0"))
	if err != nil {
		return nil, fmt.Errorf("invalid --max-total-size: %w", err)
	}
	binarySize, err := units.RAMInBytes(cmp.Or(o.maxBinarySize, "0"))
	if err != nil {
		return nil, fmt.Errorf("invalid --max-binary-size: %w", err)
	}
	preDeployEnv, err := readOptionalFile(cmd, o.preDeployEnvFile, "pre-deploy environment file")
	if err != nil {
		return nil, err
	}
	return changedFields(cmd, []flagField{
		{flag: "branch", key: "branch", value: o.branch},
		{flag: "project-name", key: "projectName", value: o.projectName},
		{flag: "auto-sync", key: "autoSync", value: o.autoSync},
		{flag: "interval", key: "syncInterval", value: o.interval},
		{flag: "sync-directory", key: "syncDirectory", value: o.syncDirectory},
		{flag: "pull-images", key: "pullImageAfterSync", value: o.pullImages},
		{flag: "redeploy", key: "redeployPolicy", value: o.redeployPolicy},
		{flag: "max-files", key: "maxSyncFiles", value: o.maxFiles},
		{flag: "max-total-size", key: "maxSyncTotalSize", value: totalSize},
		{flag: "max-binary-size", key: "maxSyncBinarySize", value: binarySize},
		{flag: "predeploy-script", key: "preDeployScriptPath", value: o.preDeployScript},
		{flag: "predeploy-image", key: "preDeployRunnerImage", value: o.preDeployImage},
		{flag: "predeploy-env-file", key: "preDeployEnv", value: preDeployEnv},
		{flag: "predeploy-mount", key: "preDeployExtraMounts", value: strings.Join(o.preDeployMounts, "\n")},
		{flag: "predeploy-timeout", key: "preDeployTimeoutSec", value: int(o.preDeployTimeout.Seconds())},
		{flag: "predeploy-network", key: "preDeployNetworkMode", value: o.preDeployNetwork},
	}), nil
}

func (o *syncFlags) fields(cmd *cobra.Command, c *client.Client) (map[string]any, error) {
	fields, err := o.deployFields(cmd)
	if err != nil {
		return nil, err
	}
	envContent, err := readOptionalFile(cmd, o.envFile, "environment file")
	if err != nil {
		return nil, err
	}
	repositoryID, err := findRepository(cmd, c, o.repo)
	if err != nil {
		return nil, err
	}
	maps.Copy(fields, changedFields(cmd, []flagField{
		{flag: "name", key: "name", value: o.name},
		{flag: "repo-id", key: "repositoryId", value: repositoryID},
		{flag: "compose-path", key: "composePath", value: o.composePath},
		{flag: "override-path", key: "composeOverridePath", value: o.overridePath},
		{flag: "env-file", key: "envContent", value: envContent},
		{flag: "target-type", key: "targetType", value: o.targetType},
		{flag: "commit-message", key: "commitMessage", value: o.commitMessage},
		{flag: "backup-path", key: "backupPaths", value: o.backupPaths},
		{flag: "backup-on-save", key: "backupOnSave", value: o.backupOnSave},
		{flag: "discover-path", key: "discoverPath", value: o.discoverPath},
		{flag: "discover-include", key: "discoverInclude", value: o.discoverInclude},
		{flag: "discover-exclude", key: "discoverExclude", value: o.discoverExclude},
		{flag: "discover-prune", key: "discoverPrune", value: o.discoverPrune},
	}))
	return fields, nil
}

func readOptionalFile(cmd *cobra.Command, path, label string) (string, error) {
	if path == "" {
		return "", nil
	}
	data, err := cmdutil.ReadInput(cmd, path, label)
	return string(data), err
}

func newCreateCmd() *cobra.Command {
	var opts struct {
		mode            string
		project         string
		backupDirectory string
		syncFlags
	}
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a new GitOps sync",
		Example: "  arcane-cli gitops create --name shop --repo-id shop --branch main --compose-path compose.yaml --auto-sync --interval 5\n" +
			"  arcane-cli gitops create --name shop --repo-id shop --branch main --compose-path deploy/compose.yaml --sync-directory --predeploy-script migrate.sh\n" +
			"  arcane-cli gitops create --name shop-backup --mode backup --repo-id backups --branch main --project shop --backup-directory shop\n" +
			"  arcane-cli gitops create --name homelab --mode discover --repo-id homelab --branch main --discover-exclude wgdashboard --sync-directory --auto-sync --interval 1",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			req, err := opts.fields(cmd, c)
			if err != nil {
				return err
			}
			req["mode"], req["autoSync"] = opts.mode, opts.autoSync
			if opts.backupDirectory != "" {
				req["backupDirectory"] = opts.backupDirectory
			}
			if opts.project != "" {
				project, _, resolveErr := projects.ProjectRef.Resolve(cmd.Context(), c, opts.project, cmdutil.AllowPrompt(cmd))
				if resolveErr != nil {
					return resolveErr
				}
				req["projectId"] = project.ID
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.GitOpsSync]{
				Method:         http.MethodPost,
				Path:           clitypes.GitOpsSyncs(c.EnvID()),
				Body:           req,
				FailureMessage: "failed to create gitops sync",
				Render: func(data types.GitOpsSync) error {
					output.Success("GitOps sync %s created", data.Name)
					output.KeyValue("ID", data.ID)
					output.KeyValue("First Sync", kit.FromPtr(data.LastSyncStatus))
					if reason := kit.FromPtr(data.LastSyncError); reason != "" {
						output.Warning("The first sync failed: %s\nRun it again with `arcane-cli gitops sync %s`", reason, data.Name)
					}
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	opts.register(cmd)
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.mode, "mode", "", types.GitOpsSyncModeDeploy, "Sync mode: deploy, backup, bidirectional, or discover", syncModes...)
	cmd.Flags().StringVar(&opts.project, "project", "", "Existing project ID or name to link (required for backup mode; bidirectional mode creates a new project when omitted)")
	cmd.Flags().StringVar(&opts.backupDirectory, "backup-directory", "", "Repository directory that project files are pushed to, . for the root (backup and bidirectional modes)")
	_ = cmd.MarkFlagRequired("name")
	_ = cmd.MarkFlagRequired("repo-id")
	_ = cmd.MarkFlagRequired("branch")
	return cmd
}

func newUpdateCmd() *cobra.Command {
	var opts syncFlags
	cmd := &cobra.Command{
		Use:          "update <sync-id|name>",
		Short:        "Update a GitOps sync",
		Example:      "  arcane-cli gitops update shop --branch release --redeploy always",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			req, err := opts.fields(cmd, c)
			if err != nil {
				return err
			}
			if len(req) == 0 {
				return errors.New("nothing to change; pass at least one setting, such as --branch")
			}
			resolved, _, err := SyncRef.Resolve(cmd.Context(), c, args[0], false)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.GitOpsSync]{
				Method:         http.MethodPatch,
				Path:           clitypes.GitOpsSync(c.EnvID(), resolved.ID),
				Body:           req,
				FailureMessage: "failed to update gitops sync",
				Render: func(data types.GitOpsSync) error {
					output.Success("GitOps sync %s updated", cmp.Or(data.Name, resolved.Name))
					return nil
				},
			})
		},
	}
	opts.register(cmd)
	cmdutil.SetResource(SyncRef, cmd)
	return cmd
}

func newImportCmd() *cobra.Command {
	var opts struct {
		file    string
		repoURL string
		syncFlags
	}
	cmd := &cobra.Command{
		Use:   "import",
		Short: "Create GitOps syncs for repositories Arcane already has",
		Long: "Create one GitOps sync from flags, or several from a JSON file.\n\n" +
			"The file holds a list of objects with syncName, gitRepo (the repository's name in Arcane), branch, dockerComposePath, autoSync and syncInterval, and any optional sync setting.",
		Example: "  arcane-cli gitops import --name shop --repo-url https://github.com/myorg/shop.git --branch main --compose-path compose.yaml\n" +
			"  arcane-cli gitops import --file syncs.json",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			var requests []types.ImportGitOpsSyncRequest
			if opts.file != "" {
				data, readErr := cmdutil.ReadInput(cmd, opts.file, "import file")
				if readErr != nil {
					return readErr
				}
				if readErr = json.Unmarshal(data, &requests); readErr != nil {
					return fmt.Errorf("failed to parse import file: %w", readErr)
				}
				if len(requests) == 0 {
					return errors.New("the import file has no syncs")
				}
			} else {
				fields, fieldsErr := opts.deployFields(cmd)
				if fieldsErr != nil {
					return fieldsErr
				}
				repository, findErr := repositoryNameByURL(cmd, c, opts.repoURL)
				if findErr != nil {
					return findErr
				}
				maps.Copy(fields, map[string]any{
					"syncName":          opts.name,
					"gitRepo":           repository,
					"dockerComposePath": opts.composePath,
					"syncInterval":      opts.interval,
				})
				data, marshalErr := json.Marshal([]any{fields})
				if marshalErr != nil {
					return fmt.Errorf("failed to read the flags: %w", marshalErr)
				}
				if marshalErr = json.Unmarshal(data, &requests); marshalErr != nil {
					return fmt.Errorf("failed to read the flags: %w", marshalErr)
				}
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ImportGitOpsSyncResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.GitOpsSyncsImport(c.EnvID()),
				Body:           requests,
				FailureMessage: "failed to import gitops syncs",
				Render: func(data types.ImportGitOpsSyncResponse) error {
					if data.SuccessCount > 0 {
						output.Success("GitOps syncs imported: %d", data.SuccessCount)
					}
					return nil
				},
				Check: func(data types.ImportGitOpsSyncResponse) error {
					if data.FailedCount == 0 {
						return nil
					}
					return fmt.Errorf("%d of %d GitOps syncs were not imported\n%s", data.FailedCount, len(requests), strings.Join(data.Errors, "\n"))
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	opts.registerDeploy(cmd)
	cmd.Flags().StringVar(&opts.file, "file", "", "Path to a JSON file with a list of syncs (- for stdin)")
	cmd.Flags().StringVar(&opts.name, "name", "", "Name of the sync")
	cmd.Flags().StringVar(&opts.repoURL, "repo-url", "", "Name or URL of a repository in Arcane")
	cmd.Flags().IntVar(&opts.interval, "interval", 5, "Minutes between automatic syncs")
	cmd.MarkFlagsOneRequired("file", "name")
	cmd.MarkFlagsMutuallyExclusive("file", "name")
	cmd.MarkFlagsRequiredTogether("name", "repo-url", "branch", "compose-path")
	return cmd
}

func repositoryNameByURL(cmd *cobra.Command, c *client.Client, identifier string) (string, error) {
	repositories, err := c.GetJSON[[]types.GitRepository](cmd.Context(), clitypes.GitRepositories()+"?limit=-1")
	if err != nil {
		return "", fmt.Errorf("failed to list repositories: %w", err)
	}
	wanted := strings.TrimSuffix(strings.TrimSuffix(identifier, "/"), ".git")
	for _, repository := range repositories.Data {
		if repository.Name == identifier || strings.EqualFold(strings.TrimSuffix(strings.TrimSuffix(repository.URL, "/"), ".git"), wanted) {
			return repository.Name, nil
		}
	}
	return "", fmt.Errorf("no repository in Arcane has the URL or name %q; add it with `arcane-cli repos create` or see `arcane-cli repos list`", identifier)
}
