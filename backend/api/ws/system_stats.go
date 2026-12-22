package ws

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/shirou/gopsutil/v4/cpu"

	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/jsonx"
	"getarcane.dev/arcane/v3/pkg/ws"
	"getarcane.dev/types/v3"
)

const systemStatsSamplerDefaultInterval = 2 * time.Second

func (h *WebSocketHandler) acquireSystemStatsSampler(ctx context.Context, interval time.Duration) bool {
	h.systemStatsSampler.lifecycleMu.Lock()

	h.systemStatsSampler.clients++
	h.systemStatsSampler.intervals[interval]++
	h.refreshSystemStatsSamplerIntervalLocked()
	if h.systemStatsSampler.running {
		ready := h.systemStatsSampler.ready
		h.systemStatsSampler.lifecycleMu.Unlock()
		return waitForSystemStatsSamplerReady(ctx, ready)
	}

	samplerCtx, cancel := context.WithCancel(h.ctx)
	ready := make(chan struct{})
	wake := make(chan struct{}, 1)
	h.systemStatsSampler.cancel = cancel
	h.systemStatsSampler.ready = ready
	h.systemStatsSampler.wake = wake
	h.systemStatsSampler.running = true
	h.systemStatsSampler.lifecycleMu.Unlock()

	collect := h.systemStatsCollector
	if collect == nil {
		collect = h.collectSystemStats
	}

	go func() {
		closeReady := sync.OnceFunc(func() {
			close(ready)
		})
		val, ok := h.cpuUsageReader(0)
		h.systemStatsSampler.lifecycleMu.Lock()
		owned := h.systemStatsSampler.wake == wake
		if owned && ok {
			h.cpuCache.Store(val)
		}
		h.systemStatsSampler.lifecycleMu.Unlock()
		if !owned || samplerCtx.Err() != nil {
			closeReady()
			return
		}

		stats := collect(samplerCtx)
		h.systemStatsSampler.lifecycleMu.Lock()
		if h.systemStatsSampler.wake == wake {
			h.systemStatsSampler.publish(stats)
		}
		h.systemStatsSampler.lifecycleMu.Unlock()
		closeReady()
		if samplerCtx.Err() != nil {
			return
		}

		h.runSystemStatsSampler(samplerCtx, wake, collect)
	}()

	return waitForSystemStatsSamplerReady(ctx, ready)
}

func waitForSystemStatsSamplerReady(ctx context.Context, ready <-chan struct{}) bool {
	if ready == nil {
		return true
	}

	select {
	case <-ctx.Done():
		return false
	case <-ready:
		return ctx.Err() == nil
	}
}

func (h *WebSocketHandler) releaseSystemStatsSampler(interval time.Duration) {
	var cancel context.CancelFunc

	h.systemStatsSampler.lifecycleMu.Lock()
	if h.systemStatsSampler.clients > 0 {
		h.systemStatsSampler.clients--
	}
	if remaining := h.systemStatsSampler.intervals[interval]; remaining > 1 {
		h.systemStatsSampler.intervals[interval] = remaining - 1
	} else {
		delete(h.systemStatsSampler.intervals, interval)
	}
	h.refreshSystemStatsSamplerIntervalLocked()
	if h.systemStatsSampler.clients == 0 && h.systemStatsSampler.running {
		cancel = h.systemStatsSampler.cancel
		h.systemStatsSampler.cancel = nil
		h.systemStatsSampler.ready = nil
		h.systemStatsSampler.wake = nil
		h.systemStatsSampler.running = false
	}
	h.systemStatsSampler.lifecycleMu.Unlock()

	if cancel != nil {
		cancel()
	}
}

func (h *WebSocketHandler) refreshSystemStatsSamplerIntervalLocked() {
	effective := time.Duration(0)
	for interval := range h.systemStatsSampler.intervals {
		if effective == 0 || interval < effective {
			effective = interval
		}
	}
	if effective <= 0 {
		effective = systemStatsSamplerDefaultInterval
	}
	previous := time.Duration(h.systemStatsSampler.effectiveInterval.Swap(int64(effective)))
	if previous != effective && h.systemStatsSampler.wake != nil {
		select {
		case h.systemStatsSampler.wake <- struct{}{}:
		default:
		}
	}
}

