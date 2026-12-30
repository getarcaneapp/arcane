package podman

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/moby/moby/api/types/build"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker/compat"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/podman/children/kube"
	"getarcane.dev/arcane/v3/internal/podman/children/pods"
	"getarcane.dev/arcane/v3/internal/podman/children/quadlets"
	"getarcane.dev/arcane/v3/internal/podman/children/secrets"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/notifications"
	"getarcane.dev/arcane/v3/pkg/podman"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/types/v3"
)

type (
	Config struct {
		Engine          func(context.Context) (compat.EngineCompatibilityInfo, error)
		ProbeTimeout    func() time.Duration
		ContainerLabels func(ctx context.Context, containerRef string) (map[string]string, error)
		NewSystemd      func(rootless bool) podman.Systemd
		NotifyUpdates   func(context.Context, []notifications.ContainerUpdateBatchEntry) error
		Host            func() (string, error)
	}

	Service struct {
		*detector

		pods     *pods.Service
		quadlets *quadlets.Service
		kube     *kube.Service
		secrets  *secrets.Service
	}

	detector struct {
		config     Config
		conn       *hostClient
		flight     singleflight.Group
		cachedAt   time.Time
		cachedHost string
		cached     podman.Runtime

		mu sync.Mutex
	}

	detection struct {
		info    *types.PodmanInfo
		runtime podman.Runtime
	}

	hostClient struct {
		err    error
		client *podman.Client
		host   string
	}
)

const (
	detectionTTL           = 30 * time.Second
	autoUpdateUnit         = "podman-auto-update.service"
	autoUpdatePollInterval = time.Second
)

func NewService(cfg Config) *Service {
	d := &detector{config: cfg}
	return &Service{
		detector: d,
		pods:     pods.NewService(d.detect),
		quadlets: quadlets.NewService(d.quadletRuntime),
		kube:     kube.NewService(d.detect),
		secrets:  secrets.NewService(d.detect),
	}
}

func (s *Service) Status(ctx context.Context) types.PodmanStatus {
	rt, err := s.detect(ctx)
	switch {
	case errors.Is(err, common.ErrPodmanAPIUnavailable):
		slog.WarnContext(ctx, "Podman engine detected but its libpod API is unreachable", "error", err)
		return types.PodmanStatus{
			AutoUpdateMode: types.PodmanAutoUpdateModeUnavailable,
			Reason:         err.Error(),
		}
	case errors.Is(err, common.ErrPodmanNotDetected):
		return types.PodmanStatus{AutoUpdateMode: types.PodmanAutoUpdateModeUnavailable}
	case err != nil:
		slog.DebugContext(ctx, "Podman detection failed", "error", err)
		return types.PodmanStatus{AutoUpdateMode: types.PodmanAutoUpdateModeUnavailable}
	}

	availability := rt.Systemd.Availability(ctx)
	features := podman.DetectFeatures(rt.Version.Version, availability.Available)
	return types.PodmanStatus{
		Detected:             true,
		Version:              rt.Version.Version,
		APIVersion:           rt.Version.APIVersion,
		Rootless:             rt.Rootless,
		QuadletsSupported:    features.QuadletsSupported,
		QuadletAppsSupported: features.QuadletAppsSupported,
		AutoUpdateMode:       features.AutoUpdateMode,
		SystemdAvailable:     availability.Available,
		SystemdScope:         availability.Scope,
		SystemdReason:        availability.Reason,
		PodCount:             s.PodCount(ctx).OrElse(0),
	}
}

func (s *Service) AggregateStatus(ctx context.Context) (types.ApiResponse[types.PodmanStatus], error) {
	return httpx.CollectEnvironmentData(ctx, nil, func(environments []types.EnvironmentData[types.PodmanStatus]) types.PodmanStatus {
		detected, podCount := false, 0
		for _, environment := range environments {
			detected = detected || environment.Data.Detected
			podCount += environment.Data.PodCount
		}
		return types.PodmanStatus{
			Detected:       detected,
			AutoUpdateMode: types.PodmanAutoUpdateModeUnavailable,
			PodCount:       podCount,
		}
	})
}

func (s *Service) Info(ctx context.Context) (types.PodmanInfo, error) {
	result, err := s.detectWithInfo(ctx)
	if err != nil {
		return types.PodmanInfo{}, err
	}
	if result.info != nil {
		return *result.info, nil
	}
	return result.runtime.Client.Info(ctx)
}

