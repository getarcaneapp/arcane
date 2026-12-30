package volumes

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"path"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
	"uuid"

	cerrdefs "github.com/containerd/errdefs"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobySystem "github.com/moby/moby/api/types/system"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/docker/compat"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/types/v3"
)

type (
	dockerProjectVolumeRenameMigration struct {
		dockerClient   *mobyClient.Client
		usageCache     *docker.VolumeUsageCache
		oldComposeName string
		newComposeName string
		toolsImage     ToolsImage
		pullImage      PullImage
		entries        []types.VolumeRenameEntry
		createdNew     []types.VolumeRenameEntry
		removedOld     []types.VolumeRenameEntry
	}

	projectVolumeCopyRuntime struct {
		Image  string
		Podman bool
	}

	projectVolumeOwners struct {
		UID     int
		GID     int
		Entries int
		Mixed   bool
	}

	projectVolumeWalkRecord struct {
		Entry *struct {
			UID      *int        `json:"uid"`
			GID      *int        `json:"gid"`
			Path     string      `json:"path"`
			UnixMode fs.FileMode `json:"unixMode"`
		} `json:"entry"`
		End bool `json:"end"`
	}

	MigrationConfig struct {
		DockerClient *mobyClient.Client
		UsageCache   *docker.VolumeUsageCache
		OldProject   string
		NewProject   string
		ToolsImage   ToolsImage
		PullImage    PullImage
		Entries      []types.VolumeRenameEntry
	}

	PlanRenameConfig struct {
		DockerClient *mobyClient.Client
		UsageCache   *docker.VolumeUsageCache
		PullImage    PullImage
		OldName      string
		NewName      string
		ToolsImage   ToolsImage
	}
)

const (
	projectVolumeCopyMountPath    = "/volume"
	projectVolumeRenameOwnerLabel = "com.getarcaneapp.arcane.rename-owner"
)

var errProjectRenameRollbackSourceMissing = errors.New("source volume is missing and target volume may contain the only remaining data copy")

func NewMigration(cfg MigrationConfig) types.VolumeMigration {
	if len(cfg.Entries) == 0 {
		return nil
	}
	owner := uuid.New().String()
	entries := make([]types.VolumeRenameEntry, 0, len(cfg.Entries))
	for _, entry := range cfg.Entries {
		labels := make(map[string]string, len(entry.CreateOptions.Labels)+1)
		maps.Copy(labels, entry.CreateOptions.Labels)
		labels[projectVolumeRenameOwnerLabel] = owner
		entries = append(entries, types.VolumeRenameEntry{ //exhaustruct:enforce
			OldVolume: entry.OldVolume,
			CreateOptions: mobyClient.VolumeCreateOptions{ //exhaustruct:enforce
				Name:              entry.CreateOptions.Name,
				Driver:            entry.CreateOptions.Driver,
				DriverOpts:        cloneStringMap(entry.CreateOptions.DriverOpts),
				Labels:            labels,
				ClusterVolumeSpec: entry.CreateOptions.ClusterVolumeSpec,
			},
			Key:     entry.Key,
			OldName: entry.OldName,
			NewName: entry.NewName,
			Owner:   owner,
		})
	}
	return &dockerProjectVolumeRenameMigration{
		dockerClient:   cfg.DockerClient,
		usageCache:     cfg.UsageCache,
		entries:        entries,
		oldComposeName: cfg.OldProject,
		newComposeName: cfg.NewProject,
		toolsImage:     cfg.ToolsImage,
		pullImage:      cfg.PullImage,
	}
}

