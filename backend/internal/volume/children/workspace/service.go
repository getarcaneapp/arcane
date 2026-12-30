package workspace

import (
	"archive/tar"
	"bytes"
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/containerd/errdefs"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/docker/compat"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/volumes"
	"getarcane.dev/arcane/v3/pkg/workspace"
	"getarcane.dev/types/v3"
)

type (
	Dependencies struct {
		Docker             *dockerInternal.DockerClientService
		Events             *eventInternal.EventService
		Locks              *concurrency.KeyedMutex
		AcquireHelper      func(ctx context.Context, volumeName string) (string, func(), error)
		RequireACFS        func(ctx context.Context, volumeName, containerID string) (bool, error)
		Exec               func(ctx context.Context, containerID, execUser string, cmd []string) (string, string, error)
		HelperImage        func(ctx context.Context) (string, error)
		BackupStorageMount func(ctx context.Context, dockerClient *mobyClient.Client, target string, readOnly bool) (mobyMount.Mount, error)
		RestoreFile        func(ctx context.Context, opts types.VolumeBackupFileRestoreOptions) (string, error)
		Settings           *settingsInternal.SettingsService
	}

	Service struct {
		deps Dependencies
	}

	volumeWorkspaceReadStream struct {
		ctx       context.Context
		err       error
		cancel    context.CancelFunc
		stopClose func() bool
		pipe      *io.PipeReader
		done      <-chan error
		cleanup   func()
		remaining int64
		once      sync.Once
	}

	volumeWorkspaceWriteIdentity struct {
		execUser string
		uid      int
		gid      int
	}

	volumeWorkspaceStagedFile struct {
		path string
		size int64
	}

	volumeWorkspaceStagedContent struct {
		content io.ReadCloser
		name    string
		size    int64
	}

	volumeWorkspaceBackupArchive struct {
		relativePath string
		archivePath  string
	}

	volumeWorkspaceBackup struct {
		archives      []volumeWorkspaceBackupArchive
		absentEntries []string
	}
)

const (
	volumeWorkspaceValidatePathScript = `set -e
allow_missing="$1"
shift
for rel do
cur=/volume
remaining=$rel
while :; do
  case "$remaining" in '') break ;; esac
  case "$remaining" in
    */*) segment=${remaining%%/*}; remaining=${remaining#*/} ;;
    *) segment=$remaining; remaining= ;;
  esac
  cur="$cur/$segment"
  if mode=$(stat -c '%A' -- "$cur" 2>/dev/null); then
    case "$mode" in l*) echo ARCANE_SYMLINK >&2; exit 42 ;; esac
  else
    case "$allow_missing" in 1) continue 2 ;; esac
    echo ARCANE_NOT_FOUND >&2
    exit 44
  fi
  case "$remaining" in
    '') ;;
    *) case "$mode" in d*) ;; *) echo ARCANE_NOT_DIRECTORY >&2; exit 47 ;; esac ;;
  esac
done
done`
	volumeWorkspaceBackupCreateScript = `set -e
while :; do
case $# in 0) break ;; esac
rel="$1"
archive="$2"
shift 2
cur=/volume
current=
remaining=$rel
while :; do
  case "$remaining" in '') break ;; esac
  case "$remaining" in
    */*) segment=${remaining%%/*}; remaining=${remaining#*/} ;;
    *) segment=$remaining; remaining= ;;
  esac
  case "$current" in '') current=$segment ;; *) current="$current/$segment" ;; esac
  cur="$cur/$segment"
  if mode=$(stat -c '%A' -- "$cur" 2>/dev/null); then
    case "$mode" in l*) echo ARCANE_SYMLINK >&2; exit 42 ;; esac
  else
    printf 'absent\0%s\0' "$current"
    continue 2
  fi
  case "$remaining" in
    '') ;;
    *) case "$mode" in d*) ;; *) echo ARCANE_NOT_DIRECTORY >&2; exit 47 ;; esac ;;
  esac
done
case "$rel" in
  */*) parent="/volume/${rel%/*}"; entry=${rel##*/} ;;
  *) parent=/volume; entry=$rel ;;
esac
cd "$parent"
tar -cf "$archive" "./$entry"
printf 'present\0'
done`
	volumeWorkspaceHelperBatchSize = 100
)

func NewService(deps Dependencies) *Service {
	return &Service{deps: deps}
}

func (s *Service) MaxFileSizeBytes(ctx context.Context) int64 {
	return workspace.MaxFileSizeBytes(s.deps.Settings.GetIntSetting(ctx, "volumeWorkspaceMaxFileSizeMb"))
}

func (s *Service) GetVolumeWorkspace(ctx context.Context, volumeName, folderPath string) (*types.Workspace, error) {
	defer s.deps.Locks.RLock(volumeName)()

	totalStartedAt := time.Now()
	defer func() {
		slog.DebugContext(ctx, "volume workspace load completed", "volume", volumeName, "path", folderPath, "totalDuration", time.Since(totalStartedAt))
	}()

	inspectionStartedAt := time.Now()
	if err := s.validateVolumeHelperSupport(ctx, volumeName); err != nil {
		return nil, classifyVolumeWorkspaceHelperSupportError(err)
	}
	slog.DebugContext(ctx, "volume workspace inspection completed", "volume", volumeName, "duration", time.Since(inspectionStartedAt))
	rel := ""
	if strings.TrimSpace(folderPath) != "" {
		var err error
		if rel, err = kit.NormalizeRelativePath(folderPath); err != nil {
			return nil, common.Classify(common.ErrVolumeWorkspaceForbidden, fmt.Errorf("invalid volume workspace path: %w", err))
		}
	}

	helperStartedAt := time.Now()
	containerID, cleanup, err := s.deps.AcquireHelper(ctx, volumeName)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	listLimit, err := s.deps.RequireACFS(ctx, volumeName, containerID)
	if err != nil {
		return nil, err
	}
	slog.DebugContext(ctx, "volume workspace helper acquired", "volume", volumeName, "containerId", containerID, "duration", time.Since(helperStartedAt))

	listStartedAt := time.Now()
	folder, err := s.listVolumeWorkspaceFolder(ctx, containerID, rel, listLimit)
	if err != nil {
		return nil, err
	}
	slog.DebugContext(ctx, "volume workspace folder listed", "volume", volumeName, "fileCount", len(folder.Files), "truncated", folder.FileTreeTruncated, "duration", time.Since(listStartedAt))
	return folder, nil
}

