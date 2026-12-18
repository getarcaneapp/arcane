package images

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	charmLog "charm.land/log/v2"
	"github.com/ofkm/cli"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/cli/v3/pkg/images/updates"
	"getarcane.dev/types/v3"
)

var ImageRef = cmdutil.ResourceRef[types.ImageDetailSummary, types.ImageSummary]{
	EnvironmentScoped: true,
	Singular:          "image",
	Plural:            "images",
	IDHint:            "the image ID",
	ListCmd:           "arcane images list",
	GetPath:           clitypes.Image,
	ListPath:          clitypes.Images,
	SearchCandidates:  searchImageCandidates,
	Matches:           imageMatches,
	Label: func(match types.ImageSummary) string {
		label := match.ID
		switch {
		case len(match.RepoTags) > 0:
			label = match.RepoTags[0]
		case match.Repo != "" && match.Tag != "":
			label = match.Repo + ":" + match.Tag
		}
		return fmt.Sprintf("%s (%s)", label, match.ID)
	},
	Promote: func(match types.ImageSummary) *types.ImageDetailSummary {
		return &types.ImageDetailSummary{
			ID:               match.ID,
			RepoTags:         match.RepoTags,
			RepoDigests:      match.RepoDigests,
			PinnedReferences: match.PinnedReferences,
			Size:             match.Size,
		}
	},
	IDOf:         func(match types.ImageSummary) string { return match.ID },
	IdentifierOf: func(details types.ImageDetailSummary) string { return details.ID },
	Validate: func(details types.ImageDetailSummary, identifier string) error {
		if details.ID == "" {
			return fmt.Errorf("image lookup for %q returned empty ID", identifier)
		}
		return nil
	},
}

// Command builds the images group; extra adds commands whose packages import this one.
func Command(extra ...cli.CommandDef) *cli.Command {
	updateCommand := updates.Command()
	for _, child := range updateCommand.Commands {
		if sub, ok := child.(*cli.Command); ok && sub.Name == "check-image" {
			cmdutil.SetResource(ImageRef, sub)
		}
	}
	command := &cli.Command{
		Name:     "images",
		Aliases:  []string{"image", "i"},
		Synopsis: "Manage images",
		Commands: slices.Concat(cli.Commands{
			newListCmd(),
			newGetCmd(),
			newRemoveCmd(),
			newPullCmd(),
			newPruneCmd(),
			newCountsCmd(),
			newUploadCmd(),
			newSearchCmd(),
			newHistoryCmd(),
			newTagCmd(),
			newExportCmd(),
			newAttestationsCmd(),
			newBuildCmd(),
			newBuildsCmd(),
			updateCommand,
		}, extra),
	}
	cmdutil.SetScope(cmdutil.ScopeResource, command)
	return command
}

