package groups

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/cli/v3/pkg/admin/identity"
	"getarcane.dev/types/v3"
)

const sourceManual = "manual"

var groupResource = cmdutil.NamedResource[types.Group]{
	Singular: "group",
	Plural:   "groups",
	ListPath: clitypes.Groups(),
	ListCmd:  "arcane-cli admin groups list",
	Identify: func(group types.Group) (string, string) { return group.ID, group.Name },
}

func Command() *cobra.Command {
	command := &cobra.Command{
		Use:     "groups",
		Aliases: []string{"group"},
		Short:   "Manage user groups",
		Long:    "Manage user groups. Members of a group get every role the group has.",
	}
	command.AddCommand(newListCmd(), newGetCmd(), newCreateCmd(), newUpdateCmd(), newDeleteCmd())
	command.AddCommand(newMembersCmd(), newRolesCmd(), newMappingsCmd())
	return command
}

func newListCmd() *cobra.Command {
	var opts struct {
		search cmdutil.SearchFlags
		limit  int
		start  int
		all    bool
	}
	command := &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List groups",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.Group]{
				Resource: "groups",
				Endpoint: clitypes.Groups(),
				Query:    opts.search.Query(),
				Params:   cmdutil.ListParams{Resource: "groups", Limit: opts.limit, FallbackDefault: 20, Start: opts.start, All: opts.all},
				Headers:  []string{"ID", "NAME", "DESCRIPTION", "MEMBERS", "ROLES"},
				Row: func(group types.Group) []string {
					return []string{
						group.ID,
						group.Name,
						kit.FromPtr(group.Description),
						strconv.Itoa(group.MemberCount),
						strconv.Itoa(group.RoleAssignmentCount),
					}
				},
			})
		},
	}
	opts.search.Register(command, "name or description", "name")
	command.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of groups to show")
	command.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	command.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	return command
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "get <group-id|name>",
		Short:        "Show a group with its members and roles",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			group, err := groupResource.Find(cmd, c, args[0])
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Group]{
				Method:         http.MethodGet,
				Path:           clitypes.Group(group.ID),
				FailureMessage: "failed to get group",
				Render: func(data types.Group) error {
					members, membersErr := c.GetJSON[[]types.GroupMember](cmd.Context(), clitypes.GroupMembers(data.ID))
					if membersErr != nil {
						return fmt.Errorf("failed to list group members: %w", membersErr)
					}
					assignments, rolesErr := c.GetJSON[[]types.GroupRoleAssignment](cmd.Context(), clitypes.GroupRoles(data.ID))
					if rolesErr != nil {
						return fmt.Errorf("failed to list group roles: %w", rolesErr)
					}
					output.Header("Group Details")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Name)
					output.KeyValue("Description", data.Description)
					output.KeyValue("Created", data.CreatedAt)
					if printErr := printMembers(cmd, members.Data); printErr != nil {
						return printErr
					}
					return printRoles(cmd, c, assignments.Data)
				},
			})
		},
	}
}

func newCreateCmd() *cobra.Command {
	var opts struct {
		description string
		members     []string
		roles       []string
	}
	command := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a group",
		Long:  "Create a group, optionally with members and roles.\n\n" + identity.AssignmentHelp,
		Example: `  arcane-cli admin groups create "Platform Team" --member alex --member sam --role Editor
  arcane-cli admin groups create Support --role Viewer:production`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			memberIDs, err := findUserIDs(cmd, c, opts.members)
			if err != nil {
				return err
			}
			assignments, err := identity.ParseAssignments(cmd, c, opts.roles)
			if err != nil {
				return err
			}
			body := map[string]any{"name": args[0], "memberUserIds": memberIDs, "roleAssignments": assignments}
			if cmd.Flags().Changed("description") {
				body["description"] = opts.description
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Group]{
				Method:         http.MethodPost,
				Path:           clitypes.Groups(),
				Body:           body,
				FailureMessage: "failed to create group",
				Render: func(data types.Group) error {
					output.Success("Group %s created", data.Name)
					output.KeyValue("ID", data.ID)
					output.KeyValue("Members", data.MemberCount)
					output.KeyValue("Roles", data.RoleAssignmentCount)
					return nil
				},
			})
		},
	}
	command.Flags().StringVarP(&opts.description, "description", "d", "", "Group description")
	command.Flags().StringArrayVar(&opts.members, "member", nil, "User to add, by username or ID (repeatable)")
	command.Flags().StringArrayVar(&opts.roles, "role", nil, "Role for all members, e.g. Editor or Viewer:production (repeatable)")
	return command
}

