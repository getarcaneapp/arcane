package plugin

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
	pluginsdk "getarcane.dev/types/v3/plugin"
)

type (
	installAccess struct {
		background []string
		roles      bool
		public     bool
	}
)

const (
	distributeTimeout = 15 * time.Minute
	signInHook        = "auth.signIn"
)

func newListCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List installed plugins",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.PluginInfo]{
				Method:         http.MethodGet,
				Path:           clitypes.Plugins(c.EnvID()),
				FailureMessage: "failed to list plugins",
				Render: func(data []types.PluginInfo) error {
					rows := make([][]string, len(data))
					for i, item := range data {
						place := ""
						switch {
						case item.Distributed:
							place = "Manager and all agents"
						case c.EnvID() == types.LocalDockerEnvironmentID:
							place = "Manager only"
						}
						rows[i] = []string{item.ID, item.Name, item.Version, pluginState(item), place}
					}
					return cmdutil.PrintTable(cmd, []string{"ID", "NAME", "VERSION", "STATE", "INSTALLED ON"}, rows, cmdutil.TableSummary{Resource: "plugins"})
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func pluginState(item types.PluginInfo) string {
	switch {
	case item.Enabled && item.Available:
		return "Running"
	case item.Enabled:
		return "Stopped"
	default:
		return "Disabled"
	}
}

func newStoreCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "store",
		Short:        "List the plugins you can install or update",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.PluginStore]{
				Method:         http.MethodGet,
				Path:           clitypes.PluginsStore(),
				FailureMessage: "failed to read the plugin store",
				Render: func(data types.PluginStore) error {
					for _, registry := range data.Registries {
						if registry.LastFetchError != "" {
							output.Warning("Could not read registry %s: %s", cmp.Or(registry.Name, registry.URL), registry.LastFetchError)
						}
					}
					if len(data.Plugins) == 0 && len(data.Registries) == 0 {
						output.Info("The store is empty. Add a registry with `arcane-cli plugin registries add <url>` or a ZIP file with `arcane-cli plugin import <file>`.")
						return nil
					}
					rows := make([][]string, len(data.Plugins))
					for i, item := range data.Plugins {
						rows[i] = []string{item.ID, item.Name, item.Version, storeState(item), item.Author, cmp.Or(item.RegistryURL, "Local")}
					}
					return cmdutil.PrintTable(cmd, []string{"ID", "NAME", "VERSION", "STATE", "AUTHOR", "SOURCE"}, rows, cmdutil.TableSummary{Resource: "plugins"})
				},
			})
		},
	}
}

func storeState(item types.PluginInfo) string {
	switch {
	case item.UnsupportedPlatform != "":
		return "Not for " + item.UnsupportedPlatform
	case item.Enabled && item.SHA256 != "":
		return "Update available"
	case item.Enabled:
		return "Installed"
	default:
		return "Available"
	}
}

func findStorePlugin(ctx context.Context, c *client.Client, id string) (types.PluginInfo, error) {
	store, err := c.GetJSON[types.PluginStore](ctx, clitypes.PluginsStore())
	if err != nil {
		return types.PluginInfo{}, fmt.Errorf("failed to read the plugin store: %w", err)
	}
	index := slices.IndexFunc(store.Data.Plugins, func(item types.PluginInfo) bool { return item.ID == id })
	if index < 0 {
		return types.PluginInfo{}, fmt.Errorf("plugin %q is not in the store; see `arcane-cli plugin store`", id)
	}
	return store.Data.Plugins[index], nil
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "get <plugin-id>",
		Short:        "Show a plugin and the access it asks for",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			item, err := findStorePlugin(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(item)
			}
			output.Header("Plugin Details")
			printPlugin(item)
			output.KeyValue("State", storeState(item))
			if item.BackgroundPermissions != nil {
				output.KeyValue("Background Access", cmp.Or(strings.Join(*item.BackgroundPermissions, ", "), "allowed, without permissions"))
			}
			output.KeyValue("Open Routes", item.ApprovedRoutes)
			return nil
		},
	}
}

