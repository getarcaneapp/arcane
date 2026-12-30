package images

import (
	"bufio"
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	charmLog "charm.land/log/v2"
	"github.com/distribution/reference"
	"github.com/docker/go-units"
	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var buildRef = cmdutil.ResourceRef[types.ImageBuildRecord, types.ImageBuildRecord]{
	EnvironmentScoped: true,
	Singular:          "build", Plural: "builds",
	IDHint: "the build ID", ListCmd: "arcane-cli images builds",
	GetPath: clitypes.ImageBuild, ListPath: clitypes.ImageBuilds,
	Matches: func(item types.ImageBuildRecord, lower, original string) bool {
		return strings.EqualFold(item.ID, original)
	},
	Label:        func(item types.ImageBuildRecord) string { return item.ID },
	Promote:      func(item types.ImageBuildRecord) *types.ImageBuildRecord { return &item },
	IdentifierOf: func(item types.ImageBuildRecord) string { return item.ID },
}

func newSearchCmd() *cobra.Command {
	return &cobra.Command{
		Annotations:  map[string]string{"arcane:scope": cmdutil.ScopeRead},
		Use:          "search <term>",
		Short:        "Search Docker Hub images",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			log := charmLog.Default()
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			path := clitypes.ImagesSearch(c.EnvID()) + "?term=" + url.QueryEscape(args[0])

			log.Debugf("Searching images from: %s", path)

			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.ImageSearchResult]{
				Method:         http.MethodGet,
				Path:           path,
				FailureMessage: "failed to search images",
				Render: func(data []types.ImageSearchResult) error {
					headers := []string{"NAME", "DESCRIPTION", "STARS", "OFFICIAL"}
					var rows [][]string
					for _, item := range data {
						rows = append(rows, []string{item.Name, truncateCell(item.Description, 60), strconv.Itoa(item.StarCount), kit.Ternary(item.Official, "Yes", "No")})
					}

					return cmdutil.PrintTable(cmd, headers, rows, cmdutil.TableSummary{Resource: "images"})
				},
			})
		},
	}
}

func newHistoryCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "history <image-id|name>",
		Short:        "Show image layer history",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			log := charmLog.Default()
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			allowPrompt := cmdutil.AllowPrompt(cmd)

			resolved, _, err := ImageRef.Resolve(cmd.Context(), c, args[0], allowPrompt)
			if err != nil {
				return err
			}
			imageID := resolved.ID
			path := clitypes.ImageHistory(c.EnvID(), imageID)

			log.Debugf("Getting image history from: %s", path)

			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.ImageHistoryItem]{
				Method: http.MethodGet, Path: path, Body: nil, FailureMessage: "failed to get image history",
				Render: func(data []types.ImageHistoryItem) error {
					headers := []string{"CREATED", "CREATED BY", "SIZE", "COMMENT"}
					var rows [][]string
					for _, item := range data {
						created := ""
						if item.Created > 0 {
							created = output.Time(time.Unix(item.Created, 0))
						}
						rows = append(rows, []string{created, truncateCell(item.CreatedBy, 60), output.Bytes(item.Size), truncateCell(item.Comment, 30)})
					}

					return cmdutil.PrintTable(cmd, headers, rows, cmdutil.TableSummary{Resource: "layers"})
				},
			})
		},
	}
}

func newTagCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "tag <image-id|name> <new-ref>",
		Short:        "Add a repository tag to an image",
		Example:      `  arcane-cli images tag nginx:alpine registry.example.com/nginx:prod`,
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			log := charmLog.Default()
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			allowPrompt := cmdutil.AllowPrompt(cmd)

			resolved, _, err := ImageRef.Resolve(cmd.Context(), c, args[0], allowPrompt)
			if err != nil {
				return err
			}
			imageID := resolved.ID

			repository, tag := strings.TrimSpace(args[1]), ""
			if index := strings.LastIndex(repository, ":"); index > 0 && !strings.Contains(repository[index+1:], "/") {
				repository, tag = repository[:index], repository[index+1:]
			}
			if repository == "" {
				return errors.New("target repository is required")
			}

			path := clitypes.ImageTag(c.EnvID(), imageID)

			log.Debugf("Tagging image via: %s", path)

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method: http.MethodPost, Path: path, Body: types.ImageTagRequest{Repository: repository, Tag: tag}, FailureMessage: "failed to tag image",
				Render: func(types.MessageResponse) error {
					output.Success("Tagged %s as %s", args[0], args[1])
					return nil
				},
			})
		},
	}
}

func newUntagCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "untag <name:tag>",
		Short:        "Remove one tag from an image and keep the image",
		Example:      `  arcane-cli images untag registry.example.com/nginx:prod`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ImageRef.Resolve(cmd.Context(), c, args[0], false)
			if err != nil {
				return err
			}

			tag := strings.TrimSpace(args[0])
			named, err := reference.ParseNormalizedNamed(tag)
			if err != nil {
				return fmt.Errorf("invalid image tag %q: %w", tag, err)
			}
			candidates := []string{reference.FamiliarString(named), named.String()}
			if named.String() != tag {
				candidates = append(candidates, "localhost/"+tag)
			}
			for _, candidate := range candidates {
				if slices.Contains(resolved.RepoTags, candidate) {
					tag = candidate
					break
				}
			}

			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: fmt.Sprintf("Are you sure you want to remove the tag %s?", tag)})
			if err != nil || !confirmed {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodDelete,
				Path:           clitypes.ImageTag(c.EnvID(), resolved.ID) + "?reference=" + url.QueryEscape(tag),
				FailureMessage: "failed to remove image tag",
				Render: func(types.MessageResponse) error {
					output.Success("Tag %s removed", tag)
					return nil
				},
			})
		},
	}
}

func newExportCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "export <image-id|name> [output-file]",
		Short: "Download an image as a tar archive",
		Example: `  arcane-cli images export nginx:alpine nginx.tar
  arcane-cli images export nginx:alpine - | gzip > nginx.tar.gz`,
		Long:         "Download an image as a tar archive. Pass - to write to stdout.",
		Args:         cobra.RangeArgs(1, 2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			outputFile := strings.Join(args[1:], "")
			name := strings.NewReplacer("/", "_", ":", "_", "@", "_").Replace(strings.TrimSpace(args[0]))
			defaultName := cmp.Or(strings.Trim(name, "._-"), "image") + ".tar"
			if targetErr := cmdutil.CheckOutputFile(cmd, outputFile, defaultName); targetErr != nil {
				return targetErr
			}

			allowPrompt := cmdutil.AllowPrompt(cmd)

			resolved, _, err := ImageRef.Resolve(cmd.Context(), c, args[0], allowPrompt)
			if err != nil {
				return err
			}
			return cmdutil.SaveDownload(cmd, c, cmdutil.SaveSpec{
				Path:           clitypes.ImageExport(c.EnvID(), resolved.ID),
				OutputFile:     outputFile,
				DefaultName:    defaultName,
				FailureMessage: "failed to export image",
				Label:          "Exporting image",
				Timeout:        30 * time.Minute,
				Mode:           0o666,
			})
		},
	}
}

func newAttestationsCmd() *cobra.Command {
	var opts struct {
		platform      string
		predicateType string
		statement     bool
	}
	command := &cobra.Command{
		Use:          "attestations <image>",
		Short:        "Show in-toto attestations attached to an image",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			log := charmLog.Default()
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			imageName := strings.TrimSpace(args[0])
			if imageName == "" {
				return errors.New("image identifier is required")
			}

			u, err := url.Parse(clitypes.ImageAttestations(c.EnvID(), imageName))
			if err != nil {
				return fmt.Errorf("failed to parse endpoint path: %w", err)
			}
			q := u.Query()
			if opts.platform != "" {
				q.Set("platform", opts.platform)
			}
			if opts.predicateType != "" {
				q.Set("predicateType", opts.predicateType)
			}
			if opts.statement {
				q.Set("statement", "true")
			}
			u.RawQuery = q.Encode()
			path := u.String()

			log.Debugf("Getting image attestations from: %s", path)

			return cmdutil.Run(cmd, c, cmdutil.Spec[jsontext.Value]{
				Method: http.MethodGet, Path: path, Body: nil, FailureMessage: "failed to get image attestations",
				Render: func(raw jsontext.Value) error {
					if opts.statement {
						return cmdutil.PrintRawJSON(raw)
					}
					var data types.ImageAttestationList
					if decodeErr := json.Unmarshal(raw, &data); decodeErr != nil {
						return fmt.Errorf("failed to parse response: %w", decodeErr)
					}
					output.Header("Image Attestations")
					output.KeyValue("Image", data.ImageRef)
					output.KeyValue("Subject Digest", data.SubjectDigest)
					output.KeyValue("Platform", data.Platform)

					if len(data.Attestations) == 0 {
						output.Info("No attestations found")
						return nil
					}

					headers := []string{"PREDICATE TYPE", "PLATFORM", "DIGEST", "SIZE"}
					var rows [][]string
					for _, att := range data.Attestations {
						rows = append(rows, []string{att.PredicateType, att.Platform, truncateCell(att.Digest, 19), output.Bytes(att.Size)})
					}
					if tableErr := cmdutil.PrintTable(cmd, headers, rows); tableErr != nil {
						return tableErr
					}

					return nil
				},
			})
		},
	}
	command.Flags().StringVar(&opts.platform, "platform", "", "OCI platform selector (e.g. linux/amd64)")
	command.Flags().StringVar(&opts.predicateType, "predicate-type", "", "Exact in-toto predicate type URI to include")
	command.Flags().BoolVar(&opts.statement, "statement", false, "Include verbatim statement JSON bodies (implies JSON output)")
	cmdutil.SetResource(ImageRef, command)
	return command
}

