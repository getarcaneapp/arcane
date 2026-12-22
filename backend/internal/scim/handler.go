package scim

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v5"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/types/v3"
)

type (
	ScimHandler struct {
		service *ScimService
		allow   func(*echo.Context) bool
	}

	ListInput struct {
		Filter             string `query:"filter" doc:"SCIM filter; supports eq on userName, displayName and externalId"`
		StartIndex         string `query:"startIndex" doc:"1-based index of the first result"`
		Count              string `query:"count" doc:"Maximum number of results"`
		Attributes         string `query:"attributes" doc:"Comma-separated attributes to return"`
		ExcludedAttributes string `query:"excludedAttributes" doc:"Comma-separated attributes to omit"`
		SortBy             string `query:"sortBy" doc:"Not supported"`
	}

	ResourceInput struct {
		ID                 string `path:"id" doc:"Resource ID"`
		Attributes         string `query:"attributes" doc:"Comma-separated attributes to return"`
		ExcludedAttributes string `query:"excludedAttributes" doc:"Comma-separated attributes to omit"`
	}

	CreateInput struct {
		Attributes         string `query:"attributes" doc:"Comma-separated attributes to return"`
		ExcludedAttributes string `query:"excludedAttributes" doc:"Comma-separated attributes to omit"`
		RawBody            []byte
	}

	UpdateInput struct {
		ID                 string `path:"id" doc:"Resource ID"`
		Attributes         string `query:"attributes" doc:"Comma-separated attributes to return"`
		ExcludedAttributes string `query:"excludedAttributes" doc:"Comma-separated attributes to omit"`
		RawBody            []byte
	}

	SearchInput struct {
		RawBody []byte
	}

	DiscoveryInput struct {
		Filter string `query:"filter" doc:"Not allowed on discovery endpoints"`
	}

	DiscoveryItemInput struct {
		ID     string `path:"id" doc:"Resource type name or schema URN"`
		Filter string `query:"filter" doc:"Not allowed on discovery endpoints"`
	}

	ScimOutput struct {
		ContentType string `header:"Content-Type"`
		Location    string `header:"Location"`
		Body        []byte
	}
)

const realm = `Bearer realm="arcane-scim"`

// The body is bounded here so oversized requests get a SCIM 413 instead of Huma's problem+json.
func (h *ScimHandler) authenticate(ctx huma.Context, next func(huma.Context)) {
	c := humaecho.Unwrap(ctx)
	if !h.allow(c) {
		writeError(ctx, newScimError(http.StatusTooManyRequests, "", "rate limit exceeded"))
		return
	}
	scheme, token, found := strings.Cut(ctx.Header("Authorization"), " ")
	hasBearer := found && strings.EqualFold(scheme, "Bearer") && strings.TrimSpace(token) != ""
	err := ErrInvalidToken
	if hasBearer {
		err = h.service.Authenticate(ctx.Context(), strings.TrimSpace(token))
	}
	if err != nil {
		scimErr := toScimError(ctx.Context(), err)
		if scimErr.status == http.StatusUnauthorized {
			ctx.SetHeader("WWW-Authenticate", kit.Ternary(hasBearer, realm+`, error="invalid_token"`, realm))
		}
		writeError(ctx, scimErr)
		return
	}
	req := c.Request()
	body, err := io.ReadAll(io.LimitReader(req.Body, maxBodyBytes+1))
	switch {
	case err != nil:
		writeError(ctx, newScimError(http.StatusBadRequest, "invalidSyntax", "failed to read request body"))
	case len(body) > maxBodyBytes:
		writeError(ctx, newScimError(http.StatusRequestEntityTooLarge, "", "request body exceeds 1 MB"))
	default:
		req.Body = io.NopCloser(bytes.NewReader(body))
		next(ctx)
	}
}

func writeError(ctx huma.Context, scimErr *scimError) {
	ctx.SetHeader("Content-Type", contentType)
	ctx.SetStatus(scimErr.status)
	if err := json.MarshalWrite(ctx.BodyWriter(), scimErr); err != nil {
		slog.WarnContext(ctx.Context(), "failed to write SCIM error response", "status", scimErr.status, "error", err)
	}
}

