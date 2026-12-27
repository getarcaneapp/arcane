package groups

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"

	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var mappingResource = cmdutil.NamedResource[types.GroupIdpMapping]{
	Singular: "group mapping",
	Plural:   "group mappings",
	ListPath: clitypes.GroupIdpMappings(),
	ListCmd:  "arcane-cli admin groups mappings list",
	Identify: func(mapping types.GroupIdpMapping) (string, string) { return mapping.ID, mapping.ClaimValue },
}

func newMappingsCmd() *cobra.Command {
	command := &cobra.Command{
		Use:     "mappings",
		Aliases: []string{"mapping"},
		Short:   "Fill groups from your identity provider",
		Long:    "Fill groups from OIDC or LDAP. Users whose identity provider groups contain the claim value join the Arcane group at their next sign-in or LDAP sync.",
	}
	command.AddCommand(newMappingsListCmd(), newMappingsCreateCmd(), newMappingsDeleteCmd())
	return command
}

func newMappingsListCmd() *cobra.Command {
	var group string
	command := &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List identity provider mappings",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			path := clitypes.GroupIdpMappings()
			if group != "" {
				found, findErr := groupResource.Find(cmd, c, group)
				if findErr != nil {
					return findErr
				}
				path = cmdutil.AppendQuery(path, url.Values{"groupId": {found.ID}})
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.GroupIdpMapping]{
				Method:         http.MethodGet,
				Path:           path,
				FailureMessage: "failed to list group mappings",
				Render: func(data []types.GroupIdpMapping) error {
					names := groupResource.Names(cmd.Context(), c)
					rows := make([][]string, len(data))
					for i, mapping := range data {
						rows[i] = []string{mapping.ID, mapping.ClaimValue, cmp.Or(names[mapping.GroupID], mapping.GroupID), mapping.Source}
					}
					return cmdutil.PrintTable(cmd, []string{"ID", "CLAIM VALUE", "GROUP", "SOURCE"}, rows, cmdutil.TableSummary{Resource: "group mappings"})
				},
			})
		},
	}
	command.Flags().StringVar(&group, "group", "", "Only show mappings to this group, by name or ID")
	return command
}

func newMappingsCreateCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "create <claim-value> <group-id|name>",
		Short:        "Map an identity provider group to an Arcane group",
		Example:      `  arcane-cli admin groups mappings create platform-eng "Platform Team"`,
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			group, err := groupResource.Find(cmd, c, args[1])
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.GroupIdpMapping]{
				Method:         http.MethodPost,
				Path:           clitypes.GroupIdpMappings(),
				Body:           map[string]string{"claimValue": args[0], "groupId": group.ID},
				FailureMessage: "failed to create group mapping",
				Render: func(data types.GroupIdpMapping) error {
					output.Success("Users in %s will join group %s at their next sign-in or LDAP sync", data.ClaimValue, group.Name)
					output.KeyValue("ID", data.ID)
					return nil
				},
			})
		},
	}
}

func newMappingsDeleteCmd() *cobra.Command {
	var force bool
	command := &cobra.Command{
		Use:          "delete <mapping-id|claim-value>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete an identity provider mapping",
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
				Force:          force,
				Prompt:         fmt.Sprintf("Delete the mapping for %s? Users who joined the group through it leave at their next sign-in or LDAP sync.", mapping.ClaimValue),
				Path:           clitypes.GroupIdpMapping(mapping.ID),
				FailureMessage: "failed to delete group mapping",
				SuccessMessage: fmt.Sprintf("Mapping for %s deleted", mapping.ClaimValue),
			})
		},
	}
	command.Flags().BoolVarP(&force, "force", "f", false, "Force deletion without confirmation")
	return command
}