func (s *Service) listVolumeWorkspaceFolder(ctx context.Context, containerID, relativePath string, listLimit bool) (*types.Workspace, error) {
	dockerClient, err := s.deps.Docker.GetClient(ctx)
	if err != nil {
		return nil, err
	}
	maxEntries := s.deps.Settings.GetIntSetting(ctx, "volumeWorkspaceMaxEntries")
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	pipeReader, pipeWriter := io.Pipe()
	// io.PipeReader.CloseWithError always returns nil.
	stopClose := context.AfterFunc(workCtx, func() { _ = pipeReader.CloseWithError(workCtx.Err()) })
	defer stopClose()
	var stderr bytes.Buffer
	done := make(chan error, 1)
	go func() {
		exitCode, execErr := docker.ExecInContainer(workCtx, dockerClient, docker.ExecRequest{
			Stdout:      pipeWriter,
			Stderr:      &stderr,
			ContainerID: containerID,
			Options: mobyClient.ExecCreateOptions{
				AttachStdout: true,
				AttachStderr: true,
				Cmd:          slices.Concat([]string{"acfs", "list", "--root", "/volume", "--path", "/" + relativePath}, kit.Ternary(listLimit, []string{"--limit", strconv.Itoa(maxEntries)}, nil)),
			},
		})
		if execErr == nil && exitCode != 0 {
			execErr = fmt.Errorf("acfs list exited with code %d", exitCode)
		}
		_ = pipeWriter.CloseWithError(execErr)
		done <- execErr
	}()

	folder, parseErr := decodeVolumeWorkspaceList(pipeReader, maxEntries, s.MaxFileSizeBytes(ctx))
	stopped := parseErr != nil || folder.FileTreeTruncated
	if stopped {
		cancel()
		_ = pipeReader.CloseWithError(parseErr)
	}
	execErr := <-done
	_ = pipeReader.Close()
	if execErr != nil && (!stopped || ctx.Err() != nil || !errors.Is(execErr, context.Canceled)) {
		return nil, classifyVolumeWorkspaceExecError(execErr, stderr.String(), "list volume workspace folder")
	}
	if parseErr != nil {
		return nil, fmt.Errorf("parse volume workspace folder: %w", parseErr)
	}
	return folder, nil
}

func (s *Service) GetVolumeWorkspaceFile(ctx context.Context, volumeName, relativePath string) (*types.WorkspaceFileContent, error) {
	defer s.deps.Locks.RLock(volumeName)()

	if err := s.validateVolumeHelperSupport(ctx, volumeName); err != nil {
		return nil, classifyVolumeWorkspaceHelperSupportError(err)
	}
	rel, err := kit.NormalizeRelativePath(relativePath)
	if err != nil {
		return nil, common.Classify(common.ErrVolumeWorkspaceForbidden, fmt.Errorf("invalid volume workspace path: %w", err))
	}
	containerID, cleanup, err := s.deps.AcquireHelper(ctx, volumeName)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	if _, requireVolumeHelperACFSErr := s.deps.RequireACFS(ctx, volumeName, containerID); requireVolumeHelperACFSErr != nil {
		return nil, requireVolumeHelperACFSErr
	}
	stdout, stderr, err := s.deps.Exec(ctx, containerID, "", []string{
		"acfs", "stat", "--root", "/volume", "--path", "/" + rel,
	})
	if err != nil {
		return nil, classifyVolumeWorkspaceExecError(err, stderr, "inspect volume workspace file")
	}
	var statResponse acfs.StatResponse
	if unmarshalErr := json.Unmarshal([]byte(stdout), &statResponse); unmarshalErr != nil {
		return nil, fmt.Errorf("parse volume workspace stat: %w", unmarshalErr)
	}
	if statResponse.Version != acfs.ProtocolVersion {
		return nil, fmt.Errorf("unsupported acfs protocol %d", statResponse.Version)
	}
	entry := statResponse.Entry
	if entry.IsSymlink {
		return &types.WorkspaceFileContent{Path: "/" + rel, RelativePath: rel, Name: path.Base(rel), Size: entry.Size, ReadOnlyReason: types.FileReadOnlySymlink}, nil
	}
	if entry.IsDirectory {
		return nil, common.Classify(common.ErrVolumeWorkspaceBadRequest, errors.New("path is a directory"))
	}
	if entry.IsDirectory || entry.IsSymlink || !strings.HasPrefix(entry.Mode, "-") {
		return volumeWorkspaceFileContentResponse(rel, "special", entry.Size, nil, s.MaxFileSizeBytes(ctx))
	}
	maxFileSizeBytes := s.MaxFileSizeBytes(ctx)
	if entry.Size > maxFileSizeBytes {
		return volumeWorkspaceFileContentResponse(rel, "regular", entry.Size, nil, maxFileSizeBytes)
	}

	previewLimit := maxFileSizeBytes
	if previewLimit < math.MaxInt64 {
		previewLimit++
	}
	reader, size, err := s.startVolumeWorkspaceRead(ctx, containerID, rel, previewLimit, func() {})
	if err != nil {
		return nil, fmt.Errorf("read volume workspace file: %w", err)
	}
	content, err := readVolumeWorkspaceContent(reader, size)
	if err != nil {
		return nil, err
	}
	if size > maxFileSizeBytes {
		return volumeWorkspaceFileContentResponse(rel, "regular", size, nil, maxFileSizeBytes)
	}
	return volumeWorkspaceFileContentResponse(rel, "regular", size, content, maxFileSizeBytes)
}

