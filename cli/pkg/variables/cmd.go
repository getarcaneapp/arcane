package variables

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"slices"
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

func variableFlagSet(resource, agentUsage string, keyRequired bool) cli.Flags {
	flags := cli.Flags{
		cli.Flag[string]{Name: "key", Usage: "Environment variable key", Required: keyRequired},
		cli.Flag[string]{Name: "value", Usage: "Environment variable value"},
	}
	if resource == "variable" {
		flags = append(flags, cli.Flag[bool]{Name: "secret", Usage: "Store the value as a secret"})
	}
	return append(flags,
		cli.Flag[bool]{Name: "inject", Usage: "Inject the variable into every container's environment (otherwise it is only available for ${VAR} interpolation)"},
		cli.Flag[[]string]{Name: "agent", Usage: agentUsage},
	)
}

func readVariableFlags(cmd *cli.Context) variableFlags {
	return variableFlags{
		key:    cmd.Flag[string]("key"),
		value:  cmd.Flag[string]("value"),
		envIDs: cmd.Flag[[]string]("agent"),
		secret: cmd.Flag[bool]("secret"),
		inject: cmd.Flag[bool]("inject"),
	}
}

func changedFlagFields(cmd *cli.Context, fields ...flagField) map[string]any {
	req := make(map[string]any, len(fields))
	for _, field := range fields {
		if cmd.Flags.IsSet(field.flag) {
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

func Command() *cli.Command {
	command := &cli.Command{
		Name:     "variables",
		Aliases:  []string{"variable", "vars"},
		Synopsis: "Manage global variables",
		Commands: cli.Commands{
			newListCmd(),
			newCreateCmd("variable"),
			newUpdateCmd("variable"),
			newDeleteCmd("variable"),
			newSyncCmd(),
		},
	}
	cmdutil.SetScope(cmdutil.ScopeGlobal, command)
	return command
}

func scopeLabel(allEnvironments bool, envIDs []string) string {
	if allEnvironments {
		return "all agents"
	}
	return cmp.Or(strings.Join(envIDs, ","), "-")
}

func printMutationResult(result types.GlobalVariableMutationResponse, message string) error {
	output.Success("%s", message)
	if result.Variable != nil {
		output.KeyValue("ID", result.Variable.ID)
		output.KeyValue("Key", result.Variable.Key)
		output.KeyValue("Secret", strconv.FormatBool(result.Variable.IsSecret))
		output.KeyValue("Inject", strconv.FormatBool(result.Variable.InjectIntoContainers))
		output.KeyValue("Scope", scopeLabel(result.Variable.AllEnvironments, result.Variable.EnvironmentIDs))
	}
	return nil
}

func newListCmd() *cli.Command {
	return &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List plain variables (use 'secrets list' for secrets)",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			result, err := c.GetJSON[[]types.GlobalVariable](cmd.Ctx, clitypes.Variables())
			if err != nil {
				return fmt.Errorf("failed to list variables: %w", err)
			}
			data := slices.DeleteFunc(result.Data, func(v types.GlobalVariable) bool { return v.IsSecret })
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(data)
			}
			rows := make([][]string, len(data))
			for i, v := range data {
				rows[i] = []string{v.ID, v.Key, scopeLabel(v.AllEnvironments, v.EnvironmentIDs), strconv.FormatBool(v.InjectIntoContainers), v.Value}
			}
			return cmdutil.PrintTable(cmd, []string{"ID", "KEY", "SCOPE", "INJECT", "VALUE"}, rows, cmdutil.TableSummary{Resource: "variables", Total: int64(len(data))})
		},
	}
}

func newCreateCmd(resource string) *cli.Command {
	return &cli.Command{
		Name:     "create",
		Synopsis: "Create a global " + resource,
		Flags:    variableFlagSet(resource, "Agent ID to scope the "+resource+" to (repeatable; default: all agents)", true),
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := readVariableFlags(cmd)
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
}

func newUpdateCmd(resource string) *cli.Command {
	return &cli.Command{
		Name:     "update",
		Synopsis: "Update a global " + resource,
		Usage:    "<id>",
		Flags:    variableFlagSet(resource, "Agent ID to scope the "+resource+" to (repeatable; pass \"all\" for every agent)", false),
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := readVariableFlags(cmd)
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
				if lookupErr := requireManualSecret(cmd, c, cmd.Args[0]); lookupErr != nil {
					return lookupErr
				}
				req["isSecret"] = true
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.GlobalVariableMutationResponse]{
				Method:         http.MethodPatch,
				Path:           clitypes.Variable(cmd.Args[0]),
				FailureMessage: "failed to update " + resource,
				Body:           req,
				Render: func(data types.GlobalVariableMutationResponse) error {
					return printMutationResult(data, "Updated "+resource+" successfully")
				},
			})
		},
	}
}

func newDeleteCmd(resource string) *cli.Command {
	command := &cli.Command{
		Name:     "delete",
		Aliases:  []string{"rm", "remove"},
		Synopsis: "Delete a global " + resource,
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
			if resource == "secret" {
				if lookupErr := requireManualSecret(cmd, c, cmd.Args[0]); lookupErr != nil {
					return lookupErr
				}
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Are you sure you want to delete %s %s?", resource, cmd.Args[0]),
				Path:           clitypes.Variable(cmd.Args[0]),
				FailureMessage: "failed to delete " + resource,
				SuccessMessage: "Deleted " + resource + " successfully",
			})
		},
	}
	return command
}

func newSyncCmd() *cli.Command {
	command := &cli.Command{
		Name:     "sync",
		Synopsis: "Sync global variables to every environment (--status shows the last sync result per environment)",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "status", Usage: "Show the last sync result per agent instead of triggering a sync"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				syncStatus bool
			}{
				syncStatus: cmd.Flag[bool]("status"),
			}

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
						lastSynced := "-"
						if status.LastSyncedAt != nil {
							lastSynced = status.LastSyncedAt.Format(time.RFC3339)
						}
						syncError := cmp.Or(status.Error, "-")
						rows[i] = []string{
							status.EnvironmentID,
							status.EnvironmentName,
							status.Status,
							lastSynced,
							syncError,
						}
					}
					return output.Table(headers, rows)
				},
			})
		},
	}
	return command
}
