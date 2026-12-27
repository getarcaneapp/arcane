package apikeys

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var keyResource = cmdutil.NamedResource[types.ApiKey]{
	Singular: "API key",
	Plural:   "API keys",
	ListPath: clitypes.ApiKeys(),
	GetPath:  clitypes.ApiKey,
	ListCmd:  "arcane-cli admin api-keys list",
	Identify: func(key types.ApiKey) (string, string) { return key.ID, key.Name },
}

func Command() *cobra.Command {
	command := &cobra.Command{
		Use:     "api-keys",
		Aliases: []string{"apikey", "key"},
		Short:   "Manage API keys",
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
		search        cmdutil.SearchFlags
		limit         int
		start         int
		all           bool
		expiresWithin int
	}
	command := &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List API keys",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			query := opts.search.Query()
			if opts.expiresWithin > 0 {
				query.Set("expiresWithinDays", strconv.Itoa(opts.expiresWithin))
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.ApiKey]{
				Resource: "API keys",
				Endpoint: clitypes.ApiKeys(),
				Query:    query,
				Params:   cmdutil.ListParams{Resource: "apikeys", Limit: opts.limit, FallbackDefault: 20, Start: opts.start, All: opts.all},
				Headers:  []string{"ID", "NAME", "DESCRIPTION", "TYPE", "PERMISSIONS", "EXPIRES", "LAST USED"},
				Row: func(key types.ApiKey) []string {
					lastUsed := cmp.Or(output.Time(kit.FromPtr(key.LastUsedAt)), "Never")
					return []string{
						key.ID,
						key.Name,
						kit.FromPtr(key.Description),
						kit.Ternary(key.Kind == "personal", "Personal", "Scoped"),
						kit.Ternary(key.Kind == "personal", "Same as owner", strconv.Itoa(len(key.Permissions))),
						cmp.Or(output.Time(kit.FromPtr(key.ExpiresAt)), "Never"),
						lastUsed,
					}
				},
			})
		},
	}
	opts.search.Register(command, "name or description", "name", "expiresAt", "lastUsedAt")
	command.Flags().IntVar(&opts.expiresWithin, "expires-within", 0, "Only show keys that have expired or expire within this many days")
	command.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of API keys to show")
	command.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	command.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	return command
}

func newCreateCmd() *cobra.Command {
	var opts struct {
		description string
		expiresAt   string
		permissions []string
	}
	command := &cobra.Command{
		Use:          "create <name>",
		Short:        "Create a new API key",
		Example:      `  arcane-cli admin api-keys create ci --permission projects:deploy --expires-at 2027-01-31T00:00:00Z`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			grants, grantsErr := permissionGrants(cmd.Context(), c, opts.permissions)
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
					Name:        args[0],
					Permissions: grants,
					Description: kit.Ternary(opts.description != "", &opts.description, nil),
					ExpiresAt:   expiresAt,
				},
				Render: func(data types.ApiKeyCreatedDto) error {
					output.Success("API key %s created", data.Name)
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Name)
					output.KeyValue("Key", data.Key)
					output.KeyValue("Created", data.CreatedAt)
					output.Warning("Copy the key now. It will not be shown again.")
					return nil
				},
			})
		},
	}
	command.Flags().StringVarP(&opts.description, "description", "d", "", "Description for the API key")
	command.Flags().StringVar(&opts.expiresAt, "expires-at", "", "Expiration date (RFC3339, e.g. 2027-01-31T00:00:00Z)")
	command.Flags().StringArrayVarP(&opts.permissions, "permission", "p", nil,
		"Permission to grant as `permission[@envId]`, e.g. projects:deploy@<envId> (repeatable, required). "+
			"Omit @envId for a global grant. The legacy resource:action:envId form still works. Cannot exceed your own permissions.")
	_ = command.MarkFlagRequired("permission")
	return command
}

func newDeleteCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	command := &cobra.Command{
		Use:          "delete <id|name>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete API key",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			key, err := keyResource.Find(cmd, c, args[0])
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Delete API key %s? Anything that uses it stops working.", key.Name),
				Path:           clitypes.ApiKey(key.ID),
				FailureMessage: "failed to delete API key",
				SuccessMessage: fmt.Sprintf("API key %s deleted", key.Name),
			})
		},
	}
	command.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return command
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "get <id|name>",
		Short:        "Get API key details",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			key, err := keyResource.Find(cmd, c, args[0])
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ApiKey]{
				Method:         http.MethodGet,
				Path:           clitypes.ApiKey(key.ID),
				FailureMessage: "failed to get API key",
				Render: func(data types.ApiKey) error {
					output.Header("API Key Details")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Name)
					output.KeyValue("Description", kit.FromPtr(data.Description))
					output.KeyValue("Key Prefix", data.KeyPrefix)
					output.KeyValue("Created", data.CreatedAt)
					output.KeyValue("Last Used", cmp.Or(output.Time(kit.FromPtr(data.LastUsedAt)), "Never"))
					output.KeyValue("Expires", cmp.Or(output.Time(kit.FromPtr(data.ExpiresAt)), "Never"))
					if data.Kind == "personal" {
						output.KeyValue("Permissions", "Same as the owner's")
						return nil
					}
					rows := make([][]string, len(data.Permissions))
					for i, g := range data.Permissions {
						rows[i] = []string{g.Permission, cmp.Or(kit.FromPtr(g.EnvironmentID), "All agents")}
					}
					return cmdutil.PrintTable(cmd, []string{"PERMISSION", "AGENT"}, rows, cmdutil.TableSummary{Resource: "permissions"})
				},
			})
		},
	}
}

func newUpdateCmd() *cobra.Command {
	var opts struct {
		name        string
		description string
		expiresAt   string
		permissions []string
	}
	command := &cobra.Command{
		Use:          "update <id|name>",
		Short:        "Update API key",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			key, err := keyResource.Find(cmd, c, args[0])
			if err != nil {
				return err
			}

			var expiresAt *time.Time
			if opts.expiresAt != "" {
				parsedTime, parseErr := time.Parse(time.RFC3339, opts.expiresAt)
				if parseErr != nil {
					return fmt.Errorf("invalid --expires-at format (use RFC3339): %w", parseErr)
				}
				expiresAt = &parsedTime
			}
			permissions, grantsErr := permissionGrants(cmd.Context(), c, opts.permissions)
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
				if cmd.Flags().Changed(field.flag) {
					body[field.key] = field.value
				}
			}

			if len(body) == 0 {
				return errors.New("nothing to change; pass at least one of --name, --description, --expires-at or --permission")
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ApiKey]{
				Method:         http.MethodPatch,
				Path:           clitypes.ApiKey(key.ID),
				FailureMessage: "failed to update API key",
				Body:           body,
				Render: func(data types.ApiKey) error {
					output.Success("API key %s updated", data.Name)
					return nil
				},
			})
		},
	}
	command.Flags().StringVar(&opts.name, "name", "", "Name of the API key")
	command.Flags().StringVarP(&opts.description, "description", "d", "", "Description of the API key")
	command.Flags().StringVar(&opts.expiresAt, "expires-at", "", "Expiration date (RFC3339, e.g. 2027-01-31T00:00:00Z)")
	command.Flags().StringArrayVarP(&opts.permissions, "permission", "p", nil,
		"Replace the key's permission grants. Use `permission[@envId]`, e.g. projects:jobs:run@<envId> (repeatable). "+
			"The legacy resource:action:envId form still works. Pass --permission \"\" once to clear all grants.")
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