func (s *Service) PruneBuildCache(ctx context.Context, options types.PruneBuildCacheOptions) (build.CachePruneReport, error) {
	rt, err := s.detect(ctx)
	if err != nil {
		return build.CachePruneReport{}, err
	}
	if options.Mode == types.PruneBuildCacheModeAll && !podman.DetectFeatures(rt.Version.Version, false).CacheMountPruneSupported {
		return build.CachePruneReport{}, common.Classify(common.ErrBadRequest, fmt.Errorf("pruning all build cache requires Podman 5.3 or later; this host runs %s", rt.Version.Version))
	}
	return rt.Client.PruneBuildCache(ctx, options)
}

func (s *Service) ContainerTop(ctx context.Context, containerID string) (types.ContainerProcesses, error) {
	rt, err := s.detect(ctx)
	if err != nil {
		return types.ContainerProcesses{}, err
	}
	return rt.Client.ContainerTop(ctx, containerID)
}

// PersistentContainers returns which of the given containers, or of all without any, Podman keeps after they exit.
func (s *Service) PersistentContainers(ctx context.Context, containerIDs ...string) ([]string, error) {
	rt, err := s.detect(ctx)
	if err != nil {
		return nil, err
	}
	return rt.Client.PersistentContainers(ctx, containerIDs)
}

// ContainerStoppedByUser reports whether a container that died at the given time was stopped on request, or an error
// when Podman cannot tell. It is always false on Docker, which sends a kill event instead.
func (s *Service) ContainerStoppedByUser(ctx context.Context, containerID, unit string, diedAt time.Time) (bool, error) {
	rt, err := s.detect(ctx)
	if errors.Is(err, common.ErrPodmanNotDetected) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	stopped, err := containerStoppedByUser(ctx, rt.Client, containerID, diedAt)
	if err == nil || unit == "" {
		return stopped, err
	}
	// Podman removes a Quadlet container as soon as it exits, but systemd knows whether its unit was told to stop.
	if requested, unitErr := rt.Systemd.StopRequested(ctx, unit, diedAt); unitErr == nil && requested {
		return true, nil
	}
	return false, err
}

func containerStoppedByUser(ctx context.Context, client *podman.Client, containerID string, diedAt time.Time) (bool, error) {
	container, err := client.ContainerInspect(ctx, containerID)
	if err != nil {
		return false, err
	}
	if container.State.StartedAt.After(diedAt) {
		return false, fmt.Errorf("container %s was started again after it died", containerID)
	}
	if !container.State.StoppedByUser || container.State.OOMKilled {
		return false, nil
	}
	// Podman sets StoppedByUser for any signal, even a reload. Only an event log that still reaches back to the start
	// and holds no signal proves a stop.
	actions, err := client.ContainerActions(ctx, containerID, container.State.StartedAt, "start", "kill")
	if err != nil {
		return false, err
	}
	if !slices.Contains(actions, "start") || slices.Contains(actions, "kill") {
		return false, fmt.Errorf("podman cannot tell a stop of container %s from an earlier signal", containerID)
	}
	return true, nil
}

func (s *Service) PodCount(ctx context.Context) kit.Option[int] {
	items, err := s.pods.List(ctx)
	if err != nil {
		if !errors.Is(err, common.ErrPodmanNotDetected) {
			slog.DebugContext(ctx, "Skipping Podman pod count", "error", err)
		}
		return kit.None[int]()
	}
	return kit.Some(len(items))
}

func (s *Service) ContainerUnitAction(ctx context.Context, containerRef string, action func(podman.Systemd, context.Context, string) error) (bool, error) {
	rt, err := s.detect(ctx)
	if errors.Is(err, common.ErrPodmanAPIUnavailable) && containerRef != "" {
		return s.unverifiedUnitAction(ctx, containerRef, err)
	}
	if err != nil || containerRef == "" {
		return false, nil
	}

	container, err := rt.Client.ContainerInspect(ctx, strings.TrimPrefix(containerRef, "/"))
	if errors.Is(err, common.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return s.unverifiedUnitAction(ctx, containerRef, err)
	}

	unit := types.QuadletUnit(container.Config.Labels)
	if unit == "" {
		return false, nil
	}
	availability := rt.Systemd.Availability(ctx)
	managed, err := s.quadletManaged(ctx, rt, unit, availability)
	if err != nil {
		return true, fmt.Errorf("verify quadlet unit %s for container %s: %w", unit, containerRef, err)
	}
	if !managed {
		return false, nil
	}
	if !availability.Available {
		return true, common.Classify(common.ErrUnavailable, fmt.Errorf("container %s is managed by systemd unit %s, but Arcane cannot reach systemd: %s", containerRef, unit, availability.Reason))
	}

	owner, err := rt.Systemd.UnitByPID(ctx, container.State.ConmonPid)
	if errors.Is(err, common.ErrNotFound) || (err == nil && owner != unit) {
		return false, nil
	}
	if err != nil {
		return true, fmt.Errorf("verify quadlet unit %s for container %s: %w", unit, containerRef, err)
	}
	return true, action(rt.Systemd, ctx, unit)
}

