package git

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-git/go-billy/v6/util"
	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/backend"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/format/config"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/go-git/go-git/v6/plumbing/protocol"
	"github.com/go-git/go-git/v6/plumbing/protocol/capability"
	"github.com/go-git/go-git/v6/plumbing/protocol/packp"
	"github.com/go-git/go-git/v6/plumbing/transport"
	"github.com/go-git/go-git/v6/storage/memory"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

type (
	stubFileInfo struct {
		dir bool
	}
)

func TestGetKnownHostsPath(t *testing.T) {
	homePath := "/home/tester/.ssh/known_hosts"
	tests := []struct {
		homeErr    error
		statErr    error
		workErr    error
		wantErr    error
		name       string
		workDir    string
		override   string
		homeDir    string
		want       []string
		dataDir    bool
		homeExists bool
		workExists bool
	}{
		{
			name:    "returns SSH_KNOWN_HOSTS env var when set",
			workDir: "/opt/arcane/data/git", override: "/custom/path/known_hosts",
			dataDir: true, homeDir: "/home/tester", homeExists: true,
			want: []string{"/custom/path/known_hosts"},
		},
		{
			name:    "returns Arcane data path when data directory exists",
			workDir: "/opt/arcane/data/git", dataDir: true,
			homeDir: "/home/tester", homeExists: true,
			want: []string{defaultKnownHostsPath},
		},
		{
			name:    "preserves existing home trust file before native storage",
			workDir: "/opt/arcane/data/git", homeDir: "/home/tester", homeExists: true,
			want: []string{homePath},
		},
		{
			name:       "trusts both native and home files when both exist",
			workDir:    "/opt/arcane/data/git",
			homeDir:    "/home/tester",
			homeExists: true,
			workExists: true,
			want:       []string{"/opt/arcane/data/git/.ssh/known_hosts", homePath},
		},
		{
			name:    "uses native storage when the home trust file is absent",
			workDir: "/opt/arcane/data/git", homeDir: "/var/lib/arcane",
			want: []string{"/opt/arcane/data/git/.ssh/known_hosts"},
		},
		{
			name:    "keeps relative native storage relative to the working directory",
			workDir: "data/git", homeDir: "/var/lib/arcane",
			want: []string{filepath.Join("data", "git", ".ssh", "known_hosts")},
		},
		{
			name:    "uses native storage without a resolvable home",
			workDir: "/opt/arcane/data/git", homeErr: errors.New("no home directory"),
			want: []string{"/opt/arcane/data/git/.ssh/known_hosts"},
		},
		{
			name:    "falls back to home directory without a work directory",
			homeDir: "/home/tester", want: []string{homePath},
		},
		{
			name:    "falls back to temp dir when data directory and home are unavailable",
			homeErr: errors.New("no home directory"),
			want:    []string{filepath.Join(os.TempDir(), ".ssh", "known_hosts")},
		},
		{
			name:    "uses native storage when the home trust file is inaccessible",
			workDir: "/opt/arcane/data/git", homeDir: "/home/tester",
			statErr: os.ErrPermission, want: []string{"/opt/arcane/data/git/.ssh/known_hosts"},
		},
		{
			name:    "surfaces home trust file access errors without native storage",
			homeDir: "/home/tester", statErr: os.ErrPermission, wantErr: os.ErrPermission,
		},
		{
			name:    "does not replace inaccessible native trust with a home trust file",
			workDir: "/opt/arcane/data/git", homeDir: "/home/tester", homeExists: true,
			workErr: os.ErrPermission, wantErr: os.ErrPermission,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := getKnownHostsPaths(
				tt.workDir,
				func(key string) string {
					require.Equal(t, "SSH_KNOWN_HOSTS", key)
					return tt.override
				},
				func(path string) (os.FileInfo, error) {
					if path == defaultKnownHostsDataDir && tt.dataDir {
						return stubFileInfo{dir: true}, nil
					}
					if path == filepath.Join(tt.workDir, ".ssh", "known_hosts") {
						if tt.workErr != nil {
							return nil, tt.workErr
						}
						if tt.workExists {
							return stubFileInfo{}, nil
						}
					}
					if path == homePath {
						if tt.statErr != nil {
							return nil, tt.statErr
						}
						if tt.homeExists {
							return stubFileInfo{}, nil
						}
					}
					return nil, os.ErrNotExist
				},
				func() (string, error) { return tt.homeDir, tt.homeErr },
			)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.want, result)
		})
	}
}

func (s stubFileInfo) Name() string { return "stub" }

func (s stubFileInfo) Size() int64 { return 0 }

func (s stubFileInfo) Mode() os.FileMode { return 0o755 }

func (s stubFileInfo) ModTime() time.Time { return time.Time{} }

func (s stubFileInfo) IsDir() bool { return s.dir }

func (s stubFileInfo) Sys() any { return nil }