func readVolumeWorkspaceContent(reader io.ReadCloser, size int64) ([]byte, error) {
	content := make([]byte, size)
	_, readErr := io.ReadFull(reader, content)
	if readErr == nil {
		// The stream checks for trailing bytes and exec errors on the read after the payload.
		_, readErr = io.Copy(io.Discard, reader)
	}
	closeErr := reader.Close()
	if readErr != nil {
		return nil, fmt.Errorf("read volume workspace file content: %w", readErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close volume workspace file content: %w", closeErr)
	}
	return content, nil
}

func (s *Service) DownloadVolumeWorkspaceFile(ctx context.Context, volumeName, relativePath string) (io.ReadCloser, int64, error) {
	unlock := s.deps.Locks.RLock(volumeName)
	if err := s.validateVolumeHelperSupport(ctx, volumeName); err != nil {
		unlock()
		return nil, 0, classifyVolumeWorkspaceHelperSupportError(err)
	}
	rel, err := kit.NormalizeRelativePath(relativePath)
	if err != nil {
		unlock()
		return nil, 0, common.Classify(common.ErrVolumeWorkspaceForbidden, fmt.Errorf("invalid volume workspace path: %w", err))
	}
	containerID, cleanup, err := s.deps.AcquireHelper(ctx, volumeName)
	if err != nil {
		unlock()
		return nil, 0, err
	}
	cleanupAndUnlock := func() {
		cleanup()
		unlock()
	}
	if _, requireVolumeHelperACFSErr := s.deps.RequireACFS(ctx, volumeName, containerID); requireVolumeHelperACFSErr != nil {
		cleanupAndUnlock()
		return nil, 0, requireVolumeHelperACFSErr
	}
	return s.startVolumeWorkspaceRead(ctx, containerID, rel, 0, cleanupAndUnlock)
}

func (r *volumeWorkspaceReadStream) Read(buffer []byte) (int, error) {
	if r.remaining == 0 {
		var extra [1]byte
		read, readErr := r.pipe.Read(extra[:])
		closeErr := r.Close()
		if read != 0 {
			return 0, errors.New("acfs read emitted bytes beyond its framed payload")
		}
		if closeErr != nil {
			return 0, closeErr
		}
		return 0, kit.Ternary(readErr != nil && !errors.Is(readErr, io.EOF), readErr, io.EOF)
	}
	if int64(len(buffer)) > r.remaining {
		buffer = buffer[:r.remaining]
	}
	read, err := r.pipe.Read(buffer)
	r.remaining -= int64(read)
	if err != nil && r.remaining > 0 {
		closeErr := r.Close()
		if closeErr != nil {
			return read, errors.Join(err, closeErr)
		}
	}
	return read, err
}

func (r *volumeWorkspaceReadStream) Close() error {
	r.once.Do(func() {
		r.stopClose()
		r.cancel()
		_ = r.pipe.Close()
		r.err = <-r.done
		if r.ctx.Err() == nil && errors.Is(r.err, context.Canceled) {
			r.err = nil
		}
		r.cleanup()
	})
	return r.err
}

func (s *Service) startVolumeWorkspaceRead(ctx context.Context, containerID, relativePath string, limit int64, cleanup func()) (io.ReadCloser, int64, error) {
	dockerClient, err := s.deps.Docker.GetClient(ctx)
	if err != nil {
		cleanup()
		return nil, 0, err
	}
	workCtx, cancel := context.WithCancel(ctx)
	pipeReader, pipeWriter := io.Pipe()
	// io.PipeReader.CloseWithError always returns nil.
	stopClose := context.AfterFunc(workCtx, func() { _ = pipeReader.CloseWithError(workCtx.Err()) })
	done := make(chan error, 1)
	cmd := []string{"acfs", "read", "--root", "/volume", "--path", "/" + relativePath}
	if limit > 0 {
		cmd = append(cmd, "--limit", strconv.FormatInt(limit, 10))
	}
	go func() {
		var stderr bytes.Buffer
		exitCode, execErr := docker.ExecInContainer(workCtx, dockerClient, docker.ExecRequest{
			Stdout:      pipeWriter,
			Stderr:      &stderr,
			ContainerID: containerID,
			Options: mobyClient.ExecCreateOptions{
				AttachStdout: true,
				AttachStderr: true,
				Cmd:          cmd,
			},
		})
		if execErr == nil && exitCode != 0 {
			execErr = fmt.Errorf("acfs read exited with code %d", exitCode)
		}
		if execErr != nil {
			execErr = classifyVolumeWorkspaceExecError(execErr, stderr.String(), "read volume workspace file")
		}
		stopClose()
		_ = pipeWriter.CloseWithError(execErr)
		done <- execErr
	}()

	payloadSize, err := acfs.ReadStreamHeader(pipeReader)
	if err != nil {
		cancel()
		_ = pipeReader.CloseWithError(err)
		execErr := <-done
		cleanup()
		if execErr != nil && (ctx.Err() != nil || !errors.Is(execErr, context.Canceled)) {
			return nil, 0, execErr
		}
		return nil, 0, fmt.Errorf("parse volume workspace read header: %w", err)
	}
	if payloadSize > math.MaxInt64 || (limit > 0 && payloadSize > uint64(min(limit, math.MaxInt))) {
		cancel()
		_ = pipeReader.Close()
		if execErr := <-done; execErr != nil && !errors.Is(execErr, context.Canceled) {
			slog.DebugContext(ctx, "volume workspace read exec failed after rejecting oversized file", "error", execErr)
		}
		cleanup()
		return nil, 0, errors.New("volume workspace file is too large")
	}
	size := int64(payloadSize)
	return &volumeWorkspaceReadStream{
		ctx:       ctx,
		cancel:    cancel,
		stopClose: stopClose,
		pipe:      pipeReader,
		done:      done,
		cleanup:   cleanup,
		remaining: size,
	}, size, nil
}

func (s *Service) validateVolumeHelperSupport(ctx context.Context, volumeName string) error {
	result, err := s.deps.Docker.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.VolumeInspectResult, error) {
		return dockerClient.VolumeInspect(ctx, volumeName, mobyClient.VolumeInspectOptions{})
	})
	if err != nil {
		return fmt.Errorf("failed to inspect volume: %w", err)
	}
	if options := result.Volume.Options; options["type"] == "none" || strings.Contains(options["o"], "bind") {
		return fmt.Errorf("volume %q uses a custom mount configuration and cannot be accessed through the workspace helper", volumeName)
	}
	return nil
}

