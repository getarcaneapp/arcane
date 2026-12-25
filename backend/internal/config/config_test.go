package config

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
)

func TestConfig_DockerSecretsFileSupport(t *testing.T) {
	secretFile := func(t *testing.T, value string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "secret")
		require.NoError(t, os.WriteFile(path, []byte(value), 0o600))
		return path
	}

	t.Run("_FILE takes precedence over direct env var", func(t *testing.T) {
		t.Setenv("ARCANE_ENCRYPTION_KEY", "direct-value-should-be-ignored!!!")
		t.Setenv("ARCANE_ENCRYPTION_KEY__FILE", "")
		t.Setenv("ARCANE_ENCRYPTION_KEY_FILE", secretFile(t, "value-from-file-takes-precedence!!"))

		assert.Equal(t, "value-from-file-takes-precedence!!", mustLoad(t).EncryptionKey)
	})

	t.Run("__FILE takes precedence over _FILE", func(t *testing.T) {
		t.Setenv("ARCANE_AGENT_TOKEN", "")
		t.Setenv("ARCANE_AGENT_TOKEN_FILE", secretFile(t, "single-underscore-value"))
		t.Setenv("ARCANE_AGENT_TOKEN__FILE", secretFile(t, "double-underscore-value\n"))

		assert.Equal(t, "double-underscore-value", mustLoad(t).AgentToken)
	})

	t.Run("Non-sensitive fields do not support _FILE suffix", func(t *testing.T) {
		t.Setenv("ARCANE_PORT", "")
		t.Setenv("ARCANE_PORT_FILE", secretFile(t, "9999"))

		assert.Equal(t, "3552", mustLoad(t).Port)
	})
}

func TestConfig_ValidateRequiresAgentManagerAndToken(t *testing.T) {
	t.Setenv("AGENT_MODE", "")
	t.Setenv("ARCANE_AGENT_MODE", "")
	t.Setenv("ARCANE_AGENT", "true")
	t.Setenv("ARCANE_MANAGER_API_URL", "https://manager.example.com")
	t.Setenv("ARCANE_AGENT_TOKEN", "")

	require.EqualError(t, mustLoad(t).Validate(), "ARCANE_AGENT=true requires ARCANE_AGENT_TOKEN, and ARCANE_MANAGER_API_URL when the token does not carry the manager URL")

	t.Setenv("ARCANE_AGENT_TOKEN", "agent-token")
	require.NoError(t, mustLoad(t).Validate())

	t.Setenv("ARCANE_MANAGER_API_URL", "")
	require.Error(t, mustLoad(t).Validate(), "a token without a manager URL still needs ARCANE_MANAGER_API_URL")

	t.Setenv("ARCANE_AGENT_TOKEN", types.NewEnrollmentToken("https://manager.example.com", "secret"))
	cfg := mustLoad(t)
	require.NoError(t, cfg.Validate())
	require.Equal(t, "https://manager.example.com", cfg.ManagerApiUrl)
}

func TestLoad_ListenWithPort(t *testing.T) {
	t.Setenv("ARCANE_PORT", "3552")

	for _, testCase := range []struct {
		listen   string
		expected string
	}{
		{listen: ":80", expected: ":80"},
		{listen: "0.0.0.0:80", expected: "0.0.0.0:80"},
		{listen: "[::1]:80", expected: "[::1]:80"},
		{listen: "::1", expected: "[::1]:3552"},
		{listen: "127.0.0.1", expected: "127.0.0.1:3552"},
	} {
		t.Setenv("ARCANE_LISTEN", testCase.listen)
		assert.Equal(t, testCase.expected, mustLoad(t).ListenAddr(), testCase.listen)
	}

	t.Setenv("ARCANE_LISTEN", "80")
	_, err := Load()
	require.ErrorContains(t, err, "ARCANE_LISTEN")
}

func TestConfig_GetManagerGRPCAddr(t *testing.T) {
	t.Run("uses manager api url explicit port when present", func(t *testing.T) {
		cfg := &Config{
			ManagerApiUrl: "https://manager.example.com:8443/api",
		}
		assert.Equal(t, "manager.example.com:8443", httpx.ManagerGRPCAddr(cfg.ManagerApiUrl))
	})

	t.Run("defaults to manager api https port when port is not set", func(t *testing.T) {
		cfg := &Config{
			ManagerApiUrl: "https://manager.example.com/api",
		}
		assert.Equal(t, "manager.example.com:443", httpx.ManagerGRPCAddr(cfg.ManagerApiUrl))
	})

	t.Run("defaults to manager api http port when port is not set", func(t *testing.T) {
		cfg := &Config{
			ManagerApiUrl: "http://manager.example.com/api",
		}
		assert.Equal(t, "manager.example.com:80", httpx.ManagerGRPCAddr(cfg.ManagerApiUrl))
	})

	t.Run("supports reverse-proxy path prefixes", func(t *testing.T) {
		cfg := &Config{
			ManagerApiUrl: "https://manager.example.com/arcane/api/",
		}
		assert.Equal(t, "manager.example.com:443", httpx.ManagerGRPCAddr(cfg.ManagerApiUrl))
	})

	t.Run("supports ipv6 hosts behind reverse proxies", func(t *testing.T) {
		cfg := &Config{
			ManagerApiUrl: "https://[2001:db8::1]/arcane/api",
		}
		assert.Equal(t, "[2001:db8::1]:443", httpx.ManagerGRPCAddr(cfg.ManagerApiUrl))
	})

	t.Run("returns empty for invalid manager url", func(t *testing.T) {
		cfg := &Config{
			ManagerApiUrl: "://bad-url",
		}
		assert.Empty(t, httpx.ManagerGRPCAddr(cfg.ManagerApiUrl))
	})
}