// RFC 7644 §3.12: scimType is only defined for 400 and 409.
func toScimError(ctx context.Context, err error) *scimError {
	if scimErr, ok := errors.AsType[*scimError](err); ok {
		return scimErr
	}
	switch {
	case errors.Is(err, common.ErrUserNotFound):
		return newScimError(http.StatusNotFound, "", "resource not found")
	case errors.Is(err, userInternal.ErrUsernameTaken), errors.Is(err, userInternal.ErrEmailTaken):
		return newScimError(http.StatusConflict, "uniqueness", err.Error())
	case errors.Is(err, userInternal.ErrCannotRemoveLastAdmin), errors.Is(err, common.ErrNoGlobalAdminRemains):
		return newScimError(http.StatusBadRequest, "mutability", err.Error())
	case errors.Is(err, userInternal.ErrUsernameRequired):
		return newScimError(http.StatusBadRequest, "invalidValue", err.Error())
	}
	apiErr := common.ToAPIError(err)
	switch {
	case apiErr.StatusCode >= http.StatusInternalServerError:
		slog.ErrorContext(ctx, "SCIM request failed", "error", err)
		return newScimError(http.StatusInternalServerError, "", "internal server error")
	case apiErr.StatusCode == http.StatusBadRequest:
		return newScimError(http.StatusBadRequest, "invalidValue", apiErr.Message)
	case apiErr.StatusCode == http.StatusConflict:
		return newScimError(http.StatusConflict, "uniqueness", apiErr.Message)
	default:
		return newScimError(apiErr.StatusCode, "", apiErr.Message)
	}
}

func respond(ctx context.Context, v any, location string) (*ScimOutput, error) {
	body, err := json.Marshal(v)
	if err != nil {
		return nil, toScimError(ctx, err)
	}
	return &ScimOutput{ContentType: contentType, Location: location, Body: body}, nil
}

func respondResource(ctx context.Context, res any, attributes, excluded, location string) (*ScimOutput, error) {
	attributeList, excludedList := splitList(attributes), splitList(excluded)
	if len(attributeList) == 0 && len(excludedList) == 0 {
		return respond(ctx, res, location)
	}
	projected, err := project(res, attributeList, excludedList)
	if err != nil {
		return nil, toScimError(ctx, err)
	}
	return respond(ctx, projected, location)
}

func respondList[T any](ctx context.Context, list types.ScimListResponse[T], attributes, excluded []string) (*ScimOutput, error) {
	if len(attributes) == 0 && len(excluded) == 0 {
		return respond(ctx, list, "")
	}
	resources := make([]map[string]any, len(list.Resources))
	for i, res := range list.Resources {
		projected, err := project(res, attributes, excluded)
		if err != nil {
			return nil, toScimError(ctx, err)
		}
		resources[i] = projected
	}
	return respond(ctx, listResponse(resources, list.TotalResults, list.StartIndex), "")
}

func intParam(value, name string, fallback int) (int, error) {
	if strings.TrimSpace(value) == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, newScimError(http.StatusBadRequest, "invalidValue", name+" must be an integer")
	}
	return parsed, nil
}

func sortingUnsupported() error {
	return newScimError(http.StatusBadRequest, "invalidValue", "sorting is not supported; see /ServiceProviderConfig")
}

func discoveryFilterForbidden(filter string) error {
	if filter == "" {
		return nil
	}
	// RFC 7644 §4: discovery endpoints SHOULD answer a filter with 403.
	return newScimError(http.StatusForbidden, "", "filtering is not supported on discovery endpoints")
}

func listOptions(input *ListInput) (ListOptions, error) {
	if input.SortBy != "" {
		return ListOptions{}, sortingUnsupported()
	}
	startIndex, err := intParam(input.StartIndex, "startIndex", 1)
	if err != nil {
		return ListOptions{}, err
	}
	count, err := intParam(input.Count, "count", maxResults)
	if err != nil {
		return ListOptions{}, err
	}
	return ListOptions{
		Filter:     input.Filter,
		StartIndex: startIndex,
		Count:      count,
	}, nil
}

func (h *ScimHandler) ListUsers(ctx context.Context, input *ListInput) (*ScimOutput, error) {
	opts, err := listOptions(input)
	if err != nil {
		return nil, err
	}
	list, err := h.service.ListUsers(ctx, opts)
	if err != nil {
		return nil, toScimError(ctx, err)
	}
	return respondList(ctx, list, splitList(input.Attributes), splitList(input.ExcludedAttributes))
}

func (h *ScimHandler) ListGroups(ctx context.Context, input *ListInput) (*ScimOutput, error) {
	opts, err := listOptions(input)
	if err != nil {
		return nil, err
	}
	list, err := h.service.ListGroups(ctx, opts)
	if err != nil {
		return nil, toScimError(ctx, err)
	}
	return respondList(ctx, list, splitList(input.Attributes), splitList(input.ExcludedAttributes))
}

