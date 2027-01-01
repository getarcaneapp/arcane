package swarm

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.uber.org/fx"
	"golang.org/x/sync/errgroup"

	mobySwarm "github.com/moby/moby/api/types/swarm"
	mobySystem "github.com/moby/moby/api/types/system"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/concurrency"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	imageInternal "getarcane.dev/arcane/v3/internal/image"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	registryInternal "getarcane.dev/arcane/v3/internal/registry"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/internal/swarm/children/configs"
	"getarcane.dev/arcane/v3/internal/swarm/children/nodes"
	"getarcane.dev/arcane/v3/internal/swarm/children/secrets"
	"getarcane.dev/arcane/v3/internal/swarm/children/services"
	"getarcane.dev/arcane/v3/internal/swarm/children/stacks"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/jsonx"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

type (
	SwarmService struct {
		dockerService      *dockerInternal.DockerClientService
		kvService          *kvInternal.KVService
		environmentService *environmentInternal.EnvironmentService
		tunnels            *agent.TunnelRegistry

		services *services.Service
		nodes    *nodes.Service
		stacks   *stacks.Service
		configs  *configs.Service
		secrets  *secrets.Service
	}

	ClusterManager struct {
		EnvironmentID string
		NodeID        string
	}

	EnrollNodeAgentParams struct {
		EnrollmentRequestHash *string
		SwarmManagerNodeID    *string
		ParentEnvironmentID   string
		NodeID                string
	}

	SwarmServiceParams struct {
		fx.In

		DockerService      *dockerInternal.DockerClientService
		SettingsService    *settingsInternal.SettingsService
		KVService          *kvInternal.KVService
		RegistryService    *registryInternal.ContainerRegistryService
		ImageService       *imageInternal.ImageService
		EnvironmentService *environmentInternal.EnvironmentService
		Tunnels            *agent.TunnelRegistry
	}

	taskListReads struct {
		services mobyClient.ServiceListResult
		nodes    mobyClient.NodeListResult
		tasks    mobyClient.TaskListResult
	}
)

const (
	KVKeySwarmEnabled          = "swarm.enabled"
	defaultSwarmListenAddr     = "0.0.0.0:2377"
	clusterProbeTimeout        = 5 * time.Second
	swarmMetricsCollectTimeout = 15 * time.Second
)

var (
	ErrClusterManagerUnreachable = common.Classify(common.ErrUnavailable, errors.New("a swarm manager agent is unreachable; retry enrollment"))

	taskPagination = pagination.Config[types.SwarmTaskSummary]{
		SearchAccessors: []pagination.SearchAccessor[types.SwarmTaskSummary]{
			func(task types.SwarmTaskSummary) (string, error) { return task.Name, nil },
			func(task types.SwarmTaskSummary) (string, error) { return task.ServiceName, nil },
			func(task types.SwarmTaskSummary) (string, error) { return task.NodeName, nil },
			func(task types.SwarmTaskSummary) (string, error) { return task.ID, nil },
			func(task types.SwarmTaskSummary) (string, error) { return task.CurrentState, nil },
		},
		SortBindings: []pagination.SortBinding[types.SwarmTaskSummary]{
			{Key: "service", Fn: func(a, b types.SwarmTaskSummary) int { return strings.Compare(a.ServiceName, b.ServiceName) }},
			{Key: "name", Fn: func(a, b types.SwarmTaskSummary) int { return strings.Compare(a.Name, b.Name) }},
			{Key: "node", Fn: func(a, b types.SwarmTaskSummary) int { return strings.Compare(a.NodeName, b.NodeName) }},
			{Key: "nodeName", Fn: func(a, b types.SwarmTaskSummary) int { return strings.Compare(a.NodeName, b.NodeName) }},
			{Key: "state", Fn: func(a, b types.SwarmTaskSummary) int { return strings.Compare(a.CurrentState, b.CurrentState) }},
			{Key: "currentState", Fn: func(a, b types.SwarmTaskSummary) int { return strings.Compare(a.CurrentState, b.CurrentState) }},
			{Key: "desiredState", Fn: func(a, b types.SwarmTaskSummary) int { return strings.Compare(a.DesiredState, b.DesiredState) }},
			{Key: "created", Fn: func(a, b types.SwarmTaskSummary) int { return a.CreatedAt.Compare(b.CreatedAt) }},
			{Key: "updated", Fn: func(a, b types.SwarmTaskSummary) int { return a.UpdatedAt.Compare(b.UpdatedAt) }},
		},
	}
)

