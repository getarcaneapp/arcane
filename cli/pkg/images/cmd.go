package images

import (
	"cmp"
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
	"github.com/spf13/cobra"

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
	ListCmd:           "arcane-cli images list",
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

func Command() *cobra.Command {
	command := &cobra.Command{
		Annotations: map[string]string{"arcane:scope": cmdutil.ScopeResource},
		Use:         "images",
		Aliases:     []string{"image", "i"},
		Short:       "Manage images",
	}
	updateCommand := updates.Command()
	for _, child := range updateCommand.Commands() {
		if child.Name() == "check-image" {
			cmdutil.SetResource(ImageRef, child)
		}
	}
	updateCommand.AddCommand(newUpdatesNotesCmd())
	command.AddCommand(
		newListCmd(), newGetCmd(), newRemoveCmd(), newPullCmd(), newPruneCmd(),
		newCountsCmd(), newUploadCmd(), newSearchCmd(), newHistoryCmd(), newTagCmd(),
		newUntagCmd(), newExportCmd(), newAttestationsCmd(), newBuildCmd(), newBuildsCmd(),
		newPatchCmd(), newPatchesCmd(), updateCommand,
	)
	return command
}

func newListCmd() *cobra.Command {
	var opts struct {
		sort          string
		order         string
		search        string
		updatesFilter string
		hardened      string
		label         string
		limit         int
		start         int
		inUseOnly     bool
		unusedOnly    bool
		internal      bool
		all           bool
	}
	command := &cobra.Command{
		Annotations:  map[string]string{"arcane:scope": cmdutil.ScopeMerged},
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List images",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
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
			if opts.internal {
				query.Set("includeInternal", "true")
			}
			if opts.updatesFilter != "" {
				query.Set("updates", opts.updatesFilter)
			}
			if opts.hardened != "" {
				query.Set("hardened", opts.hardened)
			}
			if opts.label != "" {
				query.Set("label", opts.label)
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
				Headers: []string{"ID", "REPOSITORY:TAG", "SIZE", "IN USE", "UPDATE"},
				Row: func(img types.ImageSummary) []string {
					tag := "<none>"
					if len(img.RepoTags) > 0 {
						tag = img.RepoTags[0]
					}
					update := kit.Ternary(kit.FromPtr(img.UpdateInfo).HasUpdate, "Yes", "No")
					if img.UpdateInfo == nil {
						update = ""
					}
					id := strings.TrimPrefix(img.ID, "sha256:")
					return []string{id[:min(len(id), 12)], tag, output.Bytes(img.Size), kit.Ternary(img.InUse, "Yes", "No"), update}
				},
			})
		},
	}
	command.Flags().IntVarP(&opts.limit, "limit", "n", 0, "Number of images to show (server default 20)")
	command.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	command.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	cmdutil.EnumVarP(command, command.Flags(), &opts.updatesFilter, "updates", "", "", "Filter by update status", "has_update", "up_to_date", "error", "unknown")
	command.Flags().StringVar(&opts.sort, "sort", "", "Field to sort by (repo, tag, size, created, inUse, vulnerabilities)")
	cmdutil.EnumVarP(command, command.Flags(), &opts.hardened, "hardened", "", "", "Only show Docker Hardened Images (false: only others), or those with this support status",
		"true", "false", "supported", "ending_soon", "end_of_life", "unknown")
	command.Flags().StringVar(&opts.label, "label", "", "Only show images with this label (key or key=value)")
	cmdutil.EnumVarP(command, command.Flags(), &opts.order, "order", "", "", "Sort order", "asc", "desc")
	command.Flags().StringVar(&opts.search, "search", "", "Only show images whose name, tag or ID contains this text")
	command.Flags().BoolVar(&opts.inUseOnly, "inuse", false, "Only show images currently in use")
	command.Flags().BoolVar(&opts.unusedOnly, "unused", false, "Only show images not in use")
	command.Flags().BoolVar(&opts.internal, "include-internal", false, "Include Arcane-internal images")
	command.PreRunE = func(cmd *cobra.Command, _ []string) error { return cmdutil.ExclusiveFlags(cmd, "inuse", "unused") }
	return command
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "get <image-id|name>",
		Short:        "Get image details by ID or name",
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
					output.KeyValue("Created", data.Created)
					output.KeyValue("Author", data.Author)

					output.KeyValue("Working Dir", data.Config.WorkingDir)
					update := kit.FromPtr(data.UpdateInfo)
					if update.HasUpdate {
						output.KeyValue("Update Available", cmp.Or(update.LatestVersion, update.LatestDigest[:min(len(update.LatestDigest), 19)]))
					}
					hardened := kit.FromPtr(data.Hardened)
					output.KeyValue("Hardened Image", hardened.Name)
					output.KeyValue("Support", strings.ReplaceAll(string(hardened.SupportStatus), "_", " "))
					output.KeyValue("End of Life", hardened.EndOfLifeDate)

					if len(data.Config.Cmd) > 0 {
						output.KeyValue("Cmd", strings.Join(data.Config.Cmd, " "))
					}

					if len(data.Config.Env) > 0 {
						output.Header("Environment Variables")
						for _, env := range data.Config.Env {
							if printErr := output.PrintText("  " + env + "\n"); printErr != nil {
								return printErr
							}
						}
					}

					if len(data.Config.ExposedPorts) > 0 {
						output.Header("Exposed Ports")
						for _, p := range slices.Sorted(maps.Keys(data.Config.ExposedPorts)) {
							if printErr := output.PrintText("  " + p + "\n"); printErr != nil {
								return printErr
							}
						}
					}

					return nil
				},
			})
		},
	}
}

func newRemoveCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	command := &cobra.Command{
		Use:          "remove <image-id|name>",
		Aliases:      []string{"rm", "delete"},
		Short:        "Remove an image",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			log := charmLog.Default()
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ImageRef.Resolve(cmd.Context(), c, args[0], false)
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

			confirmed, confirmErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: fmt.Sprintf("Are you sure you want to remove image %s?", args[0]), Force: opts.force})
			if confirmErr != nil || !confirmed {
				return confirmErr
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method: http.MethodDelete, Path: path, FailureMessage: "failed to remove image",
				Render: func(types.MessageResponse) error {
					output.Success("Image %s removed", args[0])
					return nil
				},
			})
		},
	}
	command.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt and remove the image even if it has other tags or a stopped container uses it")
	return command
}

func newPullCmd() *cobra.Command {
	return &cobra.Command{
		Annotations:  map[string]string{"arcane:scope": cmdutil.ScopeDestination},
		Use:          "pull <image>",
		Short:        "Pull an image from a registry",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			log := charmLog.Default()
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			// Pulling large images can take a long time
			c.SetTimeout(30 * time.Minute)

			imageName := args[0]
			path := clitypes.ImagesPull(c.EnvID())

			log.Debugf("Pulling image from: %s", path)

			requestBody := types.ImagePullOptions{ImageName: imageName}

			resp, err := c.Request(cmd.Context(), http.MethodPost, path, requestBody)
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
}

func newPruneCmd() *cobra.Command {
	var opts struct {
		until    string
		dangling bool
	}
	command := &cobra.Command{
		Annotations: map[string]string{"arcane:scope": cmdutil.ScopeMergedAction},
		Use:         "prune",
		Short:       "Remove unused images",
		Example: `  arcane-cli images prune
  arcane-cli images prune --until 168h`,
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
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
			label := "Remove every image that no container uses?"
			switch {
			case opts.until != "":
				requestBody = map[string]any{
					"mode":  types.PruneImageModeOlderThan,
					"until": opts.until,
				}
				label = fmt.Sprintf("Remove unused images created before %s?", opts.until)
				if _, durationErr := time.ParseDuration(opts.until); durationErr == nil {
					label = fmt.Sprintf("Remove unused images that are older than %s?", opts.until)
				}
			case opts.dangling:
				label = "Remove images that have no tag and that no container uses?"
			}

			confirmed, confirmErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: label})
			if confirmErr != nil || !confirmed {
				return confirmErr
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ImagePruneReport]{
				Method: http.MethodPost, Path: path, Body: requestBody, FailureMessage: "failed to prune images",
				Render: func(data types.ImagePruneReport) error {
					output.Success("%s pruned, %s reclaimed", output.Count(len(data.ImagesDeleted), "images"), output.Bytes(data.SpaceReclaimed))

					return nil
				},
			})
		},
	}
	command.Flags().BoolVar(&opts.dangling, "dangling", false, "Only remove images without a tag")
	command.Flags().StringVar(&opts.until, "until", "", "Only remove unused images created before this age or date, such as 168h or 2026-01-31")
	command.PreRunE = func(cmd *cobra.Command, _ []string) error { return cmdutil.ExclusiveFlags(cmd, "dangling", "until") }
	return command
}

