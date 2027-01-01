package image

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/containerd/errdefs"
	"github.com/danielgtaylor/huma/v2"

	kit "kit.getarcane.app"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	buildInternal "getarcane.dev/arcane/v3/internal/build"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	imageupdateInternal "getarcane.dev/arcane/v3/internal/imageupdate"
	"getarcane.dev/arcane/v3/internal/middleware"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	uploadInternal "getarcane.dev/arcane/v3/internal/upload"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
)

type (
	ImageHandler struct {
		dockerService      *dockerInternal.DockerClientService
		imageService       *ImageService
		imageUpdateService *imageupdateInternal.ImageUpdateService
		settingsService    *settingsInternal.SettingsService
		buildService       *buildInternal.BuildService
		activityService    *activityInternal.ActivityService
		uploadService      *uploadInternal.UploadService
		appCtx             context.Context
	}

	imageStreamOperationConfig struct {
		Metadata       database.JSON
		Action         func(ctx context.Context, writer io.Writer) error
		ActivityType   types.ActivityType
		ResourceName   string
		Step           string
		StartMessage   string
		FailureMessage string
		SuccessMessage string
	}

	ListImagesOutput struct {
		Body types.ImageListResponse
	}

	ListImagesInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		Search        string `query:"search" doc:"Search query"`
		Sort          string `query:"sort" doc:"Column to sort by"`
		Order         string `query:"order" default:"asc" doc:"Sort direction (asc or desc)"`
		InUse         string `query:"inUse" doc:"Filter by in-use status (true/false)"`
		Updates       string `query:"updates" doc:"Filter by update availability (true/false)"`
		Hardened      string `query:"hardened" doc:"Filter by Docker Hardened Image status (true/false or a support status)"`
		Label         string `query:"label" doc:"Filter by label key or key=value"`
		Start         int    `query:"start" default:"0" doc:"Start index for pagination"`
		Limit         int    `query:"limit" default:"20" doc:"Number of items per page"`

		IncludeInternal bool `query:"includeInternal" default:"false" doc:"Include internal images"`
	}

	GetImageInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ImageID       string `path:"imageId" doc:"Image ID"`
	}

	TagImageInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ImageName     string `path:"name" doc:"Image ID or image reference"`
		Body          types.ImageTagRequest
	}

	UntagImageInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ImageID       string `path:"name" doc:"Full image ID"`
		Reference     string `query:"reference" required:"true" doc:"Tag to remove, exactly as listed in the image's repoTags"`
	}

	GetImageHistoryInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ImageName     string `path:"name" doc:"Image ID or image reference"`
	}

	SearchImagesInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		Term          string `query:"term" doc:"Search term"`
	}

	ExportImageInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ImageName     string `path:"name" doc:"Image ID or image reference"`
	}

	RemoveImageInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ImageID       string `path:"imageId" doc:"Image ID"`
		Force         bool   `query:"force" doc:"Force removal"`
	}

	PullImageInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		Body          types.ImagePullOptions
	}

	BuildImageInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		Body          types.BuildRequest
	}

	ListImageBuildsInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		Search        string `query:"search" doc:"Search query"`
		Sort          string `query:"sort" doc:"Column to sort by"`
		Order         string `query:"order" default:"desc" doc:"Sort direction (asc or desc)"`
		Status        string `query:"status" doc:"Filter by status"`
		Provider      string `query:"provider" doc:"Filter by provider"`
		Start         int    `query:"start" default:"0" doc:"Start index for pagination"`
		Limit         int    `query:"limit" default:"20" doc:"Number of items per page"`
		IncludeTotal  bool   `query:"includeTotal" doc:"Return exact totalItems and totalPages; otherwise they are -1 and hasNextPage reports whether more rows exist"`
	}

	GetImageBuildInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		BuildID       string `path:"buildId" doc:"Build ID"`
	}

	PruneImagesInput struct {
		Body *struct {
			Mode     *string             `json:"mode,omitempty"`
			Until    *string             `json:"until,omitempty"`
			Dangling *bool               `json:"dangling,omitempty"`
			Filters  map[string][]string `json:"filters,omitempty"`
		}
		EnvironmentID string `path:"id" doc:"Environment ID"`
		Dangling      bool   `query:"dangling" doc:"Only remove dangling images"`
	}

	UploadImageInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		Body          types.UploadConsumeRequest
	}
)