func printPlugin(item types.PluginInfo) {
	permissions := strings.Join(item.Permissions, ", ")
	if slices.Contains(item.Permissions, "*") {
		permissions = "everything the user who runs it may do"
	}
	for _, field := range []struct {
		label string
		value string
	}{
		{label: "ID", value: item.ID},
		{label: "Name", value: item.Name},
		{label: "Version", value: item.Version},
		{label: "Description", value: item.Description},
		{label: "Author", value: item.Author},
		{label: "Source", value: cmp.Or(item.RegistryURL, "Local")},
		{label: "SHA-256", value: item.SHA256},
		{label: "API Permissions", value: cmp.Or(permissions, "none")},
		{label: "Roles", value: strings.Join(item.RoleNames, ", ")},
		{label: "Activities", value: strings.Join(slices.Sorted(maps.Values(item.Activities)), ", ")},
		{label: "Hooks", value: strings.Join(slices.Sorted(maps.Keys(item.Hooks)), ", ")},
		{label: "Public Routes", value: strings.Join(item.PublicRoutes, ", ")},
		{label: "Runs All The Time", value: kit.Ternary(item.Worker, "Yes", "")},
		{label: "Unsupported Platform", value: item.UnsupportedPlatform},
	} {
		output.KeyValue(field.label, strings.Join(strings.Fields(field.value), " "))
	}
}

func newInstallCmd() *cobra.Command {
	var opts installAccess
	var force bool
	cmd := &cobra.Command{
		Use:   "install <plugin-id>",
		Short: "Install or update a plugin on the manager and all agents",
		Long: `Install or update a plugin on the manager and all agents.

A plugin runs its own program on every host, so install only plugins you trust.
The command shows what the plugin asks for before it installs it. Background access,
public routes and roles stay off until you allow them with a flag. An update keeps the
access you gave before, unless you pass --background or --public again.

Run it again for an installed plugin to copy it to agents that missed it. That never changes its access.`,
		Example:      "  arcane-cli plugin install hello\n  arcane-cli plugin install hello --background containers:list,containers:restart",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			item, err := findStorePlugin(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			body, err := installRequest(cmd, item, opts)
			if err != nil {
				return err
			}

			if !cmdutil.JSONOutputEnabled(cmd) {
				output.Header("Install Plugin")
				printPlugin(item)
				if granted, ok := body["backgroundPermissions"].([]string); ok {
					output.KeyValue("Background Access", cmp.Or(strings.Join(granted, ", "), "allowed, without permissions"))
				}
				if routes, ok := body["publicRoutes"].([]string); ok && len(routes) > 0 {
					output.Warning("Anyone who can reach Arcane can open these routes without signing in: %s", strings.Join(routes, ", "))
				}
			}
			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: fmt.Sprintf("Do you trust the plugin %s (%s) and its author? It runs its own program on the manager and all agents.", item.ID, item.Name),
				Force: force,
			})
			if err != nil || !confirmed {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.EnvironmentSyncStatus]{
				Method:         http.MethodPost,
				Path:           clitypes.PluginsStoreInstall(item.ID),
				Body:           body,
				FailureMessage: "failed to install plugin " + item.ID,
				Timeout:        distributeTimeout,
				Render: func(data []types.EnvironmentSyncStatus) error {
					return printDistribution(cmd, data, fmt.Sprintf("Plugin %s installed", item.Name))
				},
				Check: checkDistribution,
			})
		},
	}
	cmd.Flags().StringSliceVar(&opts.background, "background", nil, "Let the plugin use the Arcane API by itself with these permissions, or all")
	cmd.Flags().BoolVar(&opts.public, "public", false, "Let people open the plugin's public routes without signing in")
	cmd.Flags().BoolVar(&opts.roles, "roles", false, "Create the roles the plugin brings; no user gets them automatically")
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")
	return cmd
}