func PlanRename(ctx context.Context, cfg PlanRenameConfig) (types.VolumeMigration, error) {
	oldName := strings.TrimSpace(cfg.OldName)
	newName := strings.TrimSpace(cfg.NewName)
	if oldName == "" || newName == "" {
		return nil, errors.New("source and target volume names are required")
	}
	if oldName == newName {
		return nil, errors.New("source and target volume names must differ")
	}

	oldVolume, err := cfg.DockerClient.VolumeInspect(ctx, oldName, mobyClient.VolumeInspectOptions{})
	if err != nil {
		return nil, fmt.Errorf("inspect source volume %s: %w", oldName, err)
	}
	if ensureRenameSourceDetachedErr := EnsureRenameSourceDetached(ctx, cfg.DockerClient, oldName); ensureRenameSourceDetachedErr != nil {
		return nil, ensureRenameSourceDetachedErr
	}
	if ensureRenameTargetAbsentErr := EnsureRenameTargetAbsent(ctx, cfg.DockerClient, newName); ensureRenameTargetAbsentErr != nil {
		return nil, ensureRenameTargetAbsentErr
	}

	entry := types.VolumeRenameEntry{
		OldName:   oldName,
		NewName:   newName,
		OldVolume: oldVolume.Volume,
		CreateOptions: mobyClient.VolumeCreateOptions{
			Name:       newName,
			Driver:     oldVolume.Volume.Driver,
			DriverOpts: cloneStringMap(oldVolume.Volume.Options),
			Labels:     cloneStringMap(oldVolume.Volume.Labels),
		},
	}

	return NewMigration(MigrationConfig{
		DockerClient: cfg.DockerClient,
		UsageCache:   cfg.UsageCache,
		Entries:      []types.VolumeRenameEntry{entry},
		ToolsImage:   cfg.ToolsImage,
		PullImage:    cfg.PullImage,
	}), nil
}

func (m *dockerProjectVolumeRenameMigration) Apply(ctx context.Context) error {
	if len(m.entries) == 0 {
		return nil
	}

	dockerClient := m.dockerClient

	copyRuntime, err := getProjectVolumeCopyRuntime(ctx, dockerClient, m.toolsImage, m.pullImage)
	if err != nil {
		return err
	}

	rollback := func() error {
		rollbackCtx, cancelRollback := context.WithTimeout(context.WithoutCancel(ctx), timeouts.DefaultDockerAPI)
		defer cancelRollback()
		return m.rollbackCreatedTargetsPreserving(rollbackCtx, dockerClient, nil)
	}
	for _, entry := range m.entries {
		if _, volumeCreateErr := dockerClient.VolumeCreate(ctx, entry.CreateOptions); volumeCreateErr != nil {
			return errors.Join(
				fmt.Errorf("create target volume %s: %w", entry.NewName, volumeCreateErr),
				rollback(),
			)
		}
		m.createdNew = append(m.createdNew, entry)

		if copyProjectVolumeDataErr := copyProjectVolumeData(ctx, dockerClient, copyRuntime, entry.OldName, entry.NewName); copyProjectVolumeDataErr != nil {
			return errors.Join(
				fmt.Errorf("copy volume data from %s to %s: %w", entry.OldName, entry.NewName, copyProjectVolumeDataErr),
				rollback(),
			)
		}
	}

	if m.usageCache != nil {
		m.usageCache.Invalidate(dockerClient)
	}
	slog.InfoContext(ctx, "copied project compose volumes for rename", "oldProject", m.oldComposeName, "newProject", m.newComposeName, "count", len(m.entries))
	return nil
}

func (m *dockerProjectVolumeRenameMigration) Commit(ctx context.Context) error {
	if len(m.entries) == 0 {
		return nil
	}

	dockerClient := m.dockerClient

	if err := EnsureTargetsReadyForCleanup(ctx, dockerClient, m.JournalVolumes()); err != nil {
		return err
	}

	for _, entry := range m.entries {
		if err := removeProjectVolumeWithRetry(ctx, dockerClient, entry.OldName, mobyClient.VolumeRemoveOptions{Force: false}); err != nil {
			return NewSourceCleanupError(entry.OldName, err)
		}
		m.removedOld = append(m.removedOld, entry)
	}

	if m.usageCache != nil {
		m.usageCache.Invalidate(dockerClient)
	}
	slog.InfoContext(ctx, "renamed project compose volumes", "oldProject", m.oldComposeName, "newProject", m.newComposeName, "count", len(m.entries))
	return nil
}

