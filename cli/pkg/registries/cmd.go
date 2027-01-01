package registries

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"uuid"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var registryRef = cmdutil.ResourceRef[types.ContainerRegistry, types.ContainerRegistry]{
	Singular: "registry",
	Plural:   "registries",
	IDHint:   "the registry ID",
	ListCmd:  "arcane-cli registries list",
	GetPath:  func(_, id string) string { return clitypes.ContainerRegistry(id) },
	CanFetchDirectly: func(identifier string) bool {
		_, err := uuid.Parse(identifier)
		return err == nil
	},
	ListPath: func(string) string { return clitypes.ContainerRegistries() },
	Matches: func(registry types.ContainerRegistry, identifierLower, original string) bool {
		return registry.ID == original || strings.EqualFold(registry.Host, original) || strings.EqualFold(registry.URL, original)
	},
	Exact: func(registry types.ContainerRegistry, identifierLower, original string) bool {
		return registry.ID == original || strings.EqualFold(registry.URL, original)
	},
	Label: func(registry types.ContainerRegistry) string {
		return fmt.Sprintf("%s as %s (%s)", registry.URL, cmp.Or(registry.Username, registry.RegistryType), registry.ID)
	},
	Promote:      func(registry types.ContainerRegistry) *types.ContainerRegistry { return &registry },
	IdentifierOf: func(registry types.ContainerRegistry) string { return registry.ID },
}

func Command() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"arcane:scope": cmdutil.ScopeGlobal},
		Use:         "registries",
		Aliases:     []string{"registry", "reg"},
		Short:       "Manage container registries",
	}
	cmd.AddCommand(newListCmd())
	cmd.AddCommand(newGetCmd())
	cmd.AddCommand(newCreateCmd())
	cmd.AddCommand(newTestCmd())
	cmd.AddCommand(newUpdateCmd())
	cmd.AddCommand(newDeleteCmd())
	cmd.AddCommand(newUsageCmd())
	cmd.AddCommand(newRepositoriesCmd())
	cmd.AddCommand(newTagsCmd())
	cmd.AddCommand(newToolsCmd())
	cmd.AddCommand(newRusticCmd())
	return cmd
}

func newListCmd() *cobra.Command {
	var opts struct {
		search string
		sort   string
		order  string
		limit  int
		start  int
		all    bool
	}
	cmd := &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List container registries",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client.NewFromConfig(cmd.Context())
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
				Query:   listQuery(opts.search, opts.sort, opts.order),
				Headers: []string{"ID", "URL", "USERNAME", "ENABLED", "INSECURE"},
				Row: func(reg types.ContainerRegistry) []string {
					return []string{
						reg.ID,
						reg.URL,
						reg.Username,
						kit.Ternary(reg.Enabled, "Yes", "No"),
						kit.Ternary(reg.Insecure, "Yes", "No"),
					}
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.search, "search", "", "Only show registries whose URL, username or description contains this text")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.sort, "sort", "", "", "Field to sort by", "url", "username", "registryType", "enabled", "createdAt", "updatedAt")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.order, "order", "", "", "Sort order", "asc", "desc")
	cmd.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of registries to show")
	cmd.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	cmd.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	return cmd
}

func newTestCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "test <registry-id|url>",
		Short:        "Test container registry connection",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, registry, err := resolveRegistry(cmd, args[0])
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.ContainerRegistryAction(registry.ID, "test"),
				FailureMessage: "failed to test registry",
				Render: func(types.MessageResponse) error {
					output.Success("Connected to registry %s", registry.URL)
					return nil
				},
			})
		},
	}
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "get <registry-id|url>",
		Short:        "Get container registry details",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, registry, err := resolveRegistry(cmd, args[0])
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ContainerRegistry]{
				Method:         http.MethodGet,
				Path:           clitypes.ContainerRegistry(registry.ID),
				FailureMessage: "failed to get registry",
				Render: func(data types.ContainerRegistry) error {
					output.Header("Registry Details")
					output.KeyValue("ID", data.ID)
					output.KeyValue("URL", data.URL)
					output.KeyValue("Type", data.RegistryType)
					output.KeyValue("Description", data.Description)
					output.KeyValue("Username", data.Username)
					output.KeyValue("Repositories", data.RepositoryNames)
					output.KeyValue("AWS Region", data.AWSRegion)
					output.KeyValue("AWS Access Key ID", data.AWSAccessKeyID)
					output.KeyValue("Enabled", data.Enabled)
					output.KeyValue("Insecure", data.Insecure)
					output.KeyValue("Created", data.CreatedAt)
					output.KeyValue("Updated", data.UpdatedAt)
					return nil
				},
			})
		},
	}
}

