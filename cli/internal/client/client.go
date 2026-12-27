package client

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	charmLog "charm.land/log/v2"
	"github.com/coder/websocket"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/config"
	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/internal/runstate"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	StatusError struct {
		Body       string
		StatusCode int
	}

	Client struct {
		baseURLParsed *url.URL
		httpClient    *http.Client
		baseURL       string
		apiKey        string
		jwtToken      string
		refreshToken  string
		envID         string
		maxAttempts   int
		baseBackoff   time.Duration
		maxBackoff    time.Duration
	}
)

const (
	headerAPIKey   = "X-Api-Key" // #nosec G101 -- HTTP header name, not a credential
	defaultTimeout = 10 * time.Minute
	defaultEnvID   = "0"
	maxErrorBody   = 4096
	streamLimit    = 16 << 20
)

var retryableStatusCodes = map[int]struct{}{
	http.StatusTooManyRequests:    {},
	http.StatusBadGateway:         {},
	http.StatusServiceUnavailable: {},
	http.StatusGatewayTimeout:     {},
}

func (e *StatusError) Error() string {
	body := strings.TrimSpace(e.Body)
	var problem struct {
		Detail string `json:"detail"`
		Error  string `json:"error"`
		Data   struct {
			Error string `json:"error"`
		} `json:"data"`
		Errors []struct {
			Message  string `json:"message"`
			Location string `json:"location"`
		} `json:"errors"`
	}
	message := body
	if json.Unmarshal([]byte(body), &problem) == nil {
		message = cmp.Or(problem.Detail, problem.Error, problem.Data.Error, body)
		for _, item := range problem.Errors {
			if item.Message != "" && !strings.Contains(message, item.Message) {
				location := strings.TrimPrefix(item.Location, "body.")
				message += "\n" + kit.Ternary(location != "", location+": ", "") + item.Message
			}
		}
	}
	return fmt.Sprintf("request failed with status %d: %s", e.StatusCode, cmp.Or(message, http.StatusText(e.StatusCode)))
}

