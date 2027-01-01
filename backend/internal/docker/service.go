package docker

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cenkalti/backoff/v7"
	"github.com/containerd/errdefs"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyImage "github.com/moby/moby/api/types/image"
	mobyNetwork "github.com/moby/moby/api/types/network"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/docker/compat"
	"kit.getarcane.app/docker/streams/bus"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/dhi"
	"getarcane.dev/arcane/v3/pkg/startup"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/arcane/v3/pkg/volumes"
	"getarcane.dev/types/v3"
)

type (
	DockerClientService struct {
		clientLastProbe time.Time

		imageListFlight     singleflight.Group
		networkListFlight   singleflight.Group
		volumeListFlight    singleflight.Group
		containerListFlight singleflight.Group
		diskUsageFlight     singleflight.Group
		*mobyClient.Client

		db              *database.DB
		settingsService *settingsInternal.SettingsService
		engineClient    *mobyClient.Client
		eventBus        *bus.DockerEventBus
		VolumeUsage     *docker.VolumeUsageCache
		streamConnected *concurrency.Signal[struct{}]
		inventory       atomic.Pointer[dockerInventory]
		diskUsage       atomic.Pointer[diskUsageSnapshot]

		engine          compat.EngineCompatibilityInfo
		clientVersion   string
		clientHost      string
		boundHost       string
		writeGeneration atomic.Uint64
		mu              sync.Mutex
		diskUsageMu     sync.Mutex

		localDockerDisabled bool
	}

	ClientServiceOptions struct {
		EventBus            bus.Config
		LocalDockerDisabled bool
	}

	dockerInventory struct {
		containers atomic.Pointer[[]mobyContainer.Summary]
		images     atomic.Pointer[[]mobyImage.Summary]
	}

	diskUsageSnapshot struct {
		err        error
		inventory  *dockerInventory
		startedAt  time.Time
		finishedAt time.Time
		usage      mobyClient.DiskUsageResult
	}

	// Timeout selects the timeouts setting that bounds a Call.
	Timeout int
)

const (
	dockerClientNegotiationTimeout = 5 * time.Second
	dockerEventStreamHealthyAfter  = 30 * time.Second
	dockerDiskUsageMaxAge          = 10 * time.Second

	TimeoutDockerAPI Timeout = iota
	TimeoutContainer
	TimeoutImage
	TimeoutVolume
	TimeoutNetwork
	TimeoutProject
	TimeoutSwarm
)

func NewDockerClientService(ctx context.Context, db *database.DB, settingsService *settingsInternal.SettingsService, opts ClientServiceOptions) *DockerClientService {
	service := &DockerClientService{
		db:              db,
		settingsService: settingsService,
		eventBus:        bus.NewDockerEventBus(opts.EventBus),
		// Measuring volumes can take minutes on large hosts, far past Kit's 30s default.
		VolumeUsage:         docker.NewVolumeUsageCache(docker.VolumeUsageCacheConfig{RefreshTimeout: timeouts.DefaultDockerDiskUsage}),
		streamConnected:     concurrency.NewSignal[struct{}](),
		localDockerDisabled: opts.LocalDockerDisabled,
	}
	context.AfterFunc(ctx, settingsService.SubscribeSettingsChanges([]string{"dockerHost"}, func([]types.SettingUpdate) {
		service.Close()
	}))
	return service
}

func (s *DockerClientService) WithClient(dockerClient *mobyClient.Client) *DockerClientService {
	return &DockerClientService{
		db:                  s.db,
		settingsService:     s.settingsService,
		Client:              dockerClient,
		boundHost:           dockerClient.DaemonHost(),
		eventBus:            s.eventBus,
		VolumeUsage:         cmp.Or(s.VolumeUsage, docker.NewVolumeUsageCache(docker.VolumeUsageCacheConfig{})),
		streamConnected:     s.streamConnected,
		localDockerDisabled: s.localDockerDisabled,
	}
}

func closeDockerClient(ctx context.Context, cli *mobyClient.Client, purpose string) {
	if cli == nil {
		return
	}

	if err := cli.Close(); err != nil {
		slog.WarnContext(ctx, "Failed to close Docker client", "purpose", purpose, "error", err)
	}
}

