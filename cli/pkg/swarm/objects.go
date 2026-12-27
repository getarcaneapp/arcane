package swarm

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	mobySwarm "github.com/moby/moby/api/types/swarm"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	objectKind[T any] struct {
		list     func(envID string) string
		item     func(envID, id string) string
		describe func(T) object
		update   func(labels map[string]string, version uint64) any
		singular string
		plural   string
	}

	object struct {
		created time.Time
		updated time.Time
		labels  map[string]string
		id      string
		name    string
		driver  string
		engine  string
		data    []byte
		version uint64
	}

	objectOptions struct {
		labels map[string]string
		file   string
		driver string
		engine string
	}
)

var (
	configKind = objectKind[types.SwarmConfig]{
		singular: "config",
		plural:   "configs",
		list:     clitypes.SwarmConfigs,
		item:     clitypes.SwarmConfig,
		describe: func(config types.SwarmConfig) object {
			return object{
				id:      config.ID,
				name:    config.Spec.Name,
				labels:  config.Spec.Labels,
				data:    config.Spec.Data,
				engine:  kit.FromPtr(config.Spec.Templating).Name,
				version: config.Version.Index,
				created: config.CreatedAt,
				updated: config.UpdatedAt,
			}
		},
		update: func(labels map[string]string, version uint64) any {
			return types.SwarmConfigUpdateRequest{Labels: labels, Version: version}
		},
	}

	secretKind = objectKind[types.SwarmSecret]{
		singular: "secret",
		plural:   "secrets",
		list:     clitypes.SwarmSecrets,
		item:     clitypes.SwarmSecret,
		describe: func(secret types.SwarmSecret) object {
			return object{
				id:      secret.ID,
				name:    secret.Spec.Name,
				labels:  secret.Spec.Labels,
				driver:  kit.FromPtr(secret.Spec.Driver).Name,
				engine:  kit.FromPtr(secret.Spec.Templating).Name,
				version: secret.Version.Index,
				created: secret.CreatedAt,
				updated: secret.UpdatedAt,
			}
		},
		update: func(labels map[string]string, version uint64) any {
			return types.SwarmSecretUpdateRequest{Labels: labels, Version: version}
		},
	}
)

func newConfigsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "configs",
		Aliases: []string{"config"},
		Short:   "Manage swarm configs",
	}
	cmd.AddCommand(objectCommands(configKind)...)
	cmd.AddCommand(newConfigGetCmd(), newConfigCreateCmd())
	return cmd
}

func newSecretsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "secrets",
		Aliases: []string{"secret"},
		Short:   "Manage swarm secrets",
	}
	cmd.AddCommand(objectCommands(secretKind)...)
	cmd.AddCommand(newSecretGetCmd(), newSecretCreateCmd())
	return cmd
}

func objectRef[T any](kind objectKind[T]) cmdutil.ResourceRef[T, T] {
	return cmdutil.ResourceRef[T, T]{
		EnvironmentScoped: true,
		Singular:          kind.singular,
		Plural:            kind.plural,
		IDHint:            "the " + kind.singular + " ID",
		ListCmd:           "arcane-cli swarm " + kind.plural + " list",
		ListPath:          kind.list,
		Matches: func(item T, identifierLower, original string) bool {
			found := kind.describe(item)
			return found.name == original || len(identifierLower) >= 4 && strings.HasPrefix(found.id, identifierLower)
		},
		Exact: func(item T, identifierLower, original string) bool {
			found := kind.describe(item)
			return found.name == original || found.id == identifierLower
		},
		Label: func(item T) string {
			found := kind.describe(item)
			return fmt.Sprintf("%s (%s)", found.name, found.id[:min(len(found.id), 12)])
		},
		Promote:      func(item T) *T { return &item },
		IdentifierOf: func(item T) string { return kind.describe(item).id },
	}
}

func objectCommands[T any](kind objectKind[T]) []*cobra.Command {
	return []*cobra.Command{
		newListCmd(listSpec[T]{
			use:      "list",
			short:    "List swarm " + kind.plural,
			resource: kind.plural,
			endpoint: agentEndpoint(kind.list),
			sorts:    []string{"name", "createdAt", "updatedAt"},
			headers:  []string{"ID", "NAME", "CREATED", "UPDATED"},
			row: func(item T) []string {
				found := kind.describe(item)
				return []string{
					found.id[:min(len(found.id), 12)],
					found.name,
					found.created.Format(time.RFC3339),
					found.updated.Format(time.RFC3339),
				}
			},
		}),
		newObjectUpdateCmd(kind),
		newObjectDeleteCmd(kind),
	}
}