func newBuildCmd() *cobra.Command {
	var opts struct {
		dockerfile string
		inlineFile string
		target     string
		network    string
		provider   string
		isolation  string
		shmSize    string
		tags       []string
		args       []string
		platforms  []string
		labels     []string
		cacheFrom  []string
		cacheTo    []string
		addHosts   []string
		ulimits    []string
		allow      []string
		noCache    bool
		pull       bool
		push       bool
		load       bool
		privileged bool
	}
	command := &cobra.Command{
		Annotations: map[string]string{"arcane:scope": cmdutil.ScopeDestination},
		Use:         "build <context-dir|git-url>",
		Short:       "Build an image with BuildKit on the server",
		Example: `  arcane-cli images build https://github.com/myorg/app.git --tag myorg/app:latest
  arcane-cli images build /srv/projects/app --file Dockerfile.prod --tag app:prod --build-arg VERSION=1.2`,
		Long:         "Build a Docker image using BuildKit with streaming progress output.\n\nThe context argument is a build context directory on the Arcane server or a Git URL.",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			log := charmLog.Default()
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			// Builds can take a long time
			c.SetTimeout(30 * time.Minute)

			requestBody := types.BuildRequest{
				ContextDir: args[0], Dockerfile: opts.dockerfile,
				Tags: opts.tags, Target: opts.target,
				Platforms: opts.platforms, Network: opts.network,
				Provider: opts.provider, NoCache: opts.noCache,
				Pull: opts.pull, Push: opts.push, Load: opts.load,
				CacheFrom: opts.cacheFrom, CacheTo: opts.cacheTo,
				ExtraHosts: opts.addHosts, Entitlements: opts.allow,
				Isolation: opts.isolation, Privileged: opts.privileged,
			}
			if opts.shmSize != "" {
				size, sizeErr := units.RAMInBytes(opts.shmSize)
				if sizeErr != nil {
					return fmt.Errorf("invalid --shm-size %q; expected a size such as 128m", opts.shmSize)
				}
				requestBody.ShmSize = size
			}
			if opts.inlineFile != "" {
				content, readErr := cmdutil.ReadInput(cmd, opts.inlineFile, "Dockerfile")
				if readErr != nil {
					return readErr
				}
				requestBody.DockerfileInline = string(content)
			}
			for _, pairs := range []struct {
				target *map[string]string
				flag   string
				values []string
			}{
				{target: &requestBody.BuildArgs, flag: "build-arg", values: opts.args},
				{target: &requestBody.Labels, flag: "label", values: opts.labels},
				{target: &requestBody.Ulimits, flag: "ulimit", values: opts.ulimits},
			} {
				if len(pairs.values) == 0 {
					continue
				}
				*pairs.target = make(map[string]string, len(pairs.values))
				for _, pair := range pairs.values {
					key, value, valid := strings.Cut(pair, "=")
					if !valid || key == "" {
						return fmt.Errorf("invalid --%s %q; expected KEY=VALUE", pairs.flag, pair)
					}
					(*pairs.target)[key] = value
				}
			}
			payload, marshalErr := json.Marshal(requestBody, json.OmitZeroStructFields(true))
			if marshalErr != nil {
				return fmt.Errorf("failed to build image: %w", marshalErr)
			}

			path := clitypes.ImagesBuild(c.EnvID())

			log.Debugf("Building image via: %s", path)

			resp, err := c.Request(cmd.Context(), http.MethodPost, path, jsontext.Value(payload))
			if err != nil {
				return fmt.Errorf("failed to build image: %w", err)
			}
			defer func() { _ = resp.Body.Close() }()
			if ensureSuccessStatusErr := cmdutil.EnsureSuccessStatus(resp); ensureSuccessStatusErr != nil {
				return fmt.Errorf("failed to build image: %w", ensureSuccessStatusErr)
			}

			buildErr := readBuildStream(cmd, resp.Body)
			if buildErr != nil && strings.Contains(buildErr.Error(), "build context not found") {
				return fmt.Errorf("%w\n\nThe folder must be on the host of the agent that builds the image, not on this computer. Copy your files there with `arcane-cli images builds workspace put` "+
					"and pass their folder in the builds directory, such as /builds/app, or pass a Git URL", buildErr)
			}
			return buildErr
		},
	}
	command.Flags().StringArrayVarP(&opts.tags, "tag", "t", nil, "Image tag (repeatable)")
	command.Flags().StringVarP(&opts.dockerfile, "file", "f", "", "Dockerfile path within the build context")
	command.Flags().StringVar(&opts.inlineFile, "dockerfile-inline", "", "Local Dockerfile to build with instead of one in the context (- reads stdin)")
	command.Flags().StringArrayVar(&opts.args, "build-arg", nil, "Build argument KEY=VALUE (repeatable)")
	command.Flags().StringVar(&opts.target, "target", "", "Target build stage")
	command.Flags().StringArrayVar(&opts.platforms, "platform", nil, "Target platform (repeatable)")
	command.Flags().StringVar(&opts.network, "network", "", "Build network mode")
	cmdutil.EnumVarP(command, command.Flags(), &opts.provider, "provider", "", "", "Build provider override", "local", "depot")
	command.Flags().BoolVar(&opts.noCache, "no-cache", false, "Disable build cache")
	command.Flags().BoolVar(&opts.pull, "pull", false, "Always pull referenced base images")
	command.Flags().BoolVar(&opts.push, "push", false, "Push the image after building")
	command.Flags().BoolVar(&opts.load, "load", false, "Load the image into the local Docker daemon")
	command.Flags().StringArrayVar(&opts.labels, "label", nil, "Image label KEY=VALUE (repeatable)")
	command.Flags().StringArrayVar(&opts.cacheFrom, "cache-from", nil, "Cache source, such as type=registry,ref=myorg/app:cache (repeatable)")
	command.Flags().StringArrayVar(&opts.cacheTo, "cache-to", nil, "Cache target (repeatable, depot only)")
	command.Flags().StringArrayVar(&opts.addHosts, "add-host", nil, "Extra host HOST:IP (repeatable, local only)")
	command.Flags().StringArrayVar(&opts.ulimits, "ulimit", nil, "Resource limit such as nofile=1024:2048 (repeatable, local only)")
	command.Flags().StringVar(&opts.shmSize, "shm-size", "", "Shared memory size such as 128m (local only)")
	command.Flags().StringVar(&opts.isolation, "isolation", "", "Container isolation technology (local only)")
	command.Flags().StringArrayVar(&opts.allow, "allow", nil, "Extra privilege such as network.host (repeatable, depot only)")
	command.Flags().BoolVar(&opts.privileged, "privileged", false, "Run the build with full privileges (depot only)")
	return command
}

