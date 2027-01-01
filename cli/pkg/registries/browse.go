package registries

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type helperImage struct {
	path            func(envID string) string
	name            string
	task            string
	defaultRegistry string
}

const maxPageSize = 100

func newRepositoriesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "repositories",
		Aliases: []string{"repository", "repos"},
		Short:   "Browse the repositories in a registry",
	}
	cmd.AddCommand(newRepositoriesListCmd())
	return cmd
}

func newRepositoriesListCmd() *cobra.Command {
	var opts struct {
		search string
		order  string
		limit  int
		start  int
	}
	cmd := &cobra.Command{
		Use:          "list <registry-id|url>",
		Aliases:      []string{"ls"},
		Short:        "List the repositories in a registry",
		Long:         "List the repositories in a registry. Some registries, such as Docker Hub and GitHub, do not offer this list.",
		Example:      `  arcane-cli registries repositories list registry.example.com --search api`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, registry, err := resolveRegistry(cmd, args[0])
			if err != nil {
				return err
			}
			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.ContainerRegistryRepository]{
				Resource: "repositories",
				Endpoint: clitypes.ContainerRegistryRepositories(registry.ID),
				Params: cmdutil.ListParams{
					Resource:        "repositories",
					Limit:           opts.limit,
					FallbackDefault: 20,
					Start:           opts.start,
				},
				Query:   listQuery(opts.search, "name", opts.order),
				Headers: []string{"REPOSITORY"},
				Row:     func(repository types.ContainerRegistryRepository) []string { return []string{repository.Name} },
			})
		},
	}
	cmd.Flags().StringVar(&opts.search, "search", "", "Only show repositories whose name contains this text")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.order, "order", "", "", "Sort by name", "asc", "desc")
	cmd.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of repositories to show, or -1 for all")
	cmd.Flags().IntVar(&opts.start, "start", 0, "Number of repositories to skip")
	return cmd
}

func newTagsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "tags",
		Aliases: []string{"tag"},
		Short:   "Browse and delete the tags of a repository",
	}
	cmd.AddCommand(newTagsListCmd(), newTagsDeleteCmd())
	return cmd
}

func newTagsListCmd() *cobra.Command {
	var opts struct {
		search string
		order  string
		limit  int
		start  int
	}
	cmd := &cobra.Command{
		Use:          "list <registry-id|url> <repository>",
		Aliases:      []string{"ls"},
		Short:        "List the tags of a repository",
		Example:      `  arcane-cli registries tags list ghcr.io myorg/app`,
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, registry, err := resolveRegistry(cmd, args[0])
			if err != nil {
				return err
			}
			query := listQuery(opts.search, "name", opts.order)
			query.Set("repository", args[1])
			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.ContainerRegistryRepositoryTag]{
				Resource: "tags",
				Endpoint: clitypes.ContainerRegistryTags(registry.ID),
				Params: cmdutil.ListParams{
					Resource:        "tags",
					Limit:           opts.limit,
					FallbackDefault: 20,
					Start:           opts.start,
				},
				Query:   query,
				Headers: []string{"TAG", "DIGEST", "SIZE", "PLATFORMS", "CREATED", "ERROR"},
				Row: func(tag types.ContainerRegistryRepositoryTag) []string {
					platforms := make([]string, len(tag.Platforms))
					for i, platform := range tag.Platforms {
						platforms[i] = strings.Trim(platform.OS+"/"+platform.Architecture+"/"+platform.Variant, "/")
					}
					return []string{
						tag.Name,
						tag.Digest[:min(len(tag.Digest), 19)],
						kit.Ternary(tag.Error == "", output.Bytes(tag.Size), ""),
						strings.Join(platforms, ", "),
						output.Time(kit.FromPtr(tag.Created)),
						tag.Error,
					}
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.search, "search", "", "Only show tags whose name contains this text")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.order, "order", "", "", "Sort by name", "asc", "desc")
	cmd.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of tags to show, up to 100")
	cmd.Flags().IntVar(&opts.start, "start", 0, "Number of tags to skip")
	return cmd
}

func newTagsDeleteCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:     "delete <registry-id|url> <repository> <tag>",
		Aliases: []string{"rm", "remove"},
		Short:   "Delete a tag and its image from a registry",
		Long: `Delete the image that a tag points to. The registry deletes by digest, so every other tag of the same image is lost
too, and the image can no longer be pulled. The registry frees the storage when it next collects garbage.`,
		Example:      `  arcane-cli registries tags delete registry.example.com myorg/app 1.0.0`,
		Args:         cobra.ExactArgs(3),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, registry, err := resolveRegistry(cmd, args[0])
			if err != nil {
				return err
			}
			repository, tag := args[1], args[2]
			reference := fmt.Sprintf("%s/%s:%s", registry.Host, repository, tag)
			lost, err := tagsLostWith(cmd, c, registry.ID, repository, tag)
			if err != nil {
				return err
			}

			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: fmt.Sprintf("Delete %s and its image? %s This cannot be undone.", reference, lost),
				Force: force,
			})
			if err != nil || !confirmed {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ContainerRegistryDeleteTagResponse]{
				Method:         http.MethodDelete,
				Path:           cmdutil.AppendQuery(clitypes.ContainerRegistryTags(registry.ID), url.Values{"repository": {repository}, "tag": {tag}}),
				FailureMessage: "failed to delete tag",
				Render: func(data types.ContainerRegistryDeleteTagResponse) error {
					output.Success("Deleted %s and its image. %s", reference, lost)
					output.KeyValue("Digest", data.Digest)
					return nil
				},
			})
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")
	return cmd
}