func New(cfg *clitypes.Config) (*Client, error) {
	cfg = cfg.Clone()
	if token := strings.TrimSpace(os.Getenv("ARCANE_TOKEN")); token != "" {
		cfg.JWTToken = token
		cfg.APIKey = ""
		cfg.RefreshToken = ""
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	c, err := NewUnauthenticated(cfg)
	if err != nil {
		return nil, err
	}
	c.apiKey = cfg.APIKey
	c.jwtToken = cfg.JWTToken
	c.refreshToken = cfg.RefreshToken
	return c, nil
}

func NewUnauthenticated(cfg *clitypes.Config) (*Client, error) {
	cfg = cfg.Clone()
	if strings.TrimSpace(os.Getenv("ARCANE_TOKEN")) != "" {
		cfg.RefreshToken = ""
	}
	if err := cfg.ValidateServerURL(); err != nil {
		return nil, err
	}
	parsedURL, err := url.Parse(cfg.ServerURL)
	if err != nil {
		return nil, fmt.Errorf("invalid server_url: %w", err)
	}

	httpClient := &http.Client{Timeout: defaultTimeout}
	if transport, ok := http.DefaultTransport.(*http.Transport); ok {
		httpClient.Transport = transport.Clone()
	}

	return &Client{
		baseURL:       cfg.ServerURL,
		baseURLParsed: parsedURL,
		envID:         defaultEnvID,
		refreshToken:  cfg.RefreshToken,
		httpClient:    httpClient,
		maxAttempts:   3,
		baseBackoff:   150 * time.Millisecond,
		maxBackoff:    2 * time.Second,
	}, nil
}

func NewFromConfig(ctx context.Context) (*Client, error) {
	if err := config.RequireFile(); err != nil {
		return nil, err
	}
	cfg, err := config.Load(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}
	c, err := New(cfg)
	if err != nil {
		return nil, err
	}
	state := runstate.Get()
	c.SetEnvironment(cmp.Or(strings.TrimSpace(state.EnvOverride), defaultEnvID))
	if state.RequestTimeout > 0 {
		c.SetTimeout(state.RequestTimeout)
	}
	return c, nil
}

func NewFromConfigUnauthenticated(ctx context.Context) (*Client, error) {
	cfg, err := config.Load(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}
	c, err := NewUnauthenticated(cfg)
	if err != nil {
		return nil, err
	}
	state := runstate.Get()
	c.SetEnvironment(cmp.Or(strings.TrimSpace(state.EnvOverride), defaultEnvID))
	if state.RequestTimeout > 0 {
		c.SetTimeout(state.RequestTimeout)
	}
	return c, nil
}

func (c *Client) SetEnvironment(envID string) {
	c.envID = envID
}

func (c *Client) SetTimeout(timeout time.Duration) {
	c.httpClient.Timeout = timeout
}

func (c *Client) SetRetryPolicy(maxAttempts int, baseBackoff, maxBackoff time.Duration) {
	c.maxAttempts = max(maxAttempts, 1)
	c.baseBackoff = baseBackoff
	c.maxBackoff = maxBackoff
}

func (c *Client) EnvID() string {
	return c.envID
}

func (c *Client) Request(ctx context.Context, method, path string, body any, headers ...http.Header) (*http.Response, error) {
	loading := output.StartLoading(ctx)
	defer loading.Stop()
	fullURL, err := c.resolveURL(path)
	if err != nil {
		return nil, err
	}

	var bodyBytes []byte
	if body != nil {
		switch v := body.(type) {
		case []byte:
			bodyBytes = v
		case jsontext.Value:
			bodyBytes = v
		case io.Reader:
			// Streaming bodies cannot be replayed, so skip auto-refresh.
			req, newRequestWithContextErr := http.NewRequestWithContext(ctx, method, fullURL, v)
			if newRequestWithContextErr != nil {
				return nil, fmt.Errorf("failed to create request: %w", newRequestWithContextErr)
			}
			c.applyAuth(req)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json")
			for _, values := range headers {
				maps.Copy(req.Header, values.Clone())
			}

			start := time.Now()
			charmLog.Default().Debug("Sending request", "method", method, "url", loggedURL(fullURL), "env_id", c.envID, "streaming_body", true)
			resp, doErr := c.httpClient.Do(req)
			if doErr != nil {
				charmLog.Default().Debug("Request failed", "method", method, "url", loggedURL(fullURL), "env_id", c.envID, "duration", time.Since(start).String(), "error", c.requestError(doErr))
				return nil, c.requestError(doErr)
			}
			charmLog.Default().Debug("Response received", "method", method, "url", loggedURL(fullURL), "env_id", c.envID, "status", resp.Status, "duration", time.Since(start).String())
			return resp, nil
		default:
			jsonBody, marshalErr := json.Marshal(body)
			if marshalErr != nil {
				return nil, fmt.Errorf("failed to marshal request body: %w", marshalErr)
			}
			bodyBytes = jsonBody
		}
	}

	return c.doRequest(ctx, method, fullURL, bodyBytes, true, headers...)
}

func (c *Client) RequestRaw(ctx context.Context, method, path string, body io.Reader, headers map[string]string) (*http.Response, error) {
	loading := output.StartLoading(ctx)
	defer loading.Stop()
	fullURL, err := c.resolveURL(path)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, method, fullURL, body)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	c.applyAuth(req)
	req.Header.Set("Accept", "application/json")

	for k, v := range headers {
		req.Header.Set(k, v)
	}

	start := time.Now()
	charmLog.Default().Debug("Sending raw request", "method", method, "url", loggedURL(fullURL), "env_id", c.envID)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		charmLog.Default().Debug("Raw request failed", "method", method, "url", loggedURL(fullURL), "env_id", c.envID, "duration", time.Since(start).String(), "error", c.requestError(err))
		return nil, c.requestError(err)
	}
	charmLog.Default().Debug("Raw response received", "method", method, "url", loggedURL(fullURL), "env_id", c.envID, "status", resp.Status, "duration", time.Since(start).String())

	return resp, nil
}

