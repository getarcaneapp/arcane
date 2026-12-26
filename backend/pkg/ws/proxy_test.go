package ws

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func allowAnyOriginForTest(*http.Request) bool { return true }

func TestProxyHTTP_RequiresOriginValidator(t *testing.T) {
	err := ProxyHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", http.NoBody), "ws://127.0.0.1:1", nil, nil, http.DefaultClient)
	require.Error(t, err, "proxy must refuse to upgrade without an origin validator")
}

func TestProxyHTTP_BidirectionalMessages(t *testing.T) {
	remoteServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()

		for {
			mt, msg, readErr := conn.Read(r.Context())
			if readErr != nil {
				return
			}
			if writeErr := conn.Write(r.Context(), mt, append([]byte("echo:"), msg...)); writeErr != nil {
				return
			}
		}
	}))
	defer remoteServer.Close()

	remoteWS := "ws" + strings.TrimPrefix(remoteServer.URL, "http")

	proxyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = ProxyHTTP(w, r, remoteWS, nil, allowAnyOriginForTest, http.DefaultClient)
	}))
	defer proxyServer.Close()

	proxyURL := "ws" + strings.TrimPrefix(proxyServer.URL, "http")
	clientConn, _, err := websocket.Dial(t.Context(), proxyURL, nil)
	require.NoError(t, err)
	defer func() {
		_ = clientConn.CloseNow()
	}()

	testMessages := []string{"hello", "world", "test123"}
	for _, msg := range testMessages {
		writeErr := clientConn.Write(t.Context(), websocket.MessageText, []byte(msg))
		require.NoError(t, writeErr)

		_, received, writeErr := clientConn.Read(t.Context())
		require.NoError(t, writeErr)
		assert.Equal(t, "echo:"+msg, string(received))
	}
}

func TestProxyHTTP_HeadersForwarded(t *testing.T) {
	headersCh := make(chan http.Header, 1)
	remoteServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headersCh <- r.Header.Clone()
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		_ = conn.CloseNow()
	}))
	defer remoteServer.Close()

	remoteWS := "ws" + strings.TrimPrefix(remoteServer.URL, "http")

	customHeaders := http.Header{
		"X-Custom-Header": {"test-value"},
		"Authorization":   {"Bearer token123"},
	}

	proxyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = ProxyHTTP(w, r, remoteWS, customHeaders, allowAnyOriginForTest, http.DefaultClient)
	}))
	defer proxyServer.Close()

	proxyURL := "ws" + strings.TrimPrefix(proxyServer.URL, "http")
	clientConn, _, err := websocket.Dial(t.Context(), proxyURL, nil)
	require.NoError(t, err)
	defer func() {
		_ = clientConn.CloseNow()
	}()

	receivedHeaders := <-headersCh
	assert.Equal(t, "test-value", receivedHeaders.Get("X-Custom-Header"))
	assert.Equal(t, "Bearer token123", receivedHeaders.Get("Authorization"))
}
