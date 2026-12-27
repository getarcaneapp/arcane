package templates

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/internal/prompt"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	rankedTemplateMatch struct {
		template types.Template
		score    int
	}
)

var (
	templateRef = cmdutil.ResourceRef[types.Template, types.Template]{
		Singular:         "template",
		Plural:           "templates",
		IDHint:           "the template ID",
		ListCmd:          "arcane-cli templates list",
		GetPath:          func(_, identifier string) string { return clitypes.Template(identifier) },
		SearchCandidates: searchTemplateCandidates,
		SelectCandidate:  selectTemplateCandidate,
		Label:            func(match types.Template) string { return match.Name + " (" + match.ID + ")" },
		Promote:          func(match types.Template) *types.Template { return &match },
	}

	savedTemplates = cmdutil.NamedResource[types.Template]{
		Identify: func(item types.Template) (string, string) { return item.ID, item.Name },
		Singular: "template",
		Plural:   "templates",
		GetPath:  clitypes.Template,
		ListPath: clitypes.TemplatesAll(),
		ListCmd:  "arcane-cli templates list",
	}

	registries = cmdutil.NamedResource[types.TemplateRegistry]{
		Identify: func(item types.TemplateRegistry) (string, string) { return item.ID, item.Name },
		Singular: "template registry",
		Plural:   "template registries",
		ListPath: clitypes.TemplatesRegistries(),
		ListCmd:  "arcane-cli templates registries",
	}
)

func Command() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"arcane:scope": cmdutil.ScopeGlobal},
		Use:         "templates",
		Aliases:     []string{"template", "tpl"},
		Short:       "Manage Docker Compose templates",
	}
	cmd.AddCommand(newListCmd())
	cmd.AddCommand(newDefaultCmd())
	cmd.AddCommand(newContentCmd())
	cmd.AddCommand(newRegistriesCmd())
	cmd.AddCommand(newDeleteCmd())
	cmd.AddCommand(newGetCmd())
	cmd.AddCommand(newCreateCmd())
	cmd.AddCommand(newUpdateCmd())
	cmd.AddCommand(newDownloadCmd())
	cmd.AddCommand(newFetchCmd())
	return cmd
}

func newListCmd() *cobra.Command {
	var opts struct {
		cmdutil.SearchFlags
		source          string
		limit           int
		start           int
		templateListAll bool
	}
	cmd := &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List templates",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}

			headers := []string{"ID", "NAME", "CUSTOM", "REMOTE", "DESCRIPTION"}
			query := opts.Query()
			if opts.source != "" {
				query.Set("type", strconv.FormatBool(opts.source == "remote"))
			}

			if opts.templateListAll {
				return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.Template]{
					Method:         http.MethodGet,
					Path:           clitypes.TemplatesAll(),
					FailureMessage: "failed to list templates",
					Render: func(data []types.Template) error {
						rows := make([][]string, len(data))
						for i, tpl := range data {
							rows[i] = []string{
								tpl.ID,
								tpl.Name,
								kit.Ternary(tpl.IsCustom, "Yes", "No"),
								kit.Ternary(tpl.IsRemote, "Yes", "No"),
								tpl.Description,
							}
						}
						return cmdutil.PrintTable(cmd, headers, rows, cmdutil.TableSummary{Resource: "templates"})
					},
				})
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.Template]{
				Query:    query,
				Resource: "templates",
				Endpoint: clitypes.Templates(),
				Params:   cmdutil.ListParams{Resource: "templates", Limit: opts.limit, FallbackDefault: 20, Start: opts.start},
				Headers:  headers,
				Row: func(tpl types.Template) []string {
					return []string{
						tpl.ID,
						tpl.Name,
						kit.Ternary(tpl.IsCustom, "Yes", "No"),
						kit.Ternary(tpl.IsRemote, "Yes", "No"),
						tpl.Description,
					}
				},
			})
		},
	}
	cmd.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of templates to show")
	cmd.Flags().IntVar(&opts.start, "start", 0, "Offset for pagination")
	cmd.Flags().BoolVarP(&opts.templateListAll, "all", "a", false, "List every template, ignoring pagination")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.source, "source", "", "", "Only show templates stored in Arcane (local) or offered by a registry (remote)", "local", "remote")
	opts.Register(cmd, "name, description or tags", "name", "description", "isRemote")
	cmd.PreRunE = func(cmd *cobra.Command, _ []string) error {
		for _, name := range []string{"limit", "start", "source", "search", "sort", "order"} {
			if conflictErr := cmdutil.ExclusiveFlags(cmd, "all", name); conflictErr != nil {
				return conflictErr
			}
		}
		return nil
	}
	return cmd
}

func newDefaultCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "default",
		Short:        "Show the files new projects start from",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.DefaultTemplatesResponse]{
				Method:         http.MethodGet,
				Path:           clitypes.TemplatesDefault(),
				FailureMessage: "failed to get default templates",
				Render: func(data types.DefaultTemplatesResponse) error {
					for _, file := range []struct{ title, content string }{
						{title: "Default Compose file", content: data.ComposeTemplate},
						{title: "Default environment file", content: data.EnvTemplate},
						{title: "Default swarm stack file", content: data.SwarmStackTemplate},
						{title: "Default swarm stack environment file", content: data.SwarmStackEnvTemplate},
					} {
						if file.content == "" {
							continue
						}
						output.Header("%s", file.title)
						if printErr := output.PrintText("\n" + strings.TrimRight(file.content, "\n") + "\n"); printErr != nil {
							return printErr
						}
					}
					return nil
				},
			})
		},
	}
	cmd.AddCommand(newDefaultsSaveCmd())
	return cmd
}

func newContentCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "content <template>",
		Short:        "Print a template's Compose and environment files",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}

			resolved, _, err := templateRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.TemplateContent]{
				Method:         http.MethodGet,
				Path:           clitypes.TemplateContent(resolved.ID),
				FailureMessage: "failed to get template content",
				Render: func(data types.TemplateContent) error {
					output.Header("Template Content")
					output.KeyValue("Name", data.Template.Name)
					output.KeyValue("Description", data.Template.Description)
					output.KeyValue("Services", strconv.Itoa(len(data.Services)))
					output.KeyValue("Env Variables", strconv.Itoa(len(data.EnvVariables)))
					output.Header("Compose file")
					if printErr := output.PrintText("\n" + strings.TrimRight(data.Content, "\n") + "\n"); printErr != nil {
						return printErr
					}
					if data.EnvContent != "" {
						output.Header("Environment file")
						if printErr := output.PrintText("\n" + strings.TrimRight(data.EnvContent, "\n") + "\n"); printErr != nil {
							return printErr
						}
					}
					return nil
				},
			})
		},
	}
}

func newRegistriesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "registries",
		Aliases:      []string{"registry", "reg"},
		Short:        "List template registries",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.TemplateRegistry]{
				Method:         http.MethodGet,
				Path:           clitypes.TemplatesRegistries(),
				FailureMessage: "failed to list registries",
				Render: func(data []types.TemplateRegistry) error {
					headers := []string{"ID", "NAME", "URL", "ENABLED", "LAST ERROR"}
					rows := make([][]string, len(data))
					for i, reg := range data {
						rows[i] = []string{
							reg.ID,
							reg.Name,
							reg.URL,
							kit.Ternary(reg.Enabled, "Yes", "No"),
							kit.FromPtr(reg.LastFetchError),
						}
					}

					return cmdutil.PrintTable(cmd, headers, rows, cmdutil.TableSummary{Resource: "template registries"})
				},
			})
		},
	}
	cmd.AddCommand(newRegistriesCreateCmd())
	cmd.AddCommand(newRegistriesUpdateCmd())
	cmd.AddCommand(newDeleteRegistryCmd())
	return cmd
}

func newDeleteCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	cmd := &cobra.Command{
		Use:          "delete <template>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete template",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}
			template, err := savedTemplates.Find(cmd, c, args[0])
			if err != nil {
				return err
			}

			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Delete template %s with its Compose and environment files? Projects made from it stay.", template.Name),
				Path:           clitypes.Template(template.ID),
				FailureMessage: "failed to delete template",
				SuccessMessage: fmt.Sprintf("Template %s deleted", template.Name),
			})
		},
	}
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Force deletion without confirmation")
	return cmd
}

func newDeleteRegistryCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	cmd := &cobra.Command{
		Use:          "delete <registry>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete template registry",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}
			registry, err := registries.Find(cmd, c, args[0])
			if err != nil {
				return err
			}

			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Delete template registry %s? Arcane no longer offers its templates; the ones you saved stay.", registry.Name),
				Path:           clitypes.TemplateRegistry(registry.ID),
				FailureMessage: "failed to delete template registry",
				SuccessMessage: fmt.Sprintf("Template registry %s deleted", registry.Name),
			})
		},
	}
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Force deletion without confirmation")
	return cmd
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "get <template>",
		Short:        "Get a template by ID or name",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}

			allowPrompt := cmdutil.AllowPrompt(cmd)
			resolved, _, err := templateRef.Resolve(cmd.Context(), c, args[0], allowPrompt)
			if err != nil {
				return err
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(resolved)
			}

			tpl := *resolved
			output.Header("Template")
			output.KeyValue("ID", tpl.ID)
			output.KeyValue("Name", tpl.Name)
			output.KeyValue("Description", tpl.Description)
			output.KeyValue("Custom", tpl.IsCustom)
			output.KeyValue("Remote", tpl.IsRemote)
			output.KeyValue("Registry", kit.FromPtr(tpl.Registry).Name)
			meta := kit.FromPtr(tpl.Metadata)
			output.KeyValue("Version", kit.FromPtr(meta.Version))
			output.KeyValue("Author", kit.FromPtr(meta.Author))
			output.KeyValue("Tags", meta.Tags)
			output.KeyValue("Documentation", kit.FromPtr(meta.DocumentationURL))
			return nil
		},
	}
}

func searchTemplateCandidates(ctx context.Context, c *client.Client, identifier string) ([]types.Template, error) {
	result, err := c.GetJSON[[]types.Template](ctx, clitypes.TemplatesAll())
	if err != nil {
		return nil, fmt.Errorf("failed to search templates: %w", err)
	}

	identifierLower := strings.ToLower(identifier)
	exactNameMatches := make([]types.Template, 0)
	partialMatches := make([]types.Template, 0)
	for _, candidate := range result.Data {
		if strings.EqualFold(candidate.ID, identifier) {
			return []types.Template{candidate}, nil
		}
		if strings.EqualFold(candidate.Name, identifier) {
			exactNameMatches = append(exactNameMatches, candidate)
			continue
		}
		if strings.Contains(strings.ToLower(candidate.Name), identifierLower) ||
			strings.HasPrefix(strings.ToLower(candidate.ID), identifierLower) {
			partialMatches = append(partialMatches, candidate)
		}
	}

	if len(exactNameMatches) > 0 {
		return exactNameMatches, nil
	}
	if len(partialMatches) == 1 {
		return partialMatches, nil
	}
	candidates := result.Data
	if len(partialMatches) > 0 {
		candidates = partialMatches
	}
	ranked := rankFuzzyTemplateMatches(identifier, candidates)
	if len(ranked) == 0 {
		return nil, nil
	}
	best := ranked[0].score
	if best <= 110 && (len(ranked) == 1 || ranked[1].score-best >= 8) {
		return []types.Template{ranked[0].template}, nil
	}
	limit := min(cmdutil.MaxPromptOptions, len(ranked))
	selected := make([]types.Template, 0, limit)
	for i := range limit {
		selected = append(selected, ranked[i].template)
	}
	return selected, nil
}