func (s *DockerClientService) GetClient(ctx context.Context) (*mobyClient.Client, error) {
	s.mu.Lock()
	cli := s.Client
	s.mu.Unlock()
	if cli != nil {
		return cli, nil
	}

	if err := s.RefreshClient(ctx); err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Client, nil
}

// RefreshClient probes the Docker daemon and recreates the cached client when
// the daemon's effective API version changed.
func (s *DockerClientService) RefreshClient(ctx context.Context) error {
	host, err := s.DockerHost()
	if err != nil {
		return err
	}
	// QNAP's overlay2 engine can exhaust dockerd on the first dashboard scan (#5317).
	var qnap bool
	probeClient, err := mobyClient.New(mobyClient.WithHost(host), mobyClient.WithHTTPResponseHook(func(resp *http.Response) {
		qnap = strings.Contains(strings.ToLower(resp.Header.Get("Server")), "-qnap")
	}))
	if err != nil {
		return fmt.Errorf("failed to refresh Docker client: failed to create Docker probe client: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, dockerClientNegotiationTimeout)
	pingResult, err := probeClient.Ping(pingCtx, mobyClient.PingOptions{})
	cancel()
	closeDockerClient(ctx, probeClient, "probe")
	if err != nil {
		return fmt.Errorf("failed to refresh Docker client: failed to negotiate Docker API version: %w", err)
	}

	apiVersion := strings.TrimSpace(pingResult.APIVersion)
	if apiVersion == "" {
		slog.WarnContext(ctx, "Docker ping did not report an API version, using minimum supported client API version", "apiVersion", mobyClient.MinAPIVersion)
		apiVersion = mobyClient.MinAPIVersion
	}

	s.mu.Lock()
	if s.Client != nil && apiVersion == s.clientVersion && host == s.clientHost {
		s.settingsService.QNAPDocker.Store(qnap)
		s.clientLastProbe = time.Now()
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()

	dropInventoryOnWrite := func(method string) {
		if method == http.MethodGet || method == http.MethodHead {
			return
		}
		// Separate in-flight reads across writes even while the event stream is disconnected.
		s.writeGeneration.Add(1)
		if inventory := s.inventory.Load(); inventory != nil {
			s.inventory.CompareAndSwap(inventory, &dockerInventory{})
		}
	}
	cli, err := mobyClient.New(
		mobyClient.WithHost(host),
		mobyClient.WithAPIVersion(apiVersion),
		mobyClient.WithHTTPRequestHook(func(req *http.Request) error {
			// Enforce this here so volume cache refreshes and stats streams are covered too.
			if req.Method == http.MethodGet {
				path := req.URL.Path
				sizedList := strings.HasSuffix(path, "/containers/json") && req.URL.Query().Get("size") == "1"
				if (sizedList || strings.HasSuffix(path, "/system/df")) && !s.settingsService.IsFeatureEnabled(req.Context(), types.FeatureDockerDiskUsage) {
					return common.ErrDockerDiskUsageDisabled
				}
				if strings.HasSuffix(path, "/stats") && strings.Contains(path, "/containers/") && !s.settingsService.IsFeatureEnabled(req.Context(), types.FeatureContainerStats) {
					return common.ErrContainerStatsDisabled
				}
			}
			dropInventoryOnWrite(req.Method)
			return nil
		}),
		mobyClient.WithHTTPResponseHook(func(resp *http.Response) {
			dropInventoryOnWrite(kit.FromPtr(resp.Request).Method)
		}),
	)
	if err != nil {
		return fmt.Errorf("failed to refresh Docker client: failed to configure Docker client API version %s: %w", apiVersion, err)
	}

	s.mu.Lock()
	// The first lookup succeeded and the disabled flag is fixed at startup, so this one cannot fail.
	if current, _ := s.DockerHost(); host != current {
		s.mu.Unlock()
		closeDockerClient(ctx, cli, "stale host after settings change")
		return s.RefreshClient(ctx)
	}
	s.settingsService.QNAPDocker.Store(qnap)
	if s.Client != nil && apiVersion == s.clientVersion && host == s.clientHost {
		s.clientLastProbe = time.Now()
		s.mu.Unlock()
		closeDockerClient(ctx, cli, "unused after concurrent refresh")
		return nil
	}

	oldClient := s.Client
	s.Client = cli
	s.clientVersion = apiVersion
	s.clientHost = host
	s.clientLastProbe = time.Now()
	s.engineClient = nil
	s.mu.Unlock()

	if qnap {
		slog.WarnContext(ctx, "QNAP Docker detected; disk usage and container stats default to off",
			"diskUsageEnabled", s.settingsService.IsFeatureEnabled(ctx, types.FeatureDockerDiskUsage),
			"containerStatsEnabled", s.settingsService.IsFeatureEnabled(ctx, types.FeatureContainerStats))
	}
	closeDockerClient(ctx, oldClient, "replaced")

	return nil
}

func (s *DockerClientService) Hostname(ctx context.Context) string {
	// Best-effort lookup: ignore errors so callers can fall back on an empty hostname.
	info, _ := s.Call(ctx, TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.SystemInfoResult, error) {
		return cli.Info(ctx, mobyClient.InfoOptions{})
	})
	return strings.TrimSpace(info.Info.Name)
}

func (s *DockerClientService) Engine(ctx context.Context) (compat.EngineCompatibilityInfo, error) {
	s.mu.Lock()
	if s.engineClient != nil && s.engineClient == s.Client {
		engine := s.engine
		s.mu.Unlock()
		return engine, nil
	}
	s.mu.Unlock()

	return s.Call(ctx, TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (compat.EngineCompatibilityInfo, error) {
		version, err := dockerClient.ServerVersion(ctx, mobyClient.ServerVersionOptions{})
		if err != nil {
			return compat.EngineCompatibilityInfo{}, fmt.Errorf("failed to get Docker server version: %w", err)
		}
		info, err := dockerClient.Info(ctx, mobyClient.InfoOptions{})
		if err != nil {
			return compat.EngineCompatibilityInfo{}, fmt.Errorf("failed to get Docker info: %w", err)
		}

		engine := compat.DetectEngineCompatibility(version, info.Info)
		s.mu.Lock()
		s.engine = engine
		s.engineClient = dockerClient
		s.mu.Unlock()
		return engine, nil
	})
}

func (s *DockerClientService) LocalDockerEnabled() bool {
	return !s.localDockerDisabled
}

// DockerHost fails with common.ErrLocalDockerDisabled so no caller reaches the local socket while it is turned off.
func (s *DockerClientService) DockerHost() (string, error) {
	if s.localDockerDisabled {
		return "", common.ErrLocalDockerDisabled
	}
	if s.boundHost != "" {
		return s.boundHost, nil
	}
	return startup.ResolveDockerHost(s.settingsService.GetSettingsConfig().DockerHost.Value, os.Stat), nil
}

func (s *DockerClientService) Close() {
	s.mu.Lock()
	oldClient := s.Client
	s.Client = nil
	s.engineClient = nil
	s.mu.Unlock()
	s.inventory.Store(nil)

	closeDockerClient(context.Background(), oldClient, "cached") //nolint:forbidigo // Shutdown close runs without a request context.
}

func (s *DockerClientService) EventBus() *bus.DockerEventBus {
	return s.eventBus
}

func (s *DockerClientService) EventStreamConnected() *concurrency.Signal[struct{}] {
	return s.streamConnected
}

func (s *DockerClientService) WatchEvents(ctx context.Context) {
	eventBackoff := backoff.NewExponentialBackOff()
	eventBackoff.InitialInterval = 500 * time.Millisecond
	eventBackoff.MaxInterval = 30 * time.Second

	// Resume from the last received event so a reconnect replays events missed during the gap.
	var lastEventNano int64
	for ctx.Err() == nil {
		if dockerClient, err := s.GetClient(ctx); err != nil {
			slog.WarnContext(ctx, "failed to connect to Docker event stream", "error", err)
		} else {
			result := dockerClient.Events(ctx, mobyClient.EventsListOptions{
				Since: kit.Ternary(lastEventNano == 0, "", fmt.Sprintf("%d.%09d", (lastEventNano+1)/int64(time.Second), (lastEventNano+1)%int64(time.Second))),
			})
			streamStart := time.Now()
			s.inventory.Store(&dockerInventory{})
			s.streamConnected.Publish(struct{}{})
			var streamErr error
		stream:
			for {
				select {
				case <-ctx.Done():
					return
				case msg, ok := <-result.Messages:
					if !ok {
						break stream
					}
					// Stamp missing daemon timestamps once, before normal and overflow delivery diverge.
					if msg.TimeNano == 0 {
						msg.TimeNano = time.Now().UnixNano()
					}
					lastEventNano = msg.TimeNano
					if !strings.HasPrefix(string(msg.Action), "exec_") {
						s.inventory.Store(&dockerInventory{})
					}
					s.EventBus().Publish(msg)
				case recvErr, ok := <-result.Err:
					streamErr = kit.Ternary(ok, recvErr, nil)
					break stream
				}
			}
			s.inventory.Store(nil)
			if streamErr != nil && !errors.Is(streamErr, context.Canceled) && !errors.Is(streamErr, io.EOF) {
				slog.WarnContext(ctx, "Docker event stream stopped", "error", streamErr)
			}
			// Only a stream that stayed up counts as recovery, so a daemon that drops connections immediately keeps backing off.
			if time.Since(streamStart) >= dockerEventStreamHealthyAfter {
				eventBackoff.Reset()
			}
		}

		timer := time.NewTimer(eventBackoff.NextBackOff())
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		// A restarted daemon may report a different API version, so re-probe before reconnecting.
		if err := s.RefreshClient(ctx); err != nil {
			slog.DebugContext(ctx, "failed to refresh Docker client before event stream reconnect", "error", err)
		}
	}
}

func (s *DockerClientService) listCoalesced[T any](
	ctx context.Context,
	group *singleflight.Group,
	inventory *dockerInventory,
	timeout Timeout,
	op func(context.Context, *mobyClient.Client) (T, error),
) (T, error) {
	var zero T

	key := fmt.Sprintf("%p:%d", inventory, s.writeGeneration.Load())
	ch := group.DoChan(key, func() (any, error) {
		return s.Call(context.WithoutCancel(ctx), timeout, op)
	})

	select {
	case <-ctx.Done():
		return zero, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return zero, res.Err
		}
		val, ok := res.Val.(T)
		if !ok {
			return zero, errors.New("docker list flight returned unexpected type")
		}
		return val, nil
	}
}

func (s *DockerClientService) Call[T any](ctx context.Context, timeout Timeout, op func(context.Context, *mobyClient.Client) (T, error)) (T, error) {
	dockerClient, err := s.GetClient(ctx)
	if err != nil {
		var zero T
		return zero, fmt.Errorf("failed to connect to Docker: %w", err)
	}
	apiCtx, cancel := context.WithTimeout(ctx, s.CallTimeout(timeout))
	defer cancel()
	return op(apiCtx, dockerClient)
}

// CallTimeout resolves the configured duration Call applies for timeout.
func (s *DockerClientService) CallTimeout(timeout Timeout) time.Duration {
	cfg := s.settingsService.GetSettingsConfig()
	setting := cfg.DockerAPITimeout
	switch timeout {
	case TimeoutContainer:
		setting = cfg.ContainerOperationTimeout
	case TimeoutImage:
		setting = cfg.ImageOperationTimeout
	case TimeoutVolume:
		setting = cfg.VolumeOperationTimeout
	case TimeoutNetwork:
		setting = cfg.NetworkOperationTimeout
	case TimeoutProject:
		setting = cfg.ProjectOperationTimeout
	case TimeoutSwarm:
		setting = cfg.SwarmOperationTimeout
	case TimeoutDockerAPI:
	}
	return timeouts.GetDuration(setting.AsInt(), timeouts.DefaultDockerAPI)
}

func (s *DockerClientService) ListContainers(ctx context.Context, live bool) ([]mobyContainer.Summary, error) {
	inventory := s.inventory.Load()
	if inventory != nil && !live {
		if cached := inventory.containers.Load(); cached != nil {
			return *cached, nil
		}
	}
	return s.listCoalesced(ctx, &s.containerListFlight, inventory, TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) ([]mobyContainer.Summary, error) {
		containerList, err := dockerClient.ContainerList(ctx, mobyClient.ContainerListOptions{All: true})
		if err != nil {
			return nil, fmt.Errorf("failed to list Docker containers: %w", err)
		}
		if inventory != nil {
			inventory.containers.Store(&containerList.Items)
		}
		return containerList.Items, nil
	})
}