func (m *dockerProjectVolumeRenameMigration) JournalVolumes() []types.VolumeJournalVolume {
	if len(m.entries) == 0 {
		return nil
	}

	volumes := make([]types.VolumeJournalVolume, 0, len(m.entries))
	for _, entry := range m.entries {
		volumes = append(volumes, types.VolumeJournalVolume{
			Key:     entry.Key,
			OldName: entry.OldName,
			NewName: entry.NewName,
			Driver:  entry.OldVolume.Driver,
			Options: cloneStringMap(entry.OldVolume.Options),
			Labels:  cloneStringMap(entry.OldVolume.Labels),
			Owner:   entry.Owner,
		})
	}
	return volumes
}

func (m *dockerProjectVolumeRenameMigration) Rollback(ctx context.Context) error {
	dockerClient := m.dockerClient

	preservedTargets := map[string]struct{}{}
	var rollbackErr error
	for _, entry := range m.removedOld {
		if _, preserved := preservedTargets[entry.NewName]; preserved {
			continue
		}
		preservedTargets[entry.NewName] = struct{}{}
		rollbackErr = errors.Join(rollbackErr, NewTargetPreservedDuringRollbackError(types.VolumeJournalVolume{
			OldName: entry.OldName,
			NewName: entry.NewName,
		}, errors.New("source volume was already removed")))
	}

	for _, entry := range m.createdNew {
		if _, preserved := preservedTargets[entry.NewName]; preserved {
			continue
		}
		sourceExists, err := VolumeExists(ctx, dockerClient, entry.OldName)
		if err != nil {
			preservedTargets[entry.NewName] = struct{}{}
			rollbackErr = errors.Join(rollbackErr, NewTargetPreservedDuringRollbackError(types.VolumeJournalVolume{
				OldName: entry.OldName,
				NewName: entry.NewName,
			}, fmt.Errorf("inspect source rollback volume %s: %w", entry.OldName, err)))
			continue
		}
		if sourceExists {
			continue
		}

		targetExists, err := VolumeExists(ctx, dockerClient, entry.NewName)
		if err != nil {
			preservedTargets[entry.NewName] = struct{}{}
			rollbackErr = errors.Join(rollbackErr, NewTargetPreservedDuringRollbackError(types.VolumeJournalVolume{
				OldName: entry.OldName,
				NewName: entry.NewName,
			}, fmt.Errorf("inspect target rollback volume %s: %w", entry.NewName, err)))
			continue
		}
		if targetExists {
			preservedTargets[entry.NewName] = struct{}{}
			rollbackErr = errors.Join(rollbackErr, NewTargetPreservedDuringRollbackError(types.VolumeJournalVolume{
				OldName: entry.OldName,
				NewName: entry.NewName,
			}, errProjectRenameRollbackSourceMissing))
		} else {
			rollbackErr = errors.Join(rollbackErr, fmt.Errorf("source volume %s and target volume %s are missing during rollback", entry.OldName, entry.NewName))
		}
	}

	rollbackErr = errors.Join(rollbackErr, m.rollbackCreatedTargetsPreserving(ctx, dockerClient, preservedTargets))
	if rollbackErr == nil && m.usageCache != nil {
		m.usageCache.Invalidate(dockerClient)
	}
	return rollbackErr
}

func (m *dockerProjectVolumeRenameMigration) rollbackCreatedTargetsPreserving(ctx context.Context, dockerClient *mobyClient.Client, preservedTargets map[string]struct{}) error {
	var rollbackErr error
	remainingCreated := make([]types.VolumeRenameEntry, 0, len(preservedTargets))
	for _, entry := range slices.Backward(m.createdNew) {
		if _, preserve := preservedTargets[entry.NewName]; preserve {
			remainingCreated = append(remainingCreated, entry)
			continue
		}
		if err := removeProjectVolumeHelperContainers(ctx, dockerClient, entry.NewName); err != nil {
			rollbackErr = errors.Join(rollbackErr, fmt.Errorf("remove helper containers for target volume %s: %w", entry.NewName, err))
			remainingCreated = append(remainingCreated, entry)
			continue
		}
		if err := removeProjectVolumeWithRetry(ctx, dockerClient, entry.NewName, mobyClient.VolumeRemoveOptions{Force: true}); err != nil {
			rollbackErr = errors.Join(rollbackErr, fmt.Errorf("remove target volume %s: %w", entry.NewName, err))
			remainingCreated = append(remainingCreated, entry)
		}
	}
	slices.Reverse(remainingCreated)
	m.createdNew = remainingCreated
	return rollbackErr
}

