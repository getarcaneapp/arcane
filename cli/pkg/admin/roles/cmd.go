package roles

import (
	"errors"
	"fmt"
	"net/http"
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

func Command() *cobra.Command {
	command := &cobra.Command{
		Use:     "roles",
		Aliases: []string{"role"},
		Short:   "Manage roles and per-user role assignments",
	}
	command.AddCommand(newListCmd())
	command.AddCommand(newGetCmd())
	command.AddCommand(newCreateCmd())
	command.AddCommand(newUpdateCmd())
	command.AddCommand(newDeleteCmd())
	command.AddCommand(newPermissionsCmd())
	command.AddCommand(newAssignmentsCmd())
	command.AddCommand(newAssignCmd())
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
		Short:        "List roles",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.Role]{
				Resource: "roles",
				Endpoint: clitypes.Roles(),
				Query:    opts.search.Query(),
				Params:   cmdutil.ListParams{Resource: "roles", Limit: opts.limit, FallbackDefault: 20, Start: opts.start, All: opts.all},
				Headers:  []string{"ID", "NAME", "TYPE", "USERS", "PERMISSIONS"},
				Row: func(r types.Role) []string {
					return []string{
						r.ID,
						r.Name,
						kit.Ternary(r.BuiltIn, "built-in", "custom"),
						strconv.Itoa(r.AssignedUserCount),
						strconv.Itoa(len(r.Permissions)),
					}
				},
			})
		},
	}
	opts.search.Register(command, "name or description", "name", "builtIn")
	command.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of roles to show")
	command.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	command.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	return command
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "get <role-id|name>",
		Short:        "Get role details",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			role, err := identity.Roles.Find(cmd, c, args[0])
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Role]{
				Method:         http.MethodGet,
				Path:           clitypes.Role(role.ID),
				FailureMessage: "failed to get role",
				Render: func(data types.Role) error {
					output.Header("Role Details")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Name)
					output.KeyValue("Description", kit.FromPtr(data.Description))
					output.KeyValue("Built-in", data.BuiltIn)
					output.KeyValue("Assigned users", strconv.Itoa(data.AssignedUserCount))
					rows := make([][]string, len(data.Permissions))
					for i, p := range data.Permissions {
						rows[i] = []string{p}
					}
					return cmdutil.PrintTable(cmd, []string{"PERMISSION"}, rows, cmdutil.TableSummary{Resource: "permissions"})
				},
			})
		},
	}
}

func newCreateCmd() *cobra.Command {
	var opts struct {
		name        string
		description string
		permissions []string
	}
	command := &cobra.Command{
		Use:          "create",
		Short:        "Create a custom role",
		Example:      `  arcane-cli admin roles create --name Operator --permission containers:start --permission containers:stop`,
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.name == "" {
				return errors.New("--name is required")
			}
			if len(opts.permissions) == 0 {
				return errors.New("at least one --permission is required")
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Role]{
				Method:         http.MethodPost,
				Path:           clitypes.Roles(),
				FailureMessage: "failed to create role",
				Body: types.Role{
					Name:        opts.name,
					Permissions: opts.permissions,
					Description: kit.Ternary(cmd.Flags().Changed("description"), &opts.description, nil),
				},
				Render: func(data types.Role) error {
					output.Success("Role %s created", data.Name)
					output.KeyValue("ID", data.ID)
					output.KeyValue("Permissions", strconv.Itoa(len(data.Permissions)))
					return nil
				},
			})
		},
	}
	command.Flags().StringVar(&opts.name, "name", "", "Role name (required)")
	command.Flags().StringVarP(&opts.description, "description", "d", "", "Role description")
	command.Flags().StringArrayVarP(&opts.permissions, "permission", "p", nil, "Permission to grant (repeatable, e.g. containers:start)")
	return command
}