func (c *Client) DialWebSocket(ctx context.Context, path string, query url.Values) (*websocket.Conn, error) {
	loading := output.StartLoading(ctx)
	defer loading.Stop()
	fullURL, err := c.resolveURL(path)
	if err != nil {
		return nil, err
	}
	if len(query) > 0 {
		fullURL += "?" + query.Encode()
	}

	for refreshed := false; ; refreshed = true {
		handshake := &http.Request{Header: http.Header{}}
		c.applyAuth(handshake)
		charmLog.Default().Debug("Opening stream", "url", loggedURL(fullURL), "env_id", c.envID)
		conn, resp, dialErr := websocket.Dial(ctx, fullURL, &websocket.DialOptions{
			HTTPClient: c.httpClient,
			HTTPHeader: handshake.Header,
		})
		if dialErr == nil {
			conn.SetReadLimit(streamLimit)
			return conn, nil
		}
		if resp == nil {
			return nil, fmt.Errorf("failed to open stream: %w", dialErr)
		}
		if resp.StatusCode == http.StatusUnauthorized && !refreshed && c.jwtToken != "" && c.refreshToken != "" {
			if refreshErr := c.refreshAccessToken(ctx); refreshErr != nil {
				return nil, refreshErr
			}
			continue
		}
		body, _ := io.ReadAll(resp.Body)
		return nil, &StatusError{StatusCode: resp.StatusCode, Body: strings.TrimSpace(string(body))}
	}
}

func (c *Client) resolveURL(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("invalid path: empty")
	}
	if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		if _, err := url.Parse(path); err != nil {
			return "", fmt.Errorf("invalid path: %w", err)
		}
		return path, nil
	}
	rel, err := url.Parse(path)
	if err != nil {
		return "", fmt.Errorf("invalid path: %w", err)
	}
	if c.baseURLParsed == nil {
		return "", errors.New("invalid base URL")
	}
	return c.baseURLParsed.ResolveReference(rel).String(), nil
}

func (c *Client) doRequest(ctx context.Context, method, fullURL string, bodyBytes []byte, allowRefresh bool, headers ...http.Header) (*http.Response, error) {
	attempts := max(c.maxAttempts, 1)

	for attempt := 1; attempt <= attempts; attempt++ {
		var bodyReader io.Reader
		if bodyBytes != nil {
			bodyReader = bytes.NewReader(bodyBytes)
		}

		req, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
		if err != nil {
			return nil, fmt.Errorf("failed to create request: %w", err)
		}

		c.applyAuth(req)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		for _, values := range headers {
			maps.Copy(req.Header, values.Clone())
		}

		start := time.Now()
		charmLog.Default().Debug("Sending request", "method", method, "url", loggedURL(fullURL), "env_id", c.envID, "attempt", attempt, "max_attempts", attempts, "body_bytes", len(bodyBytes))
		resp, err := c.httpClient.Do(req)
		if err != nil {
			charmLog.Default().Debug("Request failed", "method", method, "url", loggedURL(fullURL), "env_id", c.envID, "attempt", attempt, "duration", time.Since(start).String(), "error", c.requestError(err))
			if attempt < attempts && c.shouldRetry(method, 0, err) {
				charmLog.Default().Debug("Retrying request after transport error", "method", method, "url", loggedURL(fullURL), "env_id", c.envID, "attempt", attempt, "max_attempts", attempts)
				if backoffErr := c.waitRetry(ctx, attempt); backoffErr != nil {
					return nil, backoffErr
				}
				continue
			}
			return nil, c.requestError(err)
		}
		charmLog.Default().Debug("Response received", "method", method, "url", loggedURL(fullURL), "env_id", c.envID, "attempt", attempt, "status", resp.Status, "duration", time.Since(start).String())

		if resp.StatusCode == http.StatusUnauthorized && allowRefresh && c.jwtToken != "" && c.refreshToken != "" {
			charmLog.Default().Debug("Refreshing access token after unauthorized response", "method", method, "url", loggedURL(fullURL), "env_id", c.envID, "attempt", attempt)
			_ = resp.Body.Close()
			if refreshAccessTokenErr := c.refreshAccessToken(ctx); refreshAccessTokenErr != nil {
				return nil, refreshAccessTokenErr
			}
			allowRefresh = false
			continue
		}

		if attempt < attempts && c.shouldRetry(method, resp.StatusCode, nil) {
			charmLog.Default().Debug("Retrying request after retryable status",
				"method", method, "url", loggedURL(fullURL), "env_id", c.envID, "attempt", attempt, "max_attempts", attempts, "status", resp.Status)
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBody))
			_ = resp.Body.Close()
			if backoffErr := c.waitRetry(ctx, attempt); backoffErr != nil {
				return nil, backoffErr
			}
			continue
		}

		return resp, nil
	}

	return nil, fmt.Errorf("request failed after %d attempts", attempts)
}

func loggedURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "invalid URL"
	}
	logged := *parsed
	logged.RawQuery, logged.Fragment = "", ""
	if prefix, _, found := strings.Cut(parsed.Path, clitypes.WebhookTrigger("")); found {
		logged.Path, logged.RawPath = prefix+clitypes.WebhookTrigger("xxxxx"), ""
	}
	return logged.Redacted()
}

func (c *Client) requestError(err error) error {
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		err = urlErr.Err
	}
	return fmt.Errorf("request to %s failed: %w", c.baseURLParsed.Redacted(), err)
}

func (c *Client) shouldRetry(method string, status int, err error) bool {
	if !slices.Contains([]string{http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodPut, http.MethodDelete}, method) {
		return false
	}
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return false
		}
		lowerErr := strings.ToLower(err.Error())
		if strings.Contains(lowerErr, "context canceled") || strings.Contains(lowerErr, "deadline exceeded") {
			return false
		}

		if netErr, ok := errors.AsType[net.Error](err); ok {
			return netErr.Timeout()
		}
		return true
	}
	_, ok := retryableStatusCodes[status]
	return ok
}

func (c *Client) waitRetry(ctx context.Context, attempt int) error {
	delay := c.baseBackoff
	if delay <= 0 {
		delay = 150 * time.Millisecond
	}
	for i := 1; i < attempt; i++ {
		delay *= 2
	}
	if c.maxBackoff > 0 {
		delay = min(delay, c.maxBackoff)
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (c *Client) applyAuth(req *http.Request) {
	if c.jwtToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.jwtToken)
		return
	}
	if c.apiKey != "" {
		req.Header.Set(headerAPIKey, c.apiKey)
	}
}

func (c *Client) refreshAccessToken(ctx context.Context) error {
	if c.refreshToken == "" {
		return errors.New("refresh token not configured; run `arcane-cli auth login`")
	}

	bodyBytes, err := json.Marshal(map[string]string{"refreshToken": c.refreshToken})
	if err != nil {
		return fmt.Errorf("failed to marshal refresh request: %w", err)
	}

	if c.baseURLParsed == nil {
		return errors.New("invalid base URL")
	}
	refreshURL := c.baseURLParsed.ResolveReference(&url.URL{Path: clitypes.AuthRefresh()}).String()
	charmLog.Default().Debug("Sending token refresh request", "url", loggedURL(refreshURL))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, refreshURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return fmt.Errorf("failed to create refresh request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	start := time.Now()
	resp, err := c.httpClient.Do(req)
	if err != nil {
		charmLog.Default().Debug("Token refresh request failed", "url", loggedURL(refreshURL), "duration", time.Since(start).String(), "error", c.requestError(err))
		return fmt.Errorf("token refresh failed: %w", c.requestError(err))
	}
	defer func() { _ = resp.Body.Close() }()
	charmLog.Default().Debug("Token refresh response received", "url", loggedURL(refreshURL), "status", resp.Status, "duration", time.Since(start).String())

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read refresh response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("token refresh failed: %w", &StatusError{StatusCode: resp.StatusCode, Body: string(respBody)})
	}

	var result types.ApiResponse[types.TokenRefreshResponse]
	if unmarshalErr := json.Unmarshal(respBody, &result); unmarshalErr != nil {
		return fmt.Errorf("failed to parse refresh response: %w", unmarshalErr)
	}
	if !result.Success || result.Data.Token == "" {
		return errors.New("token refresh failed: unexpected response from server")
	}

	newRefresh := cmp.Or(result.Data.RefreshToken, c.refreshToken)

	c.jwtToken = result.Data.Token
	c.refreshToken = newRefresh
	charmLog.Default().Debug("Access token refreshed successfully")

	cfg, err := config.Load(ctx)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}
	cfg.JWTToken = result.Data.Token
	cfg.APIKey = ""
	cfg.RefreshToken = newRefresh
	if saveErr := config.SaveTokens(ctx, cfg); saveErr != nil {
		return fmt.Errorf("failed to save refreshed token: %w", saveErr)
	}

	return nil
}