func (s *DockerClientService) ListNetworks(ctx context.Context) ([]mobyNetwork.Summary, error) {
	return s.listCoalesced(ctx, &s.networkListFlight, s.inventory.Load(), TimeoutNetwork, func(ctx context.Context, dockerClient *mobyClient.Client) ([]mobyNetwork.Summary, error) {
		networkList, err := compat.NetworkListWithCompatibility(ctx, dockerClient, mobyClient.NetworkListOptions{})
		if err != nil {
			return nil, fmt.Errorf("failed to list Docker networks: %w", err)
		}
		return networkList.Items, nil
	})
}

func (s *DockerClientService) ListVolumes(ctx context.Context) (mobyClient.VolumeListResult, error) {
	return s.listCoalesced(ctx, &s.volumeListFlight, s.inventory.Load(), TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.VolumeListResult, error) {
		return dockerClient.VolumeList(ctx, mobyClient.VolumeListOptions{})
	})
}

func (s *DockerClientService) ListImages(ctx context.Context) ([]mobyImage.Summary, error) {
	inventory := s.inventory.Load()
	if inventory != nil {
		if cached := inventory.images.Load(); cached != nil {
			return *cached, nil
		}
	}
	return s.listCoalesced(ctx, &s.imageListFlight, inventory, TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) ([]mobyImage.Summary, error) {
		imageList, err := dockerClient.ImageList(ctx, mobyClient.ImageListOptions{All: true})
		if err != nil {
			return nil, fmt.Errorf("failed to list Docker images: %w", err)
		}
		if inventory != nil {
			inventory.images.Store(&imageList.Items)
		}
		return imageList.Items, nil
	})
}

