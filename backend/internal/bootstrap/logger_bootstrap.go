package bootstrap

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lmittmann/tint"
	slogGorm "github.com/orandin/slog-gorm"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker/streams/logs"

	"getarcane.dev/arcane/v3/api/ws"
	"getarcane.dev/arcane/v3/internal/config"
)

type (
	requestLogHandler struct {
		handler slog.Handler
	}

	attrFilterHandler struct {
		handler  slog.Handler
		dropKeys map[string]struct{}
	}

	gormLogger struct {
		logger.Interface
	}

	telemetryLogHandler struct {
		handler slog.Handler
		level   slog.Leveler
	}

	nonBlockingWriter struct {
		ch    chan []byte
		flush chan chan struct{}
	}
)

const (
	stdoutLogBufferSize = 512
	logFlushTimeout     = 250 * time.Millisecond
)

var (
	logLevels = map[string]slog.Level{
		"debug":   slog.LevelDebug,
		"warn":    slog.LevelWarn,
		"warning": slog.LevelWarn,
		"error":   slog.LevelError,
	}

	stdoutLogWriterOnce sync.Once
	stdoutLogWriter     atomic.Pointer[nonBlockingWriter]

	_ logger.Interface  = gormLogger{}
	_ gorm.ParamsFilter = gormLogger{}
)

func (l gormLogger) LogMode(level logger.LogLevel) logger.Interface {
	l.Interface = l.Interface.LogMode(level)
	return l
}

func (l gormLogger) ParamsFilter(_ context.Context, sql string, _ ...any) (string, []any) {
	return sql, nil
}

func (l gormLogger) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	if errors.Is(err, context.Canceled) {
		return
	}
	l.Interface.Trace(ctx, begin, fc, err)
}

func (h *requestLogHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.handler.Enabled(ctx, level)
}

func (h *requestLogHandler) Handle(ctx context.Context, r slog.Record) error {
	var attrs []slog.Attr
	var requestAttrs, responseAttrs []slog.Attr
	var hasRequest, hasResponse bool

	r.Attrs(func(a slog.Attr) bool {
		a.Value = a.Value.Resolve()
		switch {
		case a.Key == "request" && a.Value.Kind() == slog.KindGroup:
			requestAttrs = a.Value.Group()
			hasRequest = true
		case a.Key == "response" && a.Value.Kind() == slog.KindGroup:
			responseAttrs = a.Value.Group()
			hasResponse = true
		default:
			attrs = append(attrs, a)
		}
		return true
	})

	if !hasRequest || !hasResponse {
		return h.handler.Handle(ctx, r)
	}

	condensedAttrs := make([]slog.Attr, 0, 10+len(attrs))
	debugAttrs := make([]slog.Attr, 0, 6)
	debug := h.handler.Enabled(ctx, slog.LevelDebug)

	for _, a := range requestAttrs {
		a.Value = a.Value.Resolve()
		switch a.Key {
		case "method":
			condensedAttrs = append(condensedAttrs, a)
		case "path":
			a.Value = slog.StringValue(redactSecrets(a.Value.String()))
			condensedAttrs = append(condensedAttrs, a)
		case "host", "route":
			if debug {
				debugAttrs = append(debugAttrs, a)
			}
		case "length":
			if debug {
				a.Key = "request_length"
				debugAttrs = append(debugAttrs, a)
			}
		case "query", "referer":
			if debug && a.Value.Kind() == slog.KindString && a.Value.String() != "" {
				debugAttrs = append(debugAttrs, a)
			}
		}
	}

	for _, a := range responseAttrs {
		a.Value = a.Value.Resolve()
		switch a.Key {
		case "status":
			condensedAttrs = append(condensedAttrs, a)
		case "latency":
			a.Key = "duration"
			condensedAttrs = append(condensedAttrs, a)
		case "length":
			if debug {
				a.Key = "response_length"
				debugAttrs = append(debugAttrs, a)
			}
		}
	}

	condensedAttrs = append(condensedAttrs, debugAttrs...)
	for _, a := range attrs {
		if value, ok := a.Value.Any().(map[string]any); ok && a.Key == "error" {
			a = slog.String("error", fmt.Sprint(value["message"]))
		}
		condensedAttrs = append(condensedAttrs, a)
	}

	newRecord := slog.NewRecord(r.Time, r.Level, r.Message, r.PC)
	newRecord.AddAttrs(condensedAttrs...)

	return h.handler.Handle(ctx, newRecord)
}

