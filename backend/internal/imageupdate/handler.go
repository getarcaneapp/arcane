package imageupdate

import (
	"context"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
)

type (
	ImageUpdateHandler struct {
		imageUpdateService       *ImageUpdateService
		getUpdateInfoByImageRefs func(context.Context, []string) (map[string]*types.ImageUpdateInfo, error)
		appCtx                   context.Context
	}

	CheckImageUpdateInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ImageRef      string `query:"imageRef" doc:"Image reference"`
	}

	CheckImageUpdateByIDInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ImageID       string `path:"imageId" doc:"Image ID"`
	}

	CheckImagesActionInput struct {
		Body          *types.BatchImageUpdateRequest `required:"false"`
		EnvironmentID string                         `path:"id" doc:"Environment ID"`
		Action        string                         `query:"action" required:"true" enum:"all,batch" doc:"Check every local image or only the listed image references"`
	}

	SkipImageUpdateInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		Body          types.ImageUpdateSkipRequest
	}

	GetUpdateInfoByRefsInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ImageRefs     string `query:"imageRefs" doc:"Comma-separated image references"`
	}
)

func (h *ImageUpdateHandler) CheckImageUpdate(ctx context.Context, input *CheckImageUpdateInput) (*handlerutil.Out[types.ImageUpdateResponse], error) {
	if input.ImageRef == "" {
		return nil, huma.Error400BadRequest("imageRef query parameter is required")
	}

	runtimeCtx := activity.ActivityRuntimeContext(ctx, h.appCtx)
	result, err := h.imageUpdateService.CheckImageUpdate(runtimeCtx, input.ImageRef)
	if err != nil {
		return nil, huma.NewError(common.ToAPIError(err).HTTPStatus(), "Failed to check image update: "+err.Error())
	}

	return &handlerutil.Out[types.ImageUpdateResponse]{
		Body: types.ApiResponse[types.ImageUpdateResponse]{
			Success: true,
			Data:    *result,
		},
	}, nil
}

func (h *ImageUpdateHandler) CheckImageUpdateByID(ctx context.Context, input *CheckImageUpdateByIDInput) (*handlerutil.Out[types.ImageUpdateResponse], error) {
	if input.ImageID == "" {
		return nil, huma.Error400BadRequest("imageId parameter is required")
	}

	runtimeCtx := activity.ActivityRuntimeContext(ctx, h.appCtx)
	result, err := h.imageUpdateService.CheckImageUpdateByID(runtimeCtx, input.ImageID)
	if err != nil {
		return nil, huma.NewError(common.ToAPIError(err).HTTPStatus(), "Failed to check image update: "+err.Error())
	}

	return &handlerutil.Out[types.ImageUpdateResponse]{
		Body: types.ApiResponse[types.ImageUpdateResponse]{
			Success: true,
			Data:    *result,
		},
	}, nil
}

func (h *ImageUpdateHandler) CheckImages(ctx context.Context, input *CheckImagesActionInput) (*handlerutil.Out[types.ImageUpdateBatchResponse], error) {
	if input.Action == "batch" && len(kit.FromPtr(input.Body).ImageRefs) == 0 {
		return nil, huma.Error400BadRequest("imageRefs is required for action=batch")
	}
	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := h.imageUpdateService.AggregateCheckImages(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("Failed to check image updates: " + err.Error())
		}
		return &handlerutil.Out[types.ImageUpdateBatchResponse]{Body: body}, nil
	}

	runtimeCtx := activity.ActivityRuntimeContext(ctx, h.appCtx)
	results, err := h.imageUpdateService.CheckImages(runtimeCtx, types.ImageUpdateCheckRequest{
		All:       input.Action == "all",
		ImageRefs: kit.FromPtr(input.Body).ImageRefs,
	}, kit.FromPtr(input.Body).Credentials)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to check image updates: " + err.Error())
	}

	return &handlerutil.Out[types.ImageUpdateBatchResponse]{
		Body: types.ApiResponse[types.ImageUpdateBatchResponse]{
			Success: true,
			Data:    results,
		},
	}, nil
}

func (h *ImageUpdateHandler) SkipImageUpdate(ctx context.Context, input *SkipImageUpdateInput) (*handlerutil.Out[types.MessageResponse], error) {
	if err := h.imageUpdateService.SkipImageUpdate(ctx, input.Body); err != nil {
		return nil, huma.NewError(common.ToAPIError(err).HTTPStatus(), "Failed to change skipped version: "+err.Error())
	}
	return handlerutil.MessageOutput("Skipped version changed", ""), nil
}

func (h *ImageUpdateHandler) GetUpdateInfoByRefs(ctx context.Context, input *GetUpdateInfoByRefsInput) (*handlerutil.Out[map[string]*types.ImageUpdateInfo], error) {
	imageRefs := kit.Unique(kit.TrimNonEmpty(strings.Split(input.ImageRefs, ",")))
	if len(imageRefs) == 0 {
		return &handlerutil.Out[map[string]*types.ImageUpdateInfo]{
			Body: types.ApiResponse[map[string]*types.ImageUpdateInfo]{
				Success: true,
				Data:    map[string]*types.ImageUpdateInfo{},
			},
		}, nil
	}

	result, err := h.getUpdateInfoByImageRefs(ctx, imageRefs)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to check image updates: " + err.Error())
	}

	return &handlerutil.Out[map[string]*types.ImageUpdateInfo]{
		Body: types.ApiResponse[map[string]*types.ImageUpdateInfo]{
			Success: true,
			Data:    result,
		},
	}, nil
}

func (h *ImageUpdateHandler) GetUpdateSummary(ctx context.Context, input *types.EnvironmentInput) (*handlerutil.Out[types.ImageUpdateSummary], error) {
	summary, err := h.imageUpdateService.GetUpdateSummary(ctx)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to get update summary: " + err.Error())
	}

	return &handlerutil.Out[types.ImageUpdateSummary]{
		Body: types.ApiResponse[types.ImageUpdateSummary]{
			Success: true,
			Data:    *summary,
		},
	}, nil
}