func newCountsCmd() *cobra.Command {
	return &cobra.Command{
		Annotations:  map[string]string{"arcane:scope": cmdutil.ScopeMerged},
		Use:          "counts",
		Short:        "Show how many images are used and how much space they take",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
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
					if data.HardenedEndingSoon+data.HardenedEndOfLife > 0 {
						output.KeyValue("Support Ending Soon", data.HardenedEndingSoon)
						output.KeyValue("Past End of Life", data.HardenedEndOfLife)
					}

					return nil
				},
			})
		},
	}
}

func newUploadCmd() *cobra.Command {
	return &cobra.Command{
		Annotations:  map[string]string{"arcane:scope": cmdutil.ScopeDestination},
		Use:          "upload <file>",
		Short:        "Upload a Docker image from a tar archive",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			// Uploading large images can take a long time
			c.SetTimeout(30 * time.Minute)

			filePath := args[0]
			output.Info("Uploading image: %s", filePath)

			jsonOutput := cmdutil.JSONOutputEnabled(cmd)
			sessionID, err := cmdutil.UploadFileInChunks(cmd.Context(), c, cmdutil.UploadOptions{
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
					output.Success("Image loaded from %s", filePath)
					return nil
				},
			})
			if uploadErr != nil {
				cmdutil.AbortUploadSession(cmd.Context(), c, types.UploadKindImage, sessionID)
			}
			return uploadErr
		},
	}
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
		searchPath := fmt.Sprintf("%s?search=%s&limit=%d&includeInternal=true", clitypes.Images(c.EnvID()), url.QueryEscape(term), cmdutil.ShowAllLimit)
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
	return idLower == identifierLower || (len(identifierLower) >= 4 && (strings.HasPrefix(idLower, identifierLower) || strings.HasPrefix(idLower, "sha256:"+identifierLower))) ||
		(!hasSeparator && strings.Contains(strings.ToLower(item.Repo), identifierLower)) ||
		slices.ContainsFunc(item.RepoTags, refMatches) ||
		(item.Repo != "" && item.Tag != "" && refMatches(item.Repo+":"+item.Tag)) ||
		slices.ContainsFunc(item.RepoDigests, func(digest string) bool { return strings.Contains(strings.ToLower(digest), identifierLower) })
}

func readPullStream(cmd *cobra.Command, reader io.Reader) error {
	jsonMode := cmdutil.JSONOutputEnabled(cmd)
	frames := make([]jsontext.Value, 0)
	decoder := jsontext.NewDecoder(reader)
	loading := output.StartTracker(cmd.Context(), cmd.ErrOrStderr(), !jsonMode)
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
		if (!output.IsTerminal(cmd.ErrOrStderr()) || !output.IsTerminal(cmd.OutOrStdout()) || event.ID == "") && event.Status != "Downloading" && event.Status != "Extracting" {
			resume := output.SuspendProgress()
			if event.ID != "" {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "  %s: %s\n", event.ID, event.Status)
			} else {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "  %s\n", event.Status)
			}
			resume()
		}
	}
	loading.Stop()
	if jsonMode {
		return cmdutil.PrintJSON(frames)
	}
	output.Success("Image pulled")
	return nil
}
