package variables

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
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
	providerFlags struct {
		inputs         map[string]string
		credentials    map[string]string
		name           string
		preset         string
		definitionFile string
		credentialFile string
		path           string
		keyPrefix      string
		refresh        string
		envIDs         []string
		inject         bool
		disabled       bool
	}
)

var Providers = cmdutil.NamedResource[types.Provider]{
	Identify: func(item types.Provider) (string, string) { return item.ID, item.Name },
	Singular: "provider",
	Plural:   "providers",
	GetPath:  clitypes.VariableProvider,
	ListPath: clitypes.VariableProviders(),
	ListCmd:  "arcane-cli secrets providers list",
}

func newProvidersCmd() *cobra.Command {
	command := &cobra.Command{
		Use:     "providers",
		Aliases: []string{"provider"},
		Short:   "Manage external secret providers",
	}
	command.AddCommand(newProvidersListCmd())
	command.AddCommand(newProvidersGetCmd())
	command.AddCommand(newProvidersPresetsCmd())
	command.AddCommand(newProvidersCreateCmd())
	command.AddCommand(newProvidersUpdateCmd())
	command.AddCommand(newProvidersDeleteCmd())
	command.AddCommand(newProvidersRefreshCmd())
	command.AddCommand(newProvidersTestCmd())
	command.AddCommand(newProvidersValidateCmd())
	return command
}

func bindProviderFlags(command *cobra.Command, opts *providerFlags) {
	command.Flags().StringVar(&opts.name, "name", "", "Provider name")
	command.Flags().StringVar(&opts.preset, "preset", "", "Preset ID (see 'secrets providers presets')")
	command.Flags().StringVar(&opts.definitionFile, "definition-file", "", "Custom definition YAML file (- for stdin); overrides --preset")
	command.Flags().StringToStringVar(&opts.inputs, "input", nil, "Input value as key=value (repeatable)")
	command.Flags().StringToStringVar(&opts.credentials, "credential", nil, "Credential value as key=value (repeatable, empty clears the key); visible in the process list, so prefer --credentials-file")
	command.Flags().StringVar(&opts.credentialFile, "credentials-file", "", "File of KEY=VALUE credential lines (use - for stdin); --credential overrides its keys")
	command.Flags().StringVar(&opts.path, "path", "", "Path passed to the definition")
	command.Flags().StringVar(&opts.keyPrefix, "key-prefix", "", "Prefix added to every key")
	command.Flags().StringVar(&opts.refresh, "refresh-interval", "", "Cron expression for refreshing this provider (empty uses the default schedule)")
	command.Flags().StringArrayVar(&opts.envIDs, "agent", nil, "Agent to scope the provider to, by name or ID (repeatable; pass \"all\" for every agent)")
	command.Flags().BoolVar(&opts.inject, "inject", false, "Inject the keys into every container's environment")
	command.Flags().BoolVar(&opts.disabled, "disabled", false, "Keep the provider disabled")
}

func providerRequest(cmd *cobra.Command, opts providerFlags) (map[string]any, error) {
	if err := resolveAgents(cmd, opts.envIDs); err != nil {
		return nil, err
	}
	credentials := map[string]string{}
	if opts.credentialFile != "" {
		content, err := cmdutil.ReadInput(cmd, opts.credentialFile, "credentials file")
		if err != nil {
			return nil, err
		}
		for number, line := range strings.Split(string(content), "\n") {
			if trimmed := strings.TrimSpace(line); trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			key, value, ok := strings.Cut(strings.TrimSuffix(line, "\r"), "=")
			if !ok || strings.TrimSpace(key) == "" {
				return nil, fmt.Errorf("credentials file line %d is not KEY=VALUE", number+1)
			}
			credentials[strings.TrimSpace(key)] = value
		}
	}
	maps.Copy(credentials, opts.credentials)

	req := changedFlagFields(cmd, append([]flagField{
		{flag: "name", key: "name", value: opts.name},
		{flag: "preset", key: "presetId", value: opts.preset},
		{flag: "input", key: "inputs", value: opts.inputs},
		{flag: "credential", key: "credentials", value: credentials},
		{flag: "credentials-file", key: "credentials", value: credentials},
		{flag: "path", key: "path", value: opts.path},
		{flag: "key-prefix", key: "keyPrefix", value: opts.keyPrefix},
		{flag: "refresh-interval", key: "refreshInterval", value: opts.refresh},
		{flag: "inject", key: "injectIntoContainers", value: opts.inject},
		{flag: "disabled", key: "enabled", value: !opts.disabled},
	}, agentScopeFields(opts.envIDs)...)...)
	if opts.definitionFile != "" {
		if opts.definitionFile == "-" && opts.credentialFile == "-" {
			return nil, errors.New("only one of --definition-file and --credentials-file can read stdin")
		}
		content, err := cmdutil.ReadInput(cmd, opts.definitionFile, "definition file")
		if err != nil {
			return nil, err
		}
		req["definition"] = string(content)
	}
	return req, nil
}

