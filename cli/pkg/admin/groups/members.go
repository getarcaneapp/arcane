package groups

import (
	"fmt"
	"net/http"
	"slices"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func newMembersCmd() *cobra.Command {
	command := &cobra.Command{
		Use:     "members",
		Aliases: []string{"member"},
		Short:   "Manage the members of a group",
	}
	command.AddCommand(newMembersListCmd(), newMembersAddCmd(), newMembersRemoveCmd())
	return command
}

func newMembersListCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "list <group-id|name>",
		Aliases:      []string{"ls"},
		Short:        "List the members of a group",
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
			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.GroupMember]{
				Method:         http.MethodGet,
				Path:           clitypes.GroupMembers(group.ID),
				FailureMessage: "failed to list group members",
				Render:         func(data []types.GroupMember) error { return printMembers(cmd, data) },
			})
		},
	}
}

func newMembersAddCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "add <group-id|name> <user>...",
		Short:        "Add users to a group",
		Long:         "Add users to a group, by username or ID. They get the group's roles immediately.",
		Example:      `  arcane-cli admin groups members add "Platform Team" alex sam`,
		Args:         cobra.MinimumNArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			group, members, err := loadMembers(cmd, c, args[0])
			if err != nil {
				return err
			}
			added, err := findUserIDs(cmd, c, args[1:])
			if err != nil {
				return err
			}
			return setMembers(cmd, c, group, kit.Unique(slices.Concat(manualMemberIDs(members), added)))
		},
	}
}

func newMembersRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "remove <group-id|name> <user>...",
		Aliases:      []string{"rm", "delete"},
		Short:        "Remove users from a group",
		Long:         "Remove users from a group, by username or ID. They lose the group's roles immediately. Members that come from an identity provider must be removed there.",
		Args:         cobra.MinimumNArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			group, members, err := loadMembers(cmd, c, args[0])
			if err != nil {
				return err
			}
			removed, err := findUserIDs(cmd, c, args[1:])
			if err != nil {
				return err
			}
			manual := manualMemberIDs(members)
			for i, id := range removed {
				if slices.Contains(manual, id) {
					continue
				}
				if index := slices.IndexFunc(members, func(member types.GroupMember) bool { return member.UserID == id }); index >= 0 {
					return fmt.Errorf("%s is in %s through %s; remove them there", members[index].Username, group.Name, members[index].Source)
				}
				return fmt.Errorf("%s is not in %s", args[i+1], group.Name)
			}
			remaining := slices.DeleteFunc(manual, func(id string) bool { return slices.Contains(removed, id) })
			return setMembers(cmd, c, group, remaining)
		},
	}
}

func loadMembers(cmd *cobra.Command, c *client.Client, identifier string) (*types.Group, []types.GroupMember, error) {
	group, err := groupResource.Find(cmd, c, identifier)
	if err != nil {
		return nil, nil, err
	}
	members, err := c.GetJSON[[]types.GroupMember](cmd.Context(), clitypes.GroupMembers(group.ID))
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list group members: %w", err)
	}
	return group, members.Data, nil
}

func manualMemberIDs(members []types.GroupMember) []string {
	ids := make([]string, 0, len(members))
	for _, member := range members {
		if member.Source == sourceManual {
			ids = append(ids, member.UserID)
		}
	}
	return ids
}

func setMembers(cmd *cobra.Command, c *client.Client, group *types.Group, userIDs []string) error {
	return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.GroupMember]{
		Method:         http.MethodPut,
		Path:           clitypes.GroupMembers(group.ID),
		Body:           types.SetGroupMembers{UserIDs: userIDs},
		FailureMessage: "failed to change the group members",
		Render: func(data []types.GroupMember) error {
			output.Success("Group %s updated", group.Name)
			return printMembers(cmd, data)
		},
	})
}

func printMembers(cmd *cobra.Command, members []types.GroupMember) error {
	rows := make([][]string, len(members))
	for i, member := range members {
		rows[i] = []string{member.Username, kit.FromPtr(member.DisplayName), kit.FromPtr(member.Email), member.Source, output.Time(member.CreatedAt)}
	}
	return cmdutil.PrintTable(cmd, []string{"USERNAME", "DISPLAY NAME", "EMAIL", "SOURCE", "ADDED"}, rows, cmdutil.TableSummary{Resource: "members"})
}
