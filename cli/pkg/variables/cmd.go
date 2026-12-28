package variables

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/internal/runtime"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	flagField struct {
		value any
		flag  string
		key   string
	}

	variableFlags struct {
		key       string
		value     string
		valueFile string
		envIDs    []string
		secret    bool
		inject    bool
	}
)

func bindVariableFlags(command *cobra.Command, opts *variableFlags, resource, agentUsage string) {
	command.Flags().StringVar(&opts.key, "key", "", "Environment variable key")
	command.Flags().StringVar(&opts.value, "value", "", kit.Ternary(
		resource == "secret",
		"Secret value; other users can see it in the process list, so prefer --value-file",
		"Environment variable value",
	))
	command.Flags().StringVar(&opts.valueFile, "value-file", "", "File with the value (- for stdin); a line break at its end is dropped")
	command.MarkFlagsMutuallyExclusive("value", "value-file")
	if resource == "variable" {
		command.Flags().BoolVar(&opts.secret, "secret", false, "Store the value as a secret")
	}
	command.Flags().BoolVar(&opts.inject, "inject", false, "Inject the variable into every container's environment (otherwise it is only available for ${VAR} interpolation)")
	command.Flags().StringArrayVar(&opts.envIDs, "agent", nil, agentUsage)
}

func (o *variableFlags) read(cmd *cobra.Command, required bool) error {
	if o.valueFile == "" && (!required || cmd.Flags().Changed("value")) {
		return nil
	}
	value, err := cmdutil.ReadSecret(cmd, o.valueFile, "Value", "value-file")
	o.value = value
	return err
}

func manualVariables(resource string) cmdutil.NamedResource[types.GlobalVariable] {
	return cmdutil.NamedResource[types.GlobalVariable]{
		Identify: func(item types.GlobalVariable) (string, string) {
			if resource == "secret" && !item.IsSecret {
				return "", ""
			}
			return item.ID, item.Key
		},
		Singular: resource,
		Plural:   resource + "s",
		ListPath: clitypes.Variables(),
		ListCmd:  "arcane-cli " + resource + "s list",
	}
}

func changedFlagFields(cmd *cobra.Command, fields ...flagField) map[string]any {
	req := make(map[string]any, len(fields))
	for _, field := range fields {
		if cmd.Flags().Changed(field.flag) {
			req[field.key] = field.value
		}
	}
	return req
}

func resolveAgents(cmd *cobra.Command, agents []string) error {
	app, ok := runtime.From(cmd.Context())
	if !ok || slices.Equal(agents, []string{"all"}) {
		return nil
	}
	for i, agent := range agents {
		id, err := app.AgentID(cmd.Context(), agent)
		if err != nil {
			return err
		}
		agents[i] = id
	}
	return nil
}

func agentScopeFields(envIDs []string) []flagField {
	all := slices.Equal(envIDs, []string{"all"})
	return []flagField{
		{flag: "agent", key: "allEnvironments", value: all},
		{flag: "agent", key: "environmentIds", value: kit.Ternary(all, nil, envIDs)},
	}
}

func Command() *cobra.Command {
	command := &cobra.Command{
		Annotations: map[string]string{"arcane:scope": cmdutil.ScopeGlobal},
		Use:         "variables",
		Aliases:     []string{"variable", "vars"},
		Short:       "Manage global variables",
	}
	command.AddCommand(newListCmd(), newCreateCmd("variable"), newUpdateCmd("variable"), newDeleteCmd("variable"), newSyncCmd())
	return command
}

func scopeLabel(allEnvironments bool, envIDs []string) string {
	if allEnvironments {
		return "all agents"
	}
	return cmp.Or(strings.Join(envIDs, ", "), "no agents")
}

func printMutationResult(result types.GlobalVariableMutationResponse, message string) error {
	output.Success("%s", message)
	if result.Variable != nil {
		output.KeyValue("ID", result.Variable.ID)
		output.KeyValue("Key", result.Variable.Key)
		output.KeyValue("Secret", result.Variable.IsSecret)
		output.KeyValue("Inject", result.Variable.InjectIntoContainers)
		output.KeyValue("Scope", scopeLabel(result.Variable.AllEnvironments, result.Variable.EnvironmentIDs))
	}
	return nil
}

func newListCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List plain variables (use 'secrets list' for secrets)",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			result, err := c.GetJSON[[]types.GlobalVariable](cmd.Context(), clitypes.Variables())
			if err != nil {
				return fmt.Errorf("failed to list variables: %w", err)
			}
			data := slices.DeleteFunc(result.Data, func(v types.GlobalVariable) bool { return v.IsSecret })
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(data)
			}
			rows := make([][]string, len(data))
			for i, v := range data {
				rows[i] = []string{v.ID, v.Key, scopeLabel(v.AllEnvironments, v.EnvironmentIDs), kit.Ternary(v.InjectIntoContainers, "Yes", "No"), v.Value}
			}
			return cmdutil.PrintTable(cmd, []string{"ID", "KEY", "SCOPE", "INJECT", "VALUE"}, rows, cmdutil.TableSummary{Resource: "variables", Total: int64(len(data))})
		},
	}
}

