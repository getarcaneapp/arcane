package swarm

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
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

type (
	stackFiles struct {
		compose  string
		override string
		env      string
		include  []string
	}

	stackAction struct {
		name   string
		path   func(envID, name string) string
		short  string
		prompt string
		done   string
	}
)

const (
	stackComposeName  = "compose.yaml"
	stackOverrideName = "compose.override.yaml"
	stackEnvName      = ".env"
	stackTimeout      = 30 * time.Minute
)

var stackRef = cmdutil.ResourceRef[types.SwarmStackSummary, types.SwarmStackSummary]{
	EnvironmentScoped: true,
	Singular:          "stack",
	Plural:            "stacks",
	IDHint:            "the stack name",
	ListCmd:           "arcane-cli swarm stacks list",
	ListPath:          clitypes.SwarmStacks,
	Matches:           func(stack types.SwarmStackSummary, _, original string) bool { return stack.Name == original },
	Exact:             func(stack types.SwarmStackSummary, _, original string) bool { return stack.Name == original },
	Label:             func(stack types.SwarmStackSummary) string { return stack.Name },
	Promote:           func(stack types.SwarmStackSummary) *types.SwarmStackSummary { return &stack },
	IdentifierOf:      func(stack types.SwarmStackSummary) string { return stack.Name },
}

func newStacksCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "stacks",
		Aliases: []string{"stack"},
		Short:   "Manage swarm stacks",
	}
	cmd.AddCommand(
		newListCmd(listSpec[types.SwarmStackSummary]{
			use:      "list",
			short:    "List swarm stacks",
			resource: "stacks",
			endpoint: agentEndpoint(clitypes.SwarmStacks),
			sorts:    []string{"name", "services", "created", "updated"},
			headers:  []string{"NAME", "SERVICES", "SAVED FILES", "CREATED", "UPDATED"},
			row: func(stack types.SwarmStackSummary) []string {
				return []string{
					stack.Name,
					kit.Ternary(stack.Services == 0, "down", strconv.Itoa(stack.Services)),
					kit.Ternary(stack.HasSource, "Yes", "No"),
					stack.CreatedAt.Format(time.RFC3339),
					stack.UpdatedAt.Format(time.RFC3339),
				}
			},
		}),
		newStackGetCmd(),
		newStackDeployCmd(),
		newStackUpdateCmd(),
		newStackSourceCmd(),
		newStackRenderCmd(),
		newListCmd(listSpec[types.SwarmServiceSummary]{
			use:      "services <stack>",
			short:    "List the services of a stack",
			resource: "services",
			endpoint: stackEndpoint(clitypes.SwarmStackServices),
			sorts:    serviceSorts,
			headers:  serviceHeaders,
			row:      serviceRow,
		}),
		newListCmd(listSpec[types.SwarmTaskSummary]{
			use:      "tasks <stack>",
			short:    "List the tasks of a stack",
			resource: "tasks",
			endpoint: stackEndpoint(clitypes.SwarmStackTasks),
			sorts:    taskSorts,
			headers:  taskHeaders,
			row:      taskRow,
		}),
		newStackActionCmd(stackAction{
			name:  "up",
			path:  clitypes.SwarmStackUp,
			short: "Deploy a stack again from its saved files",
			done:  "Stack %s is up",
		}),
		newStackActionCmd(stackAction{
			name:   "down",
			path:   clitypes.SwarmStackDown,
			short:  "Remove a stack from the swarm and keep its saved files",
			prompt: "Bring down stack %s? Its services, networks, configs and secrets are removed. Its volumes and saved files are kept, so `arcane-cli swarm stacks up` can deploy it again.",
			done:   "Stack %s is down",
		}),
		newStackActionCmd(stackAction{
			name:   "redeploy",
			path:   clitypes.SwarmStackForceUpdate,
			short:  "Restart a stack on the newest images for its tags",
			prompt: "Redeploy stack %s? Every service restarts its tasks on the newest image for its current tag.",
			done:   "Stack %s is redeploying",
		}),
		newStackDeleteCmd(),
	)
	return cmd
}

func stackEndpoint(path func(envID, name string) string) func(*cobra.Command, []string) (*client.Client, string, error) {
	return func(cmd *cobra.Command, args []string) (*client.Client, string, error) {
		c, stack, err := resolve(cmd, stackRef, args[0])
		if err != nil {
			return nil, "", err
		}
		return c, path(c.EnvID(), stack.Name), nil
	}
}

func newStackGetCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "get <stack>",
		Aliases:      []string{"inspect"},
		Short:        "Show a stack and its services",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, summary, err := resolve(cmd, stackRef, args[0])
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.SwarmStackInspect]{
				Method:         http.MethodGet,
				Path:           clitypes.SwarmStack(c.EnvID(), summary.Name),
				FailureMessage: "failed to read stack " + summary.Name,
				Render: func(stack types.SwarmStackInspect) error {
					output.Header("Stack Details")
					printFields(
						[2]string{"Name", stack.Name},
						[2]string{"Services", kit.Ternary(stack.Services == 0, "none, the stack is down", strconv.Itoa(stack.Services))},
						[2]string{"Saved files", kit.Ternary(summary.HasSource, "Yes", "No")},
						[2]string{"Created", stack.CreatedAt.Format(time.RFC3339)},
						[2]string{"Updated", stack.UpdatedAt.Format(time.RFC3339)},
					)
					if stack.Services == 0 {
						return nil
					}
					services, servicesErr := c.GetJSON[[]types.SwarmServiceSummary](cmd.Context(), clitypes.SwarmStackServices(c.EnvID(), stack.Name)+"?limit=-1")
					if servicesErr != nil {
						return fmt.Errorf("failed to list the services of stack %s: %w", stack.Name, servicesErr)
					}
					rows := make([][]string, len(services.Data))
					for i, service := range services.Data {
						rows[i] = serviceRow(service)
					}
					return cmdutil.PrintTable(cmd, serviceHeaders, rows)
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func addStackFileFlags(cmd *cobra.Command, files *stackFiles) {
	cmd.Flags().StringVarP(&files.compose, "file", "f", "", "Compose file (- for stdin)")
	cmd.Flags().StringVar(&files.override, "override", "", "Compose override file, merged over the compose file")
	cmd.Flags().StringVar(&files.env, "env-file", "", "Environment file")
}

func (f stackFiles) included(cmd *cobra.Command) ([]types.SwarmSyncFile, error) {
	base := "."
	if f.compose != "" && f.compose != "-" {
		base = filepath.Dir(f.compose)
	}
	base, err := filepath.Abs(base)
	if err != nil {
		return nil, fmt.Errorf("failed to locate the stack directory: %w", err)
	}
	files := make([]types.SwarmSyncFile, len(f.include))
	for i, path := range f.include {
		absolute, absErr := filepath.Abs(path)
		if absErr != nil {
			return nil, fmt.Errorf("failed to read %s: %w", path, absErr)
		}
		relative, relErr := filepath.Rel(base, absolute)
		if relErr != nil || !filepath.IsLocal(relative) {
			return nil, fmt.Errorf("--include %s is outside the stack directory %s", path, base)
		}
		content, readErr := cmdutil.ReadInput(cmd, path, path)
		if readErr != nil {
			return nil, readErr
		}
		files[i] = types.SwarmSyncFile{
			RelativePath: filepath.ToSlash(relative),
			Content:      content,
		}
	}
	return files, nil
}

func (f stackFiles) read(cmd *cobra.Command) (compose, override, env string, err error) {
	for _, file := range []struct {
		target *string
		path   string
		label  string
	}{
		{target: &compose, path: f.compose, label: "compose file"},
		{target: &override, path: f.override, label: "override file"},
		{target: &env, path: f.env, label: "environment file"},
	} {
		if file.path == "" {
			continue
		}
		data, readErr := cmdutil.ReadInput(cmd, file.path, file.label)
		if readErr != nil {
			return "", "", "", readErr
		}
		*file.target = string(data)
	}
	return compose, override, env, nil
}

func savedSource(cmd *cobra.Command, c *client.Client, name string) (*types.SwarmStackSource, error) {
	source, err := c.GetJSON[types.SwarmStackSource](cmd.Context(), clitypes.SwarmStackSource(c.EnvID(), name))
	if statusErr, ok := errors.AsType[*client.StatusError](err); ok && statusErr.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read the saved files of stack %s: %w", name, err)
	}
	return &source.Data, nil
}

func savedFileNames(source types.SwarmStackSource) []string {
	names := []string{stackComposeName}
	if source.OverrideContent != "" {
		names = append(names, stackOverrideName)
	}
	if source.EnvContent != "" {
		names = append(names, stackEnvName)
	}
	for _, file := range source.Files {
		names = append(names, file.RelativePath)
	}
	return names
}

func newStackDeployCmd() *cobra.Command {
	var opts struct {
		resolve  string
		files    stackFiles
		prune    bool
		registry bool
		force    bool
	}
	cmd := &cobra.Command{
		Use:     "deploy <name>",
		Aliases: []string{"create"},
		Short:   "Deploy a stack from a compose file",
		Long: "Deploy a stack from a compose file and save its files in Arcane. " +
			"The files you pass replace all saved files; use `arcane-cli swarm stacks update` to change only some of them.",
		Example: "  arcane-cli swarm stacks deploy shop --file compose.yaml --env-file .env\n" +
			"  arcane-cli swarm stacks deploy shop --file compose.yaml --include nginx/nginx.conf",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			compose, override, env, err := opts.files.read(cmd)
			if err != nil {
				return err
			}
			included, err := opts.files.included(cmd)
			if err != nil {
				return err
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			body := types.SwarmStackDeployRequest{
				Name:             args[0],
				ComposeContent:   compose,
				OverrideContent:  override,
				EnvContent:       env,
				Files:            included,
				Prune:            opts.prune,
				WithRegistryAuth: opts.registry,
				ResolveImage:     opts.resolve,
			}
			saved, err := savedSource(cmd, c, args[0])
			if err != nil {
				return err
			}
			if saved != nil {
				passed := savedFileNames(types.SwarmStackSource{
					OverrideContent: override,
					EnvContent:      env,
					Files:           included,
				})
				lost := slices.DeleteFunc(savedFileNames(*saved), func(name string) bool { return slices.Contains(passed, name) })
				if len(lost) > 0 {
					confirmed, confirmErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
						Label: fmt.Sprintf("Deploy stack %s without %s? You did not pass these saved files, so Arcane deletes them.", args[0], strings.Join(lost, ", ")),
						Force: opts.force,
					})
					if confirmErr != nil || !confirmed {
						return confirmErr
					}
				}
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.SwarmStackDeployResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.SwarmStacks(c.EnvID()),
				Body:           body,
				Timeout:        stackTimeout,
				FailureMessage: "failed to deploy stack " + args[0],
				Render: func(deployed types.SwarmStackDeployResponse) error {
					output.Success("Stack %s deployed", deployed.Name)
					output.Info("Follow its tasks: arcane-cli swarm stacks tasks %s", deployed.Name)
					return nil
				},
			})
		},
	}
	addStackFileFlags(cmd, &opts.files)
	cmd.Flags().StringArrayVar(&opts.files.include, "include", nil, "Extra file the compose file uses; it is saved under its path from the directory of the compose file")
	cmd.Flags().BoolVar(&opts.prune, "prune", false, "Remove services that the compose file no longer has")
	cmd.Flags().BoolVar(&opts.registry, "with-registry-auth", false, "Send the registry logins saved in Arcane to the nodes")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.resolve, "resolve-image", "", "", "When to ask the registry which image a tag points to (default always)", "always", "changed", "never")
	cmd.Flags().BoolVar(&opts.force, "force", false, "Skip the confirmation prompt")
	_ = cmd.MarkFlagRequired("file")
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func newStackUpdateCmd() *cobra.Command {
	var opts struct {
		files  stackFiles
		remove []string
	}
	cmd := &cobra.Command{
		Use:   "update <stack>",
		Short: "Change the saved files of a stack and deploy it again",
		Long: "Change the saved files of a stack and deploy it again. Files you do not pass stay as they are. " +
			"Services that the compose file no longer has are removed from the swarm.",
		Example: "  arcane-cli swarm stacks update shop --env-file .env\n" +
			"  arcane-cli swarm stacks update shop --file compose.yaml --remove nginx/old.conf",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			compose, override, env, err := opts.files.read(cmd)
			if err != nil {
				return err
			}
			included, err := opts.files.included(cmd)
			if err != nil {
				return err
			}
			c, stack, err := resolve(cmd, stackRef, args[0])
			if err != nil {
				return err
			}
			body := map[string]any{}
			if opts.files.compose != "" {
				body["composeContent"] = compose
			}
			if opts.files.override != "" {
				body["overrideContent"] = override
			}
			if opts.files.env != "" {
				body["envContent"] = env
			}
			if len(included)+len(opts.remove) > 0 {
				saved, savedErr := savedSource(cmd, c, stack.Name)
				if savedErr != nil {
					return savedErr
				}
				current := kit.FromPtr(saved)
				for _, name := range opts.remove {
					index := slices.IndexFunc(current.Files, func(file types.SwarmSyncFile) bool { return file.RelativePath == name })
					switch {
					case name == stackOverrideName && current.OverrideContent != "":
						body["overrideContent"] = ""
					case name == stackEnvName && current.EnvContent != "":
						body["envContent"] = ""
					case index < 0:
						return fmt.Errorf("stack %s has no saved file %s; see `arcane-cli swarm stacks source %s`", stack.Name, name, stack.Name)
					default:
						current.Files = slices.Delete(current.Files, index, index+1)
					}
				}
				files := slices.DeleteFunc(current.Files, func(file types.SwarmSyncFile) bool {
					return slices.ContainsFunc(included, func(added types.SwarmSyncFile) bool { return added.RelativePath == file.RelativePath })
				})
				body["files"] = slices.Concat([]types.SwarmSyncFile{}, files, included)
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.SwarmStackSource]{
				Method:         http.MethodPatch,
				Path:           clitypes.SwarmStackSource(c.EnvID(), stack.Name),
				Body:           body,
				Timeout:        stackTimeout,
				FailureMessage: "failed to update stack " + stack.Name,
				Render: func(types.SwarmStackSource) error {
					output.Success("Stack %s updated and deployed again", stack.Name)
					return nil
				},
			})
		},
	}
	addStackFileFlags(cmd, &opts.files)
	cmd.Flags().StringArrayVar(&opts.files.include, "include", nil, "Extra file to add or replace; it is saved under its path from the directory of --file, or from the current directory without --file")
	cmd.Flags().StringArrayVar(&opts.remove, "remove", nil, "Saved file to delete, such as .env or nginx/nginx.conf")
	cmd.MarkFlagsOneRequired("file", "override", "env-file", "include", "remove")
	cmd.MarkFlagsMutuallyExclusive("override", "remove")
	cmd.MarkFlagsMutuallyExclusive("env-file", "remove")
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newStackSourceCmd() *cobra.Command {
	var opts struct {
		path     string
		download string
	}
	cmd := &cobra.Command{
		Use:   "source <stack>",
		Short: "Show the saved compose file of a stack",
		Long:  "Show the saved compose file of a stack. The names of its other saved files go to stderr, so stdout holds only the file.",
		Example: "  arcane-cli swarm stacks source shop > compose.yaml\n" +
			"  arcane-cli swarm stacks source shop --path .env\n  arcane-cli swarm stacks source shop --download ./shop",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, stack, err := resolve(cmd, stackRef, args[0])
			if err != nil {
				return err
			}
			if !stack.HasSource {
				return fmt.Errorf("stack %s was not deployed with Arcane, so it has no saved files", stack.Name)
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.SwarmStackSource]{
				Method:         http.MethodGet,
				Path:           clitypes.SwarmStackSource(c.EnvID(), stack.Name),
				FailureMessage: "failed to read the saved files of stack " + stack.Name,
				Render: func(source types.SwarmStackSource) error {
					if opts.download != "" {
						return downloadSource(cmd, source, opts.download)
					}
					names := savedFileNames(source)
					index := slices.Index(names, opts.path)
					if index < 0 {
						return fmt.Errorf("stack %s has no saved file %s; it has %s", stack.Name, opts.path, strings.Join(names, ", "))
					}
					if _, writeErr := output.Stdout().Write(savedContents(source)[index]); writeErr != nil {
						return writeErr
					}
					if len(names) > 1 && !cmd.Flags().Changed("path") {
						output.Warning("Other saved files: %s. Show one with --path, or save all with --download.", strings.Join(names[1:], ", "))
					}
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.path, "path", stackComposeName, "Saved file to show")
	cmd.Flags().StringVar(&opts.download, "download", "", "Save all files in this directory")
	cmd.MarkFlagsMutuallyExclusive("path", "download")
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func savedContents(source types.SwarmStackSource) [][]byte {
	contents := [][]byte{[]byte(source.ComposeContent)}
	if source.OverrideContent != "" {
		contents = append(contents, []byte(source.OverrideContent))
	}
	if source.EnvContent != "" {
		contents = append(contents, []byte(source.EnvContent))
	}
	for _, file := range source.Files {
		contents = append(contents, file.Content)
	}
	return contents
}

func downloadSource(cmd *cobra.Command, source types.SwarmStackSource, target string) error {
	directory, err := filepath.Abs(target)
	if err != nil {
		return fmt.Errorf("failed to create directory %s: %w", target, err)
	}
	if mkdirErr := (acfs.Host{}).MkdirAll(cmd.Context(), directory, 0o755); mkdirErr != nil {
		return fmt.Errorf("failed to create directory %s: %w", target, mkdirErr)
	}
	root := acfs.Root{Path: directory}
	contents := savedContents(source)
	names := savedFileNames(source)
	for _, name := range names {
		exists, existsErr := root.Exists(cmd.Context(), "/"+name)
		if existsErr != nil {
			return fmt.Errorf("failed to check %s: %w", name, existsErr)
		}
		if exists {
			return fmt.Errorf("%s already exists in %s; choose an empty directory", name, target)
		}
	}
	for i, name := range names {
		if mkdirErr := root.MkdirAll(cmd.Context(), filepath.ToSlash(filepath.Dir("/"+name)), 0o755); mkdirErr != nil {
			return fmt.Errorf("failed to save %s: %w", name, mkdirErr)
		}
		if writeErr := root.Write(cmd.Context(), "/"+name, contents[i], acfs.WriteOptions{Mode: 0o600, Exclusive: true}); writeErr != nil {
			return fmt.Errorf("failed to save %s: %w", name, writeErr)
		}
	}
	output.Success("Saved %s in %s", strings.Join(names, ", "), target)
	return nil
}

func newStackRenderCmd() *cobra.Command {
	var files stackFiles
	cmd := &cobra.Command{
		Use:   "render <name>",
		Short: "Show the compose file a stack deploys, with all variables filled in",
		Long: "Show the compose file a stack deploys, with overrides merged and all variables filled in. Nothing is deployed. " +
			"Without --file, the saved files of the stack are used. Config and secret files that the compose file points to must be saved with the stack already.",
		Example:      "  arcane-cli swarm stacks render shop\n  arcane-cli swarm stacks render shop --file compose.yaml --env-file .env",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			compose, override, env, err := files.read(cmd)
			if err != nil {
				return err
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			if files.compose == "" {
				saved, savedErr := savedSource(cmd, c, args[0])
				if savedErr != nil {
					return savedErr
				}
				if saved == nil {
					return fmt.Errorf("stack %s has no saved files; pass a compose file with --file", args[0])
				}
				compose = saved.ComposeContent
				override = kit.Ternary(files.override == "", saved.OverrideContent, override)
				env = kit.Ternary(files.env == "", saved.EnvContent, env)
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.SwarmStackRenderConfigResponse]{
				Method: http.MethodPost,
				Path:   clitypes.SwarmStackRender(c.EnvID()),
				Body: types.SwarmStackRenderConfigRequest{
					Name:            args[0],
					ComposeContent:  compose,
					OverrideContent: override,
					EnvContent:      env,
				},
				FailureMessage: "failed to render stack " + args[0],
				Render: func(rendered types.SwarmStackRenderConfigResponse) error {
					for _, warning := range rendered.Warnings {
						output.Warning("%s", warning)
					}
					_, writeErr := fmt.Fprintln(output.Stdout(), strings.TrimSuffix(rendered.RenderedCompose, "\n"))
					return writeErr
				},
			})
		},
	}
	addStackFileFlags(cmd, &files)
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func newStackActionCmd(action stackAction) *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          action.name + " <stack>",
		Short:        action.short,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, stack, err := resolve(cmd, stackRef, args[0])
			if err != nil {
				return err
			}
			if action.prompt != "" {
				confirmed, confirmErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: fmt.Sprintf(action.prompt, stack.Name), Force: force})
				if confirmErr != nil || !confirmed {
					return confirmErr
				}
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           action.path(c.EnvID(), stack.Name),
				Timeout:        stackTimeout,
				FailureMessage: fmt.Sprintf("failed to %s stack %s", kit.Ternary(action.name == "redeploy", "redeploy", "bring "+action.name), stack.Name),
				Render: func(types.MessageResponse) error {
					output.Success(action.done, stack.Name)
					return nil
				},
			})
		},
	}
	if action.prompt != "" {
		cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")
	}
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newStackDeleteCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          "delete <stack>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete a stack and its saved files",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, stack, err := resolve(cmd, stackRef, args[0])
			if err != nil {
				return err
			}
			c.SetTimeout(stackTimeout)
			lost := "Its services, networks, configs and secrets are removed"
			if stack.HasSource {
				lost += ", and its compose and environment files are deleted from Arcane"
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          force,
				Prompt:         fmt.Sprintf("Delete stack %s? %s. Volumes are kept.", stack.Name, lost),
				Path:           clitypes.SwarmStack(c.EnvID(), stack.Name),
				FailureMessage: "failed to delete stack " + stack.Name,
				SuccessMessage: fmt.Sprintf("Stack %s deleted", stack.Name),
			})
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}
