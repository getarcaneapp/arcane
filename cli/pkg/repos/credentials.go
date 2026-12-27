package repos

import (
	"encoding/json/v2"
	"fmt"
	"net/http"
	"strconv"

	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func newCredentialsCmd() *cobra.Command {
	group := &cobra.Command{Use: "credentials", Short: "Manage reusable Git credentials"}
	group.AddCommand(&cobra.Command{Use: "list", Short: "List Git credentials without secrets", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		c, err := client.NewFromConfig(cmd.Context())
		if err != nil {
			return err
		}
		return cmdutil.Run(
			cmd,
			c,
			cmdutil.Spec[[]types.GitCredential]{
				Method:         http.MethodGet,
				Path:           clitypes.GitCredentials(),
				FailureMessage: "failed to list credentials",
				Render: func(items []types.GitCredential) error {
					rows := make([][]string, 0, len(items))
					for _, item := range items {
						rows = append(rows, []string{item.ID, item.Name, item.AuthType, item.Host, strconv.FormatInt(item.RepositoryCount, 10), output.Time(item.UpdatedAt)})
					}
					return cmdutil.PrintTable(cmd, []string{"ID", "NAME", "AUTH", "HOST", "REPOSITORIES", "UPDATED"}, rows, cmdutil.TableSummary{Resource: "Git credentials"})
				},
			},
		)
	}})
	group.AddCommand(&cobra.Command{
		Use:   "public-key <id>",
		Short: "Print the credential's OpenSSH public key",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[string]{
				Method:         http.MethodGet,
				Path:           clitypes.GitCredential(args[0]) + "/public-key",
				FailureMessage: "failed to get SSH public key",
				Render: func(key string) error {
					_, writeErr := fmt.Fprint(cmd.OutOrStdout(), key)
					return writeErr
				},
			})
		},
	})
	for _, action := range []struct {
		use, short, example, method string
		args                        int
	}{
		{
			use:     "create",
			short:   "Create a Git credential from JSON on stdin",
			example: `  echo '{"name":"github","host":"github.com","authType":"http","username":"me","token":"ghp_xxx"}' | arcane-cli repos credentials create`,
			method:  http.MethodPost,
		},
		{
			use:     "update <id>",
			short:   "Update a Git credential from JSON on stdin",
			example: `  echo '{"token":"ghp_new"}' | arcane-cli repos credentials update <id>`,
			method:  http.MethodPatch,
			args:    1,
		},
	} {
		group.AddCommand(
			&cobra.Command{
				Use:     action.use,
				Short:   action.short,
				Long:    action.short + ".\n\nFields: name, host, authType, username, token, sshKey and sshKeyPassphrase.",
				Example: action.example,
				Args:    cobra.ExactArgs(action.args),
				RunE: func(cmd *cobra.Command, args []string) error {
					c, err := client.NewFromConfig(cmd.Context())
					if err != nil {
						return err
					}
					path := clitypes.GitCredentials()
					if len(args) > 0 {
						path = clitypes.GitCredential(args[0])
					}
					var input map[string]string
					if err = json.UnmarshalRead(cmd.InOrStdin(), &input); err != nil {
						return fmt.Errorf("invalid credential JSON on stdin: %w", err)
					}
					return cmdutil.Run(
						cmd,
						c,
						cmdutil.Spec[types.GitCredential]{
							Method:         action.method,
							Path:           path,
							Body:           input,
							FailureMessage: "failed to save credential",
							Render: func(item types.GitCredential) error {
								output.Success("Credential %s saved", item.Name)
								output.KeyValue("ID", item.ID)
								return nil
							},
						},
					)
				},
			},
		)
	}
	var force bool
	remove := &cobra.Command{Use: "delete <id>", Short: "Delete an unused Git credential", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		c, err := client.NewFromConfig(cmd.Context())
		if err != nil {
			return err
		}
		return cmdutil.RunDelete(
			cmd,
			c,
			cmdutil.DeleteSpec{
				Path:           clitypes.GitCredential(args[0]),
				Force:          force,
				Prompt:         "Delete credential " + args[0] + "?",
				FailureMessage: "failed to delete credential",
				SuccessMessage: "Credential " + args[0] + " deleted",
			},
		)
	}}
	remove.Flags().BoolVarP(&force, "force", "f", false, "Skip confirmation")
	group.AddCommand(remove)
	return group
}