func EnsureRenameTargetAbsent(ctx context.Context, dockerClient *mobyClient.Client, newName string) error {
	if common.HasDotSegment(newName) {
		return common.Classify(common.ErrBadRequest, common.ErrDotSegmentReference)
	}
	_, err := dockerClient.VolumeInspect(ctx, newName, mobyClient.VolumeInspectOptions{})
	if err != nil {
		if cerrdefs.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("inspect target volume %s: %w", newName, err)
	}
	return common.Classify(common.ErrConflict, &types.ProjectVolumeRenameConflictError{VolumeName: newName})
}

func EnsureRenameSourceDetached(ctx context.Context, dockerClient *mobyClient.Client, oldName string) error {
	containerIDs, err := docker.GetContainersUsingVolume(ctx, dockerClient, oldName)
	if err != nil {
		return fmt.Errorf("inspect containers using source volume %s: %w", oldName, err)
	}
	if len(containerIDs) > 0 {
		return common.Classify(common.ErrConflict, &types.ProjectVolumeRenameInUseError{VolumeName: oldName, ContainerIDs: containerIDs})
	}
	return nil
}

func removeProjectVolumeHelperContainers(ctx context.Context, dockerClient *mobyClient.Client, volumeName string) error {
	containers, err := dockerClient.ContainerList(ctx, mobyClient.ContainerListOptions{All: true})
	if err != nil {
		return fmt.Errorf("list containers for helper cleanup: %w", err)
	}

	var removeErr error
	for _, c := range containers.Items {
		if !IsHelperContainer(c) || !slices.ContainsFunc(c.Mounts, func(m mobyContainer.MountPoint) bool {
			return m.Name == volumeName || m.Source == volumeName
		}) {
			continue
		}
		if _, containerRemoveErr := dockerClient.ContainerRemove(ctx, c.ID, RemoveOptions()); containerRemoveErr != nil && !cerrdefs.IsNotFound(containerRemoveErr) {
			removeErr = errors.Join(removeErr, fmt.Errorf("remove helper container %s: %w", c.ID, containerRemoveErr))
		}
	}
	return removeErr
}

func removeProjectVolumeWithRetry(ctx context.Context, dockerClient *mobyClient.Client, volumeName string, options mobyClient.VolumeRemoveOptions) error {
	var err error
	for attempt := range 3 {
		_, err = dockerClient.VolumeRemove(ctx, volumeName, options)
		if err == nil || cerrdefs.IsNotFound(err) {
			return nil
		}
		if attempt == 2 {
			break
		}
		if sleepErr := (concurrency.Backoff{Base: 200 * time.Millisecond}).Sleep(ctx, attempt); sleepErr != nil {
			return errors.Join(sleepErr, err)
		}
	}
	return err
}