func printProviderMutation(result types.ProviderMutationResponse, message string) error {
	output.Success("%s", message)
	if result.Provider != nil {
		output.KeyValue("ID", result.Provider.ID)
		output.KeyValue("Name", result.Provider.Name)
		output.KeyValue("Kind", result.Provider.Kind)
		output.KeyValue("Scope", scopeLabel(result.Provider.AllEnvironments, result.Provider.EnvironmentIDs))
		output.KeyValue("Keys", strconv.Itoa(result.Provider.LastKeyCount))
		output.KeyValue("Last Error", result.Provider.LastError)
	}
	return nil
}

func newProvidersListCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List providers",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.Provider]{
				Method:         http.MethodGet,
				Path:           clitypes.VariableProviders(),
				FailureMessage: "failed to list providers",
				Render: func(data []types.Provider) error {
					headers := []string{"ID", "NAME", "KIND", "PRESET", "SCOPE", "ENABLED", "KEYS", "LAST FETCH", "ERROR"}
					rows := make([][]string, len(data))
					for i, item := range data {
						lastFetch := output.Time(kit.FromPtr(item.LastFetchedAt))
						rows[i] = []string{
							item.ID,
							item.Name,
							item.Kind,
							item.PresetID,
							scopeLabel(item.AllEnvironments, item.EnvironmentIDs),
							kit.Ternary(item.Enabled, "Yes", "No"),
							strconv.Itoa(item.LastKeyCount),
							lastFetch,
							item.LastError,
						}
					}
					return cmdutil.PrintTable(cmd, headers, rows, cmdutil.TableSummary{Resource: "secret providers"})
				},
			})
		},
	}
}

func newProvidersGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "get <provider>",
		Short:        "Show a provider's settings and the keys it supplies",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			provider, err := Providers.Find(cmd, c, args[0])
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Provider]{
				Method:         http.MethodGet,
				Path:           clitypes.VariableProvider(provider.ID),
				FailureMessage: "failed to get provider",
				Render: func(data types.Provider) error {
					output.Header("Secret Provider")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Name)
					output.KeyValue("Enabled", data.Enabled)
					output.KeyValue("Type", cmp.Or(data.Definition.Name, data.PresetID))
					output.KeyValue("Kind", data.Kind)
					output.KeyValue("Scope", scopeLabel(data.AllEnvironments, data.EnvironmentIDs))
					output.KeyValue("Inject", data.InjectIntoContainers)
					output.KeyValue("Path", data.Path)
					output.KeyValue("Key Prefix", data.KeyPrefix)
					output.KeyValue("Refresh Interval", cmp.Or(data.RefreshInterval, "default schedule"))
					for _, key := range slices.Sorted(maps.Keys(data.Inputs)) {
						output.KeyValue("Input", key+"="+data.Inputs[key])
					}
					output.KeyValue("Saved Credentials", data.CredentialKeys)
					output.KeyValue("Last Fetch", data.LastFetchedAt)
					output.KeyValue("Last Error", data.LastError)
					output.KeyValue("Keys", data.LastKeys)
					output.KeyValue("Skipped Keys", kit.Ternary(data.LastSkippedKeyCount > 0, strconv.Itoa(data.LastSkippedKeyCount), ""))
					return nil
				},
			})
		},
	}
}

func newProvidersValidateCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "validate <file>",
		Short:        "Check a custom provider definition without saving it",
		Long:         "Check a custom provider definition YAML file, or stdin when the file is -, and list the inputs and credentials it asks for (* marks required ones).",
		Example:      "  arcane-cli secrets providers validate ./my-provider.yaml",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			definition, err := cmdutil.ReadInput(cmd, args[0], "definition file")
			if err != nil {
				return err
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ProviderDefinition]{
				Method:         http.MethodPost,
				Path:           clitypes.VariableProvidersValidate(),
				Body:           types.ProviderValidateInput{Definition: string(definition)},
				FailureMessage: "the provider definition is not valid",
				Render: func(data types.ProviderDefinition) error {
					output.Success("The provider definition %s is valid", data.Name)
					output.KeyValue("Kind", data.Kind)
					output.KeyValue("Inputs", fieldList(data.Inputs))
					output.KeyValue("Credentials", fieldList(data.Credentials))
					output.KeyValue("Path Required", data.PathRequired)
					return nil
				},
			})
		},
	}
}

func newProvidersPresetsCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "presets",
		Short:        "List built-in provider presets (* marks required fields)",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.ProviderPreset]{
				Method:         http.MethodGet,
				Path:           clitypes.VariableProviderPresets(),
				FailureMessage: "failed to list provider presets",
				Render: func(data []types.ProviderPreset) error {
					headers := []string{"ID", "NAME", "KIND", "INPUTS", "CREDENTIALS"}
					rows := make([][]string, len(data))
					for i, preset := range data {
						rows[i] = []string{
							preset.Definition.ID,
							preset.Definition.Name,
							preset.Definition.Kind,
							fieldList(preset.Definition.Inputs),
							fieldList(preset.Definition.Credentials),
						}
					}
					return cmdutil.PrintTable(cmd, headers, rows, cmdutil.TableSummary{Resource: "provider presets"})
				},
			})
		},
	}
}