func installRequest(cmd *cobra.Command, item types.PluginInfo, opts installAccess) (map[string]any, error) {
	flags := cmd.Flags()
	accessChanged := flags.Changed("background") || flags.Changed("public") || flags.Changed("roles")
	if item.Enabled && item.SHA256 == "" && accessChanged {
		return nil, fmt.Errorf("plugin %s is already installed and Arcane keeps its access as it is; uninstall it and install it again to change its access, which deletes its data", item.ID)
	}
	if item.Enabled && flags.Changed("roles") {
		return nil, fmt.Errorf("--roles only works when plugin %s is installed for the first time", item.ID)
	}
	if opts.public && len(item.PublicRoutes) == 0 {
		return nil, fmt.Errorf("plugin %s has no public routes", item.ID)
	}

	body := map[string]any{
		"version":      item.Version,
		"permissions":  item.Permissions,
		"allowRoles":   opts.roles,
		"publicRoutes": []string{},
		"sync":         item.Distributed && item.Enabled && item.SHA256 == "",
	}
	if item.SHA256 != "" {
		body["sha256"] = item.SHA256
	}
	if item.RegistryURL != "" {
		body["registryUrl"] = item.RegistryURL
	}
	routesApproved := len(item.PublicRoutes) > 0 && !slices.ContainsFunc(item.PublicRoutes, func(route string) bool {
		return !slices.Contains(item.ApprovedRoutes, route)
	})
	if opts.public || routesApproved && !cmd.Flags().Changed("public") {
		body["publicRoutes"] = item.PublicRoutes
	}
	if cmd.Flags().Changed("background") {
		granted := slices.DeleteFunc(opts.background, func(name string) bool { return name == "" })
		if slices.Contains(granted, "all") {
			granted = item.BackgroundChoices
		}
		for _, name := range granted {
			if !slices.Contains(item.BackgroundChoices, name) {
				return nil, fmt.Errorf("plugin %s cannot get the background permission %q; choose from %s", item.ID, name, strings.Join(item.BackgroundChoices, ", "))
			}
		}
		body["backgroundPermissions"] = granted
	} else if (item.Enabled || item.SHA256 != "") && item.BackgroundPermissions != nil {
		body["backgroundPermissions"] = slices.DeleteFunc(slices.Clone(*item.BackgroundPermissions), func(name string) bool {
			return !slices.Contains(item.BackgroundChoices, name)
		})
	}
	return body, nil
}

func printDistribution(cmd *cobra.Command, data []types.EnvironmentSyncStatus, message string) error {
	if checkDistribution(data) == nil {
		output.Success("%s", message)
	}
	rows := make([][]string, len(data))
	for i, item := range data {
		rows[i] = []string{cmp.Or(item.EnvironmentName, item.EnvironmentID), kit.Ternary(item.Status == "synced", "Ok", "Failed"), item.Error}
	}
	return cmdutil.PrintTable(cmd, []string{"AGENT", "STATUS", "ERROR"}, rows)
}

func checkDistribution(data []types.EnvironmentSyncStatus) error {
	var failed []string
	for _, item := range data {
		if item.Status == "error" {
			failed = append(failed, cmp.Or(item.EnvironmentName, item.EnvironmentID))
		}
	}
	if len(failed) == 0 {
		return nil
	}
	return fmt.Errorf("the plugin change did not reach %s; run the command again when they are online", strings.Join(failed, ", "))
}

func newUninstallCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	cmd := &cobra.Command{
		Use:     "uninstall <plugin-id>",
		Aliases: []string{"rm", "remove"},
		Short:   "Uninstall a plugin and delete its data",
		Long: `Uninstall a plugin and delete its files, settings and stored data.

A plugin from the store is removed from the manager and all agents.
Use --agent to remove a plugin that exists on one agent only.`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			installed, err := c.GetJSON[[]types.PluginInfo](cmd.Context(), clitypes.Plugins(c.EnvID()))
			if err != nil {
				return fmt.Errorf("failed to list plugins: %w", err)
			}
			index := slices.IndexFunc(installed.Data, func(item types.PluginInfo) bool { return item.ID == args[0] })
			if index < 0 {
				return fmt.Errorf("plugin %q is not installed on %s; see `arcane-cli plugin list`", args[0], kit.Ternary(c.EnvID() == types.LocalDockerEnvironmentID, "the manager", "agent "+c.EnvID()))
			}
			item := installed.Data[index]
			if c.EnvID() != types.LocalDockerEnvironmentID {
				manager, managerErr := c.GetJSON[[]types.PluginInfo](cmd.Context(), clitypes.Plugins(types.LocalDockerEnvironmentID))
				if managerErr != nil {
					return fmt.Errorf("failed to list the plugins of the manager: %w", managerErr)
				}
				if slices.ContainsFunc(manager.Data, func(other types.PluginInfo) bool { return other.ID == item.ID && other.Distributed }) {
					return fmt.Errorf("plugin %s is installed on the manager and all agents; run the command without --agent to remove it everywhere", item.ID)
				}
			}
			place := "the manager and all enabled agents. Offline agents remove it when they reconnect"
			if !item.Distributed {
				place = kit.Ternary(c.EnvID() == types.LocalDockerEnvironmentID, "the manager", "agent "+c.EnvID())
			}
			prompt := fmt.Sprintf("Uninstall %s? This stops the plugin and permanently deletes its files, settings and stored data on %s.", item.Name, place)
			if item.Hooks[signInHook] != "" {
				prompt += " Automatic sign-in through it stops, so make sure you can sign in another way."
			}
			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: prompt, Force: opts.force})
			if err != nil || !confirmed {
				return err
			}
			path := cmdutil.AppendQuery(clitypes.PluginsStoreItem(item.ID), url.Values{
				"environmentId": {c.EnvID()},
				"distributed":   {kit.Ternary(item.Distributed, "true", "false")},
			})
			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.EnvironmentSyncStatus]{
				Method:         http.MethodDelete,
				Path:           path,
				FailureMessage: "failed to uninstall plugin " + item.ID,
				Timeout:        distributeTimeout,
				Render: func(data []types.EnvironmentSyncStatus) error {
					return printDistribution(cmd, data, fmt.Sprintf("Plugin %s uninstalled", item.Name))
				},
				Check: checkDistribution,
			})
		},
	}
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return cmd
}

func newImportCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "import <plugin.zip>",
		Short:        "Add a plugin ZIP file to the store",
		Long:         "Add a plugin ZIP file to the store, from a file or from standard input with -. Install it afterwards with `arcane-cli plugin install`.",
		Example:      "  arcane-cli plugin build . --archive hello.zip\n  arcane-cli plugin import hello.zip",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			data, err := cmdutil.ReadInput(cmd, args[0], "plugin")
			if err != nil {
				return err
			}
			if len(data) > pluginsdk.MaxArchive {
				return fmt.Errorf("the plugin is %s; the limit is %s", output.Bytes(int64(len(data))), output.Bytes(pluginsdk.MaxArchive))
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			resp, err := c.RequestRaw(cmd.Context(), http.MethodPost, clitypes.PluginsStore(), bytes.NewReader(data), map[string]string{"Content-Type": "application/zip"})
			if err != nil {
				return fmt.Errorf("failed to import plugin: %w", err)
			}
			defer func() { _ = resp.Body.Close() }()
			raw, err := cmdutil.ReadJSONBody(resp)
			if err != nil {
				return fmt.Errorf("failed to import plugin: %w", err)
			}
			var result types.ApiResponse[types.PluginInfo]
			if decodeErr := json.Unmarshal(raw, &result); decodeErr != nil {
				return fmt.Errorf("failed to parse response: %w", decodeErr)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(result.Data)
			}
			output.Success("Plugin %s %s added to the store", result.Data.Name, result.Data.Version)
			output.Info("Install it with `arcane-cli plugin install %s`", result.Data.ID)
			return nil
		},
	}
}

func newRegistriesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "registries",
		Aliases: []string{"registry"},
		Short:   "Manage where the plugin store gets its plugins",
	}
	add := newRegistryChangeCmd("add", "Add a plugin registry", "Registry %s added")
	add.Long = "Add a plugin registry by the HTTPS address of its index.json, or by the address of a GitHub repository that publishes plugins."
	add.Example = "  arcane-cli plugin registries add https://github.com/example/arcane-plugin"
	add.Flags().Bool("disabled", false, "Add the registry without using it yet")
	remove := newRegistryChangeCmd("remove", "Remove a plugin registry", "Registry %s removed")
	remove.Aliases = []string{"rm", "delete"}
	remove.Flags().BoolP("force", "f", false, "Skip the confirmation prompt")
	cmd.AddCommand(
		newRegistriesListCmd(),
		add,
		newRegistryChangeCmd("enable", "Use a plugin registry again", "Registry %s enabled"),
		newRegistryChangeCmd("disable", "Stop using a plugin registry without removing it", "Registry %s disabled"),
		remove,
	)
	return cmd
}

func newRegistriesListCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List plugin registries",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			store, err := c.GetJSON[types.PluginStore](cmd.Context(), clitypes.PluginsStore())
			if err != nil {
				return fmt.Errorf("failed to list plugin registries: %w", err)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(store.Data.Registries)
			}
			rows := make([][]string, len(store.Data.Registries))
			for i, registry := range store.Data.Registries {
				rows[i] = []string{registry.Name, registry.URL, kit.Ternary(registry.Enabled, "Yes", "No"), registry.LastFetchError}
			}
			return cmdutil.PrintTable(cmd, []string{"NAME", "URL", "ENABLED", "ERROR"}, rows, cmdutil.TableSummary{Resource: "plugin registries"})
		},
	}
}

func newRegistryChangeCmd(action, short, done string) *cobra.Command {
	return &cobra.Command{
		Use:          action + " <url>",
		Short:        short,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if action == "remove" {
				force, _ := cmd.Flags().GetBool("force")
				confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
					Label: fmt.Sprintf("Remove registry %s? Its plugins disappear from the store. Installed plugins keep running but get no more updates from it.", args[0]),
					Force: force,
				})
				if err != nil || !confirmed {
					return err
				}
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			disabled, _ := cmd.Flags().GetBool("disabled")
			changeErr := sendChange(cmd.Context(), c, http.MethodPatch, clitypes.PluginsRegistries(), map[string]any{
				"url":     args[0],
				"action":  action,
				"enabled": action == "add" && !disabled,
			})
			if changeErr != nil {
				return fmt.Errorf("failed to %s plugin registry: %w", action, changeErr)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(map[string]string{"url": args[0], "action": action})
			}
			output.Success(done, args[0])
			return nil
		},
	}
}

func sendChange(ctx context.Context, c *client.Client, method, path string, body any) error {
	resp, err := c.Request(ctx, method, path, body)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	return cmdutil.EnsureSuccessStatus(resp)
}