func selectTemplateCandidate(matches []types.Template, identifier string, allowPrompt bool) (*types.Template, error) {
	if len(matches) == 0 {
		return nil, nil
	}
	if len(matches) == 1 {
		return &matches[0], nil
	}
	if !allowPrompt || len(matches) > cmdutil.MaxPromptOptions {
		const previewLimit = 5
		limit := min(len(matches), previewLimit)
		parts := make([]string, 0, limit+1)
		for i := range limit {
			parts = append(parts, fmt.Sprintf("%s (%s)", matches[i].Name, matches[i].ID))
		}
		if len(matches) > limit {
			parts = append(parts, fmt.Sprintf("and %d more", len(matches)-limit))
		}
		return nil, fmt.Errorf("ambiguous template %q: %s", identifier, strings.Join(parts, ", "))
	}

	ordered := slices.Clone(matches)
	sort.SliceStable(ordered, func(i, j int) bool {
		left := strings.ToLower(strings.TrimSpace(ordered[i].Name))
		right := strings.ToLower(strings.TrimSpace(ordered[j].Name))
		if left == right {
			return ordered[i].ID < ordered[j].ID
		}
		return left < right
	})

	options := make([]string, len(ordered))
	for i, candidate := range ordered {
		source := kit.Ternary(candidate.IsRemote, "remote", "local")
		custom := kit.Ternary(candidate.IsCustom, "custom", "builtin")
		options[i] = fmt.Sprintf("%s (id: %s, %s, %s)", candidate.Name, candidate.ID, source, custom)
	}
	choice, err := prompt.Select("template", options)
	if err != nil {
		return nil, err
	}
	return &ordered[choice], nil
}

func rankFuzzyTemplateMatches(query string, candidates []types.Template) []rankedTemplateMatch {
	normalizedQuery := normalizeSearchToken(query)
	if normalizedQuery == "" {
		return nil
	}

	ranked := make([]rankedTemplateMatch, 0, len(candidates))
	for _, candidate := range candidates {
		nameScore, nameMatches := fuzzyScore(normalizedQuery, normalizeSearchToken(candidate.Name))
		idScore, idMatches := fuzzyScore(normalizedQuery, normalizeSearchToken(candidate.ID))
		score := 0
		matched := false
		switch {
		case nameMatches && idMatches:
			score = min(nameScore, idScore+10)
			matched = true
		case nameMatches:
			score = nameScore
			matched = true
		case idMatches:
			score = idScore + 10
			matched = true
		}
		if matched {
			ranked = append(ranked, rankedTemplateMatch{template: candidate, score: score})
		}
	}

	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].score != ranked[j].score {
			return ranked[i].score < ranked[j].score
		}
		if ranked[i].template.Name != ranked[j].template.Name {
			return ranked[i].template.Name < ranked[j].template.Name
		}
		return ranked[i].template.ID < ranked[j].template.ID
	})
	return ranked
}

func normalizeSearchToken(value string) string {
	var builder strings.Builder
	builder.Grow(len(value))
	for _, r := range strings.ToLower(strings.TrimSpace(value)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			builder.WriteRune(r)
		}
	}
	return builder.String()
}

func fuzzyScore(query, target string) (int, bool) {
	if query == "" || target == "" {
		return 0, false
	}
	if query == target {
		return 0, true
	}
	if strings.Contains(target, query) {
		return 10 + absInt(len(target)-len(query)), true
	}
	if gap, ok := subsequenceGapPenalty(query, target); ok {
		return 40 + gap, true
	}

	distance := levenshteinDistance(query, target)
	if distance <= max(2, len(query)/3) {
		return 80 + (distance * 8) + absInt(len(target)-len(query)), true
	}
	return 0, false
}

func subsequenceGapPenalty(query, target string) (int, bool) {
	queryRunes := []rune(query)
	targetRunes := []rune(target)
	if len(queryRunes) == 0 {
		return 0, false
	}

	queryIndex := 0
	start := -1
	for index, r := range targetRunes {
		if r != queryRunes[queryIndex] {
			continue
		}
		if start == -1 {
			start = index
		}
		queryIndex++
		if queryIndex == len(queryRunes) {
			return index - start + 1 - len(queryRunes) + absInt(len(targetRunes)-len(queryRunes)), true
		}
	}
	return 0, false
}

