package identity

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

const AssignmentHelp = "Write a role as `<role>`, `<role>:<agent>` or `<role>:<agent>:<type>:<resource>`. Roles and agents can be names or IDs. " +
	"Without an agent, the role applies everywhere. The type is project, container, volume, network, image or gitops, and the resource is its ID."

var (
	Users = cmdutil.NamedResource[types.User]{
		Singular: "user",
		Plural:   "users",
		ListPath: clitypes.Users(),
		GetPath:  clitypes.User,
		ListCmd:  "arcane-cli admin users list",
		Identify: func(user types.User) (string, string) { return user.ID, user.Username },
	}

	Roles = cmdutil.NamedResource[types.Role]{
		Singular: "role",
		Plural:   "roles",
		ListPath: clitypes.Roles(),
		GetPath:  clitypes.Role,
		ListCmd:  "arcane-cli admin roles list",
		Identify: func(role types.Role) (string, string) { return role.ID, role.Name },
	}

	Agents = cmdutil.NamedResource[types.Environment]{
		Singular: "agent",
		Plural:   "agents",
		ListPath: clitypes.Environments(),
		ListCmd:  "arcane-cli agents list",
		Identify: func(agent types.Environment) (string, string) { return agent.ID, agent.Name },
	}
)

func ParseAssignments(cmd *cobra.Command, c *client.Client, values []string) ([]types.UserRoleAssignmentInput, error) {
	assignments := make([]types.UserRoleAssignmentInput, 0, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			continue
		}
		parts := strings.SplitN(strings.TrimSpace(value), ":", 4)
		if len(parts) == 3 || len(parts) == 4 && (parts[2] == "" || parts[3] == "") {
			return nil, fmt.Errorf("invalid role %q; use <role>, <role>:<agent> or <role>:<agent>:<type>:<resource>", value)
		}
		role, err := Roles.Find(cmd, c, parts[0])
		if err != nil {
			return nil, err
		}
		if len(parts) == 1 || len(parts) == 2 && parts[1] == "" {
			assignments = append(assignments, types.UserRoleAssignmentInput{RoleID: role.ID})
			continue
		}
		agent, err := Agents.Find(cmd, c, parts[1])
		if err != nil {
			return nil, err
		}
		if len(parts) == 2 {
			assignments = append(assignments, types.UserRoleAssignmentInput{RoleID: role.ID, EnvironmentID: &agent.ID})
			continue
		}
		assignments = append(assignments, types.UserRoleAssignmentInput{
			RoleID:        role.ID,
			EnvironmentID: &agent.ID,
			ResourceType:  &parts[2],
			ResourceID:    &parts[3],
		})
	}
	return assignments, nil
}

func PrintAssignments(cmd *cobra.Command, c *client.Client, assignments []types.RoleAssignmentSummary) error {
	var roleNames, agentNames map[string]string
	if len(assignments) > 0 {
		roleNames, agentNames = Roles.Names(cmd.Context(), c), Agents.Names(cmd.Context(), c)
	}
	rows := make([][]string, len(assignments))
	for i, assignment := range assignments {
		agentID := kit.FromPtr(assignment.EnvironmentID)
		resource := "All"
		if assignment.ResourceType != nil {
			resource = *assignment.ResourceType + " " + kit.FromPtr(assignment.ResourceID)
		}
		rows[i] = []string{
			cmp.Or(assignment.RoleName, roleNames[assignment.RoleID], assignment.RoleID),
			kit.Ternary(agentID == "", "All agents", cmp.Or(agentNames[agentID], agentID)),
			resource,
			assignment.Source,
		}
	}
	return cmdutil.PrintTable(cmd, []string{"ROLE", "AGENT", "RESOURCE", "SOURCE"}, rows, cmdutil.TableSummary{Resource: "role assignments"})
}

func ResolveScope(cmd *cobra.Command, c *client.Client, role, agent string) (roleID string, agentID *string, err error) {
	if role != "" {
		found, findErr := Roles.Find(cmd, c, role)
		if findErr != nil {
			return "", nil, findErr
		}
		roleID = found.ID
	}
	if agent == "" {
		return roleID, nil, nil
	}
	found, err := Agents.Find(cmd, c, agent)
	if err != nil {
		return "", nil, err
	}
	return roleID, &found.ID, nil
}