func (c *Client) DoJSON[T any](ctx context.Context, method, path string, body any, headers ...http.Header) (T, error) {
	loading := output.StartLoading(ctx)
	defer loading.Stop()
	var out T
	resp, err := c.Request(ctx, method, path, body, headers...)
	if err != nil {
		return out, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		return out, &StatusError{StatusCode: resp.StatusCode, Body: strings.TrimSpace(string(b))}
	}

	if unmarshalReadErr := json.UnmarshalRead(resp.Body, &out); unmarshalReadErr != nil {
		return out, fmt.Errorf("failed to decode response: %w", unmarshalReadErr)
	}
	return out, nil
}

func (c *Client) DoEnvelope[T any](ctx context.Context, method, path string, body any) (*types.ApiResponse[T], error) {
	loading := output.StartLoading(ctx)
	defer loading.Stop()
	resp, err := c.Request(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	return decodeResponseStrict[T](resp)
}

func (c *Client) GetJSON[T any](ctx context.Context, path string) (*types.ApiResponse[T], error) {
	return c.DoEnvelope[T](ctx, http.MethodGet, path, nil)
}

func (c *Client) PostJSON[T any](ctx context.Context, path string, body any) (*types.ApiResponse[T], error) {
	return c.DoEnvelope[T](ctx, http.MethodPost, path, body)
}

func (c *Client) DoRaw(ctx context.Context, method, path string, body any) ([]byte, error) {
	loading := output.StartLoading(ctx)
	defer loading.Stop()
	resp, err := c.Request(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		return nil, &StatusError{StatusCode: resp.StatusCode, Body: strings.TrimSpace(string(b))}
	}

	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}
	return b, nil
}

func decodeResponseStrict[T any](resp *http.Response) (*types.ApiResponse[T], error) {
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		return nil, &StatusError{StatusCode: resp.StatusCode, Body: strings.TrimSpace(string(body))}
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	var result struct {
		types.ErrorResponse
		types.ApiResponse[T]
	}
	if unmarshalErr := json.Unmarshal(body, &result); unmarshalErr != nil {
		return nil, fmt.Errorf("failed to decode response (body: %s): %w", string(body), unmarshalErr)
	}

	if !result.Success {
		if strings.TrimSpace(result.Error) != "" {
			return &result.ApiResponse, fmt.Errorf("API error: %s", result.Error)
		}
		return &result.ApiResponse, errors.New("API error: request was not successful")
	}

	return &result.ApiResponse, nil
}

func (c *Client) TestConnection(ctx context.Context) error {
	if _, err := c.DoRaw(ctx, http.MethodGet, clitypes.VersionEndpoint, nil); err != nil {
		return err
	}
	if _, err := c.DoRaw(ctx, http.MethodGet, clitypes.AuthMe(), nil); err != nil {
		return fmt.Errorf("the server did not accept your credentials: %w", err)
	}
	return nil
}