func (h *ImageHandler) ListImages(ctx context.Context, input *ListImagesInput) (*ListImagesOutput, error) {
	params := handlerutil.PaginationParams(input.Start, cmp.Or(input.Limit, 20), input.Sort, input.Order, input.Search)
	if input.InUse != "" {
		params.Filters["inUse"] = input.InUse
	}
	if input.Updates != "" {
		params.Filters["updates"] = input.Updates
	}
	if input.Hardened != "" {
		params.Filters["hardened"] = input.Hardened
	}
	if input.Label != "" {
		params.Filters["label"] = input.Label
	}

	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := h.imageService.AggregateImages(ctx, params)
		if err != nil {
			return nil, huma.Error500InternalServerError("Failed to list images: " + err.Error())
		}
		return &ListImagesOutput{Body: body}, nil
	}

	images, paginationResp, err := h.imageService.ListImagesPaginated(ctx, params, input.IncludeInternal)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to list images: " + err.Error())
	}

	return &ListImagesOutput{
		Body: types.ImageListResponse{
			Success:            true,
			Data:               images,
			Pagination:         handlerutil.PaginationResponse(paginationResp),
			MaxImageUploadSize: h.settingsService.GetIntSetting(ctx, "maxImageUploadSize"),
		},
	}, nil
}

func (h *ImageHandler) GetImage(ctx context.Context, input *GetImageInput) (*handlerutil.Out[types.ImageDetailSummary], error) {
	if err := h.imageService.CheckImageAccess(ctx, input.EnvironmentID, authz.PermImagesRead, input.ImageID); err != nil {
		return nil, err
	}
	out, err := h.imageService.GetImageDetail(ctx, input.ImageID)
	if err != nil {
		if errdefs.IsNotFound(err) {
			return nil, huma.Error404NotFound("Image not found: " + err.Error())
		}
		return nil, huma.Error500InternalServerError("Failed to get image: " + err.Error())
	}

	return &handlerutil.Out[types.ImageDetailSummary]{
		Body: types.ApiResponse[types.ImageDetailSummary]{
			Success: true,
			Data:    *out,
		},
	}, nil
}

func (h *ImageHandler) TagImage(ctx context.Context, input *TagImageInput) (*handlerutil.Out[types.MessageResponse], error) {
	imageName, err := validateImageName(input.ImageName)
	if err != nil {
		return nil, err
	}
	if accessErr := h.imageService.CheckImageAccess(ctx, input.EnvironmentID, authz.PermImagesTag, imageName); accessErr != nil {
		return nil, accessErr
	}
	if strings.TrimSpace(input.Body.Repository) == "" {
		return nil, huma.Error400BadRequest("repository is required")
	}
	target := strings.TrimSuffix(strings.TrimSpace(input.Body.Repository)+":"+strings.TrimSpace(input.Body.Tag), ":")
	if exists, _, existsErr := h.imageService.InspectLocalImage(ctx, target); existsErr != nil || exists {
		if accessErr := h.imageService.CheckImageAccess(ctx, input.EnvironmentID, authz.PermImagesTag, target); accessErr != nil {
			return nil, accessErr
		}
	}

	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	if tagImageErr := h.imageService.TagImage(ctx, imageName, input.Body, *user); tagImageErr != nil {
		return nil, huma.NewError(common.ToAPIError(common.ClassifyDockerError(tagImageErr)).HTTPStatus(), fmt.Sprintf("failed to tag image: %v", tagImageErr))
	}

	return handlerutil.MessageOutput("Image tagged successfully", ""), nil
}