func TestGetSSHHostKeyCallback(t *testing.T) {
	client := NewClient("")

	t.Run("skip mode returns InsecureIgnoreHostKey", func(t *testing.T) {
		t.Setenv("SSH_KNOWN_HOSTS", filepath.Join(t.TempDir(), "missing", "known_hosts"))
		callback, err := client.getSSHHostKeyCallback(t.Context(), SSHHostKeyVerificationSkip)

		require.NoError(t, err,
			"unexpected error: %v", err)

		require.NotNil(t, callback,
			"expected non-nil callback")

		// InsecureIgnoreHostKey always returns nil
		err = callback("example.com:22", &net.TCPAddr{}, nil)

		assert.NoError(t, err,
			"skip mode should not return error, got: %v", err)
	})

	t.Run("empty mode defaults to accept_new", func(t *testing.T) {
		tmpDir := t.TempDir()
		knownHostsPath := filepath.Join(tmpDir, "known_hosts")
		t.Setenv("SSH_KNOWN_HOSTS", knownHostsPath)

		callback, err := client.getSSHHostKeyCallback(t.Context(), "")

		require.NoError(t, err,
			"unexpected error: %v", err)

		require.NotNil(t, callback,
			"expected non-nil callback")
	})

	t.Run("accept_new mode creates callback", func(t *testing.T) {
		tmpDir := t.TempDir()
		knownHostsPath := filepath.Join(tmpDir, "known_hosts")
		t.Setenv("SSH_KNOWN_HOSTS", knownHostsPath)

		callback, err := client.getSSHHostKeyCallback(t.Context(), SSHHostKeyVerificationAcceptNew)

		require.NoError(t, err,
			"unexpected error: %v", err)

		require.NotNil(t, callback,
			"expected non-nil callback")
	})
}

func TestGetAuthSSHHostKeyAlgorithms(t *testing.T) {
	const repoURL = "git@example.com:org/repo.git"

	getSSHAuth := func(t *testing.T, mode string) *ssh.ClientConfig {
		t.Helper()
		endpoint, err := transport.ParseURL(repoURL)
		require.NoError(t, err)
		_, privateKey, err := ed25519.GenerateKey(rand.Reader)
		require.NoError(t, err)
		signer, err := ssh.NewSignerFromKey(privateKey)
		require.NoError(t, err)
		auth := sshAuth{client: NewClient(""), signer: signer, mode: mode}
		cfg, err := auth.ClientConfig(t.Context(), &transport.Request{URL: endpoint})
		require.NoError(t, err)
		return cfg
	}

	t.Run("saved host keys select matching algorithms", func(t *testing.T) {
		knownHostsPath := filepath.Join(t.TempDir(), "known_hosts")
		t.Setenv("SSH_KNOWN_HOSTS", knownHostsPath)
		key := generateTestPublicKey(t)
		require.NoError(t, os.WriteFile(knownHostsPath, []byte(knownhosts.Line([]string{"example.com"}, key)+"\n"), 0o600))

		for _, mode := range []string{SSHHostKeyVerificationStrict, SSHHostKeyVerificationAcceptNew} {
			publicKeys := getSSHAuth(t, mode)
			assert.Equal(t, []string{ssh.KeyAlgoED25519}, publicKeys.HostKeyAlgorithms, "mode %q", mode)
			assert.NoError(t, publicKeys.HostKeyCallback("example.com:22", &net.TCPAddr{}, key), "mode %q", mode)
		}
	})

	t.Run("accept_new still trusts unknown hosts", func(t *testing.T) {
		knownHostsPath := filepath.Join(t.TempDir(), "known_hosts")
		t.Setenv("SSH_KNOWN_HOSTS", knownHostsPath)

		publicKeys := getSSHAuth(t, SSHHostKeyVerificationAcceptNew)
		assert.Equal(t, ssh.SupportedAlgorithms().HostKeys, publicKeys.HostKeyAlgorithms)
		require.NoError(t, publicKeys.HostKeyCallback("example.com:22", &net.TCPAddr{}, generateTestPublicKey(t)))

		content, err := os.ReadFile(knownHostsPath)
		require.NoError(t, err)
		assert.NotEmpty(t, content, "expected unknown host key to be saved")
	})

	t.Run("skip does not require a trust file", func(t *testing.T) {
		knownHostsPath := filepath.Join(t.TempDir(), "missing", "known_hosts")
		t.Setenv("SSH_KNOWN_HOSTS", knownHostsPath)

		publicKeys := getSSHAuth(t, SSHHostKeyVerificationSkip)
		assert.Equal(t, ssh.SupportedAlgorithms().HostKeys, publicKeys.HostKeyAlgorithms)
		assert.FileNotExists(t, knownHostsPath)
	})
}

