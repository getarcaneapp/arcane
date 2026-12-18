package templates

import (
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

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/help"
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

var templateRef = cmdutil.ResourceRef[types.Template, types.Template]{
	Singular:         "template",
	Plural:           "templates",
	IDHint:           "the template ID",
	ListCmd:          "arcane templates list",
	GetPath:          func(_, identifier string) string { return clitypes.Template(identifier) },
	SearchCandidates: searchTemplateCandidates,
	SelectCandidate:  selectTemplateCandidate,
	Promote:          func(match types.Template) *types.Template { return &match },
}

func Command() *cli.Command {
	cmd := &cli.Command{
		Name:     "templates",
		Aliases:  []string{"template", "tpl"},
		Synopsis: "Manage Docker Compose templates",
		Commands: cli.Commands{
			newListCmd(),
			newDefaultCmd(),
			newContentCmd(),
			newRegistriesCmd(),
			newDeleteCmd(),
			newGetCmd(),
			newCreateCmd(),
			newUpdateCmd(),
			newDownloadCmd(),
			newFetchCmd(),
		},
	}
	cmdutil.SetScope(cmdutil.ScopeGlobal, cmd)
	return cmd
}

func newListCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List local templates",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of templates to show"},
			cli.Flag[int]{Name: "start", Usage: "Offset for pagination"},
			cli.Flag[bool]{Name: "all", Short: "a", Usage: "List all templates (including remote)"},
		},
		Before: func(cmd *cli.Context) error {
			if err := cmdutil.NoArgs(cmd); err != nil {
				return err
			}
			if conflictErr := cmdutil.ExclusiveFlags(cmd, "all", "limit"); conflictErr != nil {
				return conflictErr
			}
			return cmdutil.ExclusiveFlags(cmd, "all", "start")
		},
		Run: func(cmd *cli.Context) error {
			opts := struct {
				limit           int
				start           int
				templateListAll bool
			}{
				limit:           cmd.Flag[int]("limit"),
				start:           cmd.Flag[int]("start"),
				templateListAll: cmd.Flag[bool]("all"),
			}

			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			headers := []string{"NAME", "CUSTOM", "REMOTE", "DESCRIPTION"}

			if opts.templateListAll {
				return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.Template]{
					Method:         http.MethodGet,
					Path:           clitypes.TemplatesAll(),
					FailureMessage: "failed to list templates",
					Render: func(data []types.Template) error {
						rows := make([][]string, len(data))
						for i, tpl := range data {
							rows[i] = []string{
								tpl.Name,
								kit.Ternary(tpl.IsCustom, "yes", "no"),
								kit.Ternary(tpl.IsRemote, "yes", "no"),
								tpl.Description,
							}
						}
						if tableErr := output.Table(headers, rows); tableErr != nil {
							return tableErr
						}
						output.Showing(len(data), int64(len(data)), "templates")
						return nil
					},
				})
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.Template]{
				Resource: "templates",
				Endpoint: clitypes.Templates(),
				Params:   cmdutil.ListParams{Resource: "templates", Limit: opts.limit, FallbackDefault: 20, Start: opts.start},
				Headers:  headers,
				Row: func(tpl types.Template) []string {
					return []string{
						tpl.Name,
						kit.Ternary(tpl.IsCustom, "yes", "no"),
						kit.Ternary(tpl.IsRemote, "yes", "no"),
						tpl.Description,
					}
				},
			})
		},
	}
	return cmd
}

func newDefaultCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "default",
		Synopsis: "Get default templates",
		Commands: cli.Commands{
			newDefaultsSaveCmd(),
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.DefaultTemplatesResponse]{
				Method:         http.MethodGet,
				Path:           clitypes.TemplatesDefault(),
				FailureMessage: "failed to get default templates",
				Render: func(data types.DefaultTemplatesResponse) error {
					output.Header("Default Templates")
					output.KeyValue("Compose Template", fmt.Sprintf("%d bytes", len(data.ComposeTemplate)))
					output.KeyValue("Env Template", fmt.Sprintf("%d bytes", len(data.EnvTemplate)))
					return nil
				},
			})
		},
	}
	return cmd
}

