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
		key    string
		value  string
		envIDs []string
		secret bool
		inject bool
	}
)

func bindVariableFlags(command *cobra.Command, opts *variableFlags, resource, agentUsage string) {
	command.Flags().StringVar(&opts.key, "key", "", "Environment variable key")
	command.Flags().StringVar(&opts.value, "value", "", "Environment variable value")
	if resource == "variable" {
		command.Flags().BoolVar(&opts.secret, "secret", false, "Store the value as a secret")
	}
	command.Flags().BoolVar(&opts.inject, "inject", false, "Inject the variable into every container's environment (otherwise it is only available for ${VAR} interpolation)")
	command.Flags().StringArrayVar(&opts.envIDs, "agent", nil, agentUsage)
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
		Use:          "create",
		Short:        "Create a global " + resource,
		Example:      "  arcane-cli " + resource + "s create --key " + kit.Ternary(resource == "secret", "DB_PASSWORD --value change-me", "API_URL --value https://api.example.com"),
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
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
					return printMutationResult(data, fmt.Sprintf("Created %s %s", resource, opts.key))
				},
			})
		},
	}
	bindVariableFlags(command, &opts, resource, "Agent ID to scope the "+resource+" to (repeatable; default: all agents)")
	// "key" is registered by bindVariableFlags.
	_ = command.MarkFlagRequired("key")
	return command
}

func newUpdateCmd(resource string) *cobra.Command {
	var opts variableFlags
	command := &cobra.Command{
		Use:          "update <id>",
		Short:        "Update a global " + resource,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			req := changedFlagFields(cmd, append([]flagField{
				{flag: "key", key: "key", value: opts.key},
				{flag: "value", key: "value", value: opts.value},
				{flag: "secret", key: "isSecret", value: opts.secret},
				{flag: "inject", key: "injectIntoContainers", value: opts.inject},
			}, agentScopeFields(opts.envIDs)...)...)
			if len(req) == 0 {
				return errors.New("no updates provided (set at least one flag)")
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			if resource == "secret" {
				if lookupErr := requireManualSecret(cmd, c, args[0]); lookupErr != nil {
					return lookupErr
				}
				req["isSecret"] = true
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.GlobalVariableMutationResponse]{
				Method:         http.MethodPatch,
				Path:           clitypes.Variable(args[0]),
				FailureMessage: "failed to update " + resource,
				Body:           req,
				Render: func(data types.GlobalVariableMutationResponse) error {
					return printMutationResult(data, "Updated "+resource+" "+cmp.Or(kit.FromPtr(data.Variable).Key, args[0]))
				},
			})
		},
	}
	bindVariableFlags(command, &opts, resource, "Agent ID to scope the "+resource+" to (repeatable; pass \"all\" for every agent)")
	return command
}

func newDeleteCmd(resource string) *cobra.Command {
	var opts struct {
		force bool
	}
	command := &cobra.Command{
		Use:          "delete <id>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete a global " + resource,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			if resource == "secret" {
				if lookupErr := requireManualSecret(cmd, c, args[0]); lookupErr != nil {
					return lookupErr
				}
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Are you sure you want to delete %s %s?", resource, args[0]),
				Path:           clitypes.Variable(args[0]),
				FailureMessage: "failed to delete " + resource,
				SuccessMessage: "Deleted " + resource + " " + args[0],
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
					headers := []string{"AGENT ID", "NAME", "STATUS", "LAST SYNCED", "ERROR"}
					rows := make([][]string, len(data))
					for i, status := range data {
						lastSynced := output.Time(kit.FromPtr(status.LastSyncedAt))
						rows[i] = []string{
							status.EnvironmentID,
							status.EnvironmentName,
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