func (s *DockerClientService) GetDiskUsage(ctx context.Context) (mobyClient.DiskUsageResult, error) {
	if !s.settingsService.IsFeatureEnabled(ctx, types.FeatureDockerDiskUsage) {
		return mobyClient.DiskUsageResult{}, common.ErrDockerDiskUsageDisabled
	}
	inventory := s.inventory.Load()
	requestedAt := time.Now()
	unchanged := func(last *diskUsageSnapshot, current *dockerInventory) bool {
		return last != nil && last.err == nil && current != nil && last.inventory == current && time.Since(last.finishedAt) < dockerDiskUsageMaxAge
	}
	if last := s.diskUsage.Load(); unchanged(last, inventory) {
		return last.usage, nil
	}
	return s.listCoalesced(ctx, &s.diskUsageFlight, inventory, TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.DiskUsageResult, error) {
		s.diskUsageMu.Lock()
		defer s.diskUsageMu.Unlock()
		last := s.diskUsage.Load()
		if unchanged(last, s.inventory.Load()) {
			return last.usage, nil
		}
		if last != nil {
			// A fetch that began after this request already saw every change the request could have, so the
			// requests that queued behind one fetch share the next one instead of each running their own.
			if last.startedAt.After(requestedAt) {
				return last.usage, last.err
			}
			// Docker recomputes disk usage from scratch and keeps going after a cancelled request, so rest as
			// long as the last fetch took: a busy host then spends at most half its time on it.
			time.Sleep(time.Until(last.finishedAt.Add(last.finishedAt.Sub(last.startedAt))))
		}
		current := s.inventory.Load()
		usageCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeouts.DefaultDockerDiskUsage)
		defer cancel()
		startedAt := time.Now()
		usage, err := FetchDiskUsage(usageCtx, dockerClient, mobyClient.DiskUsageOptions{
			Containers: true,
			Images:     true,
			Volumes:    true,
			BuildCache: true,
			Verbose:    true,
		})
		// Stored against the inventory read before the fetch, so a change during it is never served from the cache.
		s.diskUsage.Store(&diskUsageSnapshot{
			inventory:  current,
			startedAt:  startedAt,
			finishedAt: time.Now(),
			usage:      usage,
			err:        err,
		})
		return usage, err
	})
}