func (h *ImageHandler) UntagImage(ctx context.Context, input *UntagImageInput) (*handlerutil.Out[types.MessageResponse], error) {
	if err := h.imageService.CheckImageAccess(ctx, input.EnvironmentID, authz.PermImagesTag, input.ImageID); err != nil {
		return nil, err
	}
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	if untagErr := h.imageService.UntagImage(ctx, input.ImageID, input.Reference, *user); untagErr != nil {
		return nil, huma.NewError(common.ToAPIError(common.ClassifyDockerError(untagErr)).HTTPStatus(), untagErr.Error())
	}

	return handlerutil.MessageOutput("Image tag removed successfully", ""), nil
}

func (h *ImageHandler) GetImageHistory(ctx context.Context, input *GetImageHistoryInput) (*handlerutil.Out[[]types.ImageHistoryItem], error) {
	imageName, err := validateImageName(input.ImageName)
	if err != nil {
		return nil, err
	}
	if accessErr := h.imageService.CheckImageAccess(ctx, input.EnvironmentID, authz.PermImagesRead, imageName); accessErr != nil {
		return nil, accessErr
	}

	history, err := h.imageService.GetImageHistory(ctx, imageName)
	if err != nil {
		return nil, huma.NewError(common.ToAPIError(common.ClassifyDockerError(err)).HTTPStatus(), fmt.Sprintf("failed to get image history: %v", err))
	}

	return &handlerutil.Out[[]types.ImageHistoryItem]{
		Body: types.ApiResponse[[]types.ImageHistoryItem]{
			Success: true,
			Data:    history,
		},
	}, nil
}

