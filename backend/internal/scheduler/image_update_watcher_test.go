package scheduler

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-openapi/testify/v2/require"
)

func TestImageUpdateWatcher_TrailingEdgeDebounceExtendsWithNewTriggers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		watcher := &ImageUpdateWatcher{debounce: 50 * time.Millisecond, trigger: make(chan struct{}, 1)}
		timer := time.NewTimer(watcher.debounce)
		defer timer.Stop()
		watcher.Trigger()
		time.Sleep(30 * time.Millisecond)
		watcher.Trigger()
		<-timer.C
		require.False(t, watcher.scanAdmissionReady(timer, true, false))
		time.Sleep(10 * time.Millisecond)
		require.False(t, watcher.scanAdmissionReady(timer, true, false))
		<-timer.C
		require.True(t, watcher.scanAdmissionReady(timer, true, false))
	})
}
