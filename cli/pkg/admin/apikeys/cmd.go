package apikeys

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func Command() *cli.Command {
	command := &cli.Command{
		Name:     "api-keys",
		Aliases:  []string{"apikey", "key"},
		Synopsis: "Manage API keys",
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
		Synopsis: "List API keys",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of API keys to show"},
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

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.ApiKey]{
				Resource: "API keys",
				Endpoint: clitypes.ApiKeys(),
				Params:   cmdutil.ListParams{Resource: "apikeys", Limit: opts.limit, FallbackDefault: 20, Start: opts.start, All: opts.all},
				Headers:  []string{"ID", "NAME", "DESCRIPTION", "PERMISSIONS", "CREATED", "LAST USED"},
				Row: func(key types.ApiKey) []string {
					lastUsed := "Never"
					if key.LastUsedAt != nil {
						lastUsed = key.LastUsedAt.Format("2006-01-02 15:04")
					}
					return []string{
						key.ID,
						key.Name,
						kit.FromPtr(key.Description),
						strconv.Itoa(len(key.Permissions)),
						key.CreatedAt.Format("2006-01-02 15:04"),
						lastUsed,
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
		Synopsis: "Create a new API key",
		Usage:    "<name>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "description", Short: "d", Usage: "Description for the API key"},
			cli.Flag[string]{Name: "expires-at", Usage: "Expiration date (RFC3339 format)"},
			cli.Flag[[]string]{Name: "permission", Short: "p", Usage: "Permission to grant as `permission[@envId]`, e.g. projects:deploy@<envId> (repeatable, required). " +
				"Omit @envId for a global grant. The legacy resource:action:envId form still works. Cannot exceed your own permissions.", Required: true},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				description string
				expiresAt   string
				permissions []string
			}{
				description: cmd.Flag[string]("description"),
				expiresAt:   cmd.Flag[string]("expires-at"),
				permissions: cmd.Flag[[]string]("permission"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			grants, grantsErr := permissionGrants(cmd.Ctx, c, opts.permissions)
			if grantsErr != nil {
				return grantsErr
			}
			if len(grants) == 0 {
				return errors.New("at least one --permission is required (e.g. --permission containers:list)")
			}
			var expiresAt *time.Time
			if opts.expiresAt != "" {
				parsed, parseErr := time.Parse(time.RFC3339, opts.expiresAt)
				if parseErr != nil {
					return fmt.Errorf("invalid --expires-at format (use RFC3339): %w", parseErr)
				}
				expiresAt = &parsed
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ApiKeyCreatedDto]{
				Method:         http.MethodPost,
				Path:           clitypes.ApiKeys(),
				FailureMessage: "failed to create API key",
				Body: types.ApiKey{
					Name:        cmd.Args[0],
					Permissions: grants,
					Description: kit.Ternary(opts.description != "", &opts.description, nil),
					ExpiresAt:   expiresAt,
				},
				Render: func(data types.ApiKeyCreatedDto) error {
					output.Success("API key created successfully")
					output.Header("API Key Details")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Name)
					output.KeyValue("Key", data.Key)
					output.KeyValue("Created", data.CreatedAt.Format("2006-01-02 15:04"))
					output.Warning("Store the token securely - it will not be shown again!")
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
		Synopsis: "Delete API key",
		Usage:    "<id>",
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
				Prompt:         fmt.Sprintf("Are you sure you want to delete API key %s?", cmd.Args[0]),
				Path:           clitypes.ApiKey(cmd.Args[0]),
				FailureMessage: "failed to delete API key",
				SuccessMessage: "API key deleted successfully",
			})
		},
	}
	return command
}

func newGetCmd() *cli.Command {
	return &cli.Command{
		Name:     "get",
		Synopsis: "Get API key details",
		Usage:    "<id>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ApiKey]{
				Method:         http.MethodGet,
				Path:           clitypes.ApiKey(cmd.Args[0]),
				FailureMessage: "failed to get API key",
				Render: func(data types.ApiKey) error {
					output.Header("API Key Details")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Name)
					if data.Description != nil {
						output.KeyValue("Description", *data.Description)
					}
					output.KeyValue("Key Prefix", data.KeyPrefix)
					output.KeyValue("Created", data.CreatedAt.Format("2006-01-02 15:04"))
					if data.LastUsedAt != nil {
						output.KeyValue("Last Used", data.LastUsedAt.Format("2006-01-02 15:04"))
					}
					if data.ExpiresAt != nil {
						output.KeyValue("Expires", data.ExpiresAt.Format("2006-01-02 15:04"))
					}
					output.KeyValue("Permissions", strconv.Itoa(len(data.Permissions)))
					if len(data.Permissions) > 0 {
						rows := make([][]string, len(data.Permissions))
						for i, g := range data.Permissions {
							scope := "global"
							if g.EnvironmentID != nil {
								scope = *g.EnvironmentID
							}
							rows[i] = []string{g.Permission, scope}
						}
						if tableErr := output.Table([]string{"PERMISSION", "SCOPE"}, rows); tableErr != nil {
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
		Synopsis: "Update API key",
		Usage:    "<id>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "name", Usage: "API key name"},
			cli.Flag[string]{Name: "description", Short: "d", Usage: "API key description"},
			cli.Flag[string]{Name: "expires-at", Usage: "Expiration date (RFC3339 format)"},
			cli.Flag[[]string]{Name: "permission", Short: "p", Usage: "Replace the key's permission grants. Use `permission[@envId]`, e.g. projects:jobs:run@<envId> (repeatable). " +
				"The legacy resource:action:envId form still works. Pass --permission \"\" once to clear all grants."},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				name        string
				description string
				expiresAt   string
				permissions []string
			}{
				name:        cmd.Flag[string]("name"),
				description: cmd.Flag[string]("description"),
				expiresAt:   cmd.Flag[string]("expires-at"),
				permissions: cmd.Flag[[]string]("permission"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			var expiresAt *time.Time
			if opts.expiresAt != "" {
				parsedTime, parseErr := time.Parse(time.RFC3339, opts.expiresAt)
				if parseErr != nil {
					return fmt.Errorf("invalid expires-at format (use RFC3339): %w", parseErr)
				}
				expiresAt = &parsedTime
			}
			permissions, grantsErr := permissionGrants(cmd.Ctx, c, opts.permissions)
			if grantsErr != nil {
				return grantsErr
			}

			body := map[string]any{}
			for _, field := range []struct {
				value any
				flag  string
				key   string
			}{
				{flag: "name", key: "name", value: opts.name},
				{flag: "description", key: "description", value: opts.description},
				{flag: "expires-at", key: "expiresAt", value: expiresAt},
				{flag: "permission", key: "permissions", value: permissions},
			} {
				if cmd.Flags.IsSet(field.flag) {
					body[field.key] = field.value
				}
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ApiKey]{
				Method:         http.MethodPatch,
				Path:           clitypes.ApiKey(cmd.Args[0]),
				FailureMessage: "failed to update API key",
				Body:           body,
				Render: func(types.ApiKey) error {
					output.Success("API key updated successfully")
					return nil
				},
			})
		},
	}
	return command
}

func permissionGrants(ctx context.Context, c *client.Client, rawPermissions []string) ([]types.ApiKeyPermissionGrant, error) {
	var known map[string]struct{}
	grants := make([]types.ApiKeyPermissionGrant, 0, len(rawPermissions))
	for _, raw := range rawPermissions {
		token := strings.TrimSpace(raw)
		if token == "" {
			continue
		}
		permission, environmentID, scoped := strings.Cut(token, "@")
		if !scoped && strings.Count(token, ":") == 2 {
			if known == nil {
				manifest, err := c.GetJSON[types.PermissionsManifest](ctx, clitypes.RolesAvailablePermissions())
				if err != nil {
					return nil, fmt.Errorf("failed to load permission manifest: %w", err)
				}
				known = map[string]struct{}{}
				for _, resource := range manifest.Data.Resources {
					for _, action := range resource.Actions {
						known[action.Permission] = struct{}{}
					}
				}
			}
			if _, whole := known[token]; !whole {
				separator := strings.LastIndex(token, ":")
				permission, environmentID, scoped = token[:separator], token[separator+1:], true
			}
		}
		segments := strings.Split(permission, ":")
		if len(segments) < 2 || slices.Contains(segments, "") || (scoped && environmentID == "") {
			return nil, fmt.Errorf("invalid --permission value %q (expected `permission[@envId]`)", raw)
		}
		grants = append(grants, types.ApiKeyPermissionGrant{
			Permission:    permission,
			EnvironmentID: kit.Ternary(scoped, new(environmentID), nil),
		})
	}
	return grants, nil
}