func TestAddHostKey(t *testing.T) {
	t.Run("adds host key to file", func(t *testing.T) {
		tmpDir := t.TempDir()
		knownHostsPath := filepath.Join(tmpDir, "known_hosts")

		key := generateTestPublicKey(t)

		t.Setenv("SSH_KNOWN_HOSTS", knownHostsPath)
		callback, err := NewClient("").getSSHHostKeyCallback(t.Context(), SSHHostKeyVerificationAcceptNew)
		require.NoError(t, err)
		err = callback("example.com:22", &net.TCPAddr{}, key)

		require.NoError(t, err,
			"unexpected error: %v", err)

		content, err := os.ReadFile(knownHostsPath)

		require.NoError(t, err,
			"failed to read known_hosts: %v", err)

		assert.NotEmpty(t, content,
			"expected non-empty known_hosts file")
	})

	t.Run("concurrent writes don't corrupt file", func(t *testing.T) {
		tmpDir := t.TempDir()
		knownHostsPath := filepath.Join(tmpDir, "known_hosts")
		t.Setenv("SSH_KNOWN_HOSTS", knownHostsPath)

		key := generateTestPublicKey(t)
		callback, callbackErr := NewClient("").getSSHHostKeyCallback(t.Context(), SSHHostKeyVerificationAcceptNew)
		require.NoError(t, callbackErr)
		var wg sync.WaitGroup
		errChan := make(chan error, 10)

		for i := range 10 {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				hostname := "host" + string(rune('0'+idx)) + ".example.com:22"
				if err := callback(hostname, &net.TCPAddr{}, key); err != nil {
					errChan <- err
				}
			}(i)
		}

		wg.Wait()
		close(errChan)

		for err := range errChan {
			assert.Failf(t, "unexpected failure", "concurrent write error: %v", err)
		}

		content, err := os.ReadFile(knownHostsPath)

		require.NoError(t, err,
			"failed to read known_hosts: %v", err)

		assert.Len(t, strings.Split(strings.TrimSpace(string(content)), "\n"), 10,
			"every concurrent callback must persist its host key")
	})
}

func TestCreateAcceptNewHostKeyCallback(t *testing.T) {
	t.Run("creates known_hosts directory and file", func(t *testing.T) {
		tmpDir := t.TempDir()
		knownHostsPath := filepath.Join(tmpDir, "subdir", "known_hosts")
		t.Setenv("SSH_KNOWN_HOSTS", knownHostsPath)

		client := NewClient("")
		callback, err := client.getSSHHostKeyCallback(t.Context(), SSHHostKeyVerificationAcceptNew)

		require.NoError(t, err,
			"unexpected error: %v", err)

		require.NotNil(t, callback,
			"expected non-nil callback")
		{

			_, statErr := os.Stat(filepath.Dir(knownHostsPath))
			assert.False(t, os.IsNotExist(statErr),
				"expected known_hosts directory to be created")
		}
	})

	t.Run("callback adds new host keys", func(t *testing.T) {
		tmpDir := t.TempDir()
		knownHostsPath := filepath.Join(tmpDir, "known_hosts")
		t.Setenv("SSH_KNOWN_HOSTS", knownHostsPath)

		client := NewClient("")
		callback, err := client.getSSHHostKeyCallback(t.Context(), SSHHostKeyVerificationAcceptNew)

		require.NoError(t, err,
			"unexpected error: %v", err)

		key := generateTestPublicKey(t)
		addr := &net.TCPAddr{IP: net.ParseIP("192.168.1.1"), Port: 22}

		err = callback("192.168.1.1:22", addr, key)

		require.NoError(t, err,
			"callback returned error: %v", err)

		content, err := os.ReadFile(knownHostsPath)

		require.NoError(t, err,
			"failed to read known_hosts: %v", err)

		assert.NotEmpty(t, content,
			"expected host key to be added to known_hosts")
	})

	t.Run("callback accepts known host", func(t *testing.T) {
		tmpDir := t.TempDir()
		knownHostsPath := filepath.Join(tmpDir, "known_hosts")
		t.Setenv("SSH_KNOWN_HOSTS", knownHostsPath)

		client := NewClient("")
		callback, err := client.getSSHHostKeyCallback(t.Context(), SSHHostKeyVerificationAcceptNew)

		require.NoError(t, err,
			"unexpected error: %v", err)

		key := generateTestPublicKey(t)
		addr := &net.TCPAddr{IP: net.ParseIP("192.168.1.1"), Port: 22}

		err = callback("192.168.1.1:22", addr, key)

		require.NoError(t, err,
			"first callback returned error: %v", err)

		// A new client must reuse the persisted trust file.
		callback, err = NewClient("").getSSHHostKeyCallback(t.Context(), SSHHostKeyVerificationStrict)
		require.NoError(t, err)
		err = callback("192.168.1.1:22", addr, key)

		assert.NoError(t, err,
			"second callback returned error for known host: %v", err)
	})

	t.Run("callback detects host key mismatch", func(t *testing.T) {
		tmpDir := t.TempDir()
		knownHostsPath := filepath.Join(tmpDir, "known_hosts")
		t.Setenv("SSH_KNOWN_HOSTS", knownHostsPath)

		client := NewClient("")
		callback, err := client.getSSHHostKeyCallback(t.Context(), SSHHostKeyVerificationAcceptNew)

		require.NoError(t, err,
			"unexpected error: %v", err)

		key1 := generateTestPublicKey(t)
		key2 := generateTestPublicKeyVariant(t)
		addr := &net.TCPAddr{IP: net.ParseIP("192.168.1.1"), Port: 22}

		err = callback("192.168.1.1:22", addr, key1)

		require.NoError(t, err,
			"first callback returned error: %v", err)

		err = callback("192.168.1.1:22", addr, key2)
		if err == nil {
			assert.Fail(t, "expected error for host key mismatch, got nil")
		} else if !strings.Contains(err.Error(), "host key mismatch") {
			assert.Contains(t, err.Error(), "host key mismatch",
				"expected host key mismatch error, got: %v", err)
		}
	})
}

