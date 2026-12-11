package apikey

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/internal/session"
	"getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/types/v3"
)

type (
	ApiKeyHandler struct {
		apiKeyService *ApiKeyService
	}

	ListApiKeysInput struct {
		Search            string `query:"search" doc:"Search query for filtering by name or description"`
		Sort              string `query:"sort" doc:"Column to sort by"`
		Order             string `query:"order" default:"asc" doc:"Sort direction (asc or desc)"`
		Start             int    `query:"start" default:"0" doc:"Start index for pagination"`
		Limit             int    `query:"limit" default:"20" doc:"Number of items per page"`
		ExpiresWithinDays int    `query:"expiresWithinDays" minimum:"0" default:"0" doc:"Only return keys that have expired or expire within this many days; 0 disables the filter"`
	}

	CreateApiKeyInput struct {
		types.Create[types.ApiKey]
	}

	CreateMyApiKeyInput struct {
		types.Create[types.ApiKey]
	}

	GetApiKeyInput struct {
		ID string `path:"id" doc:"API key ID"`
	}

	UpdateApiKeyInput struct {
		ID string `path:"id" doc:"API key ID"`
		types.Update[types.ApiKey]
	}

	DeleteApiKeyInput struct {
		ID string `path:"id" doc:"API key ID"`
	}
)

func (h *ApiKeyHandler) ListApiKeys(ctx context.Context, input *ListApiKeysInput) (*handlerutil.Page[types.ApiKey], error) {
	params := handlerutil.PaginationParams(input.Start, input.Limit, input.Sort, input.Order, input.Search)
	params.Filters["expiresWithinDays"] = strconv.Itoa(input.ExpiresWithinDays)

	apiKeys, paginationResp, err := h.apiKeyService.ListApiKeys(ctx, params)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to list API keys: " + err.Error())
	}

	return &handlerutil.Page[types.ApiKey]{
		Body: types.Paginated[types.ApiKey]{
			Success:    true,
			Data:       apiKeys,
			Pagination: handlerutil.PaginationResponse(paginationResp),
		},
	}, nil
}

func (h *ApiKeyHandler) CreateApiKey(ctx context.Context, input *CreateApiKeyInput) (*handlerutil.Out[types.ApiKeyCreatedDto], error) {
	currentUser, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	callerPerms, _ := middleware.PermissionsFromContext(ctx)
	apiKey, err := h.apiKeyService.CreateApiKey(ctx, currentUser.ID, callerPerms, input.Body)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), apiErr.Message)
	}

	return &handlerutil.Out[types.ApiKeyCreatedDto]{
		Body: types.ApiResponse[types.ApiKeyCreatedDto]{
			Success: true,
			Data:    *apiKey,
		},
	}, nil
}

func (h *ApiKeyHandler) GetApiKey(ctx context.Context, input *GetApiKeyInput) (*handlerutil.Out[types.ApiKey], error) {
	apiKey, err := h.apiKeyService.GetApiKey(ctx, input.ID)
	if err != nil {
		return nil, huma.Error404NotFound("API key not found")
	}

	return &handlerutil.Out[types.ApiKey]{
		Body: types.ApiResponse[types.ApiKey]{
			Success: true,
			Data:    *apiKey,
		},
	}, nil
}

func (h *ApiKeyHandler) UpdateApiKey(ctx context.Context, input *UpdateApiKeyInput) (*handlerutil.Out[types.ApiKey], error) {
	if _, err := handlerutil.RequireUser(ctx); err != nil {
		return nil, err
	}

	submitted, err := input.SubmittedFields()
	if err != nil {
		return nil, huma.Error400BadRequest("invalid request body")
	}

	callerPerms, _ := middleware.PermissionsFromContext(ctx)
	apiKey, err := h.apiKeyService.UpdateApiKey(ctx, callerPerms, input.ID, ApiKeyUpdate{
		Request:   input.Body,
		Submitted: submitted,
	})
	if err != nil {
		if errors.Is(err, ErrApiKeyNotFound) {
			return nil, huma.Error404NotFound("API key not found")
		}
		if errors.Is(err, ErrApiKeyProtected) {
			return nil, huma.Error403Forbidden("static API keys cannot be updated")
		}
		if errors.Is(err, ErrApiKeyPermissionEscalation) {
			return nil, huma.Error403Forbidden(err.Error())
		}
		if errors.Is(err, ErrApiKeyPersonalNoGrants) || errors.Is(err, common.ErrValidation) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return nil, huma.Error500InternalServerError("Failed to update API key")
	}

	return &handlerutil.Out[types.ApiKey]{
		Body: types.ApiResponse[types.ApiKey]{
			Success: true,
			Data:    *apiKey,
		},
	}, nil
}