// FetchDiskUsage queries Docker disk usage without computing sizes for running containers.
func FetchDiskUsage(ctx context.Context, dockerClient *mobyClient.Client, options mobyClient.DiskUsageOptions) (mobyClient.DiskUsageResult, error) {
	dfOptions := mobyClient.DiskUsageOptions{
		Images:     options.Images,
		Volumes:    options.Volumes,
		BuildCache: options.BuildCache,
		Verbose:    options.Verbose,
	}

	var usage mobyClient.DiskUsageResult
	var containers mobyClient.ContainerListResult
	g, groupCtx := errgroup.WithContext(ctx)
	if dfOptions.Images || dfOptions.Volumes || dfOptions.BuildCache {
		g.Go(func() (workerErr error) {
			defer concurrency.RecoverToError(&workerErr, "docker disk usage worker")

			var err error
			usage, err = dockerClient.DiskUsage(groupCtx, dfOptions)
			return err
		})
	}
	if options.Containers {
		g.Go(func() (workerErr error) {
			defer concurrency.RecoverToError(&workerErr, "docker stopped container size worker")

			var err error
			containers, err = listStoppedContainersWithSize(groupCtx, dockerClient)
			return err
		})
	}
	if err := g.Wait(); err != nil {
		return mobyClient.DiskUsageResult{}, err
	}
	images, err := normalizeDiskUsageImages(ctx, dockerClient, usage.Images)
	if err != nil {
		return mobyClient.DiskUsageResult{}, err
	}

	return mobyClient.DiskUsageResult{
		Containers: kit.Ternary(options.Containers, mobyClient.ContainersDiskUsage{Items: containers.Items}, usage.Containers),
		Images:     images,
		BuildCache: usage.BuildCache,
		Volumes:    usage.Volumes,
	}, nil
}

