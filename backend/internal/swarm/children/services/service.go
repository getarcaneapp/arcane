package services

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/containerd/errdefs"
	"github.com/distribution/reference"
	"golang.org/x/sync/errgroup"

	mobyNetwork "github.com/moby/moby/api/types/network"
	mobySwarm "github.com/moby/moby/api/types/swarm"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/docker"

	"getarcane.dev/arcane/v3/internal/common"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	"getarcane.dev/arcane/v3/pkg/jsonx"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

type (
	Service struct {
		docker        *dockerInternal.DockerClientService
		ensureManager func(ctx context.Context) error
		listTasks     func(ctx context.Context, filters mobyClient.Filters, params pagination.QueryParams) ([]types.SwarmTaskSummary, pagination.Response, error)
		registryAuth  func(ctx context.Context, imageRef string) (string, error)
	}

	ServiceParams struct {
		DockerService *dockerInternal.DockerClientService
		EnsureManager func(ctx context.Context) error
		ListTasks     func(ctx context.Context, filters mobyClient.Filters, params pagination.QueryParams) ([]types.SwarmTaskSummary, pagination.Response, error)
		RegistryAuth  func(ctx context.Context, imageRef string) (string, error)
	}
)

var servicePagination = pagination.Config[types.SwarmServiceSummary]{
	SearchAccessors: []pagination.SearchAccessor[types.SwarmServiceSummary]{
		func(svc types.SwarmServiceSummary) (string, error) { return svc.Name, nil },
		func(svc types.SwarmServiceSummary) (string, error) { return svc.Image, nil },
		func(svc types.SwarmServiceSummary) (string, error) { return svc.ID, nil },
		func(svc types.SwarmServiceSummary) (string, error) { return svc.StackName, nil },
		func(svc types.SwarmServiceSummary) (string, error) { return svc.Mode, nil },
		func(svc types.SwarmServiceSummary) (string, error) {
			return strings.Join(svc.Networks, " "), nil
		},
		func(svc types.SwarmServiceSummary) (string, error) {
			return strings.Join(svc.Nodes, " "), nil
		},
	},
	SortBindings: []pagination.SortBinding[types.SwarmServiceSummary]{
		{Key: "name", Fn: func(a, b types.SwarmServiceSummary) int { return strings.Compare(a.Name, b.Name) }},
		{Key: "stackName", Fn: func(a, b types.SwarmServiceSummary) int { return strings.Compare(a.StackName, b.StackName) }},
		{Key: "image", Fn: func(a, b types.SwarmServiceSummary) int { return strings.Compare(a.Image, b.Image) }},
		{Key: "mode", Fn: func(a, b types.SwarmServiceSummary) int { return strings.Compare(a.Mode, b.Mode) }},
		{Key: "replicas", Fn: func(a, b types.SwarmServiceSummary) int {
			if localCmp := cmp.Compare(a.Replicas, b.Replicas); localCmp != 0 {
				return localCmp
			}
			return cmp.Compare(a.RunningReplicas, b.RunningReplicas)
		}},
		{Key: "created", Fn: func(a, b types.SwarmServiceSummary) int { return a.CreatedAt.Compare(b.CreatedAt) }},
		{Key: "updated", Fn: func(a, b types.SwarmServiceSummary) int { return a.UpdatedAt.Compare(b.UpdatedAt) }},
	},
}

func NewService(p ServiceParams) *Service {
	return &Service{
		docker:        p.DockerService,
		ensureManager: p.EnsureManager,
		listTasks:     p.ListTasks,
		registryAuth:  p.RegistryAuth,
	}
}

func (s *Service) ListServicesPaginated(ctx context.Context, params pagination.QueryParams) ([]types.SwarmServiceSummary, pagination.Response, error) {
	if err := s.ensureManager(ctx); err != nil {
		return nil, pagination.Response{}, err
	}

	servicesResult, err := s.docker.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ServiceListResult, error) {
		return dockerClient.ServiceList(ctx, mobyClient.ServiceListOptions{Status: true})
	})
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("failed to list swarm services: %w", err)
	}

	return s.PaginateSummaries(ctx, servicesResult.Items, params)
}

