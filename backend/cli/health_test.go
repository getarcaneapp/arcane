package cli

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/arcane/v3/internal/config"
)

func TestBuildHealthURLInternalDefaults(t *testing.T) {
	t.Run("default_port", func(t *testing.T) {
		cfg := &config.Config{}
		healthURL, err := buildHealthURL(cfg)

		require.NoError(t, err,
			"build health URL failed: %v", err)

		require.True(t, strings.HasPrefix(healthURL, "http://127.0.0.1:3552"),
			"unexpected health URL: %s", healthURL)

		require.True(t, strings.HasSuffix(healthURL, "/api/health"),
			"expected health URL path /api/health, got: %s", healthURL)
	})

	t.Run("explicit_port", func(t *testing.T) {
		cfg := &config.Config{Port: "8443"}
		healthURL, err := buildHealthURL(cfg)

		require.NoError(t, err,
			"build health URL failed: %v", err)

		require.True(t, strings.HasPrefix(healthURL, "http://127.0.0.1:8443"),
			"unexpected health URL: %s", healthURL)
	})

	t.Run("tls_enabled", func(t *testing.T) {
		healthURL, err := buildHealthURL(&config.Config{TLSEnabled: true})

		require.NoError(t, err)
		require.Equal(t, "https://127.0.0.1:3552/api/health", healthURL)
	})
}

func TestBuildHealthURLInternalInvalidPort(t *testing.T) {
	cfg := &config.Config{Port: "invalid-port"}
	_, err := buildHealthURL(cfg)

	require.Error(t, err,
		"expected invalid health URL port to fail")
}

func TestRunHealthCommand(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !assert.Equal(t, http.MethodHead, r.Method,
			"expected HEAD request, got: %s", r.Method) {
			return
		}
		if !assert.Equal(t, "/api/health", r.URL.Path,
			"unexpected path: %s", r.URL.Path) {
			return
		}

		w.WriteHeader(http.StatusOK)
	}))
	defer s.Close()

	_, port, ok := strings.Cut(strings.TrimPrefix(s.URL, "http://"), ":")

	require.True(t, ok,
		"failed to parse port from %s", s.URL)

	if strings.Contains(port, "/") {
		port = strings.SplitN(port, "/", 2)[0]
	}
	{
		_, err := strconv.Atoi(port)
		require.NoError(t, err,
			"invalid port in test server URL %q: %v", s.URL, err)
	}

	cfg := &config.Config{Port: port}
	{
		err := runHealthCommand(t.Context(), cfg, 2*time.Second)
		require.NoError(t, err,
			"health command failed: %v", err)
	}
}

func TestRunHealthCommandTLS(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer s.Close()

	_, port, err := net.SplitHostPort(s.Listener.Addr().String())
	require.NoError(t, err)

	require.NoError(t, runHealthCommand(t.Context(), &config.Config{Port: port, TLSEnabled: true}, 2*time.Second))
}

func TestRunHealthCommandInternalNon2xx(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer s.Close()

	_, port, ok := strings.Cut(strings.TrimPrefix(s.URL, "http://"), ":")

	require.True(t, ok,
		"failed to parse port from %s", s.URL)

	if strings.Contains(port, "/") {
		port = strings.SplitN(port, "/", 2)[0]
	}

	cfg := &config.Config{Port: port}
	err := runHealthCommand(t.Context(), cfg, 2*time.Second)

	require.Error(t, err,
		"expected non-2xx response to fail")

	require.Contains(t, err.Error(), "health check failed with status",
		"unexpected error: %v", err)
}

func TestRunHealthCommandInternalConnectionFailure(t *testing.T) {
	err := runHealthCommand(t.Context(), &config.Config{Port: "1"}, 200*time.Millisecond)

	require.Error(t, err,
		"expected connection failure")
}