func (h *WebSocketHandler) systemStatsSamplerInterval() time.Duration {
	if interval := time.Duration(h.systemStatsSampler.effectiveInterval.Load()); interval > 0 {
		return interval
	}
	return systemStatsSamplerDefaultInterval
}

func (h *WebSocketHandler) runSystemStatsSampler(ctx context.Context, wake <-chan struct{}, collect func(context.Context) types.SystemStats) {
	interval := h.systemStatsSamplerInterval()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	// Subscribers come and go while the sampler runs; re-arm the ticker
	// whenever the fastest requested interval changed.
	rearm := func() {
		if next := h.systemStatsSamplerInterval(); next != interval {
			interval = next
			ticker.Reset(interval)
		}
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
			rearm()
		case <-ticker.C:
			val, ok := h.cpuUsageReader(0)
			h.systemStatsSampler.lifecycleMu.Lock()
			owned := h.systemStatsSampler.wake == wake
			if owned && ok {
				h.cpuCache.Store(val)
			}
			h.systemStatsSampler.lifecycleMu.Unlock()
			if !owned {
				return
			}
			stats := collect(ctx)
			h.systemStatsSampler.lifecycleMu.Lock()
			if h.systemStatsSampler.wake == wake {
				h.systemStatsSampler.publish(stats)
			}
			h.systemStatsSampler.lifecycleMu.Unlock()
			rearm()
		}
	}
}

func (s *systemStatsSampler) publish(stats types.SystemStats) {
	body, err := json.Marshal(stats, jsonx.DurationNano)
	s.latest.Store(systemStatsPayload{err: err, body: body})
}

func (h *WebSocketHandler) collectSystemStats(ctx context.Context) types.SystemStats {
	cpuUsage, _ := h.cpuCache.Load()
	return h.systemService.HostStats(ctx, cpuUsage)
}

func readHostCPUUsage(interval time.Duration) (float64, bool) {
	if vals, err := cpu.Percent(interval, false); err == nil && len(vals) > 0 {
		return vals[0], true
	}
	return 0, false
}

func (h *WebSocketHandler) SystemStats(c *echo.Context) error {
	userID, _ := c.Get("userID").(string)
	clientKey := cmp.Or(userID, c.RealIP())

	h.activeConnectionsMu.Lock()
	if h.activeConnections[clientKey] >= 5 {
		h.activeConnectionsMu.Unlock()
		return c.JSON(http.StatusTooManyRequests, map[string]any{"success": false, "error": "Too many concurrent stats connections for this client"})
	}
	h.activeConnections[clientKey]++
	h.activeConnectionsMu.Unlock()
	defer func() {
		h.activeConnectionsMu.Lock()
		defer h.activeConnectionsMu.Unlock()
		if count := h.activeConnections[clientKey]; count > 1 {
			h.activeConnections[clientKey] = count - 1
		} else {
			delete(h.activeConnections, clientKey)
		}
	}()

	conn, unregister, ok := h.acceptWS(c, types.WSKindSystemStats, "")
	if !ok {
		return nil
	}
	defer unregister()
	defer func() {
		if err := conn.CloseNow(); err != nil {
			slog.DebugContext(c.Request().Context(), "Failed to close system stats websocket connection", "clientKey", clientKey, "error", err)
		}
	}()

	interval, _ := httpx.GetIntQueryParam(c.Request(), "interval", false)
	sampleInterval := time.Duration(min(cmp.Or(max(interval, 0), 2), 60)) * time.Second

	conn.SetReadLimit(512)

	ticker := time.NewTicker(sampleInterval)
	defer ticker.Stop()

	ctx, cancel := context.WithCancel(c.Request().Context())
	defer cancel()
	if !h.acquireSystemStatsSampler(ctx, sampleInterval) {
		h.releaseSystemStatsSampler(sampleInterval)
		return nil
	}
	defer h.releaseSystemStatsSampler(sampleInterval)

	// Single reader for this connection; it also services the keepalive pong. Do not add others.
	go func() {
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				cancel()
				return
			}
		}
	}()
	go ws.KeepAlive(ctx, cancel, conn)

	send := func() error {
		payload, _ := h.systemStatsSampler.latest.Load()
		if payload.err != nil {
			return payload.err
		}
		return writeWSMessage(ctx, conn, payload.body)
	}

	if err := send(); err != nil {
		return nil
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := send(); err != nil {
				return nil
			}
		}
	}
}
