package images

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	charmLog "charm.land/log/v2"
	"github.com/ofkm/cli"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var buildRef = cmdutil.ResourceRef[types.ImageBuildRecord, types.ImageBuildRecord]{
	EnvironmentScoped: true,
	Singular:          "build", Plural: "builds",
	IDHint: "the identifier", ListCmd: "arcane-cli images builds",
	GetPath: clitypes.ImageBuild, ListPath: clitypes.ImageBuilds,
	Matches: func(item types.ImageBuildRecord, lower, original string) bool {
		return strings.EqualFold(item.ID, original)
	},
	Label:        func(item types.ImageBuildRecord) string { return item.ID },
	Promote:      func(item types.ImageBuildRecord) *types.ImageBuildRecord { return &item },
	IdentifierOf: func(item types.ImageBuildRecord) string { return item.ID },
}

func newSearchCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "search",
		Synopsis: "Search Docker Hub images",
		Usage:    "<term>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			log := charmLog.Default()
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			path := clitypes.ImagesSearch(c.EnvID()) + "?term=" + url.QueryEscape(cmd.Args[0])

			log.Debugf("Searching images from: %s", path)

			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.ImageSearchResult]{
				Method:         http.MethodGet,
				Path:           path,
				FailureMessage: "failed to search images",
				Render: func(data []types.ImageSearchResult) error {
					headers := []string{"NAME", "DESCRIPTION", "STARS", "OFFICIAL"}
					var rows [][]string
					for _, item := range data {
						rows = append(rows, []string{item.Name, truncateCell(item.Description, 60), strconv.Itoa(item.StarCount), kit.Ternary(item.Official, "Yes", "")})
					}

					return cmdutil.PrintTable(cmd, headers, rows, cmdutil.TableSummary{Resource: "results", Total: int64(len(data)), Paginated: true})
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newHistoryCmd() *cli.Command {
	return &cli.Command{
		Name:     "history",
		Synopsis: "Show image layer history",
		Usage:    "<image-id|name>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			log := charmLog.Default()
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			allowPrompt := cmdutil.AllowPrompt(cmd)

			resolved, _, err := ImageRef.Resolve(cmd.Ctx, c, cmd.Args[0], allowPrompt)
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
							created = time.Unix(item.Created, 0).Format(time.RFC3339)
						}
						rows = append(rows, []string{created, truncateCell(item.CreatedBy, 60), output.Bytes(item.Size), truncateCell(item.Comment, 30)})
					}

					return cmdutil.PrintTable(cmd, headers, rows)
				},
			})
		},
	}
}

func newTagCmd() *cli.Command {
	return &cli.Command{
		Name:     "tag",
		Synopsis: "Add a repository tag to an image",
		Usage:    "<image-id|name> <new-ref>",
		Before:   cmdutil.ExactArgs(2),
		Run: func(cmd *cli.Context) error {
			log := charmLog.Default()
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			allowPrompt := cmdutil.AllowPrompt(cmd)

			resolved, _, err := ImageRef.Resolve(cmd.Ctx, c, cmd.Args[0], allowPrompt)
			if err != nil {
				return err
			}
			imageID := resolved.ID

			repository, tag := strings.TrimSpace(cmd.Args[1]), ""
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
				Render: func(data types.MessageResponse) error {
					output.Success("%s", data.Message)

					return nil
				},
			})
		},
	}
}

