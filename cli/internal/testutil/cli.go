package testutil

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/pkg"
)

var stdoutCaptureMu sync.Mutex

func WriteConfig(t *testing.T, serverURL string) string {
	t.Helper()

	tempDir := t.TempDir()
	// Keep commands away from the developer's ~/.arcanecli/auth.json.
	t.Setenv("HOME", tempDir)
	t.Setenv("USERPROFILE", tempDir)
	configPath := filepath.Join(tempDir, "arcanecli.yml")
	configContent := strings.Join([]string{
		"server_url: " + serverURL,
		"api_key: arc_test_key",
		"log_level: info",
		"",
	}, "\n")
	{
		err := os.WriteFile(configPath, []byte(configContent), 0o600)
		require.NoError(t, err,
			"write config: %v", err)
	}

	return configPath
}

// Execute runs the CLI like the binary does, capturing stdout and stderr.
func Execute(t *testing.T, args []string) (string, string, error) {
	t.Helper()

	stdoutCaptureMu.Lock()
	defer stdoutCaptureMu.Unlock()

	stdout, stderr := os.Stdout, os.Stderr
	outReader, outWriter, err := os.Pipe()
	require.NoError(t, err,
		"pipe: %v", err)
	errReader, errWriter, err := os.Pipe()
	require.NoError(t, err,
		"pipe: %v", err)

	os.Stdout, os.Stderr = outWriter, errWriter
	defer func() {
		_ = outWriter.Close()
		_ = errWriter.Close()
		os.Stdout, os.Stderr = stdout, stderr
	}()

	var errBytes []byte
	var errReadErr error
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		errBytes, errReadErr = io.ReadAll(errReader)
	}()

	code, runErr := cli.Run(t.Context(), args)
	if runErr != nil {
		output.WriteError(errWriter, runErr)
	} else if code != 0 {
		// The binary exits with this code without printing anything.
		runErr = fmt.Errorf("exit status %d", code)
	}

	_ = outWriter.Close()
	_ = errWriter.Close()
	stdoutBytes, readErr := io.ReadAll(outReader)
	require.NoError(t, readErr,
		"read stdout: %v", readErr)
	<-stderrDone
	require.NoError(t, errReadErr,
		"read stderr: %v", errReadErr)

	outBuf, errBuf := string(stdoutBytes), string(errBytes)
	if runtime.GOOS == "windows" {
		outBuf = strings.ReplaceAll(outBuf, "\r\n", "\n")
	}

	return outBuf, errBuf, runErr
}
