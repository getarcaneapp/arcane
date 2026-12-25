package workspace

import (
	"archive/tar"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	mobyVolume "github.com/moby/moby/api/types/volume"
	mobyClient "github.com/moby/moby/client"

	"kit.getarcane.app/acfs"

	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/types/v3"
)

func newVolumeWorkspaceTestDockerClient(t *testing.T, server *httptest.Server) *mobyClient.Client {
	t.Helper()
	dockerClient, err := mobyClient.New(
		mobyClient.WithHost(server.URL),
		mobyClient.WithAPIVersion("1.41"),
		mobyClient.WithHTTPClient(server.Client()),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = dockerClient.Close() })
	return dockerClient
}

func TestValidateVolumeHelperSupport(t *testing.T) {
	var requests []string
	var options map[string]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.Path)
		if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/volumes/workspace-volume") {
			http.Error(w, "unexpected Docker request", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.MarshalWrite(w, mobyVolume.Volume{Name: "workspace-volume", Driver: "local", Options: options}); err != nil {
			t.Errorf("encode volume inspect response: %v", err)
		}
	}))
	t.Cleanup(server.Close)

	dockerService := newVolumeTestDockerService(t, newVolumeWorkspaceTestDockerClient(t, server))
	service := NewService(Dependencies{Docker: dockerService})

	require.NoError(t, service.validateVolumeHelperSupport(t.Context(), "workspace-volume"))
	require.Equal(t, []string{"GET /v1.41/volumes/workspace-volume"}, requests)

	options = map[string]string{"type": "nfs"}
	require.NoError(t, service.validateVolumeHelperSupport(t.Context(), "workspace-volume"))
	options = map[string]string{"type": "none"}
	require.Error(t, service.validateVolumeHelperSupport(t.Context(), "workspace-volume"))
	options = map[string]string{"o": "bind,rw"}
	require.Error(t, service.validateVolumeHelperSupport(t.Context(), "workspace-volume"))
}

func TestVolumeWorkspaceOriginalPathFollowsEarlierChanges(t *testing.T) {
	changes := []types.VolumeWorkspaceFileChange{
		{Operation: types.FileOpRename, RelativePath: "docs/old.txt", NewName: "new.txt"},
		{Operation: types.FileOpMove, RelativePath: "docs", NewParentPath: "archive"},
		{Operation: types.FileOpCreateFile, RelativePath: "fresh.txt", UploadIndex: new(0)},
		{Operation: types.FileOpRestoreFile, RelativePath: "restored", BackupID: "backup-id"},
	}
	original, existed := volumeWorkspaceOriginalPath(changes, "archive/docs/new.txt")
	require.True(t, existed)
	require.Equal(t, "docs/old.txt", original)

	original, existed = volumeWorkspaceOriginalPath(changes, "untouched.txt")
	require.True(t, existed)
	require.Equal(t, "untouched.txt", original)

	_, existed = volumeWorkspaceOriginalPath(changes, "fresh.txt")
	require.False(t, existed)
	_, existed = volumeWorkspaceOriginalPath(changes, "restored/file.txt")
	require.False(t, existed)
	_, existed = volumeWorkspaceOriginalPath(changes, "docs/other.txt")
	require.False(t, existed)
}

func TestValidateVolumeWorkspaceFileChangeOperationsAndMultipartMapping(t *testing.T) {
	first := 0
	second := 1
	tests := []types.VolumeWorkspaceFileChange{
		{Operation: types.FileOpCreateFile, RelativePath: "empty.txt", UploadIndex: &first},
		{Operation: types.FileOpUpdateFile, RelativePath: "first.bin", UploadIndex: &first},
		{Operation: types.FileOpCreateFile, RelativePath: "second.bin", UploadIndex: &second},
		{Operation: types.FileOpCreateFolder, RelativePath: "folder"},
		{Operation: types.FileOpRename, RelativePath: "old.txt", NewName: "new.txt"},
		{Operation: types.FileOpMove, RelativePath: "new.txt", NewParentPath: "folder"},
		{Operation: types.FileOpDelete, RelativePath: "folder", Recursive: true},
		{Operation: types.FileOpRestoreFile, RelativePath: "restored.txt", BackupID: "backup-id"},
	}
	for _, change := range tests {
		require.NoError(t, validateVolumeWorkspaceFileChange(change), change.Operation)
	}

	require.Error(t, validateVolumeWorkspaceFileChange(types.VolumeWorkspaceFileChange{
		Operation: types.FileOpUpdateFile, RelativePath: "missing.bin",
	}))
	require.Error(t, validateVolumeWorkspaceFileChange(types.VolumeWorkspaceFileChange{
		Operation: types.FileOpRestoreFile, RelativePath: "file.txt",
	}))
	require.Error(t, validateVolumeWorkspaceFileChange(types.VolumeWorkspaceFileChange{
		Operation: "unknown", RelativePath: "file.txt",
	}))
	require.Error(t, validateVolumeWorkspaceFileChange(types.VolumeWorkspaceFileChange{
		Operation: types.FileOpDelete, RelativePath: "../escape",
	}))
}

