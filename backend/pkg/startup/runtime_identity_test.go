package startup

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/go-openapi/testify/v2/require"
)

func TestLoadRuntimeIdentityRequest(t *testing.T) {
	t.Run("enabled with default non-root runtime when unset in container", func(t *testing.T) {
		req, warning, err := loadRuntimeIdentityRequest(&RuntimeIdentityConfig{
			DockerHost: "unix:///tmp/docker.sock",
		}, true)
		require.NoError(t, err)
		require.Empty(t, warning)
		require.True(t, req.Enabled)
		require.Equal(t, defaultRuntimeUID, req.UID)
		require.Equal(t, defaultRuntimeGID, req.GID)
		require.Equal(t, uint32(defaultRuntimeUID), req.CredentialUID)
		require.Equal(t, uint32(defaultRuntimeGID), req.CredentialGID)
		require.Equal(t, "unix:///tmp/docker.sock", req.DockerHost)
	})

	t.Run("warning when partial config", func(t *testing.T) {
		req, warning, err := loadRuntimeIdentityRequest(&RuntimeIdentityConfig{PUID: "1001"}, true)
		require.NoError(t, err)
		require.Contains(t, warning, "PUID and PGID must both be set")
		require.True(t, req.Enabled)
		require.Equal(t, defaultRuntimeUID, req.UID)
		require.Equal(t, defaultRuntimeGID, req.GID)
		require.Equal(t, uint32(defaultRuntimeUID), req.CredentialUID)
		require.Equal(t, uint32(defaultRuntimeGID), req.CredentialGID)
	})

	t.Run("error when value exceeds uint32", func(t *testing.T) {
		tooLarge := strconv.FormatUint(uint64(math.MaxUint32)+1, 10)

		_, _, err := loadRuntimeIdentityRequest(&RuntimeIdentityConfig{PUID: tooLarge, PGID: "1001"}, false)
		require.Error(t, err)
		require.Contains(t, err.Error(), "invalid PUID")
	})

	t.Run("enabled when both set", func(t *testing.T) {
		req, warning, err := loadRuntimeIdentityRequest(&RuntimeIdentityConfig{
			PUID:       "1001",
			PGID:       "2001",
			DockerHost: "unix:///tmp/docker.sock",
		}, false)
		require.NoError(t, err)
		require.Empty(t, warning)
		require.True(t, req.Enabled)
		require.Equal(t, 1001, req.UID)
		require.Equal(t, 2001, req.GID)
		require.Equal(t, uint32(1001), req.CredentialUID)
		require.Equal(t, uint32(2001), req.CredentialGID)
		require.Equal(t, "unix:///tmp/docker.sock", req.DockerHost)
	})

	t.Run("error when value is negative", func(t *testing.T) {
		_, _, err := loadRuntimeIdentityRequest(&RuntimeIdentityConfig{PUID: "-1", PGID: "1001"}, false)
		require.Error(t, err)
		require.Contains(t, err.Error(), "invalid PUID")
	})
}

func TestPrepareWritablePathsInternalChownsTopLevelProjectsShallowly(t *testing.T) {
	tempDir := t.TempDir()
	dataDir := filepath.Join(tempDir, "data")
	buildsDir := filepath.Join(tempDir, "builds")
	projectsDir := filepath.Join(dataDir, "projects")
	demoDir := filepath.Join(projectsDir, "demo")
	keepFile := filepath.Join(demoDir, "keep.txt")
	databaseDir := filepath.Join(dataDir, "database")

	require.NoError(t, os.MkdirAll(demoDir, 0o755))
	require.NoError(t, os.WriteFile(keepFile, []byte("keep"), 0o644))
	require.NoError(t, os.MkdirAll(databaseDir, 0o755))

	visited := make(map[string]bool)
	oldLchownFn := lchownFn
	lchownFn = func(_ context.Context, path string, uid, gid int) error {
		visited[filepath.Clean(path)] = true
		return nil
	}
	t.Cleanup(func() {
		lchownFn = oldLchownFn
	})

	err := prepareWritablePathsWithRoots(t.Context(), os.Getuid(), os.Getgid(), map[string]struct{}{}, filepath.Clean(projectsDir), dataDir, buildsDir)
	require.NoError(t, err)

	require.True(t, visited[filepath.Clean(projectsDir)], "top-level projects dir must be chowned")
	require.True(t, visited[filepath.Clean(databaseDir)], "non-protected data child must be chowned")
	require.False(t, visited[filepath.Clean(demoDir)], "subdir inside projects dir must NOT be chowned")
	require.False(t, visited[filepath.Clean(keepFile)], "file inside projects dir must NOT be chowned")
}
