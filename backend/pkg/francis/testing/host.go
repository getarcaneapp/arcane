package testing

import (
	"context"
	"net"
	"path/filepath"
	"strings"
	stdtesting "testing"
	"time"

	"github.com/italypaleale/francis/components/standalone"
	"github.com/italypaleale/francis/host/local"

	"getarcane.dev/arcane/v3/pkg/francis"
)

func New(t stdtesting.TB, databaseURLs ...string) *francis.Runtime {
	t.Helper()
	var lc net.ListenConfig
	listener, err := lc.ListenPacket(t.Context(), "udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strings.TrimPrefix(listener.LocalAddr().String(), "127.0.0.1:")
	if closeErr := listener.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	// The in-memory provider ignores the store, but startup still locks its path, so each runtime needs its own.
	databaseURL := "file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "actors.db"))
	options := []local.HostOption{
		local.WithShutdownGracePeriod(time.Second),
		local.WithAlarmsPollInterval(110 * time.Millisecond),
		local.WithAlarmsFetchAheadInterval(time.Second),
		local.WithAlarmsLeaseDuration(2 * time.Second),
	}
	if len(databaseURLs) > 0 {
		databaseURL = databaseURLs[0]
	} else {
		options = append(options, local.WithStandaloneMemoryProvider(standalone.StandaloneMemoryOptions{}))
	}
	runtime, err := francis.New(francis.Config{
		DatabaseURL:   databaseURL,
		EncryptionKey: "arcane-test-actor-key-32-characters",
		InstanceID:    "test",
		Port:          port,
		HostOptions:   options,
	})
	if err != nil {
		t.Fatal(err)
	}
	return runtime
}

func Start(t stdtesting.TB, runtime *francis.Runtime) {
	t.Helper()
	appCtx, cancel := context.WithCancel(t.Context())
	t.Cleanup(func() {
		cancel()
		stopCtx, stopCancel := context.WithTimeout(context.WithoutCancel(t.Context()), 15*time.Second)
		defer stopCancel()
		if err := runtime.Stop(stopCtx); err != nil {
			t.Error(err)
		}
	})
	startupCtx, startupCancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer startupCancel()
	if err := runtime.Start(startupCtx, appCtx, func(err error) { t.Error(err); cancel() }); err != nil {
		t.Fatal(err)
	}
}
