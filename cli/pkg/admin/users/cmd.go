package users

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/cli/v3/pkg/admin/identity"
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
	command.AddCommand(newPasswordCmd(), newAvatarCmd())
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
				Query:    opts.search.Query(),
				Params:   cmdutil.ListParams{Resource: "users", Limit: opts.limit, FallbackDefault: 20, Start: opts.start, All: opts.all},
				Headers:  []string{"ID", "USERNAME", "DISPLAY NAME", "EMAIL", "ROLES", "STATUS"},
				Row: func(usr types.User) []string {
					return []string{
						usr.ID,
						usr.Username,
						kit.FromPtr(usr.DisplayName),
						kit.FromPtr(usr.Email),
						roleAssignmentSummary(usr.RoleAssignments),
						kit.Ternary(usr.Disabled, "Disabled", "Active"),
					}
				},
			})
		},
	}
	opts.search.Register(command, "username, display name or email", "username", "displayName", "email", "lastLogin")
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
		locale      string
		timeFormat  types.TimeFormat
		roles       []string
	}
	command := &cobra.Command{
		Use:   "create",
		Short: "Create a new user",
		Example: `  arcane-cli admin users create --username alex --email alex@example.com --role Editor
  arcane-cli admin users create --username sam --role Viewer:production`,
		Long:         "Create a new user. A user without roles can sign in but not do anything.\n\n" + identity.AssignmentHelp,
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			assignments, err := identity.ParseAssignments(cmd, c, opts.roles)
			if err != nil {
				return err
			}

			if opts.password == "" {
				if opts.password, err = cmdutil.ReadNewPassword(cmd, "", "password"); err != nil {
					return err
				}
			}

			created, err := c.PostJSON[types.User](cmd.Context(), clitypes.Users(), types.User{
				Username:    opts.username,
				Password:    opts.password,
				TimeFormat:  opts.timeFormat,
				Locale:      kit.NonZeroPtr(opts.locale),
				DisplayName: kit.Ternary(cmd.Flags().Changed("display-name"), &opts.displayName, nil),
				Email:       kit.Ternary(cmd.Flags().Changed("email"), &opts.email, nil),
			})
			if err != nil {
				return fmt.Errorf("failed to create user: %w", err)
			}
			if len(assignments) > 0 {
				body := types.SetUserRoleAssignments{Assignments: assignments}
				if _, assignErr := c.DoEnvelope[[]types.RoleAssignment](cmd.Context(), http.MethodPut, clitypes.UserRoleAssignments(created.Data.ID), body); assignErr != nil {
					return fmt.Errorf("user %s is created, but assigning the roles failed; retry with `arcane-cli admin roles assign`: %w", created.Data.Username, assignErr)
				}
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.User]{
				Method:         http.MethodGet,
				Path:           clitypes.User(created.Data.ID),
				FailureMessage: fmt.Sprintf("user %s is created, but reading it back failed", created.Data.Username),
				Render: func(data types.User) error {
					output.Success("User %s created", data.Username)
					output.KeyValue("ID", data.ID)
					output.KeyValue("Username", data.Username)
					if len(data.RoleAssignments) == 0 {
						output.Info("This user has no roles yet. Assign one with `arcane-cli admin roles assign %s --role <role>`", data.Username)
						return nil
					}
					return identity.PrintAssignments(cmd, c, data.RoleAssignments)
				},
			})
		},
	}
	command.Flags().StringVar(&opts.username, "username", "", "Username")
	command.Flags().StringVar(&opts.password, "password", "", "Password (visible in your shell history; leave it out to be asked, or pipe it on stdin)")
	command.Flags().StringVar(&opts.displayName, "display-name", "", "Display name")
	command.Flags().StringVar(&opts.email, "email", "", "Email address")
	command.Flags().StringArrayVar(&opts.roles, "role", nil, "Role to assign, e.g. Editor or Viewer:production (repeatable)")
	command.Flags().StringVar(&opts.locale, "locale", "", "Language of the web UI, e.g. en or de")
	cmdutil.EnumVarP(command, command.Flags(), &opts.timeFormat, "time-format", "", types.TimeFormatAuto, "Time format in the web UI",
		types.TimeFormatAuto, types.TimeFormat12Hour, types.TimeFormat24Hour)
	_ = command.MarkFlagRequired("username")
	return command
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "get <user-id|username>",
		Short:        "Get user details",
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

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.User]{
				Method:         http.MethodGet,
				Path:           clitypes.User(user.ID),
				FailureMessage: "failed to get user",
				Render: func(data types.User) error {
					output.Header("User Details")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Username", data.Username)
					output.KeyValue("Display Name", kit.FromPtr(data.DisplayName))
					output.KeyValue("Email", kit.FromPtr(data.Email))
					output.KeyValue("Status", kit.Ternary(data.Disabled, "Disabled", "Active"))
					output.KeyValue("Signs in with", kit.Ternary(data.OidcSubjectId != nil, "Identity provider (OIDC)", kit.Ternary(data.LdapID != nil, "LDAP", "Password")))
					output.KeyValue("Global admin", data.IsGlobalAdmin)
					if data.RequiresPasswordChange {
						output.KeyValue("Must change password", true)
					}
					groups := make([]string, len(data.Groups))
					for i, group := range data.Groups {
						groups[i] = group.Name
					}
					output.KeyValue("Groups", groups)
					output.KeyValue("Language", data.Locale)
					output.KeyValue("Created", data.CreatedAt)
					output.KeyValue("Last Login", cmp.Or(kit.FromPtr(data.LastLogin), "Never"))
					return identity.PrintAssignments(cmd, c, data.RoleAssignments)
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
		locale      string
		timeFormat  types.TimeFormat
	}
	command := &cobra.Command{
		Use:          "update <user-id|username>",
		Short:        "Update a user's profile",
		Long:         "Update a user's profile. Change roles with `arcane-cli admin roles assign` and the password with `arcane-cli admin users password`.",
		Example:      `  arcane-cli admin users update alex --display-name "Alex Doe" --email alex@example.com`,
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

			body := map[string]any{}
			for _, field := range []struct {
				value any
				flag  string
				key   string
			}{
				{flag: "username", key: "username", value: opts.username},
				{flag: "display-name", key: "displayName", value: opts.displayName},
				{flag: "email", key: "email", value: opts.email},
				{flag: "locale", key: "locale", value: kit.Ternary[any](opts.locale == "", nil, opts.locale)},
				{flag: "time-format", key: "timeFormat", value: cmp.Or(opts.timeFormat, types.TimeFormatAuto)},
			} {
				if cmd.Flags().Changed(field.flag) {
					body[field.key] = field.value
				}
			}

			if len(body) == 0 {
				return errors.New("nothing to change; pass at least one of --username, --display-name, --email, --locale or --time-format")
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.User]{
				Method:         http.MethodPatch,
				Path:           clitypes.User(user.ID),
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
	command.Flags().StringVar(&opts.email, "email", "", "Email address (empty removes it)")
	command.Flags().StringVar(&opts.locale, "locale", "", "Language of the web UI, e.g. en or de (empty resets it)")
	cmdutil.EnumVarP(command, command.Flags(), &opts.timeFormat, "time-format", "", "", "Time format in the web UI", types.TimeFormatAuto, types.TimeFormat12Hour, types.TimeFormat24Hour)
	return command
}

func newDeleteCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	command := &cobra.Command{
		Use:          "delete <user-id|username>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete user",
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
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Delete user %s? Their sessions and API keys stop working.", user.Username),
				Path:           clitypes.User(user.ID),
				FailureMessage: "failed to delete user",
				SuccessMessage: fmt.Sprintf("User %s deleted", user.Username),
			})
		},
	}
	command.Flags().BoolVarP(&opts.force, "force", "f", false, "Force deletion without confirmation")
	return command
}

