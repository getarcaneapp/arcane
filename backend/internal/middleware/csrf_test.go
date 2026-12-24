package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-openapi/testify/v2/require"
	"github.com/labstack/echo/v5"

	"getarcane.dev/arcane/v3/internal/config"
)

func newCSRFTestRouter() *echo.Echo {
	cfg := &config.Config{Environment: "production", AppUrl: "https://arcane.example.com"}
	router := echo.New()
	router.Use(NewCSRFMiddleware(cfg).Add())
	router.POST("/api/test", func(c *echo.Context) error { return c.NoContent(http.StatusOK) })
	router.POST("/api/webhooks/trigger/:token", func(c *echo.Context) error { return c.NoContent(http.StatusOK) })
	return router
}

func TestCSRF_BlocksCrossSiteStateChange(t *testing.T) {
	router := newCSRFTestRouter()
	req := httptest.NewRequest(http.MethodPost, "/api/test", http.NoBody)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Origin", "https://evil.example.com")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusForbidden, rec.Code)
}

// Public webhook trigger authenticates via its path token, not the session cookie,
// and may receive an Origin header from an external caller; it must be bypassed.
func TestCSRF_AllowsPublicBypassPaths(t *testing.T) {
	router := newCSRFTestRouter()
	req := httptest.NewRequest(http.MethodPost, "/api/webhooks/trigger/abc", http.NoBody)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Origin", "https://ci.example.com")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
}