func TestVolumeWorkspaceBackupScopeCoversSourcesAndDestinations(t *testing.T) {
	changes := []types.VolumeWorkspaceFileChange{
		{Operation: types.FileOpRename, RelativePath: "docs/a.txt", NewName: "b.txt"},
		{Operation: types.FileOpMove, RelativePath: "cache", NewParentPath: "docs"},
		{Operation: types.FileOpCreateFile, RelativePath: "docs/a.txt/child", UploadIndex: new(0)},
	}
	scope, err := volumeWorkspaceBackupScope(changes)
	require.NoError(t, err)
	require.Equal(t, []string{"cache", "docs/a.txt", "docs/b.txt", "docs/cache"}, scope)
}

func TestNormalizeVolumeWorkspaceScopeCollapsesAbsentAncestors(t *testing.T) {
	require.Equal(t, []string{"cache", "docs"}, normalizeVolumeWorkspaceScope([]string{
		"docs/b.txt",
		"docs",
		"cache/item",
		"cache",
		"docs/a.txt",
		"cache",
	}))
}

func TestVolumeWorkspaceRollbackPathsRemovesDeepestFirst(t *testing.T) {
	backup := &volumeWorkspaceBackup{
		archives: []volumeWorkspaceBackupArchive{
			{relativePath: "docs/file.txt", archivePath: "/tmp/file.tar"},
			{relativePath: "cache", archivePath: "/tmp/cache.tar"},
		},
		absentEntries: []string{"docs/new/deep", "other"},
	}
	require.Equal(t, []string{"docs/new/deep", "docs/file.txt", "other", "cache"}, volumeWorkspaceRollbackPaths(backup))
}

func TestStageVolumeWorkspaceChangesClearsAndCopiesContentsInOneArchive(t *testing.T) {
	var execCommands [][]string
	var copiedArchives []map[string]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/containers/helper/archive"):
			if got := r.URL.Query().Get("path"); got != "/tmp/arcane-workspace" {
				t.Errorf("unexpected archive destination %q", got)
			}
			archive := make(map[string]string)
			tarReader := tar.NewReader(r.Body)
			for {
				header, err := tarReader.Next()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Errorf("read staging archive: %v", err)
					return
				}
				content, err := io.ReadAll(tarReader)
				if err != nil {
					t.Errorf("read staging archive content: %v", err)
					return
				}
				archive[header.Name] = string(content)
			}
			copiedArchives = append(copiedArchives, archive)
			w.WriteHeader(http.StatusOK)
		default:
			http.Error(w, "unexpected Docker request: "+r.Method+" "+r.URL.Path, http.StatusInternalServerError)
		}
	}))
	t.Cleanup(server.Close)

	dockerClient := newVolumeWorkspaceTestDockerClient(t, server)
	service := NewService(Dependencies{
		Docker: newVolumeTestDockerService(t, dockerClient),
		Exec: func(_ context.Context, containerID, _ string, cmd []string) (string, string, error) {
			require.Equal(t, "helper", containerID)
			execCommands = append(execCommands, cmd)
			return "", "", nil
		},
	})
	firstUpload := 0
	secondUpload := 1
	firstStaged, err := service.stageVolumeWorkspaceChanges(t.Context(), dockerClient, "helper", []types.VolumeWorkspaceFileChange{
		{UploadIndex: &firstUpload},
		{},
		{UploadIndex: &secondUpload},
	}, map[int][]byte{0: []byte("alpha"), 1: {}}, volumeWorkspaceWriteIdentity{})
	require.NoError(t, err)
	require.Equal(t, volumeWorkspaceStagedFile{path: "/tmp/arcane-workspace/change-0", size: 5}, firstStaged[0])
	require.Equal(t, volumeWorkspaceStagedFile{path: "/tmp/arcane-workspace/change-2", size: 0}, firstStaged[2])

	secondStaged, err := service.stageVolumeWorkspaceChanges(
		t.Context(),
		dockerClient,
		"helper",
		[]types.VolumeWorkspaceFileChange{
			{
				UploadIndex: &firstUpload,
			},
		},
		map[int][]byte{
			0: []byte(
				"second",
			),
		},
		volumeWorkspaceWriteIdentity{},
	)
	require.NoError(t, err)
	require.Equal(t, volumeWorkspaceStagedFile{path: "/tmp/arcane-workspace/change-0", size: 6}, secondStaged[0])

	require.Equal(t, [][]string{
		{"sh", "-c", "rm -rf -- /tmp/arcane-workspace && mkdir -p -- /tmp/arcane-workspace"},
		{"sh", "-c", "rm -rf -- /tmp/arcane-workspace && mkdir -p -- /tmp/arcane-workspace"},
	}, execCommands)
	require.Equal(t, []map[string]string{
		{"change-0": "alpha", "change-2": ""},
		{"change-0": "second"},
	}, copiedArchives)
}