func NewSwarmService(p SwarmServiceParams) *SwarmService {
	s := &SwarmService{
		dockerService:      p.DockerService,
		kvService:          p.KVService,
		environmentService: p.EnvironmentService,
		tunnels:            p.Tunnels,
	}

	s.services = services.NewService(services.ServiceParams{
		DockerService: p.DockerService,
		EnsureManager: s.ensureSwarmManager,
		ListTasks:     s.listTasksPaginatedWithFilters,
		RegistryAuth:  p.RegistryService.GetRegistryAuthForImage,
	})
	s.nodes = nodes.NewService(nodes.ServiceParams{
		DockerService:      p.DockerService,
		EnsureManager:      s.ensureSwarmManager,
		ListTasks:          s.listTasksPaginatedWithFilters,
		LocalJoinTokens:    s.GetSwarmJoinTokens,
		EnvironmentService: p.EnvironmentService,
		Tunnels:            p.Tunnels,
	})
	s.stacks = stacks.NewService(stacks.ServiceParams{
		DockerService:    p.DockerService,
		EnsureManager:    s.ensureSwarmManager,
		ListTasks:        s.listTasksPaginatedWithFilters,
		PaginateServices: s.services.PaginateSummaries,
		ForceUpdate:      s.services.ForceUpdateService,
		RegistryAuth:     p.RegistryService.GetRegistryAuthForImage,
		UpdateInfoByRefs: p.ImageService.GetUpdateInfoByImageRefs,
		SettingsService:  p.SettingsService,
	})
	s.configs = configs.NewService(p.DockerService, s.ensureSwarmManager)
	s.secrets = secrets.NewService(p.DockerService, s.ensureSwarmManager)
	return s
}

func (s *SwarmService) DeployStack(ctx context.Context, environmentID string, req types.SwarmStackDeployRequest) (*composeTypes.Project, error) {
	return s.stacks.DeployStack(ctx, environmentID, req)
}

func (s *SwarmService) GitOpsStackState(ctx context.Context, environmentID, stackName string) (string, map[string]types.SwarmServiceSummary, error) {
	dir, stackServices, err := s.stacks.StackState(ctx, environmentID, stackName)
	if err != nil {
		return dir, nil, err
	}
	byName := make(map[string]types.SwarmServiceSummary, len(stackServices))
	for _, service := range stackServices {
		name := strings.TrimPrefix(service.Spec.Name, stackName+"_")
		byName[name] = types.NewSwarmServiceSummary(service, nil, nil)
	}
	return dir, byName, nil
}

func (s *SwarmService) RemoveStack(ctx context.Context, environmentID, stackName string) error {
	return s.stacks.RemoveStack(ctx, environmentID, stackName)
}

func (s *SwarmService) EnrollNodeAgent(ctx context.Context, p EnrollNodeAgentParams) (*types.AgentEnrollResponse, error) {
	return s.nodes.EnrollNodeAgent(ctx, nodes.EnrollNodeAgentParams{
		ParentEnvironmentID:   p.ParentEnvironmentID,
		SwarmManagerNodeID:    p.SwarmManagerNodeID,
		NodeID:                p.NodeID,
		EnrollmentRequestHash: p.EnrollmentRequestHash,
	})
}

