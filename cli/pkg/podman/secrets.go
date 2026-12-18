package podman

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ofkm/cli"

	"kit.getarcane.app/acfs"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	internaltypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var secretRef = cmdutil.ResourceRef[types.PodmanSecret, types.PodmanSecret]{
	EnvironmentScoped: true,
	Singular:          "Podman secret",
	Plural:            "Podman secrets",
	IDHint:            "the secret ID",
	ListCmd:           "arcane podman secrets list",
	SearchCandidates: func(ctx context.Context, c *client.Client, identifier string) ([]types.PodmanSecret, error) {
		return searchPodman(ctx, c, internaltypes.PodmanSecrets(c.EnvID()), func(secret types.PodmanSecret) bool {
			return secret.Spec.Name == identifier || cmdutil.LooksLikeIDPrefix(strings.ToLower(identifier)) && strings.HasPrefix(secret.ID, strings.ToLower(identifier))
		})
	},
	Label: func(secret types.PodmanSecret) string {
		return fmt.Sprintf("%s (%s)", secret.Spec.Name, secret.ID[:min(len(secret.ID), 12)])
	},
	Promote: func(secret types.PodmanSecret) *types.PodmanSecret {
		return &secret
	},
	IdentifierOf: func(secret types.PodmanSecret) string {
		return secret.Spec.Name
	},
	Exact: func(secret types.PodmanSecret, identifierLower, original string) bool {
		return secret.Spec.Name == original || secret.ID == identifierLower
	},
}

func newSecretsCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "secrets",
		Aliases:  []string{"secret"},
		Synopsis: "Manage Podman secrets",
		Commands: cli.Commands{
			newSecretListCmd(),
			newSecretInspectCmd(),
			newSecretCreateCmd(),
			newSecretUpdateCmd(),
			newSecretDeleteCmd(),
		},
	}
	return cmd
}

func newSecretListCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List Podman secrets",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of secrets to show"},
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

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.PodmanSecret]{
				Resource: "secrets",
				Endpoint: internaltypes.PodmanSecrets(c.EnvID()),
				Params: cmdutil.ListParams{
					Resource:        "secrets",
					Limit:           opts.limit,
					FallbackDefault: 20,
					Start:           opts.start,
					All:             opts.all,
				},
				Headers: []string{"ID", "NAME", "DRIVER", "CREATED"},
				Row: func(secret types.PodmanSecret) []string {
					return []string{
						secret.ID[:min(len(secret.ID), 12)],
						secret.Spec.Name,
						secret.Spec.Driver.Name,
						secret.CreatedAt.Format("2006-01-02 15:04"),
					}
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newSecretInspectCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "inspect",
		Aliases:  []string{"get"},
		Synopsis: "Show Podman secret metadata",
		Usage:    "<secret>",
		Help:     "Show a Podman secret's metadata. The secret value is never returned.",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.PodmanSecret]{
				Method:         http.MethodGet,
				Path:           internaltypes.PodmanSecret(c.EnvID(), cmd.Args[0]),
				FailureMessage: "failed to inspect Podman secret",
				Render: func(data types.PodmanSecret) error {
					output.Header("Secret Details")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Spec.Name)
					output.KeyValue("Driver", cmp.Or(data.Spec.Driver.Name, "-"))
					output.KeyValue("Created", data.CreatedAt.Format("2006-01-02 15:04"))
					output.KeyValue("Updated", data.UpdatedAt.Format("2006-01-02 15:04"))
					for _, key := range slices.Sorted(maps.Keys(data.Spec.Labels)) {
						output.KeyValue("Label "+key, data.Spec.Labels[key])
					}
					return nil
				},
			})
		},
	}
	cmdutil.SetResource(secretRef, cmd)
	return cmd
}

func newSecretCreateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "create",
		Synopsis: "Create a Podman secret",
		Usage:    "<name>",
		Help:     "Create a Podman secret from --file, or from a hidden prompt (or one line of stdin) when --file is omitted.",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "file", Usage: "Read the secret value from this file"},
			cli.Flag[string]{Name: "driver", Usage: "Secret driver (default file)"},
			cli.Flag[[]string]{Name: "label", Usage: "Label (KEY=VALUE)"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			labels, err := cmdutil.KeyValues(cmd.Flag[[]string]("label"))
			if err != nil {
				return err
			}
			opts := struct {
				labels map[string]string
				file   string
				driver string
			}{
				labels: labels,
				file:   cmd.Flag[string]("file"),
				driver: cmd.Flag[string]("driver"),
			}

			data, err := func() (string, error) {
				if opts.file == "" {
					return output.Secret(cmd.Ctx, os.Stdin, output.Stderr(), "Secret value", "file")
				}
				filePath, absErr := filepath.Abs(opts.file)
				if absErr != nil {
					return "", absErr
				}
				content, readErr := acfs.Host{Special: true}.ReadFile(cmd.Ctx, filePath)
				return string(content), readErr
			}()
			if err != nil {
				return fmt.Errorf("failed to read secret value: %w", err)
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.PodmanSecretCreateResponse]{
				Method: http.MethodPost,
				Path:   internaltypes.PodmanSecrets(c.EnvID()),
				Body: types.PodmanSecretCreateRequest{
					Name:   cmd.Args[0],
					Data:   data,
					Driver: opts.driver,
					Labels: opts.labels,
				},
				FailureMessage: "failed to create Podman secret",
				Render: func(created types.PodmanSecretCreateResponse) error {
					output.Success("Secret %s created successfully", cmd.Args[0])
					output.KeyValue("ID", cmp.Or(created.ID, "-"))
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func newSecretUpdateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "update",
		Aliases:  []string{"replace"},
		Synopsis: "Replace a Podman secret's value",
		Usage:    "<name>",
		Help: "Replace a Podman secret's value from --file, or from a hidden prompt (or one line of stdin) when --file is omitted. " +
			"Podman replaces the whole secret, so pass --driver and --label again to keep them.",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "file", Usage: "Read the new secret value from this file"},
			cli.Flag[string]{Name: "driver", Usage: "Secret driver (default file)"},
			cli.Flag[[]string]{Name: "label", Usage: "Label (KEY=VALUE)"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			labels, err := cmdutil.KeyValues(cmd.Flag[[]string]("label"))
			if err != nil {
				return err
			}
			opts := struct {
				labels map[string]string
				file   string
				driver string
			}{
				labels: labels,
				file:   cmd.Flag[string]("file"),
				driver: cmd.Flag[string]("driver"),
			}

			data, err := func() (string, error) {
				if opts.file == "" {
					return output.Secret(cmd.Ctx, os.Stdin, output.Stderr(), "New secret value", "file")
				}
				filePath, absErr := filepath.Abs(opts.file)
				if absErr != nil {
					return "", absErr
				}
				content, readErr := acfs.Host{Special: true}.ReadFile(cmd.Ctx, filePath)
				return string(content), readErr
			}()
			if err != nil {
				return fmt.Errorf("failed to read secret value: %w", err)
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.PodmanSecret]{
				Method: http.MethodPut,
				Path:   internaltypes.PodmanSecret(c.EnvID(), cmd.Args[0]),
				Body: types.PodmanSecretUpdateRequest{
					Data:   data,
					Driver: opts.driver,
					Labels: opts.labels,
				},
				FailureMessage: "failed to update Podman secret",
				Render: func(updated types.PodmanSecret) error {
					output.Success("Secret %s updated successfully", cmd.Args[0])
					output.KeyValue("ID", cmp.Or(updated.ID, "-"))
					return nil
				},
			})
		},
	}
	cmdutil.SetResource(secretRef, cmd)
	return cmd
}

func newSecretDeleteCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "delete",
		Aliases:  []string{"rm", "remove"},
		Synopsis: "Delete a Podman secret",
		Usage:    "<secret>",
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
				Prompt:         fmt.Sprintf("Are you sure you want to delete secret %s?", cmd.Args[0]),
				Path:           internaltypes.PodmanSecret(c.EnvID(), cmd.Args[0]),
				FailureMessage: "failed to delete Podman secret",
				SuccessMessage: fmt.Sprintf("Secret %s deleted successfully", cmd.Args[0]),
			})
		},
	}
	cmdutil.SetResource(secretRef, cmd)
	return cmd
}