func newObjectUpdateCmd[T any](kind objectKind[T]) *cobra.Command {
	var labels labelOptions
	cmd := &cobra.Command{
		Use:   fmt.Sprintf("update <%s>", kind.singular),
		Short: "Change the labels of a swarm " + kind.singular,
		Long: fmt.Sprintf("Change the labels of a swarm %s. Docker does not allow changing its content. "+
			"To do that, create a new %s and point the service at it.", kind.singular, kind.singular),
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, item, err := resolve(cmd, objectRef(kind), args[0])
			if err != nil {
				return err
			}
			found := kind.describe(*item)
			return cmdutil.Run(cmd, c, cmdutil.Spec[T]{
				Method:         http.MethodPut,
				Path:           kind.item(c.EnvID(), found.id),
				Body:           kind.update(labels.apply(found.labels), found.version),
				FailureMessage: fmt.Sprintf("failed to update %s %s", kind.singular, found.name),
				Render: func(T) error {
					output.Success("Labels of %s %s updated", kind.singular, found.name)
					return nil
				},
			})
		},
	}
	addLabelFlags(cmd, &labels)
	cmd.MarkFlagsOneRequired("label", "label-rm")
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newObjectDeleteCmd[T any](kind objectKind[T]) *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          fmt.Sprintf("delete <%s>", kind.singular),
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete a swarm " + kind.singular,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, item, err := resolve(cmd, objectRef(kind), args[0])
			if err != nil {
				return err
			}
			found := kind.describe(*item)
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          force,
				Prompt:         fmt.Sprintf("Delete %s %s? Its content cannot be recovered from the swarm.", kind.singular, found.name),
				Path:           kind.item(c.EnvID(), found.id),
				FailureMessage: fmt.Sprintf("failed to delete %s %s", kind.singular, found.name),
				SuccessMessage: fmt.Sprintf("Swarm %s %s deleted", kind.singular, found.name),
			})
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func printObject(title string, found object) {
	output.Header("%s", title)
	printFields(
		[2]string{"ID", found.id},
		[2]string{"Name", found.name},
		[2]string{"Driver", found.driver},
		[2]string{"Template driver", found.engine},
		[2]string{"Created", found.created.Format(time.RFC3339)},
		[2]string{"Updated", found.updated.Format(time.RFC3339)},
	)
	printLabels("Labels", found.labels)
}

