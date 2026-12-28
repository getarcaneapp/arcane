package podman

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/spf13/cobra"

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
	ListCmd:           "arcane-cli podman secrets list",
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

func newSecretsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "secrets",
		Aliases: []string{"secret"},
		Short:   "Manage Podman secrets",
	}
	cmd.AddCommand(
		newSecretListCmd(),
		newSecretInspectCmd(),
		newSecretCreateCmd(),
		newSecretUpdateCmd(),
		newSecretDeleteCmd(),
	)
	return cmd
}

func secretValue(cmd *cobra.Command, file, label string) (string, error) {
	if file == "" {
		return cmdutil.ReadSecret(cmd, "", label, "file")
	}
	content, err := cmdutil.ReadInput(cmd, file, "the secret value")
	return string(content), err
}

func newSecretListCmd() *cobra.Command {
	var opts struct {
		cmdutil.SearchFlags
		limit int
		start int
		all   bool
	}
	cmd := &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List Podman secrets",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.PodmanSecret]{
				Resource: "Podman secrets",
				Endpoint: internaltypes.PodmanSecrets(c.EnvID()),
				Query:    opts.Query(),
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
						output.Time(secret.CreatedAt),
					}
				},
			})
		},
	}
	cmd.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of secrets to show")
	cmd.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	cmd.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	opts.Register(cmd, "name, ID or driver", "name", "driver", "createdAt", "updatedAt")
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newSecretInspectCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "inspect <secret>",
		Aliases:      []string{"get"},
		Short:        "Show Podman secret metadata",
		Long:         "Show a Podman secret's metadata. The secret value is never returned.",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.PodmanSecret]{
				Method:         http.MethodGet,
				Path:           internaltypes.PodmanSecret(c.EnvID(), args[0]),
				FailureMessage: "failed to inspect Podman secret",
				Render: func(data types.PodmanSecret) error {
					output.Header("Secret Details")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Spec.Name)
					output.KeyValue("Driver", data.Spec.Driver.Name)
					output.KeyValue("Created", data.CreatedAt)
					output.KeyValue("Updated", data.UpdatedAt)
					for _, key := range slices.Sorted(maps.Keys(data.Spec.Labels)) {
						output.KeyValue("Label", key+"="+data.Spec.Labels[key])
					}
					return nil
				},
			})
		},
	}
	cmdutil.SetResource(secretRef, cmd)
	return cmd
}

func newSecretCreateCmd() *cobra.Command {
	var opts struct {
		labels        map[string]string
		driverOptions map[string]string
		file          string
		driver        string
	}
	cmd := &cobra.Command{
		Use:          "create <name>",
		Short:        "Create a Podman secret",
		Example:      `  arcane-cli podman secrets create db-password --file ./password.txt`,
		Long:         "Create a Podman secret from --file, or from a hidden prompt (or one line of stdin) when --file is omitted.",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			data, err := secretValue(cmd, opts.file, "Secret value")
			if err != nil {
				return err
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.PodmanSecretCreateResponse]{
				Method: http.MethodPost,
				Path:   internaltypes.PodmanSecrets(c.EnvID()),
				Body: types.PodmanSecretCreateRequest{
					Name:          args[0],
					Data:          data,
					Driver:        opts.driver,
					DriverOptions: opts.driverOptions,
					Labels:        opts.labels,
				},
				FailureMessage: "failed to create Podman secret",
				Render: func(created types.PodmanSecretCreateResponse) error {
					output.Success("Secret %s created", args[0])
					output.KeyValue("ID", created.ID)
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.file, "file", "", "Read the secret value from this file (- for stdin, keeping line breaks)")
	cmd.Flags().StringVar(&opts.driver, "driver", "", "Secret driver (default file)")
	cmd.Flags().StringToStringVar(&opts.driverOptions, "driver-opt", nil, "Secret driver option (KEY=VALUE)")
	cmd.Flags().StringToStringVar(&opts.labels, "label", nil, "Label (KEY=VALUE)")
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func newSecretUpdateCmd() *cobra.Command {
	var opts struct {
		labels        map[string]string
		driverOptions map[string]string
		file          string
		driver        string
	}
	cmd := &cobra.Command{
		Use:     "update <name>",
		Aliases: []string{"replace"},
		Short:   "Replace a Podman secret's value",
		Long: "Replace a Podman secret's value from --file, or from a hidden prompt (or one line of stdin) when --file is omitted. " +
			"Podman replaces the whole secret, so pass --driver, --driver-opt and --label again to keep them.",
		Example:      "  arcane-cli podman secrets update db-password --file password.txt",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			data, err := secretValue(cmd, opts.file, "New secret value")
			if err != nil {
				return err
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.PodmanSecret]{
				Method: http.MethodPut,
				Path:   internaltypes.PodmanSecret(c.EnvID(), args[0]),
				Body: types.PodmanSecretUpdateRequest{
					Data:          data,
					Driver:        opts.driver,
					DriverOptions: opts.driverOptions,
					Labels:        opts.labels,
				},
				FailureMessage: "failed to update Podman secret",
				Render: func(updated types.PodmanSecret) error {
					output.Success("Secret %s updated", args[0])
					output.KeyValue("ID", updated.ID)
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.file, "file", "", "Read the new secret value from this file (- for stdin, keeping line breaks)")
	cmd.Flags().StringVar(&opts.driver, "driver", "", "Secret driver (default file)")
	cmd.Flags().StringToStringVar(&opts.driverOptions, "driver-opt", nil, "Secret driver option (KEY=VALUE)")
	cmd.Flags().StringToStringVar(&opts.labels, "label", nil, "Label (KEY=VALUE)")
	cmdutil.SetResource(secretRef, cmd)
	return cmd
}

func newSecretDeleteCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	cmd := &cobra.Command{
		Use:          "delete <secret>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete a Podman secret",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Delete secret %s? Podman does not keep a copy of its value.", args[0]),
				Path:           internaltypes.PodmanSecret(c.EnvID(), args[0]),
				FailureMessage: "failed to delete Podman secret",
				SuccessMessage: fmt.Sprintf("Secret %s deleted", args[0]),
			})
		},
	}
	cmdutil.SetResource(secretRef, cmd)
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return cmd
}
