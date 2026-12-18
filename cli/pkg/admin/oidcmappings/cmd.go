package oidcmappings

import (
	"fmt"
	"net/http"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/help"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func Command() *cli.Command {
	command := &cli.Command{
		Name:     "oidc",
		Aliases:  []string{"oidc-mappings", "oidc-mapping"},
		Synopsis: "Manage OIDC group → role mappings",
		Help: "Manage OIDC group → role mappings. On every OIDC login, Arcane looks up the user's groups claim and applies " +
			"the matching mappings as source='oidc' role assignments. The groups claim itself is configured via the " +
			"oidcGroupsClaim setting (default `groups`).",
		Commands: cli.Commands{
			newListCmd(),
			newCreateCmd(),
			newUpdateCmd(),
			newDeleteCmd(),
		},
	}
	return command
}

func newListCmd() *cli.Command {
	return &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List OIDC role mappings",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.OidcRoleMapping]{
				Method:         http.MethodGet,
				Path:           clitypes.OidcRoleMappings(),
				FailureMessage: "failed to list OIDC mappings",
				Render: func(data []types.OidcRoleMapping) error {
					if len(data) == 0 {
						output.Info("No OIDC role mappings configured")
						return nil
					}

					headers := []string{"ID", "CLAIM VALUE", "ROLE", "SCOPE"}
					rows := make([][]string, len(data))
					for i, m := range data {
						scope := "global"
						if m.EnvironmentID != nil {
							scope = *m.EnvironmentID
						}
						rows[i] = []string{m.ID, m.ClaimValue, m.RoleID, scope}
					}
					return output.Table(headers, rows)
				},
			})
		},
	}
}

func newCreateCmd() *cli.Command {
	command := &cli.Command{
		Name:     "create",
		Synopsis: "Create an OIDC role mapping",
		Help:     "Create an OIDC role mapping" + help.Examples + `  arcane admin oidc-mappings create --claim docker-admins --role role_admin`,
		Flags: cli.Flags{
			cli.Flag[string]{Name: "claim", Usage: "OIDC claim value (required)", Required: true},
			cli.Flag[string]{Name: "role", Usage: "Role ID to grant when the claim matches (required)", Required: true},
			cli.Flag[string]{Name: "agent", Usage: "Scope the grant to one agent (omit for global)"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				claim       string
				roleID      string
				environment string
			}{
				claim:       cmd.Flag[string]("claim"),
				roleID:      cmd.Flag[string]("role"),
				environment: cmd.Flag[string]("agent"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.OidcRoleMapping]{
				Method:         http.MethodPost,
				Path:           clitypes.OidcRoleMappings(),
				FailureMessage: "failed to create OIDC mapping",
				Body: types.OidcRoleMapping{
					ClaimValue:    opts.claim,
					RoleID:        opts.roleID,
					EnvironmentID: kit.Ternary(cmd.Flags.IsSet("agent") && opts.environment != "", new(opts.environment), nil),
				},
				Render: func(data types.OidcRoleMapping) error {
					output.Success("OIDC mapping created")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Claim value", data.ClaimValue)
					output.KeyValue("Role", data.RoleID)
					scope := "global"
					if data.EnvironmentID != nil {
						scope = *data.EnvironmentID
					}
					output.KeyValue("Scope", scope)
					return nil
				},
			})
		},
	}
	return command
}

func newUpdateCmd() *cli.Command {
	command := &cli.Command{
		Name:     "update",
		Synopsis: "Update an OIDC role mapping",
		Usage:    "<mapping-id>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "claim", Usage: "New claim value"},
			cli.Flag[string]{Name: "role", Usage: "New role ID"},
			cli.Flag[string]{Name: "agent", Usage: "New agent scope (pass empty to make global)"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				claim       string
				roleID      string
				environment string
			}{
				claim:       cmd.Flag[string]("claim"),
				roleID:      cmd.Flag[string]("role"),
				environment: cmd.Flag[string]("agent"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			body := map[string]any{}
			for _, field := range []struct {
				value any
				flag  string
				key   string
			}{
				{flag: "claim", key: "claimValue", value: opts.claim},
				{flag: "role", key: "roleId", value: opts.roleID},
				{flag: "agent", key: "environmentId", value: kit.Ternary[any](opts.environment == "", nil, opts.environment)},
			} {
				if cmd.Flags.IsSet(field.flag) {
					body[field.key] = field.value
				}
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.OidcRoleMapping]{
				Method:         http.MethodPatch,
				Path:           clitypes.OidcRoleMapping(cmd.Args[0]),
				Body:           body,
				FailureMessage: "failed to update OIDC mapping",
				Render: func(types.OidcRoleMapping) error {
					output.Success("OIDC mapping updated")
					return nil
				},
			})
		},
	}
	return command
}

func newDeleteCmd() *cli.Command {
	command := &cli.Command{
		Name:     "delete",
		Aliases:  []string{"rm", "remove"},
		Synopsis: "Delete an OIDC role mapping",
		Usage:    "<mapping-id>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Force deletion without confirmation"},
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
				Prompt:         fmt.Sprintf("Delete OIDC mapping %s?", cmd.Args[0]),
				Path:           clitypes.OidcRoleMapping(cmd.Args[0]),
				FailureMessage: "failed to delete OIDC mapping",
				SuccessMessage: "OIDC mapping deleted",
			})
		},
	}
	return command
}