func (s *SwarmService) FindClusterManagerEnvironment(ctx context.Context, clusterID string, managerIDs []string) (*ClusterManager, error) {
	matches := func(status types.SwarmRuntimeStatus) bool {
		if len(managerIDs) > 0 {
			return status.ManagerNodeID != "" && slices.Contains(managerIDs, status.ManagerNodeID) && (clusterID == "" || status.ClusterID == clusterID)
		}
		return clusterID != "" && status.ClusterID == clusterID
	}
	local, err := s.GetStatus(ctx)
	if err != nil {
		return nil, err
	}
	if matches(local) {
		return &ClusterManager{EnvironmentID: types.LocalDockerEnvironmentID, NodeID: local.ManagerNodeID}, nil
	}

	remotes, err := s.environmentService.ListActiveRemoteEnvironments(ctx)
	if err != nil {
		return nil, err
	}
	// A paired manager whose tunnel is down must make its workers retry, not enroll standalone.
	pairedOffline := false
	remotes = slices.DeleteFunc(remotes, func(env database.Environment) bool {
		if len(managerIDs) > 0 && !slices.Contains(managerIDs, kit.FromPtr(env.PairedSwarmManagerID)) {
			return true
		}
		if s.tunnels.Active(env.ID).IsPresent() {
			return false
		}
		pairedOffline = pairedOffline || len(managerIDs) > 0
		return true
	})
	statuses := make([]types.SwarmRuntimeStatus, len(remotes))
	probeErrs := make([]error, len(remotes))
	var probes errgroup.Group
	for index, env := range remotes {
		probes.Go(func() (workerErr error) {
			defer concurrency.RecoverToError(&workerErr, "swarm cluster probe")
			probeCtx, cancel := context.WithTimeout(ctx, clusterProbeTimeout)
			defer cancel()
			var remote types.ApiResponse[types.SwarmRuntimeStatus]
			probeErr := s.environmentService.ProxyJSONRequest(probeCtx, env.ID, http.MethodGet, "/api/agents/0/swarm/status", nil, &remote)
			statusErr, rejected := errors.AsType[*agent.StatusError](probeErr)
			probeErrs[index] = kit.Ternary(rejected && statusErr.StatusCode < http.StatusInternalServerError, nil, probeErr)
			if probeErr == nil && remote.Success && (len(managerIDs) == 0 || remote.Data.ManagerNodeID == kit.FromPtr(env.PairedSwarmManagerID)) {
				statuses[index] = remote.Data
			}
			return nil
		})
	}
	if waitErr := probes.Wait(); waitErr != nil {
		return nil, waitErr
	}
	if index := slices.IndexFunc(statuses, matches); index >= 0 {
		if len(managerIDs) > 0 {
			return &ClusterManager{EnvironmentID: remotes[index].ID, NodeID: statuses[index].ManagerNodeID}, nil
		}
		parentID := kit.FromPtr(remotes[index].ParentEnvironmentID)
		return &ClusterManager{
			EnvironmentID: kit.Ternary(parentID == types.LocalDockerEnvironmentID || s.tunnels.Active(parentID).IsPresent(), parentID, remotes[index].ID),
			NodeID:        statuses[index].ManagerNodeID,
		}, nil
	}
	if probeErr := errors.Join(probeErrs...); probeErr != nil {
		slog.WarnContext(ctx, "Could not reach every environment while matching a swarm cluster", "clusterId", clusterID, "error", probeErr)
		return nil, ErrClusterManagerUnreachable
	}
	if pairedOffline {
		return nil, ErrClusterManagerUnreachable
	}
	return nil, nil
}

func (s *SwarmService) StreamServiceLogs(ctx context.Context, serviceID string, logsChan chan<- string, opts types.LogStreamOptions) error {
	return s.services.StreamServiceLogs(ctx, serviceID, logsChan, opts)
}

func (s *SwarmService) InspectService(ctx context.Context, serviceID string) (mobySwarm.Service, error) {
	return s.services.InspectService(ctx, serviceID)
}

func (s *SwarmService) UpdateServiceImage(ctx context.Context, service mobySwarm.Service, image string) (*types.SwarmServiceUpdateResponse, error) {
	return s.services.UpdateServiceImage(ctx, service, image)
}

func (s *SwarmService) ServiceTaskNames(ctx context.Context, serviceID string) (map[string]string, error) {
	filters := make(mobyClient.Filters).Add("service", serviceID)
	tasks, _, err := s.listTasksPaginatedWithFilters(ctx, filters, pagination.QueryParams{Params: pagination.Params{Limit: -1}})
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(tasks))
	for _, task := range tasks {
		slot := kit.Ternary(task.Slot == 0, "", "."+strconv.Itoa(task.Slot))
		names[task.ID] = task.ServiceName + slot + "@" + task.NodeName
	}
	return names, nil
}

func (s *SwarmService) IsEnabled(ctx context.Context) (bool, error) {
	enabled, err := s.kvService.GetTyped(ctx, KVKeySwarmEnabled, false, strconv.ParseBool)
	if err != nil {
		return false, fmt.Errorf("failed to read swarm enabled state: %w", err)
	}

	return enabled, nil
}