func newExportCmd() *cli.Command {
	return &cli.Command{
		Name:     "export",
		Synopsis: "Download an image as a tar archive",
		Usage:    "<image-id|name> [output-file]",
		Before:   cmdutil.RangeArgs(1, 2),
		Run: func(cmd *cli.Context) error {
			log := charmLog.Default()
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			// Exporting large images can take a long time
			c.SetTimeout(30 * time.Minute)

			allowPrompt := cmdutil.AllowPrompt(cmd)

			resolved, _, err := ImageRef.Resolve(cmd.Ctx, c, cmd.Args[0], allowPrompt)
			if err != nil {
				return err
			}
			imageID := resolved.ID

			name := strings.NewReplacer("/", "_", ":", "_", "@", "_").Replace(strings.TrimSpace(cmd.Args[0]))
			outputFile := cmp.Or(strings.Trim(name, "._-"), "image") + ".tar"
			if len(cmd.Args) == 2 {
				outputFile = cmd.Args[1]
			}

			path := clitypes.ImageExport(c.EnvID(), imageID)

			log.Debugf("Exporting image from: %s", path)

			resp, err := c.RequestRaw(cmd.Ctx, http.MethodGet, path, nil, nil)
			if err != nil {
				return fmt.Errorf("failed to export image: %w", err)
			}
			defer func() { _ = resp.Body.Close() }()
			if ensureSuccessStatusErr := cmdutil.EnsureSuccessStatus(resp); ensureSuccessStatusErr != nil {
				return fmt.Errorf("failed to export image: %w", ensureSuccessStatusErr)
			}

			outputPath, err := filepath.Abs(outputFile)
			if err != nil {
				return fmt.Errorf("failed to create output file: %w", err)
			}
			file, err := acfs.Host{Special: true}.OpenFile(cmd.Ctx, outputPath, acfs.OpenOptions{
				Mode:     0o666,
				Write:    true,
				Create:   true,
				Truncate: true,
			})
			if err != nil {
				return fmt.Errorf("failed to create output file: %w", err)
			}

			written, err := output.Copy(cmd.Ctx, file, resp.Body, output.TransferOptions{
				Total:        resp.ContentLength,
				Label:        "Exporting image",
				ShowProgress: !cmdutil.JSONOutputEnabled(cmd),
			})
			if closeErr := file.Close(); closeErr != nil && err == nil {
				err = closeErr
			}
			if err != nil {
				_ = acfs.Host{}.Remove(context.WithoutCancel(cmd.Ctx), outputPath)
				return fmt.Errorf("failed to write image archive: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(struct {
					Path  string `json:"path"`
					Bytes int64  `json:"bytes"`
				}{Path: outputFile, Bytes: written})
			}
			output.Success("Saved %s (%s)", outputFile, output.Bytes(written))

			return nil
		},
	}
}

func newAttestationsCmd() *cli.Command {
	command := &cli.Command{
		Name:     "attestations",
		Synopsis: "Show in-toto attestations attached to an image",
		Usage:    "<image>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "platform", Usage: "OCI platform selector (e.g. linux/amd64)"},
			cli.Flag[string]{Name: "predicate-type", Usage: "Exact in-toto predicate type URI to include"},
			cli.Flag[bool]{Name: "statement", Usage: "Include verbatim statement JSON bodies (implies JSON output)"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				platform      string
				predicateType string
				statement     bool
			}{
				platform:      cmd.Flag[string]("platform"),
				predicateType: cmd.Flag[string]("predicate-type"),
				statement:     cmd.Flag[bool]("statement"),
			}

			log := charmLog.Default()
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			imageName := strings.TrimSpace(cmd.Args[0])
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
					if data.Platform != "" {
						output.KeyValue("Platform", data.Platform)
					}

					if len(data.Attestations) == 0 {
						output.Info("No attestations found")
						return nil
					}

					headers := []string{"PREDICATE TYPE", "PLATFORM", "DIGEST", "SIZE"}
					var rows [][]string
					for _, att := range data.Attestations {
						rows = append(rows, []string{att.PredicateType, att.Platform, truncateCell(att.Digest, 19), output.Bytes(att.Size)})
					}
					_, _ = fmt.Fprintln(output.Stdout())
					if tableErr := cmdutil.PrintTable(cmd, headers, rows); tableErr != nil {
						return tableErr
					}

					return nil
				},
			})
		},
	}
	cmdutil.SetResource(ImageRef, command)
	return command
}