func (h *requestLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &requestLogHandler{handler: h.handler.WithAttrs(attrs)}
}

func (h *requestLogHandler) WithGroup(name string) slog.Handler {
	return &requestLogHandler{handler: h.handler.WithGroup(name)}
}

func (h *attrFilterHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.handler.Enabled(ctx, level)
}

func (h *attrFilterHandler) Handle(ctx context.Context, r slog.Record) error {
	var filteredAttrs []slog.Attr
	r.Attrs(func(a slog.Attr) bool {
		if _, drop := h.dropKeys[a.Key]; drop {
			return true
		}
		filteredAttrs = append(filteredAttrs, a)
		return true
	})

	newRecord := slog.NewRecord(r.Time, r.Level, r.Message, r.PC)
	newRecord.AddAttrs(filteredAttrs...)

	return h.handler.Handle(ctx, newRecord)
}

func (h *attrFilterHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &attrFilterHandler{handler: h.handler.WithAttrs(attrs), dropKeys: h.dropKeys}
}

func (h *attrFilterHandler) WithGroup(name string) slog.Handler {
	return &attrFilterHandler{handler: h.handler.WithGroup(name), dropKeys: h.dropKeys}
}

func (h *telemetryLogHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return level >= h.level.Level() && h.handler.Enabled(ctx, level)
}

func (h *telemetryLogHandler) Handle(ctx context.Context, r slog.Record) error {
	redacted := slog.NewRecord(r.Time, r.Level, redactSecrets(r.Message), r.PC)
	r.Attrs(func(a slog.Attr) bool {
		redacted.AddAttrs(redactLogAttrs([]slog.Attr{a})...)
		return true
	})
	return h.handler.Handle(ctx, redacted)
}

func (h *telemetryLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &telemetryLogHandler{handler: h.handler.WithAttrs(redactLogAttrs(attrs)), level: h.level}
}

func (h *telemetryLogHandler) WithGroup(name string) slog.Handler {
	return &telemetryLogHandler{handler: h.handler.WithGroup(name), level: h.level}
}

func redactLogAttrs(attrs []slog.Attr) []slog.Attr {
	redacted := make([]slog.Attr, 0, len(attrs))
	for _, a := range attrs {
		a.Value = a.Value.Resolve()
		if err, ok := a.Value.Any().(error); ok && a.Value.Kind() == slog.KindAny {
			a.Value = slog.StringValue(err.Error())
		}
		switch {
		case a.Key == "query":
			continue
		case a.Value.Kind() == slog.KindString:
			a.Value = slog.StringValue(redactSecrets(a.Value.String()))
		case a.Value.Kind() == slog.KindGroup:
			a.Value = slog.GroupValue(redactLogAttrs(a.Value.Group())...)
		}
		redacted = append(redacted, a)
	}
	return redacted
}

func newNonBlockingWriter(dst io.Writer, capacity int) *nonBlockingWriter {
	w := &nonBlockingWriter{
		ch:    make(chan []byte, capacity),
		flush: make(chan chan struct{}),
	}
	go w.run(dst)
	return w
}

func (w *nonBlockingWriter) run(dst io.Writer) {
	for {
		select {
		case data := <-w.ch:
			// Stdout log writes have no safe fallback sink (e.g., EPIPE after the log reader closes) and must not recurse into slog.
			_, _ = dst.Write(data)
		case ack := <-w.flush:
			w.drain(dst)
			close(ack)
		}
	}
}