func fieldList(fields []types.ProviderField) string {
	names := make([]string, 0, len(fields))
	for _, field := range fields {
		names = append(names, kit.Ternary(field.Required, field.Key+"*", field.Key))
	}
	return strings.Join(names, ", ")
}

func newProvidersCreateCmd() *cobra.Command {
	var opts providerFlags
	command := &cobra.Command{
		Use:          "create",
		Short:        "Create a provider",
		Example:      `  arcane-cli secrets providers create --name doppler --preset doppler --input project=shop --credentials-file ./doppler.env`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := providerRequest(cmd, opts)
			if err != nil {
				return err
			}
			if !cmd.Flags().Changed("agent") {
				req["allEnvironments"] = true
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ProviderMutationResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.VariableProviders(),
				FailureMessage: "failed to create provider",
				Body:           req,
				Render: func(data types.ProviderMutationResponse) error {
					return printProviderMutation(data, fmt.Sprintf("Provider %s created", opts.name))
				},
			})
		},
	}
	bindProviderFlags(command, &opts)
	// "name" is registered by bindProviderFlags.
	_ = command.MarkFlagRequired("name")
	return command
}

func newProvidersUpdateCmd() *cobra.Command {
	var opts providerFlags
	command := &cobra.Command{
		Use:          "update <provider>",
		Short:        "Update a provider",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := providerRequest(cmd, opts)
			if err != nil {
				return err
			}
			if len(req) == 0 {
				return errors.New("nothing to change; pass at least one setting, such as --path")
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			provider, err := Providers.Find(cmd, c, args[0])
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ProviderMutationResponse]{
				Method:         http.MethodPatch,
				Path:           clitypes.VariableProvider(provider.ID),
				FailureMessage: "failed to update provider",
				Body:           req,
				Render: func(data types.ProviderMutationResponse) error {
					return printProviderMutation(data, "Provider "+cmp.Or(kit.FromPtr(data.Provider).Name, provider.Name)+" updated")
				},
			})
		},
	}
	bindProviderFlags(command, &opts)
	return command
}

func newProvidersDeleteCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	command := &cobra.Command{
		Use:          "delete <provider>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete a provider",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			provider, err := Providers.Find(cmd, c, args[0])
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Delete provider %s with its saved credentials? Projects no longer get the keys it supplies.", provider.Name),
				Path:           clitypes.VariableProvider(provider.ID),
				FailureMessage: "failed to delete provider",
				SuccessMessage: fmt.Sprintf("Provider %s deleted", provider.Name),
			})
		},
	}
	command.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return command
}

func newProvidersRefreshCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "refresh <provider>",
		Short:        "Fetch a provider now and re-sync variables",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			provider, err := Providers.Find(cmd, c, args[0])
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ProviderMutationResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.VariableProviderRefresh(provider.ID),
				FailureMessage: "failed to refresh provider",
				Render: func(data types.ProviderMutationResponse) error {
					return printProviderMutation(data, "Provider "+cmp.Or(kit.FromPtr(data.Provider).Name, provider.Name)+" refreshed")
				},
			})
		},
	}
}

func newProvidersTestCmd() *cobra.Command {
	var opts providerFlags
	var id string
	command := &cobra.Command{
		Use:          "test",
		Short:        "Test a saved or unsaved provider (prints key names only)",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := providerRequest(cmd, opts)
			if err != nil {
				return err
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			if id != "" {
				provider, findErr := Providers.Find(cmd, c, id)
				if findErr != nil {
					return findErr
				}
				req["id"] = provider.ID
			}
			result, err := c.DoEnvelope[types.ProviderTestResult](cmd.Context(), http.MethodPost, clitypes.VariableProvidersTest(), req)
			if err != nil {
				return fmt.Errorf("failed to test provider: %w", err)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				if printErr := cmdutil.PrintJSON(result.Data); printErr != nil {
					return printErr
				}
			}
			if !result.Data.Success {
				return fmt.Errorf("provider test failed: %s", result.Data.Error)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return nil
			}
			output.Success("Provider returned %s (%d skipped)", output.Count(result.Data.KeyCount, "keys"), result.Data.SkippedKeyCount)
			for _, key := range result.Data.Keys {
				if writeErr := output.PrintText("  " + key + "\n"); writeErr != nil {
					return writeErr
				}
			}
			return nil
		},
	}
	bindProviderFlags(command, &opts)
	command.Flags().StringVar(&id, "id", "", "Saved provider, by ID or name, to test; other flags override its stored values")
	return command
}