func levenshteinDistance(left, right string) int {
	leftRunes := []rune(left)
	rightRunes := []rune(right)
	if len(leftRunes) == 0 {
		return len(rightRunes)
	}
	if len(rightRunes) == 0 {
		return len(leftRunes)
	}

	previous := make([]int, len(rightRunes)+1)
	for index := range previous {
		previous[index] = index
	}
	for leftIndex := 1; leftIndex <= len(leftRunes); leftIndex++ {
		current := make([]int, len(rightRunes)+1)
		current[0] = leftIndex
		for rightIndex := 1; rightIndex <= len(rightRunes); rightIndex++ {
			cost := kit.Ternary(leftRunes[leftIndex-1] != rightRunes[rightIndex-1], 1, 0)
			current[rightIndex] = min(
				current[rightIndex-1]+1,
				previous[rightIndex]+1,
				previous[rightIndex-1]+cost,
			)
		}
		previous = current
	}
	return previous[len(rightRunes)]
}

func absInt(value int) int {
	return kit.Ternary(value < 0, -value, value)
}

func newCreateCmd() *cobra.Command {
	var opts struct {
		name        string
		file        string
		description string
		envFile     string
	}
	cmd := &cobra.Command{
		Use:          "create",
		Short:        "Create a new template",
		Example:      `  arcane-cli templates create --name nginx --file compose.yaml --env-file .env`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			content, err := cmdutil.ReadInput(cmd, opts.file, "Compose file")
			if err != nil {
				return err
			}

			var envContent string
			if opts.envFile != "" {
				envData, readErr := cmdutil.ReadInput(cmd, opts.envFile, "environment file")
				if readErr != nil {
					return readErr
				}
				envContent = string(envData)
			}

			req := types.Template{
				BaseTemplate: types.BaseTemplate{
					Name:        opts.name,
					Description: opts.description,
				},
				Content:    string(content),
				EnvContent: &envContent,
			}

			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Template]{
				Method:         http.MethodPost,
				Path:           clitypes.Templates(),
				Body:           req,
				FailureMessage: "failed to create template",
				Render: func(data types.Template) error {
					output.Success("Template %s created", data.Name)
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Name)
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.name, "name", "", "Template name")
	cmd.Flags().StringVar(&opts.file, "file", "", "Path to the Compose file (- for stdin)")
	cmd.Flags().StringVar(&opts.description, "description", "", "Template description")
	cmd.Flags().StringVar(&opts.envFile, "env-file", "", "Path to the environment file (- for stdin)")
	_ = cmd.MarkFlagRequired("name")
	_ = cmd.MarkFlagRequired("file")
	return cmd
}

func newUpdateCmd() *cobra.Command {
	var opts struct {
		name        string
		file        string
		description string
		envFile     string
	}
	cmd := &cobra.Command{
		Use:          "update <template>",
		Short:        "Update a template",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}

			req := map[string]any{}
			if cmd.Flags().Changed("name") {
				req["name"] = opts.name
			}
			if cmd.Flags().Changed("description") {
				req["description"] = opts.description
			}
			for _, file := range []struct{ path, key, label string }{
				{path: opts.file, key: "content", label: "Compose file"},
				{path: opts.envFile, key: "envContent", label: "environment file"},
			} {
				if file.path == "" {
					continue
				}
				data, readErr := cmdutil.ReadInput(cmd, file.path, file.label)
				if readErr != nil {
					return readErr
				}
				req[file.key] = string(data)
			}
			if len(req) == 0 {
				return errors.New("nothing to update; pass --name, --description, --file or --env-file")
			}
			template, err := savedTemplates.Find(cmd, c, args[0])
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Template]{
				Method:         http.MethodPatch,
				Path:           clitypes.Template(template.ID),
				Body:           req,
				FailureMessage: "failed to update template",
				Render: func(data types.Template) error {
					output.Success("Template %s updated", data.Name)
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Name)
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.name, "name", "", "Template name")
	cmd.Flags().StringVar(&opts.file, "file", "", "Path to the Compose file (- for stdin)")
	cmd.Flags().StringVar(&opts.description, "description", "", "Template description")
	cmd.Flags().StringVar(&opts.envFile, "env-file", "", "Path to the environment file (- for stdin)")
	return cmd
}