func (s *SwarmService) GetStatus(ctx context.Context) (types.SwarmRuntimeStatus, error) {
	enabled, err := s.IsEnabled(ctx)
	if err != nil {
		return types.SwarmRuntimeStatus{Enabled: enabled}, err
	}
	info, err := s.getDockerInfo(ctx)
	if err != nil {
		slog.DebugContext(ctx, "Using stored swarm state", "error", err)
		return types.SwarmRuntimeStatus{Enabled: enabled}, nil
	}
	return types.SwarmRuntimeStatus{
		Enabled:       info.Swarm.LocalNodeState == mobySwarm.LocalNodeStateActive && strings.TrimSpace(info.Swarm.NodeID) != "",
		ClusterID:     kit.FromPtr(info.Swarm.Cluster).ID,
		ManagerNodeID: kit.Ternary(info.Swarm.ControlAvailable, info.Swarm.NodeID, ""),
		Locked:        info.Swarm.LocalNodeState == mobySwarm.LocalNodeStateLocked,
	}, nil
}

func (s *SwarmService) AggregateStatus(ctx context.Context) (types.ApiResponse[types.SwarmRuntimeStatus], error) {
	return httpx.CollectEnvironmentData(ctx, nil, func(environments []types.EnvironmentData[types.SwarmRuntimeStatus]) types.SwarmRuntimeStatus {
		return types.SwarmRuntimeStatus{
			Enabled: slices.ContainsFunc(environments, func(environment types.EnvironmentData[types.SwarmRuntimeStatus]) bool {
				return environment.Data.Enabled
			}),
			Locked: slices.ContainsFunc(environments, func(environment types.EnvironmentData[types.SwarmRuntimeStatus]) bool {
				return environment.Data.Locked
			}),
		}
	})
}

func (s *SwarmService) ListTasksPaginated(ctx context.Context, params pagination.QueryParams) ([]types.SwarmTaskSummary, pagination.Response, error) {
	if err := s.ensureSwarmManager(ctx); err != nil {
		return nil, pagination.Response{}, err
	}

	return s.listTasksPaginatedWithFilters(ctx, nil, params)
}

func (s *SwarmService) GetSwarmInfo(ctx context.Context) (*types.SwarmInfo, error) {
	if err := s.ensureSwarmManager(ctx); err != nil {
		return nil, err
	}

	infoResult, err := s.dockerService.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.SwarmInspectResult, error) {
		return dockerClient.SwarmInspect(ctx, mobyClient.SwarmInspectOptions{})
	})
	if err != nil {
		return nil, fmt.Errorf("failed to inspect swarm: %w", err)
	}

	return new(types.NewSwarmInfo(infoResult.Swarm)), nil
}

func (s *SwarmService) InitSwarm(ctx context.Context, environmentID string, req types.SwarmInitRequest) (*types.SwarmInitResponse, error) {
	if environmentID != types.LocalDockerEnvironmentID {
		env, response, err := s.nodes.RemoteAction[types.SwarmInitResponse](ctx, environmentID, "init", req)
		if err != nil {
			return nil, err
		}
		if response.NodeID == "" {
			return nil, errors.New("swarm initialization returned no manager node ID")
		}
		if recordErr := s.environmentService.RecordSwarmRole(ctx, env, response.NodeID); recordErr != nil {
			return nil, recordErr
		}
		return &response, nil
	}
	if !req.ForceNewCluster {
		if err := s.ensureSwarmInactive(ctx); err != nil {
			return nil, err
		}
	}
	spec, err := decodeSwarmSpec(req.Spec)
	if err != nil {
		return nil, err
	}

	spec.EncryptionConfig.AutoLockManagers = spec.EncryptionConfig.AutoLockManagers || req.AutoLockManagers

	defaultAddrPool := make([]netip.Prefix, 0, len(req.DefaultAddrPool))
	for _, raw := range req.DefaultAddrPool {
		prefix, parsePrefixErr := netip.ParsePrefix(raw)
		if parsePrefixErr != nil {
			return nil, common.Classify(common.ErrBadRequest, fmt.Errorf("failed to parse default address pool %q: %w", raw, parsePrefixErr))
		}
		defaultAddrPool = append(defaultAddrPool, prefix.Masked())
	}

	initResult, err := s.dockerService.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.SwarmInitResult, error) {
		return dockerClient.SwarmInit(ctx, mobyClient.SwarmInitOptions{
			ListenAddr:      cmp.Or(strings.TrimSpace(req.ListenAddr), defaultSwarmListenAddr),
			AdvertiseAddr:   req.AdvertiseAddr,
			DataPathAddr:    req.DataPathAddr,
			DataPathPort:    req.DataPathPort,
			ForceNewCluster: req.ForceNewCluster,
			Spec:            spec,
			Availability:    req.Availability,
			DefaultAddrPool: defaultAddrPool,
			SubnetSize:      req.SubnetSize,
		})
	})
	if err != nil {
		return nil, fmt.Errorf("failed to initialize swarm: %w", err)
	}

	s.persistSwarmEnabledState(ctx, true)

	return &types.SwarmInitResponse{NodeID: initResult.NodeID}, nil
}