func TestConfig_GetManagerBaseURL(t *testing.T) {
	t.Run("strips trailing slash and api suffix", func(t *testing.T) {
		cfg := &Config{
			ManagerApiUrl: "https://manager.example.com/api/",
		}
		assert.Equal(t, "https://manager.example.com", httpx.ManagerBaseURL(cfg.ManagerApiUrl))
	})

	t.Run("keeps reverse-proxy path prefix", func(t *testing.T) {
		cfg := &Config{
			ManagerApiUrl: "https://manager.example.com/arcane/api/",
		}
		assert.Equal(t, "https://manager.example.com/arcane", httpx.ManagerBaseURL(cfg.ManagerApiUrl))
	})
}

func TestConfig_LoadRejectsWeakProductionEncryptionKey(t *testing.T) {
	t.Setenv("ARCANE_ENVIRONMENT", "production")
	t.Setenv("ARCANE_ENCRYPTION_KEY", "short")

	_, err := Load()
	require.ErrorContains(t, err, "ARCANE_ENCRYPTION_KEY")

	t.Setenv("ARCANE_ENCRYPTION_KEY", "hex:abc")
	_, err = Load()
	require.NoError(t, err)

	t.Setenv("ARCANE_ENCRYPTION_KEY", "short")
	t.Setenv("ARCANE_ENVIRONMENT", "development")
	_, err = Load()
	require.NoError(t, err)
}

func TestConfig_ApplyProxyDefaults(t *testing.T) {
	t.Run("loopback ipv4 auto-trusts", func(t *testing.T) {
		cfg := &Config{Listen: "127.0.0.1"}
		applyProxyDefaults(cfg)
		assert.Equal(t, "127.0.0.0/8,::1/128", cfg.TrustedProxies)
	})

	t.Run("loopback ipv6 auto-trusts", func(t *testing.T) {
		cfg := &Config{Listen: "::1"}
		applyProxyDefaults(cfg)
		assert.Equal(t, "127.0.0.0/8,::1/128", cfg.TrustedProxies)
	})

	t.Run("explicit value preserved", func(t *testing.T) {
		cfg := &Config{Listen: "127.0.0.1", TrustedProxies: "10.0.0.0/8"}
		applyProxyDefaults(cfg)
		assert.Equal(t, "10.0.0.0/8", cfg.TrustedProxies)
	})

	t.Run("empty listen is no-op", func(t *testing.T) {
		cfg := &Config{Listen: ""}
		applyProxyDefaults(cfg)
		assert.Empty(t, cfg.TrustedProxies)
	})

	t.Run("public bind is no-op", func(t *testing.T) {
		cfg := &Config{Listen: "0.0.0.0"}
		applyProxyDefaults(cfg)
		assert.Empty(t, cfg.TrustedProxies)
	})
}

func mustLoad(t *testing.T) *Config {
	t.Helper()
	cfg, err := Load()
	require.NoError(t, err)
	return cfg
}

func TestConfig_GetAppURL(t *testing.T) {
	assert.Equal(t, "http://localhost:3552", (&Config{Port: "3552"}).GetAppURL())
	assert.Equal(t, "https://localhost:3552", (&Config{Port: "3552", TLSEnabled: true}).GetAppURL())
	assert.Equal(t, "http://arcane.example.com", (&Config{Port: "3552", TLSEnabled: true, AppUrl: "http://arcane.example.com"}).GetAppURL())

	checkOrigin := httpx.ValidateWebSocketOrigin((&Config{Port: "3552", TLSEnabled: true}).GetAppURL())

	httpsReq := httptest.NewRequest(http.MethodGet, "/ws", http.NoBody)
	httpsReq.Host = "localhost:3552"
	httpsReq.TLS = &tls.ConnectionState{}
	httpsReq.Header.Set("Origin", "https://localhost:3552")
	assert.True(t, checkOrigin(httpsReq))

	httpReq := httptest.NewRequest(http.MethodGet, "/ws", http.NoBody)
	httpReq.Host = "localhost:3552"
	httpReq.TLS = &tls.ConnectionState{}
	httpReq.Header.Set("Origin", "http://localhost:3552")
	assert.False(t, checkOrigin(httpReq))
}
