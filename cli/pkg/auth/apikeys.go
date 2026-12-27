package auth

import (
	"cmp"
	"fmt"
	"net/http"
	"time"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var apiKeyResource = cmdutil.NamedResource[types.ApiKey]{
	Singular: "API key",
	Plural:   "API keys",
	ListPath: clitypes.AuthMeApiKeys(),
	ListCmd:  "arcane-cli auth api-keys list",
	Identify: func(key types.ApiKey) (string, string) { return key.ID, key.Name },
}

func newAPIKeysCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "api-keys",
		Aliases: []string{"apikeys", "key"},
		Short:   "Manage your own API keys",
		Long: "Manage the current user's personal API keys. Personal keys inherit the owner's role permissions. Creating and " +
			"deleting them requires a session login (an API key cannot mint or remove other keys).",
	}
	cmd.AddCommand(newAPIKeysListCmd(), newAPIKeysCreateCmd(), newAPIKeysDeleteCmd())
	return cmd
}

func newAPIKeysListCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List your API keys",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.ApiKey]{
				Method:         http.MethodGet,
				Path:           clitypes.AuthMeApiKeys(),
				FailureMessage: "failed to list API keys",
				Render: func(data []types.ApiKey) error {
					if len(data) == 0 {
						output.Info("You have no personal API keys. Create one with `arcane-cli auth api-keys create <name>`")
						return nil
					}

					headers := []string{"ID", "NAME", "KIND", "PREFIX", "EXPIRES", "LAST USED", "CREATED"}
					rows := make([][]string, len(data))
					for i, key := range data {
						rows[i] = []string{
							key.ID,
							key.Name,
							key.Kind,
							key.KeyPrefix,
							cmp.Or(output.Time(kit.FromPtr(key.ExpiresAt)), "Never"),
							cmp.Or(output.Time(kit.FromPtr(key.LastUsedAt)), "Never"),
							output.Time(key.CreatedAt),
						}
					}
					return output.Table(headers, rows)
				},
			})
		},
	}
}

func newAPIKeysCreateCmd() *cobra.Command {
	var opts struct {
		description string
		expiresAt   string
	}
	cmd := &cobra.Command{
		Use:          "create <name>",
		Short:        "Create a personal API key",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			var expiresAt *time.Time
			if opts.expiresAt != "" {
				parsed, parseErr := time.Parse(time.RFC3339, opts.expiresAt)
				if parseErr != nil {
					return fmt.Errorf("invalid --expires-at format (use RFC3339): %w", parseErr)
				}
				expiresAt = &parsed
			}

			return cmdutil.SessionError(cmd, cmdutil.Run(cmd, c, cmdutil.Spec[types.ApiKeyCreatedDto]{
				Method: http.MethodPost,
				Path:   clitypes.AuthMeApiKeys(),
				Body: types.ApiKey{
					Name:        args[0],
					Description: kit.Ternary(cmd.Flags().Changed("description"), &opts.description, nil),
					ExpiresAt:   expiresAt,
				},
				FailureMessage: "failed to create API key",
				Render: func(data types.ApiKeyCreatedDto) error {
					output.Success("API key %s created", data.Name)
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Name)
					output.Warning("Copy the key now. It will not be shown again.")
					output.KeyValue("Key", data.Key)
					return nil
				},
			}))
		},
	}
	cmd.Flags().StringVar(&opts.description, "description", "", "Description of the API key")
	cmd.Flags().StringVar(&opts.expiresAt, "expires-at", "", "Expiration date (RFC3339, e.g. 2027-01-31T00:00:00Z)")
	return cmd
}

func newAPIKeysDeleteCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	cmd := &cobra.Command{
		Use:          "delete <id|name>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete one of your API keys",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			key, err := apiKeyResource.Find(cmd, c, args[0])
			if err != nil {
				return err
			}
			return cmdutil.SessionError(cmd, cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Delete API key %s? Anything that uses it stops working.", key.Name),
				Path:           clitypes.AuthMeApiKey(key.ID),
				FailureMessage: "failed to delete API key",
				SuccessMessage: fmt.Sprintf("API key %s deleted", key.Name),
			}))
		},
	}
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Force deletion without confirmation")
	return cmd
}