func (s *SwarmService) JoinSwarm(ctx context.Context, environmentID string, req types.SwarmJoinRequest) error {
	if environmentID != types.LocalDockerEnvironmentID {
		env, _, err := s.nodes.RemoteAction[types.MessageResponse](ctx, environmentID, "join", req)
		if err != nil {
			return err
		}
		_, verifyErr := s.nodes.VerifyJoin(ctx, env, "", "")
		return verifyErr
	}
	if err := s.ensureSwarmInactive(ctx); err != nil {
		return err
	}
	if _, swarmJoinErr := s.dockerService.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.SwarmJoinResult, error) {
		return dockerClient.SwarmJoin(ctx, mobyClient.SwarmJoinOptions{
			ListenAddr:    cmp.Or(strings.TrimSpace(req.ListenAddr), defaultSwarmListenAddr),
			AdvertiseAddr: req.AdvertiseAddr,
			DataPathAddr:  req.DataPathAddr,
			RemoteAddrs:   req.RemoteAddrs,
			JoinToken:     req.JoinToken,
			Availability:  req.Availability,
		})
	}); swarmJoinErr != nil {
		return fmt.Errorf("failed to join swarm: %w", swarmJoinErr)
	}

	s.persistSwarmEnabledState(ctx, true)

	return nil
}

func (s *SwarmService) LeaveSwarm(ctx context.Context, environmentID string, req types.SwarmLeaveRequest) error {
	if environmentID != types.LocalDockerEnvironmentID {
		env, _, err := s.nodes.RemoteAction[types.MessageResponse](ctx, environmentID, "leave", req)
		if err != nil {
			return err
		}
		return s.environmentService.RecordSwarmRole(ctx, env, "")
	}
	if _, err := s.ensureSwarmActive(ctx); err != nil && (!req.Force || !errors.Is(err, common.ErrSwarmLocked)) {
		return err
	}

	if _, swarmLeaveErr := s.dockerService.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.SwarmLeaveResult, error) {
		return dockerClient.SwarmLeave(ctx, mobyClient.SwarmLeaveOptions{Force: req.Force})
	}); swarmLeaveErr != nil {
		return fmt.Errorf("failed to leave swarm: %w", swarmLeaveErr)
	}

	s.persistSwarmEnabledState(ctx, false)

	return nil
}

func (s *SwarmService) UnlockSwarm(ctx context.Context, req types.SwarmUnlockRequest) error {
	info, err := s.getDockerInfo(ctx)
	if err != nil {
		return err
	}

	if info.Swarm.LocalNodeState != mobySwarm.LocalNodeStateLocked && info.Swarm.LocalNodeState != mobySwarm.LocalNodeStateActive {
		return common.Classify(common.ErrSwarmNotEnabled, errors.New("Swarm mode is not enabled")) //nolint:staticcheck // Preserve the existing error message.
	}

	if _, swarmUnlockErr := s.dockerService.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.SwarmUnlockResult, error) {
		return dockerClient.SwarmUnlock(ctx, mobyClient.SwarmUnlockOptions{Key: req.Key})
	}); swarmUnlockErr != nil {
		return fmt.Errorf("failed to unlock swarm: %w", swarmUnlockErr)
	}

	s.persistSwarmEnabledState(ctx, true)

	return nil
}

func (s *SwarmService) GetSwarmUnlockKey(ctx context.Context) (*types.SwarmUnlockKeyResponse, error) {
	if err := s.ensureSwarmManager(ctx); err != nil {
		return nil, err
	}

	unlockResult, err := s.dockerService.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.SwarmGetUnlockKeyResult, error) {
		return dockerClient.SwarmGetUnlockKey(ctx)
	})
	if err != nil {
		return nil, fmt.Errorf("failed to get swarm unlock key: %w", err)
	}

	return &types.SwarmUnlockKeyResponse{UnlockKey: unlockResult.Key}, nil
}