func (h *ScimHandler) GetGroup(ctx context.Context, input *ResourceInput) (*ScimOutput, error) {
	res, err := h.service.GetGroup(ctx, input.ID)
	if err != nil {
		return nil, toScimError(ctx, err)
	}
	return respondResource(ctx, res, input.Attributes, input.ExcludedAttributes, "")
}

func (h *ScimHandler) CreateGroup(ctx context.Context, input *CreateInput) (*ScimOutput, error) {
	var res types.ScimGroup
	if err := decodeBody(input.RawBody, &res); err != nil {
		return nil, err
	}
	created, err := h.service.ProvisionGroup(ctx, "", res)
	if err != nil {
		return nil, toScimError(ctx, err)
	}
	return respondResource(ctx, created, input.Attributes, input.ExcludedAttributes, created.Meta.Location)
}

func (h *ScimHandler) ReplaceGroup(ctx context.Context, input *UpdateInput) (*ScimOutput, error) {
	var res types.ScimGroup
	if err := decodeBody(input.RawBody, &res); err != nil {
		return nil, err
	}
	updated, err := h.service.ProvisionGroup(ctx, input.ID, res)
	if err != nil {
		return nil, toScimError(ctx, err)
	}
	return respondResource(ctx, updated, input.Attributes, input.ExcludedAttributes, "")
}

func (h *ScimHandler) PatchGroup(ctx context.Context, input *UpdateInput) (*ScimOutput, error) {
	var req types.ScimPatchRequest
	if err := decodeBody(input.RawBody, &req); err != nil {
		return nil, err
	}
	updated, err := h.service.PatchGroup(ctx, input.ID, req)
	if err != nil {
		return nil, toScimError(ctx, err)
	}
	return respondResource(ctx, updated, input.Attributes, input.ExcludedAttributes, "")
}

func (h *ScimHandler) DeleteGroup(ctx context.Context, input *ResourceInput) (*struct{}, error) {
	if err := h.service.DeleteGroup(ctx, input.ID); err != nil {
		return nil, toScimError(ctx, err)
	}
	return nil, nil
}

func searchOptions(input *SearchInput) (types.ScimSearchRequest, ListOptions, error) {
	var req types.ScimSearchRequest
	if err := decodeBody(input.RawBody, &req); err != nil {
		return req, ListOptions{}, err
	}
	if !containsFold(req.Schemas, types.ScimSchemaSearchRequest) {
		return req, ListOptions{}, newScimError(http.StatusBadRequest, "invalidSyntax", "schemas must include "+types.ScimSchemaSearchRequest)
	}
	if req.SortBy != "" {
		return req, ListOptions{}, sortingUnsupported()
	}
	return req, ListOptions{
		Filter:     req.Filter,
		StartIndex: kit.FromPtr(req.StartIndex),
		Count:      kit.Ternary(req.Count == nil, maxResults, kit.FromPtr(req.Count)),
	}, nil
}

func (h *ScimHandler) Search(ctx context.Context, input *SearchInput) (*ScimOutput, error) {
	req, opts, err := searchOptions(input)
	if err != nil {
		return nil, err
	}
	list, err := h.service.Search(ctx, opts)
	if err != nil {
		return nil, toScimError(ctx, err)
	}
	return respondList(ctx, list, req.Attributes, req.ExcludedAttributes)
}

func (h *ScimHandler) SearchUsers(ctx context.Context, input *SearchInput) (*ScimOutput, error) {
	req, opts, err := searchOptions(input)
	if err != nil {
		return nil, err
	}
	list, err := h.service.ListUsers(ctx, opts)
	if err != nil {
		return nil, toScimError(ctx, err)
	}
	return respondList(ctx, list, req.Attributes, req.ExcludedAttributes)
}

func (h *ScimHandler) GetUser(ctx context.Context, input *ResourceInput) (*ScimOutput, error) {
	res, err := h.service.GetUser(ctx, input.ID)
	if err != nil {
		return nil, toScimError(ctx, err)
	}
	return respondResource(ctx, res, input.Attributes, input.ExcludedAttributes, "")
}

func (h *ScimHandler) CreateUser(ctx context.Context, input *CreateInput) (*ScimOutput, error) {
	var res types.ScimUser
	if err := decodeBody(input.RawBody, &res); err != nil {
		return nil, err
	}
	created, err := h.service.CreateUser(ctx, res)
	if err != nil {
		return nil, toScimError(ctx, err)
	}
	return respondResource(ctx, created, input.Attributes, input.ExcludedAttributes, created.Meta.Location)
}