func newCreateCmd() *cobra.Command {
	var opts struct {
		url          string
		username     string
		token        string
		description  string
		registryType string
		awsKeyID     string
		awsSecret    string
		awsRegion    string
		repositories []string
		insecure     bool
		enabled      bool
	}
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Add a container registry",
		Long: `Save the credentials for a container registry. The token is prompted for, or read from stdin, unless --token is set.
An Amazon ECR registry takes AWS keys instead. Without them it uses the IAM role of the host.`,
		Example: `  arcane-cli registries create --url ghcr.io --username me < token.txt
  arcane-cli registries create --url 123456789012.dkr.ecr.eu-west-1.amazonaws.com --registry-type ecr --aws-region eu-west-1`,
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}
			if opts.registryType != "ecr" && opts.token == "" {
				opts.token = "-"
			}
			if opts.awsKeyID != "" && opts.awsSecret == "" {
				opts.awsSecret = "-"
			}
			if secretErr := readSecret(cmd, &opts.token, "Token", "token"); secretErr != nil {
				return secretErr
			}
			if secretErr := readSecret(cmd, &opts.awsSecret, "AWS secret access key", "aws-secret-access-key"); secretErr != nil {
				return secretErr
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
				RepositoryNames:    opts.repositories,
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ContainerRegistry]{
				Method:         http.MethodPost,
				Path:           clitypes.ContainerRegistries(),
				Body:           req,
				FailureMessage: "failed to create registry",
				Render: func(data types.ContainerRegistry) error {
					output.Success("Registry %s created", data.URL)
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
	cmd.Flags().StringVar(&opts.url, "url", "", "Registry URL (e.g. ghcr.io, docker.io, registry.example.com)")
	cmd.Flags().StringVar(&opts.username, "username", "", "Username")
	cmd.Flags().StringVar(&opts.token, "token", "", "Access token or password (- prompts for it or reads it from stdin)")
	cmdutil.AliasFlags(cmd, map[string]string{"password": "token"})
	cmd.Flags().StringVar(&opts.description, "description", "", "Description")
	cmd.Flags().BoolVar(&opts.insecure, "insecure", false, "Allow insecure (HTTP) connections")
	cmd.Flags().BoolVar(&opts.enabled, "enabled", true, "Enable registry")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.registryType, "registry-type", "", "generic", "Registry type", "generic", "ecr")
	cmd.Flags().StringVar(&opts.awsKeyID, "aws-access-key-id", "", "Access key ID for AWS (ECR only; omit both keys to use the host's IAM role)")
	cmd.Flags().StringVar(&opts.awsSecret, "aws-secret-access-key", "", "Secret access key for AWS (ECR only; - prompts for it or reads it from stdin)")
	cmd.Flags().StringArrayVar(&opts.repositories, "repository", nil, "Repository to offer when pushing a build, such as myorg/app (repeatable)")
	cmd.Flags().StringVar(&opts.awsRegion, "aws-region", "", "Region of the registry (ECR only)")
	_ = cmd.MarkFlagRequired("url")
	return cmd
}