func newListCmd() *cli.Command {
	command := &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List images",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Usage: "Number of images to show (server default 20)"},
			cli.Flag[int]{Name: "start", Usage: cmdutil.StartFlagUsage},
			cli.Flag[bool]{Name: "all", Short: "a", Usage: cmdutil.AllFlagUsage},
			cmdutil.Enum(cli.Flag[string]{Name: "updates", Usage: "Filter by update status"}, "has_update", "up_to_date", "error", "unknown"),
			cli.Flag[string]{Name: "sort", Usage: "Field to sort by"},
			cmdutil.Enum(cli.Flag[string]{Name: "order", Usage: "Sort order"}, "asc", "desc"),
			cli.Flag[string]{Name: "search", Usage: "Search query"},
			cli.Flag[bool]{Name: "inuse", Usage: "Only show images currently in use"},
			cli.Flag[bool]{Name: "unused", Usage: "Only show images not in use"},
		},
		Before: func(cmd *cli.Context) error {
			if err := cmdutil.NoArgs(cmd); err != nil {
				return err
			}
			return cmdutil.ExclusiveFlags(cmd, "inuse", "unused")
		},
		Run: func(cmd *cli.Context) error {
			opts := struct {
				sort          string
				order         string
				search        string
				updatesFilter string
				limit         int
				start         int
				inUseOnly     bool
				unusedOnly    bool
				all           bool
			}{
				limit:         cmd.Flag[int]("limit"),
				start:         cmd.Flag[int]("start"),
				all:           cmd.Flag[bool]("all"),
				updatesFilter: cmd.Flag[string]("updates"),
				sort:          cmd.Flag[string]("sort"),
				order:         cmd.Flag[string]("order"),
				search:        cmd.Flag[string]("search"),
				inUseOnly:     cmd.Flag[bool]("inuse"),
				unusedOnly:    cmd.Flag[bool]("unused"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			query := url.Values{}
			if opts.sort != "" {
				query.Set("sort", opts.sort)
			}
			if opts.order != "" {
				query.Set("order", opts.order)
			}
			if opts.search != "" {
				query.Set("search", opts.search)
			}
			if opts.inUseOnly {
				query.Set("inUse", "true")
			}
			if opts.unusedOnly {
				query.Set("inUse", "false")
			}
			if opts.updatesFilter != "" {
				query.Set("updates", opts.updatesFilter)
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.ImageSummary]{
				Resource: "images",
				Endpoint: clitypes.Images(c.EnvID()),
				Params: cmdutil.ListParams{
					Resource:        "images",
					Limit:           opts.limit,
					FallbackDefault: 0,
					Start:           opts.start,
					All:             opts.all,
				},
				Query:   query,
				Headers: []string{"ID", "REPOSITORY:TAG", "SIZE", "IN USE"},
				Row: func(img types.ImageSummary) []string {
					tag := "<none>"
					if len(img.RepoTags) > 0 {
						tag = img.RepoTags[0]
					}
					return []string{img.ID, tag, output.Bytes(img.Size), kit.Ternary(img.InUse, "Yes", "No")}
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeMerged, command)
	return command
}

func newGetCmd() *cli.Command {
	return &cli.Command{
		Name:     "get",
		Synopsis: "Get image details by ID or name",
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
			path := clitypes.Image(c.EnvID(), resolved.ID)

			log.Debugf("Getting image details from: %s", path)

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ImageDetailSummary]{
				Method: http.MethodGet, Path: path, Body: nil, FailureMessage: "failed to get image",
				Render: func(data types.ImageDetailSummary) error {
					output.Header("Image Details")
					output.KeyValue("ID", data.ID)
					if len(data.RepoTags) > 0 {
						output.KeyValue("Tags", strings.Join(data.RepoTags, ", "))
					}
					output.KeyValue("Size", output.Bytes(data.Size))
					output.KeyValue("Architecture", data.Architecture)
					output.KeyValue("OS", data.Os)
					if data.Created != "" {
						output.KeyValue("Created", data.Created)
					}
					if data.Author != "" {
						output.KeyValue("Author", data.Author)
					}

					if data.Config.WorkingDir != "" {
						output.KeyValue("Working Dir", data.Config.WorkingDir)
					}

					if len(data.Config.Cmd) > 0 {
						output.KeyValue("Cmd", strings.Join(data.Config.Cmd, " "))
					}

					if len(data.Config.Env) > 0 {
						output.Header("Environment Variables")
						for _, env := range data.Config.Env {
							_, _ = fmt.Fprintln(output.Stdout(), env)
						}
					}

					if len(data.Config.ExposedPorts) > 0 {
						output.Header("Exposed Ports")
						for _, p := range slices.Sorted(maps.Keys(data.Config.ExposedPorts)) {
							_, _ = fmt.Fprintln(output.Stdout(), p)
						}
					}

					return nil
				},
			})
		},
	}
}

func newRemoveCmd() *cli.Command {
	command := &cli.Command{
		Name:     "remove",
		Aliases:  []string{"rm", "delete"},
		Synopsis: "Remove an image",
		Usage:    "<image-id|name>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Force removal of image"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				force bool
			}{
				force: cmd.Flag[bool]("force"),
			}

			log := charmLog.Default()
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ImageRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}
			path := clitypes.Image(c.EnvID(), resolved.ID)

			if opts.force {
				u, parseErr := url.Parse(path)
				if parseErr != nil {
					return fmt.Errorf("failed to parse path: %w", parseErr)
				}
				q := u.Query()
				q.Set("force", "true")
				u.RawQuery = q.Encode()
				path = u.String()
			}

			log.Debugf("Removing image from: %s", path)

			confirmed, confirmErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: fmt.Sprintf("Are you sure you want to remove image %s?", cmd.Args[0]), Force: opts.force})
			if confirmErr != nil || !confirmed {
				return confirmErr
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method: http.MethodDelete, Path: path, FailureMessage: "failed to remove image",
				Render: func(data types.MessageResponse) error {
					output.Success("%s", data.Message)
					return nil
				},
			})
		},
	}
	return command
}

func newPullCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "pull",
		Synopsis: "Pull an image from a registry",
		Usage:    "<image>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			log := charmLog.Default()
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			// Pulling large images can take a long time
			c.SetTimeout(30 * time.Minute)

			imageName := cmd.Args[0]
			path := clitypes.ImagesPull(c.EnvID())

			log.Debugf("Pulling image from: %s", path)

			requestBody := types.ImagePullOptions{ImageName: imageName}

			resp, err := c.Request(cmd.Ctx, http.MethodPost, path, requestBody)
			if err != nil {
				return fmt.Errorf("failed to pull image: %w", err)
			}
			defer func() { _ = resp.Body.Close() }()
			if statusErr := cmdutil.EnsureSuccessStatus(resp); statusErr != nil {
				return fmt.Errorf("failed to pull image: %w", statusErr)
			}

			if !cmdutil.JSONOutputEnabled(cmd) {
				output.Info("Pulling image: %s", imageName)
			}
			return readPullStream(cmd, resp.Body)
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func newPruneCmd() *cli.Command {
	command := &cli.Command{
		Name:     "prune",
		Synopsis: "Remove unused images",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "dangling", Usage: "Only remove dangling images"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				dangling bool
			}{
				dangling: cmd.Flag[bool]("dangling"),
			}

			log := charmLog.Default()
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			path := clitypes.ImagesPrune(c.EnvID())

			log.Debugf("Pruning images from: %s", path)

			requestBody := map[string]any{
				"dangling": opts.dangling,
			}

			confirmed, confirmErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: "Are you sure you want to remove unused images?"})
			if confirmErr != nil || !confirmed {
				return confirmErr
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ImagePruneReport]{
				Method: http.MethodPost, Path: path, Body: requestBody, FailureMessage: "failed to prune images",
				Render: func(data types.ImagePruneReport) error {
					output.Success("Pruned %d images, reclaimed %s", len(data.ImagesDeleted), output.Bytes(data.SpaceReclaimed))

					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeMergedAction, command)
	return command
}

func newCountsCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "counts",
		Synopsis: "Get image usage counts",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			log := charmLog.Default()
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			path := clitypes.ImagesCounts(c.EnvID())

			log.Debugf("Getting image counts from: %s", path)

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ImageUsageCounts]{
				Method: http.MethodGet, Path: path, Body: nil, FailureMessage: "failed to get image counts",
				Render: func(data types.ImageUsageCounts) error {
					output.Header("Image Usage Counts")
					output.KeyValue("In Use", data.Inuse)
					output.KeyValue("Unused", data.Unused)
					output.KeyValue("Total", data.Total)
					output.KeyValue("Total Size", output.Bytes(data.TotalSize))

					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeMerged, cmd)
	return cmd
}

func newUploadCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "upload",
		Synopsis: "Upload a Docker image from a tar archive",
		Usage:    "<file>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			// Uploading large images can take a long time
			c.SetTimeout(30 * time.Minute)

			filePath := cmd.Args[0]
			output.Info("Uploading image: %s", filePath)

			jsonOutput := cmdutil.JSONOutputEnabled(cmd)
			sessionID, err := cmdutil.UploadFileInChunks(cmd.Ctx, c, cmdutil.UploadOptions{
				Kind:         types.UploadKindImage,
				FilePath:     filePath,
				ShowProgress: !jsonOutput,
			})
			if err != nil {
				return err
			}

			uploadErr := cmdutil.Run(cmd, c, cmdutil.Spec[types.ImageLoadResult]{
				Method: http.MethodPost, Path: clitypes.ImagesUpload(c.EnvID()),
				Body: types.UploadConsumeRequest{UploadID: sessionID}, FailureMessage: "failed to upload image",
				Render: func(types.ImageLoadResult) error {
					output.Success("Image uploaded successfully")
					return nil
				},
			})
			if uploadErr != nil {
				cmdutil.AbortUploadSession(cmd.Ctx, c, types.UploadKindImage, sessionID)
			}
			return uploadErr
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func searchImageCandidates(ctx context.Context, c *client.Client, identifier string) ([]types.ImageSummary, error) {
	terms := []string{identifier}
	separator := kit.Ternary(strings.Contains(identifier, "@"), "@", ":")
	if separator == "@" || !strings.HasPrefix(strings.ToLower(identifier), "sha256:") {
		if repository, _, ok := strings.Cut(identifier, separator); ok && repository != "" {
			terms = append(terms, repository)
		}
	}
	for _, term := range kit.Unique(kit.TrimNonEmpty(terms)) {
		searchPath := fmt.Sprintf("%s?search=%s&limit=%d", clitypes.Images(c.EnvID()), url.QueryEscape(term), cmdutil.ShowAllLimit)
		result, err := c.GetJSON[[]types.ImageSummary](ctx, searchPath)
		if err != nil {
			return nil, fmt.Errorf("failed to search images: %w", err)
		}

		identifierLower := strings.ToLower(identifier)
		matches := make([]types.ImageSummary, 0)
		for _, item := range result.Data {
			if imageMatches(item, identifierLower, identifier) {
				matches = append(matches, item)
			}
		}
		if len(matches) > 0 {
			return matches, nil
		}
	}

	return nil, nil
}