func (s *SwarmService) GetSwarmJoinTokens(ctx context.Context) (*types.SwarmJoinTokensResponse, error) {
	if err := s.ensureSwarmManager(ctx); err != nil {
		return nil, err
	}

	infoResult, err := s.dockerService.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.SwarmInspectResult, error) {
		return dockerClient.SwarmInspect(ctx, mobyClient.SwarmInspectOptions{})
	})
	if err != nil {
		return nil, fmt.Errorf("failed to inspect swarm: %w", err)
	}

	return &types.SwarmJoinTokensResponse{
		Worker:  infoResult.Swarm.JoinTokens.Worker,
		Manager: infoResult.Swarm.JoinTokens.Manager,
	}, nil
}

func (s *SwarmService) RotateSwarmJoinTokens(ctx context.Context, req types.SwarmRotateJoinTokensRequest) error {
	if err := s.ensureSwarmManager(ctx); err != nil {
		return err
	}

	infoResult, err := s.dockerService.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.SwarmInspectResult, error) {
		return dockerClient.SwarmInspect(ctx, mobyClient.SwarmInspectOptions{})
	})
	if err != nil {
		return fmt.Errorf("failed to inspect swarm: %w", err)
	}

	rotateWorker := req.RotateWorkerToken
	rotateManager := req.RotateManagerToken
	if !rotateWorker && !rotateManager {
		rotateWorker = true
		rotateManager = true
	}

	if _, swarmUpdateErr := s.dockerService.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.SwarmUpdateResult, error) {
		return dockerClient.SwarmUpdate(ctx, mobyClient.SwarmUpdateOptions{
			Version:            infoResult.Swarm.Version,
			Spec:               infoResult.Swarm.Spec,
			RotateWorkerToken:  rotateWorker,
			RotateManagerToken: rotateManager,
		})
	}); swarmUpdateErr != nil {
		return fmt.Errorf("failed to rotate swarm join tokens: %w", swarmUpdateErr)
	}

	return nil
}

func (s *SwarmService) UpdateSwarmSpec(ctx context.Context, req types.SwarmUpdateRequest) error {
	if err := s.ensureSwarmManager(ctx); err != nil {
		return err
	}

	version := req.Version
	if version == 0 {
		infoResult, swarmInspectErr := s.dockerService.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.SwarmInspectResult, error) {
			return dockerClient.SwarmInspect(ctx, mobyClient.SwarmInspectOptions{})
		})
		if swarmInspectErr != nil {
			return fmt.Errorf("failed to inspect swarm: %w", swarmInspectErr)
		}
		version = infoResult.Swarm.Version.Index
	}

	spec, err := decodeSwarmSpec(req.Spec)
	if err != nil {
		return err
	}

	if _, swarmUpdateErr := s.dockerService.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.SwarmUpdateResult, error) {
		return dockerClient.SwarmUpdate(ctx, mobyClient.SwarmUpdateOptions{
			Version:                mobySwarm.Version{Index: version},
			Spec:                   spec,
			RotateWorkerToken:      req.RotateWorkerToken,
			RotateManagerToken:     req.RotateManagerToken,
			RotateManagerUnlockKey: req.RotateManagerUnlockKey,
		})
	}); swarmUpdateErr != nil {
		return fmt.Errorf("failed to update swarm spec: %w", swarmUpdateErr)
	}

	return nil
}

