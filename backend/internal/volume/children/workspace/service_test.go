package workspace

import (
	"archive/tar"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/containerd/errdefs"
	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"
	mobyVolume "github.com/moby/moby/api/types/volume"
	mobyClient "github.com/moby/moby/client"
	"gorm.io/gorm"

	acfstypes "kit.getarcane.app/acfs/types"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/volumes"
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

func TestUpdateVolumeWorkspaceRejectsEmptyManifest(t *testing.T) {
	err := (&Service{}).UpdateVolumeWorkspace(
		t.Context(),
		"volume",
		types.VolumeWorkspaceUpdateManifest{},
		nil,
		types.Actor{},
	)

	require.ErrorIs(t, err, common.ErrVolumeWorkspaceBadRequest)
}

func TestDecodeVolumeWorkspaceListSortsFolderEntries(t *testing.T) {
	trailingNewline := strings.NewReader("\n")
	folder, err := decodeVolumeWorkspaceList(io.MultiReader(strings.NewReader(`{"entries":[`+
		`{"name":"a.txt","path":"/docs/a.txt","mode":"-rw-r--r--","size":3},`+
		`{"name":"large.bin","path":"/docs/large.bin","mode":"-rw-r--r--","size":11},`+
		`{"name":"nested","path":"/docs/nested","mode":"drwxr-xr-x","size":4096,"isDirectory":true}`+
		`],"version":2}`), trailingNewline), 10, 10)
	require.NoError(t, err)
	require.Zero(t, trailingNewline.Len())
	require.False(t, folder.FileTreeTruncated)
	require.Len(t, folder.Files, 3)
	require.Equal(t, "docs/nested", folder.Files[0].RelativePath)
	require.Zero(t, folder.Files[0].Size)
	require.Equal(t, "docs/a.txt", folder.Files[1].RelativePath)
	require.True(t, folder.Files[1].Editable)
	require.Equal(t, types.FileReadOnlyTooLarge, folder.Files[2].ReadOnlyReason)

	empty, err := decodeVolumeWorkspaceList(strings.NewReader(`{"entries":[],"version":2}`), 10, 10)
	require.NoError(t, err)
	require.Empty(t, empty.Files)
}

func TestDecodeVolumeWorkspaceListStopsAtEntryLimit(t *testing.T) {
	source := io.MultiReader(
		strings.NewReader(`{"entries":[{"name":"z.txt","path":"/z.txt","mode":"-rw-r--r--"},{"name":"a","path":"/a","mode":"drwxr-xr-x","isDirectory":true},`),
		iotest.ErrReader(errors.New("read past the entry limit")),
	)
	folder, err := decodeVolumeWorkspaceList(source, 2, 10)
	require.NoError(t, err)
	require.True(t, folder.FileTreeTruncated)
	require.Equal(t, []string{"a", "z.txt"}, []string{folder.Files[0].RelativePath, folder.Files[1].RelativePath})
}

func TestDecodeVolumeWorkspaceListRejectsInvalidResponses(t *testing.T) {
	_, err := decodeVolumeWorkspaceList(strings.NewReader(`{"entries":[],"version":1}`), 10, 10)
	require.ErrorContains(t, err, "unsupported acfs protocol 1")
	_, err = decodeVolumeWorkspaceList(strings.NewReader(`{"entries":[]`), 10, 10)
	require.Error(t, err)
	_, err = decodeVolumeWorkspaceList(strings.NewReader(`[]`), 10, 10)
	require.Error(t, err)
	_, err = decodeVolumeWorkspaceList(strings.NewReader(`{"entries":[],"version":2}{}`), 10, 10)
	require.ErrorContains(t, err, "trailing data")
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

func TestVolumeWorkspaceFileContentResponse(t *testing.T) {
	const maxFileSizeBytes int64 = 10 * 1024 * 1024
	text := []byte("hello")
	below, err := volumeWorkspaceFileContentResponse("notes.txt", "regular", maxFileSizeBytes-1, text, maxFileSizeBytes)
	require.NoError(t, err)
	require.True(t, below.Editable)
	require.Equal(t, "hello", below.Content)

	atLimit, err := volumeWorkspaceFileContentResponse("notes.txt", "regular", maxFileSizeBytes, text, maxFileSizeBytes)
	require.NoError(t, err)
	require.True(t, atLimit.Editable)

	above, err := volumeWorkspaceFileContentResponse("notes.txt", "regular", maxFileSizeBytes+1, text, maxFileSizeBytes)
	require.NoError(t, err)
	require.False(t, above.Editable)
	require.Equal(t, types.FileReadOnlyTooLarge, above.ReadOnlyReason)

	binaryContent, err := volumeWorkspaceFileContentResponse("data.bin", "regular", 2, []byte{0xff, 0x00}, maxFileSizeBytes)
	require.NoError(t, err)
	require.Equal(t, types.FileReadOnlyBinary, binaryContent.ReadOnlyReason)

	special, err := volumeWorkspaceFileContentResponse("pipe", "special", 0, nil, maxFileSizeBytes)
	require.NoError(t, err)
	require.Equal(t, types.FileReadOnlySpecial, special.ReadOnlyReason)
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

func TestVolumeWorkspaceHelperScriptsUseSupportedTooling(t *testing.T) {
	helperScripts := []string{
		volumeWorkspaceValidatePathScript,
		volumeWorkspaceBackupCreateScript,
	}
	scripts := strings.Join(helperScripts, "\n")
	for _, unsupported := range []string{
		"if [",
		"elif [",
		"while [",
		"test ",
		"local ",
		"find -P",
		"-printf",
		"sort -z",
		"xargs",
		"cat --",
		"dirname",
		"install ",
		"--files-from",
		"tar -r",
		"$((",
	} {
		require.NotContains(t, scripts, unsupported)
	}
	require.Contains(t, volumeWorkspaceBackupCreateScript, `printf 'absent\0%s\0'`)
	require.Contains(t, volumeWorkspaceBackupCreateScript, `cd "$parent"`)
	require.NotContains(t, volumeWorkspaceBackupCreateScript, " -C ")
	if shellPath, err := exec.LookPath("sh"); err == nil {
		for index, script := range helperScripts {
			output, syntaxErr := exec.Command(shellPath, "-n", "-c", script).CombinedOutput()
			require.NoErrorf(t, syntaxErr, "helper script %d has invalid syntax: %s", index, output)
		}
	}
}

func TestClassifyVolumeWorkspaceExecError(t *testing.T) {
	base := errors.New("exit status 1")
	require.ErrorIs(t, classifyVolumeWorkspaceExecError(base, "ARCANE_SYMLINK", "execute"), common.ErrVolumeWorkspaceForbidden)
	require.ErrorIs(t, classifyVolumeWorkspaceExecError(base, "ARCANE_NOT_FOUND", "execute"), common.ErrVolumeWorkspaceNotFound)
	require.ErrorIs(t, classifyVolumeWorkspaceExecError(base, "ARCANE_COLLISION", "execute"), common.ErrVolumeWorkspaceBadRequest)
	require.ErrorIs(t, classifyVolumeWorkspaceExecError(base, "unexpected", "execute"), base)
}

func TestClassifyVolumeWorkspaceHelperSupportError(t *testing.T) {
	require.ErrorIs(t, classifyVolumeWorkspaceHelperSupportError(errdefs.ErrNotFound), common.ErrVolumeWorkspaceNotFound)
	require.ErrorIs(t, classifyVolumeWorkspaceHelperSupportError(errors.New("volume uses a custom mount configuration")), common.ErrVolumeWorkspaceBadRequest)
	unexpected := errors.New("docker unavailable")
	require.ErrorIs(t, classifyVolumeWorkspaceHelperSupportError(unexpected), unexpected)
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
	applyResponse, err := json.Marshal(acfstypes.ApplyResponse{Version: acfstypes.ProtocolVersion, Applied: 1})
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

func TestCreateVolumeWorkspaceMutationContainerUsesDedicatedBackupHelper(t *testing.T) {
	var createRequest struct {
		HostConfig *mobyContainer.HostConfig `json:"HostConfig"`
	}
	createCalls := 0
	removeCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/containers/create"):
			createCalls++
			if err := json.UnmarshalRead(r.Body, &createRequest); err != nil {
				t.Errorf("decode container create request: %v", err)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, map[string]any{"Id": "restore-helper", "Warnings": []string{}})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/containers/restore-helper/start"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/containers/restore-helper"):
			removeCalls++
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "unexpected Docker request: "+r.Method+" "+r.URL.Path, http.StatusInternalServerError)
		}
	}))
	t.Cleanup(server.Close)

	dockerClient := newVolumeWorkspaceTestDockerClient(t, server)
	acquireCalls := 0
	service := NewService(Dependencies{
		Docker: newVolumeTestDockerService(t, dockerClient),
		AcquireHelper: func(context.Context, string) (string, func(), error) {
			acquireCalls++
			return "cached-helper", func() {}, nil
		},
		HelperImage: func(context.Context) (string, error) {
			return volumes.ToolsImage(""), nil
		},
		BackupStorageMount: func(_ context.Context, _ *mobyClient.Client, target string, readOnly bool) (mobyMount.Mount, error) {
			return mobyMount.Mount{Type: mobyMount.TypeVolume, Source: "arcane-backups", Target: target, ReadOnly: readOnly}, nil
		},
	})

	containerID, cleanup, err := service.createVolumeWorkspaceMutationContainer(t.Context(), "workspace-volume", true)
	require.NoError(t, err)
	require.Equal(t, "restore-helper", containerID)
	require.Equal(t, 1, createCalls)
	require.Zero(t, acquireCalls, "the dedicated helper must not replace the shared one")
	require.NotNil(t, createRequest.HostConfig)
	require.Equal(t, []string{"workspace-volume:/volume"}, createRequest.HostConfig.Binds)
	require.Len(t, createRequest.HostConfig.Mounts, 1)
	require.Equal(t, "arcane-backups", createRequest.HostConfig.Mounts[0].Source)
	require.Equal(t, "/backups", createRequest.HostConfig.Mounts[0].Target)
	require.True(t, createRequest.HostConfig.Mounts[0].ReadOnly)

	cleanup()
	require.Equal(t, 1, removeCalls)
}

