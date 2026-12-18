package auth

import (
	"fmt"
	"net/http"
	"time"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func newAPIKeysCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "api-keys",
		Aliases:  []string{"apikeys", "key"},
		Synopsis: "Manage your own API keys",
		Help: "Manage the current user's personal API keys. Personal keys inherit the owner's role permissions. Creating and " +
			"deleting them requires a session login (an API key cannot mint or remove other keys).",
		Commands: cli.Commands{
			newAPIKeysListCmd(),
			newAPIKeysCreateCmd(),
			newAPIKeysDeleteCmd(),
		},
	}
	return cmd
}

func newAPIKeysListCmd() *cli.Command {
	return &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List your API keys",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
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
						output.Info("No API keys found")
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
							kit.Ternary(key.ExpiresAt != nil, kit.FromPtr(key.ExpiresAt).Format("2006-01-02 15:04"), "never"),
							kit.Ternary(key.LastUsedAt != nil, kit.FromPtr(key.LastUsedAt).Format("2006-01-02 15:04"), "never"),
							key.CreatedAt.Format("2006-01-02 15:04"),
						}
					}
					return output.Table(headers, rows)
				},
			})
		},
	}
}

func newAPIKeysCreateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "create",
		Synopsis: "Create a personal API key",
		Usage:    "<name>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "description", Usage: "Description of the API key"},
			cli.Flag[string]{Name: "expires-at", Usage: "Expiration date (RFC3339 format)"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				description string
				expiresAt   string
			}{
				description: cmd.Flag[string]("description"),
				expiresAt:   cmd.Flag[string]("expires-at"),
			}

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

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ApiKeyCreatedDto]{
				Method: http.MethodPost,
				Path:   clitypes.AuthMeApiKeys(),
				Body: types.ApiKey{
					Name:        cmd.Args[0],
					Description: kit.Ternary(cmd.Flags.IsSet("description"), &opts.description, nil),
					ExpiresAt:   expiresAt,
				},
				FailureMessage: "failed to create API key",
				Render: func(data types.ApiKeyCreatedDto) error {
					output.Success("API key created")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Name)
					output.Warning("The key secret is shown only once — store it now:")
					output.KeyValue("Key", data.Key)
					return nil
				},
			})
		},
	}
	return cmd
}

func newAPIKeysDeleteCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "delete",
		Aliases:  []string{"rm", "remove"},
		Synopsis: "Delete one of your API keys",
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
				Path:           clitypes.AuthMeApiKey(cmd.Args[0]),
				FailureMessage: "failed to delete API key",
				SuccessMessage: "API key deleted",
			})
		},
	}
	return cmd
}
