package oidcmappings

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/cli/v3/pkg/admin/identity"
	"getarcane.dev/types/v3"
)

var mappingResource = cmdutil.NamedResource[types.OidcRoleMapping]{
	Singular: "OIDC mapping",
	Plural:   "OIDC mappings",
	ListPath: clitypes.OidcRoleMappings(),
	ListCmd:  "arcane-cli admin oidc list",
	Identify: func(mapping types.OidcRoleMapping) (string, string) { return mapping.ID, mapping.ClaimValue },
}

func Command() *cobra.Command {
	command := &cobra.Command{
		Use:     "oidc",
		Aliases: []string{"oidc-mappings", "oidc-mapping"},
		Short:   "Manage OIDC group → role mappings",
		Long: "Manage OIDC group → role mappings. On every OIDC login, Arcane looks up the user's groups claim and applies " +
			"the matching mappings as source='oidc' role assignments. The groups claim itself is configured via the " +
			"oidcGroupsClaim setting (default `groups`).",
	}
	command.AddCommand(newListCmd())
	command.AddCommand(newCreateCmd())
	command.AddCommand(newUpdateCmd())
	command.AddCommand(newDeleteCmd())
	return command
}

func newListCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List OIDC role mappings",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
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

					roleNames, agentNames := identity.Roles.Names(cmd.Context(), c), identity.Agents.Names(cmd.Context(), c)
					headers := []string{"ID", "CLAIM VALUE", "ROLE", "AGENT", "SOURCE"}
					rows := make([][]string, len(data))
					for i, m := range data {
						agentID := kit.FromPtr(m.EnvironmentID)
						rows[i] = []string{
							m.ID,
							m.ClaimValue,
							cmp.Or(roleNames[m.RoleID], m.RoleID),
							kit.Ternary(agentID == "", "All agents", cmp.Or(agentNames[agentID], agentID)),
							m.Source,
						}
					}
					return output.Table(headers, rows)
				},
			})
		},
	}
}

func newCreateCmd() *cobra.Command {
	var opts struct {
		claim       string
		roleID      string
		environment string
	}
	command := &cobra.Command{
		Use:          "create",
		Short:        "Create an OIDC role mapping",
		Example:      `  arcane-cli admin oidc create --claim docker-admins --role Admin`,
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			roleID, agentID, err := identity.ResolveScope(cmd, c, opts.roleID, opts.environment)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.OidcRoleMapping]{
				Method:         http.MethodPost,
				Path:           clitypes.OidcRoleMappings(),
				FailureMessage: "failed to create OIDC mapping",
				Body: types.OidcRoleMappingSpec{
					ClaimValue:    opts.claim,
					RoleID:        roleID,
					EnvironmentID: agentID,
				},
				Render: func(data types.OidcRoleMapping) error {
					output.Success("OIDC mapping for %s created", data.ClaimValue)
					output.KeyValue("ID", data.ID)
					output.KeyValue("Claim value", data.ClaimValue)
					output.KeyValue("Role", opts.roleID)
					output.KeyValue("Agent", cmp.Or(opts.environment, "All agents"))
					return nil
				},
			})
		},
	}
	command.Flags().StringVar(&opts.claim, "claim", "", "OIDC claim value (required)")
	command.Flags().StringVar(&opts.roleID, "role", "", "Role to grant when the claim matches, by name or ID (required)")
	command.Flags().StringVar(&opts.environment, "agent", "", "Scope the grant to one agent, by name or ID (omit for global)")
	_ = command.MarkFlagRequired("claim")
	_ = command.MarkFlagRequired("role")
	return command
}

func newUpdateCmd() *cobra.Command {
	var opts struct {
		claim       string
		roleID      string
		environment string
	}
	command := &cobra.Command{
		Use:          "update <mapping-id|claim-value>",
		Short:        "Update an OIDC role mapping",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			mapping, err := mappingResource.Find(cmd, c, args[0])
			if err != nil {
				return err
			}
			roleID, agentID, err := identity.ResolveScope(cmd, c, opts.roleID, opts.environment)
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
				{flag: "role", key: "roleId", value: roleID},
				{flag: "agent", key: "environmentId", value: agentID},
			} {
				if cmd.Flags().Changed(field.flag) {
					body[field.key] = field.value
				}
			}

			if len(body) == 0 {
				return errors.New("nothing to change; pass at least one of --claim, --role or --agent")
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.OidcRoleMapping]{
				Method:         http.MethodPatch,
				Path:           clitypes.OidcRoleMapping(mapping.ID),
				Body:           body,
				FailureMessage: "failed to update OIDC mapping",
				Render: func(data types.OidcRoleMapping) error {
					output.Success("OIDC mapping for %s updated", data.ClaimValue)
					return nil
				},
			})
		},
	}
	command.Flags().StringVar(&opts.claim, "claim", "", "New claim value")
	command.Flags().StringVar(&opts.roleID, "role", "", "New role, by name or ID")
	command.Flags().StringVar(&opts.environment, "agent", "", "New agent scope (pass empty to make global)")
	return command
}

func newDeleteCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	command := &cobra.Command{
		Use:          "delete <mapping-id|claim-value>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete an OIDC role mapping",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			mapping, err := mappingResource.Find(cmd, c, args[0])
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Delete the OIDC mapping for %s? Users lose the role at their next sign-in.", mapping.ClaimValue),
				Path:           clitypes.OidcRoleMapping(mapping.ID),
				FailureMessage: "failed to delete OIDC mapping",
				SuccessMessage: fmt.Sprintf("OIDC mapping for %s deleted", mapping.ClaimValue),
			})
		},
	}
	command.Flags().BoolVarP(&opts.force, "force", "f", false, "Force deletion without confirmation")
	return command
}
