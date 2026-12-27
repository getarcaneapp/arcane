package users

import (
	"cmp"
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func Command() *cobra.Command {
	command := &cobra.Command{
		Use:     "users",
		Aliases: []string{"user", "usr"},
		Short:   "Manage users",
		Long:    "Manage users. Assign roles with `arcane-cli admin roles assign`.",
	}
	command.AddCommand(newListCmd())
	command.AddCommand(newCreateCmd())
	command.AddCommand(newGetCmd())
	command.AddCommand(newUpdateCmd())
	command.AddCommand(newDeleteCmd())
	return command
}

func newListCmd() *cobra.Command {
	var opts struct {
		limit int
		start int
		all   bool
	}
	command := &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List users",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.User]{
				Resource: "users",
				Endpoint: clitypes.Users(),
				Params:   cmdutil.ListParams{Resource: "users", Limit: opts.limit, FallbackDefault: 20, Start: opts.start, All: opts.all},
				Headers:  []string{"ID", "USERNAME", "DISPLAY NAME", "EMAIL", "ROLES"},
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
	command.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of users to show")
	command.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	command.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	return command
}

func newCreateCmd() *cobra.Command {
	var opts struct {
		username    string
		password    string
		displayName string
		email       string
	}
	command := &cobra.Command{
		Use:     "create",
		Short:   "Create a new user",
		Example: `  arcane-cli admin users create --username alex --email alex@example.com`,
		Long:    "Create a new user. A new user has no roles. Assign them with `arcane-cli admin roles assign <user-id>`.",

		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			if opts.password == "" {
				if opts.password, err = output.Secret(cmd.Context(), cmd.InOrStdin(), cmd.ErrOrStderr(), "Password", "password"); err != nil {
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
					TimeFormat:  types.TimeFormatAuto,
					DisplayName: kit.Ternary(cmd.Flags().Changed("display-name"), &opts.displayName, nil),
					Email:       kit.Ternary(cmd.Flags().Changed("email"), &opts.email, nil),
				},
				Render: func(data types.User) error {
					output.Success("User %s created", data.Username)
					output.KeyValue("ID", data.ID)
					output.KeyValue("Username", data.Username)
					output.Info("This user has no roles yet. Assign one with `arcane-cli admin roles assign %s --role <role-id>`", data.ID)
					return nil
				},
			})
		},
	}
	command.Flags().StringVar(&opts.username, "username", "", "Username")
	command.Flags().StringVar(&opts.password, "password", "", "Password (if omitted, will prompt securely)")
	command.Flags().StringVar(&opts.displayName, "display-name", "", "Display name")
	command.Flags().StringVar(&opts.email, "email", "", "Email address")
	_ = command.MarkFlagRequired("username")
	return command
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "get <user-id>",
		Short:        "Get user details",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.User]{
				Method:         http.MethodGet,
				Path:           clitypes.User(args[0]),
				FailureMessage: "failed to get user",
				Render: func(data types.User) error {
					output.Header("User Details")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Username", data.Username)
					output.KeyValue("Display Name", kit.FromPtr(data.DisplayName))
					output.KeyValue("Email", kit.FromPtr(data.Email))
					output.KeyValue("Disabled", data.Disabled)
					output.KeyValue("Created", data.CreatedAt)
					output.KeyValue("Last Login", cmp.Or(kit.FromPtr(data.LastLogin), "Never"))
					rows := make([][]string, len(data.RoleAssignments))
					for i, a := range data.RoleAssignments {
						rows[i] = []string{a.RoleID, a.RoleName, cmp.Or(kit.FromPtr(a.EnvironmentID), "global"), a.Source}
					}
					return cmdutil.PrintTable(cmd, []string{"ROLE ID", "ROLE", "AGENT", "SOURCE"}, rows, cmdutil.TableSummary{Resource: "role assignments"})
				},
			})
		},
	}
}

func newUpdateCmd() *cobra.Command {
	var opts struct {
		username    string
		displayName string
		email       string
	}
	command := &cobra.Command{
		Use:          "update <user-id>",
		Short:        "Update user profile (role assignments managed separately)",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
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
				if cmd.Flags().Changed(field.flag) {
					body[field.key] = field.value
				}
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.User]{
				Method:         http.MethodPatch,
				Path:           clitypes.User(args[0]),
				FailureMessage: "failed to update user",
				Body:           body,
				Render: func(data types.User) error {
					output.Success("User %s updated", data.Username)
					return nil
				},
			})
		},
	}
	command.Flags().StringVar(&opts.username, "username", "", "New username")
	command.Flags().StringVar(&opts.displayName, "display-name", "", "Display name")
	command.Flags().StringVar(&opts.email, "email", "", "Email address")
	return command
}

func newDeleteCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	command := &cobra.Command{
		Use:          "delete <user-id>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete user",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Are you sure you want to delete user %s?", args[0]),
				Path:           clitypes.User(args[0]),
				FailureMessage: "failed to delete user",
				SuccessMessage: fmt.Sprintf("User %s deleted", args[0]),
			})
		},
	}
	command.Flags().BoolVarP(&opts.force, "force", "f", false, "Force deletion without confirmation")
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
		role := cmp.Or(a.RoleName, a.RoleID)
		b, ok := buckets[role]
		if !ok {
			b = &bucket{}
			buckets[role] = b
			order = append(order, role)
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
			parts = append(parts, fmt.Sprintf("%s (global +%d agents)", roleID, b.envScoped))
		case b.envScoped == 1:
			parts = append(parts, roleID+" on 1 agent")
		default:
			parts = append(parts, fmt.Sprintf("%s on %d agents", roleID, b.envScoped))
		}
	}
	return strings.Join(parts, ", ")
}
