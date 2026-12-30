package container

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/compose-spec/compose-go/v2/format"
	"github.com/containerd/errdefs"
	"github.com/danielgtaylor/huma/v2"
	"github.com/docker/compose/v5/pkg/api"
	"go.uber.org/fx"
	"golang.org/x/sync/errgroup"

	mobyStdCopy "github.com/moby/moby/api/pkg/stdcopy"
	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"
	mobyNetwork "github.com/moby/moby/api/types/network"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/docker/compat"
	"kit.getarcane.app/sys/cgroup"
	"kit.getarcane.app/updater/labels"
	"kit.getarcane.app/updater/pkg/utils/tagpolicy"

	buildInternal "getarcane.dev/arcane/v3/internal/build"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/container/children/stats"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	imageInternal "getarcane.dev/arcane/v3/internal/image"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	"getarcane.dev/arcane/v3/internal/middleware"
	podmanInternal "getarcane.dev/arcane/v3/internal/podman"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/containerlabel"
	"getarcane.dev/arcane/v3/pkg/dhi"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/iconcatalog"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/podman"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/arcane/v3/pkg/providers"
	"getarcane.dev/arcane/v3/pkg/selfcontainer"
	"getarcane.dev/arcane/v3/pkg/volumes"
	"getarcane.dev/types/v3"
)

type (
	ResourceSampleOptions struct {
		MaxAge          time.Duration
		WaitForBaseline bool
	}

	ContainerService struct {
		db              *database.DB
		dockerService   *dockerInternal.DockerClientService
		eventService    *eventInternal.EventService
		imageService    *imageInternal.ImageService
		settingsService *settingsInternal.SettingsService
		projectService  *projectInternal.ProjectService
		kvService       *kvInternal.KVService
		podmanService   *podmanInternal.Service
		buildService    *buildInternal.BuildService
		stats           *stats.Service
		// opLock serializes mutating operations on the same container.
		opLock concurrency.KeyedMutex
	}

	ContainerListResult struct {
		Items      []types.ContainerSummary
		Groups     []types.ContainerSummaryGroup
		Pagination pagination.Response
		Counts     types.ContainerStatusCounts
	}

	containerLifecycleAction struct {
		metadata           database.JSON
		runContainerAction func(context.Context) error
		action             string
		eventType          eventInternal.EventType
	}

	containerNameContextKey struct{}

	ExecOptions struct {
		Shell   string
		User    string
		Command []string
		Cols    uint
		Rows    uint
		TTY     bool
	}

	TerminalSession struct {
		ExecID       string
		Stdin        io.Writer
		hijackedResp mobyClient.HijackedResponse
		dockerClient *mobyClient.Client
		containerID  string
		hangup       string
		closeOnce    sync.Once
		tty          bool
	}

	recreateHostConfigs struct {
		restore   *mobyContainer.HostConfig
		create    *mobyContainer.HostConfig
		engine    compat.EngineCompatibilityInfo
		sanitized bool
	}

	demuxedLogs struct {
		io.Reader

		pipe *io.PipeReader
		logs io.ReadCloser
	}

	ContainerServiceParams struct {
		fx.In

		DB              *database.DB
		EventService    *eventInternal.EventService
		DockerService   *dockerInternal.DockerClientService
		ImageService    *imageInternal.ImageService
		SettingsService *settingsInternal.SettingsService
		ProjectService  *projectInternal.ProjectService
		KVService       *kvInternal.KVService
		PodmanService   *podmanInternal.Service
		BuildService    *buildInternal.BuildService
	}

	// SetAutoUpdateOptions names the container to change and whether auto-update should be on.
	SetAutoUpdateOptions struct {
		Reference string
		Enabled   bool
	}

	DeleteContainerOptions struct {
		DeleteVolume  func(context.Context, string, bool, types.Actor) error
		Force         bool
		RemoveVolumes bool
	}

	StatusCountOptions struct {
		IncludeInternal bool
		IncludeHidden   bool
	}
)

const (
	AutoShell        = "auto"
	execStartFailure = "OCI runtime exec failed"

	containerGroupByProject = "project"
	containerNoProjectGroup = "No Project"
	leaseWaitTimeout        = 30 * time.Second
	// redeployBackupInfix joins a container's name and a Unix timestamp to name the original kept during a redeploy.
	redeployBackupInfix = "-arcane-redeploy-"

	ResourceSampleLimit = 500
)

var (
	containerProcessesPsArgs = [][]string{
		{"-eo", "pid,user,%cpu,%mem,etime,cmd"},
		{"-o", "pid,user,etime,args"},
	}

	hostnameLabelPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
)

func NewContainerService(p ContainerServiceParams) *ContainerService {
	return &ContainerService{
		db:              p.DB,
		eventService:    p.EventService,
		dockerService:   p.DockerService,
		imageService:    p.ImageService,
		settingsService: p.SettingsService,
		projectService:  p.ProjectService,
		kvService:       p.KVService,
		podmanService:   p.PodmanService,
		buildService:    p.BuildService,
		stats: stats.New(stats.Params{
			Enabled: func(ctx context.Context) bool {
				return p.SettingsService.IsFeatureEnabled(ctx, types.FeatureContainerStats)
			},
			GetClient:  p.DockerService.GetClient,
			DockerHost: p.DockerService.DockerHost,
			CacheTTL:   stats.ContainerResourceBaselineTTL,
		}),
	}
}

func buildCleanNetworkingConfig(containerInspect mobyContainer.InspectResponse, apiVersion string) *mobyNetwork.NetworkingConfig {
	if len(kit.FromPtr(containerInspect.NetworkSettings).Networks) == 0 {
		return nil
	}

	endpointsConfig := map[string]*mobyNetwork.EndpointSettings{}
	for networkName, endpoint := range compat.SanitizeContainerCreateEndpointSettingsForDockerAPI(containerInspect.NetworkSettings.Networks, apiVersion) {
		if endpoint == nil {
			endpointsConfig[networkName] = nil
			continue
		}

		endpointsConfig[networkName] = &mobyNetwork.EndpointSettings{ //exhaustruct:enforce
			IPAMConfig:          endpoint.IPAMConfig,
			Links:               endpoint.Links,
			Aliases:             endpoint.Aliases,
			DriverOpts:          endpoint.DriverOpts,
			GwPriority:          endpoint.GwPriority,
			NetworkID:           endpoint.NetworkID,
			EndpointID:          endpoint.EndpointID,
			Gateway:             endpoint.Gateway,
			IPAddress:           endpoint.IPAddress,
			MacAddress:          endpoint.MacAddress,
			IPPrefixLen:         endpoint.IPPrefixLen,
			IPv6Gateway:         endpoint.IPv6Gateway,
			GlobalIPv6Address:   endpoint.GlobalIPv6Address,
			GlobalIPv6PrefixLen: endpoint.GlobalIPv6PrefixLen,
			DNSNames:            endpoint.DNSNames,
		}
	}

	if len(endpointsConfig) == 0 {
		return nil
	}

	return &mobyNetwork.NetworkingConfig{
		EndpointsConfig: endpointsConfig,
	}
}

func (s *ContainerService) inspectForRecreate(ctx context.Context, containerID string) (mobyClient.ContainerInspectResult, error) {
	return s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerInspectResult, error) {
		inspected, err := compat.ContainerInspectWithCompatibility(ctx, dockerClient, containerID, mobyClient.ContainerInspectOptions{})
		if err != nil || !kit.FromPtr(inspected.Container.State).Running {
			return inspected, err
		}
		for name, endpoint := range kit.FromPtr(inspected.Container.NetworkSettings).Networks {
			if kit.FromPtr(endpoint).IPAMConfig == nil {
				continue
			}
			network, networkErr := compat.NetworkInspectWithCompatibility(ctx, dockerClient, name, mobyClient.NetworkInspectOptions{})
			if networkErr != nil {
				return inspected, fmt.Errorf("inspect network %s: %w", name, networkErr)
			}
			if network.Network.Scope == "swarm" {
				endpoint.IPAMConfig = nil
			}
		}
		return inspected, nil
	})
}

func (s *ContainerService) pullRedeployImage(
	ctx context.Context,
	imageName, containerID, containerName, action string,
	credentials []types.ContainerRegistryCredential,
	user types.Actor,
) error {
	progressWriter, _ := ctx.Value(docker.ProgressWriterKey{}).(io.Writer)
	pullErr := s.imageService.Pull(ctx, imageInternal.PullRequest{
		Ref:         imageName,
		Progress:    progressWriter,
		User:        user,
		Credentials: credentials,
	})
	if pullErr != nil {
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeContainerError,
			ResourceType:  "container",
			ResourceID:    containerID,
			ResourceName:  containerName,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata: database.JSON{
				"action": action,
				"step":   kit.Ternary(errors.Is(pullErr, context.DeadlineExceeded), "pull_image_timeout", "pull_image"),
				"image":  imageName,
			},
		}, pullErr)
	}
	return pullErr
}

func (s *ContainerService) RecoverInterruptedRedeploys(ctx context.Context) error {
	entries, err := s.kvService.ListByPrefix(ctx, redeployJournalKeyPrefix)
	if err != nil {
		return fmt.Errorf("list redeploy journals: %w", err)
	}
	if len(entries) == 0 {
		return nil
	}

	list, err := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerListResult, error) {
		return dockerClient.ContainerList(ctx, mobyClient.ContainerListOptions{All: true})
	})
	if err != nil {
		return fmt.Errorf("list containers for redeploy recovery: %w", err)
	}

	byName := make(map[string]mobyContainer.Summary, len(list.Items))
	for _, c := range list.Items {
		for _, name := range c.Names {
			byName[strings.TrimPrefix(name, "/")] = c
		}
	}

	var firstErr error
	var removed, restored, skipped int
	for _, entry := range entries {
		var journal RedeployJournal
		if unmarshalErr := json.Unmarshal([]byte(entry.Value), &journal); unmarshalErr != nil {
			slog.WarnContext(ctx, "Failed to decode redeploy journal", "key", entry.Key, "error", unmarshalErr)
			continue
		}

		backup, backupExists := byName[journal.BackupName]
		if !backupExists {
			s.clearRedeployJournal(ctx, journal.OriginalID)
			continue
		}
		if backup.ID != journal.OriginalID {
			slog.WarnContext(ctx, "Skipping redeploy backup recovery: container is not the one Arcane renamed", "container", journal.BackupName, "id", backup.ID, "journaledId", journal.OriginalID)
			s.clearRedeployJournal(ctx, journal.OriginalID)
			skipped++
			continue
		}

		replacement, exists := byName[cmp.Or(journal.NewName, journal.OriginalName)]
		switch {
		case exists && replacement.State == mobyContainer.StateRunning:
			if removeErr := s.finishRedeploy(ctx, backup.ID, false); removeErr != nil {
				slog.WarnContext(ctx, "Failed to remove leftover redeploy backup", "container", journal.BackupName, "error", removeErr)
				firstErr = cmp.Or(firstErr, fmt.Errorf("remove redeploy backup %s: %w", journal.BackupName, removeErr))
				continue
			}
			removed++
		case exists:
			slog.WarnContext(ctx, "Leaving redeploy backup in place: replacement exists but is not running",
				"container", journal.BackupName,
				"replacement", cmp.Or(journal.NewName, journal.OriginalName),
				"state", replacement.State)
			skipped++
		default:
			if _, renameErr := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerRenameResult, error) {
				return dockerClient.ContainerRename(ctx, backup.ID, mobyClient.ContainerRenameOptions{NewName: journal.OriginalName})
			}); renameErr != nil {
				slog.WarnContext(ctx, "Failed to restore leftover redeploy backup", "container", journal.BackupName, "error", renameErr)
				firstErr = cmp.Or(firstErr, fmt.Errorf("restore redeploy backup %s: %w", journal.BackupName, renameErr))
				continue
			}
			s.clearRedeployJournal(ctx, journal.OriginalID)
			byName[journal.OriginalName] = backup
			restored++
			slog.WarnContext(ctx, "Restored original container from interrupted redeploy; start it manually if it should be running", "container", journal.OriginalName, "state", backup.State)
		}
	}

	if removed+restored+skipped > 0 {
		slog.InfoContext(ctx, "Recovered interrupted container redeploys", "removed", removed, "restored", restored, "skipped", skipped)
	}
	return firstErr
}

// Keep the journal on failure so startup recovery removes the backup.
func (s *ContainerService) finishRedeploy(ctx context.Context, originalID string, autoRemoved bool) error {
	if !autoRemoved {
		if _, err := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerRemoveResult, error) {
			return dockerClient.ContainerRemove(ctx, originalID, mobyClient.ContainerRemoveOptions{Force: true})
		}); err != nil {
			return err
		}
	}
	s.clearRedeployJournal(ctx, originalID)
	return nil
}

func (s *ContainerService) clearRedeployJournal(ctx context.Context, originalID string) {
	if err := s.kvService.Delete(ctx, redeployJournalKeyPrefix+originalID); err != nil {
		slog.WarnContext(ctx, "Failed to clear redeploy journal", "containerId", originalID, "error", err)
	}
}

func (s *ContainerService) restoreContainerAfterRedeployFailure(
	ctx context.Context,
	containerID, containerName, backupName, failedStep string,
	wasRunning bool,
	user types.Actor,
) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*s.dockerService.CallTimeout(dockerInternal.TimeoutContainer))
	defer cancel()

	s.eventService.MarkDockerExpectation("container", containerID, containerName)
	if wasRunning {
		if _, startErr := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerStartResult, error) {
			return dockerClient.ContainerStart(ctx, containerID, mobyClient.ContainerStartOptions{})
		}); startErr != nil {
			s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
				Type:          eventInternal.EventTypeContainerError,
				ResourceType:  "container",
				ResourceID:    containerID,
				ResourceName:  containerName,
				UserID:        user.ID,
				Username:      user.Username,
				EnvironmentID: "0",
				Metadata: database.JSON{
					"action":     "redeploy",
					"step":       "restore_start_original",
					"failedStep": failedStep,
				},
			}, startErr)
		}
	}

	if containerName == "" {
		return
	}

	if _, renameErr := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerRenameResult, error) {
		return dockerClient.ContainerRename(ctx, containerID, mobyClient.ContainerRenameOptions{NewName: containerName})
	}); renameErr != nil {
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeContainerError,
			ResourceType:  "container",
			ResourceID:    containerID,
			ResourceName:  backupName,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata: database.JSON{
				"action":     "redeploy",
				"step":       "restore_name",
				"failedStep": failedStep,
			},
		}, renameErr)
		return
	}
	s.clearRedeployJournal(ctx, containerID)
}