func TestValidatePath(t *testing.T) {
	t.Run("allows valid paths", func(t *testing.T) {
		tmpDir := t.TempDir()
		err := ValidatePath(tmpDir, "subdir/file.txt")

		assert.NoError(t, err,
			"expected valid path to be allowed: %v", err)
		assert.NoError(t, ValidatePath(tmpDir, "..docker/compose.yaml"),
			"expected dot-prefixed name to be allowed")
	})

	t.Run("rejects path traversal", func(t *testing.T) {
		tmpDir := t.TempDir()
		err := ValidatePath(tmpDir, "../../../etc/passwd")

		require.Error(t, err,
			"expected path traversal to be rejected")
		require.Error(t, ValidatePath(tmpDir, "../x"))
		assert.Error(t, ValidatePath(tmpDir, "a/../../x"))
	})

	t.Run("rejects absolute path escape", func(t *testing.T) {
		tmpDir := t.TempDir()
		err := ValidatePath(tmpDir, "foo/../../..")

		assert.Error(t, err,
			"expected path escape to be rejected")
	})
}

func writeFile(t *testing.T, dir, name string, content []byte) {
	t.Helper()
	targetPath := filepath.Join(dir, name)
	{
		err := os.MkdirAll(filepath.Dir(targetPath), 0o755)
		require.NoError(t, err,
			"failed to create parent directories for %s: %v", name, err)
	}
	{

		err := os.WriteFile(targetPath, content, 0o644)
		require.NoError(t, err,
			"failed to write file %s: %v", name, err)
	}
}

func minimalCompose() []byte {
	return []byte("services:\n  test:\n    image: alpine\n")
}

func TestWalkDirectory_BasicWalk(t *testing.T) {
	tmpDir := t.TempDir()
	writeFile(t, tmpDir, "compose.yaml", minimalCompose())
	writeFile(t, tmpDir, "file1.txt", []byte("hello world"))
	writeFile(t, tmpDir, "file2.txt", []byte("another file"))

	client := NewClient("")
	result, err := client.WalkDirectory(t.Context(), tmpDir, "compose.yaml", DirectoryWalkOptions{})

	require.NoError(t, err,
		"unexpected error: %v", err)

	assert.Equal(t, 3, result.TotalFiles,
		"expected 3 files, got %d", result.TotalFiles)

	assert.Len(t, result.Files, 3,
		"expected 3 entries in Files, got %d", len(result.Files))
}

func TestWalkDirectory_PreservesExecutableBit(t *testing.T) {
	tmpDir := t.TempDir()
	writeFile(t, tmpDir, "compose.yaml", minimalCompose())
	writeFile(t, tmpDir, "scripts/hook.sh", []byte("#!/bin/sh\necho hi\n"))
	writeFile(t, tmpDir, "README.md", []byte("readme"))
	{
		err := os.Chmod(filepath.Join(tmpDir, "scripts", "hook.sh"), 0o755)
		require.NoError(t, err,
			"chmod: %v", err)
	}

	client := NewClient("")
	result, err := client.WalkDirectory(t.Context(), tmpDir, "compose.yaml", DirectoryWalkOptions{})

	require.NoError(t, err,
		"unexpected error: %v", err)

	byPath := map[string]SyncFileInfo{}
	for _, f := range result.Files {
		byPath[f.RelativePath] = f
	}

	hook, ok := byPath[filepath.ToSlash("scripts/hook.sh")]

	require.True(t, ok,
		"expected scripts/hook.sh in walk result, got %v", byPath)

	assert.True(t, hook.Executable,
		"expected scripts/hook.sh to be reported Executable, got false")
	{

		readme, localOk := byPath["README.md"]
		assert.False(t, localOk && readme.Executable,
			"expected README.md to not be Executable")
	}
}

func TestWalkDirectory_MaxFilesLimit(t *testing.T) {
	tmpDir := t.TempDir()
	writeFile(t, tmpDir, "compose.yaml", minimalCompose())
	writeFile(t, tmpDir, "a.txt", []byte("a"))
	writeFile(t, tmpDir, "b.txt", []byte("b"))
	writeFile(t, tmpDir, "c.txt", []byte("c"))
	writeFile(t, tmpDir, "d.txt", []byte("d"))

	client := NewClient("")
	_, err := client.WalkDirectory(t.Context(), tmpDir, "compose.yaml", DirectoryWalkOptions{MaxFiles: 3})

	require.Error(t, err,
		"expected error for file count limit, got nil")

	assert.Contains(t, err.Error(), "file count limit exceeded",
		"expected 'file count limit exceeded' error, got: %v", err)
}

func TestWalkDirectory_MaxFilesUnlimited(t *testing.T) {
	tmpDir := t.TempDir()
	writeFile(t, tmpDir, "compose.yaml", minimalCompose())
	writeFile(t, tmpDir, "a.txt", []byte("a"))
	writeFile(t, tmpDir, "b.txt", []byte("b"))
	writeFile(t, tmpDir, "c.txt", []byte("c"))
	writeFile(t, tmpDir, "d.txt", []byte("d"))

	client := NewClient("")
	result, err := client.WalkDirectory(t.Context(), tmpDir, "compose.yaml", DirectoryWalkOptions{})

	require.NoError(t, err,
		"unexpected error: %v", err)

	assert.Equal(t, 5, result.TotalFiles,
		"expected 5 files, got %d", result.TotalFiles)
}

