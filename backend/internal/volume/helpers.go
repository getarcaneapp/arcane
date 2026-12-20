package volume

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/containerd/errdefs"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyVolume "github.com/moby/moby/api/types/volume"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/docker/compat"
	"kit.getarcane.app/semver"

	"getarcane.dev/arcane/v3/internal/common"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	"getarcane.dev/arcane/v3/pkg/rustic"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/arcane/v3/pkg/volumes"
	"getarcane.dev/types/v3"
)

type (
	// inUse counts active holds so the reaper never removes a helper mid-request.
	volumeHelper struct {
		drained       chan struct{}
		lastUsedAt    time.Time
		id            string
		selectedImage string
		inUse         int
		protocol      int
		listLimit     bool
	}
)

const secretsVolumeMinAge = time.Hour

func (s *VolumeService) requireVolumeHelperACFS(ctx context.Context, volumeName, containerID string) (bool, error) {
	s.helperMu.Lock()
	helper := s.helperByVolume[volumeName]
	if helper != nil && helper.id == containerID && helper.protocol >= acfs.ProtocolVersion {
		listLimit := helper.listLimit
		s.helperMu.Unlock()
		return listLimit, nil
	}
	s.helperMu.Unlock()

	stdout, _, err := s.execInContainer(ctx, containerID, "", []string{"acfs", "version"})
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	var response acfs.VersionResponse
	if err == nil {
		err = json.Unmarshal([]byte(stdout), &response)
	}
	if err == nil && response.Protocol < acfs.ProtocolVersion {
		err = fmt.Errorf("volume workspace requires ACFS protocol %d, tools image provides protocol %d", acfs.ProtocolVersion, response.Protocol)
	}
	listLimit := err == nil && semver.Compare(strings.TrimSpace(response.Version), "0.9.0") >= 0

	s.helperMu.Lock()
	if helper = s.helperByVolume[volumeName]; helper != nil && helper.id == containerID && helper.protocol == 0 {
		switch {
		case err == nil:
			helper.protocol = response.Protocol
			helper.listLimit = listLimit
		case helper.drained == nil:
			// Drain the failed helper so the next request replaces it, re-resolving the selected tools image.
			helper.drained = make(chan struct{})
			if helper.inUse == 0 {
				close(helper.drained)
			}
		}
	}
	s.helperMu.Unlock()
	if err != nil {
		slog.WarnContext(ctx, "volume workspace ACFS check failed", "volume", volumeName, "containerId", containerID, "error", err)
		return false, common.ErrVolumeWorkspaceHelperUnavailable
	}
	return listLimit, nil
}

func (s *VolumeService) getVolumeHelperImage(ctx context.Context, tools volumes.ToolsImage) (string, error) {
	slog.DebugContext(ctx, "volume service: resolve helper image")
	toolsImage := tools.Reference()
	if !tools.AlwaysPull {
		if _, imageInspectErr := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageInspectResult, error) {
			return dockerClient.ImageInspect(ctx, toolsImage)
		}); imageInspectErr == nil {
			slog.InfoContext(ctx, "volume service: helper image strategy selected", "strategy", "tools-local", "image", toolsImage)
			return toolsImage, nil
		}
	}

	pullErr := s.imageService.PullImage(ctx, toolsImage, io.Discard, types.SystemUser, nil)
	if pullErr == nil {
		slog.InfoContext(ctx, "volume service: helper image strategy selected", "strategy", "tools-pulled", "image", toolsImage)
		return toolsImage, nil
	}
	slog.WarnContext(ctx, "volume service: failed to pull tools helper image, attempting arcane fallback", "error", pullErr.Error())

	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		return "", fmt.Errorf("failed to get docker client: %w", err)
	}
	if fallback, ok := volumes.ResolveArcaneRuntimeImage(ctx, dockerClient).Get(); ok {
		slog.InfoContext(ctx, "volume service: helper image strategy selected", "strategy", "arcane-fallback", "source", fallback.Source, "image", fallback.Image)
		return fallback.Image, nil
	}

	return "", fmt.Errorf("failed to resolve helper image: tools image unavailable and arcane fallback not found: %w", pullErr)
}