func (s *ContainerService) renameToRedeployBackup(ctx context.Context, containerID, containerName, backupName, newName string, user types.Actor) error {
	journal, err := json.Marshal(RedeployJournal{
		OriginalID:   containerID,
		OriginalName: containerName,
		BackupName:   backupName,
		NewName:      newName,
		StartedAt:    time.Now().UTC(),
	})
	if err != nil {
		return fmt.Errorf("marshal redeploy journal: %w", err)
	}
	if setErr := s.kvService.Set(ctx, redeployJournalKeyPrefix+containerID, string(journal)); setErr != nil {
		return fmt.Errorf("write redeploy journal: %w", setErr)
	}

	if _, renameErr := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerRenameResult, error) {
		return dockerClient.ContainerRename(ctx, containerID, mobyClient.ContainerRenameOptions{NewName: backupName})
	}); renameErr != nil {
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeContainerError,
			ResourceType:  "container",
			ResourceID:    containerID,
			ResourceName:  containerName,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata: database.JSON{
				"action":     "redeploy",
				"step":       "rename_old",
				"backupName": backupName,
			},
		}, renameErr)
		s.clearRedeployJournal(context.WithoutCancel(ctx), containerID)
		return fmt.Errorf("failed to rename existing container: %w", renameErr)
	}
	return nil
}

func (s *ContainerService) stopContainer(ctx context.Context, containerID string) error {
	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		return fmt.Errorf("failed to connect to Docker: %w", err)
	}
	_, err = dockerClient.ContainerStop(ctx, containerID, mobyClient.ContainerStopOptions{})
	return err
}

func (s *ContainerService) lockContainer(ctx context.Context, op, containerID string) (func(), error) {
	waitCtx, cancel := context.WithTimeout(ctx, leaseWaitTimeout)
	defer cancel()
	unlock, err := s.opLock.LockContext(waitCtx, "0:container:"+containerID)
	if err != nil {
		return nil, fmt.Errorf("%s %s: waiting for in-progress operation: %w", op, containerID, err)
	}
	return unlock, nil
}

func (s *ContainerService) runContainerLifecycleAction(ctx context.Context, containerID string, user types.Actor, cfg containerLifecycleAction) error {
	unlock, err := s.lockContainer(ctx, cfg.action+" container", containerID)
	if err != nil {
		return err
	}
	defer unlock()

	defer s.eventService.BeginDockerResourceSuppressionWindow("container", containerID, "")()
	err = cfg.runContainerAction(ctx)
	if err != nil {
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeContainerError,
			ResourceType:  "container",
			ResourceID:    containerID,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata:      database.JSON{"action": cfg.action},
		}, err)
		return err
	}

	metadata := database.JSON{
		"action":      cfg.action,
		"containerId": containerID,
	}
	maps.Copy(metadata, cfg.metadata)

	containerName, _ := ctx.Value(containerNameContextKey{}).(string)
	if logErr := s.eventService.LogResourceEvent(ctx, eventInternal.ResourceEvent{
		Type:          cfg.eventType,
		ResourceType:  "container",
		ResourceID:    containerID,
		ResourceName:  cmp.Or(containerName, containerID),
		UserID:        user.ID,
		Username:      user.Username,
		EnvironmentID: "0",
		Metadata:      metadata,
	}); logErr != nil {
		slog.WarnContext(ctx, "could not log container action", "action", cfg.action, "error", logErr)
	}
	return nil
}

func (s *ContainerService) StartContainer(ctx context.Context, containerID string, user types.Actor) error {
	return s.runContainerLifecycleAction(ctx, containerID, user, containerLifecycleAction{
		action:    "start",
		eventType: eventInternal.EventTypeContainerStart,
		runContainerAction: func(ctx context.Context) error {
			if handled, unitErr := s.podmanService.ContainerUnitAction(ctx, containerID, podman.Systemd.Start); handled {
				return unitErr
			}
			_, err := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerStartResult, error) {
				return dockerClient.ContainerStart(ctx, containerID, mobyClient.ContainerStartOptions{})
			})
			return err
		},
	})
}

func (s *ContainerService) StopContainer(ctx context.Context, containerID string, user types.Actor) error {
	return s.runContainerLifecycleAction(ctx, containerID, user, containerLifecycleAction{
		action:    "stop",
		eventType: eventInternal.EventTypeContainerStop,
		runContainerAction: func(ctx context.Context) error {
			if handled, unitErr := s.podmanService.ContainerUnitAction(ctx, containerID, podman.Systemd.Stop); handled {
				return unitErr
			}
			return s.stopContainer(ctx, containerID)
		},
	})
}

func (s *ContainerService) RestartContainer(ctx context.Context, containerID string, user types.Actor) error {
	return s.runContainerLifecycleAction(ctx, containerID, user, containerLifecycleAction{
		action:    "restart",
		eventType: eventInternal.EventTypeContainerRestart,
		runContainerAction: func(ctx context.Context) error {
			if handled, unitErr := s.podmanService.ContainerUnitAction(ctx, containerID, podman.Systemd.Restart); handled {
				return unitErr
			}
			dockerClient, err := s.dockerService.GetClient(ctx)
			if err != nil {
				return fmt.Errorf("failed to connect to Docker: %w", err)
			}
			_, err = dockerClient.ContainerRestart(ctx, containerID, mobyClient.ContainerRestartOptions{})
			return err
		},
	})
}

func (s *ContainerService) KillContainer(ctx context.Context, containerID, signal string, user types.Actor) error {
	return s.runContainerLifecycleAction(ctx, containerID, user, containerLifecycleAction{
		action:    "kill",
		eventType: eventInternal.EventTypeContainerKill,
		metadata:  database.JSON{"signal": signal},
		runContainerAction: func(ctx context.Context) error {
			_, err := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerKillResult, error) {
				return dockerClient.ContainerKill(ctx, containerID, mobyClient.ContainerKillOptions{Signal: signal})
			})
			return err
		},
	})
}

func (s *ContainerService) PauseContainer(ctx context.Context, containerID string, user types.Actor) error {
	return s.runContainerLifecycleAction(ctx, containerID, user, containerLifecycleAction{
		action:    "pause",
		eventType: eventInternal.EventTypeContainerPause,
		runContainerAction: func(ctx context.Context) error {
			_, err := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerPauseResult, error) {
				return dockerClient.ContainerPause(ctx, containerID, mobyClient.ContainerPauseOptions{})
			})
			return err
		},
	})
}

func (s *ContainerService) UnpauseContainer(ctx context.Context, containerID string, user types.Actor) error {
	return s.runContainerLifecycleAction(ctx, containerID, user, containerLifecycleAction{
		action:    "unpause",
		eventType: eventInternal.EventTypeContainerUnpause,
		runContainerAction: func(ctx context.Context) error {
			_, err := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerUnpauseResult, error) {
				return dockerClient.ContainerUnpause(ctx, containerID, mobyClient.ContainerUnpauseOptions{})
			})
			return err
		},
	})
}

func (s *ContainerService) CommitContainer(ctx context.Context, containerID string, req types.ContainerCommitRequest, user types.Actor) (*types.ContainerCommitResult, error) {
	containerID = strings.TrimSpace(containerID)
	if containerID == "" {
		return nil, errors.New("container ID is required")
	}

	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeImageError,
			ResourceType:  "container",
			ResourceID:    containerID,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata:      database.JSON{"action": "commit"},
		}, err)
		return nil, fmt.Errorf("failed to connect to Docker: %w", err)
	}

	repository := strings.TrimSpace(req.Repository)
	tag := strings.TrimSpace(req.Tag)
	reference := kit.Ternary(repository != "" && tag != "", repository+":"+tag, repository)

	result, err := dockerClient.ContainerCommit(ctx, containerID, mobyClient.ContainerCommitOptions{
		Reference: reference,
		Comment:   strings.TrimSpace(req.Comment),
		Author:    strings.TrimSpace(req.Author),
		Changes:   req.Changes,
		NoPause:   req.NoPause,
	})
	if err != nil {
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeImageError,
			ResourceType:  "container",
			ResourceID:    containerID,
			ResourceName:  reference,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata:      database.JSON{"action": "commit", "reference": reference},
		}, err)
		return nil, fmt.Errorf("failed to commit container: %w", err)
	}

	if logErr := s.eventService.LogResourceEvent(ctx, eventInternal.ResourceEvent{
		Type:          eventInternal.EventTypeImageCommit,
		ResourceType:  "image",
		ResourceID:    result.ID,
		ResourceName:  reference,
		UserID:        user.ID,
		Username:      user.Username,
		EnvironmentID: "0",
		Metadata: database.JSON{
			"action":      "commit",
			"containerId": containerID,
			"imageId":     result.ID,
			"repository":  repository,
			"tag":         tag,
			"reference":   reference,
			"noPause":     req.NoPause,
		},
	}); logErr != nil {
		slog.WarnContext(ctx, "could not log container commit action", "container", containerID, "image", result.ID, "error", logErr)
	}

	return &types.ContainerCommitResult{ID: result.ID}, nil
}

func (s *ContainerService) RedeployContainer(ctx context.Context, containerID string, user types.Actor) (string, error) {
	unlock, err := s.lockContainer(ctx, "redeploy container", containerID)
	if err != nil {
		return "", err
	}
	defer unlock()

	containerJSON, err := s.inspectForRecreate(ctx, containerID)
	if err != nil {
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeContainerError,
			ResourceType:  "container",
			ResourceID:    containerID,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata: database.JSON{
				"action": "redeploy",
				"step":   "inspect",
			},
		}, err)
		return "", fmt.Errorf("failed to inspect container: %w", err)
	}

	containerInfo := containerJSON.Container
	if containerInfo.Config == nil {
		err = errors.New("container config is nil")
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeContainerError,
			ResourceType:  "container",
			ResourceID:    containerID,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata: database.JSON{
				"action": "redeploy",
				"step":   "validate_config",
			},
		}, err)
		return "", fmt.Errorf("failed to redeploy container: %w", err)
	}
	if guardErr := s.podmanService.GuardQuadletManaged(ctx, containerInfo.Config.Labels); guardErr != nil {
		return "", guardErr
	}
	if containerInfo.Config.Labels[api.HookLabel] != "" || containerInfo.Config.Labels[projects.JobRunLabel] != "" {
		return "", common.Classify(common.ErrValidation, errors.New("compose hook runners and job runs cannot be redeployed; redeploy their project instead"))
	}

	containerName := strings.TrimPrefix(containerInfo.Name, "/")
	apiVersion, _ := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (string, error) {
		return compat.DetectDockerAPIVersion(ctx, dockerClient), nil
	})

	currentContainerID, currentContainerErr := cgroup.CurrentContainerID()
	if labels.ShouldDisableArcaneServerRedeploy(labels.RedeployCheck{
		CurrentErr:         currentContainerErr,
		Labels:             containerInfo.Config.Labels,
		ContainerID:        containerInfo.ID,
		CurrentContainerID: currentContainerID,
	}) {
		err = errors.New("arcane cannot redeploy itself; use the system upgrade flow (Settings -> Updates) instead")
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeContainerError,
			ResourceType:  "container",
			ResourceID:    containerID,
			ResourceName:  containerName,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata: database.JSON{
				"action": "redeploy",
				"step":   "self_redeploy_blocked",
			},
		}, err)
		return "", err
	}

	if projectName, serviceName := docker.ComposeProjectLabel(containerInfo.Config.Labels), docker.ComposeServiceLabel(containerInfo.Config.Labels); projectName != "" && serviceName != "" {
		proj, projectErr := s.projectService.GetProjectByComposeName(ctx, projectName)
		// Real DB errors surface so a transient failure doesn't silently recreate from stale cached config.
		if projectErr != nil && !errors.Is(projectErr, common.ErrNotFound) {
			return "", fmt.Errorf("failed to look up compose project %s: %w", projectName, projectErr)
		}
		if projectErr == nil {
			slog.InfoContext(
				ctx, "RedeployContainer: detected compose container, using project-based redeploy",
				"containerId", containerID,
				"project", projectName,
				"service", serviceName,
			)

			if updateProjectServicesErr := s.projectService.UpdateProjectServices(ctx, proj.ID, projectInternal.ServiceUpdateOptions{
				User:            user,
				Services:        []string{serviceName},
				KeepLocalImages: true,
			}); updateProjectServicesErr != nil {
				s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
					Type:          eventInternal.EventTypeContainerError,
					ResourceType:  "container",
					ResourceID:    containerID,
					ResourceName:  containerName,
					UserID:        user.ID,
					Username:      user.Username,
					EnvironmentID: "0",
					Metadata: database.JSON{
						"action":      "redeploy",
						"step":        "compose_update_services",
						"project":     projectName,
						"service":     serviceName,
						"projectId":   proj.ID,
						"projectName": proj.Name,
					},
				}, updateProjectServicesErr)
				return "", fmt.Errorf("compose redeploy failed for %s/%s: %w", projectName, serviceName, updateProjectServicesErr)
			}

			// The compose update above already failed if local Docker were disabled.
			dockerHost, _ := s.dockerService.DockerHost()
			newID, lookupErr := projects.FindComposeServiceContainerID(ctx, dockerHost, projectName, serviceName)
			if lookupErr != nil {
				slog.WarnContext(ctx, "failed to resolve container via compose ps after redeploy", "project", projectName, "service", serviceName, "err", lookupErr)
			}

			// An unlocated replacement falls back to the original ID so the handler can degrade gracefully.
			if logErr := s.eventService.LogResourceEvent(ctx, eventInternal.ResourceEvent{
				Type:          eventInternal.EventTypeContainerDeploy,
				ResourceType:  "container",
				ResourceID:    cmp.Or(newID, containerID),
				ResourceName:  containerName,
				UserID:        user.ID,
				Username:      user.Username,
				EnvironmentID: "0",
				Metadata: database.JSON{
					"action":        "redeploy",
					"containerId":   cmp.Or(newID, containerID),
					"containerName": containerName,
					"project":       projectName,
					"service":       serviceName,
					"projectId":     proj.ID,
					"via":           "compose",
				},
			}); logErr != nil {
				slog.WarnContext(ctx, "failed to log compose redeploy event", "err", logErr)
			}

			return cmp.Or(newID, containerID), nil
		}

		slog.WarnContext(
			ctx, "RedeployContainer: compose project not registered, falling back to standalone redeploy",
			"containerId", containerID,
			"project", projectName,
			"service", serviceName,
		)
	}

	if containerInfo.Config.Image != "" {
		if pullRedeployImageErr := s.pullRedeployImage(ctx, containerInfo.Config.Image, containerID, containerName, "redeploy", nil, user); pullRedeployImageErr != nil {
			return "", pullRedeployImageErr
		}
	}

	return s.recreateContainer(
		ctx,
		containerInfo,
		"redeploy",
		containerName,
		new(*containerInfo.Config),
		containerInfo.HostConfig,
		buildCleanNetworkingConfig(containerInfo, apiVersion),
		apiVersion,
		eventInternal.EventTypeContainerDeploy,
		user,
	)
}

