package roles

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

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
		Name:     "roles",
		Aliases:  []string{"role"},
		Synopsis: "Manage roles and per-user role assignments",
		Commands: cli.Commands{
			newListCmd(),
			newGetCmd(),
			newCreateCmd(),
			newUpdateCmd(),
			newDeleteCmd(),
			newPermissionsCmd(),
			newAssignmentsCmd(),
			newAssignCmd(),
		},
	}
	return command
}

func newListCmd() *cli.Command {
	command := &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List roles",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of roles to show"},
			cli.Flag[int]{Name: "start", Usage: cmdutil.StartFlagUsage},
			cli.Flag[bool]{Name: "all", Short: "a", Usage: cmdutil.AllFlagUsage},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				limit int
				start int
				all   bool
			}{
				limit: cmd.Flag[int]("limit"),
				start: cmd.Flag[int]("start"),
				all:   cmd.Flag[bool]("all"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.Role]{
				Resource: "roles",
				Endpoint: clitypes.Roles(),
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
	return command
}

func newGetCmd() *cli.Command {
	return &cli.Command{
		Name:     "get",
		Synopsis: "Get role details",
		Usage:    "<role-id>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Role]{
				Method:         http.MethodGet,
				Path:           clitypes.Role(cmd.Args[0]),
				FailureMessage: "failed to get role",
				Render: func(data types.Role) error {
					output.Header("Role Details")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Name)
					if data.Description != nil {
						output.KeyValue("Description", *data.Description)
					}
					output.KeyValue("Built-in", strconv.FormatBool(data.BuiltIn))
					output.KeyValue("Assigned users", strconv.Itoa(data.AssignedUserCount))
					output.KeyValue("Permissions", strconv.Itoa(len(data.Permissions)))
					if len(data.Permissions) > 0 {
						rows := make([][]string, len(data.Permissions))
						for i, p := range data.Permissions {
							rows[i] = []string{p}
						}
						if tableErr := output.Table([]string{"PERMISSION"}, rows); tableErr != nil {
							return tableErr
						}
					}
					return nil
				},
			})
		},
	}
}

func newCreateCmd() *cli.Command {
	command := &cli.Command{
		Name:     "create",
		Synopsis: "Create a custom role",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "name", Usage: "Role name (required)"},
			cli.Flag[string]{Name: "description", Short: "d", Usage: "Role description"},
			cli.Flag[[]string]{Name: "permission", Short: "p", Usage: "Permission to grant (repeatable, e.g. containers:start)"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				name        string
				description string
				permissions []string
			}{
				name:        cmd.Flag[string]("name"),
				description: cmd.Flag[string]("description"),
				permissions: cmd.Flag[[]string]("permission"),
			}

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
					Description: kit.Ternary(cmd.Flags.IsSet("description"), &opts.description, nil),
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
	return command
}

func newUpdateCmd() *cli.Command {
	command := &cli.Command{
		Name:     "update",
		Synopsis: "Update a custom role (built-in roles are immutable)",
		Usage:    "<role-id>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "name", Usage: "New role name"},
			cli.Flag[string]{Name: "description", Short: "d", Usage: "New role description"},
			cli.Flag[[]string]{Name: "permission", Short: "p", Usage: "Replace the permission set (repeatable)"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				name        string
				description string
				permissions []string
			}{
				name:        cmd.Flag[string]("name"),
				description: cmd.Flag[string]("description"),
				permissions: cmd.Flag[[]string]("permission"),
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
				{flag: "name", key: "name", value: opts.name},
				{flag: "description", key: "description", value: opts.description},
				{flag: "permission", key: "permissions", value: opts.permissions},
			} {
				if cmd.Flags.IsSet(field.flag) {
					body[field.key] = field.value
				}
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Role]{
				Method:         http.MethodPatch,
				Path:           clitypes.Role(cmd.Args[0]),
				Body:           body,
				FailureMessage: "failed to update role",
				Render: func(types.Role) error {
					output.Success("Role updated")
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
		Synopsis: "Delete a custom role (built-in roles cannot be deleted)",
		Usage:    "<role-id>",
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
				Prompt:         fmt.Sprintf("Delete role %s? This removes every assignment of it.", cmd.Args[0]),
				Path:           clitypes.Role(cmd.Args[0]),
				FailureMessage: "failed to delete role",
				SuccessMessage: "Role deleted",
			})
		},
	}
	return command
}

func newPermissionsCmd() *cli.Command {
	return &cli.Command{
		Name:     "permissions",
		Aliases:  []string{"perms"},
		Synopsis: "List every permission the server recognizes (the manifest)",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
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

func newAssignmentsCmd() *cli.Command {
	return &cli.Command{
		Name:     "assignments",
		Synopsis: "List a user's role assignments",
		Usage:    "<user-id>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.RoleAssignment]{
				Method:         http.MethodGet,
				Path:           clitypes.UserRoleAssignments(cmd.Args[0]),
				FailureMessage: "failed to list assignments",
				Render: func(data []types.RoleAssignment) error {
					if len(data) == 0 {
						output.Info("No role assignments for user %s", cmd.Args[0])
						return nil
					}
					rows := make([][]string, len(data))
					for i, a := range data {
						scope := "global"
						if a.EnvironmentID != nil {
							scope = *a.EnvironmentID
						}
						rows[i] = []string{a.RoleID, scope, a.Source, a.CreatedAt.Format("2006-01-02 15:04")}
					}
					return output.Table([]string{"ROLE", "SCOPE", "SOURCE", "CREATED"}, rows)
				},
			})
		},
	}
}

func newAssignCmd() *cli.Command {
	command := &cli.Command{
		Name:     "assign",
		Synopsis: "Replace a user's manual role assignments",
		Usage:    "<user-id>",
		Help: "Replace every MANUAL role assignment on the user with the set passed via --role. OIDC-sourced assignments are " +
			"left untouched — manage those via OIDC role mappings.\n\nEach --role flag accepts `<roleId>[:<envId>]`. Omit " +
			"the env id for a global assignment. Pass --role multiple times to assign more than one role. Pass --role \"\" " +
			"(empty) once to clear every manual assignment." + help.Examples + `  arcane admin roles assign u_123 --role role_editor:env_prod --role role_viewer
  arcane admin roles assign u_123 --role role_admin
  arcane admin roles assign u_123 --role ""    # clear all manual assignments`,
		Flags: cli.Flags{
			cli.Flag[[]string]{Name: "role", Usage: "Role to grant as `<roleId>[:<envId>]` (repeatable). Pass --role \"\" to clear all manual assignments.", Required: true},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				roles []string
			}{
				roles: cmd.Flag[[]string]("role"),
			}

			assignments := make([]types.UserRoleAssignmentInput, 0, len(opts.roles))
			for _, raw := range opts.roles {
				token := strings.TrimSpace(raw)
				if token == "" {
					continue
				}
				roleID, envID, hasEnv := strings.Cut(token, ":")
				assignments = append(assignments, types.UserRoleAssignmentInput{
					RoleID:        roleID,
					EnvironmentID: kit.Ternary(hasEnv && envID != "", new(envID), nil),
				})
			}
			req := types.SetUserRoleAssignments{
				Assignments: assignments,
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.RoleAssignment]{
				Method:         http.MethodPut,
				Path:           clitypes.UserRoleAssignments(cmd.Args[0]),
				FailureMessage: "failed to set assignments",
				Body:           req,
				Render: func(data []types.RoleAssignment) error {
					output.Success("User %s now has %d role assignment(s)", cmd.Args[0], len(data))
					return nil
				},
			})
		},
	}
	return command
}