func (s *Service) PaginateSummaries(
	ctx context.Context,
	services []mobySwarm.Service,
	params pagination.QueryParams,
) ([]types.SwarmServiceSummary, pagination.Response, error) {
	summaries, err := s.summarizeServices(ctx, services)
	if err != nil {
		return nil, pagination.Response{}, err
	}

	result := servicePagination.SearchOrderAndPaginate(summaries, params)
	return result.Items, pagination.BuildResponse(result.TotalCount, result.TotalAvailable, params), nil
}

func (s *Service) GetService(ctx context.Context, serviceID string) (*types.SwarmServiceInspect, error) {
	if err := s.ensureManager(ctx); err != nil {
		return nil, err
	}

	serviceResult, err := s.docker.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ServiceInspectResult, error) {
		return dockerClient.ServiceInspect(ctx, serviceID, mobyClient.ServiceInspectOptions{})
	})
	if err != nil {
		return nil, fmt.Errorf("failed to inspect swarm service: %w", err)
	}
	service := serviceResult.Service

	inspect := types.NewSwarmServiceInspect(service)
	inspect.Nodes = s.resolveServiceNodeNames(ctx, serviceID)
	inspect.NetworkDetails = s.enrichServiceNetworkDetails(ctx, service.Spec.TaskTemplate.Networks)
	inspect.Mounts = s.enrichServiceMounts(ctx, service.Spec.TaskTemplate.ContainerSpec)

	return &inspect, nil
}

func (s *Service) resolveServiceNodeNames(ctx context.Context, serviceID string) []string {
	nodesResult, err := s.docker.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.NodeListResult, error) {
		return dockerClient.NodeList(ctx, mobyClient.NodeListOptions{})
	})
	if err != nil {
		return nil
	}

	nodeNameByID := make(map[string]string, len(nodesResult.Items))
	for _, node := range nodesResult.Items {
		nodeNameByID[node.ID] = node.Description.Hostname
	}

	tasksResult, err := s.docker.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.TaskListResult, error) {
		return dockerClient.TaskList(ctx, mobyClient.TaskListOptions{Filters: make(mobyClient.Filters).Add("service", serviceID)})
	})
	if err != nil {
		return nil
	}

	nodeSet := make(map[string]struct{})
	for _, task := range tasksResult.Items {
		if task.ServiceID != serviceID || task.Status.State != mobySwarm.TaskStateRunning {
			continue
		}
		if name, ok := nodeNameByID[task.NodeID]; ok {
			nodeSet[name] = struct{}{}
		}
	}

	nodeNames := slices.Sorted(maps.Keys(nodeSet))
	return nodeNames
}

func (s *Service) enrichServiceNetworkDetails(
	ctx context.Context,
	networkConfigs []mobySwarm.NetworkAttachmentConfig,
) map[string]types.SwarmServiceNetworkDetail {
	if len(networkConfigs) == 0 {
		return nil
	}

	details := make(map[string]types.SwarmServiceNetworkDetail, len(networkConfigs))
	for _, networkConfig := range networkConfigs {
		networkID := networkConfig.Target
		netInspectResult, err := s.docker.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.NetworkInspectResult, error) {
			return dockerClient.NetworkInspect(ctx, networkID, mobyClient.NetworkInspectOptions{})
		})
		if err != nil {
			continue
		}

		networkInfo := netInspectResult.Network
		detail := types.SwarmServiceNetworkDetail{
			ID:         networkInfo.ID,
			Name:       networkInfo.Name,
			Driver:     networkInfo.Driver,
			Scope:      networkInfo.Scope,
			Internal:   networkInfo.Internal,
			Attachable: networkInfo.Attachable,
			Ingress:    networkInfo.Ingress,
			EnableIPv4: networkInfo.EnableIPv4,
			EnableIPv6: networkInfo.EnableIPv6,
			ConfigOnly: networkInfo.ConfigOnly,
			Options:    networkInfo.Options,
			ConfigFrom: networkInfo.ConfigFrom.Network,
		}

		for _, ipamCfg := range networkInfo.IPAM.Config {
			detail.IPAMConfigs = append(detail.IPAMConfigs, toServiceNetworkIPAMConfig(ipamCfg))
		}

		if detail.ConfigFrom != "" {
			configInspectResult, networkInspectErr := s.docker.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.NetworkInspectResult, error) {
				return dockerClient.NetworkInspect(ctx, detail.ConfigFrom, mobyClient.NetworkInspectOptions{})
			})
			if networkInspectErr == nil {
				configNetwork := configInspectResult.Network
				configDetail := &types.SwarmServiceNetworkConfigDetail{
					Name:       configNetwork.Name,
					Driver:     configNetwork.Driver,
					Scope:      configNetwork.Scope,
					EnableIPv4: configNetwork.EnableIPv4,
					EnableIPv6: configNetwork.EnableIPv6,
					Options:    configNetwork.Options,
				}
				for _, ipamCfg := range configNetwork.IPAM.Config {
					converted := toServiceNetworkIPAMConfig(ipamCfg)
					if ipamCfg.Subnet.IsValid() && ipamCfg.Subnet.Addr().Is6() {
						configDetail.IPv6Configs = append(configDetail.IPv6Configs, converted)
						continue
					}
					configDetail.IPv4Configs = append(configDetail.IPv4Configs, converted)
				}
				detail.ConfigNetwork = configDetail
			}
		}

		details[networkID] = detail
	}

	return details
}