func (h *ImageHandler) SearchImages(ctx context.Context, input *SearchImagesInput) (*handlerutil.Out[[]types.ImageSearchResult], error) {
	results, err := h.imageService.SearchImages(ctx, input.Term)
	if err != nil {
		if strings.Contains(err.Error(), "term is required") {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return nil, huma.Error500InternalServerError(fmt.Sprintf("failed to search images: %v", err))
	}

	return &handlerutil.Out[[]types.ImageSearchResult]{
		Body: types.ApiResponse[[]types.ImageSearchResult]{
			Success: true,
			Data:    results,
		},
	}, nil
}

func (h *ImageHandler) ExportImage(ctx context.Context, input *ExportImageInput) (*huma.StreamResponse, error) {
	imageName, err := validateImageName(input.ImageName)
	if err != nil {
		return nil, err
	}
	if accessErr := h.imageService.CheckImageAccess(ctx, input.EnvironmentID, authz.PermImagesRead, imageName); accessErr != nil {
		return nil, accessErr
	}

	reader, err := h.imageService.ExportImage(ctx, imageName)
	if err != nil {
		return nil, huma.NewError(common.ToAPIError(common.ClassifyDockerError(err)).HTTPStatus(), fmt.Sprintf("failed to export image: %v", err))
	}

	return &huma.StreamResponse{
		Body: func(humaCtx huma.Context) {
			defer func() { _ = reader.Close() }()

			humaCtx.SetHeader("Content-Type", "application/x-tar")
			humaCtx.SetHeader("Content-Disposition", fmt.Sprintf(
				"attachment; filename=%q",
				cmp.Or(strings.Trim(strings.NewReplacer("/", "_", ":", "_", "@", "_").Replace(imageName), "._-"), "image")+".tar",
			))

			if _, copyErr := io.Copy(humaCtx.BodyWriter(), reader); copyErr != nil {
				slog.WarnContext(humaCtx.Context(), "image export stream interrupted", "image", imageName, "error", copyErr)
			}
		},
	}, nil
}

func validateImageName(raw string) (string, error) {
	imageName := strings.TrimSpace(raw)
	if imageName == "" {
		return "", huma.Error400BadRequest("image name is required")
	}
	return imageName, nil
}

func (h *ImageHandler) RemoveImage(ctx context.Context, input *RemoveImageInput) (*handlerutil.Out[types.MessageResponse], error) {
	if err := h.imageService.CheckImageAccess(ctx, input.EnvironmentID, authz.PermImagesDelete, input.ImageID); err != nil {
		return nil, err
	}
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	if removeImageErr := h.imageService.RemoveImage(ctx, input.ImageID, RemoveOptions{Force: input.Force}, *user); removeImageErr != nil {
		switch {
		case errdefs.IsConflict(removeImageErr):
			return nil, huma.Error409Conflict(removeImageErr.Error())
		case errdefs.IsNotFound(removeImageErr):
			return nil, huma.Error404NotFound(removeImageErr.Error())
		default:
			return nil, huma.Error500InternalServerError(removeImageErr.Error())
		}
	}

	return handlerutil.MessageOutput("Image removed successfully", ""), nil
}

func (h *ImageHandler) streamImageOperation(environmentID string, user *types.Actor, cfg imageStreamOperationConfig) *huma.StreamResponse {
	return &huma.StreamResponse{
		Body: func(humaCtx huma.Context) { //nolint:contextcheck // context is obtained from humaCtx.Context()
			httpx.SetJSONStreamHeaders(humaCtx)

			runtimeCtx := activity.ActivityRuntimeContext(humaCtx.Context(), h.appCtx)
			rawWriter := humaCtx.BodyWriter()
			activityID, runtimeCtx := activity.StartHandlerActivity(runtimeCtx, h.activityService, activity.HandlerOptions{
				EnvironmentID: environmentID,
				Type:          cfg.ActivityType,
				ResourceType:  "image",
				ResourceName:  cfg.ResourceName,
				User:          user,
				Step:          cfg.Step,
				Message:       cfg.StartMessage,
				Metadata:      cfg.Metadata,
				Queue:         true,
			})
			activity.WriteStartedLine(rawWriter, activityID)
			if f, ok := rawWriter.(http.Flusher); ok {
				f.Flush()
			}
			activity.AwaitHandlerActivitySlot(runtimeCtx, h.activityService, activityID, environmentID)

			writer := activity.NewWriter(runtimeCtx, activity.WriterOptions{
				Service:     h.activityService,
				ActivityID:  activityID,
				Output:      rawWriter,
				DefaultStep: cfg.Step,
			})
			if actionErr := cfg.Action(runtimeCtx, writer); actionErr != nil {
				activity.FlushWriter(writer)
				activity.CompleteHandlerActivity(runtimeCtx, h.activityService, activityID, cfg.FailureMessage, actionErr)
				activity.WriteErrorLine(rawWriter, actionErr)
				return
			}
			activity.FlushWriter(writer)
			activity.WriteDoneLine(rawWriter)
			activity.CompleteHandlerActivity(runtimeCtx, h.activityService, activityID, cfg.SuccessMessage, nil)
		},
	}
}

func (h *ImageHandler) PullImage(ctx context.Context, input *PullImageInput) (*huma.StreamResponse, error) {
	if input.Body.ImageName == "" {
		return nil, huma.Error400BadRequest("image name is required")
	}

	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	fullImageName := input.Body.GetFullImageName()
	credentials := input.Body.GetCredentials()

	return h.streamImageOperation(input.EnvironmentID, user, imageStreamOperationConfig{
		ActivityType:   types.ActivityTypeImagePull,
		ResourceName:   fullImageName,
		Step:           "Pulling image",
		StartMessage:   "Image pull started",
		FailureMessage: "Image pull failed",
		SuccessMessage: "Image pull completed",
		Metadata:       database.JSON{"imageName": fullImageName},
		Action: func(runtimeCtx context.Context, writer io.Writer) error {
			return h.imageService.Pull(runtimeCtx, PullRequest{
				Ref:         fullImageName,
				Progress:    writer,
				User:        *user,
				Credentials: credentials,
			})
		},
	}), nil
}

func (h *ImageHandler) BuildImage(ctx context.Context, input *BuildImageInput) (*huma.StreamResponse, error) {
	if strings.TrimSpace(input.Body.ContextDir) == "" {
		return nil, huma.Error400BadRequest("contextDir is required")
	}

	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	return h.streamImageOperation(input.EnvironmentID, user, imageStreamOperationConfig{
		ActivityType:   types.ActivityTypeImageBuild,
		ResourceName:   cmp.Or(strings.TrimSpace(strings.Join(input.Body.Tags, ", ")), input.Body.ContextDir),
		Step:           "Building image",
		StartMessage:   "Image build started",
		FailureMessage: "Image build failed",
		SuccessMessage: "Image build completed",
		Metadata:       database.JSON{"contextDir": input.Body.ContextDir, "tags": input.Body.Tags},
		Action: func(runtimeCtx context.Context, writer io.Writer) error {
			_, buildImageErr := h.buildService.BuildImage(runtimeCtx, input.EnvironmentID, input.Body, writer, "", user)
			return buildImageErr
		},
	}), nil
}

func (h *ImageHandler) ListImageBuilds(ctx context.Context, input *ListImageBuildsInput) (*handlerutil.Page[types.ImageBuildRecord], error) {
	if input.EnvironmentID == "" {
		return nil, huma.Error400BadRequest("Agent ID is required")
	}

	params := handlerutil.PaginationParams(input.Start, input.Limit, input.Sort, input.Order, input.Search)
	params.SkipCount = !input.IncludeTotal
	if input.Status != "" {
		params.Filters["status"] = input.Status
	}
	if input.Provider != "" {
		params.Filters["provider"] = input.Provider
	}

	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := h.buildService.AggregateImageBuilds(ctx, params)
		if err != nil {
			return nil, huma.Error500InternalServerError("Failed to list build history: " + err.Error())
		}
		return &handlerutil.Page[types.ImageBuildRecord]{Body: body}, nil
	}

	if ps, ok := middleware.PermissionsFromContext(ctx); ok && !ps.Allows(authz.PermImagesList, input.EnvironmentID) {
		return nil, huma.Error403Forbidden("permission denied: " + authz.PermImagesList)
	}
	builds, paginationResp, err := h.buildService.ListImageBuildsByEnvironmentPaginated(ctx, input.EnvironmentID, params)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to list build history: " + err.Error())
	}

	return &handlerutil.Page[types.ImageBuildRecord]{
		Body: types.Paginated[types.ImageBuildRecord]{
			Success:    true,
			Data:       builds,
			Pagination: handlerutil.PaginationResponse(paginationResp),
		},
	}, nil
}

