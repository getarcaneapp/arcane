package handlerutil

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	kit "kit.getarcane.app"
	"kit.getarcane.app/mapping"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/validation"
	"getarcane.dev/arcane/v3/pkg/volumes"
	"getarcane.dev/types/v3"
)

type (
	Out[T any] struct {
		Body types.ApiResponse[T]
	}

	Page[T any] struct {
		Body types.Paginated[T]
	}

	ActivityAppContext struct {
		ctx context.Context
	}

	VolumeInput struct {
		VolumeName string `path:"volumeName" doc:"Volume name"`
	}

	ProblemError struct {
		*huma.ErrorModel

		Details any `json:"details,omitempty"`
	}

	AggregateOption func(*aggregateConfig)

	aggregateConfig struct {
		mergeCounts func(jsontext.Value) error
	}
)

func (input *VolumeInput) Resolve(huma.Context) []error {
	input.VolumeName = volumes.EngineName(input.VolumeName)
	return nil
}

func OK[T any](data T) *Out[T] {
	return &Out[T]{
		Body: types.ApiResponse[T]{
			Success: true,
			Data:    data,
		},
	}
}

func MessageOutput(message, activityID string) *Out[types.MessageResponse] {
	return OK(types.MessageResponse{
		Message:    message,
		ActivityID: kit.NonZeroPtr(strings.TrimSpace(activityID)),
	})
}

func NewActivityAppContext(ctx context.Context) ActivityAppContext {
	return ActivityAppContext{ctx: ctx}
}

func (c ActivityAppContext) Context() context.Context {
	return c.ctx
}

// A limit of -1 means "show all items" (no pagination).
func PaginationParams(start, limit int, sortCol, sortDir, search string) pagination.QueryParams {
	// limit = -1 means "show all" and 0 means "no pagination"; only invalid values default to 20
	if limit < -1 {
		limit = 20
	}

	return pagination.QueryParams{
		Search:  strings.TrimSpace(search),
		Sort:    strings.TrimSpace(sortCol),
		Order:   pagination.SortOrder(sortDir),
		Start:   start,
		Limit:   limit,
		Filters: make(map[string]string),
	}
}

func PaginationResponse(p pagination.Response) types.PaginationResponse {
	return types.PaginationResponse{
		TotalPages:      p.TotalPages,
		TotalItems:      p.TotalItems,
		CurrentPage:     p.CurrentPage,
		ItemsPerPage:    p.ItemsPerPage,
		GrandTotalItems: p.GrandTotalItems,
		HasNextPage:     p.HasNextPage,
	}
}

func WithCounts[C any](dest *C, merge func(acc, next C) C) AggregateOption {
	return func(cfg *aggregateConfig) {
		cfg.mergeCounts = func(raw jsontext.Value) error {
			if len(raw) == 0 {
				return nil
			}
			var next C
			if err := json.Unmarshal(raw, &next); err != nil {
				return err
			}
			*dest = merge(*dest, next)
			return nil
		}
	}
}

func AggregatePaginated[T pagination.Environmental, PT interface {
	*T
	SetEnvironment(types.EnvironmentRef)
}](
	ctx context.Context,
	config pagination.Config[T],
	params pagination.QueryParams,
	opts ...AggregateOption,
) (types.Paginated[T], error) {
	var cfg aggregateConfig
	for _, opt := range opts {
		opt(&cfg)
	}

	collection, err := httpx.CollectEnvironments[types.PaginatedWithCounts[T, jsontext.Value]](ctx, url.Values{"start": {"0"}, "limit": {"-1"}})
	if err != nil {
		return types.Paginated[T]{}, err
	}

	pages := make([]pagination.EnvironmentPage[T], 0, len(collection.Results))
	failures := collection.Failures
	for _, result := range collection.Results {
		if cfg.mergeCounts != nil {
			if mergeErr := cfg.mergeCounts(result.Value.Counts); mergeErr != nil {
				failures = append(failures, types.EnvironmentFailure{
					Environment: result.Environment,
					Message:     fmt.Errorf("invalid response: %w", mergeErr).Error(),
				})
				continue
			}
		}
		pages = append(pages, pagination.EnvironmentPage[T]{
			Environment:    result.Environment,
			Items:          result.Value.Data,
			TotalAvailable: cmp.Or(result.Value.Pagination.GrandTotalItems, result.Value.Pagination.TotalItems),
		})
	}
	data, resp := pagination.MergeEnvironmentPages[T, PT](config, pages, params)

	return types.Paginated[T]{
		Success:            true,
		Data:               data,
		Pagination:         PaginationResponse(resp),
		FailedEnvironments: failures,
	}, nil
}

func RequireUser(ctx context.Context) (*types.Actor, error) {
	user, exists := CurrentUserFromContext(ctx)
	if !exists || user == nil {
		return nil, huma.Error401Unauthorized("Not authenticated")
	}
	return user, nil
}

func RequireInteractiveSession(ctx context.Context, forbiddenMessage string) (*types.Actor, string, error) {
	actor, err := RequireUser(ctx)
	if err != nil {
		return nil, "", err
	}
	sessionID, hasSession := middleware.GetCurrentSessionIDFromContext(ctx)
	if !hasSession || strings.TrimSpace(sessionID) == "" {
		return nil, "", huma.Error403Forbidden(forbiddenMessage)
	}
	if source, hasSource := middleware.GetCurrentSessionSourceFromContext(ctx); hasSource && source == "federated" {
		return nil, "", huma.Error403Forbidden(forbiddenMessage)
	}
	if middleware.IsServiceAccountFromContext(ctx) {
		return nil, "", huma.Error403Forbidden(forbiddenMessage)
	}
	return actor, sessionID, nil
}