func newContentCmd() *cli.Command {
	return &cli.Command{
		Name:     "content",
		Synopsis: "Get template content",
		Usage:    "<template-id>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.TemplateContent]{
				Method:         http.MethodGet,
				Path:           clitypes.TemplateContent(cmd.Args[0]),
				FailureMessage: "failed to get template content",
				Render: func(data types.TemplateContent) error {
					output.Header("Template Content")
					output.KeyValue("Name", data.Template.Name)
					output.KeyValue("Description", data.Template.Description)
					output.KeyValue("Services", strconv.Itoa(len(data.Services)))
					output.KeyValue("Env Variables", strconv.Itoa(len(data.EnvVariables)))
					_, _ = fmt.Fprintln(output.Stdout(), "\n--- Compose Content ---")
					_, _ = fmt.Fprintln(output.Stdout(), data.Content)
					if data.EnvContent != "" {
						_, _ = fmt.Fprintln(output.Stdout(), "\n--- Environment Content ---")
						_, _ = fmt.Fprintln(output.Stdout(), data.EnvContent)
					}
					return nil
				},
			})
		},
	}
}

func newRegistriesCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "registries",
		Aliases:  []string{"reg"},
		Synopsis: "List template registries",
		Commands: cli.Commands{
			newRegistriesUpdateCmd(),
			newDeleteRegistryCmd(),
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.TemplateRegistry]{
				Method:         http.MethodGet,
				Path:           clitypes.TemplatesRegistries(),
				FailureMessage: "failed to list registries",
				Render: func(data []types.TemplateRegistry) error {
					headers := []string{"ID", "NAME", "URL", "ENABLED"}
					rows := make([][]string, len(data))
					for i, reg := range data {
						enabled := kit.Ternary(reg.Enabled, "yes", "no")
						rows[i] = []string{
							reg.ID,
							reg.Name,
							reg.URL,
							enabled,
						}
					}

					if tableErr := output.Table(headers, rows); tableErr != nil {
						return tableErr
					}
					_, _ = fmt.Fprintf(output.Stdout(), "\nTotal: %d registries\n", len(data))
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
		Synopsis: "Delete template",
		Usage:    "<template-id>",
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

			label := "template " + cmd.Args[0]
			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Are you sure you want to delete %s?", label),
				Path:           clitypes.Template(cmd.Args[0]),
				Body:           nil,
				FailureMessage: "failed to delete " + label,
				SuccessMessage: fmt.Sprintf("Deleted %s successfully", label),
			})
		},
	}
	return cmd
}

func newDeleteRegistryCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "delete",
		Aliases:  []string{"rm", "remove"},
		Synopsis: "Delete template registry",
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

			label := "template registry " + cmd.Args[0]
			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Are you sure you want to delete %s?", label),
				Path:           clitypes.TemplateRegistry(cmd.Args[0]),
				Body:           nil,
				FailureMessage: "failed to delete " + label,
				SuccessMessage: fmt.Sprintf("Deleted %s successfully", label),
			})
		},
	}
	return cmd
}