func (h *ImageHandler) GetImageBuild(ctx context.Context, input *GetImageBuildInput) (*handlerutil.Out[types.ImageBuildRecord], error) {
	if ps, ok := middleware.PermissionsFromContext(ctx); ok && !ps.Allows(authz.PermImagesRead, input.EnvironmentID) {
		return nil, huma.Error403Forbidden("permission denied: " + authz.PermImagesRead)
	}
	if input.EnvironmentID == "" {
		return nil, huma.Error400BadRequest("Agent ID is required")
	}

	if input.BuildID == "" {
		return nil, huma.Error400BadRequest("buildId is required")
	}

	buildRecord, err := h.buildService.GetImageBuildByID(ctx, input.EnvironmentID, input.BuildID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, huma.Error404NotFound("build not found")
		}
		return nil, huma.Error500InternalServerError("Failed to retrieve build history: " + err.Error())
	}

	return &handlerutil.Out[types.ImageBuildRecord]{
		Body: types.ApiResponse[types.ImageBuildRecord]{
			Success: true,
			Data:    *buildRecord,
		},
	}, nil
}

func (h *ImageHandler) PruneImages(ctx context.Context, input *PruneImagesInput) (*handlerutil.Out[types.ImagePruneReport], error) {
	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := h.imageService.AggregatePruneImages(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("Failed to prune images: " + err.Error())
		}
		return &handlerutil.Out[types.ImagePruneReport]{Body: body}, nil
	}
	report, err := h.imageService.PruneImages(ctx, types.PruneImagesOptions{
		Mode: types.PruneImageMode(func() string {
			if mode := strings.TrimSpace(kit.FromPtr(kit.FromPtr(input.Body).Mode)); mode != "" {
				return mode
			}
			if dangling, ok := kit.PointerToOption(kit.FromPtr(input.Body).Dangling).Get(); ok {
				return kit.Ternary(dangling, "dangling", "all")
			}
			for _, value := range kit.FromPtr(input.Body).Filters["dangling"] {
				if dangling, valid := kit.ParseBool(value); valid {
					return kit.Ternary(dangling, "dangling", "all")
				}
			}
			return kit.Ternary(input.Dangling, "dangling", "all")
		}()),
		Until: func() string {
			if until, ok := kit.PointerToOption(kit.FromPtr(input.Body).Until).Get(); ok {
				return strings.TrimSpace(until)
			}
			if vals := kit.FromPtr(input.Body).Filters["until"]; len(vals) > 0 {
				return strings.TrimSpace(vals[0])
			}
			return ""
		}(),
	})
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to prune images: " + err.Error())
	}

	return &handlerutil.Out[types.ImagePruneReport]{
		Body: types.ApiResponse[types.ImagePruneReport]{
			Success: true,
			Data:    types.NewImagePruneReport(*report),
		},
	}, nil
}