func newDownloadCmd() *cobra.Command {
	var opts struct{ outputFile string }
	cmd := &cobra.Command{
		Use:          "download <template>",
		Short:        "Save a registry template in Arcane and print its Compose file",
		Example:      "  arcane-cli templates download nginx --output-file compose.yaml\n  arcane-cli templates download nginx -o compose.yaml",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}
			resolved, _, err := templateRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}
			result, err := c.PostJSON[jsontext.Value](cmd.Context(), clitypes.TemplateAction(resolved.ID, "download"), nil)
			if err != nil {
				return fmt.Errorf("failed to download template: %w", err)
			}
			jsonMode := cmdutil.JSONOutputEnabled(cmd)
			if jsonMode && opts.outputFile == "" {
				if len(result.Data) == 0 {
					return cmdutil.PrintJSON(nil)
				}
				return cmdutil.PrintRawJSON(result.Data)
			}
			var data types.Template
			if decodeErr := json.Unmarshal(result.Data, &data); decodeErr != nil {
				return fmt.Errorf("failed to download template: failed to decode response: %w", decodeErr)
			}
			if opts.outputFile != "" {
				outputPath, absErr := filepath.Abs(opts.outputFile)
				if absErr != nil {
					return fmt.Errorf("failed to write file %s: %w", opts.outputFile, absErr)
				}
				if mkdirErr := (acfs.Host{}).MkdirAll(cmd.Context(), filepath.Dir(outputPath), 0o755); mkdirErr != nil {
					return fmt.Errorf("failed to create directory %s: %w", filepath.Dir(opts.outputFile), mkdirErr)
				}
				file, openErr := acfs.Host{Special: true}.OpenFile(cmd.Context(), outputPath, acfs.OpenOptions{
					Mode:     0o600,
					Write:    true,
					Create:   true,
					Truncate: true,
				})
				if openErr != nil {
					return fmt.Errorf("failed to write file %s: %w", opts.outputFile, openErr)
				}
				_, writeErr := file.WriteString(data.Content)
				if writeErr = errors.Join(writeErr, file.Close()); writeErr != nil {
					return fmt.Errorf("failed to write file %s: %w", opts.outputFile, writeErr)
				}
				if jsonMode {
					return cmdutil.PrintJSON(struct {
						Path  string `json:"path"`
						Bytes int    `json:"bytes"`
					}{Path: opts.outputFile, Bytes: len(data.Content)})
				}
				output.Success("Saved %s", opts.outputFile)
				return nil
			}
			return output.PrintText(data.Content)
		},
	}
	cmd.Flags().StringVarP(&opts.outputFile, "output-file", "o", "", "Output file path")
	return cmd
}