func (w *nonBlockingWriter) drain(dst io.Writer) {
	for {
		select {
		case data := <-w.ch:
			// Best-effort flush to stdout; ignore write errors so shutdown is never blocked or recursed into slog.
			_, _ = dst.Write(data)
		default:
			return
		}
	}
}

func (w *nonBlockingWriter) Write(p []byte) (int, error) {
	buf := bytes.Clone(p)
	select {
	case w.ch <- buf:
	default:
		// Drop queued writes when stdout is stalled so logging cannot deadlock signal handling or shutdown.
	}
	return len(p), nil
}

func (w *nonBlockingWriter) Flush(timeout time.Duration) {
	ack := make(chan struct{})
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case w.flush <- ack:
	case <-timer.C:
		return
	}

	select {
	case <-ack:
	case <-timer.C:
	}
}

func defaultStdoutLogWriter() *nonBlockingWriter {
	stdoutLogWriterOnce.Do(func() {
		stdoutLogWriter.Store(newNonBlockingWriter(os.Stdout, stdoutLogBufferSize))
	})
	return stdoutLogWriter.Load()
}

func FlushLogs() {
	if w := stdoutLogWriter.Load(); w != nil {
		w.Flush(logFlushTimeout)
	}
}

func SetupSlogLogger(cfg *config.Config, telemetryHandler slog.Handler) {
	lv := new(slog.LevelVar)
	lv.Set(logLevels[strings.ToLower(cfg.LogLevel)])

	replaceAttr := func(_ []string, a slog.Attr) slog.Attr {
		if err, ok := a.Value.Any().(error); ok && a.Value.Kind() == slog.KindAny {
			return slog.String(a.Key, err.Error())
		}
		if a.Value.Kind() == slog.KindDuration {
			d := a.Value.Duration()
			return slog.String(a.Key, d.Round(kit.Ternary(d < time.Millisecond, time.Microsecond, 100*time.Microsecond)).String())
		}
		return a
	}

	out := defaultStdoutLogWriter()

	var h slog.Handler
	if cfg.LogJson {
		h = slog.NewJSONHandler(out, &slog.HandlerOptions{
			Level:       lv,
			ReplaceAttr: replaceAttr,
		})
	} else {
		h = tint.NewTextHandler(out, &tint.Options{
			Level:       lv,
			TimeFormat:  "Jan 02 15:04:05.000",
			ReplaceAttr: replaceAttr,
		})
	}

	if telemetryHandler != nil {
		h = slog.NewMultiHandler(h, &telemetryLogHandler{handler: telemetryHandler, level: lv})
	}

	slog.SetDefault(slog.New(&requestLogHandler{handler: logs.NewSlogHandler(h, ws.LogBroadcaster())}))
}

func BuildGormLogger(cfg *config.Config) logger.Interface {
	lvl := logLevels[strings.ToLower(cfg.LogLevel)]

	filteredHandler := &attrFilterHandler{
		handler:  slog.Default().Handler(),
		dropKeys: map[string]struct{}{slogGorm.SourceField: {}},
	}

	opts := []slogGorm.Option{
		slogGorm.WithHandler(filteredHandler),
		slogGorm.WithSlowThreshold(200 * time.Millisecond),
		slogGorm.SetLogLevel(slogGorm.DefaultLogType, lvl),
		slogGorm.SetLogLevel(slogGorm.ErrorLogType, slog.LevelError),
		slogGorm.SetLogLevel(slogGorm.SlowQueryLogType, slog.LevelWarn),
	}
	// Trace all SQL messages only in debug.
	if lvl == slog.LevelDebug {
		opts = append(opts, slogGorm.WithTraceAll())
	}

	return gormLogger{Interface: slogGorm.New(opts...)}
}