func prepareRecreateHostConfigs(ctx context.Context, dockerClient *mobyClient.Client, containerID string, restoreHostConfig, createHostConfig *mobyContainer.HostConfig) (recreateHostConfigs, error) {
	restore, _, _, err := compat.PrepareRecreateHostConfigForEngine(ctx, dockerClient, containerID, restoreHostConfig)
	if err != nil {
		return recreateHostConfigs{}, err
	}
	create, sanitized, engine, err := compat.PrepareRecreateHostConfigForEngine(ctx, dockerClient, containerID, createHostConfig)
	return recreateHostConfigs{
		restore:   restore,
		create:    create,
		engine:    engine,
		sanitized: sanitized,
	}, err
}

func (s *ContainerService) recreateContainer(
	ctx context.Context,
	containerInfo mobyContainer.InspectResponse,
	action, newName string,
	newConfig *mobyContainer.Config,
	newHostConfig *mobyContainer.HostConfig,
	networkingConfig *mobyNetwork.NetworkingConfig,
	apiVersion string,
	eventType eventInternal.EventType,
	user types.Actor,
) (string, error) {
	containerName := strings.TrimPrefix(containerInfo.Name, "/")
	wasRunning := kit.FromPtr(containerInfo.State).Running

	// A running auto-remove container is deleted by the daemon the moment it stops, so its stop is
	// deferred until the replacement exists; only a start failure can still lose the original.
	stopAfterCreate := wasRunning && kit.FromPtr(containerInfo.HostConfig).AutoRemove

	var err error
	restoreHostConfig := kit.FromPtr(containerInfo.HostConfig)
	restoreHostConfig.NetworkMode = selfcontainer.AttachedNetworkMode(restoreHostConfig.NetworkMode, kit.FromPtr(containerInfo.NetworkSettings).Networks)
	restoreHostConfig.Binds, restoreHostConfig.Mounts, err = volumes.PreserveMounts(ctx, volumes.PreserveMountsOptions{
		Platform:    containerInfo.Platform,
		Binds:       restoreHostConfig.Binds,
		Mounts:      restoreHostConfig.Mounts,
		MountPoints: containerInfo.Mounts,
	})
	if err != nil {
		return "", fmt.Errorf("preserve volumes of container %s: %w", containerName, err)
	}
	createHostConfig := kit.FromPtr(newHostConfig)
	createHostConfig.NetworkMode = selfcontainer.AttachedNetworkMode(createHostConfig.NetworkMode, kit.FromPtr(networkingConfig).EndpointsConfig)
	createHostConfig.Binds, createHostConfig.Mounts, err = volumes.PreserveMounts(ctx, volumes.PreserveMountsOptions{
		Platform:    containerInfo.Platform,
		Binds:       createHostConfig.Binds,
		Mounts:      createHostConfig.Mounts,
		MountPoints: retainedVolumeMountPoints(containerInfo.Platform, kit.FromPtr(containerInfo.HostConfig), createHostConfig, containerInfo.Mounts),
	})
	if err != nil {
		return "", fmt.Errorf("preserve volumes of container %s: %w", containerName, err)
	}
	prepared, err := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (recreateHostConfigs, error) {
		return prepareRecreateHostConfigs(ctx, dockerClient, containerInfo.ID, &restoreHostConfig, &createHostConfig)
	})
	if err != nil {
		return "", fmt.Errorf("prepare host config of container %s: %w", containerName, err)
	}
	if prepared.sanitized {
		slog.InfoContext(ctx, "Stripped unsupported host config field for recreate",
			"container", containerName,
			"containerId", containerInfo.ID,
			"engine", prepared.engine.Name,
			"cgroupVersion", prepared.engine.CgroupVersion,
			"field", "memorySwappiness",
		)
	}

	defer s.eventService.BeginDockerResourceSuppressionWindow("container", containerInfo.ID, containerName)()
	backupName := fmt.Sprintf("%s%s%d", cmp.Or(containerName, "arcane-redeploy-"+containerInfo.ID[:min(12, len(containerInfo.ID))]), redeployBackupInfix, time.Now().Unix())

	// Stopping the original made the daemon delete it, so rebuild it from the inspected config.
	// A returned error means the workload is down and is joined into the start error.
	restoreAutoRemoveOriginal := func(ctx context.Context) error {
		originalConfig := *containerInfo.Config
		if originalConfig.Hostname == containerInfo.ID[:min(12, len(containerInfo.ID))] {
			originalConfig.Hostname = "" // keep: copying Docker's 24-field container.Config to clear one field is unreadable
		}

		defer s.eventService.BeginDockerResourceSuppressionWindow("container", "", containerName)()
		restoreResp, restoreCreateErr := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerCreateResult, error) {
			return compat.ContainerCreateWithCompatibility(ctx, dockerClient, compat.CreateRequest{
				Options: mobyClient.ContainerCreateOptions{
					Config:           &originalConfig,
					HostConfig:       prepared.restore,
					NetworkingConfig: buildCleanNetworkingConfig(containerInfo, apiVersion),
					Name:             containerName,
				},
				APIVersion: apiVersion,
			})
		})
		if restoreCreateErr != nil {
			s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
				Type:          eventInternal.EventTypeContainerError,
				ResourceType:  "container",
				ResourceID:    containerInfo.ID,
				ResourceName:  containerName,
				UserID:        user.ID,
				Username:      user.Username,
				EnvironmentID: "0",
				Metadata: database.JSON{
					"action": "redeploy",
					"step":   "restore_create_original",
				},
			}, restoreCreateErr)
			return fmt.Errorf("failed to recreate original auto-remove container: %w", restoreCreateErr)
		}

		defer s.eventService.BeginDockerResourceSuppressionWindow("container", restoreResp.ID, containerName)()
		if _, restoreStartErr := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerStartResult, error) {
			return dockerClient.ContainerStart(ctx, restoreResp.ID, mobyClient.ContainerStartOptions{})
		}); restoreStartErr != nil {
			s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
				Type:          eventInternal.EventTypeContainerError,
				ResourceType:  "container",
				ResourceID:    restoreResp.ID,
				ResourceName:  containerName,
				UserID:        user.ID,
				Username:      user.Username,
				EnvironmentID: "0",
				Metadata: database.JSON{
					"action": "redeploy",
					"step":   "restore_start_original",
				},
			}, restoreStartErr)
			return fmt.Errorf("failed to restart original auto-remove container: %w", restoreStartErr)
		}

		slog.InfoContext(
			ctx, "restored auto-remove container after failed recreate",
			"oldContainerId", containerInfo.ID,
			"restoredContainerId", restoreResp.ID,
			"containerName", containerName,
		)
		return nil
	}

	s.eventService.MarkDockerExpectation("container", containerInfo.ID, containerName)
	if containerName != "" {
		if renameErr := s.renameToRedeployBackup(ctx, containerInfo.ID, containerName, backupName, newName, user); renameErr != nil {
			return "", renameErr
		}
	}
	if wasRunning && !stopAfterCreate {
		if stopErr := s.stopContainer(ctx, containerInfo.ID); stopErr != nil {
			s.restoreContainerAfterRedeployFailure(ctx, containerInfo.ID, containerName, backupName, "stop", false, user)
			s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
				Type:          eventInternal.EventTypeContainerError,
				ResourceType:  "container",
				ResourceID:    containerInfo.ID,
				ResourceName:  containerName,
				UserID:        user.ID,
				Username:      user.Username,
				EnvironmentID: "0",
				Metadata: database.JSON{
					"action": "redeploy",
					"step":   "stop",
				},
			}, stopErr)
			return "", fmt.Errorf("failed to stop container: %w", stopErr)
		}
	}

	if newConfig.Hostname == containerInfo.ID[:min(12, len(containerInfo.ID))] {
		newConfig.Hostname = "" // keep: copying Docker's 24-field container.Config to clear one field is unreadable
	}

	defer s.eventService.BeginDockerResourceSuppressionWindow("container", "", newName)()
	createResp, err := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerCreateResult, error) {
		return compat.ContainerCreateWithCompatibility(ctx, dockerClient, compat.CreateRequest{
			Options: mobyClient.ContainerCreateOptions{
				Config:           newConfig,
				HostConfig:       prepared.create,
				NetworkingConfig: networkingConfig,
				Name:             newName,
			},
			APIVersion: apiVersion,
		})
	})
	if err != nil {
		s.restoreContainerAfterRedeployFailure(ctx, containerInfo.ID, containerName, backupName, "create", wasRunning && !stopAfterCreate, user)
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeContainerError,
			ResourceType:  "container",
			ResourceID:    containerInfo.ID,
			ResourceName:  containerName,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata: database.JSON{
				"action": action,
				"step":   "create",
				"image":  newConfig.Image,
			},
		}, err)
		return "", fmt.Errorf("failed to recreate container: %w", err)
	}

	defer s.eventService.BeginDockerResourceSuppressionWindow("container", createResp.ID, newName)()

	if stopAfterCreate {
		if containerStopErr := s.stopContainer(ctx, containerInfo.ID); containerStopErr != nil {
			if _, removeErr := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerRemoveResult, error) {
				return dockerClient.ContainerRemove(ctx, createResp.ID, mobyClient.ContainerRemoveOptions{Force: true})
			}); removeErr != nil {
				s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
					Type:          eventInternal.EventTypeContainerError,
					ResourceType:  "container",
					ResourceID:    createResp.ID,
					ResourceName:  containerName,
					UserID:        user.ID,
					Username:      user.Username,
					EnvironmentID: "0",
					Metadata: database.JSON{
						"action": action,
						"step":   "cleanup_failed_stop",
					},
				}, removeErr)
			}
			s.restoreContainerAfterRedeployFailure(ctx, containerInfo.ID, containerName, backupName, "stop", false, user)
			s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
				Type:          eventInternal.EventTypeContainerError,
				ResourceType:  "container",
				ResourceID:    containerInfo.ID,
				ResourceName:  containerName,
				UserID:        user.ID,
				Username:      user.Username,
				EnvironmentID: "0",
				Metadata: database.JSON{
					"action": action,
					"step":   "stop",
				},
			}, containerStopErr)
			return "", fmt.Errorf("failed to stop container: %w", containerStopErr)
		}
	}

	if wasRunning {
		if _, err = s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerStartResult, error) {
			return dockerClient.ContainerStart(ctx, createResp.ID, mobyClient.ContainerStartOptions{})
		}); err != nil {
			// Remove the replacement and roll back to the original. A deferred-stop auto-remove original
			// is rebuilt from its inspected config; a failed restore joins the start error.
			rollbackCtx, cancelRollback := context.WithTimeout(context.WithoutCancel(ctx), 2*s.dockerService.CallTimeout(dockerInternal.TimeoutContainer))
			defer cancelRollback()
			s.eventService.MarkDockerExpectation("container", createResp.ID, containerName)
			_, removeErr := s.dockerService.Call(rollbackCtx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerRemoveResult, error) {
				return dockerClient.ContainerRemove(ctx, createResp.ID, mobyClient.ContainerRemoveOptions{Force: true})
			})
			if removeErr != nil {
				s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
					Type:          eventInternal.EventTypeContainerError,
					ResourceType:  "container",
					ResourceID:    createResp.ID,
					ResourceName:  containerName,
					UserID:        user.ID,
					Username:      user.Username,
					EnvironmentID: "0",
					Metadata: database.JSON{
						"action": action,
						"step":   "cleanup_failed_start",
					},
				}, removeErr)
			}
			if stopAfterCreate {
				if restoreErr := restoreAutoRemoveOriginal(rollbackCtx); restoreErr != nil {
					err = errors.Join(err, kit.Ternary(removeErr != nil, fmt.Errorf("failed to remove replacement container: %w", removeErr), nil), restoreErr)
				}
				s.clearRedeployJournal(rollbackCtx, containerInfo.ID)
			} else {
				s.restoreContainerAfterRedeployFailure(rollbackCtx, containerInfo.ID, containerName, backupName, "start", wasRunning, user)
			}
			s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
				Type:          eventInternal.EventTypeContainerError,
				ResourceType:  "container",
				ResourceID:    createResp.ID,
				ResourceName:  containerName,
				UserID:        user.ID,
				Username:      user.Username,
				EnvironmentID: "0",
				Metadata: database.JSON{
					"action": action,
					"step":   "start",
					"image":  newConfig.Image,
				},
			}, err)
			return "", fmt.Errorf("failed to start new container: %w", err)
		}
	}

	slog.InfoContext(
		ctx, "container recreated successfully",
		"action", action,
		"oldContainerId", containerInfo.ID,
		"newContainerId", createResp.ID,
		"containerName", newName,
		"image", newConfig.Image,
	)

	// After a deferred stop the daemon has already auto-removed the original.
	if containerRemoveErr := s.finishRedeploy(ctx, containerInfo.ID, stopAfterCreate); containerRemoveErr != nil {
		slog.WarnContext(
			ctx, "failed to remove old container after successful recreate",
			"containerId", containerInfo.ID,
			"backupName", backupName,
			"error", containerRemoveErr,
		)
	}

	if logErr := s.eventService.LogResourceEvent(ctx, eventInternal.ResourceEvent{
		Type:          eventType,
		ResourceType:  "container",
		ResourceID:    createResp.ID,
		ResourceName:  newName,
		UserID:        user.ID,
		Username:      user.Username,
		EnvironmentID: "0",
		Metadata: database.JSON{
			"action":        action,
			"containerId":   containerInfo.ID,
			"containerName": newName,
			"image":         newConfig.Image,
		},
	}); logErr != nil {
		slog.WarnContext(ctx, "failed to log recreate event", "err", logErr)
	}

	if wasRunning && containerInfo.Image != "" && s.settingsService.GetBoolSetting(ctx, "pruneAfterUpdating") {
		s.imageService.PruneAfterUpdate(ctx, map[string]string{newName: containerInfo.Image}, user)
	}
	return createResp.ID, nil
}

