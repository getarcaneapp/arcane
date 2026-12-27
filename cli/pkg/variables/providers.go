package variables

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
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
		envIDs         []string
		inject         bool
		disabled       bool
	}
)

func newProvidersCmd() *cobra.Command {
	command := &cobra.Command{
		Use:     "providers",
		Aliases: []string{"provider"},
		Short:   "Manage external secret providers",
	}
	command.AddCommand(newProvidersListCmd())
	command.AddCommand(newProvidersPresetsCmd())
	command.AddCommand(newProvidersCreateCmd())
	command.AddCommand(newProvidersUpdateCmd())
	command.AddCommand(newProvidersDeleteCmd())
	command.AddCommand(newProvidersRefreshCmd())
	command.AddCommand(newProvidersTestCmd())
	return command
}

func bindProviderFlags(command *cobra.Command, opts *providerFlags) {
	command.Flags().StringVar(&opts.name, "name", "", "Provider name")
	command.Flags().StringVar(&opts.preset, "preset", "", "Preset ID (see 'secrets providers presets')")
	command.Flags().StringVar(&opts.definitionFile, "definition-file", "", "Custom definition YAML file; overrides --preset")
	command.Flags().StringToStringVar(&opts.inputs, "input", nil, "Input value as key=value (repeatable)")
	command.Flags().StringToStringVar(&opts.credentials, "credential", nil, "Credential value as key=value (repeatable; an empty value clears the key on update)")
	command.Flags().StringVar(&opts.credentialFile, "credentials-file", "", "File of KEY=VALUE credential lines (use - for stdin); --credential overrides its keys")
	command.Flags().StringVar(&opts.path, "path", "", "Path passed to the definition")
	command.Flags().StringVar(&opts.keyPrefix, "key-prefix", "", "Prefix added to every key")
	command.Flags().StringArrayVar(&opts.envIDs, "agent", nil, "Agent ID to scope the provider to (repeatable; pass \"all\" for every agent)")
	command.Flags().BoolVar(&opts.inject, "inject", false, "Inject the keys into every container's environment")
	command.Flags().BoolVar(&opts.disabled, "disabled", false, "Keep the provider disabled")
}

func providerRequest(cmd *cobra.Command, opts providerFlags) (map[string]any, error) {
	credentials := map[string]string{}
	if opts.credentialFile != "" {
		content, err := readCredentialFile(cmd, opts.credentialFile)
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
		{flag: "inject", key: "injectIntoContainers", value: opts.inject},
		{flag: "disabled", key: "enabled", value: !opts.disabled},
	}, agentScopeFields(opts.envIDs)...)...)
	if opts.definitionFile != "" {
		content, err := os.ReadFile(opts.definitionFile)
		if err != nil {
			return nil, fmt.Errorf("failed to read definition file: %w", err)
		}
		req["definition"] = string(content)
	}
	return req, nil
}

func readCredentialFile(cmd *cobra.Command, path string) ([]byte, error) {
	if path == "-" {
		content, err := output.ReadWithContext(cmd.Context(), cmd.InOrStdin(), io.ReadAll)
		if err != nil {
			return nil, fmt.Errorf("failed to read credentials from stdin: %w", err)
		}
		return content, nil
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read credentials file: %w", err)
	}
	return content, nil
}

func printProviderMutation(result types.ProviderMutationResponse, message string) error {
	output.Success("%s", message)
	if result.Provider != nil {
		output.KeyValue("ID", result.Provider.ID)
		output.KeyValue("Name", result.Provider.Name)
		output.KeyValue("Kind", result.Provider.Kind)
		output.KeyValue("Scope", scopeLabel(result.Provider.AllEnvironments, result.Provider.EnvironmentIDs))
		output.KeyValue("Keys", strconv.Itoa(result.Provider.LastKeyCount))
		output.KeyValue("Last error", result.Provider.LastError)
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
					return output.Table(headers, rows)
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
		Use:          "update <id>",
		Short:        "Update a provider",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := providerRequest(cmd, opts)
			if err != nil {
				return err
			}
			if len(req) == 0 {
				return errors.New("no updates provided (set at least one flag)")
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ProviderMutationResponse]{
				Method:         http.MethodPatch,
				Path:           clitypes.VariableProvider(args[0]),
				FailureMessage: "failed to update provider",
				Body:           req,
				Render: func(data types.ProviderMutationResponse) error {
					return printProviderMutation(data, "Provider "+cmp.Or(kit.FromPtr(data.Provider).Name, args[0])+" updated")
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
		Use:          "delete <id>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete a provider",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Are you sure you want to delete provider %s?", args[0]),
				Path:           clitypes.VariableProvider(args[0]),
				FailureMessage: "failed to delete provider",
				SuccessMessage: fmt.Sprintf("Provider %s deleted", args[0]),
			})
		},
	}
	command.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return command
}

func newProvidersRefreshCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "refresh <id>",
		Short:        "Fetch a provider now and re-sync variables",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ProviderMutationResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.VariableProviderRefresh(args[0]),
				FailureMessage: "failed to refresh provider",
				Render: func(data types.ProviderMutationResponse) error {
					return printProviderMutation(data, "Provider "+cmp.Or(kit.FromPtr(data.Provider).Name, args[0])+" refreshed")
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
			if id != "" {
				req["id"] = id
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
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
			output.Success("Provider returned %d keys (%d skipped)", result.Data.KeyCount, result.Data.SkippedKeyCount)
			for _, key := range result.Data.Keys {
				if _, writeErr := fmt.Fprintf(output.Stdout(), "  %s\n", key); writeErr != nil {
					return writeErr
				}
			}
			return nil
		},
	}
	bindProviderFlags(command, &opts)
	command.Flags().StringVar(&id, "id", "", "Saved provider to test; other flags override its stored values")
	return command
}