// normalizeDiskUsageImages rewrites Podman's disk usage rows, which repeat an image per name with a bare ID
// and a repository-less tag ("<none>" when untagged), into one Docker-shaped row per image.
func normalizeDiskUsageImages(ctx context.Context, dockerClient *mobyClient.Client, usage mobyClient.ImagesDiskUsage) (mobyClient.ImagesDiskUsage, error) {
	if !slices.ContainsFunc(usage.Items, func(item mobyImage.Summary) bool { return !strings.Contains(item.ID, ":") }) {
		return usage, nil
	}
	listed, err := dockerClient.ImageList(ctx, mobyClient.ImageListOptions{All: true})
	if err != nil {
		return mobyClient.ImagesDiskUsage{}, fmt.Errorf("failed to list images for disk usage: %w", err)
	}
	summaries := make(map[string]mobyImage.Summary, len(listed.Items))
	for _, item := range listed.Items {
		summaries[item.ID] = item
	}
	items := make([]mobyImage.Summary, 0, len(usage.Items))
	seen := make(map[string]bool, len(usage.Items))
	for _, item := range usage.Items {
		id := item.ID
		if !strings.Contains(id, ":") {
			id = "sha256:" + id
		}
		summary, found := summaries[id]
		// An image missing from the list has unknown names, so it is left out rather than treated as untagged.
		if seen[id] || !found {
			continue
		}
		seen[id] = true
		//exhaustruct:enforce
		items = append(items, mobyImage.Summary{
			Containers:  item.Containers,
			Created:     item.Created,
			ID:          id,
			Labels:      summary.Labels,
			ParentID:    summary.ParentID,
			Descriptor:  summary.Descriptor,
			Manifests:   summary.Manifests,
			RepoDigests: summary.RepoDigests,
			RepoTags:    summary.RepoTags,
			SharedSize:  item.SharedSize,
			Size:        item.Size,
		})
	}
	//exhaustruct:enforce
	return mobyClient.ImagesDiskUsage{
		ActiveCount: usage.ActiveCount,
		TotalCount:  usage.TotalCount,
		Reclaimable: usage.Reclaimable,
		TotalSize:   usage.TotalSize,
		Items:       items,
	}, nil
}