func (h *ScimHandler) ReplaceUser(ctx context.Context, input *UpdateInput) (*ScimOutput, error) {
	var res types.ScimUser
	if err := decodeBody(input.RawBody, &res); err != nil {
		return nil, err
	}
	updated, err := h.service.ReplaceUser(ctx, input.ID, res)
	if err != nil {
		return nil, toScimError(ctx, err)
	}
	return respondResource(ctx, updated, input.Attributes, input.ExcludedAttributes, "")
}

func (h *ScimHandler) PatchUser(ctx context.Context, input *UpdateInput) (*ScimOutput, error) {
	var req types.ScimPatchRequest
	if err := decodeBody(input.RawBody, &req); err != nil {
		return nil, err
	}
	updated, err := h.service.PatchUser(ctx, input.ID, req)
	if err != nil {
		return nil, toScimError(ctx, err)
	}
	return respondResource(ctx, updated, input.Attributes, input.ExcludedAttributes, "")
}

func (h *ScimHandler) DeleteUser(ctx context.Context, input *ResourceInput) (*struct{}, error) {
	if err := h.service.DeleteUser(ctx, input.ID); err != nil {
		return nil, toScimError(ctx, err)
	}
	return nil, nil
}

func (h *ScimHandler) GetServiceProviderConfig(ctx context.Context, input *DiscoveryInput) (*ScimOutput, error) {
	if err := discoveryFilterForbidden(input.Filter); err != nil {
		return nil, err
	}
	return respond(ctx, serviceProviderConfig(h.service.BaseURL()), "")
}

func (h *ScimHandler) ListResourceTypes(ctx context.Context, input *DiscoveryInput) (*ScimOutput, error) {
	if err := discoveryFilterForbidden(input.Filter); err != nil {
		return nil, err
	}
	all := resourceTypes(h.service.BaseURL())
	return respond(ctx, listResponse(all, len(all), 1), "")
}

func (h *ScimHandler) GetResourceType(ctx context.Context, input *DiscoveryItemInput) (*ScimOutput, error) {
	if err := discoveryFilterForbidden(input.Filter); err != nil {
		return nil, err
	}
	all := resourceTypes(h.service.BaseURL())
	i := slices.IndexFunc(all, func(resource map[string]any) bool {
		return resource["id"] == input.ID
	})
	if i < 0 {
		return nil, newScimError(http.StatusNotFound, "", "resource type not found")
	}
	return respond(ctx, all[i], "")
}

func (h *ScimHandler) ListSchemas(ctx context.Context, input *DiscoveryInput) (*ScimOutput, error) {
	if err := discoveryFilterForbidden(input.Filter); err != nil {
		return nil, err
	}
	return respond(ctx, listResponse([]map[string]any{userSchema(h.service.BaseURL()), groupSchema(h.service.BaseURL())}, 2, 1), "")
}

func (h *ScimHandler) GetSchema(ctx context.Context, input *DiscoveryItemInput) (*ScimOutput, error) {
	if err := discoveryFilterForbidden(input.Filter); err != nil {
		return nil, err
	}
	switch input.ID {
	case types.ScimSchemaUser:
		return respond(ctx, userSchema(h.service.BaseURL()), "")
	case types.ScimSchemaGroup:
		return respond(ctx, groupSchema(h.service.BaseURL()), "")
	default:
		return nil, newScimError(http.StatusNotFound, "", "schema not found")
	}
}

func notImplemented(detail string) func(context.Context, *struct{}) (*ScimOutput, error) {
	return func(context.Context, *struct{}) (*ScimOutput, error) {
		return nil, newScimError(http.StatusNotImplemented, "", detail)
	}
}

func (h *ScimHandler) GetConfig(ctx context.Context, _ *struct{}) (*handlerutil.Out[types.ScimConfig], error) {
	cfg, err := h.service.GetConfig(ctx)
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	return handlerutil.OK(cfg), nil
}

func (h *ScimHandler) RotateToken(ctx context.Context, _ *struct{}) (*handlerutil.Out[types.ApiKeyCreatedDto], error) {
	created, err := h.service.RotateToken(ctx)
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	return handlerutil.OK(*created), nil
}

func (h *ScimHandler) RevokeToken(ctx context.Context, _ *struct{}) (*handlerutil.Out[types.MessageResponse], error) {
	if err := h.service.RevokeToken(ctx); err != nil {
		return nil, handlerutil.APIError(err)
	}
	return handlerutil.MessageOutput("SCIM token revoked", ""), nil
}
