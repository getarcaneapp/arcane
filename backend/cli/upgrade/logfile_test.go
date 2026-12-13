package upgrade

import (
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/go-openapi/testify/v2/require"
)

func TestSetupMessageOnlyLogFile(t *testing.T) {
	previousLogger := slog.Default()
	t.Cleanup(func() {
		slog.SetDefault(previousLogger)
	})

	logFile, err := SetupMessageOnlyLogFile(t.Context(), t.TempDir(), "upgrade-test", slog.LevelInfo)

	require.NoError(t, err,
		"SetupMessageOnlyLogFile() error = %v", err)

	slog.InfoContext(t.Context(), "container updated", "container", "web")

	content, err := os.ReadFile(logFile.Name())

	require.NoError(t, err,
		"read log file: %v", err)

	got := string(content)

	require.False(t, !strings.Contains(got, "container updated") || !strings.Contains(got, `container="web"`),
		"log file content = %q, want message-only entry with attrs", got)
}
