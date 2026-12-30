package httpx

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	kit "kit.getarcane.app"
	"kit.getarcane.app/concurrency"

	"getarcane.dev/types/v3"
)

type (
	EnvironmentResolver func(ctx context.Context, id string) (types.EnvironmentRef, error)

	EnvironmentScope struct {
		Handler http.Handler  // the Echo instance, for in-process re-dispatch
		Request *http.Request // clone of the outer request captured before auth; carries no scope
		Resolve EnvironmentResolver
		writer  *BoundedResponseWriter
		Path    string
		IDs     []string
		Body    []byte
		Timeout time.Duration // optional per-environment timeout; defaults to environmentRequestTimeout
	}

	EnvironmentResult[R any] struct {
		Value       R
		Environment types.EnvironmentRef
	}

	EnvironmentCollection[R any] struct {
		Results  []EnvironmentResult[R]
		Failures []types.EnvironmentFailure
	}

	environmentScopeKey struct{}

	EnvironmentParentUserKey struct{}

	environmentOutcome[R any] struct {
		value R
		err   error
	}

	// BoundedResponseWriter captures an in-process HTTP response up to Limit bytes.
	BoundedResponseWriter struct {
		Headers  http.Header
		sink     *io.PipeWriter
		idle     *time.Timer
		Body     bytes.Buffer
		Limit    int
		Status   int
		Overflow bool
	}
)

const (
	environmentsPathPrefix    = "/api/agents/"
	environmentRequestTimeout = 20 * time.Second
	environmentResponseLimit  = 64 << 20
	EnvironmentConcurrency    = 32
	FailedEnvironmentsHeader  = "X-Arcane-Failed-Environments"
)

var errResponseTooLarge = errors.New("response too large")

func WithEnvironmentScope(ctx context.Context, scope *EnvironmentScope) context.Context {
	return context.WithValue(ctx, environmentScopeKey{}, scope)
}

func EnvironmentScopeFromContext(ctx context.Context) (*EnvironmentScope, bool) {
	scope, _ := ctx.Value(environmentScopeKey{}).(*EnvironmentScope)
	return scope, scope != nil
}

func IsEnvironmentFanOutRequest(ctx context.Context) bool {
	_, ok := ctx.Value(environmentScopeKey{}).(*EnvironmentScope)
	return ok
}

func CollectEnvironments[R any](ctx context.Context, overrides url.Values) (EnvironmentCollection[R], error) {
	scope, ok := EnvironmentScopeFromContext(ctx)
	if !ok {
		return EnvironmentCollection[R]{}, errors.New("request has no environment scope")
	}

	collectCtx, cancel := context.WithTimeout(ctx, cmp.Or(scope.Timeout, environmentRequestTimeout))
	defer cancel()
	outcomes := make([]environmentOutcome[R], len(scope.IDs))
	var group errgroup.Group
	group.SetLimit(EnvironmentConcurrency)
	for i, id := range scope.IDs {
		group.Go(func() error {
			value, err := dispatchEnvironment[R](collectCtx, scope, id, overrides)
			outcomes[i] = environmentOutcome[R]{value: value, err: err}
			return nil
		})
	}
	_ = group.Wait()

	results := make([]EnvironmentResult[R], 0, len(scope.IDs))
	var failures []types.EnvironmentFailure
	for i, id := range scope.IDs {
		if outcomes[i].err != nil {
			failures = append(failures, types.EnvironmentFailure{
				Environment: types.EnvironmentRef{ID: id, Name: id},
				Message:     outcomes[i].err.Error(),
			})
			continue
		}
		resolved, err := scope.Resolve(ctx, id)
		results = append(results, EnvironmentResult[R]{
			Environment: kit.Ternary(err == nil, resolved, types.EnvironmentRef{ID: id, Name: id}),
			Value:       outcomes[i].value,
		})
	}
	return EnvironmentCollection[R]{Results: results, Failures: failures}, nil
}

func CollectEnvironmentData[T any](ctx context.Context, overrides url.Values, merge func([]types.EnvironmentData[T]) T) (types.ApiResponse[T], error) {
	collection, err := CollectEnvironments[types.ApiResponse[T]](ctx, overrides)
	if err != nil {
		return types.ApiResponse[T]{}, err
	}
	environments := make([]types.EnvironmentData[T], 0, len(collection.Results))
	for _, result := range collection.Results {
		environments = append(environments, types.EnvironmentData[T]{
			Environment: result.Environment,
			Data:        result.Value.Data,
		})
	}
	return types.ApiResponse[T]{
		Success:            true,
		Data:               merge(environments),
		Environments:       environments,
		FailedEnvironments: collection.Failures,
	}, nil
}

func StreamEnvironment(ctx context.Context, scope *EnvironmentScope, id string) io.Reader {
	ctx, cancel := context.WithCancelCause(ctx)
	reader, sink := io.Pipe()
	context.AfterFunc(ctx, func() {
		_ = sink.CloseWithError(context.Cause(ctx))
	})
	idle := time.AfterFunc(environmentRequestTimeout, func() {
		cancel(errors.New("request timed out"))
	})
	go func() {
		_, err := dispatchEnvironment[struct{}](ctx, &EnvironmentScope{
			Handler: scope.Handler,
			Request: scope.Request,
			Path:    scope.Path,
			Body:    scope.Body,
			writer: &BoundedResponseWriter{
				Headers: make(http.Header),
				Limit:   environmentResponseLimit,
				sink:    sink,
				idle:    idle,
			},
		}, id, nil)
		idle.Stop()
		_ = sink.CloseWithError(cmp.Or(context.Cause(ctx), err))
		cancel(nil)
	}()
	return reader
}