func TestWalkDirectory_MaxTotalSizeLimit(t *testing.T) {
	tmpDir := t.TempDir()
	writeFile(t, tmpDir, "compose.yaml", minimalCompose())
	writeFile(t, tmpDir, "big1.txt", []byte(strings.Repeat("x", 40)))
	writeFile(t, tmpDir, "big2.txt", []byte(strings.Repeat("y", 40)))

	client := NewClient("")
	_, err := client.WalkDirectory(t.Context(), tmpDir, "compose.yaml", DirectoryWalkOptions{MaxTotalSize: 50})

	require.Error(t, err,
		"expected error for total size limit, got nil")

	assert.Contains(t, err.Error(), "total size limit exceeded",
		"expected 'total size limit exceeded' error, got: %v", err)
}

func TestWalkDirectory_MaxTotalSizeUnlimited(t *testing.T) {
	tmpDir := t.TempDir()
	writeFile(t, tmpDir, "compose.yaml", minimalCompose())
	writeFile(t, tmpDir, "big1.txt", []byte(strings.Repeat("x", 500)))
	writeFile(t, tmpDir, "big2.txt", []byte(strings.Repeat("y", 500)))

	client := NewClient("")
	result, err := client.WalkDirectory(t.Context(), tmpDir, "compose.yaml", DirectoryWalkOptions{})

	require.NoError(t, err,
		"unexpected error: %v", err)

	assert.Equal(t, 3, result.TotalFiles,
		"expected 3 files, got %d", result.TotalFiles)
}

func TestWalkDirectory_MaxBinarySizeSkips(t *testing.T) {
	tmpDir := t.TempDir()
	writeFile(t, tmpDir, "compose.yaml", minimalCompose())
	// Binary content: null bytes mark the file as binary
	binaryContent := []byte{0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f, 0x10, 0x11, 0x12, 0x13}
	writeFile(t, tmpDir, "data.bin", binaryContent)

	client := NewClient("")
	result, err := client.WalkDirectory(t.Context(), tmpDir, "compose.yaml", DirectoryWalkOptions{MaxBinarySize: 5})

	require.NoError(t, err,
		"unexpected error: %v", err)

	assert.NotEqual(t, 0, result.SkippedBinaries,
		"expected at least one skipped binary file, got 0")
}

func TestWalkDirectory_MaxBinarySizeUnlimited(t *testing.T) {
	tmpDir := t.TempDir()
	writeFile(t, tmpDir, "compose.yaml", minimalCompose())
	binaryContent := []byte{0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f, 0x10, 0x11, 0x12, 0x13}
	writeFile(t, tmpDir, "data.bin", binaryContent)

	client := NewClient("")
	result, err := client.WalkDirectory(t.Context(), tmpDir, "compose.yaml", DirectoryWalkOptions{})

	require.NoError(t, err,
		"unexpected error: %v", err)

	assert.Equal(t, 0, result.SkippedBinaries,
		"expected no skipped binaries with unlimited size, got %d", result.SkippedBinaries)

	assert.Equal(t, 2, result.TotalFiles,
		"expected 2 files (compose + binary), got %d", result.TotalFiles)
}

func TestWalkDirectory_LargeTextFileNotSkippedByBinaryLimit(t *testing.T) {
	tmpDir := t.TempDir()
	writeFile(t, tmpDir, "compose.yaml", minimalCompose())
	writeFile(t, tmpDir, "notes.txt", []byte(strings.Repeat("plain text\n", 32)))

	client := NewClient("")
	result, err := client.WalkDirectory(t.Context(), tmpDir, "compose.yaml", DirectoryWalkOptions{MaxBinarySize: 16})

	require.NoError(t, err,
		"unexpected error: %v", err)

	assert.Equal(t, 0, result.SkippedBinaries,
		"expected no skipped binaries for large text file, got %d", result.SkippedBinaries)

	assert.Equal(t, 2, result.TotalFiles,
		"expected 2 files (compose + text), got %d", result.TotalFiles)
}

func TestWalkDirectory_ComposeInSubdirectory(t *testing.T) {
	tmpDir := t.TempDir()
	writeFile(t, tmpDir, "subdir/docker-compose.yml", minimalCompose())
	writeFile(t, tmpDir, "subdir/dynamic_config.yml", []byte("http:\n  routers: {}\n"))

	client := NewClient("")
	result, err := client.WalkDirectory(t.Context(), tmpDir, "subdir/docker-compose.yml", DirectoryWalkOptions{})

	require.NoError(t, err,
		"unexpected error: %v", err)

	paths := make([]string, 0, len(result.Files))
	for _, file := range result.Files {
		paths = append(paths, file.RelativePath)
	}

	expected := []string{"docker-compose.yml", "dynamic_config.yml"}
	if len(paths) != len(expected) {
		require.Len(t, paths, len(expected),
			"expected %d files, got %d (%v)", len(expected), len(paths), paths)
	}
	for _, want := range expected {
		found := slices.Contains(paths, want)

		require.True(t, found,
			"expected walked paths to include %q, got %v", want, paths)

	}
}