func copyProjectVolumeData(ctx context.Context, dockerClient *mobyClient.Client, copyRuntime projectVolumeCopyRuntime, sourceVolume, targetVolume string) error {
	classify := func(err error) error {
		if isProjectVolumeCopyNoSpaceError(err) {
			return common.Classify(common.ErrInsufficientStorage, &types.ProjectVolumeRenameInsufficientSpaceError{
				SourceVolume: sourceVolume,
				TargetVolume: targetVolume,
				Detail:       err.Error(),
			})
		}
		return fmt.Errorf("write target volume archive: %w", err)
	}
	target := targetVolume + ":" + projectVolumeCopyMountPath
	if runtime.GOOS == "windows" {
		// docker cp cannot reach the volumes of a Windows container, so one holder mounts both and copies between them.
		holderID, cleanup, err := createProjectVolumeCopyHolderContainer(ctx, dockerClient, copyRuntime, sourceVolume+":/source:ro", target)
		if err != nil {
			return err
		}
		defer cleanup()
		if _, err = dockerClient.ContainerStart(ctx, holderID, mobyClient.ContainerStartOptions{}); err != nil {
			return fmt.Errorf("start volume copy holder: %w", err)
		}
		if err = execProjectVolumeHolder(ctx, dockerClient, holderID, io.Discard, "sh", "-c", "set -o pipefail; tar -C /source -cf - . | tar -C "+projectVolumeCopyMountPath+" -xf -"); err != nil {
			return classify(err)
		}
		return nil
	}
	sourceID, cleanupSource, err := createProjectVolumeCopyHolderContainer(ctx, dockerClient, copyRuntime, sourceVolume+":"+projectVolumeCopyMountPath+":ro")
	if err != nil {
		return err
	}
	defer cleanupSource()

	targetID, cleanupTarget, err := createProjectVolumeCopyHolderContainer(ctx, dockerClient, copyRuntime, target)
	if err != nil {
		return err
	}
	defer cleanupTarget()

	var owners map[string]projectVolumeOwners
	if copyRuntime.Podman {
		if _, startErr := dockerClient.ContainerStart(ctx, sourceID, mobyClient.ContainerStartOptions{}); startErr != nil {
			return fmt.Errorf("start the tools container that reads file owners: %w", startErr)
		}
		if owners, err = readProjectVolumeOwners(ctx, dockerClient, sourceID); err != nil {
			return fmt.Errorf("read source volume owners: %w", err)
		}
	}

	copyResult, err := dockerClient.CopyFromContainer(ctx, sourceID, mobyClient.CopyFromContainerOptions{
		SourcePath: kit.Ternary(copyRuntime.Podman, projectVolumeCopyMountPath+"/.", projectVolumeCopyMountPath),
	})
	if err != nil {
		return fmt.Errorf("read source volume archive: %w", err)
	}
	defer func() { _ = copyResult.Content.Close() }()

	content := copyResult.Content
	if copyRuntime.Podman {
		pipeReader, pipeWriter := io.Pipe()
		defer func() { _ = pipeReader.Close() }()
		go func() {
			_ = pipeWriter.CloseWithError(restoreProjectVolumeOwners(ctx, dockerClient, sourceID, pipeWriter, copyResult.Content, owners))
		}()
		content = pipeReader
	}

	_, err = dockerClient.CopyToContainer(ctx, targetID, mobyClient.CopyToContainerOptions{
		DestinationPath: kit.Ternary(copyRuntime.Podman, projectVolumeCopyMountPath, "/"),
		Content:         content,
	})
	if err != nil {
		return classify(err)
	}

	if copyRuntime.Podman {
		if rootErr := copyProjectVolumeRoot(ctx, dockerClient, sourceID, targetID); rootErr != nil {
			return fmt.Errorf("copy volume root owner and mode: %w", rootErr)
		}
	}
	return nil
}

func readProjectVolumeOwners(ctx context.Context, dockerClient *mobyClient.Client, containerID string) (map[string]projectVolumeOwners, error) {
	pipeReader, pipeWriter := io.Pipe()
	defer func() { _ = pipeReader.Close() }()
	go func() {
		_ = pipeWriter.CloseWithError(execProjectVolumeHolder(ctx, dockerClient, containerID, pipeWriter, "acfs", "walk", "--root", projectVolumeCopyMountPath, "--path", "/"))
	}()

	owners := map[string]projectVolumeOwners{}
	decoder := jsontext.NewDecoder(pipeReader)
	for {
		var record projectVolumeWalkRecord
		if err := json.UnmarshalDecode(decoder, &record); err != nil {
			return nil, fmt.Errorf("list files: %w", err)
		}
		if record.End {
			return owners, nil
		}
		if record.Entry == nil || record.Entry.UID == nil || record.Entry.GID == nil {
			return nil, errors.New("the tools image does not report file owners; update it and try again")
		}
		if record.Entry.UnixMode&fs.ModeSocket == 0 {
			known := owners[record.Entry.Path]
			owners[record.Entry.Path] = projectVolumeOwners{
				UID:     *record.Entry.UID,
				GID:     *record.Entry.GID,
				Entries: known.Entries + 1,
				Mixed:   known.Mixed || known.Entries > 0 && (known.UID != *record.Entry.UID || known.GID != *record.Entry.GID),
			}
		}
	}
}