func newToolsCmd() *cobra.Command {
	return newHelperImageCmd(helperImage{
		name:            "tools",
		task:            "browsing volumes",
		defaultRegistry: "ghcr.io",
		path:            clitypes.ToolsImageVersions,
	})
}

func newRusticCmd() *cobra.Command {
	return newHelperImageCmd(helperImage{
		name:            "Rustic",
		task:            "backing up volumes",
		defaultRegistry: "docker.io",
		path:            clitypes.RusticImageVersions,
	})
}

func newHelperImageCmd(image helperImage) *cobra.Command {
	var registry string
	cmd := &cobra.Command{
		Annotations:  map[string]string{"arcane:scope": cmdutil.ScopeRead},
		Use:          strings.ToLower(image.name),
		Short:        fmt.Sprintf("List the versions of Arcane's %s image that an agent can use", image.name),
		Long:         fmt.Sprintf("List the versions of the %s image, which Arcane runs for tasks such as %s.", image.name, image.task),
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ToolsImageVersions]{
				Method:         http.MethodGet,
				Path:           cmdutil.AppendQuery(image.path(c.EnvID()), url.Values{"registry": {registry}}),
				FailureMessage: fmt.Sprintf("failed to list %s image versions", image.name),
				Render: func(data types.ToolsImageVersions) error {
					rows := make([][]string, len(data.Versions))
					for i, version := range data.Versions {
						rows[i] = []string{version, kit.Ternary(strings.TrimPrefix(version, "v") == strings.TrimPrefix(data.Latest, "v"), "Yes", "")}
					}
					return cmdutil.PrintTable(cmd, []string{"VERSION", "LATEST"}, rows, cmdutil.TableSummary{Resource: "versions"})
				},
			})
		},
	}
	cmdutil.EnumVarP(cmd, cmd.Flags(), &registry, "registry", "", image.defaultRegistry, "Registry to look in", "ghcr.io", "docker.io")
	return cmd
}

func tagsLostWith(cmd *cobra.Command, c *client.Client, registryID, repository, tag string) (string, error) {
	path := cmdutil.AppendQuery(clitypes.ContainerRegistryTags(registryID), url.Values{"repository": {repository}, "limit": {strconv.Itoa(maxPageSize)}})
	tags, err := c.DoJSON[types.Paginated[types.ContainerRegistryRepositoryTag]](cmd.Context(), http.MethodGet, path, nil)
	if err != nil {
		return "", fmt.Errorf("failed to check which tags share this image: %w", err)
	}
	unknown := "Every other tag of the same image is deleted too."
	if tags.Pagination.TotalItems > int64(len(tags.Data)) {
		return unknown, nil
	}
	index := slices.IndexFunc(tags.Data, func(item types.ContainerRegistryRepositoryTag) bool { return item.Name == tag })
	if index < 0 {
		return "", fmt.Errorf("repository %s has no tag %q", repository, tag)
	}
	var shared []string
	for _, item := range tags.Data {
		if item.Digest == "" {
			return unknown, nil
		}
		if item.Digest == tags.Data[index].Digest && item.Name != tag {
			shared = append(shared, item.Name)
		}
	}
	if len(shared) == 0 {
		return "No other tag uses this image.", nil
	}
	return fmt.Sprintf("These tags of the same image are deleted too: %s.", strings.Join(shared, ", ")), nil
}

func resolveRegistry(cmd *cobra.Command, identifier string) (*client.Client, *types.ContainerRegistry, error) {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return nil, nil, err
	}
	registry, _, err := registryRef.Resolve(cmd.Context(), c, identifier, cmdutil.AllowPrompt(cmd))
	return c, registry, err
}

func listQuery(search, sort, order string) url.Values {
	query := url.Values{}
	for key, value := range map[string]string{"search": search, "sort": sort, "order": order} {
		if value != "" {
			query.Set(key, value)
		}
	}
	return query
}

func readSecret(cmd *cobra.Command, value *string, label, flag string) error {
	if *value != "-" {
		return nil
	}
	secret, err := output.Secret(cmd.Context(), cmd.InOrStdin(), cmd.ErrOrStderr(), label, flag)
	if err != nil {
		return err
	}
	*value = secret
	return nil
}