func (s *SwarmService) listTasksPaginatedWithFilters(ctx context.Context, filters mobyClient.Filters, params pagination.QueryParams) ([]types.SwarmTaskSummary, pagination.Response, error) {
	if filters == nil {
		filters = make(mobyClient.Filters)
	}
	reads := taskListReads{}
	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() (workerErr error) {
		defer concurrency.RecoverToError(&workerErr, "swarm worker")

		reads.services, workerErr = s.dockerService.Call(groupCtx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ServiceListResult, error) {
			return dockerClient.ServiceList(ctx, mobyClient.ServiceListOptions{})
		})
		if workerErr != nil {
			return fmt.Errorf("failed to list swarm services: %w", workerErr)
		}
		return nil
	})
	group.Go(func() (workerErr error) {
		defer concurrency.RecoverToError(&workerErr, "swarm worker")

		reads.nodes, workerErr = s.dockerService.Call(groupCtx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.NodeListResult, error) {
			return dockerClient.NodeList(ctx, mobyClient.NodeListOptions{})
		})
		if workerErr != nil {
			return fmt.Errorf("failed to list swarm nodes: %w", workerErr)
		}
		return nil
	})
	group.Go(func() (workerErr error) {
		defer concurrency.RecoverToError(&workerErr, "swarm worker")

		reads.tasks, workerErr = s.dockerService.Call(groupCtx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.TaskListResult, error) {
			return dockerClient.TaskList(ctx, mobyClient.TaskListOptions{Filters: filters})
		})
		if workerErr != nil {
			return fmt.Errorf("failed to list swarm tasks: %w", workerErr)
		}
		return nil
	})
	if err := group.Wait(); err != nil {
		return nil, pagination.Response{}, err
	}

	serviceNameByID := make(map[string]string, len(reads.services.Items))
	for _, service := range reads.services.Items {
		serviceNameByID[service.ID] = service.Spec.Name
	}

	nodeNameByID := make(map[string]string, len(reads.nodes.Items))
	for _, node := range reads.nodes.Items {
		nodeNameByID[node.ID] = node.Description.Hostname
	}

	items := make([]types.SwarmTaskSummary, 0, len(reads.tasks.Items))
	for _, task := range reads.tasks.Items {
		items = append(items, types.NewSwarmTaskSummary(task, serviceNameByID[task.ServiceID], nodeNameByID[task.NodeID]))
	}

	result := taskPagination.SearchOrderAndPaginate(items, params)
	paginationResp := pagination.BuildResponse(result.TotalCount, result.TotalAvailable, params)
	return result.Items, paginationResp, nil
}

func decodeSwarmSpec(raw jsontext.Value) (mobySwarm.Spec, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return mobySwarm.Spec{}, errors.New("swarm spec is required")
	}

	var spec mobySwarm.Spec
	// Docker encodes durations as integer nanoseconds.
	if err := json.Unmarshal(trimmed, &spec, jsonx.DurationNano); err != nil {
		return mobySwarm.Spec{}, common.Classify(common.ErrBadRequest, fmt.Errorf("failed to parse swarm spec: %w", err))
	}

	if spec.Labels == nil {
		spec.Labels = map[string]string{}
	}

	return spec, nil
}

func (s *SwarmService) ensureSwarmManager(ctx context.Context) error {
	status, err := s.ensureSwarmActive(ctx)
	if err != nil {
		return err
	}
	if !status.ControlAvailable {
		return common.Classify(common.ErrSwarmManagerRequired, errors.New("Swarm manager access required")) //nolint:staticcheck // Preserve the existing error message.
	}

	return nil
}

func (s *SwarmService) ensureSwarmActive(ctx context.Context) (mobyClient.SwarmStatus, error) {
	ping, pingErr := s.dockerService.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.PingResult, error) {
		return dockerClient.Ping(ctx, mobyClient.PingOptions{})
	})
	status := ping.SwarmStatus
	if pingErr != nil || status == nil {
		info, err := s.getDockerInfo(ctx)
		if err != nil {
			return mobyClient.SwarmStatus{}, err
		}
		status = &mobyClient.SwarmStatus{
			NodeState:        info.Swarm.LocalNodeState,
			ControlAvailable: info.Swarm.ControlAvailable,
		}
	}
	if status.NodeState == mobySwarm.LocalNodeStateLocked {
		return mobyClient.SwarmStatus{}, common.ErrSwarmLocked
	}
	if status.NodeState != mobySwarm.LocalNodeStateActive {
		return mobyClient.SwarmStatus{}, common.Classify(common.ErrSwarmNotEnabled, errors.New("Swarm mode is not enabled")) //nolint:staticcheck // Preserve the existing error message.
	}
	return *status, nil
}

func (s *SwarmService) ensureSwarmInactive(ctx context.Context) error {
	info, err := s.getDockerInfo(ctx)
	if err != nil {
		return err
	}
	switch info.Swarm.LocalNodeState {
	case mobySwarm.LocalNodeStateActive, mobySwarm.LocalNodeStatePending, mobySwarm.LocalNodeStateLocked:
		return common.Classify(common.ErrConflict, errors.New("this node is already part of a swarm"))
	default:
		return nil
	}
}

