package bootstrap

import (
	"bytes"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

type blockingTestWriter struct {
	block   chan struct{}
	entered chan struct{}
	buf     bytes.Buffer
	once    sync.Once
	mu      sync.Mutex
}

func TestRequestLogHandler(t *testing.T) {
	t.Run("condenses slog-echo records", func(t *testing.T) {
		var buf bytes.Buffer
		logger := slog.New(&requestLogHandler{
			handler: slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}),
		})

		logger.LogAttrs(t.Context(), slog.LevelWarn, "Not Found",
			slog.Group("request",
				slog.Time("time", time.Now()), //nolint:sloglint // Mirrors the attribute shape slog-echo emits.
				slog.String("method", "GET"),
				slog.String("host", "localhost:3552"),
				slog.String("path", "/api/missing"),
				slog.String("query", ""),
				slog.Any("params", map[string]string{"id": "123"}),
				slog.String("route", ""),
				slog.String("referer", "https://example.com"),
				slog.Int("length", 0),
			),
			slog.Group("response",
				slog.Time("time", time.Now()), //nolint:sloglint // Mirrors the attribute shape slog-echo emits.
				slog.Duration("latency", 1500*time.Microsecond),
				slog.Int("status", 404),
				slog.Int("length", 24),
			),
			slog.Any("error", map[string]any{ //nolint:sloglint // Mirrors the attribute shape slog-echo emits.
				"code":     404,
				"message":  "Not Found",
				"internal": nil,
			}),
		)

		output := buf.String()
		assert.Contains(t, output, "method=GET")
		assert.Contains(t, output, "status=404")
		assert.Contains(t, output, "duration=")
		assert.Contains(t, output, `error="Not Found"`)
		assert.NotContains(t, output, "request.params")
		assert.NotContains(t, output, "request.referer")
		assert.NotContains(t, output, "map[code:")
	})

	t.Run("passes plain records through unchanged", func(t *testing.T) {
		var buf bytes.Buffer
		logger := slog.New(&requestLogHandler{
			handler: slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}),
		})

		logger.InfoContext(t.Context(), "plain record", "component", "scheduler")

		assert.Contains(t, buf.String(), "msg=\"plain record\" component=scheduler")
	})
}

func (w *blockingTestWriter) Write(p []byte) (int, error) {
	w.once.Do(func() {
		close(w.entered)
		<-w.block
	})
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func TestNonBlockingWriterDoesNotStallOnBlockedPipe(t *testing.T) {
	dst := &blockingTestWriter{
		block:   make(chan struct{}),
		entered: make(chan struct{}),
	}
	t.Cleanup(func() {
		select {
		case <-dst.block:
		default:
			close(dst.block)
		}
	})

	w := newNonBlockingWriter(dst, 2)
	logger := slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelInfo}))

	// First write enters the blocked destination.
	logger.InfoContext(t.Context(), "first")
	<-dst.entered

	// Subsequent writes beyond buffer capacity must return immediately rather than deadlocking shutdown.
	done := make(chan struct{})
	go func() {
		for range 10 {
			logger.InfoContext(t.Context(), "during stall")
		}
		w.Flush(20 * time.Millisecond)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		require.FailNow(t, "logging or flush stalled on blocked destination")
	}

	// Once unblocked, drain the buffered writes and verify subsequent writes flush cleanly.
	close(dst.block)
	w.Flush(time.Second)
	logger.InfoContext(t.Context(), "after unblock")
	w.Flush(time.Second)

	dst.mu.Lock()
	output := dst.buf.String()
	dst.mu.Unlock()
	assert.Contains(t, output, "msg=first")
	assert.Contains(t, output, "msg=\"after unblock\"")
}