func (s *VolumeService) acquireVolumeHelper(ctx context.Context, volumeName string) (string, func(), error) {
	slog.DebugContext(ctx, "volume service: acquire helper container", "volume", volumeName)

	// The returned cleanup releases a hold on the shared helper; retry when the reaper wins the resolve-to-acquire race.
	for range 3 {
		containerID, resolveHelperErr := s.resolveHelper(ctx, volumeName)
		if resolveHelperErr != nil {
			return "", nil, resolveHelperErr
		}
		if release, ok := s.acquireHelper(volumeName, containerID, s.settingsService.GetSettingsConfig().ToolsImage().Reference()); ok {
			return containerID, release, nil
		}
	}
	return "", nil, errors.New("failed to acquire volume helper container")
}

func (s *VolumeService) resolveHelper(ctx context.Context, volumeName string) (string, error) {
	resultCh := s.helperGroup.DoChan(volumeName, func() (any, error) {
		// Bound the shared work independently of any caller waiting for it.
		sharedCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeouts.DefaultDockerImagePull)
		defer cancel()

		tools := s.settingsService.GetSettingsConfig().ToolsImage()
		helper, err := s.getReusableHelper(sharedCtx, volumeName, tools.Reference())
		if err != nil {
			return nil, err
		}
		if containerID, ok := helper.Get(); ok {
			return containerID, nil
		}

		containerID, createErr := s.startHelperContainer(sharedCtx, volumeName, tools)
		if createErr != nil {
			return nil, createErr
		}

		s.helperMu.Lock()
		s.helperByVolume[volumeName] = &volumeHelper{
			id:            containerID,
			selectedImage: tools.Reference(),
			lastUsedAt:    time.Now(),
		}
		s.helperMu.Unlock()
		return containerID, nil
	})

	var shared any
	select {
	case <-ctx.Done():
		return "", fmt.Errorf("canceled waiting for volume helper container: %w", ctx.Err())
	case result := <-resultCh:
		if result.Err != nil {
			return "", result.Err
		}
		shared = result.Val
	}

	containerID, ok := shared.(string)
	if !ok || containerID == "" {
		return "", errors.New("failed to resolve volume helper container")
	}
	return containerID, nil
}

// Release refreshes the idle clock so the timeout counts from the end of the last request.
func (s *VolumeService) acquireHelper(volumeName, containerID, selectedImage string) (func(), bool) {
	s.helperMu.Lock()
	defer s.helperMu.Unlock()

	helper := s.helperByVolume[volumeName]
	if helper == nil || helper.id != containerID || helper.selectedImage != selectedImage || helper.drained != nil {
		return nil, false
	}

	helper.inUse++
	helper.lastUsedAt = time.Now()

	return func() {
		s.helperMu.Lock()
		defer s.helperMu.Unlock()
		helper.inUse--
		helper.lastUsedAt = time.Now()
		if helper.inUse == 0 && helper.drained != nil {
			close(helper.drained)
		}
	}, true
}

func (s *VolumeService) startHelperContainer(ctx context.Context, volumeName string, tools volumes.ToolsImage) (string, error) {
	helperImage, err := s.getVolumeHelperImage(ctx, tools)
	if err != nil {
		return "", err
	}

	config := &mobyContainer.Config{
		Image:           helperImage,
		Cmd:             []string{"sleep", "infinity"},
		NetworkDisabled: true,
		Labels:          volumes.Labels(),
	}

	hostConfig := volumes.HostConfig(volumes.HelperHost{Image: helperImage, Binds: []string{volumeName + ":/volume"}})

	resp, err := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerCreateResult, error) {
		return dockerClient.ContainerCreate(ctx, mobyClient.ContainerCreateOptions{
			Config:     config,
			HostConfig: hostConfig,
		})
	})
	if err != nil {
		return "", fmt.Errorf("failed to create temp container: %w", err)
	}

	if _, containerStartErr := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerStartResult, error) {
		return dockerClient.ContainerStart(ctx, resp.ID, mobyClient.ContainerStartOptions{})
	}); containerStartErr != nil {
		startErr := fmt.Errorf("failed to start temp container: %w", containerStartErr)
		if _, cleanupErr := s.dockerService.Call(context.WithoutCancel(ctx), dockerInternal.TimeoutVolume, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.ContainerRemoveResult, error) {
			return cli.ContainerRemove(ctx, resp.ID, volumes.RemoveOptions())
		}); cleanupErr != nil && !errdefs.IsNotFound(cleanupErr) {
			return "", errors.Join(startErr, fmt.Errorf("failed to remove temp container after start failure: %w", cleanupErr))
		}
		return "", startErr
	}

	return resp.ID, nil
}