func (s *SwarmService) getDockerInfo(ctx context.Context) (mobySystem.Info, error) {
	infoResult, err := s.dockerService.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.SystemInfoResult, error) {
		return dockerClient.Info(ctx, mobyClient.InfoOptions{})
	})
	if err != nil {
		return mobySystem.Info{}, fmt.Errorf("failed to get Docker info: %w", err)
	}

	return infoResult.Info, nil
}

func (s *SwarmService) SyncSwarmEnabledState(ctx context.Context) error {
	info, err := s.getDockerInfo(ctx)
	if err != nil {
		return err
	}

	enabled := info.Swarm.LocalNodeState == mobySwarm.LocalNodeStateActive && strings.TrimSpace(info.Swarm.NodeID) != ""

	if setBoolErr := s.kvService.Set(ctx, KVKeySwarmEnabled, strconv.FormatBool(enabled)); setBoolErr != nil {
		return fmt.Errorf("persist swarm enabled state: %w", setBoolErr)
	}

	return nil
}

func (s *SwarmService) persistSwarmEnabledState(ctx context.Context, enabled bool) {
	if err := s.kvService.Set(ctx, KVKeySwarmEnabled, strconv.FormatBool(enabled)); err != nil {
		slog.WarnContext(ctx, "Failed to persist swarm enabled state", "enabled", enabled, "error", err)
	}
}

func (s *SwarmService) ObserveMetrics(meter metric.Meter) error {
	swarmNodes, nodesErr := meter.Int64ObservableGauge("arcane.docker.swarm.nodes",
		metric.WithDescription("Swarm nodes by role and state, reported by swarm managers"), metric.WithUnit("{node}"))
	swarmServices, servicesErr := meter.Int64ObservableGauge("arcane.docker.swarm.services",
		metric.WithDescription("Swarm services, reported by swarm managers"), metric.WithUnit("{service}"))
	swarmTasks, tasksErr := meter.Int64ObservableGauge("arcane.docker.swarm.service.tasks",
		metric.WithDescription("Running and desired tasks per swarm service, reported by swarm managers"), metric.WithUnit("{task}"))
	if err := errors.Join(nodesErr, servicesErr, tasksErr); err != nil {
		return err
	}

	_, err := meter.RegisterCallback(func(ctx context.Context, o metric.Observer) error {
		ctx, cancel := context.WithTimeout(ctx, swarmMetricsCollectTimeout)
		defer cancel()
		ping, err := s.dockerService.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.PingResult, error) {
			return cli.Ping(ctx, mobyClient.PingOptions{})
		})
		if err != nil || ping.SwarmStatus == nil || !ping.SwarmStatus.ControlAvailable {
			return nil
		}

		if nodes, nodeErr := s.dockerService.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.NodeListResult, error) {
			return cli.NodeList(ctx, mobyClient.NodeListOptions{})
		}); nodeErr != nil {
			slog.DebugContext(ctx, "Skipping swarm node metrics", "error", nodeErr)
		} else {
			counts := map[[2]string]int64{}
			for _, node := range nodes.Items {
				counts[[2]string{string(node.Spec.Role), string(node.Status.State)}]++
			}
			for key, n := range counts {
				o.ObserveInt64(swarmNodes, n, metric.WithAttributes(attribute.String("swarm.node.role", key[0]), attribute.String("swarm.node.state", key[1])))
			}
		}

		services, err := s.dockerService.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.ServiceListResult, error) {
			return cli.ServiceList(ctx, mobyClient.ServiceListOptions{Status: true})
		})
		if err != nil {
			slog.DebugContext(ctx, "Skipping swarm service metrics", "error", err)
			return nil
		}
		o.ObserveInt64(swarmServices, int64(len(services.Items)))
		for _, service := range services.Items {
			status := cmp.Or(service.ServiceStatus, &mobySwarm.ServiceStatus{})
			name := attribute.String("swarm.service.name", service.Spec.Name)
			o.ObserveInt64(swarmTasks, int64(status.RunningTasks), metric.WithAttributes(name, attribute.String("swarm.task.state", "running")))
			o.ObserveInt64(swarmTasks, int64(status.DesiredTasks), metric.WithAttributes(name, attribute.String("swarm.task.state", "desired")))
		}
		return nil
	}, swarmNodes, swarmServices, swarmTasks)
	return err
}