func newUpdateCmd() *cobra.Command {
	var opts struct {
		name        string
		description string
		members     []string
		roles       []string
	}
	command := &cobra.Command{
		Use:   "update <group-id|name>",
		Short: "Change a group",
		Long: "Change a group. --member and --role replace the whole list. To change one entry, use `arcane-cli admin groups members` or `arcane-cli admin groups roles`. " +
			"Members and roles that come from an identity provider stay.\n\n" + identity.AssignmentHelp,
		Example: `  arcane-cli admin groups update Support --name "Support Team"
  arcane-cli admin groups update Support --member alex --member sam
  arcane-cli admin groups update Support --role ""    # remove every role`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !slices.ContainsFunc([]string{"name", "description", "member", "role"}, cmd.Flags().Changed) {
				return errors.New("nothing to change; pass at least one of --name, --description, --member or --role")
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			group, err := groupResource.Find(cmd, c, args[0])
			if err != nil {
				return err
			}
			memberIDs, err := findUserIDs(cmd, c, opts.members)
			if err != nil {
				return err
			}
			assignments, err := identity.ParseAssignments(cmd, c, opts.roles)
			if err != nil {
				return err
			}
			body := map[string]any{}
			for _, field := range []struct {
				value any
				flag  string
				key   string
			}{
				{flag: "name", key: "name", value: opts.name},
				{flag: "description", key: "description", value: kit.Ternary[any](opts.description == "", nil, opts.description)},
				{flag: "member", key: "memberUserIds", value: memberIDs},
				{flag: "role", key: "roleAssignments", value: assignments},
			} {
				if cmd.Flags().Changed(field.flag) {
					body[field.key] = field.value
				}
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Group]{
				Method:         http.MethodPatch,
				Path:           clitypes.Group(group.ID),
				Body:           body,
				FailureMessage: "failed to update group",
				Render: func(data types.Group) error {
					output.Success("Group %s updated", data.Name)
					output.KeyValue("Members", data.MemberCount)
					output.KeyValue("Roles", data.RoleAssignmentCount)
					return nil
				},
			})
		},
	}
	command.Flags().StringVar(&opts.name, "name", "", "New group name")
	command.Flags().StringVarP(&opts.description, "description", "d", "", "New group description (empty removes it)")
	command.Flags().StringArrayVar(&opts.members, "member", nil, "Replace the members added by hand, by username or ID (repeatable, \"\" removes all)")
	command.Flags().StringArrayVar(&opts.roles, "role", nil, "Replace the roles added by hand, e.g. Editor or Viewer:production (repeatable, \"\" removes all)")
	return command
}

func newDeleteCmd() *cobra.Command {
	var force bool
	command := &cobra.Command{
		Use:          "delete <group-id|name>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete a group",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			group, err := groupResource.Find(cmd, c, args[0])
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          force,
				Prompt:         fmt.Sprintf("Delete group %s? Its members (%d) lose the roles they get from it. Their accounts stay.", group.Name, group.MemberCount),
				Path:           clitypes.Group(group.ID),
				FailureMessage: "failed to delete group",
				SuccessMessage: fmt.Sprintf("Group %s deleted", group.Name),
			})
		},
	}
	command.Flags().BoolVarP(&force, "force", "f", false, "Force deletion without confirmation")
	return command
}

func findUserIDs(cmd *cobra.Command, c *client.Client, identifiers []string) ([]string, error) {
	ids := make([]string, 0, len(identifiers))
	for _, identifier := range identifiers {
		if identifier == "" {
			continue
		}
		user, err := identity.Users.Find(cmd, c, identifier)
		if err != nil {
			return nil, err
		}
		ids = append(ids, user.ID)
	}
	return ids, nil
}
