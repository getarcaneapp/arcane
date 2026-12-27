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
	"getarcane.dev/cli/v3/pkg/admin/identity"
	"getarcane.dev/types/v3"
)

func newRolesCmd() *cobra.Command {
	command := &cobra.Command{
		Use:     "roles",
		Aliases: []string{"role"},
		Short:   "Manage the roles a group gives its members",
	}
	command.AddCommand(newRolesListCmd(), newRolesAddCmd(), newRolesRemoveCmd())
	return command
}

func newRolesListCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "list <group-id|name>",
		Aliases:      []string{"ls"},
		Short:        "List the roles of a group",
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
			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.GroupRoleAssignment]{
				Method:         http.MethodGet,
				Path:           clitypes.GroupRoles(group.ID),
				FailureMessage: "failed to list group roles",
				Render:         func(data []types.GroupRoleAssignment) error { return printRoles(cmd, c, data) },
			})
		},
	}
}

func newRolesAddCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "add <group-id|name> <role>...",
		Short: "Give a group more roles",
		Long:  "Give a group more roles. Every member gets them immediately.\n\n" + identity.AssignmentHelp,
		Example: `  arcane-cli admin groups roles add "Platform Team" Editor
  arcane-cli admin groups roles add Support Viewer:production`,
		Args:         cobra.MinimumNArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			group, current, err := loadRoles(cmd, c, args[0])
			if err != nil {
				return err
			}
			added, err := identity.ParseAssignments(cmd, c, args[1:])
			if err != nil {
				return err
			}
			return setRoles(cmd, c, group, slices.Concat(manualAssignments(current), added))
		},
	}
}

func newRolesRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "remove <group-id|name> <role>...",
		Aliases:      []string{"rm", "delete"},
		Short:        "Take roles away from a group",
		Long:         "Take roles away from a group. Every member loses them immediately, unless they also have the role another way.\n\n" + identity.AssignmentHelp,
		Example:      `  arcane-cli admin groups roles remove Support Viewer:production`,
		Args:         cobra.MinimumNArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			group, current, err := loadRoles(cmd, c, args[0])
			if err != nil {
				return err
			}
			removed, err := identity.ParseAssignments(cmd, c, args[1:])
			if err != nil {
				return err
			}
			remaining := manualAssignments(current)
			for i, target := range removed {
				index := slices.IndexFunc(remaining, func(item types.UserRoleAssignmentInput) bool {
					return item.RoleID == target.RoleID &&
						kit.FromPtr(item.EnvironmentID) == kit.FromPtr(target.EnvironmentID) &&
						kit.FromPtr(item.ResourceType) == kit.FromPtr(target.ResourceType) &&
						kit.FromPtr(item.ResourceID) == kit.FromPtr(target.ResourceID)
				})
				if index < 0 {
					return fmt.Errorf("group %s has no role %q that was added by hand; run `arcane-cli admin groups roles list %q`", group.Name, args[i+1], group.Name)
				}
				remaining = slices.Delete(remaining, index, index+1)
			}
			return setRoles(cmd, c, group, remaining)
		},
	}
}

func loadRoles(cmd *cobra.Command, c *client.Client, identifier string) (*types.Group, []types.GroupRoleAssignment, error) {
	group, err := groupResource.Find(cmd, c, identifier)
	if err != nil {
		return nil, nil, err
	}
	assignments, err := c.GetJSON[[]types.GroupRoleAssignment](cmd.Context(), clitypes.GroupRoles(group.ID))
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list group roles: %w", err)
	}
	return group, assignments.Data, nil
}

func manualAssignments(assignments []types.GroupRoleAssignment) []types.UserRoleAssignmentInput {
	manual := make([]types.UserRoleAssignmentInput, 0, len(assignments))
	for _, assignment := range assignments {
		if assignment.Source != sourceManual {
			continue
		}
		manual = append(manual, types.UserRoleAssignmentInput{
			RoleID:        assignment.RoleID,
			EnvironmentID: assignment.EnvironmentID,
			ResourceType:  assignment.ResourceType,
			ResourceID:    assignment.ResourceID,
		})
	}
	return manual
}

func setRoles(cmd *cobra.Command, c *client.Client, group *types.Group, assignments []types.UserRoleAssignmentInput) error {
	return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.GroupRoleAssignment]{
		Method:         http.MethodPut,
		Path:           clitypes.GroupRoles(group.ID),
		Body:           types.SetGroupRoleAssignments{Assignments: assignments},
		FailureMessage: "failed to change the group roles",
		Render: func(data []types.GroupRoleAssignment) error {
			output.Success("Group %s updated", group.Name)
			return printRoles(cmd, c, data)
		},
	})
}

func printRoles(cmd *cobra.Command, c *client.Client, assignments []types.GroupRoleAssignment) error {
	summaries := make([]types.RoleAssignmentSummary, len(assignments))
	for i, assignment := range assignments {
		summaries[i] = types.RoleAssignmentSummary{
			RoleID:        assignment.RoleID,
			EnvironmentID: assignment.EnvironmentID,
			ResourceType:  assignment.ResourceType,
			ResourceID:    assignment.ResourceID,
			Source:        assignment.Source,
		}
	}
	return identity.PrintAssignments(cmd, c, summaries)
}
