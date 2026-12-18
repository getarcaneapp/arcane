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
	"time"

	"github.com/ofkm/cli"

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

func newProvidersCmd() *cli.Command {
	command := &cli.Command{
		Name:     "providers",
		Aliases:  []string{"provider"},
		Synopsis: "Manage external secret providers",
		Commands: cli.Commands{
			newProvidersListCmd(),
			newProvidersPresetsCmd(),
			newProvidersCreateCmd(),
			newProvidersUpdateCmd(),
			newProvidersDeleteCmd(),
			newProvidersRefreshCmd(),
			newProvidersTestCmd(),
		},
	}
	return command
}

func providerFlagSet(nameRequired bool) cli.Flags {
	return cli.Flags{
		cli.Flag[string]{Name: "name", Usage: "Provider name", Required: nameRequired},
		cli.Flag[string]{Name: "preset", Usage: "Preset ID (see 'secrets providers presets')"},
		cli.Flag[string]{Name: "definition-file", Usage: "Custom definition YAML file; overrides --preset"},
		cli.Flag[[]string]{Name: "input", Usage: "Input value as key=value (repeatable)"},
		cli.Flag[[]string]{Name: "credential", Usage: "Credential value as key=value (repeatable; an empty value clears the key on update)"},
		cli.Flag[string]{Name: "credentials-file", Usage: "File of KEY=VALUE credential lines (use - for stdin); --credential overrides its keys"},
		cli.Flag[string]{Name: "path", Usage: "Path passed to the definition"},
		cli.Flag[string]{Name: "key-prefix", Usage: "Prefix added to every key"},
		cli.Flag[[]string]{Name: "agent", Usage: "Agent ID to scope the provider to (repeatable; pass \"all\" for every agent)"},
		cli.Flag[bool]{Name: "inject", Usage: "Inject the keys into every container's environment"},
		cli.Flag[bool]{Name: "disabled", Usage: "Keep the provider disabled"},
	}
}

func providerRequest(cmd *cli.Context) (map[string]any, error) {
	inputs, inputsErr := cmdutil.KeyValues(cmd.Flag[[]string]("input"))
	if inputsErr != nil {
		return nil, inputsErr
	}
	flagCredentials, credentialsErr := cmdutil.KeyValues(cmd.Flag[[]string]("credential"))
	if credentialsErr != nil {
		return nil, credentialsErr
	}
	opts := providerFlags{
		inputs:         inputs,
		credentials:    flagCredentials,
		name:           cmd.Flag[string]("name"),
		preset:         cmd.Flag[string]("preset"),
		definitionFile: cmd.Flag[string]("definition-file"),
		credentialFile: cmd.Flag[string]("credentials-file"),
		path:           cmd.Flag[string]("path"),
		keyPrefix:      cmd.Flag[string]("key-prefix"),
		envIDs:         cmd.Flag[[]string]("agent"),
		inject:         cmd.Flag[bool]("inject"),
		disabled:       cmd.Flag[bool]("disabled"),
	}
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

func readCredentialFile(cmd *cli.Context, path string) ([]byte, error) {
	if path == "-" {
		content, err := output.ReadWithContext(cmd.Ctx, os.Stdin, io.ReadAll)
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
		output.KeyValue("Last error", cmp.Or(result.Provider.LastError, "-"))
	}
	return nil
}

func newProvidersListCmd() *cli.Command {
	return &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List providers",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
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
						lastFetch := "-"
						if item.LastFetchedAt != nil {
							lastFetch = item.LastFetchedAt.Format(time.RFC3339)
						}
						rows[i] = []string{
							item.ID,
							item.Name,
							item.Kind,
							cmp.Or(item.PresetID, "-"),
							scopeLabel(item.AllEnvironments, item.EnvironmentIDs),
							strconv.FormatBool(item.Enabled),
							strconv.Itoa(item.LastKeyCount),
							lastFetch,
							cmp.Or(item.LastError, "-"),
						}
					}
					return output.Table(headers, rows)
				},
			})
		},
	}
}

func newProvidersPresetsCmd() *cli.Command {
	return &cli.Command{
		Name:     "presets",
		Synopsis: "List built-in provider presets",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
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
	return cmp.Or(strings.Join(names, ","), "-")
}

func newProvidersCreateCmd() *cli.Command {
	command := &cli.Command{
		Name:     "create",
		Synopsis: "Create a provider",
		Flags:    providerFlagSet(true),
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			req, err := providerRequest(cmd)
			if err != nil {
				return err
			}
			if !cmd.Flags.IsSet("agent") {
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
					return printProviderMutation(data, fmt.Sprintf("Provider %s created", cmd.Flag[string]("name")))
				},
			})
		},
	}
	return command
}

func newProvidersUpdateCmd() *cli.Command {
	command := &cli.Command{
		Name:     "update",
		Synopsis: "Update a provider",
		Usage:    "<id>",
		Flags:    providerFlagSet(false),
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			req, err := providerRequest(cmd)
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
				Path:           clitypes.VariableProvider(cmd.Args[0]),
				FailureMessage: "failed to update provider",
				Body:           req,
				Render: func(data types.ProviderMutationResponse) error {
					return printProviderMutation(data, "Provider updated")
				},
			})
		},
	}
	return command
}

func newProvidersDeleteCmd() *cli.Command {
	command := &cli.Command{
		Name:     "delete",
		Aliases:  []string{"rm", "remove"},
		Synopsis: "Delete a provider",
		Usage:    "<id>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Skip the confirmation prompt"},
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
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Are you sure you want to delete provider %s?", cmd.Args[0]),
				Path:           clitypes.VariableProvider(cmd.Args[0]),
				FailureMessage: "failed to delete provider",
				SuccessMessage: "Provider deleted",
			})
		},
	}
	return command
}

func newProvidersRefreshCmd() *cli.Command {
	return &cli.Command{
		Name:     "refresh",
		Synopsis: "Fetch a provider now and re-sync variables",
		Usage:    "<id>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ProviderMutationResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.VariableProviderRefresh(cmd.Args[0]),
				FailureMessage: "failed to refresh provider",
				Render: func(data types.ProviderMutationResponse) error {
					return printProviderMutation(data, "Provider refreshed")
				},
			})
		},
	}
}

func newProvidersTestCmd() *cli.Command {
	command := &cli.Command{
		Name:     "test",
		Synopsis: "Test a saved or unsaved provider (prints key names only)",
		Flags: append(cli.Flags{
			cli.Flag[string]{Name: "id", Usage: "Saved provider to test; other flags override its stored values"},
		}, providerFlagSet(false)...),
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			id := cmd.Flag[string]("id")

			req, err := providerRequest(cmd)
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
			result, err := c.DoEnvelope[types.ProviderTestResult](cmd.Ctx, http.MethodPost, clitypes.VariableProvidersTest(), req)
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
				if _, writeErr := fmt.Fprintln(output.Stdout(), key); writeErr != nil {
					return writeErr
				}
			}
			return nil
		},
	}
	return command
}