func (s *Service) enrichServiceMounts(
	ctx context.Context,
	containerSpec *mobySwarm.ContainerSpec,
) []types.SwarmServiceMount {
	if containerSpec == nil {
		return nil
	}

	mounts := make([]types.SwarmServiceMount, 0, len(containerSpec.Mounts))
	volumes := make(map[string]mobyClient.VolumeInspectResult)
	for _, serviceMount := range containerSpec.Mounts {
		volumeInfo := func() mobyClient.VolumeInspectResult {
			if serviceMount.Type != "volume" || serviceMount.Source == "" || common.HasDotSegment(serviceMount.Source) {
				return mobyClient.VolumeInspectResult{}
			}
			if cached, ok := volumes[serviceMount.Source]; ok {
				return cached
			}
			result, err := s.docker.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.VolumeInspectResult, error) {
				return dockerClient.VolumeInspect(ctx, serviceMount.Source, mobyClient.VolumeInspectOptions{})
			})
			if err != nil {
				return mobyClient.VolumeInspectResult{}
			}
			volumes[serviceMount.Source] = result
			return result
		}().Volume
		//exhaustruct:enforce
		mounts = append(mounts, types.SwarmServiceMount{
			Type:          string(serviceMount.Type),
			Source:        serviceMount.Source,
			Target:        serviceMount.Target,
			ReadOnly:      serviceMount.ReadOnly,
			VolumeDriver:  volumeInfo.Driver,
			VolumeOptions: volumeInfo.Options,
			DevicePath:    volumeInfo.Mountpoint,
		})
	}

	return mounts
}

func (s *Service) CreateService(ctx context.Context, req types.SwarmServiceCreateRequest) (*types.SwarmServiceCreateResponse, error) {
	if err := s.ensureManager(ctx); err != nil {
		return nil, err
	}

	spec, err := decodeServiceSpec(req.Spec)
	if err != nil {
		return nil, err
	}

	optionsPayload := kit.FromPtr(req.Options)

	sanitizeServiceSpec(&spec)

	resp, err := s.docker.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ServiceCreateResult, error) {
		return dockerClient.ServiceCreate(ctx, mobyClient.ServiceCreateOptions{
			Spec:                spec,
			EncodedRegistryAuth: optionsPayload.EncodedRegistryAuth,
			QueryRegistry:       optionsPayload.QueryRegistry,
		})
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create swarm service: %w", err)
	}

	return &types.SwarmServiceCreateResponse{
		ID:       resp.ID,
		Warnings: resp.Warnings,
	}, nil
}

