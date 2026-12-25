package cli

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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

func TestRunHealthCommandTLS(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer s.Close()

	_, port, err := net.SplitHostPort(s.Listener.Addr().String())
	require.NoError(t, err)

	require.NoError(t, runHealthCommand(t.Context(), &config.Config{Port: port, TLSEnabled: true}, time.Hour))
}
