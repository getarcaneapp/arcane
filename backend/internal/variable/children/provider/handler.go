package provider

import (
	"context"

	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/types/v3"
)

type (
	ProviderHandler struct {
		service *Service
		sync    func(ctx context.Context) []types.EnvironmentSyncStatus
	}

	ListProvidersInput struct{}

	ListProviderPresetsInput struct{}

	ProviderIDInput struct {
		ID string `path:"id" doc:"Provider ID"`
	}

	CreateProviderInput struct {
		types.Create[types.ProviderInput]
	}

	UpdateProviderInput struct {
		ID string `path:"id" doc:"Provider ID"`
		types.Update[types.ProviderInput]
	}

	TestProviderInput struct {
		types.Create[types.ProviderTestInput]
	}

	ValidateProviderInput struct {
		Body types.ProviderValidateInput
	}
)

func NewHandler(service *Service, sync func(ctx context.Context) []types.EnvironmentSyncStatus) *ProviderHandler {
	return &ProviderHandler{
		service: service,
		sync:    sync,
	}
}

func (h *ProviderHandler) ListProviders(ctx context.Context, _ *ListProvidersInput) (*handlerutil.Out[[]types.Provider], error) {
	items, err := h.service.List(ctx)
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	return handlerutil.OK(items), nil
}

func (h *ProviderHandler) GetProvider(ctx context.Context, input *ProviderIDInput) (*handlerutil.Out[types.Provider], error) {
	item, err := h.service.Get(ctx, input.ID)
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	return handlerutil.OK(item), nil
}

func (h *ProviderHandler) CreateProvider(ctx context.Context, input *CreateProviderInput) (*handlerutil.Out[types.ProviderMutationResponse], error) {
	submitted, err := input.SubmittedFields()
	if err != nil {
		return nil, huma.Error400BadRequest("invalid request body", err)
	}
	permissions, _ := middleware.PermissionsFromContext(ctx)
	item, err := h.service.Create(ctx, WriteRequest{
		Permissions: permissions,
		Submitted:   submitted,
		Input:       input.Body,
	})
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	return handlerutil.OK(types.ProviderMutationResponse{
		Provider:    &item,
		SyncResults: h.sync(ctx),
	}), nil
}

func (h *ProviderHandler) UpdateProvider(ctx context.Context, input *UpdateProviderInput) (*handlerutil.Out[types.ProviderMutationResponse], error) {
	submitted, err := input.SubmittedFields()
	if err != nil {
		return nil, huma.Error400BadRequest("invalid request body", err)
	}
	permissions, _ := middleware.PermissionsFromContext(ctx)
	item, err := h.service.Update(ctx, input.ID, WriteRequest{
		Permissions: permissions,
		Submitted:   submitted,
		Input:       input.Body,
	})
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	return handlerutil.OK(types.ProviderMutationResponse{
		Provider:    &item,
		SyncResults: h.sync(ctx),
	}), nil
}

func (h *ProviderHandler) DeleteProvider(ctx context.Context, input *ProviderIDInput) (*handlerutil.Out[types.ProviderMutationResponse], error) {
	if err := h.service.Delete(ctx, input.ID); err != nil {
		return nil, handlerutil.APIError(err)
	}
	return handlerutil.OK(types.ProviderMutationResponse{
		SyncResults: h.sync(ctx),
	}), nil
}

func (h *ProviderHandler) RefreshProvider(ctx context.Context, input *ProviderIDInput) (*handlerutil.Out[types.ProviderMutationResponse], error) {
	item, err := h.service.Refresh(ctx, input.ID)
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	return handlerutil.OK(types.ProviderMutationResponse{
		Provider:    &item,
		SyncResults: h.sync(ctx),
	}), nil
}

func (h *ProviderHandler) TestProvider(ctx context.Context, input *TestProviderInput) (*handlerutil.Out[types.ProviderTestResult], error) {
	submitted, err := input.SubmittedFields()
	if err != nil {
		return nil, huma.Error400BadRequest("invalid request body", err)
	}
	permissions, _ := middleware.PermissionsFromContext(ctx)
	result, err := h.service.Test(ctx, TestRequest{
		Permissions: permissions,
		Submitted:   submitted,
		Input:       input.Body,
	})
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	return handlerutil.OK(result), nil
}

func (h *ProviderHandler) ValidateDefinition(_ context.Context, input *ValidateProviderInput) (*handlerutil.Out[types.ProviderDefinition], error) {
	definition, err := h.service.ValidateDefinition(input.Body.Definition)
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	return handlerutil.OK(definition), nil
}

func (h *ProviderHandler) ListPresets(_ context.Context, _ *ListProviderPresetsInput) (*handlerutil.Out[[]types.ProviderPreset], error) {
	presets, err := h.service.Presets()
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	return handlerutil.OK(presets), nil
}
