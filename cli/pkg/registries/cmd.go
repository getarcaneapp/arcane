package registries

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func Command() *cli.Command {
	cmd := &cli.Command{
		Name:     "registries",
		Aliases:  []string{"registry", "reg"},
		Synopsis: "Manage container registries",
		Commands: cli.Commands{
			newListCmd(),
			newGetCmd(),
			newCreateCmd(),
			newTestCmd(),
			newUpdateCmd(),
			newDeleteCmd(),
			newUsageCmd(),
		},
	}
	cmdutil.SetScope(cmdutil.ScopeGlobal, cmd)
	return cmd
}

func newListCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List container registries",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of registries to show"},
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

			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.ContainerRegistry]{
				Resource: "registries",
				Endpoint: clitypes.ContainerRegistries(),
				Params: cmdutil.ListParams{
					Resource:        "registries",
					Limit:           opts.limit,
					FallbackDefault: 20,
					Start:           opts.start,
					All:             opts.all,
				},
				Headers: []string{"ID", "URL", "USERNAME", "ENABLED", "INSECURE"},
				Row: func(reg types.ContainerRegistry) []string {
					return []string{
						reg.ID,
						reg.URL,
						reg.Username,
						strconv.FormatBool(reg.Enabled),
						strconv.FormatBool(reg.Insecure),
					}
				},
			})
		},
	}
	return cmd
}

func newTestCmd() *cli.Command {
	return &cli.Command{
		Name:     "test",
		Synopsis: "Test container registry connection",
		Usage:    "<registry-id>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.ContainerRegistryAction(cmd.Args[0], "test"),
				FailureMessage: "failed to test registry",
				Render: func(types.MessageResponse) error {
					output.Success("%s", "Registry connection test successful")
					return nil
				},
			})
		},
	}
}

func newGetCmd() *cli.Command {
	return &cli.Command{
		Name:     "get",
		Synopsis: "Get container registry details",
		Usage:    "<registry-id>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ContainerRegistry]{
				Method:         http.MethodGet,
				Path:           clitypes.ContainerRegistry(cmd.Args[0]),
				FailureMessage: "failed to get registry",
				Render: func(data types.ContainerRegistry) error {
					output.Header("Registry Details")
					output.KeyValue("ID", data.ID)
					output.KeyValue("URL", data.URL)
					output.KeyValue("Username", data.Username)
					output.KeyValue("Enabled", data.Enabled)
					output.KeyValue("Insecure", data.Insecure)
					output.KeyValue("Created", data.CreatedAt.Format("2006-01-02 15:04"))
					output.KeyValue("Updated", data.UpdatedAt.Format("2006-01-02 15:04"))
					return nil
				},
			})
		},
	}
}

func newCreateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "create",
		Synopsis: "Create a container registry",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "url", Usage: "Registry URL (e.g. ghcr.io, docker.io, registry.example.com)", Required: true},
			cli.Flag[string]{Name: "username", Usage: "Username"},
			cli.Flag[string]{Name: "token", Usage: "Access token or password"},
			cli.Flag[string]{Name: "description", Usage: "Description"},
			cli.Flag[bool]{Name: "insecure", Usage: "Allow insecure (HTTP) connections"},
			cli.Flag[bool]{Name: "enabled", Default: true, Usage: "Enable registry"},
			cmdutil.Enum(cli.Flag[string]{Name: "registry-type", Default: "generic", Usage: "Registry type"}, "generic", "ecr"),
			cli.Flag[string]{Name: "aws-access-key-id", Usage: "AWS Access Key ID (ECR only; omit both keys to use the host's IAM role)"},
			cli.Flag[string]{Name: "aws-secret-access-key", Usage: "AWS Secret Access Key (ECR only; omit both keys to use the host's IAM role)"},
			cli.Flag[string]{Name: "aws-region", Usage: "AWS region (ECR only)"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				url          string
				username     string
				token        string
				description  string
				registryType string
				awsKeyID     string
				awsSecret    string
				awsRegion    string
				insecure     bool
				enabled      bool
			}{
				url:          cmd.Flag[string]("url"),
				username:     cmd.Flag[string]("username"),
				token:        cmd.Flag[string]("token"),
				description:  cmd.Flag[string]("description"),
				insecure:     cmd.Flag[bool]("insecure"),
				enabled:      cmd.Flag[bool]("enabled"),
				registryType: cmd.Flag[string]("registry-type"),
				awsKeyID:     cmd.Flag[string]("aws-access-key-id"),
				awsSecret:    cmd.Flag[string]("aws-secret-access-key"),
				awsRegion:    cmd.Flag[string]("aws-region"),
			}

			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			req := types.ContainerRegistry{
				URL:                opts.url,
				RegistryType:       opts.registryType,
				Username:           opts.username,
				Token:              opts.token,
				Description:        &opts.description,
				Insecure:           opts.insecure,
				Enabled:            opts.enabled,
				AWSAccessKeyID:     opts.awsKeyID,
				AWSSecretAccessKey: opts.awsSecret,
				AWSRegion:          opts.awsRegion,
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ContainerRegistry]{
				Method:         http.MethodPost,
				Path:           clitypes.ContainerRegistries(),
				Body:           req,
				FailureMessage: "failed to create registry",
				Render: func(data types.ContainerRegistry) error {
					output.Success("Registry created successfully")
					output.Header("Registry Details")
					output.KeyValue("ID", data.ID)
					output.KeyValue("URL", data.URL)
					output.KeyValue("Username", data.Username)
					output.KeyValue("Type", data.RegistryType)
					output.KeyValue("Enabled", data.Enabled)
					output.KeyValue("Insecure", data.Insecure)
					return nil
				},
			})
		},
	}
	return cmd
}

func newUpdateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "update",
		Synopsis: "Update container registry",
		Usage:    "<registry-id>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "url", Usage: "Registry URL"},
			cli.Flag[string]{Name: "username", Usage: "Username"},
			cli.Flag[string]{Name: "password", Usage: "Password"},
			cli.Flag[bool]{Name: "enabled", Usage: "Enable registry"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				url      string
				username string
				password string
				enabled  bool
			}{
				url:      cmd.Flag[string]("url"),
				username: cmd.Flag[string]("username"),
				password: cmd.Flag[string]("password"),
				enabled:  cmd.Flag[bool]("enabled"),
			}

			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			req := map[string]any{}
			for _, field := range []struct {
				value   any
				key     string
				changed bool
			}{
				{changed: cmd.Flags.IsSet("url"), key: "url", value: opts.url},
				{changed: cmd.Flags.IsSet("username"), key: "username", value: opts.username},
				{changed: cmd.Flags.IsSet("password"), key: "token", value: opts.password},
				{changed: cmd.Flags.IsSet("enabled"), key: "enabled", value: opts.enabled},
			} {
				if field.changed {
					req[field.key] = field.value
				}
			}

			if len(req) == 0 {
				return errors.New("no updates provided; use --url, --username, --password, or --enabled")
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ContainerRegistry]{
				Method:         http.MethodPatch,
				Path:           clitypes.ContainerRegistry(cmd.Args[0]),
				Body:           req,
				FailureMessage: "failed to update registry",
				Render: func(data types.ContainerRegistry) error {
					output.Success("Registry updated successfully")
					return nil
				},
			})
		},
	}
	return cmd
}

func newDeleteCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "delete",
		Aliases:  []string{"rm", "remove"},
		Synopsis: "Delete container registry",
		Usage:    "<registry-id>",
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

			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Are you sure you want to delete registry %s?", cmd.Args[0]),
				Path:           clitypes.ContainerRegistry(cmd.Args[0]),
				Body:           nil,
				FailureMessage: "failed to delete registry",
				SuccessMessage: "Registry deleted successfully",
			})
		},
	}
	return cmd
}

func newUsageCmd() *cli.Command {
	return &cli.Command{
		Name:     "usage",
		Aliases:  []string{"pull-usage"},
		Synopsis: "Show pull usage and rate limits for configured registries",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ContainerRegistryPullUsageResponse]{
				Method:         http.MethodGet,
				Path:           clitypes.ContainerRegistriesPullUsage(),
				FailureMessage: "failed to get registry pull usage",
				Render: func(data types.ContainerRegistryPullUsageResponse) error {
					if len(data.Registries) == 0 {
						output.Info("No registries configured")
						return nil
					}

					formatCount := func(value *int) string {
						return kit.Ternary(value == nil, "-", strconv.Itoa(kit.FromPtr(value)))
					}

					headers := []string{"NAME", "REGISTRY", "PROVIDER", "LIMIT", "REMAINING", "USED", "OBSERVED", "CHECKED", "ERROR"}
					rows := make([][]string, len(data.Registries))
					for i, usage := range data.Registries {
						rows[i] = []string{
							usage.DisplayName,
							usage.Registry,
							usage.Provider,
							formatCount(usage.Limit),
							formatCount(usage.Remaining),
							formatCount(usage.Used),
							strconv.FormatInt(usage.ObservedPulls, 10),
							usage.CheckedAt.Format("2006-01-02 15:04"),
							usage.Error,
						}
					}
					return output.Table(headers, rows)
				},
			})
		},
	}
}