func imageMatches(item types.ImageSummary, identifierLower, original string) bool {
	hasSeparator := strings.Contains(original, ":") || strings.Contains(original, "@")
	idLower := strings.ToLower(item.ID)
	// Qualified refs match exactly or by registry/namespace suffix, so repo:1 never matches repo:10.
	refMatches := func(ref string) bool {
		refLower := strings.ToLower(ref)
		return refLower == identifierLower || (hasSeparator && strings.HasSuffix(refLower, "/"+identifierLower)) ||
			(!hasSeparator && strings.Contains(refLower, identifierLower))
	}
	return idLower == identifierLower || (len(identifierLower) >= 4 && strings.HasPrefix(idLower, identifierLower)) ||
		(!hasSeparator && strings.Contains(strings.ToLower(item.Repo), identifierLower)) ||
		slices.ContainsFunc(item.RepoTags, refMatches) ||
		(item.Repo != "" && item.Tag != "" && refMatches(item.Repo+":"+item.Tag)) ||
		slices.ContainsFunc(item.RepoDigests, func(digest string) bool { return strings.Contains(strings.ToLower(digest), identifierLower) })
}

func readPullStream(cmd *cli.Context, reader io.Reader) error {
	jsonMode := cmdutil.JSONOutputEnabled(cmd)
	frames := make([]jsontext.Value, 0)
	decoder := jsontext.NewDecoder(reader)
	loading := output.StartTracker(cmd.Ctx, output.Stderr(), !jsonMode)
	defer loading.Stop()
	for {
		frame, readErr := decoder.ReadValue()
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return fmt.Errorf("failed to decode stream: %w", readErr)
		}
		var event struct {
			Type           string `json:"type"`
			Status         string `json:"status"`
			Error          string `json:"error"`
			ID             string `json:"id"`
			Log            string `json:"log"`
			Done           bool   `json:"done"`
			ProgressDetail struct {
				Current int64 `json:"current"`
				Total   int64 `json:"total"`
			} `json:"progressDetail"`
		}
		if decodeErr := json.Unmarshal(frame, &event); decodeErr != nil {
			return fmt.Errorf("failed to decode stream: %w", decodeErr)
		}
		if jsonMode {
			frames = append(frames, frame.Clone())
		}
		if event.Error != "" {
			pullErr := fmt.Errorf("pull error: %s", event.Error)
			loading.Finish(event.ID, pullErr)
			return pullErr
		}
		if event.Done {
			break
		}
		// Servers render Docker progress as "<layer>: <status>" log lines.
		if id, status, ok := strings.Cut(event.Log, ": "); ok && len(id) == 12 && strings.Trim(id, "0123456789abcdef") == "" {
			event.ID, event.Status = id, status
		} else if event.Log != "" {
			event.Status = event.Log
		}
		if jsonMode || event.Status == "" {
			continue
		}
		if event.ID != "" {
			loading.SetProgress(event.ID, event.Status+" "+event.ID, event.ProgressDetail.Current, event.ProgressDetail.Total, true)
			if slices.Contains([]string{"Download complete", "Pull complete", "Already exists"}, event.Status) {
				loading.Finish(event.ID, nil)
			}
		}
		if (!output.IsTerminal(output.Stderr()) || !output.IsTerminal(output.Stdout()) || event.ID == "") && event.Status != "Downloading" && event.Status != "Extracting" {
			resume := output.SuspendProgress()
			if event.ID != "" {
				_, _ = fmt.Fprintf(output.Stdout(), "  %s: %s\n", event.ID, event.Status)
			} else {
				_, _ = fmt.Fprintf(output.Stdout(), "  %s\n", event.Status)
			}
			resume()
		}
	}
	loading.Stop()
	if jsonMode {
		return cmdutil.PrintJSON(frames)
	}
	output.Success("Image pulled successfully")
	return nil
}