func listStoppedContainersWithSize(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerListResult, error) {
	containers, err := dockerClient.ContainerList(ctx, mobyClient.ContainerListOptions{
		All:  true,
		Size: true,
		Filters: make(mobyClient.Filters).Add(
			"status",
			string(mobyContainer.StateCreated),
			string(mobyContainer.StateRemoving),
			string(mobyContainer.StateExited),
			string(mobyContainer.StateDead),
		),
	})
	if err == nil || ctx.Err() != nil || !isUnsupportedDeadStateError(err) {
		return containers, err
	}

	// Podman's Docker-compatible API rejects the Docker-only "dead" container state filter.
	return dockerClient.ContainerList(ctx, mobyClient.ContainerListOptions{
		All:  true,
		Size: true,
		Filters: make(mobyClient.Filters).Add(
			"status",
			string(mobyContainer.StateCreated),
			string(mobyContainer.StateRemoving),
			string(mobyContainer.StateExited),
		),
	})
}

func isUnsupportedDeadStateError(err error) bool {
	if !errdefs.IsInternal(err) && !errdefs.IsInvalidArgument(err) {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unknown container state") && strings.Contains(msg, string(mobyContainer.StateDead))
}

func (s *DockerClientService) GetAllContainers(ctx context.Context) ([]mobyContainer.Summary, int, int, int, error) {
	containers, err := s.ListContainers(ctx, false)
	if err != nil {
		return nil, 0, 0, 0, err
	}

	var running, stopped, total int
	for _, c := range containers {
		total++
		if c.State == "running" {
			running++
		} else {
			stopped++
		}
	}

	return containers, running, stopped, total, nil
}

func (s *DockerClientService) GetAllImages(ctx context.Context, visibleOnly bool) ([]mobyImage.Summary, types.ImageUsageCounts, error) {
	g, groupCtx := errgroup.WithContext(ctx)

	var images []mobyImage.Summary
	var containers []mobyContainer.Summary

	g.Go(func() (workerErr error) {
		defer concurrency.RecoverToError(&workerErr, "docker image list worker")

		var err error
		images, err = s.ListImages(groupCtx)
		return err
	})
	g.Go(func() (workerErr error) {
		defer concurrency.RecoverToError(&workerErr, "docker container list worker")

		var err error
		containers, err = s.ListContainers(groupCtx, false)
		return err
	})
	if err := g.Wait(); err != nil {
		return nil, types.ImageUsageCounts{}, err
	}

	if visibleOnly {
		images = VisibleImages(images, false)
	}
	return images, CountImageUsage(images, containers, time.Now()), nil
}

func PruneCutoff(raw string, location *time.Location) (time.Time, error) {
	if duration, err := time.ParseDuration(raw); raw != "0" && err == nil && duration >= 0 {
		return time.Now().Add(-duration), nil
	}
	for _, format := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02T15", "2006-01-02"} {
		if value, err := time.ParseInLocation(format, raw, location); err == nil {
			return value, nil
		}
	}
	seconds, fraction, _ := strings.Cut(raw, ".")
	secs, secsErr := strconv.ParseInt(seconds, 10, 64)
	nanos, nanosErr := strconv.ParseInt((fraction + "000000000")[:9], 10, 64)
	if secsErr == nil && nanosErr == nil {
		return time.Unix(secs, nanos), nil
	}
	return time.Time{}, fmt.Errorf("unsupported prune cutoff %q", raw)
}

func InUseImageIDs(containers []mobyContainer.Summary) map[string]struct{} {
	inUseImageIDs := make(map[string]struct{}, len(containers))
	for _, c := range containers {
		if c.ImageID == "" {
			continue
		}
		inUseImageIDs[c.ImageID] = struct{}{}
	}

	return inUseImageIDs
}

// IsInternalImage reports whether Arcane runs the image for its own work, such as volume helpers and backups.
func IsInternalImage(tags []string) bool {
	return slices.ContainsFunc(tags, volumes.IsToolsImage)
}