func (s *Service) UpdateService(ctx context.Context, serviceID string, req types.SwarmServiceUpdateRequest) (*types.SwarmServiceUpdateResponse, error) {
	if err := s.ensureManager(ctx); err != nil {
		return nil, err
	}

	spec, err := decodeServiceSpec(req.Spec)
	if err != nil {
		return nil, err
	}

	versionIndex := req.Version
	if versionIndex == 0 {
		serviceResult, serviceInspectErr := s.docker.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ServiceInspectResult, error) {
			return dockerClient.ServiceInspect(ctx, serviceID, mobyClient.ServiceInspectOptions{})
		})
		if serviceInspectErr != nil {
			return nil, fmt.Errorf("failed to inspect swarm service: %w", serviceInspectErr)
		}
		versionIndex = serviceResult.Service.Version.Index
	}

	optionsPayload := kit.FromPtr(req.Options)

	sanitizeServiceSpec(&spec)

	resp, err := s.docker.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ServiceUpdateResult, error) {
		return dockerClient.ServiceUpdate(ctx, serviceID, mobyClient.ServiceUpdateOptions{
			Version:             mobySwarm.Version{Index: versionIndex},
			Spec:                spec,
			EncodedRegistryAuth: optionsPayload.EncodedRegistryAuth,
			RegistryAuthFrom:    optionsPayload.RegistryAuthFrom,
			Rollback:            optionsPayload.Rollback,
			QueryRegistry:       optionsPayload.QueryRegistry,
		})
	})
	if err != nil {
		return nil, fmt.Errorf("failed to update swarm service: %w", err)
	}

	return &types.SwarmServiceUpdateResponse{
		Warnings: resp.Warnings,
	}, nil
}

func (s *Service) RemoveService(ctx context.Context, serviceID string) error {
	if err := s.ensureManager(ctx); err != nil {
		return err
	}

	if _, serviceRemoveErr := s.docker.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ServiceRemoveResult, error) {
		return dockerClient.ServiceRemove(ctx, serviceID, mobyClient.ServiceRemoveOptions{})
	}); serviceRemoveErr != nil {
		return fmt.Errorf("failed to remove swarm service: %w", serviceRemoveErr)
	}

	return nil
}

func (s *Service) StreamServiceLogs(ctx context.Context, serviceID string, logsChan chan<- string, opts types.LogStreamOptions) error {
	if err := s.ensureManager(ctx); err != nil {
		return err
	}

	dockerClient, err := s.docker.GetClient(ctx)
	if err != nil {
		return fmt.Errorf("failed to connect to Docker: %w", err)
	}

	options := mobyClient.ServiceLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Follow:     opts.Follow,
		Tail:       opts.Tail,
		Since:      opts.Since,
		Timestamps: opts.Timestamps,
		Details:    true,
	}

	logs, err := dockerClient.ServiceLogs(ctx, serviceID, options)
	if err != nil {
		return fmt.Errorf("failed to get service logs: %w", err)
	}
	defer func() { _ = logs.Close() }()

	return docker.StreamMultiplexedLogs(ctx, logs, logsChan)
}

func (s *Service) ListServiceTasksPaginated(ctx context.Context, serviceID string, params pagination.QueryParams) ([]types.SwarmTaskSummary, pagination.Response, error) {
	if err := s.ensureManager(ctx); err != nil {
		return nil, pagination.Response{}, err
	}

	filters := make(mobyClient.Filters)
	filters.Add("service", serviceID)
	return s.listTasks(ctx, filters, params)
}

func (s *Service) RollbackService(ctx context.Context, serviceID string) (*types.SwarmServiceUpdateResponse, error) {
	if err := s.ensureManager(ctx); err != nil {
		return nil, err
	}

	serviceResult, err := s.docker.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ServiceInspectResult, error) {
		return dockerClient.ServiceInspect(ctx, serviceID, mobyClient.ServiceInspectOptions{})
	})
	if err != nil {
		return nil, fmt.Errorf("failed to inspect swarm service: %w", err)
	}

	updateResult, err := s.docker.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ServiceUpdateResult, error) {
		return dockerClient.ServiceUpdate(ctx, serviceID, mobyClient.ServiceUpdateOptions{
			Version:  serviceResult.Service.Version,
			Spec:     serviceResult.Service.Spec,
			Rollback: "previous",
		})
	})
	if err != nil {
		return nil, fmt.Errorf("failed to rollback swarm service: %w", err)
	}

	return &types.SwarmServiceUpdateResponse{Warnings: updateResult.Warnings}, nil
}