func restoreProjectVolumeOwners(ctx context.Context, dockerClient *mobyClient.Client, containerID string, dst io.Writer, src io.Reader, owners map[string]projectVolumeOwners) error {
	reader := tar.NewReader(src)
	writer := tar.NewWriter(dst)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read source volume archive: %w", err)
		}
		name := path.Clean("/" + header.Name)
		listed := string([]rune(name))
		owner, ok := owners[listed]
		header.Uid = owner.UID
		header.Gid = owner.GID
		if !ok || owner.Mixed {
			if header.Uid, header.Gid, err = statProjectVolumeOwner(ctx, dockerClient, containerID, name); err != nil {
				return fmt.Errorf("read owner of %q: %w", name, err)
			}
		}
		owner.Entries--
		if owner.Entries > 0 {
			owners[listed] = owner
		} else {
			delete(owners, listed)
		}
		header.Format = tar.FormatPAX
		if err = writer.WriteHeader(header); err != nil {
			return fmt.Errorf("write %q: %w", name, err)
		}
		if _, err = io.Copy(writer, reader); err != nil {
			return fmt.Errorf("copy %q: %w", name, err)
		}
	}
	for name := range owners {
		return fmt.Errorf("%d files are missing from the source volume archive, including %q", len(owners), name)
	}
	return writer.Close()
}

func statProjectVolumeOwner(ctx context.Context, dockerClient *mobyClient.Client, containerID, name string) (int, int, error) {
	var escaped strings.Builder
	for _, char := range []byte(projectVolumeCopyMountPath + name) {
		fmt.Fprintf(&escaped, `\0%03o`, char)
	}
	var output bytes.Buffer
	if err := execProjectVolumeHolder(ctx, dockerClient, containerID, &output, "sh", "-c", `file=$(printf '%b.' "$1") && stat -c '%u %g' "${file%.}"`, "sh", escaped.String()); err != nil {
		return 0, 0, err
	}
	var uid, gid int
	if _, err := fmt.Sscan(output.String(), &uid, &gid); err != nil {
		return 0, 0, fmt.Errorf("parse owner: %w", err)
	}
	return uid, gid, nil
}

func copyProjectVolumeRoot(ctx context.Context, dockerClient *mobyClient.Client, sourceID, targetID string) error {
	var root bytes.Buffer
	if err := execProjectVolumeHolder(ctx, dockerClient, sourceID, &root, "stat", "-c", "%u:%g %a", projectVolumeCopyMountPath); err != nil {
		return err
	}
	owner, mode, _ := strings.Cut(strings.TrimSpace(root.String()), " ")
	if _, err := dockerClient.ContainerStart(ctx, targetID, mobyClient.ContainerStartOptions{}); err != nil {
		return fmt.Errorf("start target volume holder: %w", err)
	}
	if err := execProjectVolumeHolder(ctx, dockerClient, targetID, io.Discard, "chown", owner, projectVolumeCopyMountPath); err != nil {
		return err
	}
	return execProjectVolumeHolder(ctx, dockerClient, targetID, io.Discard, "chmod", mode, projectVolumeCopyMountPath)
}

