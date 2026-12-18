package variables

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/ofkm/cli"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type secretRow struct {
	ID                   string   `json:"id,omitempty"`
	Key                  string   `json:"key"`
	Provider             string   `json:"provider"`
	ProviderID           string   `json:"providerId,omitempty"`
	EnvironmentIDs       []string `json:"environmentIds"`
	AllEnvironments      bool     `json:"allEnvironments"`
	InjectIntoContainers bool     `json:"injectIntoContainers"`
}

func SecretsCommand() *cli.Command {
	command := &cli.Command{
		Name:     "secrets",
		Aliases:  []string{"secret"},
		Synopsis: "Manage manual secrets and external secret providers",
		Commands: cli.Commands{&cli.Command{
			Name:     "list",
			Aliases:  []string{"ls"},
			Synopsis: "List manual secrets and keys from enabled providers without values",
			Before:   cmdutil.NoArgs,
			Run:      listSecrets,
		}, newCreateCmd("secret"), newUpdateCmd("secret"), newDeleteCmd("secret"), newProvidersCmd()},
	}
	cmdutil.SetScope(cmdutil.ScopeGlobal, command)
	return command
}

func requireManualSecret(cmd *cli.Context, c *client.Client, id string) error {
	variables, err := c.GetJSON[[]types.GlobalVariable](cmd.Ctx, clitypes.Variables())
	if err != nil {
		return fmt.Errorf("failed to look up manual secret: %w", err)
	}
	for _, v := range variables.Data {
		if v.ID == id && v.IsSecret {
			return nil
		}
	}
	return fmt.Errorf("manual secret %q not found; manage external keys through their provider", id)
}

func listSecrets(cmd *cli.Context) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}
	// Manual and provider lists have independent permissions.
	variables, varsErr := c.GetJSON[[]types.GlobalVariable](cmd.Ctx, clitypes.Variables())
	if status, ok := errors.AsType[*client.StatusError](varsErr); varsErr != nil && (!ok || status.StatusCode != http.StatusForbidden) {
		return fmt.Errorf("failed to list manual secrets: %w", varsErr)
	}
	providers, err := c.GetJSON[[]types.Provider](cmd.Ctx, clitypes.VariableProviders())
	if status, ok := errors.AsType[*client.StatusError](err); err != nil && (varsErr != nil || !ok || status.StatusCode != http.StatusForbidden) {
		return fmt.Errorf("failed to list providers: %w", err)
	}
	var secrets []secretRow
	if varsErr == nil {
		for _, v := range variables.Data {
			if v.IsSecret {
				secrets = append(secrets, secretRow{ //exhaustruct:enforce
					ID: v.ID, Key: v.Key, Provider: "Manual", ProviderID: "",
					EnvironmentIDs: v.EnvironmentIDs, AllEnvironments: v.AllEnvironments, InjectIntoContainers: v.InjectIntoContainers,
				})
			}
		}
	}
	if err == nil {
		for _, p := range providers.Data {
			if !p.Enabled {
				continue
			}
			for _, key := range p.LastKeys {
				secrets = append(secrets, secretRow{ //exhaustruct:enforce
					ID: "", Key: key, Provider: p.Name, ProviderID: p.ID,
					EnvironmentIDs: p.EnvironmentIDs, AllEnvironments: p.AllEnvironments, InjectIntoContainers: p.InjectIntoContainers,
				})
			}
		}
	}
	if cmdutil.JSONOutputEnabled(cmd) {
		return cmdutil.PrintJSON(secrets)
	}
	rows := make([][]string, len(secrets))
	for i, s := range secrets {
		rows[i] = []string{s.ID, s.Key, s.Provider, scopeLabel(s.AllEnvironments, s.EnvironmentIDs), strconv.FormatBool(s.InjectIntoContainers)}
	}
	return cmdutil.PrintTable(cmd, []string{"ID", "KEY", "PROVIDER", "SCOPE", "INJECT"}, rows, cmdutil.TableSummary{Resource: "secrets", Total: int64(len(rows))})
}
