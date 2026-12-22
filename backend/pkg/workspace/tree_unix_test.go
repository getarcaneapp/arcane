//go:build unix

package workspace

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func TestReadSkipsUnreadableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission bits are ignored when running as root")
	}

	projectDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "compose.yaml"), []byte("include: []\n"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(projectDir, "includes"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "includes", "networks.yaml"), []byte("networks: {}\n"), 0o644))

	workdir := filepath.Join(projectDir, "volumes", "adguard-home", "workdir")
	require.NoError(t, os.MkdirAll(workdir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(workdir, "data.db"), []byte("opaque"), 0o644))
	require.NoError(t, os.Chmod(workdir, 0o000))
	// Restore before t.TempDir's own cleanup runs, or it cannot remove the tree.
	t.Cleanup(func() { _ = os.Chmod(workdir, 0o755) })

	files, revision, _, err := Read(t.Context(), projectDir, Options{ProtectedFiles: testProtectedFiles, MaxDepth: 5})
	require.NoError(t, err)
	require.NotEmpty(t, revision, "an empty revision blocks every project workspace edit")

	relativePaths := make([]string, 0, len(files))
	for _, file := range files {
		relativePaths = append(relativePaths, file.RelativePath)
	}

	// Siblings of the unreadable directory survive, and the directory itself is
	// still listed - just without children.
	assert.ElementsMatch(t, []string{
		"includes",
		"includes/networks.yaml",
		"volumes",
		"volumes/adguard-home",
		"volumes/adguard-home/workdir",
	}, relativePaths)

	// The compare walk in ApplyWorkspaceFileChanges skips identically, so the
	// optimistic-concurrency check does not spuriously conflict.
	_, again, _, err := Read(t.Context(), projectDir, Options{ProtectedFiles: testProtectedFiles, MaxDepth: 5})
	require.NoError(t, err)
	assert.Equal(t, revision, again)
}

func TestListFolderSkipsUnreadableFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission bits are ignored when running as root")
	}

	projectDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "compose.yaml"), []byte("include: []\n"), 0o644))
	workdir := filepath.Join(projectDir, "volumes", "workdir")
	require.NoError(t, os.MkdirAll(workdir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(workdir, "data.db"), []byte("opaque"), 0o644))
	require.NoError(t, os.Chmod(workdir, 0o000))
	// Restore before t.TempDir's own cleanup runs, or it cannot remove the tree.
	t.Cleanup(func() { _ = os.Chmod(workdir, 0o755) })
	opts := Options{
		ProtectedFiles:   testProtectedFiles,
		MaxEntries:       100,
		MaxFileSizeBytes: 1024,
	}

	parent, err := ListFolder(t.Context(), projectDir, "volumes", opts)
	require.NoError(t, err)
	require.Len(t, parent.Files, 1)
	assert.Equal(t, "volumes/workdir", parent.Files[0].RelativePath)

	unreadable, err := ListFolder(t.Context(), projectDir, "volumes/workdir", opts)
	require.NoError(t, err)
	assert.Empty(t, unreadable.Files)
}