func (s *Service) UpdateVolumeWorkspace(
	ctx context.Context,
	volumeName string,
	manifest types.VolumeWorkspaceUpdateManifest,
	uploads map[int][]byte,
	user types.Actor,
) error {
	totalStartedAt := time.Now()
	defer func() {
		slog.DebugContext(ctx, "volume workspace update completed", "volume", volumeName, "fileChangeCount", len(manifest.FileChanges), "totalDuration", time.Since(totalStartedAt))
	}()

	if count := len(manifest.FileChanges); count == 0 || count > 500 {
		return common.Classify(common.ErrVolumeWorkspaceBadRequest, errors.New("fileChanges must contain between 1 and 500 changes"))
	}
	uploadReferences := make([]workspace.UploadReference, 0, len(manifest.FileChanges))
	for _, change := range manifest.FileChanges {
		uploadReferences = append(uploadReferences, workspace.UploadReference{Operation: change.Operation, UploadIndex: change.UploadIndex, BaselineIndex: change.BaselineIndex})
		if err := validateVolumeWorkspaceFileChange(change); err != nil {
			return common.Classify(common.ErrVolumeWorkspaceBadRequest, err)
		}
	}
	if err := workspace.ValidateUploadIndices(uploadReferences, len(uploads), types.FileOpCreateFile, types.FileOpUpdateFile); err != nil {
		return common.Classify(common.ErrVolumeWorkspaceBadRequest, err)
	}
	inspectionStartedAt := time.Now()
	if err := s.validateVolumeHelperSupport(ctx, volumeName); err != nil {
		return classifyVolumeWorkspaceHelperSupportError(err)
	}
	slog.DebugContext(ctx, "volume workspace inspection completed", "volume", volumeName, "duration", time.Since(inspectionStartedAt))
	defer s.deps.Locks.Lock(volumeName)()

	needsBackups := slices.ContainsFunc(manifest.FileChanges, func(change types.VolumeWorkspaceFileChange) bool {
		return change.Operation == types.FileOpRestoreFile
	})
	helperStartedAt := time.Now()
	containerID, cleanup, err := s.createVolumeWorkspaceMutationContainer(ctx, volumeName, needsBackups)
	if err != nil {
		return err
	}
	defer cleanup()
	if _, requireVolumeHelperACFSErr := s.deps.RequireACFS(ctx, volumeName, containerID); requireVolumeHelperACFSErr != nil {
		return requireVolumeHelperACFSErr
	}
	slog.DebugContext(ctx, "volume workspace mutation helper acquired", "volume", volumeName, "containerId", containerID, "dedicated", needsBackups, "duration", time.Since(helperStartedAt))

	if verifyErr := s.verifyVolumeWorkspaceBaselines(ctx, containerID, manifest.FileChanges, uploads); verifyErr != nil {
		return verifyErr
	}

	stagingStartedAt := time.Now()
	dockerClient, err := s.deps.Docker.GetClient(ctx)
	if err != nil {
		return err
	}
	identity := s.resolveVolumeWorkspaceWriteIdentity(ctx, containerID, volumeName)
	stagedFiles, err := s.stageVolumeWorkspaceChanges(ctx, dockerClient, containerID, manifest.FileChanges, uploads, identity)
	if err != nil {
		return err
	}
	slog.DebugContext(ctx, "volume workspace staging completed", "volume", volumeName, "stagedFileCount", len(stagedFiles), "duration", time.Since(stagingStartedAt))

	backupStartedAt := time.Now()
	scope, err := volumeWorkspaceBackupScope(manifest.FileChanges)
	if err != nil {
		return common.Classify(common.ErrVolumeWorkspaceBadRequest, err)
	}
	for batch := range slices.Chunk(scope, volumeWorkspaceHelperBatchSize) {
		if _, stderr, validateErr := s.deps.Exec(ctx, containerID, "", append([]string{"sh", "-c", volumeWorkspaceValidatePathScript, "sh", "1"}, batch...)); validateErr != nil {
			return classifyVolumeWorkspaceExecError(validateErr, stderr, "validate volume workspace path")
		}
	}
	backup, err := s.backupVolumeWorkspaceScope(ctx, containerID, scope)
	if err != nil {
		return err
	}
	slog.DebugContext(ctx, "volume workspace backup completed", "volume", volumeName, "scopeCount", len(scope), "duration", time.Since(backupStartedAt))

	applyStartedAt := time.Now()
	if applyVolumeWorkspaceChangesErr := s.applyVolumeWorkspaceChanges(
		ctx,
		dockerClient,
		containerID,
		volumeName,
		manifest.FileChanges,
		stagedFiles,
		identity,
		func() error {
			args := append([]string{"sh", "-c", `set -e
for rel do rm -rf -- "/volume/$rel"; done`, "sh"}, volumeWorkspaceRollbackPaths(backup)...)
			if _, stderr, execErr := s.deps.Exec(ctx, containerID, "", args); execErr != nil {
				return classifyVolumeWorkspaceExecError(execErr, stderr, "remove failed volume workspace changes")
			}
			for _, archive := range backup.archives {
				containerParent := path.Join("/volume", path.Dir(archive.relativePath))
				if _, stderr, execErr := s.deps.Exec(ctx, containerID, "", []string{"mkdir", "-p", containerParent}); execErr != nil {
					return classifyVolumeWorkspaceExecError(execErr, stderr, "recreate volume workspace backup parent")
				}
				if _, stderr, execErr := s.deps.Exec(ctx, containerID, "", []string{"tar", "-xf", archive.archivePath, "-C", containerParent}); execErr != nil {
					return classifyVolumeWorkspaceExecError(execErr, stderr, "restore volume workspace backup")
				}
			}
			return nil
		},
	); applyVolumeWorkspaceChangesErr != nil {
		return applyVolumeWorkspaceChangesErr
	}
	slog.DebugContext(ctx, "volume workspace changes applied", "volume", volumeName, "fileChangeCount", len(manifest.FileChanges), "duration", time.Since(applyStartedAt))

	metadata := database.JSON{"action": "workspace_update", "fileChangeCount": len(manifest.FileChanges)}
	if logErr := s.deps.Events.LogResourceEvent(ctx, eventInternal.ResourceEvent{
		Type:          eventInternal.EventTypeVolumeWorkspaceUpdate,
		ResourceType:  "volume",
		ResourceID:    volumeName,
		ResourceName:  volumeName,
		UserID:        user.ID,
		Username:      user.Username,
		EnvironmentID: "0",
		Metadata:      metadata,
	}); logErr != nil {
		slog.WarnContext(ctx, "could not log volume workspace update event", "volume", volumeName, "error", logErr.Error())
	}
	return nil
}

func (s *Service) verifyVolumeWorkspaceBaselines(ctx context.Context, containerID string, changes []types.VolumeWorkspaceFileChange, uploads map[int][]byte) error {
	for index, change := range changes {
		if change.BaselineIndex == nil {
			continue
		}
		rel, existed := volumeWorkspaceOriginalPath(changes[:index], change.RelativePath)
		if !existed {
			continue
		}
		baseline := uploads[*change.BaselineIndex]
		reader, size, err := s.startVolumeWorkspaceRead(ctx, containerID, rel, int64(len(baseline))+1, func() {})
		if errors.Is(err, common.ErrVolumeWorkspaceNotFound) {
			return common.Classify(common.ErrVolumeWorkspaceConflict, fmt.Errorf("file %s was removed since it was loaded; refresh it and try again", rel))
		}
		if err != nil {
			return fmt.Errorf("read volume workspace file: %w", err)
		}
		current, err := readVolumeWorkspaceContent(reader, size)
		if err != nil {
			return err
		}
		if !bytes.Equal(current, baseline) {
			return common.Classify(common.ErrVolumeWorkspaceConflict, fmt.Errorf("file %s changed since it was loaded; refresh it and try again", rel))
		}
	}
	return nil
}

// volumeWorkspaceOriginalPath maps a path back through earlier renames and moves; false means an earlier change created or replaced it.
func volumeWorkspaceOriginalPath(earlier []types.VolumeWorkspaceFileChange, relativePath string) (string, bool) {
	current, err := kit.NormalizeRelativePath(relativePath)
	if err != nil {
		return "", false
	}
	for _, change := range slices.Backward(earlier) {
		source, normalizeErr := kit.NormalizeRelativePath(change.RelativePath)
		if normalizeErr != nil {
			return "", false
		}
		if change.Operation == types.FileOpRename || change.Operation == types.FileOpMove {
			applyChange, mapErr := mapVolumeWorkspaceChangeToACFS(change, volumeWorkspaceStagedFile{})
			if mapErr != nil {
				return "", false
			}
			if target := strings.TrimPrefix(applyChange.TargetPath, "/"); kit.FilePathMatches(current, target) {
				current = source + strings.TrimPrefix(current, target)
				continue
			}
		}
		if kit.FilePathMatches(current, source) {
			return "", false
		}
	}
	return current, true
}

func volumeWorkspaceWriteIdentityFromConfigUser(configUser string) volumeWorkspaceWriteIdentity {
	trimmed := strings.TrimSpace(configUser)
	if trimmed == "" {
		return volumeWorkspaceWriteIdentity{}
	}
	// Named users cannot be resolved against the helper image, and uid 0 is already the default.
	uidPart, gidPart, hasGID := strings.Cut(trimmed, ":")
	uid, err := strconv.ParseUint(uidPart, 10, 32)
	if err != nil || uid == 0 {
		return volumeWorkspaceWriteIdentity{}
	}
	var gid uint64
	if hasGID {
		gid, err = strconv.ParseUint(gidPart, 10, 32)
		if err != nil {
			return volumeWorkspaceWriteIdentity{}
		}
	}
	return volumeWorkspaceWriteIdentity{execUser: trimmed, uid: int(uid), gid: int(gid)}
}