func TestVolumeWorkspaceScriptsAgainstToolsImage(t *testing.T) {
	if os.Getenv("ARCANE_VOLUME_WORKSPACE_DOCKER_TEST") != "1" {
		t.Skip("set ARCANE_VOLUME_WORKSPACE_DOCKER_TEST=1 to run the helper image integration test")
	}
	dockerPath, err := exec.LookPath("docker")
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	runDocker := func(args ...string) string {
		t.Helper()
		output, combinedOutputErr := exec.CommandContext(ctx, dockerPath, args...).CombinedOutput()
		require.NoErrorf(t, combinedOutputErr, "docker %s\n%s", strings.Join(args, " "), output)
		return string(output)
	}
	runInVolume := func(volumeName, outerScript string, args ...string) string {
		t.Helper()
		dockerArgs := []string{"run", "--rm", "-v", volumeName + ":/volume", volumes.ToolsImage(""), "sh", "-c", outerScript, "sh"}
		dockerArgs = append(dockerArgs, args...)
		return runDocker(dockerArgs...)
	}

	volumeName := "arcane-workspace-test-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	runDocker("volume", "create", volumeName)
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.WithoutCancel(t.Context()), 30*time.Second)
		defer cleanupCancel()
		_, _ = exec.CommandContext(cleanupCtx, dockerPath, "volume", "rm", volumeName).CombinedOutput()
	})

	runInVolume(volumeName, `mkdir -p /volume/folder/nested
printf child > /volume/folder/nested/child.txt
printf hidden > /volume/.hidden
printf alpha > /volume/z.txt`)
	rootFolder, err := decodeVolumeWorkspaceList(strings.NewReader(runInVolume(volumeName, `acfs list --root /volume --path /`)), 100, 100)
	require.NoError(t, err)
	require.Equal(t, []string{"folder", ".hidden", "z.txt"}, []string{rootFolder.Files[0].RelativePath, rootFolder.Files[1].RelativePath, rootFolder.Files[2].RelativePath})
	nestedFolder, err := decodeVolumeWorkspaceList(strings.NewReader(runInVolume(volumeName, `acfs list --root /volume --path /folder/nested`)), 100, 100)
	require.NoError(t, err)
	require.Equal(t, "folder/nested/child.txt", nestedFolder.Files[0].RelativePath)

	runInVolume(volumeName, `set -e
mkdir -p /tmp/staging
printf one > /tmp/staging/change-0
printf '%s' '{"changes":[{"operation":"create_folder","path":"/nested"},{"operation":"create_file","path":"/nested/a.txt","stagedName":"change-0","size":3}],"version":2}' > /tmp/staging/manifest.json
acfs apply --root /volume --staging /tmp/staging --manifest manifest.json >/dev/null`)
	require.Equal(t, "644 3\n", runInVolume(volumeName, `stat -c '%a %s' /volume/nested/a.txt`))
	runInVolume(volumeName, `set -e
mkdir -p /tmp/staging
printf updated > /tmp/staging/change-0
printf '%s' \
  '{"changes":[{"operation":"update_file","path":"/nested/a.txt","stagedName":"change-0","size":7},{"op' \
  'eration":"rename","path":"/nested/a.txt","targetPath":"/nested/b.txt"},{"operation":"create_folder",' \
  '"path":"/dest"},{"operation":"move","path":"/nested/b.txt","targetPath":"/dest/b.txt"}],"version":2}' > /tmp/staging/manifest.json
acfs apply --root /volume --staging /tmp/staging --manifest manifest.json >/dev/null`)
	require.Equal(t, "updated", runInVolume(volumeName, `head -c 7 /volume/dest/b.txt`))

	restored := runInVolume(volumeName, `set -e
sh -c "$1" sh dest/b.txt /tmp/backup.tar >/dev/null
acfs remove --root /volume --path /dest/b.txt
tar -xf /tmp/backup.tar -C /volume/dest
head -c 7 /volume/dest/b.txt`, volumeWorkspaceBackupCreateScript)
	require.Equal(t, "updated", restored)

	runInVolume(volumeName, `mkdir -p "/volume/Test Folder"
printf spaced > "/volume/Test Folder/file.txt"`)
	spacedRestored := runInVolume(volumeName, `set -e
sh -c "$1" sh "Test Folder" /tmp/space-backup.tar >/dev/null
rm -rf "/volume/Test Folder"
tar -xf /tmp/space-backup.tar -C /volume
head -c 6 "/volume/Test Folder/file.txt"`, volumeWorkspaceBackupCreateScript)
	require.Equal(t, "spaced", spacedRestored)

	missing := runInVolume(volumeName, `set -e
sh -c "$1" sh test.txt /tmp/missing-backup.tar
if stat -c '%A' -- /tmp/missing-backup.tar >/dev/null 2>&1; then exit 1; fi`, volumeWorkspaceBackupCreateScript)
	require.Equal(t, "absent\x00test.txt\x00", missing)

	missingNested := runInVolume(volumeName, `set -e
sh -c "$1" sh "New Folder/test.txt" /tmp/missing-nested-backup.tar
if stat -c '%A' -- /tmp/missing-nested-backup.tar >/dev/null 2>&1; then exit 1; fi`, volumeWorkspaceBackupCreateScript)
	require.Equal(t, "absent\x00New Folder\x00", missingNested)
}

func newVolumeTestDockerService(t *testing.T, dockerClient *mobyClient.Client) *dockerInternal.DockerClientService {
	t.Helper()

	gormDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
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