func newBuildsCmd() *cobra.Command {
	var opts struct {
		status   string
		provider string
		search   string
		sort     string
		order    string
		limit    int
		start    int
		all      bool
	}
	command := &cobra.Command{
		Annotations:  map[string]string{"arcane:scope": cmdutil.ScopeMerged},
		Use:          "builds",
		Short:        "List image build history",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.ImageBuildRecord]{
				Resource: "builds",
				Endpoint: clitypes.ImageBuilds(c.EnvID()),
				Params:   cmdutil.ListParams{Resource: "builds", Limit: opts.limit, FallbackDefault: 0, Start: opts.start, All: opts.all},
				Query: queryValues(map[string]string{
					"status":   opts.status,
					"provider": opts.provider,
					"search":   opts.search,
					"sort":     opts.sort,
					"order":    opts.order,
				}),
				Headers: []string{"ID", "IMAGE", "STATUS", "STARTED", "DURATION"},
				Row: func(record types.ImageBuildRecord) []string {
					label := truncateCell(record.ContextDir, 40)
					if len(record.Tags) > 0 {
						label = record.Tags[0]
					}
					return []string{
						record.ID,
						label,
						record.Status,
						output.Time(record.CreatedAt),
						formatDuration(record.DurationMs),
					}
				},
			})
		},
	}
	command.Flags().IntVarP(&opts.limit, "limit", "n", 0, "Number of builds to show (server default 20)")
	command.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	command.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	cmdutil.EnumVarP(command, command.Flags(), &opts.status, "status", "", "", "Filter by status", "running", "success", "failed")
	cmdutil.EnumVarP(command, command.Flags(), &opts.provider, "provider", "", "", "Filter by provider", "local", "depot")
	command.Flags().StringVar(&opts.search, "search", "", "Only show builds that contain this text")
	cmdutil.EnumVarP(command, command.Flags(), &opts.sort, "sort", "", "", "Field to sort by", "createdAt", "completedAt", "status")
	cmdutil.EnumVarP(command, command.Flags(), &opts.order, "order", "", "", "Sort order", "asc", "desc")
	command.AddCommand(newBuildsGetCmd(), newWorkspaceCmd())
	return command
}