func newCreateCmd(resource string) *cobra.Command {
	var opts variableFlags
	command := &cobra.Command{
		Use:   "create",
		Short: "Create a global " + resource,
		Example: kit.Ternary(
			resource == "secret",
			"  arcane-cli secrets create --key DB_PASSWORD\n  arcane-cli secrets create --key DB_PASSWORD --value-file ./password.txt",
			"  arcane-cli variables create --key API_URL --value https://api.example.com",
		),
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := opts.read(cmd, resource == "secret" || opts.secret); err != nil {
				return err
			}
			if err := resolveAgents(cmd, opts.envIDs); err != nil {
				return err
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			req := types.GlobalVariable{
				Key:                  opts.key,
				Value:                opts.value,
				IsSecret:             resource == "secret" || opts.secret,
				AllEnvironments:      len(opts.envIDs) == 0,
				InjectIntoContainers: opts.inject,
				EnvironmentIDs:       opts.envIDs,
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.GlobalVariableMutationResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.Variables(),
				FailureMessage: "failed to create " + resource,
				Body:           req,
				Render: func(data types.GlobalVariableMutationResponse) error {
					return printMutationResult(data, strings.ToUpper(resource[:1])+resource[1:]+" "+opts.key+" created")
				},
			})
		},
	}
	bindVariableFlags(command, &opts, resource, "Agent to scope the "+resource+" to, by name or ID (repeatable; default: all agents)")
	// "key" is registered by bindVariableFlags.
	_ = command.MarkFlagRequired("key")
	return command
}

func newUpdateCmd(resource string) *cobra.Command {
	var opts variableFlags
	command := &cobra.Command{
		Use:          "update <id|key>",
		Short:        "Update a global " + resource,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := opts.read(cmd, false); err != nil {
				return err
			}
			if err := resolveAgents(cmd, opts.envIDs); err != nil {
				return err
			}
			req := changedFlagFields(cmd, append([]flagField{
				{flag: "key", key: "key", value: opts.key},
				{flag: "value", key: "value", value: opts.value},
				{flag: "value-file", key: "value", value: opts.value},
				{flag: "secret", key: "isSecret", value: opts.secret},
				{flag: "inject", key: "injectIntoContainers", value: opts.inject},
			}, agentScopeFields(opts.envIDs)...)...)
			if len(req) == 0 {
				return errors.New("nothing to change; pass at least one setting, such as --value")
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			variable, err := manualVariables(resource).Find(cmd, c, args[0])
			if err != nil {
				return err
			}
			if resource == "secret" {
				req["isSecret"] = true
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.GlobalVariableMutationResponse]{
				Method:         http.MethodPatch,
				Path:           clitypes.Variable(variable.ID),
				FailureMessage: "failed to update " + resource,
				Body:           req,
				Render: func(data types.GlobalVariableMutationResponse) error {
					return printMutationResult(data, strings.ToUpper(resource[:1])+resource[1:]+" "+cmp.Or(kit.FromPtr(data.Variable).Key, variable.Key)+" updated")
				},
			})
		},
	}
	bindVariableFlags(command, &opts, resource, "Agent to scope the "+resource+" to, by name or ID (repeatable; pass \"all\" for every agent)")
	return command
}

func newDeleteCmd(resource string) *cobra.Command {
	var opts struct {
		force bool
	}
	command := &cobra.Command{
		Use:          "delete <id|key>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete a global " + resource,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			variable, err := manualVariables(resource).Find(cmd, c, args[0])
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Delete %s %s? Its value is lost, and projects that use it no longer get it on their next deploy.", resource, variable.Key),
				Path:           clitypes.Variable(variable.ID),
				FailureMessage: "failed to delete " + resource,
				SuccessMessage: strings.ToUpper(resource[:1]) + resource[1:] + " " + variable.Key + " deleted",
			})
		},
	}
	command.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return command
}

func newSyncCmd() *cobra.Command {
	var opts struct {
		syncStatus bool
	}
	command := &cobra.Command{
		Use:          "sync",
		Short:        "Send global variables to every agent",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			method, failureMessage := http.MethodPost, "failed to sync variables"
			if opts.syncStatus {
				method, failureMessage = http.MethodGet, "failed to get variable sync status"
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.EnvironmentSyncStatus]{
				Method:         method,
				Path:           clitypes.VariablesSync(),
				FailureMessage: failureMessage,
				Render: func(data []types.EnvironmentSyncStatus) error {
					headers := []string{"AGENT", "STATUS", "LAST SYNCED", "ERROR"}
					names := map[string]string{}
					if app, ok := runtime.From(cmd.Context()); ok {
						agents, _ := app.Agents(cmd.Context())
						for _, agent := range agents {
							names[agent.ID] = agent.Name
						}
					}
					rows := make([][]string, len(data))
					for i, status := range data {
						lastSynced := output.Time(kit.FromPtr(status.LastSyncedAt))
						rows[i] = []string{
							cmp.Or(status.EnvironmentName, names[status.EnvironmentID], status.EnvironmentID),
							status.Status,
							lastSynced,
							status.Error,
						}
					}
					return cmdutil.PrintTable(cmd, headers, rows, cmdutil.TableSummary{Resource: "synced agents"})
				},
			})
		},
	}
	command.Flags().BoolVar(&opts.syncStatus, "status", false, "Show the last sync result per agent instead of triggering a sync")
	return command
}