func (h *ApiKeyHandler) DeleteApiKey(ctx context.Context, input *DeleteApiKeyInput) (*handlerutil.Out[types.MessageResponse], error) {
	if err := h.apiKeyService.DeleteApiKey(ctx, input.ID); err != nil {
		if errors.Is(err, ErrApiKeyNotFound) {
			return nil, huma.Error404NotFound("API key not found")
		}
		if errors.Is(err, ErrApiKeyProtected) {
			return nil, huma.Error403Forbidden("static API keys cannot be deleted")
		}
		return nil, huma.Error500InternalServerError("Failed to delete API key")
	}

	return handlerutil.MessageOutput("API key deleted successfully", ""), nil
}

func (h *ApiKeyHandler) ListMyApiKeys(ctx context.Context, input *struct{}) (*handlerutil.Out[[]types.ApiKey], error) {
	currentUser, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	keys, err := h.apiKeyService.ListApiKeysByUser(ctx, currentUser.ID)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to list API keys: " + err.Error())
	}

	return &handlerutil.Out[[]types.ApiKey]{
		Body: types.ApiResponse[[]types.ApiKey]{
			Success: true,
			Data:    keys,
		},
	}, nil
}

func (h *ApiKeyHandler) CreateMyApiKey(ctx context.Context, input *CreateMyApiKeyInput) (*handlerutil.Out[types.ApiKeyCreatedDto], error) {
	if !isInteractiveSession(ctx) {
		return nil, huma.Error403Forbidden("personal API keys can only be managed from an interactive session")
	}

	currentUser, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	apiKey, err := h.apiKeyService.CreatePersonalApiKey(ctx, currentUser.ID, input.Body)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), apiErr.Message)
	}

	return &handlerutil.Out[types.ApiKeyCreatedDto]{
		Body: types.ApiResponse[types.ApiKeyCreatedDto]{
			Success: true,
			Data:    *apiKey,
		},
	}, nil
}

func (h *ApiKeyHandler) DeleteMyApiKey(ctx context.Context, input *DeleteApiKeyInput) (*handlerutil.Out[types.MessageResponse], error) {
	if !isInteractiveSession(ctx) {
		return nil, huma.Error403Forbidden("personal API keys can only be managed from an interactive session")
	}

	currentUser, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	existing, err := h.apiKeyService.GetApiKey(ctx, input.ID)
	if err != nil {
		return nil, huma.Error404NotFound("API key not found")
	}
	if kit.FromPtr(existing.UserID) != currentUser.ID {
		return nil, huma.Error404NotFound("API key not found")
	}

	if deleteApiKeyErr := h.apiKeyService.DeleteApiKey(ctx, input.ID); deleteApiKeyErr != nil {
		if errors.Is(deleteApiKeyErr, ErrApiKeyNotFound) {
			return nil, huma.Error404NotFound("API key not found")
		}
		if errors.Is(deleteApiKeyErr, ErrApiKeyProtected) {
			return nil, huma.Error403Forbidden("this API key cannot be deleted")
		}
		return nil, huma.Error500InternalServerError("Failed to delete API key")
	}

	return handlerutil.MessageOutput("API key deleted successfully", ""), nil
}

func isInteractiveSession(ctx context.Context) bool {
	sessionID, hasSession := middleware.GetCurrentSessionIDFromContext(ctx)
	if !hasSession || strings.TrimSpace(sessionID) == "" {
		return false
	}
	if source, hasSource := middleware.GetCurrentSessionSourceFromContext(ctx); hasSource && source == session.UserSessionSourceFederated {
		return false
	}
	if localUser, hasUser := user.CurrentUserFromContext(ctx); hasUser && localUser.IsServiceAccount {
		return false
	}
	return true
}