func dispatchEnvironment[R any](ctx context.Context, scope *EnvironmentScope, id string, overrides url.Values) (value R, err error) {
	defer concurrency.RecoverToError(&err, "environment aggregate worker", "environmentId", id)
	rest, ok := strings.CutPrefix(scope.Request.URL.EscapedPath(), environmentsPathPrefix)
	if !ok {
		return value, errors.New("request is not environment-scoped")
	}
	_, suffix, hasSuffix := strings.Cut(rest, "/")
	query := scope.Request.URL.Query()
	for key, values := range overrides {
		if len(values) == 0 {
			query.Del(key)
			continue
		}
		query[key] = slices.Clone(values)
	}
	if query.Get("sort") == "environment" {
		query.Del("sort")
		query.Del("order")
	}
	target, err := url.Parse(environmentsPathPrefix + url.PathEscape(id) + cmp.Or(scope.Path, kit.Ternary(hasSuffix, "/"+suffix, "")) +
		kit.Ternary(len(query) > 0, "?", "") + query.Encode())
	if err != nil {
		return value, fmt.Errorf("invalid environment path: %w", err)
	}
	return DispatchRequest[R](ctx, scope, target)
}

// DispatchRequest serves target in-process as the caller of scope.Request and decodes the JSON response.
func DispatchRequest[R any](ctx context.Context, scope *EnvironmentScope, target *url.URL) (value R, err error) {
	requestCtx, cancel := context.WithCancel(scope.Request.Context())
	defer cancel()
	if deadline, ok := ctx.Deadline(); ok {
		requestCtx, cancel = context.WithDeadline(requestCtx, deadline)
		defer cancel()
	}
	stop := context.AfterFunc(ctx, cancel)
	defer stop()

	header := scope.Request.Header.Clone()
	header.Set("Accept", "application/json")
	header.Del("Accept-Encoding")
	header.Del("If-None-Match")
	header.Del("If-Modified-Since")

	writer := cmp.Or(scope.writer, &BoundedResponseWriter{Headers: make(http.Header), Limit: environmentResponseLimit})
	scope.Handler.ServeHTTP(writer, (&http.Request{
		Method:        scope.Request.Method,
		URL:           target,
		Proto:         scope.Request.Proto,
		ProtoMajor:    scope.Request.ProtoMajor,
		ProtoMinor:    scope.Request.ProtoMinor,
		Header:        header,
		Body:          io.NopCloser(bytes.NewReader(scope.Body)),
		ContentLength: int64(len(scope.Body)),
		Host:          scope.Request.Host,
		RemoteAddr:    scope.Request.RemoteAddr,
		RequestURI:    target.RequestURI(),
		TLS:           scope.Request.TLS,
	}).WithContext(WithEnvironmentScope(context.WithValue(requestCtx, EnvironmentParentUserKey{}, ctx.Value(types.CurrentUserContextKey{})), nil)))
	status := cmp.Or(writer.Status, http.StatusOK)
	switch {
	case writer.Overflow:
		return value, errResponseTooLarge
	case requestCtx.Err() != nil && (writer.Status == 0 || status >= http.StatusMultipleChoices):
		return value, errors.New(kit.Ternary(errors.Is(requestCtx.Err(), context.DeadlineExceeded), "request timed out", "request cancelled"))
	case writer.Headers.Get("Content-Encoding") != "":
		return value, errors.New("unexpected encoded response")
	case status < http.StatusOK || status >= http.StatusMultipleChoices:
		var body struct {
			Detail  string `json:"detail"`
			Title   string `json:"title"`
			Message string `json:"message"`
			Error   string `json:"error"`
			Data    struct {
				Error string `json:"error"`
			} `json:"data"`
		}
		_ = json.Unmarshal(writer.Body.Bytes(), &body)
		return value, errors.New(cmp.Or(body.Detail, body.Title, body.Message, body.Data.Error, body.Error, http.StatusText(status), fmt.Sprintf("status %d", status)))
	case writer.sink != nil:
		return value, nil
	}
	if decodeErr := json.Unmarshal(writer.Body.Bytes(), &value); decodeErr != nil {
		return value, fmt.Errorf("invalid response: %w", decodeErr)
	}
	return value, nil
}

func (w *BoundedResponseWriter) Header() http.Header {
	return w.Headers
}

func (w *BoundedResponseWriter) WriteHeader(status int) {
	w.Status = cmp.Or(w.Status, status)
}

func (w *BoundedResponseWriter) Write(p []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	if w.sink != nil && w.Status < http.StatusMultipleChoices {
		w.idle.Stop()
		defer w.idle.Reset(environmentRequestTimeout)
		return w.sink.Write(p)
	}
	if w.Overflow || w.Body.Len()+len(p) > w.Limit {
		w.Overflow = true
		return 0, errResponseTooLarge
	}
	return w.Body.Write(p)
}

func (w *BoundedResponseWriter) Flush() {}