func execProjectVolumeHolder(ctx context.Context, dockerClient *mobyClient.Client, containerID string, stdout io.Writer, cmd ...string) error {
	var stderr bytes.Buffer
	exitCode, err := docker.ExecInContainer(ctx, dockerClient, docker.ExecRequest{
		Stdout:      stdout,
		Stderr:      &stderr,
		ContainerID: containerID,
		Options: mobyClient.ExecCreateOptions{
			AttachStdout: true,
			AttachStderr: true,
			Cmd:          cmd,
		},
	})
	if err != nil {
		return fmt.Errorf("run %s: %w", cmd[0], err)
	}
	if exitCode != 0 {
		return fmt.Errorf("%s exited with code %d: %s", cmd[0], exitCode, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func createProjectVolumeCopyHolderContainer(ctx context.Context,
	dockerClient *mobyClient.Client,
	copyRuntime projectVolumeCopyRuntime,
	binds ...string) (string,
	func(),
	error,
) {
	resp, err := dockerClient.ContainerCreate(ctx, mobyClient.ContainerCreateOptions{
		Config: &mobyContainer.Config{
			Image:           copyRuntime.Image,
			Cmd:             []string{"sleep", "infinity"},
			StopSignal:      "SIGKILL",
			NetworkDisabled: true,
			Labels:          Labels(),
		},
		HostConfig: HostConfig(HelperHost{
			Image: copyRuntime.Image,
			Binds: binds,
			Keep:  true,
		}),
	})
	if err != nil {
		return "", nil, fmt.Errorf("create volume copy holder: %w", err)
	}

	cleanup := func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if _, containerRemoveErr := dockerClient.ContainerRemove(cleanupCtx, resp.ID, RemoveOptions()); containerRemoveErr != nil && !cerrdefs.IsNotFound(containerRemoveErr) {
			slog.WarnContext(cleanupCtx, "failed to remove volume copy holder", "containerId", resp.ID, "error", containerRemoveErr)
		}
	}

	return resp.ID, cleanup, nil
}

func getProjectVolumeCopyRuntime(ctx context.Context, dockerClient *mobyClient.Client, toolsImage ToolsImage, pull PullImage) (projectVolumeCopyRuntime, error) {
	image, err := ResolveHelperImage(ctx, dockerClient, toolsImage, pull)
	if err != nil {
		return projectVolumeCopyRuntime{}, err
	}

	version, err := dockerClient.ServerVersion(ctx, mobyClient.ServerVersionOptions{})
	if err != nil {
		return projectVolumeCopyRuntime{}, fmt.Errorf("get engine version: %w", err)
	}

	return projectVolumeCopyRuntime{
		Image:  image,
		Podman: compat.DetectEngineCompatibility(version, mobySystem.Info{}).Name == "podman",
	}, nil
}

func isProjectVolumeCopyNoSpaceError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.ENOSPC) {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "no space left on device")
}

func EnsureTargetsReadyForCleanup(ctx context.Context, dockerClient *mobyClient.Client, volumes []types.VolumeJournalVolume) error {
	if len(volumes) == 0 {
		return nil
	}

	var missingWithSource *types.TargetMissingWithSourceError
	var externallyRemoved []types.VolumeJournalVolume
	for _, vol := range volumes {
		target, err := dockerClient.VolumeInspect(ctx, vol.NewName, mobyClient.VolumeInspectOptions{})
		if err != nil && !cerrdefs.IsNotFound(err) {
			return fmt.Errorf("inspect target volume %s: %w", vol.NewName, err)
		}
		if err == nil && (vol.Owner == "" || target.Volume.Labels[projectVolumeRenameOwnerLabel] == vol.Owner) {
			continue
		}

		sourceExists, err := VolumeExists(ctx, dockerClient, vol.OldName)
		if err != nil {
			return err
		}
		if sourceExists {
			if missingWithSource == nil {
				missingWithSource = &types.TargetMissingWithSourceError{
					SourceVolume: vol.OldName,
					TargetVolume: vol.NewName,
				}
			}
			continue
		}
		externallyRemoved = append(externallyRemoved, vol)
	}
	if missingWithSource != nil {
		return missingWithSource
	}
	if len(externallyRemoved) > 0 {
		return &types.VolumesExternallyRemovedError{Volumes: externallyRemoved}
	}
	return nil
}

func RemoveSourceVolumes(ctx context.Context, dockerClient *mobyClient.Client, volumes []types.VolumeJournalVolume) error {
	for _, vol := range volumes {
		if err := removeProjectVolumeWithRetry(ctx, dockerClient, vol.OldName, mobyClient.VolumeRemoveOptions{Force: false}); err != nil {
			return NewSourceCleanupError(vol.OldName, err)
		}
	}
	return nil
}

func RollbackVolumes(ctx context.Context, dockerClient *mobyClient.Client, volumes []types.VolumeJournalVolume) error {
	var rollbackErr error
	for _, vol := range slices.Backward(volumes) {
		if err := reconcileRollbackTargetVolume(ctx, dockerClient, vol, true); err != nil {
			rollbackErr = errors.Join(rollbackErr, err)
		}
	}
	return rollbackErr
}