func healthConfigFromCreate(hc *types.ContainerHealthcheckCreate) *mobyContainer.HealthConfig {
	if hc == nil {
		return nil
	}

	return &mobyContainer.HealthConfig{
		Test:          append([]string{}, hc.Test...),
		Interval:      time.Duration(hc.Interval) * time.Second,
		Timeout:       time.Duration(hc.Timeout) * time.Second,
		StartPeriod:   time.Duration(hc.StartPeriod) * time.Second,
		StartInterval: time.Duration(hc.StartInterval) * time.Second,
		Retries:       hc.Retries,
	}
}

func retainedVolumeMountPoints(platform string, original, updated mobyContainer.HostConfig, mountPoints []mobyContainer.MountPoint) []mobyContainer.MountPoint {
	isWindows := strings.EqualFold(platform, "windows")
	sameDest := func(a, b string) bool {
		if isWindows {
			return strings.EqualFold(strings.TrimRight(strings.ReplaceAll(a, "/", `\`), `\`), strings.TrimRight(strings.ReplaceAll(b, "/", `\`), `\`))
		}
		return path.Clean(a) == path.Clean(b)
	}
	specAt := func(hc mobyContainer.HostConfig, destination string) (bool, bool) {
		if i := slices.IndexFunc(hc.Mounts, func(m mobyMount.Mount) bool { return sameDest(m.Target, destination) }); i >= 0 {
			return true, hc.Mounts[i].Type == mobyMount.TypeVolume && hc.Mounts[i].Source == ""
		}
		for _, bind := range hc.Binds {
			if spec, err := format.ParseVolume(bind); err == nil && sameDest(spec.Target, destination) {
				return true, spec.Source == ""
			}
		}
		return false, false
	}

	return slices.DeleteFunc(slices.Clone(mountPoints), func(mp mobyContainer.MountPoint) bool {
		inOriginal, _ := specAt(original, mp.Destination)
		inUpdated, anonymous := specAt(updated, mp.Destination)
		return kit.Ternary(inUpdated, !anonymous, inOriginal)
	})
}

func mergeEditMounts(existing []mobyMount.Mount, requested []types.ContainerMountCreate) []mobyMount.Mount {
	priorByKey := make(map[string]mobyMount.Mount, len(existing))
	for _, prior := range existing {
		if _, seen := priorByKey[string(prior.Type)+"\x00"+prior.Target]; !seen {
			priorByKey[string(prior.Type)+"\x00"+prior.Target] = prior
		}
	}

	out := make([]mobyMount.Mount, 0, len(requested))
	for _, req := range requested {
		prior := priorByKey[req.Type+"\x00"+req.Target]
		out = append(out, mobyMount.Mount{ //exhaustruct:enforce
			Type:           mobyMount.Type(req.Type),
			Source:         req.Source,
			Target:         req.Target,
			ReadOnly:       req.ReadOnly,
			Consistency:    prior.Consistency,
			BindOptions:    prior.BindOptions,
			VolumeOptions:  prior.VolumeOptions,
			ImageOptions:   prior.ImageOptions,
			TmpfsOptions:   prior.TmpfsOptions,
			ClusterOptions: prior.ClusterOptions,
		})
	}
	return out
}

func portMapFromCreate(bindings map[string][]types.ContainerPortBindingCreate) (mobyNetwork.PortMap, error) {
	out := mobyNetwork.PortMap{}
	for portSpec, bindingList := range bindings {
		port, err := mobyNetwork.ParsePort(kit.Ternary(strings.Contains(portSpec, "/"), portSpec, portSpec+"/tcp"))
		if err != nil {
			return nil, fmt.Errorf("invalid port %s: %w", portSpec, err)
		}
		mapped := make([]mobyNetwork.PortBinding, 0, len(bindingList))
		for _, binding := range bindingList {
			hostIP, parseAddrErr := netip.ParseAddr(strings.TrimSpace(binding.HostIP))
			if parseAddrErr != nil && strings.TrimSpace(binding.HostIP) != "" {
				return nil, fmt.Errorf("invalid host IP %s: %w", strings.TrimSpace(binding.HostIP), parseAddrErr)
			}
			mapped = append(mapped, mobyNetwork.PortBinding{HostIP: hostIP, HostPort: binding.HostPort})
		}
		out[port] = mapped
	}
	return out, nil
}

func endpointIPAMFromCreate(ep types.ContainerEndpointSettingsCreate) (*mobyNetwork.EndpointIPAMConfig, error) {
	if strings.TrimSpace(ep.IPv4Address) == "" && strings.TrimSpace(ep.IPv6Address) == "" {
		return nil, nil
	}

	ipv4, ipv4Err := netip.ParseAddr(strings.TrimSpace(ep.IPv4Address))
	if ipv4Err != nil && strings.TrimSpace(ep.IPv4Address) != "" {
		return nil, fmt.Errorf("invalid IPv4 address %s: %w", strings.TrimSpace(ep.IPv4Address), ipv4Err)
	}
	ipv6, ipv6Err := netip.ParseAddr(strings.TrimSpace(ep.IPv6Address))
	if ipv6Err != nil && strings.TrimSpace(ep.IPv6Address) != "" {
		return nil, fmt.Errorf("invalid IPv6 address %s: %w", strings.TrimSpace(ep.IPv6Address), ipv6Err)
	}
	return &mobyNetwork.EndpointIPAMConfig{IPv4Address: ipv4, IPv6Address: ipv6}, nil
}

func applyEditToContainerConfig(cfg mobyContainer.Config, previousBindings mobyNetwork.PortMap, req types.ContainerEdit) (mobyContainer.Config, error) {
	if hostname := strings.TrimSpace(kit.FromPtr(req.Hostname)); req.Hostname != nil && hostname != cfg.Hostname {
		if err := validateContainerHostname(hostname); err != nil {
			return mobyContainer.Config{}, err
		}
	}
	newBindings, err := portMapFromCreate(kit.FromPtr(kit.FromPtr(req.HostConfig).PortBindings))
	if err != nil {
		return mobyContainer.Config{}, err
	}
	exposed := mobyNetwork.PortSet{}
	for port := range newBindings {
		exposed[port] = struct{}{}
	}
	for port := range cfg.ExposedPorts {
		if _, wasBound := previousBindings[port]; !wasBound {
			exposed[port] = struct{}{}
		}
	}

	return mobyContainer.Config{ //exhaustruct:enforce
		Hostname:        kit.Ternary(req.Hostname != nil, strings.TrimSpace(kit.FromPtr(req.Hostname)), cfg.Hostname),
		Domainname:      cfg.Domainname,
		User:            kit.PointerToOption(req.User).OrElse(cfg.User),
		AttachStdin:     cfg.AttachStdin,
		AttachStdout:    cfg.AttachStdout,
		AttachStderr:    cfg.AttachStderr,
		ExposedPorts:    kit.Ternary(kit.FromPtr(req.HostConfig).PortBindings != nil, exposed, cfg.ExposedPorts),
		Tty:             cfg.Tty,
		OpenStdin:       cfg.OpenStdin,
		StdinOnce:       cfg.StdinOnce,
		Env:             kit.Ternary(req.Environment != nil, append([]string{}, kit.FromPtr(req.Environment)...), cfg.Env),
		Cmd:             kit.Ternary(req.Command != nil, append([]string{}, kit.FromPtr(req.Command)...), cfg.Cmd),
		Healthcheck:     kit.Ternary(req.ClearHealthcheck, nil, cmp.Or(healthConfigFromCreate(req.Healthcheck), cfg.Healthcheck)),
		ArgsEscaped:     cfg.ArgsEscaped,
		Image:           cmp.Or(strings.TrimSpace(kit.FromPtr(req.Image)), cfg.Image),
		Volumes:         cfg.Volumes,
		WorkingDir:      kit.PointerToOption(req.WorkingDir).OrElse(cfg.WorkingDir),
		Entrypoint:      kit.Ternary(req.Entrypoint != nil, append([]string{}, kit.FromPtr(req.Entrypoint)...), cfg.Entrypoint),
		NetworkDisabled: cfg.NetworkDisabled,
		OnBuild:         cfg.OnBuild,
		Labels:          kit.Ternary(req.Labels != nil, maps.Clone(kit.FromPtr(req.Labels)), cfg.Labels),
		StopSignal:      cfg.StopSignal,
		StopTimeout:     cfg.StopTimeout,
		Shell:           cfg.Shell,
	}, nil
}

func applyEditToHostConfig(hc *mobyContainer.HostConfig, req types.ContainerEdit) error {
	if req.HostConfig == nil {
		return nil
	}

	newBindings, err := portMapFromCreate(kit.FromPtr(req.HostConfig.PortBindings))
	if err != nil {
		return err
	}

	if req.HostConfig.RestartPolicy != nil {
		hc.RestartPolicy = mobyContainer.RestartPolicy{ // keep: Docker's ~70-field container.HostConfig is unreadable as a literal
			Name:              mobyContainer.RestartPolicyMode(req.HostConfig.RestartPolicy.Name),
			MaximumRetryCount: req.HostConfig.RestartPolicy.MaximumRetryCount,
		}
	}
	hc.Binds = kit.Ternary(req.HostConfig.Binds != nil, append([]string{}, kit.FromPtr(req.HostConfig.Binds)...), hc.Binds)          // keep: ~70-field HostConfig
	hc.Mounts = kit.Ternary(req.HostConfig.Mounts != nil, mergeEditMounts(hc.Mounts, kit.FromPtr(req.HostConfig.Mounts)), hc.Mounts) // keep: ~70-field HostConfig
	hc.PortBindings = kit.Ternary(req.HostConfig.PortBindings != nil, newBindings, hc.PortBindings)                                  // keep: ~70-field HostConfig
	hc.Privileged = kit.PointerToOption(req.HostConfig.Privileged).OrElse(hc.Privileged)                                             // keep: ~70-field HostConfig
	hc.CapAdd = kit.Ternary(req.HostConfig.CapAdd != nil, append([]string{}, kit.FromPtr(req.HostConfig.CapAdd)...), hc.CapAdd)      // keep: ~70-field HostConfig
	hc.CapDrop = kit.Ternary(req.HostConfig.CapDrop != nil, append([]string{}, kit.FromPtr(req.HostConfig.CapDrop)...), hc.CapDrop)  // keep: ~70-field HostConfig
	hc.AutoRemove = kit.PointerToOption(req.HostConfig.AutoRemove).OrElse(hc.AutoRemove)                                             // keep: ~70-field HostConfig
	hc.ReadonlyRootfs = kit.PointerToOption(req.HostConfig.ReadonlyRootfs).OrElse(hc.ReadonlyRootfs)                                 // keep: ~70-field HostConfig
	hc.Memory = kit.PointerToOption(req.HostConfig.Memory).OrElse(hc.Memory)                                                         // keep: ~70-field HostConfig
	hc.MemorySwap = kit.PointerToOption(req.HostConfig.MemorySwap).OrElse(hc.MemorySwap)                                             // keep: ~70-field HostConfig
	hc.NanoCPUs = kit.PointerToOption(req.HostConfig.NanoCPUs).OrElse(hc.NanoCPUs)                                                   // keep: ~70-field HostConfig
	hc.CPUShares = kit.PointerToOption(req.HostConfig.CPUShares).OrElse(hc.CPUShares)                                                // keep: ~70-field HostConfig

	return nil
}

func buildEditNetworkingConfig(containerInspect mobyContainer.InspectResponse, req *types.ContainerNetworkingConfigCreate, apiVersion string) (*mobyNetwork.NetworkingConfig, error) {
	if mode := kit.FromPtr(containerInspect.HostConfig).NetworkMode; mode.IsHost() || mode.IsNone() || mode.IsContainer() {
		return nil, nil
	}

	if req == nil {
		return buildCleanNetworkingConfig(containerInspect, apiVersion), nil
	}

	existing := kit.FromPtr(buildCleanNetworkingConfig(containerInspect, apiVersion)).EndpointsConfig
	endpoints := make(map[string]*mobyNetwork.EndpointSettings, len(req.EndpointsConfig))
	for name, epReq := range req.EndpointsConfig {
		ipam, err := endpointIPAMFromCreate(epReq)
		if err != nil {
			return nil, err
		}
		prior := kit.FromPtr(existing[name])
		endpoints[name] = &mobyNetwork.EndpointSettings{ //exhaustruct:enforce
			IPAMConfig:          ipam,
			Links:               prior.Links,
			Aliases:             append([]string{}, epReq.Aliases...),
			DriverOpts:          prior.DriverOpts,
			GwPriority:          prior.GwPriority,
			NetworkID:           prior.NetworkID,
			EndpointID:          prior.EndpointID,
			Gateway:             prior.Gateway,
			IPAddress:           prior.IPAddress,
			MacAddress:          prior.MacAddress,
			IPPrefixLen:         prior.IPPrefixLen,
			IPv6Gateway:         prior.IPv6Gateway,
			GlobalIPv6Address:   prior.GlobalIPv6Address,
			GlobalIPv6PrefixLen: prior.GlobalIPv6PrefixLen,
			DNSNames:            prior.DNSNames,
		}
	}

	if len(endpoints) == 0 {
		return nil, nil
	}
	return &mobyNetwork.NetworkingConfig{EndpointsConfig: endpoints}, nil
}

func (s *ContainerService) GetContainerEditConfig(ctx context.Context, containerID string) (types.ContainerEditConfig, error) {
	containerJSON, err := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerInspectResult, error) {
		return compat.ContainerInspectWithCompatibility(ctx, dockerClient, containerID, mobyClient.ContainerInspectOptions{})
	})
	if err != nil {
		return types.ContainerEditConfig{}, fmt.Errorf("failed to inspect container: %w", err)
	}

	currentContainerID, currentContainerErr := cgroup.CurrentContainerID()
	return types.NewContainerEditConfigFromInspect(
		&containerJSON.Container,
		docker.ComposeProjectLabel(kit.FromPtr(containerJSON.Container.Config).Labels) != "",
		labels.ShouldDisableArcaneServerRedeploy(labels.RedeployCheck{
			CurrentErr:         currentContainerErr,
			Labels:             kit.FromPtr(containerJSON.Container.Config).Labels,
			ContainerID:        containerJSON.Container.ID,
			CurrentContainerID: currentContainerID,
		}),
	), nil
}

func (s *ContainerService) EditContainer(ctx context.Context, containerID string, req types.ContainerEdit, user types.Actor) (string, error) {
	unlock, err := s.lockContainer(ctx, "edit container", containerID)
	if err != nil {
		return "", err
	}
	defer unlock()

	containerJSON, err := s.inspectForRecreate(ctx, containerID)
	if err != nil {
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeContainerError,
			ResourceType:  "container",
			ResourceID:    containerID,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata: database.JSON{
				"action": "edit",
				"step":   "inspect",
			},
		}, err)
		return "", fmt.Errorf("failed to inspect container: %w", err)
	}

	containerInfo := containerJSON.Container
	if containerInfo.Config == nil {
		return "", errors.New("container config is nil")
	}

	containerName := strings.TrimPrefix(containerInfo.Name, "/")

	if localProject := docker.ComposeProjectLabel(containerInfo.Config.Labels); localProject != "" {
		return "", fmt.Errorf("compose project %s: %w", localProject, common.ErrContainerComposeManaged)
	}
	if guardErr := s.podmanService.GuardQuadletManaged(ctx, containerInfo.Config.Labels); guardErr != nil {
		return "", guardErr
	}

	currentContainerID, currentContainerErr := cgroup.CurrentContainerID()
	if labels.ShouldDisableArcaneServerRedeploy(labels.RedeployCheck{
		CurrentErr:         currentContainerErr,
		Labels:             containerInfo.Config.Labels,
		ContainerID:        containerInfo.ID,
		CurrentContainerID: currentContainerID,
	}) {
		err = errors.New("arcane cannot edit itself; use the system upgrade flow (Settings -> Updates) instead")
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeContainerError,
			ResourceType:  "container",
			ResourceID:    containerID,
			ResourceName:  containerName,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata: database.JSON{
				"action": "edit",
				"step":   "self_edit_blocked",
			},
		}, err)
		return "", err
	}

	newName := cmp.Or(strings.TrimPrefix(strings.TrimSpace(kit.FromPtr(req.Name)), "/"), containerName)
	if common.HasDotSegment(newName) {
		return "", common.Classify(common.ErrBadRequest, common.ErrDotSegmentReference)
	}
	if newName != containerName {
		if _, inspectErr := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerInspectResult, error) {
			return compat.ContainerInspectWithCompatibility(ctx, dockerClient, newName, mobyClient.ContainerInspectOptions{})
		}); inspectErr == nil {
			return "", fmt.Errorf("container name %s: %w", newName, common.ErrContainerNameTaken)
		}
	}

	apiVersion, _ := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (string, error) {
		return compat.DetectDockerAPIVersion(ctx, dockerClient), nil
	})

	newHostConfig := kit.FromPtr(containerInfo.HostConfig)
	newConfig, err := applyEditToContainerConfig(*containerInfo.Config, newHostConfig.PortBindings, req)
	if err != nil {
		return "", common.Classify(common.ErrValidation, err)
	}
	if applyEditToHostConfigErr := applyEditToHostConfig(&newHostConfig, req); applyEditToHostConfigErr != nil {
		return "", common.Classify(common.ErrValidation, applyEditToHostConfigErr)
	}
	networkingConfig, err := buildEditNetworkingConfig(containerInfo, req.NetworkingConfig, apiVersion)
	if err != nil {
		return "", common.Classify(common.ErrValidation, err)
	}

	// Unlike redeploy, edit only pulls when the effective image is missing
	// locally so an unrelated config change never surprise-upgrades the image.
	if newConfig.Image != "" {
		exists, _, inspectErr := s.imageService.InspectLocalImage(ctx, newConfig.Image)
		if inspectErr != nil {
			return "", inspectErr
		}
		if !exists {
			if pullRedeployImageErr := s.pullRedeployImage(ctx, newConfig.Image, containerID, containerName, "edit", req.Credentials, user); pullRedeployImageErr != nil {
				return "", pullRedeployImageErr
			}
		}
	}

	return s.recreateContainer(ctx, containerInfo, "edit", newName, &newConfig, &newHostConfig, networkingConfig, apiVersion, eventInternal.EventTypeContainerUpdate, user)
}

func (s *ContainerService) GetContainerByReference(ctx context.Context, ref string) (*mobyContainer.InspectResponse, error) {
	if common.HasDotSegment(ref) {
		return nil, fmt.Errorf("container not found: %w", common.ErrDotSegmentReference)
	}
	containerInspect, err := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerInspectResult, error) {
		return compat.ContainerInspectWithCompatibility(ctx, dockerClient, ref, mobyClient.ContainerInspectOptions{})
	})
	if err != nil {
		return nil, fmt.Errorf("container not found: %w", err)
	}

	return new(containerInspect.Container), nil
}

// GetSwarmTaskHostnames requires access to the entire batch, but permits partial results for unrestricted callers.
func (s *ContainerService) GetSwarmTaskHostnames(ctx context.Context, envID string, ids []string) (map[string]string, error) {
	batchCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	allowedCompose, unrestricted, permErr := middleware.AllowedComposeProjects(batchCtx, s.db, s.dockerService.ListContainers, envID, authz.PermContainersRead)
	if permErr != nil {
		return nil, permErr
	}
	ps, _ := middleware.PermissionsFromContext(ctx)
	hostnames := make(map[string]string, len(ids))
	seen := make(map[string]struct{}, len(ids))
	var mu sync.Mutex
	group, groupCtx := errgroup.WithContext(batchCtx)
	group.SetLimit(8)
	engineHostname := sync.OnceValue(func() string {
		info, err := s.dockerService.Call(groupCtx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.SystemInfoResult, error) {
			return dockerClient.Info(ctx, mobyClient.InfoOptions{})
		})
		if err != nil {
			return ""
		}
		return strings.TrimSpace(info.Info.Name)
	})
	for _, id := range ids {
		if groupCtx.Err() != nil {
			break
		}
		if _, duplicate := seen[id]; duplicate {
			continue
		}
		seen[id] = struct{}{}
		group.Go(func() error {
			if err := groupCtx.Err(); err != nil {
				return err
			}
			inspected, err := s.GetContainerByReference(groupCtx, id)
			if !unrestricted && (err != nil || !inspectedContainerPermitted(ps, envID, authz.PermContainersRead, inspected, allowedCompose)) {
				return huma.Error403Forbidden("permission denied: " + authz.PermContainersRead)
			}
			if err != nil {
				return groupCtx.Err()
			}
			config := kit.FromPtr(inspected.Config)
			hostname := strings.TrimSpace(config.Hostname)
			if !labels.IsSwarmTask(config.Labels) || (len(hostname) == 12 && strings.HasPrefix(inspected.ID, hostname)) {
				hostname = ""
			}
			if hostname != "" && kit.FromPtr(inspected.HostConfig).NetworkMode.IsHost() && hostname == engineHostname() {
				if common.HasDotSegment(config.Labels["com.docker.swarm.task.id"]) {
					return groupCtx.Err()
				}
				task, taskErr := s.dockerService.Call(groupCtx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.TaskInspectResult, error) {
					return dockerClient.TaskInspect(ctx, config.Labels["com.docker.swarm.task.id"], mobyClient.TaskInspectOptions{})
				})
				if taskErr != nil {
					return groupCtx.Err()
				}
				if strings.TrimSpace(kit.FromPtr(task.Task.Spec.ContainerSpec).Hostname) == "" {
					hostname = ""
				}
			}
			mu.Lock()
			hostnames[id] = hostname
			mu.Unlock()
			return nil
		})
	}
	if err := cmp.Or(group.Wait(), batchCtx.Err()); err != nil {
		if !unrestricted {
			return nil, err
		}
		// Return completed lookups when the batch budget is exhausted.
		return hostnames, ctx.Err()
	}
	return hostnames, nil
}

func (s *ContainerService) GetContainerDetails(ctx context.Context, id string) (types.ContainerDetails, error) {
	containerInspect, err := s.GetContainerByReference(ctx, id)
	if err != nil {
		return types.ContainerDetails{}, err
	}

	details := types.NewContainerDetails(containerInspect)
	currentContainerID, currentContainerErr := cgroup.CurrentContainerID()
	updates, err := s.imageService.GetUpdateInfoByContainers(ctx, []mobyContainer.Summary{{
		ID:      details.ID,
		Image:   details.Image,
		ImageID: details.ImageID,
		Labels:  details.Labels,
	}})
	if err != nil {
		slog.WarnContext(ctx, "Failed to fetch container update info", "error", err)
	}
	imageInspect, err := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageInspectResult, error) {
		return dockerClient.ImageInspect(ctx, details.ImageID)
	})
	if err != nil {
		slog.WarnContext(ctx, "Failed to inspect container image", "imageId", details.ImageID, "error", err)
	}
	resolvedIcon := resolveContainerIcon(ctx, details.Labels, s.projectIconMetadata(ctx, []map[string]string{details.Labels}))
	autoUpdatePolicy := s.settingsService.AutoUpdatePolicy(ctx)

	return types.ContainerDetails{ //exhaustruct:enforce
		ID:              details.ID,
		Name:            details.Name,
		Image:           details.Image,
		ImageID:         details.ImageID,
		Created:         details.Created,
		State:           details.State,
		Config:          details.Config,
		HostConfig:      details.HostConfig,
		NetworkSettings: details.NetworkSettings,
		Ports:           details.Ports,
		Mounts:          details.Mounts,
		Labels:          details.Labels,
		ComposeInfo:     details.ComposeInfo,
		IconLightURL:    resolvedIcon.IconLightURL,
		IconDarkURL:     resolvedIcon.IconDarkURL,
		RedeployDisabled: labels.ShouldDisableArcaneServerRedeploy(labels.RedeployCheck{
			CurrentErr:         currentContainerErr,
			Labels:             details.Labels,
			ContainerID:        details.ID,
			CurrentContainerID: currentContainerID,
		}),
		AutoUpdateEnabled: !labels.IsUpdateDisabled(details.Labels) && autoUpdatePolicy.Allows(details.Labels, []string{details.Name}),
		AutoUpdateInclude: autoUpdatePolicy.Include,
		SecretEnvKeys:     projects.RuntimeGlobalEnvKeys(details.Config.Env),
		UpdateInfo:        updates[details.ID],
		Hardened:          dhi.Info(kit.FromPtr(imageInspect.Config).Labels, time.Now()),
		ActivityID:        details.ActivityID,
	}, nil
}

func (s *ContainerService) GetContainerProcesses(ctx context.Context, containerID string) (types.ContainerProcesses, error) {
	// Windows containers reject any arguments to top.
	info, inspectErr := s.GetContainerByReference(ctx, containerID)
	if inspectErr != nil {
		return types.ContainerProcesses{}, common.ClassifyDockerError(inspectErr)
	}
	psArgsAttempts := kit.Ternary(strings.EqualFold(info.Platform, "windows"), [][]string{nil}, containerProcessesPsArgs)
	result, err := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerTopResult, error) {
		var result mobyClient.ContainerTopResult
		var err error
		for _, args := range psArgsAttempts {
			result, err = dockerClient.ContainerTop(ctx, containerID, mobyClient.ContainerTopOptions{Arguments: args})
			if err == nil || errdefs.IsNotFound(err) || errdefs.IsConflict(err) || ctx.Err() != nil {
				break
			}
		}
		return result, err
	})
	if err != nil {
		// Podman's Docker-compatible top fails with HTTP 500 when the image has no ps.
		if errdefs.IsInternal(err) && ctx.Err() == nil {
			podmanProcesses, podmanErr := s.podmanService.ContainerTop(ctx, containerID)
			if podmanErr == nil {
				return podmanProcesses, nil
			}
			if !errors.Is(podmanErr, common.ErrPodmanNotDetected) {
				slog.DebugContext(ctx, "Podman container top fallback failed", "containerId", containerID, "error", podmanErr)
			}
		}
		return types.ContainerProcesses{}, common.ClassifyDockerError(fmt.Errorf("failed to list container processes: %w", err))
	}
	return types.ContainerProcesses{
		Titles:    result.Titles,
		Processes: result.Processes,
	}, nil
}

func (s *ContainerService) GetContainerNameByReference(ctx context.Context, ref string) (string, error) {
	info, err := s.GetContainerByReference(ctx, ref)
	if err != nil {
		return "", err
	}
	return strings.TrimPrefix(info.Name, "/"), nil
}

// SetAutoUpdate turns automatic updates on or off for a container by editing the auto-update
// container list. Containers whose updater label decides are rejected.
func (s *ContainerService) SetAutoUpdate(ctx context.Context, opts SetAutoUpdateOptions) error {
	info, err := s.GetContainerByReference(ctx, opts.Reference)
	if err != nil {
		return err
	}
	containerLabels := kit.FromPtr(info.Config).Labels
	policy := s.settingsService.AutoUpdatePolicy(ctx)
	if labels.IsUpdateDisabled(containerLabels) || (policy.Include && containerlabel.IsEnabled(containerLabels, labels.LabelUpdater)) {
		return common.ErrContainerAutoUpdateLabelControlled
	}
	return s.settingsService.SetContainerListed(ctx, settingsInternal.ContainerListChange{
		ListKey:       "autoUpdateExcludedContainers",
		ModeKey:       "autoUpdateMode",
		ContainerName: strings.TrimPrefix(info.Name, "/"),
		Enabled:       opts.Enabled,
	})
}

func (s *ContainerService) DeleteContainer(ctx context.Context, containerID string, opts DeleteContainerOptions, user types.Actor) error {
	unlock, err := s.lockContainer(ctx, "delete container", containerID)
	if err != nil {
		return err
	}
	defer unlock()

	containerJSON, inspectErr := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerInspectResult, error) {
		return compat.ContainerInspectWithCompatibility(ctx, dockerClient, containerID, mobyClient.ContainerInspectOptions{})
	})
	if inspectErr != nil {
		return fmt.Errorf("failed to inspect container before removal: %w", inspectErr)
	}
	if guardErr := s.podmanService.GuardQuadletManaged(ctx, kit.FromPtr(containerJSON.Container.Config).Labels); guardErr != nil {
		return guardErr
	}

	defer s.eventService.BeginDockerResourceSuppressionWindow("container", containerID, "")()
	_, err = s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerRemoveResult, error) {
		return dockerClient.ContainerRemove(ctx, containerID, mobyClient.ContainerRemoveOptions{
			Force:         opts.Force,
			RemoveVolumes: opts.RemoveVolumes,
			RemoveLinks:   false,
		})
	})
	if err != nil {
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeContainerError,
			ResourceType:  "container",
			ResourceID:    containerID,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata: database.JSON{
				"action":        "delete",
				"force":         opts.Force,
				"removeVolumes": opts.RemoveVolumes,
			},
		}, err)
		return fmt.Errorf("failed to delete container: %w", err)
	}

	if opts.RemoveVolumes {
		for _, mount := range containerJSON.Container.Mounts {
			if mount.Type != mobyMount.TypeVolume || mount.Name == "" {
				continue
			}
			if removeErr := opts.DeleteVolume(ctx, mount.Name, false, user); removeErr != nil {
				slog.DebugContext(ctx, "Keeping volume after container deletion", "containerId", containerID, "volume", mount.Name, "error", removeErr)
			}
		}
	}

	if logErr := s.eventService.LogResourceEvent(ctx, eventInternal.ResourceEvent{
		Type:          eventInternal.EventTypeContainerDelete,
		ResourceType:  "container",
		ResourceID:    containerID,
		ResourceName:  strings.TrimPrefix(containerJSON.Container.Name, "/"),
		UserID:        user.ID,
		Username:      user.Username,
		EnvironmentID: "0",
		Metadata: database.JSON{
			"action":      "delete",
			"containerId": containerID,
		},
	}); logErr != nil {
		slog.WarnContext(ctx, "could not log container action", "action", "delete", "error", logErr)
	}

	return nil
}

func validateContainerHostname(hostname string) error {
	if hostname == "" {
		return nil
	}
	invalidErr := common.Classify(common.ErrValidation, &types.FieldError{Field: "hostname", Err: errors.New("hostname must be a valid RFC 1123 hostname")})
	if len(hostname) > 253 {
		return invalidErr
	}
	parts := strings.Split(hostname, ".")
	allNumeric := len(parts) == 4
	for _, label := range parts {
		if !hostnameLabelPattern.MatchString(label) {
			return invalidErr
		}
		allNumeric = allNumeric && strings.Trim(label, "0123456789") == ""
	}
	if allNumeric {
		return invalidErr
	}
	return nil
}

func (s *ContainerService) CreateContainer(
	ctx context.Context,
	config *mobyContainer.Config,
	hostConfig *mobyContainer.HostConfig,
	networkingConfig *mobyNetwork.NetworkingConfig,
	containerName string,
	user types.Actor,
	credentials []types.ContainerRegistryCredential,
) (
	*mobyContainer.InspectResponse,
	error,
) {
	if strings.TrimSpace(containerName) == "" {
		return nil, common.Classify(common.ErrBadRequest, errors.New("container name is required"))
	}
	if strings.TrimSpace(config.Image) == "" {
		return nil, common.Classify(common.ErrBadRequest, errors.New("container image is required"))
	}
	if err := validateContainerHostname(config.Hostname); err != nil {
		return nil, err
	}
	exists, _, inspectErr := s.imageService.InspectLocalImage(ctx, config.Image)
	if inspectErr != nil {
		return nil, inspectErr
	}
	if !exists {
		if pullErr := s.pullRedeployImage(ctx, config.Image, "", containerName, "create", credentials, user); pullErr != nil {
			return nil, pullErr
		}
	}

	defer s.eventService.BeginDockerResourceSuppressionWindow("container", "", containerName)()
	resp, err := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerCreateResult, error) {
		return compat.ContainerCreateWithCompatibility(ctx, dockerClient, compat.CreateRequest{Options: mobyClient.ContainerCreateOptions{
			Config:           config,
			HostConfig:       hostConfig,
			NetworkingConfig: networkingConfig,
			Name:             containerName,
		}})
	})
	if err != nil {
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeContainerError,
			ResourceType:  "container",
			ResourceName:  containerName,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata: database.JSON{
				"action": "create",
				"image":  config.Image,
				"step":   "create",
			},
		}, err)
		return nil, fmt.Errorf("failed to create container: %w", err)
	}

	defer s.eventService.BeginDockerResourceSuppressionWindow("container", resp.ID, containerName)()
	if logErr := s.eventService.LogResourceEvent(ctx, eventInternal.ResourceEvent{
		Type:          eventInternal.EventTypeContainerCreate,
		ResourceType:  "container",
		ResourceID:    resp.ID,
		ResourceName:  containerName,
		UserID:        user.ID,
		Username:      user.Username,
		EnvironmentID: "0",
		Metadata: database.JSON{
			"action":      "create",
			"containerId": resp.ID,
		},
	}); logErr != nil {
		slog.WarnContext(ctx, "could not log container stop action", "error", logErr)
	}

	if _, containerStartErr := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerStartResult, error) {
		return dockerClient.ContainerStart(ctx, resp.ID, mobyClient.ContainerStartOptions{})
	}); containerStartErr != nil {
		_, _ = s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerRemoveResult, error) {
			return dockerClient.ContainerRemove(ctx, resp.ID, mobyClient.ContainerRemoveOptions{Force: true})
		})
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeContainerError,
			ResourceType:  "container",
			ResourceID:    resp.ID,
			ResourceName:  containerName,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata: database.JSON{
				"action": "create",
				"image":  config.Image,
				"step":   "start",
			},
		}, containerStartErr)
		return nil, fmt.Errorf("failed to start container: %w", containerStartErr)
	}

	containerJSON, err := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerInspectResult, error) {
		return compat.ContainerInspectWithCompatibility(ctx, dockerClient, resp.ID, mobyClient.ContainerInspectOptions{})
	})
	if err != nil {
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeContainerError,
			ResourceType:  "container",
			ResourceID:    resp.ID,
			ResourceName:  containerName,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata: database.JSON{
				"action": "create",
				"image":  config.Image,
				"step":   "inspect",
			},
		}, err)
		return nil, fmt.Errorf("failed to inspect created container: %w", err)
	}

	return new(containerJSON.Container), nil
}

func (s *ContainerService) StreamStats(ctx context.Context, containerID string, statsChan chan<- any) error {
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	unsubscribe := s.settingsService.SubscribeSettingsChanges([]string{types.FeatureContainerStatsSettingKey}, func([]types.SettingUpdate) {
		cancel()
	})
	defer unsubscribe()
	return s.stats.Stream(streamCtx, containerID, statsChan)
}

func (s *ContainerService) SampleResources(ctx context.Context, ids []string, opts ResourceSampleOptions) (map[string]*types.ContainerResourceSample, error) {
	requested := make(map[string]struct{}, min(len(ids), ResourceSampleLimit))
	for _, id := range ids[:min(len(ids), ResourceSampleLimit)] {
		if strings.TrimSpace(id) != "" {
			requested[id] = struct{}{}
		}
	}
	if len(requested) == 0 {
		return map[string]*types.ContainerResourceSample{}, nil
	}

	dockerContainers, err := s.dockerService.ListContainers(ctx, false)
	if err != nil {
		return nil, err
	}
	matched := make([]types.ContainerSummary, 0, len(requested))
	for _, dc := range dockerContainers {
		if _, wanted := requested[dc.ID]; wanted && dc.State == mobyContainer.StateRunning {
			matched = append(matched, types.ContainerSummary{ID: dc.ID, State: string(dc.State)})
		}
	}
	return s.stats.Collect(ctx, matched, opts.MaxAge, opts.WaitForBaseline)
}

func (s *ContainerService) CheckContainerAccess(ctx context.Context, envID, perm, containerID string) error {
	ps, _ := middleware.PermissionsFromContext(ctx)
	if ps.IsGlobalAdmin() {
		return nil
	}
	inspected, err := s.GetContainerByReference(ctx, containerID)
	if err != nil {
		if ps.Allows(perm, envID) {
			return handlerutil.APIError(common.ClassifyDockerError(err))
		}
		return huma.Error403Forbidden("permission denied: " + perm)
	}
	allowedCompose, _, err := middleware.AllowedComposeProjects(ctx, s.db, s.dockerService.ListContainers, envID, perm)
	if err != nil {
		return err
	}
	if kit.FromPtr(inspected.Config).Labels[providers.ContainerLabel] == "true" || !inspectedContainerPermitted(ps, envID, perm, inspected, allowedCompose) {
		return huma.Error403Forbidden("permission denied: " + perm)
	}
	return nil
}

func inspectedContainerPermitted(ps *authz.PermissionSet, envID, perm string, inspected *mobyContainer.InspectResponse, allowedCompose map[string]struct{}) bool {
	return middleware.ContainerPermitted(ps, middleware.ContainerAccessInput{ //exhaustruct:enforce
		EnvID:          envID,
		Permission:     perm,
		ContainerID:    inspected.ID,
		Names:          []string{inspected.Name},
		Labels:         kit.FromPtr(inspected.Config).Labels,
		AllowedCompose: allowedCompose,
	})
}

func (s *ContainerService) ListContainersPaginated(
	ctx context.Context,
	params pagination.QueryParams,
	includeAll bool,
	includeInternal bool,
	includeHidden bool,
	groupBy string,
) (ContainerListResult, error) {
	dockerContainers, err := s.dockerService.ListContainers(ctx, true)
	if err != nil {
		return ContainerListResult{}, err
	}
	if !includeAll {
		running := make([]mobyContainer.Summary, 0, len(dockerContainers))
		for _, dc := range dockerContainers {
			if dc.State == mobyContainer.StateRunning || dc.State == mobyContainer.StatePaused || dc.State == mobyContainer.StateRestarting {
				running = append(running, dc)
			}
		}
		dockerContainers = running
	}

	dockerContainers = FilterExcludedContainers(dockerContainers, includeInternal, includeHidden)
	if allowedCompose, _, permErr := middleware.AllowedComposeProjects(ctx, s.db, s.dockerService.ListContainers, types.LocalDockerEnvironmentID, authz.PermContainersList); permErr != nil {
		return ContainerListResult{}, permErr
	} else if ps, ok := middleware.PermissionsFromContext(ctx); ok && !ps.IsGlobalAdmin() {
		dockerContainers = slices.DeleteFunc(slices.Clone(dockerContainers), func(dc mobyContainer.Summary) bool {
			return dc.Labels[providers.ContainerLabel] == "true" || !middleware.ContainerPermitted(ps, middleware.ContainerAccessInput{
				EnvID:          types.LocalDockerEnvironmentID,
				Permission:     authz.PermContainersList,
				ContainerID:    dc.ID,
				Names:          dc.Names,
				Labels:         dc.Labels,
				AllowedCompose: allowedCompose,
			})
		})
	}
	ctx = buildInternal.WithSourceBuildCache(ctx)
	// Only the updates filter needs update info for every row; otherwise only the returned page loads it.
	filterByUpdates := strings.TrimSpace(params.Filters["updates"]) != ""
	var updateInfoMap map[string]*types.ImageUpdateInfo
	if filterByUpdates {
		updateInfoMap = s.updateInfo(ctx, dockerContainers)
	}
	currentContainerID, currentContainerErr := cgroup.CurrentContainerID()
	items := s.BuildSummaries(ctx, dockerContainers, updateInfoMap, currentContainerID, currentContainerErr)

	config := s.buildContainerPaginationConfig()
	counts := s.CalculateStatusCounts(items)

	if groupBy == containerGroupByProject {
		result := config.SearchOrderAndPaginate(items, pagination.QueryParams{
			SearchQuery: params.SearchQuery,
			SortParams:  params.SortParams,
			Params:      pagination.Params{Limit: -1, SkipCount: params.SkipCount},
			Filters:     params.Filters,
		})
		groups, paginationResp := paginateContainerProjectGroups(result, params)

		// Enrich before flattening: groups hold value copies,
		// so the flattened items only carry what was applied to the groups first.
		metadataByProject, pageUpdates := s.pageEnrichment(ctx, flattenContainerProjectGroups(groups), !filterByUpdates)
		for gi := range groups {
			applyPageEnrichment(ctx, groups[gi].Items, metadataByProject, pageUpdates)
		}

		return ContainerListResult{
			Items:      flattenContainerProjectGroups(groups),
			Groups:     groups,
			Pagination: paginationResp,
			Counts:     counts,
		}, nil
	}

	// Resource sorting is limited to the ungrouped list: project-grouped mode keeps the existing group pagination.
	if types.IsContainerResourceSort(params.Sort) {
		filtered := make([]types.ContainerSummary, 0, len(items))
		for _, item := range items {
			if config.MatchesSearchAndFilters(item, params) {
				filtered = append(filtered, item)
			}
		}

		// Only CPU and network rates need a previous sample; waiting for one costs two Docker collection cycles per container.
		samples, collectErr := s.stats.Collect(ctx, filtered, stats.ContainerResourceSampleTTL, params.Sort != types.ContainerSortMemoryUsage)
		if collectErr != nil {
			return ContainerListResult{}, collectErr
		}
		sampled := make([]types.ContainerSummary, 0, len(filtered))
		for _, item := range filtered {
			sampled = append(sampled, types.ContainerSummary{ //exhaustruct:enforce
				EnvironmentTag:    item.EnvironmentTag,
				ID:                item.ID,
				Names:             item.Names,
				Image:             item.Image,
				ImageID:           item.ImageID,
				Command:           item.Command,
				Created:           item.Created,
				Ports:             item.Ports,
				Labels:            item.Labels,
				State:             item.State,
				Status:            item.Status,
				HostConfig:        item.HostConfig,
				NetworkSettings:   item.NetworkSettings,
				Mounts:            item.Mounts,
				IconLightURL:      item.IconLightURL,
				IconDarkURL:       item.IconDarkURL,
				UpdateStrategy:    item.UpdateStrategy,
				UpdateInfo:        item.UpdateInfo,
				RedeployDisabled:  item.RedeployDisabled,
				AutoUpdateEnabled: item.AutoUpdateEnabled,
				AutoUpdateInclude: item.AutoUpdateInclude,
				Hidden:            item.Hidden,
				ResourceSample:    samples[item.ID],
			})
		}

		page := config.OrderAndPaginate(sampled, params)
		metadataByProject, pageUpdates := s.pageEnrichment(ctx, page, !filterByUpdates)
		applyPageEnrichment(ctx, page, metadataByProject, pageUpdates)

		return ContainerListResult{
			Items:      page,
			Pagination: pagination.BuildResponse(int64(len(sampled)), int64(len(items)), params),
			Counts:     counts,
		}, nil
	}

	result := config.SearchOrderAndPaginate(items, params)
	metadataByProject, pageUpdates := s.pageEnrichment(ctx, result.Items, !filterByUpdates)
	applyPageEnrichment(ctx, result.Items, metadataByProject, pageUpdates)

	return ContainerListResult{
		Items:      result.Items,
		Pagination: pagination.BuildResponse(result.TotalCount, result.TotalAvailable, params),
		Counts:     counts,
	}, nil
}

func (s *ContainerService) GetContainerStatusCounts(ctx context.Context, opts StatusCountOptions) (types.ContainerStatusCounts, error) {
	containers, _, _, _, err := s.dockerService.GetAllContainers(ctx)
	if err != nil {
		return types.ContainerStatusCounts{}, err
	}
	containers = FilterExcludedContainers(containers, opts.IncludeInternal, opts.IncludeHidden)
	running, unhealthy := 0, 0
	standalone := make([]mobyContainer.Summary, 0, len(containers))
	for _, c := range containers {
		if c.State == "running" {
			running++
		}
		if strings.Contains(c.Status, "(unhealthy)") {
			unhealthy++
		}
		if docker.ComposeProjectLabel(c.Labels) == "" {
			standalone = append(standalone, c)
		}
	}
	updates, updatesErr := s.CountPendingUpdates(ctx, standalone)
	if updatesErr != nil {
		slog.WarnContext(ctx, "Failed to count pending container updates", "error", updatesErr)
	}
	return types.ContainerStatusCounts{
		RunningContainers:   running,
		StoppedContainers:   len(containers) - running,
		TotalContainers:     len(containers),
		UnhealthyContainers: unhealthy,
		UpdatesAvailable:    updates,
	}, nil
}

func (s *ContainerService) CountPendingUpdates(ctx context.Context, containers []mobyContainer.Summary) (int, error) {
	if len(containers) == 0 {
		return 0, nil
	}
	updates, err := s.imageService.GetUpdateInfoByContainers(ctx, containers)
	if err != nil {
		return 0, fmt.Errorf("failed to resolve pending container updates: %w", err)
	}
	count := 0
	for _, info := range updates {
		if info != nil && info.HasUpdate {
			count++
		}
	}
	return count, nil
}

func (s *ContainerService) AggregateContainerCounts(ctx context.Context) (types.ApiResponse[types.ContainerStatusCounts], error) {
	return httpx.CollectEnvironmentData(ctx, nil, func(environments []types.EnvironmentData[types.ContainerStatusCounts]) types.ContainerStatusCounts {
		var counts types.ContainerStatusCounts
		for _, environment := range environments {
			counts = types.ContainerStatusCounts{
				RunningContainers:   counts.RunningContainers + environment.Data.RunningContainers,
				StoppedContainers:   counts.StoppedContainers + environment.Data.StoppedContainers,
				TotalContainers:     counts.TotalContainers + environment.Data.TotalContainers,
				UnhealthyContainers: counts.UnhealthyContainers + environment.Data.UnhealthyContainers,
				UpdatesAvailable:    counts.UpdatesAvailable + environment.Data.UpdatesAvailable,
			}
		}
		return counts
	})
}

func (s *ContainerService) AggregateContainers(ctx context.Context, params pagination.QueryParams, groupBy string) (ContainerPaginatedResponse, error) {
	environmentLimit := -1
	start := max(params.Start, 0)
	if groupBy != containerGroupByProject && params.Limit > 0 && params.Sort != "environment" && start <= math.MaxInt32-params.Limit {
		environmentLimit = start + params.Limit
	}
	collection, err := httpx.CollectEnvironments[ContainerPaginatedResponse](ctx, url.Values{"start": {"0"}, "limit": {strconv.Itoa(environmentLimit)}, "groupBy": nil})
	if err != nil {
		return ContainerPaginatedResponse{}, err
	}

	pages := make([]pagination.EnvironmentPage[types.ContainerSummary], 0, len(collection.Results))
	running, stopped, total, unhealthy := 0, 0, 0, 0
	resourceSortSupported := true
	for _, result := range collection.Results {
		pages = append(pages, pagination.EnvironmentPage[types.ContainerSummary]{
			Environment:    result.Environment,
			Items:          result.Value.Data,
			Total:          result.Value.Pagination.TotalItems,
			TotalAvailable: cmp.Or(result.Value.Pagination.GrandTotalItems, result.Value.Pagination.TotalItems),
		})
		running += result.Value.Counts.RunningContainers
		stopped += result.Value.Counts.StoppedContainers
		total += result.Value.Counts.TotalContainers
		unhealthy += result.Value.Counts.UnhealthyContainers
		resourceSortSupported = resourceSortSupported && result.Value.ResourceSortSupported
	}

	if groupBy != containerGroupByProject {
		data, resp := pagination.MergeEnvironmentPages(s.buildContainerPaginationConfig(), pages, params)
		return ContainerPaginatedResponse{
			Success: true,
			Data:    data,
			Counts: types.ContainerStatusCounts{
				RunningContainers:   running,
				StoppedContainers:   stopped,
				TotalContainers:     total,
				UnhealthyContainers: unhealthy,
			},
			Pagination:            handlerutil.PaginationResponse(resp),
			ResourceSortSupported: resourceSortSupported,
			FailedEnvironments:    collection.Failures,
		}, nil
	}

	data, resp := pagination.MergeEnvironmentPages(s.buildContainerPaginationConfig(), pages, pagination.QueryParams{
		SearchQuery: params.SearchQuery,
		SortParams:  params.SortParams,
		Params:      pagination.Params{Limit: -1, SkipCount: params.SkipCount},
		Filters:     params.Filters,
	})
	groups, groupedResp := paginateContainerProjectGroups(pagination.FilterResult[types.ContainerSummary]{
		Items:          data,
		TotalCount:     resp.TotalItems,
		TotalAvailable: resp.GrandTotalItems,
	}, params)
	return ContainerPaginatedResponse{
		Success: true,
		Data:    flattenContainerProjectGroups(groups),
		Groups:  groups,
		Counts: types.ContainerStatusCounts{
			RunningContainers:   running,
			StoppedContainers:   stopped,
			TotalContainers:     total,
			UnhealthyContainers: unhealthy,
		},
		Pagination:            handlerutil.PaginationResponse(groupedResp),
		ResourceSortSupported: resourceSortSupported,
		FailedEnvironments:    collection.Failures,
	}, nil
}

func paginateContainerProjectGroups(
	result pagination.FilterResult[types.ContainerSummary],
	params pagination.QueryParams,
) ([]types.ContainerSummaryGroup, pagination.Response) {
	groups := groupContainersByProject(result.Items)
	totalCount := len(result.Items)

	if params.Limit <= 0 {
		return groups, pagination.BuildResponse(int64(totalCount), result.TotalAvailable, params)
	}

	requestedPage := max((params.Start/params.Limit)+1, 1)

	totalPages := 0
	pageStart, currentCount := 0, 0
	selStart, selEnd := 0, 0
	lastStart, lastEnd := 0, 0

	closePage := func(end int) {
		totalPages++
		if totalPages == requestedPage {
			selStart, selEnd = pageStart, end
		}
		lastStart, lastEnd = pageStart, end
		pageStart, currentCount = end, 0
	}

	for i := range groups {
		currentCount += len(groups[i].Items)
		if currentCount >= params.Limit {
			closePage(i + 1)
		}
	}
	if pageStart < len(groups) || totalPages == 0 {
		closePage(len(groups))
	}

	if requestedPage > totalPages {
		requestedPage = totalPages
		selStart, selEnd = lastStart, lastEnd
	}

	return groups[selStart:selEnd], pagination.Response{
		TotalPages:      int64(totalPages),
		TotalItems:      int64(totalCount),
		CurrentPage:     requestedPage,
		ItemsPerPage:    params.Limit,
		GrandTotalItems: result.TotalAvailable,
	}
}

func groupContainersByProject(items []types.ContainerSummary) []types.ContainerSummaryGroup {
	groupNames := make([]string, 0)
	itemsByGroup := make(map[string][]types.ContainerSummary)
	for _, item := range items {
		groupName := cmp.Or(docker.ComposeProjectLabel(item.Labels), containerNoProjectGroup)
		if _, exists := itemsByGroup[groupName]; !exists {
			groupNames = append(groupNames, groupName)
		}
		itemsByGroup[groupName] = append(itemsByGroup[groupName], item)
	}

	groups := make([]types.ContainerSummaryGroup, 0, len(groupNames))
	for _, groupName := range groupNames {
		groups = append(groups, types.ContainerSummaryGroup{GroupName: groupName, Items: itemsByGroup[groupName]})
	}
	return groups
}

func flattenContainerProjectGroups(groups []types.ContainerSummaryGroup) []types.ContainerSummary {
	flattened := make([]types.ContainerSummary, 0)
	for _, group := range groups {
		flattened = append(flattened, group.Items...)
	}

	return flattened
}

func FilterExcludedContainers(containers []mobyContainer.Summary, includeInternal, includeHidden bool) []mobyContainer.Summary {
	if includeInternal && includeHidden {
		return containers
	}

	filtered := make([]mobyContainer.Summary, 0, len(containers))
	for _, dc := range containers {
		internal, _ := kit.ParseBool(dc.Labels[selfcontainer.InternalResourceLabel])
		hidden, _ := kit.ParseBool(dc.Labels[selfcontainer.HiddenResourceLabel])
		if (!includeInternal && internal) || (!includeHidden && hidden) {
			continue
		}
		filtered = append(filtered, dc)
	}
	return filtered
}

func (s *ContainerService) BuildSummaries(
	ctx context.Context,
	containers []mobyContainer.Summary,
	updateInfoMap map[string]*types.ImageUpdateInfo,
	currentContainerID string,
	currentContainerErr error,
) []types.ContainerSummary {
	items := make([]types.ContainerSummary, 0, len(containers))
	autoUpdatePolicy := s.settingsService.AutoUpdatePolicy(ctx)
	for _, dc := range containers {
		summary := types.NewContainerSummary(dc)
		policy := s.buildService.TagPolicy(ctx, dc.Image, dc.Labels)
		resolved, policyErr := tagpolicy.Resolve(dc.Image, policy)
		hidden, _ := kit.ParseBool(dc.Labels[selfcontainer.HiddenResourceLabel])
		items = append(items, types.ContainerSummary{ //exhaustruct:enforce
			EnvironmentTag:  summary.EnvironmentTag,
			ID:              summary.ID,
			Names:           summary.Names,
			Image:           summary.Image,
			ImageID:         summary.ImageID,
			Command:         summary.Command,
			Created:         summary.Created,
			Ports:           summary.Ports,
			Labels:          summary.Labels,
			State:           summary.State,
			Status:          summary.Status,
			HostConfig:      summary.HostConfig,
			NetworkSettings: summary.NetworkSettings,
			Mounts:          summary.Mounts,
			IconLightURL:    summary.IconLightURL,
			IconDarkURL:     summary.IconDarkURL,
			UpdateStrategy:  kit.Ternary(policyErr != nil, cmp.Or(policy.Strategy, "auto"), resolved.Strategy),
			UpdateInfo:      updateInfoMap[dc.ID],
			RedeployDisabled: labels.ShouldDisableArcaneServerRedeploy(labels.RedeployCheck{
				CurrentErr:         currentContainerErr,
				Labels:             summary.Labels,
				ContainerID:        summary.ID,
				CurrentContainerID: currentContainerID,
			}),
			AutoUpdateEnabled: !labels.IsUpdateDisabled(dc.Labels) && autoUpdatePolicy.Allows(dc.Labels, dc.Names),
			AutoUpdateInclude: autoUpdatePolicy.Include,
			Hidden:            hidden,
			ResourceSample:    summary.ResourceSample,
		})
	}
	return items
}

// updateInfo degrades lookup failures to missing status rather than a failed list.
func (s *ContainerService) updateInfo(ctx context.Context, containers []mobyContainer.Summary) map[string]*types.ImageUpdateInfo {
	updates, err := s.imageService.GetUpdateInfoByContainers(ctx, containers)
	if err != nil {
		slog.WarnContext(ctx, "Failed to fetch container update info", "error", err)
		return map[string]*types.ImageUpdateInfo{}
	}
	return updates
}

// pageEnrichment loads icon metadata, and update info when loadUpdateInfo is set, for one page of rows.
func (s *ContainerService) pageEnrichment(ctx context.Context, page []types.ContainerSummary, loadUpdateInfo bool) (map[string]projects.ArcaneComposeMetadata, map[string]*types.ImageUpdateInfo) {
	labelSets := make([]map[string]string, 0, len(page))
	containers := make([]mobyContainer.Summary, 0, len(page))
	for _, item := range page {
		labelSets = append(labelSets, item.Labels)
		containers = append(containers, mobyContainer.Summary{ID: item.ID, Image: item.Image, ImageID: item.ImageID, Labels: item.Labels})
	}
	if !loadUpdateInfo {
		return s.projectIconMetadata(ctx, labelSets), nil
	}
	return s.projectIconMetadata(ctx, labelSets), s.updateInfo(ctx, containers)
}

// applyPageEnrichment sets icons on rows in place, and update info when updates is non-nil.
func applyPageEnrichment(ctx context.Context, page []types.ContainerSummary, metadataByProject map[string]projects.ArcaneComposeMetadata, updates map[string]*types.ImageUpdateInfo) {
	for i := range page {
		resolvedIcon := resolveContainerIcon(ctx, page[i].Labels, metadataByProject)
		page[i].IconLightURL = resolvedIcon.IconLightURL // keep: enriches caller-owned rows in place
		page[i].IconDarkURL = resolvedIcon.IconDarkURL   // keep: enriches caller-owned rows in place
		if updates != nil {
			page[i].UpdateInfo = updates[page[i].ID] // keep: enriches caller-owned rows in place
		}
	}
}

// projectIconMetadata loads compose metadata for every project whose rows have no explicit icon.
func (s *ContainerService) projectIconMetadata(ctx context.Context, labelSets []map[string]string) map[string]projects.ArcaneComposeMetadata {
	names := make([]string, 0, len(labelSets))
	for _, localLabels := range labelSets {
		if name := docker.ComposeProjectLabel(localLabels); name != "" && projects.FindArcaneIconSet(localLabels).IsEmpty() {
			names = append(names, name)
		}
	}
	return s.projectService.ComposeMetadataByName(ctx, kit.Unique(names))
}

func resolveContainerIcon(ctx context.Context, localLabels map[string]string, metadataByProject map[string]projects.ArcaneComposeMetadata) iconcatalog.ResolvedIconSet {
	explicitIcon := projects.FindArcaneIconSet(localLabels)
	projectName := docker.ComposeProjectLabel(localLabels)
	if !explicitIcon.IsEmpty() || projectName == "" {
		return iconcatalog.Resolve(projectInternal.IconCatalogForContext(ctx), explicitIcon)
	}

	meta := metadataByProject[projectName]
	return iconcatalog.Resolve(projectInternal.IconCatalogForContext(ctx), cmp.Or(
		explicitIcon,
		meta.ServiceIconSets[docker.ComposeServiceLabel(localLabels)],
		meta.ProjectIcon,
	))
}

func (s *ContainerService) buildContainerPaginationConfig() pagination.Config[types.ContainerSummary] {
	comparePorts := func(descending bool) pagination.SortOption[types.ContainerSummary] {
		return func(a, b types.ContainerSummary) int {
			hasPortsA, portA := lowestContainerPortSortValue(a.Ports)
			hasPortsB, portB := lowestContainerPortSortValue(b.Ports)

			switch {
			case !hasPortsA && !hasPortsB, portA == portB:
				return stats.CompareContainerNamesForSort(a, b)
			case !hasPortsA:
				return 1
			case !hasPortsB:
				return -1
			default:
				return kit.Ternary((portA < portB) != descending, -1, 1)
			}
		}
	}

	return pagination.Config[types.ContainerSummary]{
		SearchAccessors: []pagination.SearchAccessor[types.ContainerSummary]{
			func(c types.ContainerSummary) (string, error) {
				if len(c.Names) > 0 {
					return c.Names[0], nil
				}
				return "", nil
			},
			func(c types.ContainerSummary) (string, error) { return c.Image, nil },
			func(c types.ContainerSummary) (string, error) { return c.State, nil },
			func(c types.ContainerSummary) (string, error) { return c.Status, nil },
		},
		SortBindings: []pagination.SortBinding[types.ContainerSummary]{
			{
				Key: "name",
				Fn:  stats.CompareContainerNamesForSort,
			},
			{
				Key: "image",
				Fn: func(a, b types.ContainerSummary) int {
					return strings.Compare(a.Image, b.Image)
				},
			},
			{
				Key: "state",
				Fn: func(a, b types.ContainerSummary) int {
					return strings.Compare(a.State, b.State)
				},
			},
			{
				Key: "status",
				Fn: func(a, b types.ContainerSummary) int {
					return strings.Compare(a.Status, b.Status)
				},
			},
			{
				Key:    "ports",
				Fn:     comparePorts(false),
				DescFn: comparePorts(true),
			},
			{
				Key: "created",
				Fn: func(a, b types.ContainerSummary) int {
					return cmp.Compare(a.Created, b.Created)
				},
			},
			{
				Key:    types.ContainerSortCPUUsage,
				Fn:     stats.ContainerResourceSampleSort(types.ContainerSortCPUUsage, false),
				DescFn: stats.ContainerResourceSampleSort(types.ContainerSortCPUUsage, true),
			},
			{
				Key:    types.ContainerSortMemoryUsage,
				Fn:     stats.ContainerResourceSampleSort(types.ContainerSortMemoryUsage, false),
				DescFn: stats.ContainerResourceSampleSort(types.ContainerSortMemoryUsage, true),
			},
			{
				Key:    types.ContainerSortNetworkRate,
				Fn:     stats.ContainerResourceSampleSort(types.ContainerSortNetworkRate, false),
				DescFn: stats.ContainerResourceSampleSort(types.ContainerSortNetworkRate, true),
			},
		},
		FilterAccessors: []pagination.FilterAccessor[types.ContainerSummary]{
			{
				Key: "updates",
				Fn: func(c types.ContainerSummary, filterValue string) bool {
					switch filterValue {
					case "has_update":
						return kit.FromPtr(c.UpdateInfo).HasUpdate
					case "up_to_date":
						return c.UpdateInfo != nil && !c.UpdateInfo.HasUpdate && c.UpdateInfo.Error == ""
					case "error":
						return kit.FromPtr(c.UpdateInfo).Error != ""
					case "unknown":
						return c.UpdateInfo == nil
					default:
						return true
					}
				},
			},
			{
				Key: "status",
				Fn: func(c types.ContainerSummary, filterValue string) bool {
					switch filterValue {
					case "stopped":
						return c.State != "running"
					case "unhealthy":
						return strings.Contains(c.Status, "(unhealthy)")
					default:
						return c.State == filterValue
					}
				},
			},
			{
				Key: "standalone",
				Fn: func(c types.ContainerSummary, filterValue string) bool {
					value, valid := kit.ParseBool(filterValue)
					return !valid || (docker.ComposeProjectLabel(c.Labels) == "" && !labels.IsSwarmTask(c.Labels)) == value
				},
			},
			pagination.LabelFilter(func(c types.ContainerSummary) map[string]string {
				return c.Labels
			}),
		},
	}
}

func lowestContainerPortSortValue(ports []types.ContainerPort) (bool, int) {
	lowestPublished := 0
	lowestPrivate := 0
	for _, port := range ports {
		if port.PublicPort > 0 && (lowestPublished == 0 || port.PublicPort < lowestPublished) {
			lowestPublished = port.PublicPort
		}
		if port.PrivatePort > 0 && (lowestPrivate == 0 || port.PrivatePort < lowestPrivate) {
			lowestPrivate = port.PrivatePort
		}
	}

	lowest := cmp.Or(lowestPublished, lowestPrivate)
	return lowest > 0, lowest
}

func (s *ContainerService) CalculateStatusCounts(items []types.ContainerSummary) types.ContainerStatusCounts {
	running, unhealthy := 0, 0
	for _, c := range items {
		if c.State == "running" {
			running++
		}
		if strings.Contains(c.Status, "(unhealthy)") {
			unhealthy++
		}
	}
	return types.ContainerStatusCounts{
		RunningContainers:   running,
		StoppedContainers:   len(items) - running,
		TotalContainers:     len(items),
		UnhealthyContainers: unhealthy,
	}
}

func (s *ContainerService) StartExec(ctx context.Context, containerID string, opts ExecOptions) (*TerminalSession, error) {
	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to Docker: %w", err)
	}

	shell := strings.TrimSpace(opts.Shell)
	info, err := s.GetContainerByReference(ctx, containerID)
	if err != nil {
		return nil, err
	}
	cmd := func() []string {
		switch {
		case strings.EqualFold(info.Platform, "windows"):
			if shell == "" || shell == AutoShell || strings.HasPrefix(shell, "/") || strings.EqualFold(shell, "sh") || strings.EqualFold(shell, "bash") {
				return []string{"cmd.exe"}
			}
			return []string{shell}
		case shell == AutoShell:
			return []string{"/bin/sh", "-c", "command -v bash >/dev/null 2>&1 && exec bash || exec sh"}
		default:
			return []string{cmp.Or(shell, "/bin/sh")}
		}
	}()
	if len(opts.Command) > 0 {
		cmd = opts.Command
	}

	execResp, err := dockerClient.ExecCreate(ctx, containerID, mobyClient.ExecCreateOptions{
		User:         opts.User,
		AttachStdin:  true,
		AttachStdout: true,
		AttachStderr: true,
		TTY:          opts.TTY,
		ConsoleSize: mobyClient.ConsoleSize{
			Height: opts.Rows,
			Width:  opts.Cols,
		},
		Cmd: cmd,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create exec: %w", err)
	}
	execAttach, err := dockerClient.ExecAttach(ctx, execResp.ID, mobyClient.ExecAttachOptions{
		TTY: opts.TTY,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to attach to exec: %w", err)
	}

	return &TerminalSession{
		ExecID:       execResp.ID,
		Stdin:        execAttach.Conn,
		tty:          opts.TTY,
		hangup:       kit.Ternary(opts.TTY, "\x03\x04"+kit.Ternary(len(opts.Command) == 0, "exit\n", ""), ""),
		containerID:  containerID,
		hijackedResp: execAttach.HijackedResponse,
		dockerClient: dockerClient,
	}, nil
}

func (s *ContainerService) AttachContainer(ctx context.Context, containerID string) (*TerminalSession, error) {
	info, err := s.GetContainerByReference(ctx, containerID)
	if err != nil {
		return nil, err
	}
	if info.State == nil || !info.State.Running || info.State.Paused || info.State.Restarting {
		return nil, errors.New("container must be running to attach")
	}
	client, err := s.dockerService.GetClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to Docker: %w", err)
	}
	cfg := kit.FromPtr(info.Config)
	attached, err := client.ContainerAttach(ctx, info.ID, mobyClient.ContainerAttachOptions{
		Stream: true,
		Stdin:  cfg.OpenStdin,
		Stdout: true,
		Stderr: true,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to attach to container: %w", err)
	}
	return &TerminalSession{
		Stdin:        kit.Ternary[io.Writer](cfg.OpenStdin, attached.Conn, io.Discard),
		tty:          cfg.Tty,
		hijackedResp: attached.HijackedResponse,
		dockerClient: client,
		containerID:  info.ID,
	}, nil
}

func (s *ContainerService) ResizeTerminal(ctx context.Context, session *TerminalSession, cols, rows uint) error {
	if !session.tty || cols == 0 || rows == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, s.dockerService.CallTimeout(dockerInternal.TimeoutContainer))
	defer cancel()
	if session.ExecID == "" {
		_, err := session.dockerClient.ContainerResize(ctx, session.containerID, mobyClient.ContainerResizeOptions{Height: rows, Width: cols})
		return err
	}
	_, err := session.dockerClient.ExecResize(ctx, session.ExecID, mobyClient.ExecResizeOptions{Height: rows, Width: cols})
	return err
}

func (e *TerminalSession) CopyOutput(stdout, stderr io.Writer) error {
	if !e.tty {
		_, err := mobyStdCopy.StdCopy(stdout, stderr, e.hijackedResp.Reader)
		return err
	}
	_, err := io.Copy(stdout, e.hijackedResp.Reader)
	return err
}

func (e *TerminalSession) CloseInput() error {
	return e.hijackedResp.CloseWrite()
}

func (e *TerminalSession) Wait(ctx context.Context, stdout, stderr io.Writer) (int, error) {
	_, _ = e.hijackedResp.Reader.Peek(1)
	inspect, err := e.dockerClient.ExecInspect(ctx, e.ExecID, mobyClient.ExecInspectOptions{})
	if err != nil {
		return 1, fmt.Errorf("inspect exec %s: %w", e.ExecID, err)
	}
	if !inspect.Running && inspect.PID == 0 && (inspect.ExitCode == 126 || inspect.ExitCode == 127) {
		head, _ := e.hijackedResp.Reader.Peek(len(execStartFailure) + 8)
		if bytes.Contains(head, []byte(execStartFailure)) {
			var message strings.Builder
			if copyErr := e.CopyOutput(&message, &message); copyErr != nil {
				return inspect.ExitCode, copyErr
			}
			return inspect.ExitCode, errors.New(strings.TrimSpace(message.String()))
		}
	}
	copyErr := e.CopyOutput(stdout, stderr)
	if copyErr != nil && (!errors.Is(copyErr, syscall.ECONNRESET) || e.hijackedResp.Conn.LocalAddr().Network() != "unix") {
		return 1, copyErr
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		inspect, err = e.dockerClient.ExecInspect(ctx, e.ExecID, mobyClient.ExecInspectOptions{})
		if err != nil {
			return 1, fmt.Errorf("inspect exec %s: %w", e.ExecID, err)
		}
		if !inspect.Running {
			return inspect.ExitCode, nil
		}
		select {
		case <-ctx.Done():
			return 1, ctx.Err()
		case <-ticker.C:
		}
	}
}

func (e *TerminalSession) Close(ctx context.Context) error {
	var closeErr error
	e.closeOnce.Do(func() {
		// Never send shell cleanup input to the container's main process.
		if e.hangup == "" {
			e.hijackedResp.Close()
			return
		}
		slog.DebugContext(ctx, "Closing exec session", "execId", e.ExecID, "containerId", e.containerID)

		deadline, _ := ctx.Deadline()
		_ = e.hijackedResp.Conn.SetWriteDeadline(deadline)
		_, _ = e.hijackedResp.Conn.Write([]byte(e.hangup))
		e.hijackedResp.Close()

		pollCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		defer cancel()
		ticker := time.NewTicker(50 * time.Millisecond)
		defer ticker.Stop()
		for {
			inspect, err := e.dockerClient.ExecInspect(pollCtx, e.ExecID, mobyClient.ExecInspectOptions{})
			if err != nil {
				closeErr = fmt.Errorf("inspect exec %s: %w", e.ExecID, err)
				return
			}
			if !inspect.Running {
				return
			}
			select {
			case <-pollCtx.Done():
				closeErr = fmt.Errorf("exec %s still running with pid %d after session close", e.ExecID, inspect.PID)
				return
			case <-ticker.C:
			}
		}
	})

	return closeErr
}

func (d *demuxedLogs) Close() error {
	return errors.Join(d.logs.Close(), d.pipe.Close())
}

func (s *ContainerService) openLogs(ctx context.Context, containerID string, options mobyClient.ContainerLogsOptions) (io.ReadCloser, mobyClient.ContainerInspectResult, error) {
	containerInspect, err := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerInspectResult, error) {
		return compat.ContainerInspectWithCompatibility(ctx, dockerClient, containerID, mobyClient.ContainerInspectOptions{})
	})
	if err != nil {
		return nil, mobyClient.ContainerInspectResult{}, fmt.Errorf("failed to inspect container for logs: %w", err)
	}

	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		return nil, mobyClient.ContainerInspectResult{}, fmt.Errorf("failed to connect to Docker: %w", err)
	}

	logs, err := dockerClient.ContainerLogs(ctx, containerID, options)
	if err != nil {
		return nil, mobyClient.ContainerInspectResult{}, fmt.Errorf("failed to get container logs: %w", err)
	}
	return logs, containerInspect, nil
}

func (s *ContainerService) StreamLogs(ctx context.Context, containerID string, logsChan chan<- string, opts types.LogStreamOptions) error {
	logs, containerInspect, err := s.openLogs(ctx, containerID, mobyClient.ContainerLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Follow:     opts.Follow,
		Tail:       opts.Tail,
		Since:      opts.Since,
		Timestamps: opts.Timestamps,
	})
	if err != nil {
		return err
	}
	defer func() { _ = logs.Close() }()

	return docker.StreamContainerLogs(ctx, logs, logsChan, docker.LogOptions{TTY: kit.FromPtr(containerInspect.Container.Config).Tty})
}

func (s *ContainerService) DownloadLogs(ctx context.Context, containerID string) (io.ReadCloser, string, error) {
	logs, containerInspect, err := s.openLogs(ctx, containerID, mobyClient.ContainerLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Tail:       "all",
		Timestamps: true,
	})
	if err != nil {
		return nil, "", err
	}

	filename := "container-" + containerInspect.Container.ID[:min(12, len(containerInspect.Container.ID))] + "-logs.log"
	if kit.FromPtr(containerInspect.Container.Config).Tty {
		return logs, filename, nil
	}

	pr, pw := io.Pipe()
	go func() {
		_, copyErr := mobyStdCopy.StdCopy(pw, pw, logs)
		if docker.IsExpectedStreamEndError(copyErr) {
			copyErr = nil
		}
		_ = pw.CloseWithError(copyErr)
	}()
	return &demuxedLogs{
		Reader: pr,
		pipe:   pr,
		logs:   logs,
	}, filename, nil
}