func newConfigGetCmd() *cobra.Command {
	var content bool
	cmd := &cobra.Command{
		Use:          "get <config>",
		Aliases:      []string{"inspect"},
		Short:        "Show a swarm config and its content",
		Example:      "  arcane-cli swarm configs get nginx.conf --content > nginx.conf",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, item, err := resolve(cmd, objectRef(configKind), args[0])
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.SwarmConfig]{
				Method:         http.MethodGet,
				Path:           clitypes.SwarmConfig(c.EnvID(), item.ID),
				FailureMessage: "failed to read config " + item.Spec.Name,
				Render: func(config types.SwarmConfig) error {
					if content {
						_, writeErr := output.Stdout().Write(config.Spec.Data)
						return writeErr
					}
					printObject("Config Details", configKind.describe(config))
					if !utf8.Valid(config.Spec.Data) {
						output.Info("The content is binary (%s). Save it with --content.", output.Bytes(int64(len(config.Spec.Data))))
						return nil
					}
					output.Header("Content")
					_, writeErr := fmt.Fprintln(output.Stdout(), strings.TrimSuffix(string(config.Spec.Data), "\n"))
					return writeErr
				},
			})
		},
	}
	cmd.Flags().BoolVar(&content, "content", false, "Print only the content, unchanged")
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newSecretGetCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "get <secret>",
		Aliases:      []string{"inspect"},
		Short:        "Show a swarm secret without its value",
		Long:         "Show a swarm secret. Docker never returns the value of a secret.",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, item, err := resolve(cmd, objectRef(secretKind), args[0])
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.SwarmSecret]{
				Method:         http.MethodGet,
				Path:           clitypes.SwarmSecret(c.EnvID(), item.ID),
				FailureMessage: "failed to read secret " + item.Spec.Name,
				Render: func(secret types.SwarmSecret) error {
					printObject("Secret Details", secretKind.describe(secret))
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func addObjectFlags(cmd *cobra.Command, opts *objectOptions, fileUsage string) {
	cmd.Flags().StringVarP(&opts.file, "file", "f", "", fileUsage)
	cmd.Flags().StringToStringVarP(&opts.labels, "label", "l", nil, "Label (KEY=VALUE)")
	cmd.Flags().StringVar(&opts.engine, "template-driver", "", "Fill in placeholders when a task starts, with this driver (golang)")
}

func newConfigCreateCmd() *cobra.Command {
	var opts objectOptions
	cmd := &cobra.Command{
		Use:          "create <name>",
		Short:        "Create a swarm config from a file",
		Example:      "  arcane-cli swarm configs create nginx.conf --file ./nginx.conf",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			data, err := cmdutil.ReadInput(cmd, opts.file, "config")
			if err != nil {
				return err
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.SwarmConfig]{
				Method: http.MethodPost,
				Path:   clitypes.SwarmConfigs(c.EnvID()),
				Body: types.SwarmConfig{
					Spec: mobySwarm.ConfigSpec{
						Annotations: mobySwarm.Annotations{
							Name:   args[0],
							Labels: opts.labels,
						},
						Data:       data,
						Templating: kit.Ternary(opts.engine == "", nil, &mobySwarm.Driver{Name: opts.engine}),
					},
				},
				FailureMessage: "failed to create config " + args[0],
				Render: func(created types.SwarmConfig) error {
					output.Success("Swarm config %s created", args[0])
					output.KeyValue("ID", created.ID)
					return nil
				},
			})
		},
	}
	addObjectFlags(cmd, &opts, "File with the content (- for stdin)")
	_ = cmd.MarkFlagRequired("file")
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func newSecretCreateCmd() *cobra.Command {
	var opts objectOptions
	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a swarm secret",
		Long: "Create a swarm secret from --file, or from a hidden prompt (or one line of stdin) when --file is omitted. " +
			"With --driver, the value comes from that secrets driver instead.",
		Example:      "  arcane-cli swarm secrets create db_password\n  arcane-cli swarm secrets create tls.key --file ./tls.key",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			spec := mobySwarm.SecretSpec{
				Annotations: mobySwarm.Annotations{
					Name:   args[0],
					Labels: opts.labels,
				},
				Templating: kit.Ternary(opts.engine == "", nil, &mobySwarm.Driver{Name: opts.engine}),
			}
			switch {
			case opts.driver != "":
				spec.Driver = &mobySwarm.Driver{Name: opts.driver}
			case opts.file != "":
				data, readErr := cmdutil.ReadInput(cmd, opts.file, "secret")
				if readErr != nil {
					return readErr
				}
				spec.Data = data
			default:
				value, readErr := output.Secret(cmd.Context(), cmd.InOrStdin(), cmd.ErrOrStderr(), "Secret value", "file")
				if readErr != nil {
					return fmt.Errorf("failed to read secret value: %w", readErr)
				}
				spec.Data = []byte(value)
			}
			if opts.driver == "" && len(spec.Data) == 0 {
				return errors.New("a secret needs a value")
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.SwarmSecret]{
				Method:         http.MethodPost,
				Path:           clitypes.SwarmSecrets(c.EnvID()),
				Body:           types.SwarmSecret{Spec: spec},
				FailureMessage: "failed to create secret " + args[0],
				Render: func(created types.SwarmSecret) error {
					output.Success("Swarm secret %s created", args[0])
					output.KeyValue("ID", created.ID)
					return nil
				},
			})
		},
	}
	addObjectFlags(cmd, &opts, "File with the value (- for stdin)")
	cmd.Flags().StringVar(&opts.driver, "driver", "", "Secrets driver that provides the value")
	cmd.MarkFlagsMutuallyExclusive("file", "driver")
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}