func newBuildsGetCmd() *cobra.Command {
	command := &cobra.Command{
		Use:          "get <build-id>",
		Short:        "Get an image build history entry",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			log := charmLog.Default()
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			path := clitypes.ImageBuild(c.EnvID(), args[0])

			log.Debugf("Getting image build from: %s", path)

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ImageBuildRecord]{
				Method: http.MethodGet, Path: path, Body: nil, FailureMessage: "failed to get image build",
				Render: func(data types.ImageBuildRecord) error {
					record := data

					output.Header("Build Details")
					output.KeyValue("ID", record.ID)
					output.KeyValue("Status", record.Status)
					output.KeyValue("Provider", record.Provider)
					output.KeyValue("Context", record.ContextDir)
					output.KeyValue("Dockerfile", record.Dockerfile)
					if len(record.Tags) > 0 {
						output.KeyValue("Tags", strings.Join(record.Tags, ", "))
					}
					if len(record.Platforms) > 0 {
						output.KeyValue("Platforms", strings.Join(record.Platforms, ", "))
					}
					output.KeyValue("Target", record.Target)
					output.KeyValue("User", kit.FromPtr(record.Username))
					output.KeyValue("Started", record.CreatedAt)
					output.KeyValue("Completed", record.CompletedAt)
					output.KeyValue("Duration", formatDuration(record.DurationMs))
					output.KeyValue("Digest", kit.FromPtr(record.Digest))
					output.KeyValue("Error", kit.FromPtr(record.ErrorMessage))

					if kit.FromPtr(record.Output) != "" {
						output.Header("Output")
						if printErr := output.PrintText(*record.Output + "\n"); printErr != nil {
							return printErr
						}
						if record.OutputTruncated {
							output.Warning("Output was truncated")
						}
					}

					return nil
				},
			})
		},
	}
	cmdutil.SetResource(buildRef, command)
	return command
}

func truncateCell(value string, limit int) string {
	value = strings.ReplaceAll(value, "\n", " ")
	if limit > 3 && len(value) > limit {
		return value[:limit-3] + "..."
	}
	return value
}

func readBuildStream(cmd *cobra.Command, reader io.Reader) error {
	jsonMode := cmdutil.JSONOutputEnabled(cmd)
	frames := make([]jsontext.Value, 0)
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	done := false
	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)
		var frame struct {
			Log   *string `json:"log"`
			Type  string  `json:"type"`
			Error string  `json:"error"`
			Done  bool    `json:"done"`
		}
		framed := strings.HasPrefix(trimmed, "{") && json.Unmarshal([]byte(trimmed), &frame) == nil
		if jsonMode && trimmed != "" {
			// Plain build log lines become JSON strings so stdout stays one array.
			value, _ := json.Marshal(line)
			frames = append(frames, jsontext.Value(kit.Ternary(framed, []byte(trimmed), value)))
		}
		if framed {
			if frame.Error != "" {
				return fmt.Errorf("build error: %s", frame.Error)
			}
			if frame.Done {
				done = true
				continue
			}
			if frame.Type != "" {
				continue
			}
			if frame.Log != nil {
				line = *frame.Log
			}
		}
		if !jsonMode {
			_, _ = fmt.Fprintln(output.Stdout(), line)
		}
	}
	if scanErr := scanner.Err(); scanErr != nil {
		return fmt.Errorf("failed to read build stream: %w", scanErr)
	}
	if !done {
		return errors.New("build stream ended without completion frame")
	}
	if jsonMode {
		return cmdutil.PrintJSON(frames)
	}
	output.Success("Image built")
	return nil
}
