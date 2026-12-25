package agent

import (
	"bytes"
	"io"
	"net/http"
	"testing"

	"github.com/go-openapi/testify/v2/require"
)

type (
	chunkReader struct {
		chunks [][]byte
		idx    int
	}

	flushResponseWriter struct {
		header  http.Header
		buf     bytes.Buffer
		status  int
		flushes int
	}
)

func (r *chunkReader) Read(p []byte) (int, error) {
	if r.idx >= len(r.chunks) {
		return 0, io.EOF
	}
	c := r.chunks[r.idx]
	r.idx++
	return copy(p, c), nil
}

func newFlushResponseWriter() *flushResponseWriter {
	return &flushResponseWriter{header: make(http.Header)}
}

func (w *flushResponseWriter) Header() http.Header { return w.header }

func (w *flushResponseWriter) Write(b []byte) (int, error) {
	return w.buf.Write(b)
}

func (w *flushResponseWriter) WriteHeader(statusCode int) { w.status = statusCode }

func (w *flushResponseWriter) Flush() { w.flushes++ }

func TestCopyRequestHeaders_SkipsExpectedHeaders(t *testing.T) {
	to := http.Header{}
	CopyRequestHeaders(http.Header{
		"X-Test":            {"a", "b"},
		HeaderAuthorization: {"Bearer should-not-copy"},
		HeaderAPIKey:        {"token-should-not-copy"},
		"Host":              {"example.com"},
		HeaderCookie:        {"session=abc"},
		"Transfer-Encoding": {"chunked"},
	}, to)

	require.Equal(t, []string{"a", "b"}, to.Values("X-Test"))
	require.Empty(t, to.Get(HeaderAuthorization))
	require.Empty(t, to.Get(HeaderAPIKey))
	require.Empty(t, to.Get("Host"))
	require.Empty(t, to.Get(HeaderCookie))
	require.Empty(t, to.Get("Transfer-Encoding"))
}

func TestCopyResponseHeaders_SkipsConnectionTokens(t *testing.T) {
	to := http.Header{}
	CopyResponseHeaders(http.Header{
		"Connection": {"X-Foo, keep-alive", "x-bar"},
		"X-Foo":      {"1"},
		"Keep-Alive": {"timeout=5"},
		"X-Bar":      {"2"},
		"X-Baz":      {"3"},
		"Set-Cookie": {"token=attacker; Path=/"},
		"Etag":       {"abc"},
	}, to)
	require.Equal(t, http.Header{"Etag": {"abc"}}, to)
}

func TestCopyResponseBody_FlushesUnknownLength(t *testing.T) {
	w := newFlushResponseWriter()
	resp := &http.Response{
		ContentLength: -1,
		Header:        http.Header{},
		Body:          io.NopCloser(&chunkReader{chunks: [][]byte{[]byte("hello "), []byte("world")}}),
	}

	require.NoError(t, CopyResponseBody(w, resp))
	require.Equal(t, "hello world", w.buf.String())
	require.Equal(t, 2, w.flushes)
}
