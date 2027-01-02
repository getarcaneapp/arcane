package cookie

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func TestSecureCookieFromRequest(t *testing.T) {
	t.Run("plain http returns false", func(t *testing.T) {
		req := httptest.NewRequest("GET", "http://example.com/", http.NoBody)
		assert.False(t, SecureCookieFromRequest(req))
	})

	t.Run("X-Forwarded-Proto https is not trusted directly", func(t *testing.T) {
		req := httptest.NewRequest("GET", "http://example.com/", http.NoBody)
		req.Header.Set("X-Forwarded-Proto", "https")
		assert.False(t, SecureCookieFromRequest(req))
	})

	t.Run("secure cookie context returns true", func(t *testing.T) {
		req := httptest.NewRequest("GET", "http://example.com/", http.NoBody)
		req = req.WithContext(context.WithValue(t.Context(), SecureCookieContextKey{}, true))
		assert.True(t, SecureCookieFromRequest(req))
	})
}

func TestBuildTokenCookieStringFor(t *testing.T) {
	t.Run("secure uses host-prefixed secure cookie", func(t *testing.T) {
		headers := BuildTokenCookieStringFor(60, "abc", true)
		headerBytes := 0
		for _, header := range headers {
			headerBytes += len("Set-Cookie: ") + len(header) + len("\r\n")
		}

		cookies := readSetCookieHeaders(t, headers...)
		require.Len(t, cookies, tokenCookieMaxChunks)
		require.Less(t, headerBytes, 1024)
		assert.Equal(t, TokenCookieName, cookies[0].Name)
		assert.Equal(t, "abc", cookies[0].Value)
		assert.True(t, cookies[0].Secure)
		for _, clear := range cookies[1:] {
			assert.Equal(t, -1, clear.MaxAge)
		}
	})

	t.Run("insecure uses fallback cookie", func(t *testing.T) {
		headers := BuildTokenCookieStringFor(60, "abc", false)

		cookies := readSetCookieHeaders(t, headers...)
		require.Len(t, cookies, tokenCookieMaxChunks)
		assert.Equal(t, InsecureTokenCookieName, cookies[0].Name)
		assert.False(t, cookies[0].Secure)
	})

	t.Run("large token chunks and reassembles", func(t *testing.T) {
		token := strings.Repeat("a", tokenCookieChunkSize) + strings.Repeat("b", tokenCookieChunkSize) + "tail"
		headers := BuildTokenCookieStringFor(60, token, true)

		req := httptest.NewRequest("GET", "https://example.com/", http.NoBody)
		for _, c := range readSetCookieHeaders(t, headers...) {
			if c.MaxAge >= 0 {
				req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
			}
		}

		got, err := GetTokenCookie(req)
		require.NoError(t, err)
		assert.Equal(t, token, got)
	})
}

func TestBuildClearTokenCookieStringsFor(t *testing.T) {
	t.Run("secure clears fallback and host-prefixed cookies", func(t *testing.T) {
		headers := BuildClearTokenCookieStringsFor(true)

		require.Len(t, headers, 2*tokenCookieMaxChunks)
		assert.Equal(t, InsecureTokenCookieName, readSetCookieHeaders(t, headers[0])[0].Name)
		secureCookie := readSetCookieHeaders(t, headers[1])[0]
		assert.Equal(t, TokenCookieName, secureCookie.Name)
		assert.True(t, secureCookie.Secure)
	})

	t.Run("insecure clears only fallback cookie", func(t *testing.T) {
		headers := BuildClearTokenCookieStringsFor(false)

		require.Len(t, headers, tokenCookieMaxChunks)
		clearCookie := readSetCookieHeaders(t, headers[0])[0]
		assert.Equal(t, InsecureTokenCookieName, clearCookie.Name)
		assert.False(t, clearCookie.Secure)
	})
}

func TestGetTokenCookieDuplicateNames(t *testing.T) {
	t.Run("uses first cookie value like http.Request.Cookie", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "https://example.com/", http.NoBody)
		req.Header.Set("Cookie", "__Host-token=first; __Host-token.1=part2; __Host-token=stale; __Host-token.1=stale2")

		got, err := GetTokenCookie(req)
		require.NoError(t, err)
		assert.Equal(t, "firstpart2", got)
	})
}

func TestClearTokenCookieExtraChunks(t *testing.T) {
	t.Run("clears chunks beyond default max on secure request", func(t *testing.T) {
		token := strings.Repeat("a", tokenCookieChunkSize*5) + "tail"
		setHeaders := BuildTokenCookieStringFor(60, token, true)

		req := httptest.NewRequest(http.MethodPost, "https://example.com/logout", http.NoBody)
		for _, c := range readSetCookieHeaders(t, setHeaders...) {
			req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
		}
		req.AddCookie(&http.Cookie{Name: "token.4", Value: "old-insecure"})
		req.AddCookie(&http.Cookie{Name: "token.4", Value: "dup-insecure"})
		req.AddCookie(&http.Cookie{Name: "token.notanumber", Value: "ignore"})
		req.AddCookie(&http.Cookie{Name: "token.04", Value: "ignore"})
		req.AddCookie(&http.Cookie{Name: "other.5", Value: "ignore"})

		rec := httptest.NewRecorder()
		ClearTokenCookie(rec, req)

		cleared := readSetCookieHeaders(t, rec.Header().Values("Set-Cookie")...)
		clearedNames := make([]string, 0, len(cleared))
		for _, c := range cleared {
			assert.Equal(t, -1, c.MaxAge)
			clearedNames = append(clearedNames, c.Name)
		}
		assert.Contains(t, clearedNames, "__Host-token.4")
		assert.Contains(t, clearedNames, "__Host-token.5")
		assert.Contains(t, clearedNames, "token.4")
		assert.NotContains(t, clearedNames, "token.notanumber")
		assert.NotContains(t, clearedNames, "token.04")
		assert.NotContains(t, clearedNames, "other.5")
		assert.Len(t, clearedNames, 2*tokenCookieMaxChunks+3)
	})

	t.Run("insecure request clears extra insecure chunks only", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "http://example.com/logout", http.NoBody)
		req.AddCookie(&http.Cookie{Name: "token.4", Value: "extra"})
		req.AddCookie(&http.Cookie{Name: "__Host-token.4", Value: "secure-extra"})

		rec := httptest.NewRecorder()
		ClearTokenCookie(rec, req)

		cleared := readSetCookieHeaders(t, rec.Header().Values("Set-Cookie")...)
		clearedNames := make([]string, 0, len(cleared))
		for _, c := range cleared {
			assert.Equal(t, -1, c.MaxAge)
			assert.False(t, c.Secure)
			clearedNames = append(clearedNames, c.Name)
		}
		assert.Contains(t, clearedNames, "token.4")
		assert.NotContains(t, clearedNames, "__Host-token.4")
		assert.Len(t, clearedNames, tokenCookieMaxChunks+1)
	})
}

func readSetCookieHeaders(t *testing.T, headers ...string) []*http.Cookie {
	t.Helper()

	resp := &http.Response{
		Header: http.Header{
			"Set-Cookie": headers,
		},
	}
	for _, header := range headers {
		require.NotContains(t, strings.ToLower(header), "samesite=none")
	}
	return resp.Cookies()
}