func TestWalkDirectory_NestedSiblingFile(t *testing.T) {
	tmpDir := t.TempDir()
	writeFile(t, tmpDir, "subdir/docker-compose.yml", minimalCompose())
	writeFile(t, tmpDir, "subdir/config/dynamic_config.yml", []byte("tls:\n  certificates: []\n"))

	client := NewClient("")
	result, err := client.WalkDirectory(t.Context(), tmpDir, "subdir/docker-compose.yml", DirectoryWalkOptions{})

	require.NoError(t, err,
		"unexpected error: %v", err)

	paths := make([]string, 0, len(result.Files))
	for _, file := range result.Files {
		paths = append(paths, file.RelativePath)
	}

	expected := []string{"docker-compose.yml", "config/dynamic_config.yml"}
	if len(paths) != len(expected) {
		require.Len(t, paths, len(expected),
			"expected %d files, got %d (%v)", len(expected), len(paths), paths)
	}
	for _, want := range expected {
		found := slices.Contains(paths, want)

		require.True(t, found,
			"expected walked paths to include %q, got %v", want, paths)

	}
}

func TestWalkDirectory_SpecialCharsInPath(t *testing.T) {
	tmpDir := t.TempDir()
	writeFile(t, tmpDir, "traefik (nl10)/docker-compose.yml", minimalCompose())
	writeFile(t, tmpDir, "traefik (nl10)/config/dynamic_config.yml", []byte("http:\n  middlewares: {}\n"))

	client := NewClient("")
	result, err := client.WalkDirectory(t.Context(), tmpDir, "traefik (nl10)/docker-compose.yml", DirectoryWalkOptions{})

	require.NoError(t, err,
		"unexpected error: %v", err)

	paths := make([]string, 0, len(result.Files))
	for _, file := range result.Files {
		paths = append(paths, file.RelativePath)
	}

	expected := []string{"docker-compose.yml", "config/dynamic_config.yml"}
	if len(paths) != len(expected) {
		require.Len(t, paths, len(expected),
			"expected %d files, got %d (%v)", len(expected), len(paths), paths)
	}
	for _, want := range expected {
		found := slices.Contains(paths, want)

		require.True(t, found,
			"expected walked paths to include %q, got %v", want, paths)

	}
}

func generateTestPublicKey(t *testing.T) ssh.PublicKey {
	t.Helper()

	pubKeyBytes := []byte{
		0x00, 0x00, 0x00, 0x0b, // key type length (11)
		's', 's', 'h', '-', 'e', 'd', '2', '5', '5', '1', '9', // "ssh-ed25519"
		0x00, 0x00, 0x00, 0x20, // key length (32)
		0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08,
		0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f, 0x10,
		0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18,
		0x19, 0x1a, 0x1b, 0x1c, 0x1d, 0x1e, 0x1f, 0x20,
	}

	key, err := ssh.ParsePublicKey(pubKeyBytes)
	require.NoError(t, err, "failed to parse test public key: %v", err)

	return key
}

func generateTestPublicKeyVariant(t *testing.T) ssh.PublicKey {
	t.Helper()

	pubKeyBytes := []byte{
		0x00, 0x00, 0x00, 0x0b, // key type length (11)
		's', 's', 'h', '-', 'e', 'd', '2', '5', '5', '1', '9', // "ssh-ed25519"
		0x00, 0x00, 0x00, 0x20, // key length (32)
		0xFF, 0xFE, 0xFD, 0xFC, 0xFB, 0xFA, 0xF9, 0xF8,
		0xF7, 0xF6, 0xF5, 0xF4, 0xF3, 0xF2, 0xF1, 0xF0,
		0xEF, 0xEE, 0xED, 0xEC, 0xEB, 0xEA, 0xE9, 0xE8,
		0xE7, 0xE6, 0xE5, 0xE4, 0xE3, 0xE2, 0xE1, 0xE0,
	}

	key, err := ssh.ParsePublicKey(pubKeyBytes)
	require.NoError(t, err, "failed to parse test public key variant: %v", err)

	return key
}

func TestPurgeScratchDirs(t *testing.T) {
	ctx := t.Context()
	workDir := t.TempDir()
	client := NewClient(workDir)

	staleDir := filepath.Join(workDir, "gitops-stale")
	freshDir := filepath.Join(workDir, "gitops-fresh")
	keepDir := filepath.Join(workDir, ".ssh")
	scratchFile := filepath.Join(workDir, "gitops-file")
	require.NoError(t, os.MkdirAll(staleDir, 0o755))
	require.NoError(t, os.MkdirAll(freshDir, 0o755))
	require.NoError(t, os.MkdirAll(keepDir, 0o700))
	knownHostsPath := filepath.Join(keepDir, "known_hosts")
	require.NoError(t, os.WriteFile(knownHostsPath, []byte("persisted trust"), 0o600))
	require.NoError(t, os.WriteFile(scratchFile, []byte("x"), 0o644))
	staleTime := time.Now().Add(-3 * time.Hour)
	require.NoError(t, os.Chtimes(staleDir, staleTime, staleTime))

	removed, err := client.PurgeScratchDirs(ctx, 2*time.Hour)
	require.NoError(t, err)
	assert.Equal(t, 1, removed, "only the stale clone dir should be removed")

	_, err = os.Stat(staleDir)
	require.ErrorIs(t, err, os.ErrNotExist, "stale clone dir should be removed")
	for _, p := range []string{freshDir, keepDir, knownHostsPath, scratchFile} {
		_, statErr := os.Stat(p)
		require.NoError(t, statErr, "must be kept by the age-cutoff purge: %s", p)
	}

	removed, err = client.PurgeScratchDirs(ctx, 0)
	require.NoError(t, err)
	assert.Equal(t, 1, removed, "boot sweep should remove the remaining clone dir")

	_, err = os.Stat(freshDir)
	require.ErrorIs(t, err, os.ErrNotExist, "boot sweep should remove fresh clone dirs")
	for _, p := range []string{keepDir, knownHostsPath, scratchFile} {
		_, statErr2 := os.Stat(p)
		require.NoError(t, statErr2, "boot sweep must keep non-scratch entries: %s", p)
	}

	t.Run("missing work dir is not an error", func(t *testing.T) {
		localRemoved, purgeErr := NewClient(filepath.Join(t.TempDir(), "missing")).PurgeScratchDirs(ctx, 0)
		require.NoError(t, purgeErr)
		assert.Equal(t, 0, localRemoved)
	})
}