func (s *Service) unverifiedUnitAction(ctx context.Context, containerRef string, cause error) (bool, error) {
	labels, err := s.config.ContainerLabels(ctx, containerRef)
	unit := types.QuadletUnit(labels)
	if err != nil || unit == "" {
		return false, nil
	}
	return true, common.Classify(common.ErrUnavailable, fmt.Errorf("container %s is labelled with systemd unit %s, but Arcane cannot verify it: %w", containerRef, unit, cause))
}

func (s *Service) GuardQuadletManaged(ctx context.Context, labels map[string]string) error {
	unit := types.QuadletUnit(labels)
	if unit == "" {
		return nil
	}

	rt, err := s.detect(ctx)
	if errors.Is(err, common.ErrPodmanNotDetected) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("verify quadlet unit %s: %w", unit, err)
	}

	managed, err := s.quadletManaged(ctx, rt, unit, rt.Systemd.Availability(ctx))
	if err != nil {
		return fmt.Errorf("verify quadlet unit %s: %w", unit, err)
	}
	if managed {
		return fmt.Errorf("systemd unit %s: %w", unit, common.ErrContainerQuadletManaged)
	}
	return nil
}

func (s *Service) quadletManaged(ctx context.Context, rt podman.Runtime, unit string, availability types.PodmanSystemdAvailability) (bool, error) {
	if availability.Available {
		status, err := rt.Systemd.UnitStatus(ctx, unit)
		if errors.Is(err, common.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return status.LoadState == "loaded", nil
	}
	if !podman.DetectFeatures(rt.Version.Version, false).QuadletsSupported {
		return true, nil
	}

	installed, err := s.quadlets.List(ctx, nil)
	if err != nil {
		return false, err
	}
	name, instance, templated := strings.Cut(unit, "@")
	return slices.ContainsFunc(installed, func(quadlet types.QuadletDetail) bool {
		return quadlet.UnitName == unit || (templated && quadlet.UnitName == name+"@"+path.Ext(instance))
	}), nil
}

func (s *Service) AutoUpdate(ctx context.Context, opts types.PodmanAutoUpdateOptions) (types.PodmanAutoUpdateResult, error) {
	rt, err := s.detect(ctx)
	if err != nil {
		return types.PodmanAutoUpdateResult{}, err
	}

	availability := rt.Systemd.Availability(ctx)
	switch podman.DetectFeatures(rt.Version.Version, availability.Available).AutoUpdateMode {
	case types.PodmanAutoUpdateModeREST:
		result, updateErr := rt.Client.AutoUpdate(ctx, opts)
		if updateErr != nil {
			return types.PodmanAutoUpdateResult{}, updateErr
		}
		if !opts.DryRun {
			entries := make([]notifications.ContainerUpdateBatchEntry, 0, len(result.Reports))
			for _, report := range result.Reports {
				if report.Updated == "true" {
					entries = append(entries, notifications.ContainerUpdateBatchEntry{
						ContainerName: report.ContainerName,
						ImageRef:      report.ImageName,
					})
				}
			}
			notifyCtx, cancelNotify := context.WithTimeout(context.WithoutCancel(ctx), timeouts.DefaultHTTPClient)
			defer cancelNotify()
			if notifyErr := s.config.NotifyUpdates(notifyCtx, entries); notifyErr != nil {
				slog.WarnContext(ctx, "Could not send Podman auto-update notification", "error", notifyErr)
			}
		}
		return result, nil
	case types.PodmanAutoUpdateModeSystemd:
		if opts.DryRun {
			return types.PodmanAutoUpdateResult{}, common.Classify(common.ErrBadRequest, errors.New("auto-update dry run requires Podman 6.2 or later"))
		}
		if len(opts.Filters) > 0 || opts.Rollback != nil || opts.TLSVerify != nil || opts.Authfile != "" {
			return types.PodmanAutoUpdateResult{}, common.Classify(common.ErrBadRequest, errors.New("auto-update filters, rollback, TLS verification and authfile options require Podman 6.2 or later"))
		}
		startErr := rt.Systemd.Start(ctx, autoUpdateUnit)
		if startErr != nil && !errors.Is(startErr, common.ErrConflict) {
			return types.PodmanAutoUpdateResult{}, startErr
		}
		unit, statusErr := rt.Systemd.UnitStatus(ctx, autoUpdateUnit)
		for statusErr == nil && unit.ActiveState == "activating" {
			select {
			case <-ctx.Done():
				return types.PodmanAutoUpdateResult{}, ctx.Err()
			case <-time.After(autoUpdatePollInterval):
			}
			unit, statusErr = rt.Systemd.UnitStatus(ctx, autoUpdateUnit)
		}
		if statusErr != nil {
			return types.PodmanAutoUpdateResult{}, statusErr
		}
		return types.PodmanAutoUpdateResult{
			Mode:    types.PodmanAutoUpdateModeSystemd,
			Reports: []types.PodmanAutoUpdateReport{},
			Errors:  kit.Ternary(unit.ActiveState == "failed" || startErr != nil, []string{autoUpdateUnit + " failed: " + unit.SubState}, []string{}),
			Unit:    &unit,
		}, nil
	default:
		return types.PodmanAutoUpdateResult{}, common.Classify(common.ErrConflict, fmt.Errorf("podman auto-update is unavailable: %s", cmp.Or(availability.Reason, "systemd is not reachable")))
	}
}

func (s *detector) detect(ctx context.Context) (podman.Runtime, error) {
	result, err := s.detectWithInfo(ctx)
	return result.runtime, err
}

func (s *detector) detectWithInfo(ctx context.Context) (detection, error) {
	host, err := s.config.Host()
	if err != nil {
		return detection{}, err
	}
	s.mu.Lock()
	if s.cachedHost == host && time.Since(s.cachedAt) < detectionTTL {
		cached := s.cached
		s.mu.Unlock()
		return detection{runtime: cached}, nil
	}

	// Join the flight before unlocking so a refresh cannot finish between the miss and registration.
	results := s.flight.DoChan(host, func() (any, error) {
		probeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.config.ProbeTimeout())
		defer cancel()
		return s.probe(probeCtx, host)
	})
	s.mu.Unlock()

	select {
	case <-ctx.Done():
		return detection{}, ctx.Err()
	case result := <-results:
		if result.Err != nil {
			return detection{}, result.Err
		}
		detected, ok := result.Val.(detection)
		if !ok {
			return detection{}, errors.New("unexpected Podman detection result")
		}
		return detected, nil
	}
}