func newGetCmd() *cli.Command {
	return &cli.Command{
		Name:     "get",
		Synopsis: "Get a template by ID or name",
		Usage:    "<template>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			allowPrompt := cmdutil.AllowPrompt(cmd)
			resolved, _, err := templateRef.Resolve(cmd.Ctx, c, cmd.Args[0], allowPrompt)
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
			custom := kit.Ternary(tpl.IsCustom, "yes", "no")
			remote := kit.Ternary(tpl.IsRemote, "yes", "no")
			output.KeyValue("Custom", custom)
			output.KeyValue("Remote", remote)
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

func newCreateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "create",
		Synopsis: "Create a new template",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "name", Usage: "Template name", Required: true},
			cli.Flag[string]{Name: "file", Usage: "Path to Docker Compose file", Required: true},
			cli.Flag[string]{Name: "description", Usage: "Template description"},
			cli.Flag[string]{Name: "env-file", Usage: "Path to environment file"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				name        string
				file        string
				description string
				envFile     string
			}{
				name:        cmd.Flag[string]("name"),
				file:        cmd.Flag[string]("file"),
				description: cmd.Flag[string]("description"),
				envFile:     cmd.Flag[string]("env-file"),
			}

			filePath, err := filepath.Abs(opts.file)
			if err != nil {
				return fmt.Errorf("failed to read file %s: %w", opts.file, err)
			}
			content, err := acfs.Host{Special: true}.ReadFile(cmd.Ctx, filePath)
			if err != nil {
				return fmt.Errorf("failed to read file %s: %w", opts.file, err)
			}

			var envContent string
			if opts.envFile != "" {
				envPath, readFileErr := filepath.Abs(opts.envFile)
				if readFileErr != nil {
					return fmt.Errorf("failed to read env file %s: %w", opts.envFile, readFileErr)
				}
				envData, readFileErr := acfs.Host{Special: true}.ReadFile(cmd.Ctx, envPath)
				if readFileErr != nil {
					return fmt.Errorf("failed to read env file %s: %w", opts.envFile, readFileErr)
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

			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Template]{
				Method:         http.MethodPost,
				Path:           clitypes.Templates(),
				Body:           req,
				FailureMessage: "failed to create template",
				Render: func(data types.Template) error {
					output.Success("Template created successfully")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Name)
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
		Synopsis: "Update a template",
		Usage:    "<template-id>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "name", Usage: "Template name"},
			cli.Flag[string]{Name: "file", Usage: "Path to Docker Compose file"},
			cli.Flag[string]{Name: "description", Usage: "Template description"},
			cli.Flag[string]{Name: "env-file", Usage: "Path to environment file"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				name        string
				file        string
				description string
				envFile     string
			}{
				name:        cmd.Flag[string]("name"),
				file:        cmd.Flag[string]("file"),
				description: cmd.Flag[string]("description"),
				envFile:     cmd.Flag[string]("env-file"),
			}

			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			req := map[string]any{}
			if cmd.Flags.IsSet("name") {
				req["name"] = opts.name
			}
			if cmd.Flags.IsSet("description") {
				req["description"] = opts.description
			}
			if opts.file != "" {
				filePath, readFileErr := filepath.Abs(opts.file)
				if readFileErr != nil {
					return fmt.Errorf("failed to read file %s: %w", opts.file, readFileErr)
				}
				contentData, readFileErr := acfs.Host{Special: true}.ReadFile(cmd.Ctx, filePath)
				if readFileErr != nil {
					return fmt.Errorf("failed to read file %s: %w", opts.file, readFileErr)
				}
				req["content"] = string(contentData)
			}
			if opts.envFile != "" {
				envPath, readEnvFileErr := filepath.Abs(opts.envFile)
				if readEnvFileErr != nil {
					return fmt.Errorf("failed to read env file %s: %w", opts.envFile, readEnvFileErr)
				}
				envData, readEnvFileErr := acfs.Host{Special: true}.ReadFile(cmd.Ctx, envPath)
				if readEnvFileErr != nil {
					return fmt.Errorf("failed to read env file %s: %w", opts.envFile, readEnvFileErr)
				}
				req["envContent"] = string(envData)
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Template]{
				Method:         http.MethodPatch,
				Path:           clitypes.Template(cmd.Args[0]),
				Body:           req,
				FailureMessage: "failed to update template",
				Render: func(data types.Template) error {
					output.Success("Template updated successfully")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Name)
					return nil
				},
			})
		},
	}
	return cmd
}

func newDownloadCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "download",
		Synopsis: "Download template compose file",
		Help:     "Download template compose file" + help.Examples + "  arcane templates download <template-id> --output-file compose.yaml\n  arcane templates download <template-id> -o compose.yaml",
		Usage:    "<template-id>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "output-file", Short: "o", Usage: "Output file path"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct{ outputFile string }{
				outputFile: cmd.Flag[string]("output-file"),
			}

			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}
			result, err := c.PostJSON[jsontext.Value](cmd.Ctx, clitypes.TemplateAction(cmd.Args[0], "download"), nil)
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
				if mkdirErr := (acfs.Host{}).MkdirAll(cmd.Ctx, filepath.Dir(outputPath), 0o755); mkdirErr != nil {
					return fmt.Errorf("failed to create directory %s: %w", filepath.Dir(opts.outputFile), mkdirErr)
				}
				file, openErr := acfs.Host{Special: true}.OpenFile(cmd.Ctx, outputPath, acfs.OpenOptions{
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
				output.Success("Template downloaded to %s", opts.outputFile)
				return nil
			}
			_, writeErr := fmt.Fprint(output.Stdout(), data.Content)
			return writeErr
		},
	}
	return cmd
}

func newDefaultsSaveCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "save",
		Synopsis: "Save default templates",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "file", Usage: "Path to compose content file", Required: true},
			cli.Flag[string]{Name: "env-file", Usage: "Path to environment content file"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				saveFile string
				envFile  string
			}{
				saveFile: cmd.Flag[string]("file"),
				envFile:  cmd.Flag[string]("env-file"),
			}

			savePath, err := filepath.Abs(opts.saveFile)
			if err != nil {
				return fmt.Errorf("failed to read file %s: %w", opts.saveFile, err)
			}
			content, err := acfs.Host{Special: true}.ReadFile(cmd.Ctx, savePath)
			if err != nil {
				return fmt.Errorf("failed to read file %s: %w", opts.saveFile, err)
			}

			var envContent string
			if opts.envFile != "" {
				envPath, readFileErr := filepath.Abs(opts.envFile)
				if readFileErr != nil {
					return fmt.Errorf("failed to read env file %s: %w", opts.envFile, readFileErr)
				}
				envData, readFileErr := acfs.Host{Special: true}.ReadFile(cmd.Ctx, envPath)
				if readFileErr != nil {
					return fmt.Errorf("failed to read env file %s: %w", opts.envFile, readFileErr)
				}
				envContent = string(envData)
			}

			req := types.SaveDefaultTemplatesRequest{
				ComposeContent: string(content),
				EnvContent:     envContent,
			}

			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.TemplatesDefault(),
				Body:           req,
				FailureMessage: "failed to save default templates",
				Render: func(types.MessageResponse) error {
					output.Success("%s", "Default templates saved successfully")
					return nil
				},
			})
		},
	}
	return cmd
}

func newRegistriesUpdateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "update",
		Synopsis: "Update a template registry",
		Usage:    "<registry-id>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "name", Usage: "Registry name"},
			cli.Flag[string]{Name: "url", Usage: "Registry URL"},
			cli.Flag[string]{Name: "description", Usage: "Registry description"},
			cli.Flag[bool]{Name: "enabled", Usage: "Enable registry"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				name    string
				url     string
				desc    string
				enabled bool
			}{
				name:    cmd.Flag[string]("name"),
				url:     cmd.Flag[string]("url"),
				desc:    cmd.Flag[string]("description"),
				enabled: cmd.Flag[bool]("enabled"),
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
				{changed: cmd.Flags.IsSet("name"), key: "name", value: opts.name},
				{changed: cmd.Flags.IsSet("url"), key: "url", value: opts.url},
				{changed: cmd.Flags.IsSet("description"), key: "description", value: opts.desc},
				{changed: cmd.Flags.IsSet("enabled"), key: "enabled", value: opts.enabled},
			} {
				if field.changed {
					req[field.key] = field.value
				}
			}

			// The handler answers with a plain message, not the updated registry.
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPatch,
				Path:           clitypes.TemplateRegistry(cmd.Args[0]),
				Body:           req,
				FailureMessage: "failed to update registry",
				Render: func(types.MessageResponse) error {
					output.Success("Template registry updated successfully")
					output.KeyValue("ID", cmd.Args[0])
					return nil
				},
			})
		},
	}
	return cmd
}

func newFetchCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "fetch",
		Synopsis: "Fetch remote template registries",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "url", Usage: "Registry URL to fetch templates from (required)", Required: true},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				url string
			}{
				url: cmd.Flag[string]("url"),
			}

			c, err := client.NewFromConfig(cmd.Ctx)
			if err != nil {
				return err
			}

			path := cmdutil.AppendQuery(clitypes.TemplateFetch(), url.Values{"url": []string{opts.url}})
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.TemplateRemoteRegistry]{
				Method:         http.MethodGet,
				Path:           path,
				FailureMessage: "failed to fetch templates",
				Render: func(data types.TemplateRemoteRegistry) error {
					output.Success("Remote templates fetched successfully")
					return nil
				},
			})
		},
	}
	return cmd
}