func (s *VolumeService) getReusableHelper(ctx context.Context, volumeName, selectedImage string) (kit.Option[string], error) {
	s.helperMu.Lock()
	helper := s.helperByVolume[volumeName]
	if helper == nil || helper.id == "" {
		s.helperMu.Unlock()
		return kit.None[string](), nil
	}
	// Reject late acquisitions before waiting for existing holds to finish.
	if helper.selectedImage != selectedImage && helper.drained == nil {
		helper.drained = make(chan struct{})
		if helper.inUse == 0 {
			close(helper.drained)
		}
	}
	drained := helper.drained
	s.helperMu.Unlock()
	if drained != nil {
		select {
		case <-ctx.Done():
			return kit.None[string](), ctx.Err()
		case <-drained:
		}
	}

	inspect, err := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerInspectResult, error) {
		return compat.ContainerInspectWithCompatibility(ctx, dockerClient, helper.id, mobyClient.ContainerInspectOptions{})
	})
	if err != nil && !errdefs.IsNotFound(err) {
		return kit.None[string](), fmt.Errorf("failed to inspect volume helper container: %w", err)
	}
	running := drained == nil && err == nil && kit.FromPtr(inspect.Container.State).Running
	if err == nil && !running {
		_, removeErr := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerRemoveResult, error) {
			return dockerClient.ContainerRemove(ctx, helper.id, volumes.RemoveOptions())
		})
		if removeErr != nil && !errdefs.IsNotFound(removeErr) {
			return kit.None[string](), fmt.Errorf("failed to remove volume helper container: %w", removeErr)
		}
	}
	if !running {
		s.helperMu.Lock()
		if s.helperByVolume[volumeName] == helper {
			delete(s.helperByVolume, volumeName)
		}
		s.helperMu.Unlock()
		return kit.None[string](), nil
	}

	s.touchHelper(volumeName)

	return kit.Some(helper.id), nil
}

func (s *VolumeService) withoutIdleHelpers(containers []mobyContainer.Summary) []mobyContainer.Summary {
	s.helperMu.Lock()
	idle := make(map[string]struct{}, len(s.helperByVolume))
	for _, helper := range s.helperByVolume {
		if helper != nil && helper.inUse == 0 {
			idle[helper.id] = struct{}{}
		}
	}
	s.helperMu.Unlock()

	return slices.DeleteFunc(slices.Clone(containers), func(c mobyContainer.Summary) bool {
		_, ok := idle[c.ID]
		return ok
	})
}

func (s *VolumeService) touchHelper(volumeName string) {
	s.helperMu.Lock()
	defer s.helperMu.Unlock()
	if helper := s.helperByVolume[volumeName]; helper != nil {
		helper.lastUsedAt = time.Now()
	}
}

func (s *VolumeService) CleanupHelperContainers(ctx context.Context) {
	s.helperMu.Lock()
	helperIDs := make([]string, 0, len(s.helperByVolume))
	for _, helper := range s.helperByVolume {
		if helper != nil && helper.id != "" {
			helperIDs = append(helperIDs, helper.id)
		}
	}
	s.helperByVolume = make(map[string]*volumeHelper)
	s.helperMu.Unlock()

	for _, containerID := range helperIDs {
		if _, containerRemoveErr := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerRemoveResult, error) {
			return dockerClient.ContainerRemove(ctx, containerID, volumes.RemoveOptions())
		}); containerRemoveErr != nil {
			slog.WarnContext(ctx, "failed to remove helper container", "containerId", containerID, "error", containerRemoveErr.Error())
		}
	}
}