func TestNormalizeURL(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{name: "schemeless gets https prefix", in: "github.com/org/repo.git", want: "https://github.com/org/repo.git"},
		{name: "https kept as-is", in: "https://github.com/org/repo.git", want: "https://github.com/org/repo.git"},
		{name: "ssh kept as-is", in: "ssh://git@github.com/org/repo.git", want: "ssh://git@github.com/org/repo.git"},
		{name: "git kept as-is", in: "git://github.com/org/repo.git", want: "git://github.com/org/repo.git"},
		{name: "scp-like kept as-is", in: "git@github.com:org/repo.git", want: "git@github.com:org/repo.git"},
		{name: "file scheme rejected", in: "file:///tmp/repo", wantErr: true},
		{name: "unsupported scheme rejected", in: "ftp://github.com/org/repo.git", wantErr: true},
		{name: "local path rejected", in: "/tmp/repo", wantErr: true},
		{name: "relative path rejected", in: "./repo", wantErr: true},
		{name: "home-relative path rejected", in: "~/repo", wantErr: true},
		{name: "empty rejected", in: "", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := normalizeURL(tc.in)
			if tc.wantErr {

				require.Error(t, err,
					"expected error, got %q", got)

				return
			}

			require.NoError(t, err,
				"unexpected error: %v", err)

			assert.Equal(t, tc.want, got,
				"expected %q, got %q", tc.want, got)
		})
	}
}

func TestBrowseTree_ListsSymlinksWithoutFollowingThemOutOfTheClone(t *testing.T) {
	repoPath := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(repoPath, "compose.yaml"), []byte("services: {}\n"), 0o644))
	require.NoError(t, os.Symlink("compose.yaml", filepath.Join(repoPath, "inside.yaml")))
	require.NoError(t, os.Symlink(filepath.Join(t.TempDir(), "outside.yaml"), filepath.Join(repoPath, "outside.yaml")))

	client := NewClient(t.TempDir())
	nodes, err := client.BrowseTree(t.Context(), repoPath, "")
	require.NoError(t, err)

	names := make([]string, 0, len(nodes))
	for _, node := range nodes {
		names = append(names, node.Name)
	}
	assert.ElementsMatch(t, []string{"compose.yaml", "inside.yaml", "outside.yaml"}, names)

	// The in-repo link resolves; the one pointing outside the clone is listed
	// but never read through.
	content, err := client.ReadFile(t.Context(), repoPath, "inside.yaml")
	require.NoError(t, err)
	assert.Equal(t, "services: {}\n", content)

	_, err = client.ReadFile(t.Context(), repoPath, "outside.yaml")
	require.Error(t, err)
}

func TestShallowCloneSHA256(t *testing.T) {
	ctx := t.Context()
	url, remote := newRemote(t, memory.WithObjectFormat(config.SHA256))
	worktree, err := remote.Worktree()
	require.NoError(t, err)
	for _, content := range [][]byte{[]byte("services: {}\n"), minimalCompose()} {
		require.NoError(t, util.WriteFile(worktree.Filesystem(), "compose.yaml", content, 0o644))
		_, err = worktree.Add("compose.yaml")
		require.NoError(t, err)
		_, err = worktree.Commit("update compose", &git.CommitOptions{Author: &object.Signature{Name: "Arcane", Email: "arcane@localhost", When: time.Now()}})
		require.NoError(t, err)
	}
	head, err := remote.Head()
	require.NoError(t, err)
	require.Len(t, head.Hash().String(), config.SHA256HexSize)

	client := NewClient(t.TempDir())
	branch, exists, err := client.RemoteBranchHead(ctx, url, "main", AuthConfig{AuthType: "none"})
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, head.Hash().String(), branch)
	path, err := client.Clone(ctx, url, "main", AuthConfig{AuthType: "none"}, 1)
	require.NoError(t, err)
	defer client.Discard(ctx, path)
	commit, err := client.GetCurrentCommit(ctx, path)
	require.NoError(t, err)
	assert.Equal(t, branch, commit)
	shallow, err := os.ReadFile(filepath.Join(path, ".git", "shallow"))
	require.NoError(t, err)
	assert.Equal(t, commit, strings.TrimSpace(string(shallow)))
	content, err := client.ReadFile(ctx, path, "compose.yaml")
	require.NoError(t, err)
	assert.Equal(t, string(minimalCompose()), content)

	t.Run("server without shallow support", func(t *testing.T) {
		var attempts atomic.Int32
		handler := backend.New(transport.MapLoader{"repo.git": remote.Storer})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				handler.ServeHTTP(w, r)
				return
			}
			attempts.Add(1)
			// Advertise fetch without shallow so go-git returns ErrShallowNotSupported.
			adv := packp.CapabilityAdv{Version: protocol.V2}
			adv.Capabilities.Set(capability.LsRefs)
			adv.Capabilities.Set(capability.FetchCmd)
			adv.Capabilities.Set(capability.ObjectFormat, config.SHA256.String())
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			assert.NoError(t, adv.Encode(w))
		}))
		defer server.Close()

		fullPath, cloneErr := client.Clone(t.Context(), server.URL+"/repo.git", "main", AuthConfig{}, 1)
		require.NoError(t, cloneErr)
		defer client.Discard(t.Context(), fullPath)
		assert.Equal(t, int32(2), attempts.Load())
		assert.FileNotExists(t, filepath.Join(fullPath, ".git", "shallow"))
		history, historyErr := client.DirectoryHistory(t.Context(), fullPath, "", 2)
		require.NoError(t, historyErr)
		require.Len(t, history, 2)
		assert.Equal(t, branch, history[0].Hash)
		compose, readErr := client.ReadFile(t.Context(), fullPath, "compose.yaml")
		require.NoError(t, readErr)
		assert.Equal(t, string(minimalCompose()), compose)
	})
}