func newSignInCmd() *cobra.Command {
	var opts struct {
		off bool
	}
	cmd := &cobra.Command{
		Use:          "signin [plugin-id]",
		Short:        "Show or choose the plugin that signs people in to Arcane",
		Example:      "  arcane-cli plugin signin\n  arcane-cli plugin signin corporate-login\n  arcane-cli plugin signin --off",
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.off && len(args) == 1 {
				return errors.New("pass a plugin ID or --off, not both")
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			id := cmd.Flags().Arg(0)
			if id != "" || opts.off {
				if changeErr := sendChange(cmd.Context(), c, http.MethodPut, clitypes.PluginsSignIn(), map[string]string{"id": id}); changeErr != nil {
					return fmt.Errorf("failed to change the sign-in plugin: %w", changeErr)
				}
			} else {
				version, versionErr := c.DoJSON[types.VersionInfo](cmd.Context(), http.MethodGet, clitypes.AppVersionEndpoint, nil)
				if versionErr != nil {
					return fmt.Errorf("failed to read the sign-in plugin: %w", versionErr)
				}
				id = version.SignInProvider
			}
			switch {
			case cmdutil.JSONOutputEnabled(cmd):
				return cmdutil.PrintJSON(map[string]string{"id": id})
			case id == "" && opts.off:
				output.Success("People sign in with Arcane's own sign-in page again")
			case id == "":
				output.Info("No plugin handles sign-in. People use Arcane's own sign-in page.")
			case len(args) == 1:
				output.Success("Plugin %s now signs people in", id)
			default:
				output.KeyValue("Sign-in Plugin", id)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&opts.off, "off", false, "Go back to Arcane's own sign-in page")
	return cmd
}

func newPageCmd() *cobra.Command {
	var opts struct {
		output string
	}
	cmd := &cobra.Command{
		Use:          "page <plugin-id>",
		Short:        "Print the HTML source of a plugin's page",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[string]{
				Method:         http.MethodGet,
				Path:           clitypes.PluginPage(c.EnvID(), args[0]),
				FailureMessage: "failed to get the page of plugin " + args[0],
				Render: func(data string) error {
					if opts.output == "" || opts.output == "-" {
						return output.PrintText(data + "\n")
					}
					saved, saveErr := cmdutil.SaveBody(cmd, cmdutil.SaveSpec{
						OutputFile:   opts.output,
						AbsolutePath: true,
					}, strings.NewReader(data), int64(len(data)))
					if saveErr != nil {
						return saveErr
					}
					return cmdutil.PrintSaved(cmd, saved)
				},
			})
		},
	}
	cmd.Flags().StringVarP(&opts.output, "output-file", "o", "", "Write the page to this file, or - for standard output")
	return cmd
}

func newCallCmd() *cobra.Command {
	var opts struct {
		file   string
		params []string
	}
	cmd := &cobra.Command{
		Use:   "call <plugin-id> <command>",
		Short: "Run a command of a plugin",
		Long: `Run a command of a plugin on one agent.

A --param value that is valid JSON keeps its type, so count=3 sends a number. Everything else is sent as text.
Use --file to send a whole JSON object.`,
		Example:      "  arcane-cli plugin call hello greet --param name=Alex\n  arcane-cli plugin call report build --file params.json --agent <agent-id>",
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			params := map[string]any{}
			if opts.file != "" {
				data, err := cmdutil.ReadInput(cmd, opts.file, "parameters")
				if err != nil {
					return err
				}
				if decodeErr := json.Unmarshal(data, &params); decodeErr != nil {
					return fmt.Errorf("the parameters must be a JSON object: %w", decodeErr)
				}
				if params == nil {
					return errors.New("the parameters must be a JSON object, not null")
				}
			}
			for _, param := range opts.params {
				key, value, found := strings.Cut(param, "=")
				if !found || key == "" {
					return fmt.Errorf("invalid --param %q; use key=value", param)
				}
				var decoded any
				if json.Unmarshal([]byte(value), &decoded) != nil {
					decoded = value
				}
				params[key] = decoded
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[map[string]any]{
				Method:         http.MethodPost,
				Path:           clitypes.PluginCall(c.EnvID(), args[0], args[1]),
				Body:           params,
				FailureMessage: fmt.Sprintf("plugin command %s failed", args[1]),
				Timeout:        30 * time.Minute,
				Check: func(data map[string]any) error {
					if message, ok := data["error"].(string); ok && message != "" {
						return fmt.Errorf("plugin command %s failed: %s", args[1], message)
					}
					return nil
				},
				Render: func(data map[string]any) error {
					if message, ok := data["error"].(string); ok && message != "" {
						return nil
					}
					output.Success("Command %s of plugin %s finished", args[1], args[0])
					for _, key := range slices.Sorted(maps.Keys(data)) {
						value := data[key]
						switch value.(type) {
						case map[string]any, []any:
							encoded, encodeErr := json.Marshal(value, json.Deterministic(true))
							if encodeErr != nil {
								return fmt.Errorf("failed to read the result: %w", encodeErr)
							}
							value = string(encoded)
						}
						output.KeyValue(key, value)
					}
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	cmd.Flags().StringArrayVarP(&opts.params, "param", "p", nil, "Parameter as key=value (repeatable)")
	cmd.Flags().StringVar(&opts.file, "file", "", "Path to a JSON file with the parameters, or - for standard input")
	return cmd
}