func (s *VolumeService) ReapIdleHelpers(ctx context.Context, idleTimeout time.Duration) (int, error) {
	if idleTimeout < 0 {
		return 0, nil
	}

	staleIDs := s.collectStaleHelperIDs(time.Now(), idleTimeout)

	removed := 0
	for _, containerID := range staleIDs {
		if _, containerRemoveErr := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerRemoveResult, error) {
			return dockerClient.ContainerRemove(ctx, containerID, volumes.RemoveOptions())
		}); containerRemoveErr != nil {
			slog.WarnContext(ctx, "failed to remove idle helper container", "containerId", containerID, "error", containerRemoveErr.Error())
			continue
		}
		removed++
	}

	return removed, nil
}

// Entries go before the containers so a concurrent request re-creates a fresh helper.
func (s *VolumeService) collectStaleHelperIDs(now time.Time, idleTimeout time.Duration) []string {
	staleIDs := make([]string, 0)
	s.helperMu.Lock()
	defer s.helperMu.Unlock()
	for volumeName, helper := range s.helperByVolume {
		if helper == nil {
			delete(s.helperByVolume, volumeName)
			continue
		}
		// Held helpers are serving a request; release refreshes lastUsedAt.
		if helper.inUse > 0 {
			continue
		}
		if now.Sub(helper.lastUsedAt) >= idleTimeout {
			staleIDs = append(staleIDs, helper.id)
			delete(s.helperByVolume, volumeName)
		}
	}
	return staleIDs
}

func (s *VolumeService) StopHelper(ctx context.Context, volumeName string) error {
	if strings.TrimSpace(volumeName) == "" {
		return nil
	}

	containerID := s.takeHelperID(volumeName)
	if containerID == "" {
		return nil
	}

	if _, containerRemoveErr := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerRemoveResult, error) {
		return dockerClient.ContainerRemove(ctx, containerID, volumes.RemoveOptions())
	}); containerRemoveErr != nil {
		return fmt.Errorf("failed to remove helper container: %w", containerRemoveErr)
	}

	return nil
}

func (s *VolumeService) takeHelperID(volumeName string) string {
	s.helperMu.Lock()
	defer s.helperMu.Unlock()
	helper := s.helperByVolume[volumeName]
	delete(s.helperByVolume, volumeName)
	if helper == nil {
		return ""
	}
	return helper.id
}

func (s *VolumeService) CleanupOrphanedVolumeHelpers(ctx context.Context) (int, error) {
	slog.DebugContext(ctx, "volume service: cleanup orphaned volume helper containers")

	containers, err := s.dockerService.ListContainers(ctx, false)
	if err != nil {
		return 0, fmt.Errorf("failed to list containers for orphan helper cleanup: %w", err)
	}

	removedCount := 0
	for _, c := range containers {
		if !volumes.IsHelperContainer(c) || !volumes.IsOwned(c.Labels) {
			continue
		}

		if _, containerRemoveErr := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerRemoveResult, error) {
			return dockerClient.ContainerRemove(ctx, c.ID, volumes.RemoveOptions())
		}); containerRemoveErr != nil {
			slog.WarnContext(
				ctx,
				"volume service: failed to remove orphaned volume helper container",
				"containerId", c.ID,
				"containerNames", c.Names,
				"error", containerRemoveErr.Error(),
			)
			continue
		}

		removedCount++
	}

	// A crash or failed cleanup leaves a Rustic run's plain-text secrets behind; nothing uses them once its containers are gone.
	leftover, err := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.VolumeListResult, error) {
		return dockerClient.VolumeList(ctx, mobyClient.VolumeListOptions{Filters: make(mobyClient.Filters).Add("name", rustic.SecretsVolumePrefix)})
	})
	if err != nil {
		return removedCount, fmt.Errorf("failed to list leftover Rustic secrets volumes: %w", err)
	}
	requiredLabels := volumes.Labels()
	delete(requiredLabels, volumes.OwnerLabel)
	for _, item := range leftover.Items {
		// Docker's name filter matches anywhere in the name; require Arcane's helper labels too.
		if !strings.HasPrefix(item.Name, rustic.SecretsVolumePrefix) {
			continue
		}
		owned := true
		for key, value := range requiredLabels {
			if !strings.EqualFold(item.Labels[key], value) {
				owned = false
				break
			}
		}
		if !owned {
			continue
		}
		if !volumes.IsOwned(item.Labels) {
			helperIDs, abandoned := abandonedSecretsHelpers(item, containers, time.Now())
			if !abandoned {
				continue
			}
			removed := s.removeAbandonedHelpers(ctx, helperIDs)
			removedCount += removed
			if removed < len(helperIDs) {
				continue
			}
		}
		if _, volumeRemoveErr := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.VolumeRemoveResult, error) {
			return dockerClient.VolumeRemove(ctx, item.Name, mobyClient.VolumeRemoveOptions{})
		}); volumeRemoveErr != nil {
			slog.WarnContext(ctx, "volume service: failed to remove leftover Rustic secrets volume", "volume", item.Name, "error", volumeRemoveErr)
			continue
		}
		removedCount++
	}

	return removedCount, nil
}