func newDefaultsSaveCmd() *cobra.Command {
	var opts struct {
		saveFile string
		envFile  string
	}
	cmd := &cobra.Command{
		Use:          "save",
		Short:        "Save the files new projects start from",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			content, err := cmdutil.ReadInput(cmd, opts.saveFile, "Compose file")
			if err != nil {
				return err
			}

			var envContent string
			if opts.envFile != "" {
				envData, readErr := cmdutil.ReadInput(cmd, opts.envFile, "environment file")
				if readErr != nil {
					return readErr
				}
				envContent = string(envData)
			}

			req := types.SaveDefaultTemplatesRequest{
				ComposeContent: string(content),
				EnvContent:     envContent,
			}

			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.TemplatesDefault(),
				Body:           req,
				FailureMessage: "failed to save default templates",
				Render: func(types.MessageResponse) error {
					output.Success("Default templates saved")
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.saveFile, "file", "", "Path to the Compose file (- for stdin)")
	cmd.Flags().StringVar(&opts.envFile, "env-file", "", "Path to the environment file (- for stdin); leave it out to save an empty one")
	_ = cmd.MarkFlagRequired("file")
	return cmd
}

func newRegistriesCreateCmd() *cobra.Command {
	var opts struct {
		name     string
		url      string
		desc     string
		disabled bool
	}
	cmd := &cobra.Command{
		Use:          "create",
		Short:        "Add a template registry",
		Example:      `  arcane-cli templates registries create --url https://registry.getarcane.app/registry.json`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.TemplateRegistry]{
				Method: http.MethodPost,
				Path:   clitypes.TemplatesRegistries(),
				Body: map[string]any{
					"name":        opts.name,
					"url":         opts.url,
					"description": opts.desc,
					"enabled":     !opts.disabled,
				},
				FailureMessage: "failed to add template registry",
				Render: func(registry types.TemplateRegistry) error {
					output.Success("Template registry %s added", registry.Name)
					output.KeyValue("ID", registry.ID)
					output.KeyValue("URL", registry.URL)
					output.KeyValue("Enabled", registry.Enabled)
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.name, "name", "", "Registry name (default: the name the registry gives itself)")
	cmd.Flags().StringVar(&opts.url, "url", "", "Registry URL (required)")
	cmd.Flags().StringVar(&opts.desc, "description", "", "Registry description")
	cmd.Flags().BoolVar(&opts.disabled, "disabled", false, "Add the registry without using its templates yet")
	_ = cmd.MarkFlagRequired("url")
	return cmd
}

func newRegistriesUpdateCmd() *cobra.Command {
	var opts struct {
		name    string
		url     string
		desc    string
		enabled bool
	}
	cmd := &cobra.Command{
		Use:          "update <registry>",
		Short:        "Update a template registry",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}

			req := map[string]any{}
			for _, field := range []struct {
				value   any
				key     string
				changed bool
			}{
				{changed: cmd.Flags().Changed("name"), key: "name", value: opts.name},
				{changed: cmd.Flags().Changed("url"), key: "url", value: opts.url},
				{changed: cmd.Flags().Changed("description"), key: "description", value: opts.desc},
				{changed: cmd.Flags().Changed("enabled"), key: "enabled", value: opts.enabled},
			} {
				if field.changed {
					req[field.key] = field.value
				}
			}

			if len(req) == 0 {
				return errors.New("nothing to update; pass --name, --url, --description or --enabled")
			}
			registry, err := registries.Find(cmd, c, args[0])
			if err != nil {
				return err
			}

			// The handler answers with a plain message, not the updated registry.
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPatch,
				Path:           clitypes.TemplateRegistry(registry.ID),
				Body:           req,
				FailureMessage: "failed to update registry",
				Render: func(types.MessageResponse) error {
					output.Success("Template registry %s updated", registry.Name)
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.name, "name", "", "Registry name")
	cmd.Flags().StringVar(&opts.url, "url", "", "Registry URL")
	cmd.Flags().StringVar(&opts.desc, "description", "", "Registry description")
	cmd.Flags().BoolVar(&opts.enabled, "enabled", false, "Enable registry")
	return cmd
}

func newFetchCmd() *cobra.Command {
	var opts struct {
		url string
	}
	cmd := &cobra.Command{
		Use:          "fetch",
		Short:        "List the templates a registry URL offers",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client.NewFromConfig(cmd.Context())
			if err != nil {
				return err
			}

			path := cmdutil.AppendQuery(clitypes.TemplateFetch(), url.Values{"url": []string{opts.url}})
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.TemplateRemoteRegistry]{
				Method:         http.MethodGet,
				Path:           path,
				FailureMessage: "failed to fetch templates",
				Render: func(data types.TemplateRemoteRegistry) error {
					output.Header("%s", cmp.Or(data.Name, "Template registry"))
					output.KeyValue("Description", data.Description)
					output.KeyValue("Author", data.Author)
					output.KeyValue("Version", data.Version)
					rows := make([][]string, len(data.Templates))
					for i, tpl := range data.Templates {
						rows[i] = []string{tpl.ID, tpl.Name, tpl.Version, tpl.Description}
					}
					return cmdutil.PrintTable(cmd, []string{"ID", "NAME", "VERSION", "DESCRIPTION"}, rows, cmdutil.TableSummary{Resource: "templates"})
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.url, "url", "", "Registry URL to read templates from (required)")
	_ = cmd.MarkFlagRequired("url")
	return cmd
}
