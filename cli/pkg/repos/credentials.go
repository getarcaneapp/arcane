package repos

import (
	"encoding/json/v2"
	"fmt"
	"net/http"
	"os"
	"strconv"

	"github.com/ofkm/cli"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func newCredentialsCmd() *cli.Command {
	commands := cli.Commands{&cli.Command{
		Name:     "list",
		Synopsis: "List Git credentials without secrets",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			c, err := client.NewFromConfig(cmd.Ctx)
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
							rows = append(rows, []string{item.ID, item.Name, item.AuthType, item.Host, strconv.FormatInt(item.RepositoryCount, 10), item.UpdatedAt.Format("2006-01-02 15:04:05")})
						}
						return output.Table([]string{"ID", "NAME", "AUTH", "HOST", "REPOSITORIES", "UPDATED"}, rows)
					},
				},
			)
		},
	}}
	for _, action := range []struct {
		name, usage, method string
		args                int
	}{{name: "create", method: http.MethodPost}, {name: "update", usage: "<id>", method: http.MethodPatch, args: 1}} {
		commands = append(commands,
			&cli.Command{
				Name:     action.name,
				Usage:    action.usage,
				Synopsis: "Read credential JSON from stdin (name, host, authType, username, token, sshKey, sshKeyPassphrase)",
				Before:   cmdutil.ExactArgs(action.args),
				Run: func(cmd *cli.Context) error {
					c, err := client.NewFromConfig(cmd.Ctx)
					if err != nil {
						return err
					}
					path := clitypes.GitCredentials()
					if len(cmd.Args) > 0 {
						path = clitypes.GitCredential(cmd.Args[0])
					}
					var input map[string]string
					if err = json.UnmarshalRead(os.Stdin, &input); err != nil {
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
								output.KeyValue("ID", item.ID)
								output.KeyValue("Name", item.Name)
								return nil
							},
						},
					)
				},
			},
		)
	}
	remove := &cli.Command{
		Name:     "delete",
		Synopsis: "Delete an unused Git credential",
		Usage:    "<id>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Skip confirmation"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			force := cmd.Flag[bool]("force")

			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(
				cmd,
				c,
				cmdutil.DeleteSpec{
					Path:           clitypes.GitCredential(cmd.Args[0]),
					Force:          force,
					Prompt:         "Delete credential " + cmd.Args[0] + "?",
					FailureMessage: "failed to delete credential",
					SuccessMessage: "Credential deleted",
				},
			)
		},
	}
	return &cli.Command{
		Name:     "credentials",
		Synopsis: "Manage reusable Git credentials",
		Commands: append(commands, remove),
	}
}