func abandonedSecretsHelpers(item mobyVolume.Volume, containers []mobyContainer.Summary, now time.Time) ([]string, bool) {
	createdAt, err := time.Parse(time.RFC3339, item.CreatedAt)
	if err != nil || now.Sub(createdAt) < secretsVolumeMinAge {
		return nil, false
	}
	var helperIDs []string
	for _, c := range containers {
		if !slices.ContainsFunc(c.Mounts, func(m mobyContainer.MountPoint) bool { return m.Name == item.Name }) {
			continue
		}
		if !volumes.IsHelperContainer(c) || c.Labels[volumes.OwnerLabel] != item.Labels[volumes.OwnerLabel] ||
			!slices.Contains([]mobyContainer.ContainerState{mobyContainer.StateCreated, mobyContainer.StateExited, mobyContainer.StateDead}, c.State) {
			return nil, false
		}
		helperIDs = append(helperIDs, c.ID)
	}
	return helperIDs, true
}

func (s *VolumeService) removeAbandonedHelpers(ctx context.Context, containerIDs []string) int {
	for i, containerID := range containerIDs {
		if _, containerRemoveErr := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerRemoveResult, error) {
			return dockerClient.ContainerRemove(ctx, containerID, mobyClient.ContainerRemoveOptions{RemoveVolumes: true})
		}); containerRemoveErr != nil {
			slog.WarnContext(ctx, "volume service: failed to remove abandoned volume helper container", "containerId", containerID, "error", containerRemoveErr)
			return i
		}
	}
	return len(containerIDs)
}

func (s *VolumeService) execInContainer(ctx context.Context, containerID, execUser string, cmd []string) (string, string, error) {
	slog.DebugContext(ctx, "volume service: exec in container", "containerId", containerID, "user", execUser, "cmd", cmd)
	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		return "", "", err
	}

	var stdout, stderr bytes.Buffer
	exitCode, err := docker.ExecInContainer(ctx, dockerClient, docker.ExecRequest{
		Stdout:      &stdout,
		Stderr:      &stderr,
		ContainerID: containerID,
		Options: mobyClient.ExecCreateOptions{
			User:         execUser,
			AttachStdout: true,
			AttachStderr: true,
			Cmd:          cmd,
		},
	})
	if err != nil {
		return stdout.String(), stderr.String(), err
	}

	if exitCode != 0 {
		execErr := cmp.Or(strings.TrimSpace(stderr.String()), strings.TrimSpace(stdout.String()))
		if execErr != "" {
			return stdout.String(), stderr.String(), fmt.Errorf("command exited with code %d: %s", exitCode, execErr)
		}
		return stdout.String(), stderr.String(), fmt.Errorf("command exited with code %d", exitCode)
	}

	return stdout.String(), stderr.String(), nil
}