func (s *Service) resolveVolumeWorkspaceWriteIdentity(ctx context.Context, containerID, volumeName string) volumeWorkspaceWriteIdentity {
	if runtime.GOOS == "windows" {
		return volumeWorkspaceWriteIdentity{}
	}
	consumerIDs, err := s.deps.Docker.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) ([]string, error) {
		return docker.GetContainersUsingVolume(ctx, dockerClient, volumeName)
	})
	if err != nil {
		slog.WarnContext(ctx, "could not list containers for volume workspace write identity", "volume", volumeName, "error", err.Error())
	}
	identity := volumeWorkspaceWriteIdentity{}
	identitySource := ""
	for _, consumerID := range consumerIDs {
		inspect, inspectErr := s.deps.Docker.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerInspectResult, error) {
			return compat.ContainerInspectWithCompatibility(ctx, dockerClient, consumerID, mobyClient.ContainerInspectOptions{})
		})
		if inspectErr != nil || inspect.Container.Config == nil {
			// An uninspectable consumer could declare a conflicting user, so the identity is
			// indeterminate; defer to the volume root's owner.
			slog.WarnContext(ctx, "could not inspect volume consumer; using volume root owner for workspace writes", "volume", volumeName, "containerId", consumerID)
			identity = volumeWorkspaceWriteIdentity{}
			break
		}
		parsed := volumeWorkspaceWriteIdentityFromConfigUser(inspect.Container.Config.User)
		if parsed.execUser == "" {
			continue
		}
		if identity.execUser == "" {
			identity, identitySource = parsed, consumerID
			continue
		}
		// Consumers disagree; picking either would depend on Docker's list order, so defer to
		// the volume root's owner instead.
		if identity.execUser != parsed.execUser {
			slog.WarnContext(
				ctx,
				"volume consumers declare conflicting users; using volume root owner for workspace writes",
				"volume",
				volumeName,
				"identity",
				identity.execUser,
				"conflictingIdentity",
				parsed.execUser,
			)
			identity = volumeWorkspaceWriteIdentity{}
			break
		}
	}
	if identity.execUser != "" {
		slog.InfoContext(ctx, "volume workspace writes run as container user", "volume", volumeName, "identity", identity.execUser, "sourceContainerId", identitySource)
		return identity
	}
	// PUID-style images drop privileges after start, so Config.User stays empty; the owner of the
	// volume root is the next best signal for the runtime identity.
	stdout, _, err := s.deps.Exec(ctx, containerID, "", []string{"stat", "-c", "%u:%g", "/volume"})
	if err != nil {
		return volumeWorkspaceWriteIdentity{}
	}
	identity = volumeWorkspaceWriteIdentityFromConfigUser(stdout)
	if identity.execUser != "" {
		slog.InfoContext(ctx, "volume workspace writes run as volume root owner", "volume", volumeName, "identity", identity.execUser)
	}
	return identity
}

func (s *Service) stageVolumeWorkspaceChanges(
	ctx context.Context,
	dockerClient *mobyClient.Client,
	containerID string,
	changes []types.VolumeWorkspaceFileChange,
	uploads map[int][]byte,
	identity volumeWorkspaceWriteIdentity,
) (map[int]volumeWorkspaceStagedFile, error) {
	if _, _, err := s.deps.Exec(ctx, containerID, "", []string{"sh", "-c", "rm -rf -- /tmp/arcane-workspace && mkdir -p -- /tmp/arcane-workspace"}); err != nil {
		return nil, fmt.Errorf("prepare volume workspace staging directory: %w", err)
	}

	stagedFiles := make(map[int]volumeWorkspaceStagedFile)
	stagedContents := make([]volumeWorkspaceStagedContent, 0, len(changes))
	for index, change := range changes {
		if change.UploadIndex == nil {
			continue
		}
		stagedPath := fmt.Sprintf("/tmp/arcane-workspace/change-%d", index)
		content := uploads[*change.UploadIndex]
		reader := io.NopCloser(bytes.NewReader(content))
		size := int64(len(content))
		stagedFiles[index] = volumeWorkspaceStagedFile{path: stagedPath, size: size}
		stagedContents = append(stagedContents, volumeWorkspaceStagedContent{
			name:    path.Base(stagedPath),
			content: reader,
			size:    size,
		})
	}
	if len(stagedContents) == 0 {
		return stagedFiles, nil
	}
	if err := s.copyVolumeWorkspaceFilesToContainer(ctx, dockerClient, containerID, stagedContents, identity); err != nil {
		return nil, err
	}
	return stagedFiles, nil
}

func (s *Service) applyVolumeWorkspaceChanges(
	ctx context.Context,
	dockerClient *mobyClient.Client,
	containerID string,
	volumeName string,
	changes []types.VolumeWorkspaceFileChange,
	stagedFiles map[int]volumeWorkspaceStagedFile,
	identity volumeWorkspaceWriteIdentity,
	rollback func() error,
) error {
	rollbackFailure := func(applyErr error) error {
		if rollbackErr := rollback(); rollbackErr != nil {
			return errors.Join(applyErr, fmt.Errorf("failed to roll back volume workspace: %w", rollbackErr))
		}
		return applyErr
	}

	for index := 0; index < len(changes); {
		if changes[index].Operation == types.FileOpRestoreFile {
			rel, _ := kit.NormalizeRelativePath(changes[index].RelativePath)
			if _, stderr, err := s.deps.Exec(ctx, containerID, "", []string{"sh", "-c", volumeWorkspaceValidatePathScript, "sh", "1", rel}); err != nil {
				return rollbackFailure(classifyVolumeWorkspaceExecError(err, stderr, "validate volume workspace path"))
			}
			stderr, err := s.deps.RestoreFile(ctx, types.VolumeBackupFileRestoreOptions{
				ContainerID: containerID,
				VolumeName:  volumeName,
				BackupID:    changes[index].BackupID,
				Path:        rel,
			})
			if err != nil {
				return rollbackFailure(classifyVolumeWorkspaceExecError(err, stderr, "restore volume workspace file"))
			}
			if strings.TrimSpace(stderr) != "" {
				slog.DebugContext(ctx, "volume workspace change stderr", "operation", types.FileOpRestoreFile, "path", rel, "stderr", strings.TrimSpace(stderr))
			}
			index++
			continue
		}

		end := index
		for end < len(changes) && changes[end].Operation != types.FileOpRestoreFile {
			end++
		}
		if err := s.executeVolumeWorkspaceACFSBatch(ctx, dockerClient, containerID, changes[index:end], stagedFiles, index, identity); err != nil {
			return rollbackFailure(err)
		}
		index = end
	}
	return nil
}