// ForceUpdateService restarts the service's tasks on the newest image for its tag.
func (s *Service) ForceUpdateService(ctx context.Context, serviceID string) (*types.SwarmServiceUpdateResponse, error) {
	if err := s.ensureManager(ctx); err != nil {
		return nil, err
	}

	serviceResult, err := s.docker.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ServiceInspectResult, error) {
		return dockerClient.ServiceInspect(ctx, serviceID, mobyClient.ServiceInspectOptions{})
	})
	if err != nil {
		return nil, fmt.Errorf("failed to inspect swarm service: %w", err)
	}
	spec := serviceResult.Service.Spec
	spec.TaskTemplate.ForceUpdate++

	encodedRegistryAuth := ""
	if containerSpec := spec.TaskTemplate.ContainerSpec; containerSpec != nil {
		containerSpec.Image = tagOnlyImage(containerSpec.Image)
		encodedRegistryAuth, err = s.registryAuth(ctx, containerSpec.Image)
		if err != nil {
			return nil, fmt.Errorf("failed to resolve registry credentials: %w", err)
		}
	}

	updateResult, err := s.docker.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ServiceUpdateResult, error) {
		return dockerClient.ServiceUpdate(ctx, serviceID, mobyClient.ServiceUpdateOptions{
			Version:             serviceResult.Service.Version,
			Spec:                spec,
			EncodedRegistryAuth: encodedRegistryAuth,
			QueryRegistry:       true,
		})
	})
	if err != nil {
		return nil, fmt.Errorf("failed to force update swarm service: %w", err)
	}

	return &types.SwarmServiceUpdateResponse{Warnings: updateResult.Warnings}, nil
}

// tagOnlyImage drops the pinned digest from a tagged reference, because the
// Docker client only re-resolves a tag that has no digest. Digest-only
// references stay pinned.
func tagOnlyImage(image string) string {
	named, err := reference.ParseNormalizedNamed(image)
	if err != nil {
		return image
	}
	tagged, ok := named.(reference.Tagged)
	if !ok {
		return image
	}
	withTag, err := reference.WithTag(reference.TrimNamed(named), tagged.Tag())
	if err != nil {
		return image
	}
	return reference.FamiliarString(withTag)
}

func (s *Service) ScaleService(ctx context.Context, serviceID string, replicas uint64) (*types.SwarmServiceUpdateResponse, error) {
	if err := s.ensureManager(ctx); err != nil {
		return nil, err
	}

	serviceResult, err := s.docker.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ServiceInspectResult, error) {
		return dockerClient.ServiceInspect(ctx, serviceID, mobyClient.ServiceInspectOptions{})
	})
	if err != nil {
		return nil, fmt.Errorf("failed to inspect swarm service: %w", err)
	}
	service := serviceResult.Service

	switch {
	case service.Spec.Mode.Replicated != nil:
		service.Spec.Mode.Replicated.Replicas = &replicas
	case service.Spec.Mode.ReplicatedJob != nil:
		service.Spec.Mode.ReplicatedJob.TotalCompletions = &replicas
	default:
		return nil, fmt.Errorf("scale can only be used with replicated or replicated-job mode: %w", errdefs.ErrInvalidArgument)
	}

	updateResult, err := s.docker.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ServiceUpdateResult, error) {
		return dockerClient.ServiceUpdate(ctx, serviceID, mobyClient.ServiceUpdateOptions{
			Version: service.Version,
			Spec:    service.Spec,
		})
	})
	if err != nil {
		return nil, fmt.Errorf("failed to scale swarm service: %w", err)
	}

	return &types.SwarmServiceUpdateResponse{Warnings: updateResult.Warnings}, nil
}