func (h *ImageHandler) GetImageUsageCounts(ctx context.Context, input *types.EnvironmentInput) (*handlerutil.Out[types.ImageUsageCounts], error) {
	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := h.imageService.AggregateImageCounts(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("Failed to get image usage counts: " + err.Error())
		}
		return &handlerutil.Out[types.ImageUsageCounts]{Body: body}, nil
	}

	if ps, ok := middleware.PermissionsFromContext(ctx); ok && !ps.Allows(authz.PermImagesList, input.EnvironmentID) {
		return nil, huma.Error403Forbidden("permission denied: " + authz.PermImagesList)
	}

	_, counts, err := h.dockerService.GetAllImages(ctx, false)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to get image usage counts: " + err.Error())
	}

	return &handlerutil.Out[types.ImageUsageCounts]{
		Body: types.ApiResponse[types.ImageUsageCounts]{
			Success: true,
			Data:    counts,
		},
	}, nil
}

func (h *ImageHandler) UploadImage(ctx context.Context, input *UploadImageInput) (*handlerutil.Out[types.ImageLoadResult], error) {
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	file, session, cleanup, err := h.uploadService.Consume(ctx, types.UploadKindImage, input.Body.UploadID)
	if err != nil {
		if httpErr := uploadInternal.SessionHTTPError(err); httpErr != nil {
			return nil, httpErr
		}
		return nil, huma.Error500InternalServerError("Failed to open upload: " + err.Error())
	}
	defer cleanup()

	result, err := h.imageService.LoadImageFromReader(ctx, file, session.Filename, *user, int64(h.settingsService.GetIntSetting(ctx, "maxImageUploadSize"))*1024*1024)
	if err != nil {
		if errors.Is(err, common.ErrBadRequest) {
			return nil, huma.Error413RequestEntityTooLarge("Failed to load image: " + err.Error())
		}
		return nil, huma.Error500InternalServerError("Failed to load image: " + err.Error())
	}

	return &handlerutil.Out[types.ImageLoadResult]{
		Body: types.ApiResponse[types.ImageLoadResult]{
			Success: true,
			Data:    *result,
		},
	}, nil
}