func (s *Service) executeVolumeWorkspaceACFSBatch(
	ctx context.Context,
	dockerClient *mobyClient.Client,
	containerID string,
	changes []types.VolumeWorkspaceFileChange,
	stagedFiles map[int]volumeWorkspaceStagedFile,
	startIndex int,
	identity volumeWorkspaceWriteIdentity,
) error {
	applyChanges := make([]acfs.ApplyChange, 0, len(changes))
	for offset, change := range changes {
		applyChange, err := mapVolumeWorkspaceChangeToACFS(change, stagedFiles[startIndex+offset])
		if err != nil {
			return common.Classify(common.ErrVolumeWorkspaceBadRequest, err)
		}
		applyChanges = append(applyChanges, applyChange)
	}

	manifestContent, err := json.Marshal(acfs.ApplyManifest{
		Version: acfs.ProtocolVersion,
		Changes: applyChanges,
	})
	if err != nil {
		return fmt.Errorf("encode volume workspace apply manifest: %w", err)
	}
	manifestName := fmt.Sprintf("manifest-%d.json", startIndex)
	if copyVolumeWorkspaceFilesToContainerErr := s.copyVolumeWorkspaceFilesToContainer(ctx, dockerClient, containerID, []volumeWorkspaceStagedContent{{
		name:    manifestName,
		content: io.NopCloser(bytes.NewReader(manifestContent)),
		size:    int64(len(manifestContent)),
	}}, identity); copyVolumeWorkspaceFilesToContainerErr != nil {
		return copyVolumeWorkspaceFilesToContainerErr
	}

	stdout, stderr, err := s.deps.Exec(ctx, containerID, identity.execUser, []string{
		"acfs", "apply", "--root", "/volume", "--staging", "/tmp/arcane-workspace", "--manifest", manifestName,
	})
	if err != nil {
		return classifyVolumeWorkspaceExecError(err, stderr, "apply volume workspace changes")
	}
	var response acfs.ApplyResponse
	if unmarshalErr := json.Unmarshal([]byte(stdout), &response); unmarshalErr != nil {
		return fmt.Errorf("parse volume workspace apply response: %w", unmarshalErr)
	}
	if response.Version != acfs.ProtocolVersion || response.Applied != len(applyChanges) {
		return errors.New("invalid volume workspace apply response")
	}
	return nil
}

func mapVolumeWorkspaceChangeToACFS(change types.VolumeWorkspaceFileChange, staged volumeWorkspaceStagedFile) (acfs.ApplyChange, error) {
	relativePath, err := kit.NormalizeRelativePath(change.RelativePath)
	if err != nil {
		return acfs.ApplyChange{}, err
	}
	switch change.Operation {
	case types.FileOpCreateFile, types.FileOpUpdateFile:
		return acfs.ApplyChange{
			Operation:  kit.Ternary(change.Operation == types.FileOpCreateFile, acfs.ApplyCreateFile, acfs.ApplyUpdateFile),
			Path:       "/" + relativePath,
			StagedName: path.Base(staged.path),
			Size:       staged.size,
			Recursive:  change.Recursive,
		}, nil
	case types.FileOpCreateFolder:
		return acfs.ApplyChange{Operation: acfs.ApplyCreateFolder, Path: "/" + relativePath}, nil
	case types.FileOpRename:
		newName, nameErr := kit.ValidateFileName(change.NewName)
		if nameErr != nil {
			return acfs.ApplyChange{}, nameErr
		}
		return acfs.ApplyChange{
			Operation:  acfs.ApplyRename,
			Path:       "/" + relativePath,
			TargetPath: "/" + path.Join(path.Dir(relativePath), newName),
		}, nil
	case types.FileOpMove:
		parent := ""
		if strings.TrimSpace(change.NewParentPath) != "" {
			if parent, err = kit.NormalizeRelativePath(change.NewParentPath); err != nil {
				return acfs.ApplyChange{}, err
			}
		}
		return acfs.ApplyChange{
			Operation:  acfs.ApplyMove,
			Path:       "/" + relativePath,
			TargetPath: "/" + path.Join(parent, path.Base(relativePath)),
		}, nil
	case types.FileOpDelete:
		return acfs.ApplyChange{
			Operation: acfs.ApplyDelete,
			Path:      "/" + relativePath,
			Recursive: change.Recursive,
		}, nil
	default:
		return acfs.ApplyChange{}, fmt.Errorf("unsupported volume workspace operation %q", change.Operation)
	}
}

func (s *Service) copyVolumeWorkspaceFilesToContainer(
	ctx context.Context,
	dockerClient *mobyClient.Client,
	containerID string,
	contents []volumeWorkspaceStagedContent,
	identity volumeWorkspaceWriteIdentity,
) error {
	pipeReader, pipeWriter := io.Pipe()
	archiveDone := make(chan error, 1)
	go func() {
		tarWriter := tar.NewWriter(pipeWriter)
		var err error
		for _, stagedContent := range contents {
			if err = tarWriter.WriteHeader(&tar.Header{Name: stagedContent.name, Mode: 0o600, Size: stagedContent.size, Uid: identity.uid, Gid: identity.gid}); err != nil {
				break
			}
			if _, err = io.CopyN(tarWriter, stagedContent.content, stagedContent.size); err != nil {
				break
			}
		}
		if closeErr := tarWriter.Close(); err == nil {
			err = closeErr
		}
		_ = pipeWriter.CloseWithError(err)
		archiveDone <- err
	}()
	_, copyErr := dockerClient.CopyToContainer(ctx, containerID, mobyClient.CopyToContainerOptions{DestinationPath: "/tmp/arcane-workspace", Content: pipeReader, CopyUIDGID: identity.execUser != ""})
	_ = pipeReader.Close()
	archiveErr := <-archiveDone
	for _, stagedContent := range contents {
		_ = stagedContent.content.Close()
	}
	if copyErr != nil {
		return fmt.Errorf("stage volume workspace files: %w", copyErr)
	}
	if archiveErr != nil {
		return fmt.Errorf("create volume workspace staging archive: %w", archiveErr)
	}
	return nil
}