func CleanupRollbackTargetVolumes(ctx context.Context, dockerClient *mobyClient.Client, volumes []types.VolumeJournalVolume) error {
	var cleanupErr error
	for _, vol := range slices.Backward(volumes) {
		if err := reconcileRollbackTargetVolume(ctx, dockerClient, vol, false); err != nil {
			cleanupErr = errors.Join(cleanupErr, err)
		}
	}
	return cleanupErr
}

func reconcileRollbackTargetVolume(ctx context.Context, dockerClient *mobyClient.Client, vol types.VolumeJournalVolume, preserveInspectErrors bool) error {
	phase := kit.Ternary(preserveInspectErrors, "rollback", "cleanup")
	wrapInspectErr := func(role, name string, err error) error {
		wrapped := fmt.Errorf("inspect %s %s volume %s: %w", role, phase, name, err)
		if preserveInspectErrors {
			return NewTargetPreservedDuringRollbackError(vol, wrapped)
		}
		return wrapped
	}

	oldExists, err := VolumeExists(ctx, dockerClient, vol.OldName)
	if err != nil {
		return wrapInspectErr("source", vol.OldName, err)
	}
	target, err := dockerClient.VolumeInspect(ctx, vol.NewName, mobyClient.VolumeInspectOptions{})
	if err != nil && !cerrdefs.IsNotFound(err) {
		return wrapInspectErr("target", vol.NewName, err)
	}
	newExists := err == nil
	if newExists && vol.Owner != "" && target.Volume.Labels[projectVolumeRenameOwnerLabel] != vol.Owner {
		slog.WarnContext(ctx, "preserving project rename target volume owned by another operation", "sourceVolume", vol.OldName, "targetVolume", vol.NewName)
		return nil
	}

	switch {
	case oldExists && newExists:
		if removeHelpersErr := removeProjectVolumeHelperContainers(ctx, dockerClient, vol.NewName); removeHelpersErr != nil {
			return removeHelpersErr
		}
		if removeVolErr := removeProjectVolumeWithRetry(ctx, dockerClient, vol.NewName, mobyClient.VolumeRemoveOptions{Force: true}); removeVolErr != nil {
			return fmt.Errorf("remove rollback target volume %s: %w", vol.NewName, removeVolErr)
		}
	case !oldExists && newExists:
		return NewTargetPreservedDuringRollbackError(vol, errProjectRenameRollbackSourceMissing)
	case !oldExists:
		slog.WarnContext(ctx, "project rename source and target volumes are missing", "phase", phase, "sourceVolume", vol.OldName, "targetVolume", vol.NewName)
	}
	return nil
}

func VolumeExists(ctx context.Context, dockerClient *mobyClient.Client, name string) (bool, error) {
	_, err := dockerClient.VolumeInspect(ctx, name, mobyClient.VolumeInspectOptions{})
	if err == nil {
		return true, nil
	}
	if cerrdefs.IsNotFound(err) {
		return false, nil
	}
	return false, fmt.Errorf("inspect volume %s: %w", name, err)
}

func NewSourceCleanupError(sourceVolume string, err error) error {
	return &types.SourceCleanupError{
		SourceVolume: sourceVolume,
		Err:          err,
	}
}

func NewTargetPreservedDuringRollbackError(vol types.VolumeJournalVolume, err error) error {
	return &types.TargetPreservedDuringRollbackError{
		SourceVolume: vol.OldName,
		TargetVolume: vol.NewName,
		Err:          err,
	}
}

func OnlyPreservedTargetErrors(err error) bool {
	if err == nil {
		return false
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		children := joined.Unwrap()
		if len(children) == 0 {
			return false
		}
		for _, child := range children {
			if !OnlyPreservedTargetErrors(child) {
				return false
			}
		}
		return true
	}

	var preserved *types.TargetPreservedDuringRollbackError
	return errors.As(err, &preserved)
}

func cloneStringMap(values map[string]string) map[string]string {
	if len(values) == 0 {
		return nil
	}
	return maps.Clone(values)
}