func newPasswordCmd() *cobra.Command {
	var passwordFile string
	command := &cobra.Command{
		Use:   "password <user-id|username>",
		Short: "Set a new password for a user",
		Long: "Set a new password for another user and sign them out everywhere. Their API keys keep working. Arcane asks for the password, or reads one line of stdin.\n\n" +
			"Change your own password with `arcane-cli auth password`.",
		Example: `  arcane-cli admin users password alex
  arcane-cli admin users password alex --password-file ./password.txt`,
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
			me, err := c.GetJSON[types.User](cmd.Context(), clitypes.AuthMe())
			if err != nil {
				return fmt.Errorf("failed to get user info: %w", err)
			}
			if me.Data.ID == user.ID {
				return fmt.Errorf("%s is your own account; change your password with `arcane-cli auth password`", user.Username)
			}
			password, err := cmdutil.ReadNewPassword(cmd, passwordFile, "password-file")
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.User]{
				Method:         http.MethodPatch,
				Path:           clitypes.User(user.ID),
				FailureMessage: "failed to set the password",
				Body:           map[string]string{"password": password},
				Render: func(data types.User) error {
					output.Success("Password of %s changed. All their sessions are signed out.", data.Username)
					return nil
				},
			})
		},
	}
	command.Flags().StringVar(&passwordFile, "password-file", "", "Read the new password from this file, or - for stdin (default: hidden prompt, or one line of stdin)")
	return command
}

func newAvatarCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "avatar <user-id|username> [file]",
		Short:        "Save a user's profile picture to a file, or - for stdout",
		Args:         cobra.RangeArgs(1, 2),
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
			return cmdutil.SaveDownload(cmd, c, cmdutil.SaveSpec{
				Path:           clitypes.UserAvatar(user.ID),
				OutputFile:     strings.Join(args[1:], ""),
				DefaultName:    user.Username + "-avatar",
				FailureMessage: "failed to download the profile picture",
				Mode:           0o644,
			})
		},
	}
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