func newUpdateCmd() *cobra.Command {
	var opts struct {
		url          string
		username     string
		password     string
		description  string
		awsKeyID     string
		awsSecret    string
		awsRegion    string
		repositories []string
		insecure     bool
		enabled      bool
	}
	cmd := &cobra.Command{
		Use:   "update <registry-id|url>",
		Short: "Update container registry",
		Long:  "Change the options you pass and keep the rest. A new URL also needs the password or AWS keys again.",
		Example: `  arcane-cli registries update ghcr.io --token - < token.txt
  arcane-cli registries update ghcr.io --repository myorg/app --repository myorg/api`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := readSecret(cmd, &opts.password, "Token", "token"); err != nil {
				return err
			}
			if err := readSecret(cmd, &opts.awsSecret, "AWS secret access key", "aws-secret-access-key"); err != nil {
				return err
			}

			req := map[string]any{}
			for _, field := range []struct {
				value   any
				key     string
				changed bool
			}{
				{changed: cmd.Flags().Changed("url"), key: "url", value: opts.url},
				{changed: cmd.Flags().Changed("username"), key: "username", value: opts.username},
				{changed: cmd.Flags().Changed("token"), key: "token", value: opts.password},
				{changed: cmd.Flags().Changed("enabled"), key: "enabled", value: opts.enabled},
				{changed: cmd.Flags().Changed("description"), key: "description", value: opts.description},
				{changed: cmd.Flags().Changed("insecure"), key: "insecure", value: opts.insecure},
				{changed: cmd.Flags().Changed("repository"), key: "repositoryNames", value: slices.DeleteFunc(opts.repositories, func(name string) bool { return name == "" })},
				{changed: cmd.Flags().Changed("aws-access-key-id"), key: "awsAccessKeyId", value: opts.awsKeyID},
				{changed: cmd.Flags().Changed("aws-secret-access-key"), key: "awsSecretAccessKey", value: opts.awsSecret},
				{changed: cmd.Flags().Changed("aws-region"), key: "awsRegion", value: opts.awsRegion},
			} {
				if field.changed {
					req[field.key] = field.value
				}
			}

			if len(req) == 0 {
				return errors.New("nothing to change; pass at least one option, such as --username or --token")
			}
			c, registry, err := resolveRegistry(cmd, args[0])
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ContainerRegistry]{
				Method:         http.MethodPatch,
				Path:           clitypes.ContainerRegistry(registry.ID),
				Body:           req,
				FailureMessage: "failed to update registry",
				Render: func(data types.ContainerRegistry) error {
					output.Success("Registry %s updated", data.URL)
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.url, "url", "", "Registry URL")
	cmd.Flags().StringVar(&opts.username, "username", "", "Username")
	cmd.Flags().StringVar(&opts.password, "token", "", "Access token or password (- prompts for it or reads it from stdin)")
	cmdutil.AliasFlags(cmd, map[string]string{"password": "token"})
	cmd.Flags().BoolVar(&opts.enabled, "enabled", false, "Enable registry")
	cmd.Flags().StringVar(&opts.description, "description", "", "Description")
	cmd.Flags().BoolVar(&opts.insecure, "insecure", false, "Allow insecure (HTTP) connections")
	cmd.Flags().StringArrayVar(&opts.repositories, "repository", nil, "Repository to offer when pushing a build (repeatable, replaces the current list; an empty value clears it)")
	cmd.Flags().StringVar(&opts.awsKeyID, "aws-access-key-id", "", "Access key ID for AWS (ECR only; an empty value switches to the host's IAM role)")
	cmd.Flags().StringVar(&opts.awsSecret, "aws-secret-access-key", "", "Secret access key for AWS (ECR only; - prompts for it or reads it from stdin)")
	cmd.Flags().StringVar(&opts.awsRegion, "aws-region", "", "Region of the registry (ECR only)")
	return cmd
}

func newDeleteCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	cmd := &cobra.Command{
		Use:          "delete <registry-id|url>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete container registry",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, registry, err := resolveRegistry(cmd, args[0])
			if err != nil {
				return err
			}

			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Delete registry %s and its saved credentials?", registry.URL),
				Path:           clitypes.ContainerRegistry(registry.ID),
				Body:           nil,
				FailureMessage: "failed to delete registry",
				SuccessMessage: fmt.Sprintf("Registry %s deleted", registry.URL),
			})
		},
	}
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return cmd
}

func newUsageCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "usage",
		Aliases:      []string{"pull-usage"},
		Short:        "Show pull usage and rate limits for configured registries",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client.NewFromConfig(cmd.Context())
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
						return kit.Ternary(value == nil, "", strconv.Itoa(kit.FromPtr(value)))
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
							output.Time(usage.CheckedAt),
							usage.Error,
						}
					}
					return output.Table(headers, rows)
				},
			})
		},
	}
}