func (s *Service) createVolumeWorkspaceMutationContainer(ctx context.Context, volumeName string, withBackups bool) (string, func(), error) {
	if !withBackups {
		return s.deps.AcquireHelper(ctx, volumeName)
	}
	dockerClient, err := s.deps.Docker.GetClient(ctx)
	if err != nil {
		return "", nil, err
	}
	helperImage, err := s.deps.HelperImage(ctx)
	if err != nil {
		return "", nil, err
	}
	backupMount, err := s.deps.BackupStorageMount(ctx, dockerClient, "/backups", true)
	if err != nil {
		return "", nil, err
	}
	config := &mobyContainer.Config{Image: helperImage, Cmd: []string{"sleep", "infinity"}, NetworkDisabled: true, Labels: volumes.Labels()}
	hostConfig := volumes.HostConfig(volumes.HelperHost{
		Image:  helperImage,
		Binds:  []string{volumeName + ":/volume"},
		Mounts: []mobyMount.Mount{backupMount},
	})
	resp, err := s.deps.Docker.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerCreateResult, error) {
		return dockerClient.ContainerCreate(ctx, mobyClient.ContainerCreateOptions{Config: config, HostConfig: hostConfig})
	})
	if err != nil {
		return "", nil, fmt.Errorf("create volume workspace helper: %w", err)
	}
	if _, containerStartErr := s.deps.Docker.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerStartResult, error) {
		return dockerClient.ContainerStart(ctx, resp.ID, mobyClient.ContainerStartOptions{})
	}); containerStartErr != nil {
		startErr := fmt.Errorf("start volume workspace helper: %w", containerStartErr)
		if _, cleanupErr := s.deps.Docker.Call(context.WithoutCancel(ctx), dockerInternal.TimeoutVolume, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.ContainerRemoveResult, error) {
			return cli.ContainerRemove(ctx, resp.ID, volumes.RemoveOptions())
		}); cleanupErr != nil && !errdefs.IsNotFound(cleanupErr) {
			return "", nil, errors.Join(startErr, fmt.Errorf("remove volume workspace helper after start failure: %w", cleanupErr))
		}
		return "", nil, startErr
	}
	return resp.ID, func() {
		_, _ = s.deps.Docker.Call(context.WithoutCancel(ctx), dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerRemoveResult, error) {
			return dockerClient.ContainerRemove(ctx, resp.ID, volumes.RemoveOptions())
		})
	}, nil
}

func (s *Service) backupVolumeWorkspaceScope(ctx context.Context, containerID string, scope []string) (*volumeWorkspaceBackup, error) {
	if _, _, err := s.deps.Exec(ctx, containerID, "", []string{"mkdir", "-p", "/tmp/arcane-workspace"}); err != nil {
		return nil, fmt.Errorf("prepare volume workspace backup directory: %w", err)
	}
	backup := &volumeWorkspaceBackup{
		archives:      make([]volumeWorkspaceBackupArchive, 0, len(scope)),
		absentEntries: make([]string, 0, len(scope)),
	}
	for start := 0; start < len(scope); start += volumeWorkspaceHelperBatchSize {
		batch := scope[start:min(start+volumeWorkspaceHelperBatchSize, len(scope))]
		args := []string{"sh", "-c", volumeWorkspaceBackupCreateScript, "sh"}
		for offset, relativePath := range batch {
			args = append(args, relativePath, fmt.Sprintf("/tmp/arcane-workspace/backup-%d.tar", start+offset))
		}
		stdout, stderr, err := s.deps.Exec(ctx, containerID, "", args)
		if err != nil {
			return nil, classifyVolumeWorkspaceExecError(err, stderr, "back up volume workspace path")
		}
		fields := strings.Split(stdout, "\x00")
		for offset, relativePath := range batch {
			switch {
			case len(fields) >= 1 && fields[0] == "present":
				backup.archives = append(backup.archives, volumeWorkspaceBackupArchive{
					relativePath: relativePath,
					archivePath:  fmt.Sprintf("/tmp/arcane-workspace/backup-%d.tar", start+offset),
				})
				fields = fields[1:]
			case len(fields) >= 2 && fields[0] == "absent" && fields[1] != "":
				backup.absentEntries = append(backup.absentEntries, fields[1])
				fields = fields[2:]
			default:
				return nil, errors.New("invalid volume workspace backup path response")
			}
		}
	}
	backup.absentEntries = normalizeVolumeWorkspaceScope(backup.absentEntries)
	return backup, nil
}

func volumeWorkspaceRollbackPaths(backup *volumeWorkspaceBackup) []string {
	removePaths := slices.Clone(backup.absentEntries)
	for _, archive := range backup.archives {
		removePaths = append(removePaths, archive.relativePath)
	}
	slices.SortFunc(removePaths, func(a, b string) int {
		depthA := strings.Count(a, "/")
		depthB := strings.Count(b, "/")
		if depthA != depthB {
			return depthB - depthA
		}
		return strings.Compare(b, a)
	})
	return removePaths
}

func normalizeVolumeWorkspaceScope(paths []string) []string {
	normalized := slices.Clone(paths)
	slices.Sort(normalized)
	normalized = slices.Compact(normalized)
	result := make([]string, 0, len(normalized))
	for _, candidate := range normalized {
		if candidate == "." || candidate == "" {
			continue
		}
		if slices.ContainsFunc(result, func(parent string) bool { return kit.FilePathMatches(candidate, parent) }) {
			continue
		}
		result = append(result, candidate)
	}
	return result
}

func volumeWorkspaceBackupScope(changes []types.VolumeWorkspaceFileChange) ([]string, error) {
	paths := make([]string, 0, len(changes)*2)
	for _, change := range changes {
		rel, err := kit.NormalizeRelativePath(change.RelativePath)
		if err != nil {
			return nil, err
		}
		paths = append(paths, rel)
		switch change.Operation {
		case types.FileOpRename:
			newName, validateFileNameErr := kit.ValidateFileName(change.NewName)
			if validateFileNameErr != nil {
				return nil, validateFileNameErr
			}
			paths = append(paths, path.Join(path.Dir(rel), newName))
		case types.FileOpMove:
			parent := ""
			if strings.TrimSpace(change.NewParentPath) != "" {
				parent, err = kit.NormalizeRelativePath(change.NewParentPath)
				if err != nil {
					return nil, err
				}
			}
			paths = append(paths, path.Join(parent, path.Base(rel)))
		}
	}
	return normalizeVolumeWorkspaceScope(paths), nil
}

func validateVolumeWorkspaceFileChange(change types.VolumeWorkspaceFileChange) error {
	if _, err := kit.NormalizeRelativePath(change.RelativePath); err != nil {
		return fmt.Errorf("invalid volume workspace path: %w", err)
	}
	hasUpload := change.UploadIndex != nil
	switch change.Operation {
	case types.FileOpCreateFile, types.FileOpUpdateFile:
		if !hasUpload {
			return errors.New("create_file and update_file require uploadIndex")
		}
	case types.FileOpCreateFolder, types.FileOpDelete:
		if hasUpload {
			return errors.New("operation does not accept file content")
		}
	case types.FileOpRename:
		if hasUpload {
			return errors.New("rename does not accept file content")
		}
		if _, err := kit.ValidateFileName(change.NewName); err != nil {
			return fmt.Errorf("invalid volume workspace file name: %w", err)
		}
	case types.FileOpMove:
		if hasUpload {
			return errors.New("move does not accept file content")
		}
		if strings.TrimSpace(change.NewParentPath) != "" {
			if _, err := kit.NormalizeRelativePath(change.NewParentPath); err != nil {
				return fmt.Errorf("invalid destination folder: %w", err)
			}
		}
	case types.FileOpRestoreFile:
		if hasUpload {
			return errors.New("restore_file does not accept file content")
		}
		if strings.TrimSpace(change.BackupID) == "" {
			return errors.New("restore_file requires backupId")
		}
	default:
		return fmt.Errorf("unsupported volume workspace operation %q", change.Operation)
	}
	return nil
}

