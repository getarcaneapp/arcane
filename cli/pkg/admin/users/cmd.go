package users

import (
	"cmp"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func Command() *cli.Command {
	command := &cli.Command{
		Name:     "users",
		Aliases:  []string{"user", "usr"},
		Synopsis: "Manage users",
		Help:     "Manage users. Role assignments are managed separately via `arcane admin roles assign` — the legacy `--role` flag has been removed alongside the binary admin/user model.",
		Commands: cli.Commands{
			newListCmd(),
			newCreateCmd(),
			newGetCmd(),
			newUpdateCmd(),
			newDeleteCmd(),
		},
	}
	return command
}

func newListCmd() *cli.Command {
	command := &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List users",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of users to show"},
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

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.User]{
				Resource: "users",
				Endpoint: clitypes.Users(),
				Params:   cmdutil.ListParams{Resource: "users", Limit: opts.limit, FallbackDefault: 20, Start: opts.start, All: opts.all},
				Headers:  []string{"ID", "USERNAME", "DISPLAY NAME", "EMAIL", "ROLE ASSIGNMENTS"},
				Row: func(usr types.User) []string {
					return []string{
						usr.ID,
						usr.Username,
						kit.FromPtr(usr.DisplayName),
						kit.FromPtr(usr.Email),
						roleAssignmentSummary(usr.RoleAssignments),
					}
				},
			})
		},
	}
	return command
}

func newCreateCmd() *cli.Command {
	command := &cli.Command{
		Name:     "create",
		Synopsis: "Create a new user",
		Help:     "Create a new user. The user is created without any role assignments — grant them via `arcane admin roles assign <userId>` after creation.",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "username", Usage: "Username", Required: true},
			cli.Flag[string]{Name: "password", Usage: "Password (if omitted, will prompt securely)"},
			cli.Flag[string]{Name: "display-name", Usage: "Display name"},
			cli.Flag[string]{Name: "email", Usage: "Email address"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				username    string
				password    string
				displayName string
				email       string
			}{
				username:    cmd.Flag[string]("username"),
				password:    cmd.Flag[string]("password"),
				displayName: cmd.Flag[string]("display-name"),
				email:       cmd.Flag[string]("email"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			if opts.password == "" {
				if opts.password, err = output.Secret(cmd.Ctx, os.Stdin, output.Stderr(), "Password", "password"); err != nil {
					return fmt.Errorf("failed to read password: %w", err)
				}
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.User]{
				Method:         http.MethodPost,
				Path:           clitypes.Users(),
				FailureMessage: "failed to create user",
				Body: types.User{
					Username:    opts.username,
					Password:    opts.password,
					DisplayName: kit.Ternary(cmd.Flags.IsSet("display-name"), &opts.displayName, nil),
					Email:       kit.Ternary(cmd.Flags.IsSet("email"), &opts.email, nil),
				},
				Render: func(data types.User) error {
					output.Success("User %s created successfully", data.Username)
					output.KeyValue("ID", data.ID)
					output.KeyValue("Username", data.Username)
					output.Info("No roles assigned. Use `arcane admin roles assign %s --role <roleId>` to grant access.", data.ID)
					return nil
				},
			})
		},
	}
	return command
}

func newGetCmd() *cli.Command {
	return &cli.Command{
		Name:     "get",
		Synopsis: "Get user details",
		Usage:    "<user-id>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.User]{
				Method:         http.MethodGet,
				Path:           clitypes.User(cmd.Args[0]),
				FailureMessage: "failed to get user",
				Render: func(data types.User) error {
					output.Header("User Details")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Username", data.Username)
					if data.DisplayName != nil {
						output.KeyValue("Display Name", *data.DisplayName)
					}
					if data.Email != nil {
						output.KeyValue("Email", *data.Email)
					}
					output.KeyValue("Created", data.CreatedAt)

					output.KeyValue("Role Assignments", roleAssignmentSummary(data.RoleAssignments))
					if len(data.RoleAssignments) > 0 {
						rows := make([][]string, len(data.RoleAssignments))
						for i, a := range data.RoleAssignments {
							env := "global"
							if a.EnvironmentID != nil {
								env = *a.EnvironmentID
							}
							rows[i] = []string{a.RoleID, env, a.Source}
						}
						if tableErr := output.Table([]string{"ROLE", "SCOPE", "SOURCE"}, rows); tableErr != nil {
							return tableErr
						}
					}
					return nil
				},
			})
		},
	}
}

func newUpdateCmd() *cli.Command {
	command := &cli.Command{
		Name:     "update",
		Synopsis: "Update user profile (role assignments managed separately)",
		Usage:    "<user-id>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "username", Usage: "New username"},
			cli.Flag[string]{Name: "display-name", Usage: "Display name"},
			cli.Flag[string]{Name: "email", Usage: "Email address"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				username    string
				displayName string
				email       string
			}{
				username:    cmd.Flag[string]("username"),
				displayName: cmd.Flag[string]("display-name"),
				email:       cmd.Flag[string]("email"),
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
				{flag: "username", key: "username", value: opts.username},
				{flag: "display-name", key: "displayName", value: opts.displayName},
				{flag: "email", key: "email", value: opts.email},
			} {
				if cmd.Flags.IsSet(field.flag) {
					body[field.key] = field.value
				}
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.User]{
				Method:         http.MethodPatch,
				Path:           clitypes.User(cmd.Args[0]),
				FailureMessage: "failed to update user",
				Body:           body,
				Render: func(types.User) error {
					output.Success("User updated successfully")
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
		Synopsis: "Delete user",
		Usage:    "<user-id>",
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
				Prompt:         fmt.Sprintf("Are you sure you want to delete user %s?", cmd.Args[0]),
				Path:           clitypes.User(cmd.Args[0]),
				FailureMessage: "failed to delete user",
				SuccessMessage: "User deleted successfully",
			})
		},
	}
	return command
}

func roleAssignmentSummary(assignments []types.RoleAssignmentSummary) string {
	type bucket struct {
		envScoped int
		hasGlobal bool
	}
	buckets := map[string]*bucket{}
	var order []string
	for _, a := range assignments {
		b, ok := buckets[a.RoleID]
		if !ok {
			b = &bucket{}
			buckets[a.RoleID] = b
			order = append(order, a.RoleID)
		}
		if a.EnvironmentID == nil {
			b.hasGlobal = true
		} else {
			b.envScoped++
		}
	}
	parts := make([]string, 0, len(order))
	for _, roleID := range order {
		b := buckets[roleID]
		switch {
		case b.hasGlobal && b.envScoped == 0:
			parts = append(parts, roleID+" (global)")
		case b.hasGlobal && b.envScoped > 0:
			parts = append(parts, fmt.Sprintf("%s (global +%d envs)", roleID, b.envScoped))
		case b.envScoped == 1:
			parts = append(parts, roleID+" on 1 env")
		default:
			parts = append(parts, fmt.Sprintf("%s on %d envs", roleID, b.envScoped))
		}
	}
	return cmp.Or(strings.Join(parts, ", "), "—")
}