func newBuildCmd() *cli.Command {
	command := &cli.Command{
		Name:     "build",
		Synopsis: "Build an image with BuildKit on the server",
		Usage:    "<context-dir|git-url>",
		Help:     "Build a Docker image using BuildKit with streaming progress output.\n\nThe context argument is a build context directory on the Arcane server or a Git URL.",
		Flags: cli.Flags{
			cli.Flag[[]string]{Name: "tag", Short: "t", Usage: "Image tag (repeatable)"},
			cli.Flag[string]{Name: "file", Short: "f", Usage: "Dockerfile path within the build context"},
			cli.Flag[string]{Name: "dockerfile-inline", Usage: "Local Dockerfile whose content is sent as the inline Dockerfile"},
			cli.Flag[[]string]{Name: "build-arg", Usage: "Build argument KEY=VALUE (repeatable)"},
			cli.Flag[string]{Name: "target", Usage: "Target build stage"},
			cli.Flag[[]string]{Name: "platform", Usage: "Target platform (repeatable)"},
			cli.Flag[string]{Name: "network", Usage: "Build network mode"},
			cmdutil.Enum(cli.Flag[string]{Name: "provider", Usage: "Build provider override"}, "local", "depot"),
			cli.Flag[bool]{Name: "no-cache", Usage: "Disable build cache"},
			cli.Flag[bool]{Name: "pull", Usage: "Always pull referenced base images"},
			cli.Flag[bool]{Name: "push", Usage: "Push the image after building"},
			cli.Flag[bool]{Name: "load", Usage: "Load the image into the local Docker daemon"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				dockerfile string
				inlineFile string
				target     string
				network    string
				provider   string
				tags       []string
				args       []string
				platforms  []string
				noCache    bool
				pull       bool
				push       bool
				load       bool
			}{
				tags:       cmd.Flag[[]string]("tag"),
				dockerfile: cmd.Flag[string]("file"),
				inlineFile: cmd.Flag[string]("dockerfile-inline"),
				args:       cmd.Flag[[]string]("build-arg"),
				target:     cmd.Flag[string]("target"),
				platforms:  cmd.Flag[[]string]("platform"),
				network:    cmd.Flag[string]("network"),
				provider:   cmd.Flag[string]("provider"),
				noCache:    cmd.Flag[bool]("no-cache"),
				pull:       cmd.Flag[bool]("pull"),
				push:       cmd.Flag[bool]("push"),
				load:       cmd.Flag[bool]("load"),
			}

			log := charmLog.Default()
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			// Builds can take a long time
			c.SetTimeout(30 * time.Minute)

			requestBody := types.BuildRequest{
				ContextDir: cmd.Args[0], Dockerfile: opts.dockerfile,
				Tags: opts.tags, Target: opts.target,
				Platforms: opts.platforms, Network: opts.network,
				Provider: opts.provider, NoCache: opts.noCache,
				Pull: opts.pull, Push: opts.push, Load: opts.load,
			}
			if opts.inlineFile != "" {
				inlinePath, absErr := filepath.Abs(opts.inlineFile)
				if absErr != nil {
					return fmt.Errorf("failed to read Dockerfile: %w", absErr)
				}
				content, readFileErr := acfs.Host{Special: true}.ReadFile(cmd.Ctx, inlinePath)
				if readFileErr != nil {
					return fmt.Errorf("failed to read Dockerfile: %w", readFileErr)
				}
				requestBody.DockerfileInline = string(content)
			}
			if len(opts.args) > 0 {
				requestBody.BuildArgs = make(map[string]string, len(opts.args))
				for _, arg := range opts.args {
					key, value, valid := strings.Cut(arg, "=")
					if !valid || key == "" {
						return fmt.Errorf("invalid build arg %q; expected KEY=VALUE", arg)
					}
					requestBody.BuildArgs[key] = value
				}
			}
			payload, marshalErr := json.Marshal(requestBody, json.OmitZeroStructFields(true))
			if marshalErr != nil {
				return fmt.Errorf("failed to build image: %w", marshalErr)
			}

			path := clitypes.ImagesBuild(c.EnvID())

			log.Debugf("Building image via: %s", path)

			resp, err := c.Request(cmd.Ctx, http.MethodPost, path, jsontext.Value(payload))
			if err != nil {
				return fmt.Errorf("failed to build image: %w", err)
			}
			defer func() { _ = resp.Body.Close() }()
			if ensureSuccessStatusErr := cmdutil.EnsureSuccessStatus(resp); ensureSuccessStatusErr != nil {
				return fmt.Errorf("failed to build image: %w", ensureSuccessStatusErr)
			}

			return readBuildStream(cmd, resp.Body)
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, command)
	return command
}

func newBuildsCmd() *cli.Command {
	command := &cli.Command{
		Name:     "builds",
		Synopsis: "List image build history",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Usage: "Number of builds to show (server default 20)"},
			cli.Flag[int]{Name: "start", Usage: cmdutil.StartFlagUsage},
			cli.Flag[bool]{Name: "all", Short: "a", Usage: cmdutil.AllFlagUsage},
			cmdutil.Enum(cli.Flag[string]{Name: "status", Usage: "Filter by status"}, "running", "success", "failed"),
			cmdutil.Enum(cli.Flag[string]{Name: "provider", Usage: "Filter by provider"}, "local", "depot"),
		},
		Commands: cli.Commands{
			newBuildsGetCmd(),
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				status   string
				provider string
				limit    int
				start    int
				all      bool
			}{
				limit:    cmd.Flag[int]("limit"),
				start:    cmd.Flag[int]("start"),
				all:      cmd.Flag[bool]("all"),
				status:   cmd.Flag[string]("status"),
				provider: cmd.Flag[string]("provider"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			query := url.Values{}
			if opts.status != "" {
				query.Set("status", opts.status)
			}
			if opts.provider != "" {
				query.Set("provider", opts.provider)
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.ImageBuildRecord]{
				Resource: "builds",
				Endpoint: clitypes.ImageBuilds(c.EnvID()),
				Params:   cmdutil.ListParams{Resource: "builds", Limit: opts.limit, FallbackDefault: 0, Start: opts.start, All: opts.all},
				Query:    query,
				Headers:  []string{"ID", "IMAGE", "STATUS", "STARTED", "DURATION"},
				Row: func(record types.ImageBuildRecord) []string {
					label := truncateCell(record.ContextDir, 40)
					if len(record.Tags) > 0 {
						label = record.Tags[0]
					}
					duration := ""
					if record.DurationMs != nil {
						duration = (time.Duration(*record.DurationMs) * time.Millisecond).Round(time.Second).String()
					}
					return []string{
						record.ID,
						label,
						output.TintStatus(record.Status),
						record.CreatedAt.Format(time.RFC3339),
						duration,
					}
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeMerged, command)
	return command
}

func newBuildsGetCmd() *cli.Command {
	command := &cli.Command{
		Name:     "get",
		Synopsis: "Get an image build history entry",
		Usage:    "<build-id>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			log := charmLog.Default()
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			path := clitypes.ImageBuild(c.EnvID(), cmd.Args[0])

			log.Debugf("Getting image build from: %s", path)

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ImageBuildRecord]{
				Method: http.MethodGet, Path: path, Body: nil, FailureMessage: "failed to get image build",
				Render: func(data types.ImageBuildRecord) error {
					record := data

					output.Header("Build Details")
					output.KeyValue("ID", record.ID)
					output.KeyValue("Status", output.TintStatus(record.Status))
					if record.Provider != "" {
						output.KeyValue("Provider", record.Provider)
					}
					output.KeyValue("Context", record.ContextDir)
					if record.Dockerfile != "" {
						output.KeyValue("Dockerfile", record.Dockerfile)
					}
					if len(record.Tags) > 0 {
						output.KeyValue("Tags", strings.Join(record.Tags, ", "))
					}
					if len(record.Platforms) > 0 {
						output.KeyValue("Platforms", strings.Join(record.Platforms, ", "))
					}
					if kit.FromPtr(record.Username) != "" {
						output.KeyValue("User", *record.Username)
					}
					output.KeyValue("Started", record.CreatedAt.Format(time.RFC3339))
					if record.CompletedAt != nil {
						output.KeyValue("Completed", record.CompletedAt.Format(time.RFC3339))
					}
					duration := ""
					if record.DurationMs != nil {
						duration = (time.Duration(*record.DurationMs) * time.Millisecond).Round(time.Second).String()
					}
					output.KeyValue("Duration", duration)
					if kit.FromPtr(record.Digest) != "" {
						output.KeyValue("Digest", *record.Digest)
					}
					if kit.FromPtr(record.ErrorMessage) != "" {
						output.KeyValue("Error", *record.ErrorMessage)
					}

					if kit.FromPtr(record.Output) != "" {
						output.Header("Output")
						_, _ = fmt.Fprintln(output.Stdout(), *record.Output)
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

func readBuildStream(cmd *cli.Context, reader io.Reader) error {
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
	output.Success("Image built successfully")
	return nil
}