func classifyVolumeWorkspaceHelperSupportError(err error) error {
	switch {
	case errdefs.IsNotFound(err):
		return common.Classify(common.ErrVolumeWorkspaceNotFound, err)
	case strings.Contains(err.Error(), "uses a custom mount configuration"):
		return common.Classify(common.ErrVolumeWorkspaceBadRequest, err)
	default:
		return err
	}
}

func classifyVolumeWorkspaceExecError(err error, stderr, fallbackContext string) error {
	var response acfs.ErrorResponse
	if decodeErr := json.Unmarshal([]byte(strings.TrimSpace(stderr)), &response); decodeErr == nil && response.Version == acfs.ProtocolVersion {
		switch response.Code {
		case acfs.ErrorInvalidPath, acfs.ErrorOutsideRoot, acfs.ErrorSymlink, acfs.ErrorSymlinkLoop:
			return common.Classify(common.ErrVolumeWorkspaceForbidden, errors.New(response.Message))
		case acfs.ErrorNotFound:
			return common.Classify(common.ErrVolumeWorkspaceNotFound, errors.New("volume workspace file not found"))
		case acfs.ErrorAlreadyExist:
			return common.Classify(common.ErrVolumeWorkspaceBadRequest, errors.New("volume workspace destination already exists"))
		case acfs.ErrorNotDirectory:
			return common.Classify(common.ErrVolumeWorkspaceBadRequest, errors.New("volume workspace parent is not a directory"))
		case acfs.ErrorNotFile:
			return common.Classify(common.ErrVolumeWorkspaceBadRequest, errors.New("volume workspace path is not a regular file"))
		case acfs.ErrorNotEmpty:
			return common.Classify(common.ErrVolumeWorkspaceBadRequest, errors.New("volume directory is not empty; recursive delete is required"))
		case acfs.ErrorIsDirectory:
			return common.Classify(common.ErrVolumeWorkspaceBadRequest, errors.New("path is a directory"))
		case acfs.ErrorSizeMismatch, acfs.ErrorRootRemoval:
			return common.Classify(common.ErrVolumeWorkspaceBadRequest, errors.New(response.Message))
		case acfs.ErrorInternal:
			return fmt.Errorf("%s: %w", fallbackContext, err)
		}
	}

	message := stderr + " " + err.Error()
	switch {
	case strings.Contains(message, "ARCANE_SYMLINK"):
		return common.Classify(common.ErrVolumeWorkspaceForbidden, errors.New("symlink volume paths are not supported"))
	case strings.Contains(message, "ARCANE_NOT_FOUND"):
		return common.Classify(common.ErrVolumeWorkspaceNotFound, errors.New("volume workspace file not found"))
	case strings.Contains(message, "ARCANE_COLLISION"):
		return common.Classify(common.ErrVolumeWorkspaceBadRequest, errors.New("volume workspace destination already exists"))
	case strings.Contains(message, "ARCANE_NOT_DIRECTORY"):
		return common.Classify(common.ErrVolumeWorkspaceBadRequest, errors.New("volume workspace parent is not a directory"))
	case strings.Contains(message, "ARCANE_NOT_FILE"):
		return common.Classify(common.ErrVolumeWorkspaceBadRequest, errors.New("volume workspace path is not a regular file"))
	case strings.Contains(message, "ARCANE_NOT_EMPTY"):
		return common.Classify(common.ErrVolumeWorkspaceBadRequest, errors.New("volume directory is not empty; recursive delete is required"))
	case strings.Contains(message, "ARCANE_DIRECTORY"):
		return common.Classify(common.ErrVolumeWorkspaceBadRequest, errors.New("path is a directory"))
	default:
		return fmt.Errorf("%s: %w", fallbackContext, err)
	}
}

func volumeWorkspaceFileContentResponse(relativePath, kind string, size int64, content []byte, maxFileSizeBytes int64) (*types.WorkspaceFileContent, error) {
	if kind != "special" && kind != "regular" {
		return nil, errors.New("invalid volume workspace file kind")
	}
	readOnlyReason := func() string {
		switch {
		case kind == "special":
			return types.FileReadOnlySpecial
		case size > maxFileSizeBytes:
			return types.FileReadOnlyTooLarge
		case !workspace.IsTextContent(content):
			return types.FileReadOnlyBinary
		}
		return ""
	}()
	return &types.WorkspaceFileContent{
		Path:           "/" + relativePath,
		RelativePath:   relativePath,
		Name:           path.Base(relativePath),
		MimeType:       http.DetectContentType(content),
		Size:           size,
		ReadOnlyReason: readOnlyReason,
		Editable:       readOnlyReason == "",
		Content:        kit.Ternary(readOnlyReason == "", string(content), ""),
	}, nil
}

func decodeVolumeWorkspaceList(source io.Reader, maxEntries int, maxFileSizeBytes int64) (*types.Workspace, error) {
	decoder := jsontext.NewDecoder(source)
	if token, err := decoder.ReadToken(); err != nil || token.Kind() != '{' {
		return nil, cmp.Or(err, errors.New("acfs list emitted an invalid response"))
	}
	files := make([]types.WorkspaceFileEntry, 0, min(maxEntries, 256))
	version := 0
	truncated := false
	for decoder.PeekKind() != '}' {
		name, err := decoder.ReadToken()
		if err != nil {
			return nil, err
		}
		switch name.String() {
		case "entries":
			if token, readErr := decoder.ReadToken(); readErr != nil || token.Kind() != '[' {
				return nil, cmp.Or(readErr, errors.New("acfs list emitted invalid entries"))
			}
			for decoder.PeekKind() != ']' {
				if len(files) >= maxEntries {
					slices.SortFunc(files, workspace.CompareEntries)
					return &types.Workspace{Files: files, FileTreeTruncated: true}, nil
				}
				var entry acfs.Entry
				if unmarshalErr := json.UnmarshalDecode(decoder, &entry); unmarshalErr != nil {
					return nil, unmarshalErr
				}
				files = append(files, workspace.EntryFromACFS(entry, maxFileSizeBytes))
			}
			if _, readErr := decoder.ReadToken(); readErr != nil {
				return nil, readErr
			}
		case "version":
			if unmarshalErr := json.UnmarshalDecode(decoder, &version); unmarshalErr != nil {
				return nil, unmarshalErr
			}
		case "truncated":
			if unmarshalErr := json.UnmarshalDecode(decoder, &truncated); unmarshalErr != nil {
				return nil, unmarshalErr
			}
		default:
			if skipErr := decoder.SkipValue(); skipErr != nil {
				return nil, skipErr
			}
		}
	}
	if _, err := decoder.ReadToken(); err != nil {
		return nil, err
	}
	// Reading to EOF drains the exec pipe so its writer can finish.
	if _, err := decoder.ReadToken(); !errors.Is(err, io.EOF) {
		return nil, cmp.Or(err, errors.New("acfs list emitted trailing data"))
	}
	if version != acfs.ProtocolVersion {
		return nil, fmt.Errorf("unsupported acfs protocol %d", version)
	}
	slices.SortFunc(files, workspace.CompareEntries)
	return &types.Workspace{Files: files, FileTreeTruncated: truncated}, nil
}