func (s *detector) probe(ctx context.Context, host string) (detection, error) {
	engine, err := s.config.Engine(ctx)
	if err != nil {
		return detection{}, err
	}
	if engine.Name != "podman" {
		return detection{}, common.ErrPodmanNotDetected
	}
	s.mu.Lock()
	if s.conn == nil || s.conn.host != host {
		client, clientErr := podman.NewClient(host)
		s.conn = &hostClient{
			err:    clientErr,
			client: client,
			host:   host,
		}
	}
	conn := s.conn
	s.mu.Unlock()
	if conn.err != nil {
		return detection{}, fmt.Errorf("%w: %w", common.ErrPodmanAPIUnavailable, conn.err)
	}

	version, err := conn.client.Version(ctx)
	if err != nil {
		return detection{}, fmt.Errorf("%w: %w", common.ErrPodmanAPIUnavailable, err)
	}
	info, err := conn.client.Info(ctx)
	if err != nil {
		return detection{}, fmt.Errorf("%w: %w", common.ErrPodmanAPIUnavailable, err)
	}

	rt := podman.Runtime{
		Client:   conn.client,
		Version:  version,
		Rootless: info.Host.Security.Rootless,
		Local:    strings.HasPrefix(host, "unix://"),
		Systemd:  s.config.NewSystemd(info.Host.Security.Rootless),
	}
	s.mu.Lock()
	s.cached, s.cachedAt, s.cachedHost = rt, time.Now(), host
	s.mu.Unlock()
	return detection{info: &info, runtime: rt}, nil
}

func (s *detector) quadletRuntime(ctx context.Context) (quadlets.Runtime, error) {
	rt, err := s.detect(ctx)
	if err != nil {
		return quadlets.Runtime{}, err
	}

	features := podman.DetectFeatures(rt.Version.Version, false)
	if !features.QuadletsSupported {
		return quadlets.Runtime{}, common.Classify(common.ErrBadRequest, fmt.Errorf("quadlet management requires Podman 5.8 or later; this host runs %s", rt.Version.Version))
	}
	return quadlets.Runtime{
		Client:        rt.Client,
		Systemd:       rt.Systemd,
		AppsSupported: features.QuadletAppsSupported,
		Version:       rt.Version.Version,
		Rootless:      rt.Rootless,
		Local:         rt.Local,
	}, nil
}