// VisibleImages drops the untagged build layers that docker images hides, and internal images unless asked for.
func VisibleImages(images []mobyImage.Summary, includeInternal bool) []mobyImage.Summary {
	parents := make(map[string]bool, len(images))
	for _, img := range images {
		parents[img.ParentID] = true
	}
	return slices.DeleteFunc(slices.Clone(images), func(img mobyImage.Summary) bool {
		named := slices.ContainsFunc(slices.Concat(img.RepoTags, img.RepoDigests), func(ref string) bool { return !strings.HasPrefix(ref, "<none>") })
		return (parents[img.ID] && !named) || (!includeInternal && IsInternalImage(img.RepoTags))
	})
}

// KeepsOnPrune reports whether prune must leave an unused image with these tags alone.
func (s *DockerClientService) KeepsOnPrune(ctx context.Context, tags []string) bool {
	return IsInternalImage(tags) && !s.settingsService.GetBoolSetting(ctx, "pruneInternalImages")
}

// BuildImageUsageMap names what uses each image: the swarm stack or project a container belongs to, else the container.
func BuildImageUsageMap(containers []mobyContainer.Summary, projectIDByName map[string]string) map[string][]types.ImageUsedBy {
	usageMap := make(map[string][]types.ImageUsedBy)
	for _, c := range containers {
		if c.ImageID == "" {
			continue
		}
		user := types.ImageUsedBy{Type: "container", Name: cmp.Or(docker.ContainerNameFromNames(c.Names), c.ID), ID: c.ID}
		if stackName := c.Labels[types.SwarmStackNamespaceLabel]; stackName != "" {
			user = types.ImageUsedBy{Type: "stack", Name: stackName}
		} else if projectName := docker.ComposeProjectLabel(c.Labels); projectName != "" {
			user = types.ImageUsedBy{Type: "project", Name: projectName, ID: projectIDByName[projectName]}
		}
		if !slices.Contains(usageMap[c.ImageID], user) {
			usageMap[c.ImageID] = append(usageMap[c.ImageID], user)
		}
	}

	return usageMap
}

func CountImageUsage(images []mobyImage.Summary, containers []mobyContainer.Summary, now time.Time) types.ImageUsageCounts {
	inUseImageIDs := InUseImageIDs(containers)
	var counts types.ImageUsageCounts
	for _, img := range images {
		counts.Total++
		counts.TotalSize += img.Size
		switch kit.FromPtr(dhi.Info(img.Labels, now)).SupportStatus {
		case types.HardenedImageEndingSoon:
			counts.HardenedEndingSoon++
		case types.HardenedImageEndOfLife:
			counts.HardenedEndOfLife++
		}
		if _, ok := inUseImageIDs[img.ID]; ok {
			counts.Inuse++
			continue
		}
		counts.Unused++
	}

	return counts
}

func (s *DockerClientService) GetAllNetworks(ctx context.Context) ([]mobyNetwork.Summary, int, int, int, error) {
	g, groupCtx := errgroup.WithContext(ctx)
	var containers []mobyContainer.Summary
	var networks []mobyNetwork.Summary
	g.Go(func() (workerErr error) {
		defer concurrency.RecoverToError(&workerErr, "network container list worker")
		var err error
		containers, err = s.ListContainers(groupCtx, false)
		return err
	})
	g.Go(func() (workerErr error) {
		defer concurrency.RecoverToError(&workerErr, "network list worker")
		var err error
		networks, err = s.ListNetworks(groupCtx)
		return err
	})
	if err := g.Wait(); err != nil {
		return nil, 0, 0, 0, err
	}
	_, unused, total := CountNetworkUsage(networks, containers)
	// Default networks are never unused, matching the network list counts.
	return networks, total - unused, unused, total, nil
}

func CountNetworkUsage(networks []mobyNetwork.Summary, containers []mobyContainer.Summary) (inuse, unused, total int) {
	inUseByID, inUseByName := docker.BuildNetworkUsageMaps(containers)
	for _, n := range networks {
		total++
		if docker.IsDefaultNetwork(n.Name) {
			continue
		}
		if inUseByID[n.ID] || inUseByName[n.Name] {
			inuse++
		} else {
			unused++
		}
	}
	return inuse, unused, total
}
