package ws

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
)

func TestServeClient_StoppedHubDoesNotBlock(t *testing.T) {
	h := NewHub(10)
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		h.Run(ctx)
	}()

	cancel()
	<-stopped

	serverConn, cleanup := newTestWSPair(t)
	defer cleanup()

	var onRemoveCalled atomic.Bool
	done := make(chan bool, 1)
	go func() {
		done <- ServeClientWithOnRemove(t.Context(), h, serverConn, func() {
			onRemoveCalled.Store(true)
		})
	}()

	assert.False(t, <-done, "registration against a stopped hub must fail")

	// The caller owns the connection and its bookkeeping on failure, so it can
	// retry the same conn against a fresh hub.
	assert.False(t, onRemoveCalled.Load(), "onRemove must not run when registration fails")
	assert.Equal(t, 0, h.Len())
}