func TestCloneRef(t *testing.T) {
	ctx := t.Context()
	repoURL, bareRepo := newRemote(t)

	commit1 := pushCommit(t, repoURL, "main", "v1 release", map[string]string{
		"Dockerfile": "FROM alpine:3.19\n",
		"v1.txt":     "only-in-v1\n",
	})

	_ = pushCommit(t, repoURL, "main", "v2 update", map[string]string{
		"Dockerfile": "FROM alpine:3.20\n",
		"v2.txt":     "added-in-v2\n",
	})
	featureCommit := pushCommit(t, repoURL, "feature/sub", "feature change", map[string]string{
		"Dockerfile": "FROM alpine:3.21\n",
	})

	require.NoError(t, bareRepo.Storer.SetReference(plumbing.NewHashReference(plumbing.NewTagReferenceName("v0.1.0"), plumbing.NewHash(commit1))))
	tagger := &object.Signature{Name: "Arcane", Email: "arcane@localhost", When: time.Now()}
	_, err := bareRepo.CreateTag("v0.2.0", plumbing.NewHash(commit1), &git.CreateTagOptions{
		Tagger:  tagger,
		Message: "annotated release v0.2.0",
	})
	require.NoError(t, err)
	require.NoError(t, bareRepo.Storer.SetReference(plumbing.NewHashReference(plumbing.ReferenceName("refs/pull/42/head"), plumbing.NewHash(featureCommit))))

	for _, tt := range []struct {
		name           string
		ref            string
		wantCommit     string
		wantDockerfile string
		absentFile     string
	}{
		{name: "branch", ref: "feature/sub", wantCommit: featureCommit, wantDockerfile: "FROM alpine:3.21\n"},
		{name: "lightweight tag", ref: "v0.1.0", wantCommit: commit1, wantDockerfile: "FROM alpine:3.19\n", absentFile: "v2.txt"},
		{name: "annotated tag", ref: "v0.2.0", wantCommit: commit1, wantDockerfile: "FROM alpine:3.19\n", absentFile: "v2.txt"},
		{name: "custom ref", ref: "refs/pull/42/head", wantCommit: featureCommit, wantDockerfile: "FROM alpine:3.21\n"},
		{name: "commit SHA", ref: commit1, wantCommit: commit1, wantDockerfile: "FROM alpine:3.19\n", absentFile: "v2.txt"},
		{name: "short commit SHA", ref: commit1[:7], wantCommit: commit1, wantDockerfile: "FROM alpine:3.19\n", absentFile: "v2.txt"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := NewClient(t.TempDir())
			repoPath, cloneErr := client.CloneRef(ctx, repoURL, tt.ref, AuthConfig{})
			require.NoError(t, cloneErr)
			t.Cleanup(func() { client.Discard(ctx, repoPath) })

			gotCommit, headErr := client.GetCurrentCommit(ctx, repoPath)
			require.NoError(t, headErr)
			assert.Equal(t, tt.wantCommit, gotCommit)

			dockerfile, readErr := client.ReadFile(ctx, repoPath, "Dockerfile")
			require.NoError(t, readErr)
			assert.Equal(t, tt.wantDockerfile, dockerfile)

			if tt.absentFile != "" {
				assert.False(t, client.FileExists(ctx, repoPath, tt.absentFile))
			}
		})
	}

	t.Run("missing ref cleans up scratch dir", func(t *testing.T) {
		workDir := t.TempDir()
		_, cloneErr := NewClient(workDir).CloneRef(ctx, repoURL, "does-not-exist", AuthConfig{})
		require.Error(t, cloneErr)

		entries, readDirErr := os.ReadDir(workDir)
		require.NoError(t, readDirErr)
		assert.Empty(t, entries)
	})
}