func newUpdateCmd() *cobra.Command {
	var opts struct {
		name        string
		description string
		permissions []string
	}
	command := &cobra.Command{
		Use:          "update <role-id|name>",
		Short:        "Update a custom role (built-in roles are immutable)",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			role, err := identity.Roles.Find(cmd, c, args[0])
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
				{flag: "description", key: "description", value: opts.description},
				{flag: "permission", key: "permissions", value: opts.permissions},
			} {
				if cmd.Flags().Changed(field.flag) {
					body[field.key] = field.value
				}
			}

			if len(body) == 0 {
				return errors.New("nothing to change; pass at least one of --name, --description or --permission")
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Role]{
				Method:         http.MethodPatch,
				Path:           clitypes.Role(role.ID),
				Body:           body,
				FailureMessage: "failed to update role",
				Render: func(data types.Role) error {
					output.Success("Role %s updated", data.Name)
					return nil
				},
			})
		},
	}
	command.Flags().StringVar(&opts.name, "name", "", "New role name")
	command.Flags().StringVarP(&opts.description, "description", "d", "", "New role description")
	command.Flags().StringArrayVarP(&opts.permissions, "permission", "p", nil, "Replace the permission set (repeatable)")
	return command
}

func newDeleteCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	command := &cobra.Command{
		Use:          "delete <role-id|name>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete a custom role (built-in roles cannot be deleted)",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			role, err := identity.Roles.Find(cmd, c, args[0])
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Delete role %s? Every user and group that has it loses its permissions.", role.Name),
				Path:           clitypes.Role(role.ID),
				FailureMessage: "failed to delete role",
				SuccessMessage: fmt.Sprintf("Role %s deleted", role.Name),
			})
		},
	}
	command.Flags().BoolVarP(&opts.force, "force", "f", false, "Force deletion without confirmation")
	return command
}

func newPermissionsCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "permissions",
		Aliases:      []string{"perms"},
		Short:        "List every permission a role can grant",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.PermissionsManifest]{
				Method:         http.MethodGet,
				Path:           clitypes.RolesAvailablePermissions(),
				FailureMessage: "failed to load permission manifest",
				Render: func(data types.PermissionsManifest) error {
					for _, group := range data.Resources {
						output.Header("%s (%s)", group.Label, group.Scope)
						rows := make([][]string, len(group.Actions))
						for i, a := range group.Actions {
							rows[i] = []string{a.Permission, a.Label, a.Description}
						}
						if tableErr := output.Table([]string{"PERMISSION", "LABEL", "DESCRIPTION"}, rows); tableErr != nil {
							return tableErr
						}
					}
					return nil
				},
			})
		},
	}
}

func newAssignmentsCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "assignments <user-id|username>",
		Short:        "List a user's role assignments",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			user, err := identity.Users.Find(cmd, c, args[0])
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.RoleAssignment]{
				Method:         http.MethodGet,
				Path:           clitypes.UserRoleAssignments(user.ID),
				FailureMessage: "failed to list assignments",
				Render: func(data []types.RoleAssignment) error {
					return printUserAssignments(cmd, c, data)
				},
			})
		},
	}
}

func newAssignCmd() *cobra.Command {
	var opts struct {
		roles []string
	}
	command := &cobra.Command{
		Use:   "assign <user-id|username>",
		Short: "Replace a user's manual role assignments",
		Long: "Replace every role that was assigned to the user by hand. Roles from OIDC, LDAP or groups stay.\n\n" + identity.AssignmentHelp +
			" Pass --role more than once to assign several roles, or --role \"\" to remove all of them.",
		Example: `  arcane-cli admin roles assign alex --role Editor:production --role Viewer
  arcane-cli admin roles assign alex --role Deployer:production:project:0b5e7c1a-3f1c-4a57-9d0e-0f6f1f1f7a10
  arcane-cli admin roles assign alex --role ""    # remove every role assigned by hand`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			user, err := identity.Users.Find(cmd, c, args[0])
			if err != nil {
				return err
			}
			assignments, err := identity.ParseAssignments(cmd, c, opts.roles)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.RoleAssignment]{
				Method:         http.MethodPut,
				Path:           clitypes.UserRoleAssignments(user.ID),
				FailureMessage: "failed to set assignments",
				Body:           types.SetUserRoleAssignments{Assignments: assignments},
				Render: func(data []types.RoleAssignment) error {
					output.Success("Roles of %s updated", user.Username)
					return printUserAssignments(cmd, c, data)
				},
			})
		},
	}
	command.Flags().StringArrayVar(&opts.roles, "role", nil, "Role to assign, e.g. Editor or Viewer:production (repeatable, \"\" removes all)")
	_ = command.MarkFlagRequired("role")
	return command
}

func printUserAssignments(cmd *cobra.Command, c *client.Client, assignments []types.RoleAssignment) error {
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
