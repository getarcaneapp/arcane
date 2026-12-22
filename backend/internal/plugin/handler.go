package plugin

import (
	"context"
	"slices"

	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
)

type (
	providerInput struct {
		Body struct {
			ID string `json:"id"`
		}
	}
	uploadInput struct {
		RawBody []byte `contentType:"application/zip"`
	}
	installInput struct {
		PluginID string `path:"pluginId"`
		Body     installOptions
	}
	uninstallInput struct {
		PluginID      string `path:"pluginId"`
		EnvironmentID string `query:"environmentId" required:"true"`
		Distributed   bool   `query:"distributed"`
	}
	removeAgentInput struct {
		PageInput
		Digest []string `query:"digest" required:"true"`
	}
	deliveryInput struct {
		ListInput
		Body delivery
	}
	handler   struct{ service *Service }
	ListInput struct {
		EnvironmentID string `path:"id"`
	}
	PageInput struct {
		ListInput
		PluginID string `path:"pluginId"`
	}
	callInput struct {
		Body map[string]any
		PageInput
		Method string `path:"method" minLength:"1" maxLength:"128"`
	}
)

func (h *handler) list(ctx context.Context, _ *ListInput) (*handlerutil.Out[[]types.PluginInfo], error) {
	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := httpx.CollectEnvironmentData(ctx, nil, func([]types.EnvironmentData[[]types.PluginInfo]) []types.PluginInfo {
			return nil
		})
		if err != nil {
			return nil, handlerutil.APIError(err)
		}
		return &handlerutil.Out[[]types.PluginInfo]{Body: body}, nil
	}
	return handlerutil.OK(h.service.List()), nil
}

func (h *handler) page(_ context.Context, input *PageInput) (*handlerutil.Out[string], error) {
	html := h.service.lookup(input.PluginID).html
	if html == "" {
		return nil, handlerutil.APIError(errUnavailable)
	}
	return handlerutil.OK(html), nil
}

func (h *handler) call(ctx context.Context, input *callInput) (*handlerutil.Out[map[string]any], error) {
	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := httpx.CollectEnvironmentData(ctx, nil, func([]types.EnvironmentData[map[string]any]) map[string]any {
			return nil
		})
		if err != nil {
			return nil, handlerutil.APIError(err)
		}
		return &handlerutil.Out[map[string]any]{Body: body}, nil
	}
	p := h.service.lookup(input.PluginID)
	if reserved(p.info.Hooks, input.Method) {
		return nil, handlerutil.APIError(errUnavailable)
	}
	if slices.Contains(p.rbac.Permissions, input.Method) {
		if err := middleware.RequirePermissions(ctx, input.EnvironmentID, []string{"plugin:" + input.PluginID + ":" + input.Method}); err != nil {
			return nil, err
		}
	}
	result, err := h.service.call(ctx, p, input.Method, input.Body)
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	return handlerutil.OK(result), nil
}

func (h *handler) setSignInProvider(_ context.Context, in *providerInput) (*struct{}, error) {
	if err := h.service.setSignInProvider(in.Body.ID); err != nil {
		return nil, handlerutil.APIError(err)
	}
	return nil, nil
}

func (h *handler) store(ctx context.Context, _ *struct{}) (*handlerutil.Out[types.PluginStore], error) {
	return handlerutil.OK(h.service.Store(ctx)), nil
}

func (h *handler) changeRegistry(ctx context.Context, input *struct{ Body registryChange }) (*struct{}, error) {
	if err := h.service.changeRegistry(ctx, input.Body); err != nil {
		return nil, handlerutil.APIError(err)
	}
	return nil, nil
}

func (h *handler) upload(_ context.Context, in *uploadInput) (*handlerutil.Out[types.PluginInfo], error) {
	item, err := h.service.Import(in.RawBody)
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	return handlerutil.OK(item), nil
}

func (h *handler) install(ctx context.Context, in *installInput) (*handlerutil.Out[[]types.EnvironmentSyncStatus], error) {
	results, err := h.service.distribute(ctx, in.PluginID, in.Body)
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	return handlerutil.OK(results), nil
}

func (h *handler) uninstall(ctx context.Context, in *uninstallInput) (*handlerutil.Out[[]types.EnvironmentSyncStatus], error) {
	results, err := h.service.uninstall(ctx, *in)
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	return handlerutil.OK(results), nil
}

func (h *handler) removeAgentPlugin(ctx context.Context, in *removeAgentInput) (*struct{}, error) {
	if err := h.service.removeLocal(ctx, in.PluginID, in.Digest, pendingRemoval{}); err != nil {
		return nil, handlerutil.APIError(err)
	}
	return nil, nil
}

func (h *handler) receive(ctx context.Context, in *deliveryInput) (*handlerutil.Out[types.PluginInfo], error) {
	if err := h.service.install(ctx, in.Body); err != nil {
		return nil, handlerutil.APIError(err)
	}
	return handlerutil.OK(h.service.lookup(in.Body.ID).liveInfo()), nil
}
