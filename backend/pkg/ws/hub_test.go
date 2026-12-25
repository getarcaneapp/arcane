package ws

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/go-openapi/testify/v2/require"
)

func newTestWSPair(t *testing.T) (serverConn *websocket.Conn, cleanup func()) {
	t.Helper()
	serverReady := make(chan *websocket.Conn, 1)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		serverReady <- conn
	}))

	url := "ws" + strings.TrimPrefix(server.URL, "http")
	cc, _, err := websocket.Dial(t.Context(), url, nil)
	require.NoError(t, err)

	sc := <-serverReady

	return sc, func() {
		_ = cc.CloseNow()
		// The hub and the forwarders own the server side and may already have
		// closed it, so close errors here are expected.
		_ = sc.CloseNow()
		server.Close()
	}
}