func (s *Service) summarizeServices(ctx context.Context, services []mobySwarm.Service) ([]types.SwarmServiceSummary, error) {
	var (
		nodesResult    mobyClient.NodeListResult
		networksResult mobyClient.NetworkListResult
		tasksResult    mobyClient.TaskListResult
	)
	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() (workerErr error) {
		defer concurrency.RecoverToError(&workerErr, "swarm worker")

		nodesResult, workerErr = s.docker.Call(groupCtx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.NodeListResult, error) {
			return dockerClient.NodeList(ctx, mobyClient.NodeListOptions{})
		})
		if workerErr != nil {
			return fmt.Errorf("failed to list swarm nodes: %w", workerErr)
		}
		return nil
	})
	group.Go(func() (workerErr error) {
		defer concurrency.RecoverToError(&workerErr, "swarm worker")

		networksResult, workerErr = s.docker.Call(groupCtx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.NetworkListResult, error) {
			return dockerClient.NetworkList(ctx, mobyClient.NetworkListOptions{})
		})
		if workerErr != nil {
			return fmt.Errorf("failed to list networks: %w", workerErr)
		}
		return nil
	})
	group.Go(func() (workerErr error) {
		defer concurrency.RecoverToError(&workerErr, "swarm worker")

		tasksResult, workerErr = s.docker.Call(groupCtx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.TaskListResult, error) {
			return dockerClient.TaskList(ctx, mobyClient.TaskListOptions{})
		})
		if workerErr != nil {
			return fmt.Errorf("failed to list swarm tasks: %w", workerErr)
		}
		return nil
	})
	if err := group.Wait(); err != nil {
		return nil, err
	}

	nodeNameByID := make(map[string]string, len(nodesResult.Items))
	for _, node := range nodesResult.Items {
		nodeNameByID[node.ID] = node.Description.Hostname
	}

	networkNameByID := make(map[string]string, len(networksResult.Items))
	for _, network := range networksResult.Items {
		networkNameByID[network.ID] = network.Name
	}

	serviceIDs := make(map[string]struct{}, len(services))
	for _, service := range services {
		serviceIDs[service.ID] = struct{}{}
	}

	serviceNodes := make(map[string]map[string]struct{})
	for _, task := range tasksResult.Items {
		if string(task.Status.State) != "running" {
			continue
		}
		if _, ok := serviceIDs[task.ServiceID]; !ok {
			continue
		}
		if _, ok := serviceNodes[task.ServiceID]; !ok {
			serviceNodes[task.ServiceID] = make(map[string]struct{})
		}
		if nodeName, ok := nodeNameByID[task.NodeID]; ok {
			serviceNodes[task.ServiceID][nodeName] = struct{}{}
		}
	}

	summaries := make([]types.SwarmServiceSummary, 0, len(services))
	for _, service := range services {
		summaries = append(summaries, types.NewSwarmServiceSummary(service, slices.Sorted(maps.Keys(serviceNodes[service.ID])), networkNameByID))
	}

	return summaries, nil
}

func decodeServiceSpec(raw jsontext.Value) (mobySwarm.ServiceSpec, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return mobySwarm.ServiceSpec{}, common.Classify(common.ErrBadRequest, errors.New("service spec is required"))
	}

	var spec mobySwarm.ServiceSpec
	// Docker encodes durations as integer nanoseconds.
	if err := json.Unmarshal(trimmed, &spec, jsonx.DurationNano); err != nil {
		return mobySwarm.ServiceSpec{}, common.Classify(common.ErrBadRequest, fmt.Errorf("failed to parse service spec: %w", err))
	}

	return spec, nil
}

func sanitizeServiceSpec(spec *mobySwarm.ServiceSpec) {
	if spec == nil || spec.TaskTemplate.ContainerSpec == nil {
		return
	}
	// Secret and config file targets default to root ownership.
	defaultOwner := func(ids ...*string) {
		for _, id := range ids {
			if strings.TrimSpace(*id) == "" {
				*id = "0"
			}
		}
	}
	for _, ref := range spec.TaskTemplate.ContainerSpec.Secrets {
		if ref != nil && ref.File != nil {
			defaultOwner(&ref.File.UID, &ref.File.GID)
		}
	}
	for _, ref := range spec.TaskTemplate.ContainerSpec.Configs {
		if ref != nil && ref.File != nil {
			defaultOwner(&ref.File.UID, &ref.File.GID)
		}
	}
}

func toServiceNetworkIPAMConfig(cfg mobyNetwork.IPAMConfig) types.SwarmServiceNetworkIPAMConfig {
	return types.SwarmServiceNetworkIPAMConfig{
		Subnet:  kit.Ternary(cfg.Subnet.IsValid(), cfg.Subnet.String(), ""),
		Gateway: kit.Ternary(cfg.Gateway.IsValid(), cfg.Gateway.String(), ""),
		IPRange: kit.Ternary(cfg.IPRange.IsValid(), cfg.IPRange.String(), ""),
	}
}