func APIError(err error) huma.StatusError {
	apiErr := common.ToAPIError(err)
	return &ProblemError{
		ErrorModel: &huma.ErrorModel{
			Title:  http.StatusText(apiErr.HTTPStatus()),
			Status: apiErr.HTTPStatus(),
			Detail: apiErr.Message,
		},
		Details: apiErr.Details,
	}
}

func PasswordPolicyProblem(err error) huma.StatusError {
	fieldErr, _ := errors.AsType[*types.FieldError](err)
	policyErr, _ := errors.AsType[*validation.PasswordPolicyError](err)
	return &ProblemError{
		ErrorModel: &huma.ErrorModel{
			Type:   validation.PasswordPolicyProblemType,
			Title:  http.StatusText(http.StatusBadRequest),
			Status: http.StatusBadRequest,
			Detail: err.Error(),
		},
		Details: map[string]any{
			"field":  kit.FromPtr(fieldErr).Field,
			"policy": kit.FromPtr(policyErr).Policy,
		},
	}
}

func ParseMultipartJSONPart[T any](form multipart.Form, partName string) (T, error) {
	var result T
	values := form.Value[partName]
	if len(values) != 1 {
		return result, huma.Error400BadRequest("exactly one " + partName + " part is required")
	}
	if err := json.Unmarshal([]byte(values[0]), &result); err != nil {
		return result, huma.Error400BadRequest("invalid " + partName + " JSON")
	}
	return result, nil
}

func ReadWorkspaceUploads(form multipart.Form, maxFileSizeBytes int64) (map[int][]byte, error) {
	headers := form.File["files"]
	uploads := make(map[int][]byte, len(headers))
	limitMessage := fmt.Sprintf("uploaded file exceeds configured %d MiB workspace limit", maxFileSizeBytes/(1024*1024))
	for index, header := range headers {
		if header.Size > maxFileSizeBytes {
			return nil, huma.Error413RequestEntityTooLarge(limitMessage)
		}
		file, err := header.Open()
		if err != nil {
			return nil, huma.Error400BadRequest("failed to open uploaded file")
		}
		content, readErr := io.ReadAll(io.LimitReader(file, maxFileSizeBytes+1))
		closeErr := file.Close()
		if readErr != nil {
			return nil, huma.Error400BadRequest("failed to read uploaded file")
		}
		if closeErr != nil {
			return nil, huma.Error400BadRequest("failed to close uploaded file")
		}
		if int64(len(content)) > maxFileSizeBytes {
			return nil, huma.Error413RequestEntityTooLarge(limitMessage)
		}
		uploads[index] = content
	}
	return uploads, nil
}

func WorkspaceMultipartRequestBody(manifestDescription string) *huma.RequestBody {
	return &huma.RequestBody{Content: map[string]*huma.MediaType{"multipart/form-data": {Schema: &huma.Schema{Type: "object", Properties: map[string]*huma.Schema{
		"manifest": {Type: "string", Description: manifestDescription},
		"files":    {Type: "array", Items: &huma.Schema{Type: "string", Format: "binary"}},
	}, Required: []string{"manifest"}}}}}
}

func RegisterSecured[I, O any](
	api huma.API,
	op huma.Operation,
	permission string,
	handler func(context.Context, *I) (*O, error),
) {
	op.Security = DefaultOperationSecurity()
	middleware.RegisterWithPermission(api, op, permission, handler)
}

func Operation(operationID, method, path, summary, description string, tags ...string) huma.Operation {
	return huma.Operation{
		OperationID: operationID,
		Method:      method,
		Path:        path,
		Summary:     summary,
		Description: description,
		Tags:        tags,
	}
}

func CurrentActor(ctx context.Context) types.Actor {
	currentUser, _ := CurrentUserFromContext(ctx)
	return kit.FromPtr(currentUser)
}

func MapOneAPIResponse[S, D any](source S, mappingMessage func(error) string) (types.ApiResponse[D], error) {
	out, err := mapping.MapOne[S, D](source)
	if err != nil {
		return types.ApiResponse[D]{}, huma.Error500InternalServerError(mappingMessage(err))
	}

	return types.ApiResponse[D]{
		Success: true,
		Data:    out,
	}, nil
}

func DefaultOperationSecurity() []map[string][]string {
	return []map[string][]string{
		{"BearerAuth": {}},
		{"ApiKeyAuth": {}},
	}
}

func SessionMetaFromContext(ctx context.Context, userAgent string) types.SessionMeta {
	return types.SessionMeta{
		UserAgent: userAgent,
		IPAddress: middleware.GetRemoteAddrFromContext(ctx),
	}
}

func DownloadResponse(reader io.ReadCloser, size int64, filename string) *huma.StreamResponse {
	return &huma.StreamResponse{Body: func(ctx huma.Context) {
		defer func() { _ = reader.Close() }()
		ctx.SetHeader("Content-Type", "application/octet-stream")
		ctx.SetHeader("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
		if size >= 0 {
			ctx.SetHeader("Content-Length", strconv.FormatInt(size, 10))
		}
		_, _ = io.Copy(ctx.BodyWriter(), reader)
	}}
}

func FeatureDisabledError(id types.FeatureID) *types.FeatureDisabledError {
	return &types.FeatureDisabledError{
		Status:  http.StatusForbidden,
		Title:   http.StatusText(http.StatusForbidden),
		Detail:  fmt.Sprintf("feature %s is disabled", id),
		Code:    string(common.APIErrorCodeFeatureDisabled),
		Feature: id,
	}
}
