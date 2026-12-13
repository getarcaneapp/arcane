package projects

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

type archiveTestEntry struct {
	header tar.Header
	body   string
}

func buildTestArchive(t *testing.T, entries []archiveTestEntry) *bytes.Buffer {
	t.Helper()
	var buffer bytes.Buffer
	gzipWriter := gzip.NewWriter(&buffer)
	tarWriter := tar.NewWriter(gzipWriter)
	for _, entry := range entries {
		header := entry.header
		if header.Typeflag == tar.TypeReg {
			header.Size = int64(len(entry.body))
		}
		require.NoError(t, tarWriter.WriteHeader(&header))
		_, err := tarWriter.Write([]byte(entry.body))
		require.NoError(t, err)
	}
	require.NoError(t, tarWriter.Close())
	require.NoError(t, gzipWriter.Close())
	return &buffer
}

func TestProjectDirectoryArchive(t *testing.T) {
	source := t.TempDir()
	outside := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(outside, "secret"), []byte("secret"), 0o600))

	files := map[string]os.FileMode{
		"compose.yaml":                          0o600,
		"scripts/run.sh":                        0o755,
		"nested/settings.json":                  0o644,
		"nested/sub/settings.json":              0o644,
		".project-update-backup-1/compose.yaml": 0o644,
		GitSourceEnvFileName:                    0o600,
	}
	for name, mode := range files {
		fullPath := filepath.Join(source, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(fullPath), 0o755))
		require.NoError(t, os.WriteFile(fullPath, []byte("content of "+name), mode))
		require.NoError(t, os.Chmod(fullPath, mode))
	}
	require.NoError(t, os.WriteFile(filepath.Join(source, "trailing.txt "), []byte("content of trailing.txt "), 0o644))
	require.NoError(t, os.Symlink("nested/sub", filepath.Join(source, "alias")))
	require.NoError(t, os.Symlink("alias/../settings.json", filepath.Join(source, "alias-parent")))
	require.NoError(t, os.Symlink(filepath.Join(outside, "secret"), filepath.Join(source, "outside-link")))

	var archive bytes.Buffer
	require.NoError(t, PackProjectDirectory(t.Context(), source, &archive))
	destination := t.TempDir()
	require.NoError(t, UnpackProjectDirectory(t.Context(), destination, &archive))

	unpacked := []struct {
		name    string
		content string
		link    string
		mode    os.FileMode
		absent  bool
	}{
		{name: "compose.yaml", mode: 0o600, content: "content of compose.yaml"},
		{name: "scripts/run.sh", mode: 0o755, content: "content of scripts/run.sh"},
		{name: "trailing.txt ", mode: 0o644, content: "content of trailing.txt "},
		// The kernel applies ".." after following alias, so this is nested/settings.json.
		{name: "alias-parent", link: "alias/../settings.json", content: "content of nested/settings.json"},
		{name: "outside-link", absent: true},
		{name: ".project-update-backup-1", absent: true},
		{name: GitSourceEnvFileName, absent: true},
	}
	for _, want := range unpacked {
		fullPath := filepath.Join(destination, want.name)
		info, err := os.Lstat(fullPath)
		if want.absent {
			require.ErrorIs(t, err, os.ErrNotExist, want.name)
			continue
		}
		require.NoError(t, err, want.name)
		if want.link != "" {
			target, readlinkErr := os.Readlink(fullPath)
			require.NoError(t, readlinkErr)
			assert.Equal(t, want.link, target)
		} else {
			assert.Equal(t, want.mode, info.Mode(), want.name)
		}
		content, readErr := os.ReadFile(fullPath)
		require.NoError(t, readErr)
		assert.Equal(t, want.content, string(content), want.name)
	}

	file := func(name string) archiveTestEntry {
		return archiveTestEntry{header: tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o644}, body: "x"}
	}
	symlink := func(name, target string) archiveTestEntry {
		return archiveTestEntry{header: tar.Header{Typeflag: tar.TypeSymlink, Name: name, Linkname: target, Mode: 0o777}}
	}
	sub := archiveTestEntry{header: tar.Header{Typeflag: tar.TypeDir, Name: "sub/", Mode: 0o755}}
	t.Run("too many entries", func(t *testing.T) {
		archive := buildTestArchive(t, []archiveTestEntry{sub, file("sub/a"), file("sub/b")})
		root := t.TempDir()
		err := unpackProjectDirectory(t.Context(), root, archive, archiveLimits{entries: 2, budget: 2})
		require.ErrorContains(t, err, "more than 2 entries")
		require.FileExists(t, filepath.Join(root, "sub", "a"))
		require.FileNotExists(t, filepath.Join(root, "sub", "b"))
	})
	unsafe := []struct {
		name    string
		wantErr string
		entries []archiveTestEntry
	}{
		{name: "parent traversal", entries: []archiveTestEntry{file("a/../../x")}, wantErr: "path traversal"},
		{name: "absolute path", entries: []archiveTestEntry{file("/etc/x")}, wantErr: "absolute paths"},
		{name: "hard link", entries: []archiveTestEntry{
			file("a"),
			{header: tar.Header{Typeflag: tar.TypeLink, Name: "b", Linkname: "a"}},
		}, wantErr: "hard links"},
		{name: "symlink escaping through a later symlink", entries: []archiveTestEntry{
			sub,
			symlink("escape", "sub/up/../outside"),
			symlink("sub/up", ".."),
		}, wantErr: "outside"},
	}
	for _, test := range unsafe {
		t.Run(test.name, func(t *testing.T) {
			parent := t.TempDir()
			project := filepath.Join(parent, "project")
			require.NoError(t, os.Mkdir(project, 0o755))

			err := UnpackProjectDirectory(t.Context(), project, buildTestArchive(t, test.entries))
			require.ErrorContains(t, err, test.wantErr)
			_, statErr := os.Lstat(filepath.Join(parent, "outside"))
			assert.ErrorIs(t, statErr, os.ErrNotExist)
		})
	}
}