func TestVolumeWorkspaceWriteIdentityFromConfigUser(t *testing.T) {
	root := volumeWorkspaceWriteIdentity{}
	for _, configUser := range []string{"", "root", "0", "0:0", "0:1000", "node", "1000:node", "99999999999999999999"} {
		require.Equalf(t, root, volumeWorkspaceWriteIdentityFromConfigUser(configUser), "config user %q", configUser)
	}
	require.Equal(t, volumeWorkspaceWriteIdentity{execUser: "1000", uid: 1000}, volumeWorkspaceWriteIdentityFromConfigUser("1000"))
	require.Equal(t, volumeWorkspaceWriteIdentity{execUser: "1000:1000", uid: 1000, gid: 1000}, volumeWorkspaceWriteIdentityFromConfigUser(" 1000:1000 "))
	require.Equal(t, volumeWorkspaceWriteIdentity{execUser: "1000:0", uid: 1000, gid: 0}, volumeWorkspaceWriteIdentityFromConfigUser("1000:0"))
}

func TestVolumeWorkspaceWritesUseRuntimeIdentity(t *testing.T) {
	type execRequest struct {
		user string
		cmd  []string
	}
	var execRequests []execRequest
	var archiveQueries []string
	var archiveHeaders []*tar.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/containers/helper/archive"):
			archiveQueries = append(archiveQueries, r.URL.Query().Get("copyUIDGID"))
			tarReader := tar.NewReader(r.Body)
			for {
				header, err := tarReader.Next()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Errorf("read staging archive: %v", err)
					return
				}
				archiveHeaders = append(archiveHeaders, header)
				if _, copyErr := io.Copy(io.Discard, tarReader); copyErr != nil {
					t.Errorf("read staging archive content: %v", copyErr)
					return
				}
			}
			w.WriteHeader(http.StatusOK)
		default:
			http.Error(w, "unexpected Docker request: "+r.Method+" "+r.URL.Path, http.StatusInternalServerError)
		}
	}))
	t.Cleanup(server.Close)

	dockerClient := newVolumeWorkspaceTestDockerClient(t, server)
	applyResponse, err := json.Marshal(acfs.ApplyResponse{Version: acfs.ProtocolVersion, Applied: 1})
	require.NoError(t, err)
	service := NewService(Dependencies{
		Docker: newVolumeTestDockerService(t, dockerClient),
		Exec: func(_ context.Context, _, execUser string, cmd []string) (string, string, error) {
			execRequests = append(execRequests, execRequest{user: execUser, cmd: cmd})
			return string(applyResponse), "", nil
		},
	})
	identity := volumeWorkspaceWriteIdentityFromConfigUser("1000:1000")
	uploadIndex := 0
	changes := []types.VolumeWorkspaceFileChange{{Operation: types.FileOpCreateFile, RelativePath: "config.txt", UploadIndex: &uploadIndex}}
	stagedFiles, err := service.stageVolumeWorkspaceChanges(t.Context(), dockerClient, "helper", changes, map[int][]byte{0: []byte("content")}, identity)
	require.NoError(t, err)
	require.NoError(t, service.executeVolumeWorkspaceACFSBatch(t.Context(), dockerClient, "helper", changes, stagedFiles, 0, identity))

	require.Len(t, execRequests, 2)
	require.Empty(t, execRequests[0].user)
	require.Equal(t, "1000:1000", execRequests[1].user)
	require.Equal(t, []string{"acfs", "apply", "--root", "/volume", "--staging", "/tmp/arcane-workspace", "--manifest", "manifest-0.json"}, execRequests[1].cmd)
	require.Equal(t, []string{"true", "true"}, archiveQueries)
	require.Len(t, archiveHeaders, 2)
	for _, header := range archiveHeaders {
		require.Equal(t, 1000, header.Uid)
		require.Equal(t, 1000, header.Gid)
	}
}

func newVolumeTestDockerService(t *testing.T, dockerClient *mobyClient.Client) *dockerInternal.DockerClientService {
	t.Helper()

	gormDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := gormDB.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, gormDB.AutoMigrate(&settingsInternal.SettingVariable{}))
	db := &database.DB{DB: gormDB}
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(t.Context()))) })
	return dockerInternal.NewDockerClientService(t.Context(), db, settingsService, dockerInternal.ClientServiceOptions{}).WithClient(dockerClient)
}
