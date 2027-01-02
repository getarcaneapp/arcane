package stacks

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"github.com/containerd/errdefs"

	mobySwarm "github.com/moby/moby/api/types/swarm"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"
	"kit.getarcane.app/concurrency"
	kitfs "kit.getarcane.app/fs"
	"kit.getarcane.app/updater/digest"

	"getarcane.dev/arcane/v3/internal/common"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	imageupdateInternal "getarcane.dev/arcane/v3/internal/imageupdate"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/paths"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/arcane/v3/pkg/swarm"
	"getarcane.dev/types/v3"
)

type (
	Service struct {
		docker           *dockerInternal.DockerClientService
		ensureManager    func(ctx context.Context) error
		listTasks        func(ctx context.Context, filters mobyClient.Filters, params pagination.QueryParams) ([]types.SwarmTaskSummary, pagination.Response, error)
		paginateServices func(ctx context.Context, services []mobySwarm.Service, params pagination.QueryParams) ([]types.SwarmServiceSummary, pagination.Response, error)
		forceUpdate      func(ctx context.Context, serviceID string) (*types.SwarmServiceUpdateResponse, error)
		registryAuth     func(ctx context.Context, imageRef string) (string, error)
		updateInfoByRefs func(ctx context.Context, imageRefs []string) (map[string]*types.ImageUpdateInfo, error)
		settingsService  *settingsInternal.SettingsService
		sourceLocks      concurrency.KeyedMutex
	}

	ServiceParams struct {
		DockerService    *dockerInternal.DockerClientService
		EnsureManager    func(ctx context.Context) error
		ListTasks        func(ctx context.Context, filters mobyClient.Filters, params pagination.QueryParams) ([]types.SwarmTaskSummary, pagination.Response, error)
		PaginateServices func(ctx context.Context, services []mobySwarm.Service, params pagination.QueryParams) ([]types.SwarmServiceSummary, pagination.Response, error)
		ForceUpdate      func(ctx context.Context, serviceID string) (*types.SwarmServiceUpdateResponse, error)
		RegistryAuth     func(ctx context.Context, imageRef string) (string, error)
		UpdateInfoByRefs func(ctx context.Context, imageRefs []string) (map[string]*types.ImageUpdateInfo, error)
		SettingsService  *settingsInternal.SettingsService
	}

	StackSourceUpdate struct {
		Submitted map[string]bool
		Source    types.SwarmStackSource
	}
)

const (
	defaultSwarmStackSourceRootDir = "/app/data/swarm/sources"
	swarmStackComposeFilename      = "compose.yaml"
	swarmStackOverrideFilename     = "compose.override.yaml"
	swarmStackEnvFilename          = ".env"
)

var (
	stoppedSwarmTaskStates = []mobySwarm.TaskState{
		mobySwarm.TaskStateComplete,
		mobySwarm.TaskStateShutdown,
		mobySwarm.TaskStateFailed,
		mobySwarm.TaskStateRejected,
		mobySwarm.TaskStateRemove,
		mobySwarm.TaskStateOrphaned,
	}

	stackPagination = pagination.Config[types.SwarmStackSummary]{
		SearchAccessors: []pagination.SearchAccessor[types.SwarmStackSummary]{
			func(stack types.SwarmStackSummary) (string, error) { return stack.Name, nil },
			func(stack types.SwarmStackSummary) (string, error) { return stack.Namespace, nil },
		},
		SortBindings: []pagination.SortBinding[types.SwarmStackSummary]{
			{Key: "name", Fn: func(a, b types.SwarmStackSummary) int { return strings.Compare(a.Name, b.Name) }},
			{Key: "services", Fn: func(a, b types.SwarmStackSummary) int { return cmp.Compare(a.Services, b.Services) }},
			{Key: "created", Fn: func(a, b types.SwarmStackSummary) int { return a.CreatedAt.Compare(b.CreatedAt) }},
			{Key: "updated", Fn: func(a, b types.SwarmStackSummary) int { return a.UpdatedAt.Compare(b.UpdatedAt) }},
			{Key: "createdAt", Fn: func(a, b types.SwarmStackSummary) int { return a.CreatedAt.Compare(b.CreatedAt) }},
			{Key: "updatedAt", Fn: func(a, b types.SwarmStackSummary) int { return a.UpdatedAt.Compare(b.UpdatedAt) }},
		},
	}

	deployStackAfterSourceUpdate = (*Service).DeployStack
)

func NewService(p ServiceParams) *Service {
	return &Service{
		docker:           p.DockerService,
		ensureManager:    p.EnsureManager,
		listTasks:        p.ListTasks,
		paginateServices: p.PaginateServices,
		forceUpdate:      p.ForceUpdate,
		registryAuth:     p.RegistryAuth,
		updateInfoByRefs: p.UpdateInfoByRefs,
		settingsService:  p.SettingsService,
	}
}

func (s *Service) ListStacksPaginated(ctx context.Context, environmentID string, params pagination.QueryParams) ([]types.SwarmStackSummary, pagination.Response, error) {
	if err := s.ensureManager(ctx); err != nil {
		return nil, pagination.Response{}, err
	}

	var (
		reads          sync.WaitGroup
		servicesResult mobyClient.ServiceListResult
		servicesErr    error
		infoResult     mobyClient.SystemInfoResult
		infoErr        error
	)
	infoCtx, cancelInfo := context.WithCancel(ctx)
	defer cancelInfo()
	reads.Go(func() {
		defer concurrency.RecoverToError(&servicesErr, "swarm worker")

		servicesResult, servicesErr = s.docker.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ServiceListResult, error) {
			return dockerClient.ServiceList(ctx, mobyClient.ServiceListOptions{})
		})
		if servicesErr != nil {
			cancelInfo()
		}
	})
	reads.Go(func() {
		defer concurrency.RecoverToError(&infoErr, "swarm worker")

		infoResult, infoErr = s.docker.Call(infoCtx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.SystemInfoResult, error) {
			return dockerClient.Info(ctx, mobyClient.InfoOptions{})
		})
	})
	reads.Wait()
	if servicesErr != nil {
		return nil, pagination.Response{}, fmt.Errorf("failed to list swarm services: %w", servicesErr)
	}
	services := servicesResult.Items

	if infoErr != nil {
		return nil, pagination.Response{}, fmt.Errorf("failed to get Docker info: %w", infoErr)
	}

	stacks := make(map[string]*types.SwarmStackSummary)
	servicesByStack := make(map[string][]composeTypes.ServiceConfig)
	pinnedDigests := make(map[string]string)
	var imageRefs []string
	for _, service := range services {
		stackName := service.Spec.Labels[types.SwarmStackNamespaceLabel]
		if stackName == "" {
			continue
		}
		if container := service.Spec.TaskTemplate.ContainerSpec; container != nil {
			imageRef := swarm.TagOnlyImage(container.Image)
			if pinned, ok := digest.FromReferenceSuffix(container.Image); ok && imageRef != container.Image {
				pinnedDigests[service.Spec.Name] = pinned
			}
			imageRefs = append(imageRefs, imageRef)
			servicesByStack[stackName] = append(servicesByStack[stackName], composeTypes.ServiceConfig{
				Name:   service.Spec.Name,
				Image:  imageRef,
				Labels: container.Labels,
			})
		}

		entry, exists := stacks[stackName]
		if !exists {
			stacks[stackName] = &types.SwarmStackSummary{
				ID:        stackName,
				Name:      stackName,
				Namespace: stackName,
				Services:  1,
				CreatedAt: service.CreatedAt,
				UpdatedAt: service.UpdatedAt,
				ClusterID: kit.FromPtr(infoResult.Info.Swarm.Cluster).ID,
			}
			continue
		}

		entry.Services++
		if service.CreatedAt.Before(entry.CreatedAt) {
			entry.CreatedAt = service.CreatedAt
		}
		if service.UpdatedAt.After(entry.UpdatedAt) {
			entry.UpdatedAt = service.UpdatedAt
		}
	}

	updateInfoByRef, err := s.updateInfoByRefs(ctx, imageRefs)
	if err != nil {
		slog.WarnContext(ctx, "failed to fetch swarm stack update info", "error", err)
	}
	for stackName, stackServices := range servicesByStack {
		stacks[stackName].UpdateInfo = stackUpdateInfo(stackServices, pinnedDigests, updateInfoByRef)
	}

	persistedStacks, err := s.listPersistedStackSources(ctx, environmentID)
	if err != nil {
		return nil, pagination.Response{}, err
	}
	for stackName, persisted := range persistedStacks {
		if entry, exists := stacks[stackName]; exists {
			entry.HasSource = true
			continue
		}
		stacks[stackName] = new(persisted)
	}

	items := make([]types.SwarmStackSummary, 0, len(stacks))
	for _, stack := range stacks {
		items = append(items, *stack)
	}

	result := stackPagination.SearchOrderAndPaginate(items, params)
	paginationResp := pagination.BuildResponse(result.TotalCount, result.TotalAvailable, params)

	return result.Items, paginationResp, nil
}

// stackUpdateInfo compares the digest swarm pinned for each service, because this node's copy of the tag can be newer or older.
func stackUpdateInfo(services []composeTypes.ServiceConfig, pinnedDigests map[string]string, updateInfoByRef map[string]*types.ImageUpdateInfo) *types.ProjectUpdateInfo {
	updates := make(map[string]*types.ImageUpdateInfo, len(services))
	for name, service := range projectInternal.BuildConfiguredUpdateInfo("", services, updateInfoByRef, nil).ServiceUpdates {
		info, pinned := service.UpdateInfo, pinnedDigests[name]
		if info != nil && info.LatestDigest != "" && pinned != "" && pinned != info.CurrentDigest {
			info = new(*info)
			outdated := pinned != info.LatestDigest
			info.UpdateType, info.CurrentDigest, info.HasUpdate = imageupdateInternal.UpdateTypeDigest, pinned, outdated && !info.Skipped
			info.Skipped = info.Skipped && outdated
			info.CurrentVersion = kit.Ternary(outdated, "", info.LatestVersion)
			info.CurrentCreated = kit.Ternary(outdated, nil, info.LatestCreated)
			info.Blocked = info.Blocked && info.HasUpdate
		}
		updates[name] = info
	}
	return projectInternal.BuildConfiguredUpdateInfo("", services, nil, nil, updates)
}

func (s *Service) Aggregate(ctx context.Context, params pagination.QueryParams) (types.Paginated[types.SwarmStackSummary], error) {
	collection, err := httpx.CollectEnvironments[types.Paginated[types.SwarmStackSummary]](ctx, url.Values{"start": {"0"}, "limit": {"-1"}})
	if err != nil {
		return types.Paginated[types.SwarmStackSummary]{}, err
	}

	sourced := map[string]bool{}
	for _, result := range collection.Results {
		for _, item := range result.Value.Data {
			if item.ClusterID != "" && item.HasSource {
				sourced[item.ClusterID+"/"+item.Name] = true
			}
		}
	}
	listed := map[string]bool{}
	pages := make([]pagination.EnvironmentPage[types.SwarmStackSummary], 0, len(collection.Results))
	for _, result := range collection.Results {
		items := slices.DeleteFunc(slices.Clone(result.Value.Data), func(item types.SwarmStackSummary) bool {
			key := item.ClusterID + "/" + item.Name
			if item.ClusterID == "" || item.HasSource {
				return false
			}
			if sourced[key] || listed[key] {
				return true
			}
			listed[key] = true
			return false
		})
		pages = append(pages, pagination.EnvironmentPage[types.SwarmStackSummary]{
			Environment:    result.Environment,
			Items:          items,
			TotalAvailable: max(cmp.Or(result.Value.Pagination.GrandTotalItems, result.Value.Pagination.TotalItems)-int64(len(result.Value.Data)-len(items)), int64(len(items))),
		})
	}
	data, resp := pagination.MergeEnvironmentPages(stackPagination, pages, params)

	return types.Paginated[types.SwarmStackSummary]{
		Success:            true,
		Data:               data,
		Pagination:         handlerutil.PaginationResponse(resp),
		FailedEnvironments: collection.Failures,
	}, nil
}

func (s *Service) DeployStack(ctx context.Context, environmentID string, req types.SwarmStackDeployRequest) (*composeTypes.Project, error) {
	if err := s.ensureManager(ctx); err != nil {
		return nil, err
	}
	if err := projects.RequireRuntimeGlobalEnv(); err != nil {
		return nil, err
	}

	stackName := strings.TrimSpace(req.Name)
	_, err := swarm.NormalizeResolveImageMode(req.ResolveImage)
	if err = cmp.Or(swarm.ValidateStackName(stackName), err); err != nil {
		return nil, classifySwarmStackError(fmt.Errorf("%w: %w", swarm.ErrInvalidStack, err))
	}

	dockerClient, err := s.docker.GetClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to Docker: %w", err)
	}

	_, stackSourceDir, err := s.resolveSwarmStackSourceDir(ctx, environmentID, stackName)
	if err != nil {
		return nil, err
	}
	unlock, err := s.sourceLocks.LockContext(ctx, stackSourceDir)
	if err != nil {
		return nil, err
	}
	defer unlock()

	overrideContent := reservedFileContent(req.OverrideContent, swarmStackOverrideFilename, req.Files)
	envContent := reservedFileContent(req.EnvContent, swarmStackEnvFilename, req.Files)
	if req.KeepSavedEnv && envContent == "" {
		if envContent, err = readStackEnvContent(ctx, stackSourceDir); err != nil {
			return nil, err
		}
	}
	previous, err := s.GetStackSource(ctx, environmentID, stackName)
	if err != nil && !errors.Is(err, errdefs.ErrNotFound) {
		return nil, err
	}
	if upsertStackSourceErr := s.upsertStackSource(ctx, environmentID, stackName, req.ComposeContent, overrideContent, envContent, req.Files); upsertStackSourceErr != nil {
		slog.WarnContext(ctx, "failed to persist swarm stack source", "environmentId", cmp.Or(strings.TrimSpace(environmentID), "0"), "stackName", stackName, "error", upsertStackSourceErr)
	}

	workingDir := cmp.Or(req.WorkingDir, stackSourceDir)

	pm := projects.NewPathMapperForConfiguredDirectory(
		ctx,
		s.settingsService.GetStringSetting(ctx, "swarmStackSourcesDirectory"),
		defaultSwarmStackSourceRootDir,
		dockerClient,
	)

	model, deployStackErr := swarm.DeployStack(ctx, dockerClient, swarm.StackDeployOptions{
		Name:                 stackName,
		ComposeContent:       req.ComposeContent,
		OverrideContent:      overrideContent,
		EnvContent:           envContent,
		WithRegistryAuth:     req.WithRegistryAuth,
		RegistryAuthForImage: s.registryAuth,
		Prune:                req.Prune,
		ResolveImage:         req.ResolveImage,
		WorkingDir:           workingDir,
		PathMapper:           pm,
		ProjectsDirectory:    s.projectsDirectory(ctx),
	})
	if deployStackErr != nil {
		var restoreErr error
		if previous != nil {
			restoreErr = s.upsertStackSource(context.WithoutCancel(ctx), environmentID, stackName, previous.ComposeContent, previous.OverrideContent, previous.EnvContent, previous.Files)
		} else {
			restoreErr = s.deleteStackSource(context.WithoutCancel(ctx), environmentID, stackName)
		}
		if restoreErr != nil {
			slog.WarnContext(ctx, "failed to restore swarm stack source after deploy failure", "environmentId", cmp.Or(strings.TrimSpace(environmentID), "0"), "stackName", stackName, "error", restoreErr)
		}
		return nil, classifySwarmStackError(deployStackErr)
	}

	return model, nil
}

func (s *Service) GetStack(ctx context.Context, environmentID, stackName string) (*types.SwarmStackInspect, error) {
	if err := s.ensureManager(ctx); err != nil {
		return nil, err
	}

	services, err := s.listStackServicesRaw(ctx, stackName)
	if err != nil {
		return nil, err
	}
	if len(services) == 0 {
		persisted, persistedErr := s.getPersistedStackSourceSummary(ctx, environmentID, stackName)
		if persistedErr != nil {
			return nil, persistedErr
		}

		return &types.SwarmStackInspect{
			Name:      persisted.Name,
			Namespace: persisted.Namespace,
			Services:  persisted.Services,
			CreatedAt: persisted.CreatedAt,
			UpdatedAt: persisted.UpdatedAt,
		}, nil
	}

	createdAt := services[0].CreatedAt
	updatedAt := services[0].UpdatedAt
	for _, service := range services[1:] {
		if service.CreatedAt.Before(createdAt) {
			createdAt = service.CreatedAt
		}
		if service.UpdatedAt.After(updatedAt) {
			updatedAt = service.UpdatedAt
		}
	}

	return &types.SwarmStackInspect{
		Name:      stackName,
		Namespace: stackName,
		Services:  len(services),
		CreatedAt: createdAt,
		UpdatedAt: updatedAt,
	}, nil
}

func (s *Service) GetStackSource(ctx context.Context, environmentID, stackName string) (*types.SwarmStackSource, error) {
	stackName = strings.TrimSpace(stackName)
	if stackName == "" {
		return nil, errors.New("stack name is required")
	}

	_, stackSourceDir, err := s.resolveSwarmStackSourceDir(ctx, environmentID, stackName)
	if err != nil {
		return nil, err
	}

	composeContent, err := acfs.Root{Path: stackSourceDir}.ReadFile(ctx, "/"+swarmStackComposeFilename)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, errdefs.ErrNotFound
		}
		return nil, fmt.Errorf("failed to read swarm stack compose source: %w", err)
	}

	overrideContent := ""
	overrideBytes, err := acfs.Root{Path: stackSourceDir}.ReadFile(ctx, "/"+swarmStackOverrideFilename)
	if err == nil {
		overrideContent = string(overrideBytes)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("failed to read swarm stack override source: %w", err)
	}

	envContent, err := readStackEnvContent(ctx, stackSourceDir)
	if err != nil {
		return nil, err
	}

	var files []types.SwarmSyncFile
	_, err = acfs.Root{Path: stackSourceDir}.Walk(
		ctx,
		"/",
		acfs.WalkOptions{},
		func(entry acfs.Entry) error {
			if entry.IsDirectory || entry.IsSymlink {
				return nil
			}
			relativePath := strings.TrimPrefix(entry.Path, "/")
			if relativePath == swarmStackComposeFilename || relativePath == swarmStackOverrideFilename || relativePath == swarmStackEnvFilename {
				return nil
			}
			content, readFileErr := acfs.Root{Path: stackSourceDir}.ReadFile(ctx, entry.Path)
			if readFileErr != nil {
				return readFileErr
			}
			files = append(files, types.SwarmSyncFile{
				RelativePath: relativePath,
				Content:      content,
			})
			return nil
		},
	)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("failed to read additional swarm stack source files: %w", err)
	}

	return &types.SwarmStackSource{
		Name:            stackName,
		ComposeContent:  string(composeContent),
		OverrideContent: overrideContent,
		EnvContent:      envContent,
		Files:           files,
	}, nil
}

// readStackEnvContent returns the stack's saved .env, or "" when none is saved, without reading its other files.
func readStackEnvContent(ctx context.Context, stackSourceDir string) (string, error) {
	envBytes, err := acfs.Root{Path: stackSourceDir}.ReadFile(ctx, "/"+swarmStackEnvFilename)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("failed to read swarm stack env source: %w", err)
	}
	return string(envBytes), nil
}

// projectsDirectory holds the global variables a stack loads, as projects do.
func (s *Service) projectsDirectory(ctx context.Context) string {
	dir, err := paths.GetProjectsDirectory(ctx, s.settingsService.GetStringSetting(ctx, "projectsDirectory"))
	if err != nil {
		slog.WarnContext(ctx, "failed to locate global variables for swarm stack", "error", err)
		return ""
	}
	return dir
}

func (s *Service) UpdateStackSource(ctx context.Context, environmentID, stackName string, change StackSourceUpdate) (*types.SwarmStackSource, error) {
	stackName = strings.TrimSpace(stackName)
	if stackName == "" {
		return nil, errors.New("stack name is required")
	}

	previous, err := s.GetStackSource(ctx, environmentID, stackName)
	if err != nil && !errors.Is(err, errdefs.ErrNotFound) {
		return nil, err
	}

	current := kit.FromPtr(previous)
	files := kit.Ternary(change.Submitted["files"], change.Source.Files, current.Files)
	source := types.SwarmStackSource{
		Name:            stackName,
		ComposeContent:  kit.Ternary(change.Submitted["composeContent"], change.Source.ComposeContent, current.ComposeContent),
		OverrideContent: reservedFileContent(kit.Ternary(change.Submitted["overrideContent"], change.Source.OverrideContent, current.OverrideContent), swarmStackOverrideFilename, files),
		EnvContent:      reservedFileContent(kit.Ternary(change.Submitted["envContent"], change.Source.EnvContent, current.EnvContent), swarmStackEnvFilename, files),
		Files:           files,
	}
	if strings.TrimSpace(source.ComposeContent) == "" {
		return nil, errors.New("stack compose source is required")
	}

	if upsertStackSourceErr := s.upsertStackSource(ctx, environmentID, stackName, source.ComposeContent, source.OverrideContent, source.EnvContent, source.Files); upsertStackSourceErr != nil {
		return nil, upsertStackSourceErr
	}

	if _, deployStackAfterSourceUpdateErr := deployStackAfterSourceUpdate(s, ctx, environmentID, types.SwarmStackDeployRequest{
		Name:             stackName,
		ComposeContent:   source.ComposeContent,
		OverrideContent:  source.OverrideContent,
		EnvContent:       source.EnvContent,
		Files:            source.Files,
		Prune:            true,
		ResolveImage:     "changed",
		WithRegistryAuth: true,
	}); deployStackAfterSourceUpdateErr != nil {
		// Roll back the persisted source so reads never return an edit that
		// was never successfully deployed.
		var restoreErr error
		if previous != nil {
			restoreErr = s.upsertStackSource(context.WithoutCancel(ctx), environmentID, stackName, previous.ComposeContent, previous.OverrideContent, previous.EnvContent, previous.Files)
		} else {
			restoreErr = s.deleteStackSource(context.WithoutCancel(ctx), environmentID, stackName)
		}
		if restoreErr != nil {
			slog.WarnContext(ctx, "failed to restore swarm stack source after deploy failure", "environmentId", cmp.Or(strings.TrimSpace(environmentID), "0"), "stackName", stackName, "error", restoreErr)
		}
		return nil, fmt.Errorf("failed to redeploy swarm stack from updated source: %w", deployStackAfterSourceUpdateErr)
	}

	return &source, nil
}

func (s *Service) listPersistedStackSources(ctx context.Context, environmentID string) (map[string]types.SwarmStackSummary, error) {
	_, environmentDir, err := s.resolveSwarmStackSourceEnvironmentDir(ctx, environmentID)
	if err != nil {
		return nil, err
	}

	entries, err := acfs.Root{Path: environmentDir}.List(ctx, "/")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return map[string]types.SwarmStackSummary{}, nil
		}
		return nil, fmt.Errorf("failed to list swarm stack source directories: %w", err)
	}

	stacks := make(map[string]types.SwarmStackSummary, len(entries))
	for _, entry := range entries {
		if !entry.IsDirectory {
			continue
		}

		summary, buildPersistedStackSourceSummaryErr := s.buildPersistedStackSourceSummary(ctx, filepath.Join(environmentDir, entry.Name), entry.Name)
		if buildPersistedStackSourceSummaryErr != nil {
			if errdefs.IsNotFound(buildPersistedStackSourceSummaryErr) {
				continue
			}
			return nil, buildPersistedStackSourceSummaryErr
		}

		stacks[summary.Name] = *summary
	}

	return stacks, nil
}

func (s *Service) getPersistedStackSourceSummary(ctx context.Context, environmentID, stackName string) (*types.SwarmStackSummary, error) {
	_, stackSourceDir, err := s.resolveSwarmStackSourceDir(ctx, environmentID, stackName)
	if err != nil {
		return nil, err
	}

	summary, err := s.buildPersistedStackSourceSummary(ctx, stackSourceDir, stackName)
	if errdefs.IsNotFound(err) {
		return nil, errdefs.ErrNotFound
	}
	return summary, err
}

func (s *Service) buildPersistedStackSourceSummary(ctx context.Context, stackSourceDir, stackName string) (*types.SwarmStackSummary, error) {
	composeEntry, err := acfs.Root{Path: stackSourceDir}.Stat(ctx, "/"+swarmStackComposeFilename, acfs.StatOptions{FollowFinal: true})
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, errdefs.ErrNotFound
		}
		return nil, fmt.Errorf("failed to stat swarm stack compose source: %w", err)
	}

	createdAt := composeEntry.ModTime
	updatedAt := composeEntry.ModTime

	envEntry, err := acfs.Root{Path: stackSourceDir}.Stat(ctx, "/"+swarmStackEnvFilename, acfs.StatOptions{FollowFinal: true})
	if err == nil {
		if envEntry.ModTime.Before(createdAt) {
			createdAt = envEntry.ModTime
		}
		if envEntry.ModTime.After(updatedAt) {
			updatedAt = envEntry.ModTime
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("failed to stat swarm stack env source: %w", err)
	}

	return &types.SwarmStackSummary{
		ID:        stackName,
		Name:      stackName,
		Namespace: stackName,
		Services:  0,
		CreatedAt: createdAt,
		UpdatedAt: updatedAt,
		HasSource: true,
	}, nil
}

func (s *Service) RemoveStack(ctx context.Context, environmentID, stackName string) error {
	stackName = strings.TrimSpace(stackName)
	if err := s.removeStackRuntime(ctx, environmentID, stackName, false); err != nil {
		return err
	}

	if deleteStackSourceErr := s.deleteStackSource(ctx, environmentID, stackName); deleteStackSourceErr != nil {
		slog.WarnContext(ctx, "failed to remove persisted swarm stack source", "environmentId", cmp.Or(strings.TrimSpace(environmentID), "0"), "stackName", stackName, "error", deleteStackSourceErr)
	}

	return nil
}

func (s *Service) UpStack(ctx context.Context, environmentID, stackName string) error {
	stackName = strings.TrimSpace(stackName)
	source, err := s.GetStackSource(ctx, environmentID, stackName)
	if err != nil {
		return err
	}

	_, err = deployStackAfterSourceUpdate(s, ctx, environmentID, types.SwarmStackDeployRequest{
		Name:             stackName,
		ComposeContent:   source.ComposeContent,
		OverrideContent:  source.OverrideContent,
		EnvContent:       source.EnvContent,
		Files:            source.Files,
		Prune:            true,
		WithRegistryAuth: true,
	})
	return err
}

func (s *Service) DownStack(ctx context.Context, environmentID, stackName string) error {
	stackName = strings.TrimSpace(stackName)
	source, err := s.GetStackSource(ctx, environmentID, stackName)
	if errdefs.IsNotFound(err) {
		return common.Classify(common.ErrValidation, fmt.Errorf("swarm stack %s has no saved source to bring it back up", stackName))
	}
	if err != nil {
		return err
	}
	rendered, renderErr := s.RenderStackConfig(ctx, environmentID, types.SwarmStackRenderConfigRequest{
		Name:            stackName,
		ComposeContent:  source.ComposeContent,
		OverrideContent: source.OverrideContent,
		EnvContent:      source.EnvContent,
	})
	if renderErr != nil {
		if !errors.Is(renderErr, swarm.ErrInvalidStack) {
			return renderErr
		}
		return common.Classify(common.ErrValidation, fmt.Errorf("swarm stack %s cannot be brought back up from its saved source: %s", stackName, renderErr.Error()))
	}
	if len(rendered.Warnings) > 0 {
		return common.Classify(common.ErrValidation, fmt.Errorf("swarm stack %s cannot be brought back up from its saved source: %s", stackName, strings.Join(rendered.Warnings, "; ")))
	}
	return s.removeStackRuntime(ctx, environmentID, stackName, true)
}

// ForceUpdateStack restarts every service of the stack on the newest image for its tag.
func (s *Service) ForceUpdateStack(ctx context.Context, stackName string) error {
	if err := s.ensureManager(ctx); err != nil {
		return err
	}

	services, err := s.listStackServicesRaw(ctx, stackName)
	if err != nil {
		return err
	}
	if len(services) == 0 {
		return common.Classify(common.ErrValidation, fmt.Errorf("swarm stack %s is not running", strings.TrimSpace(stackName)))
	}

	for _, service := range services {
		if _, err = s.forceUpdate(ctx, service.ID); err != nil {
			return fmt.Errorf("failed to force update swarm service %s: %w", service.Spec.Name, err)
		}
	}
	return nil
}

func (s *Service) removeStackRuntime(ctx context.Context, environmentID, stackName string, requireServices bool) error {
	if err := s.ensureManager(ctx); err != nil {
		return err
	}

	if stackName == "" {
		return errors.New("stack name is required")
	}

	services, err := s.listStackServicesRaw(ctx, stackName)
	if err != nil {
		return err
	}
	switch {
	case len(services) == 0 && requireServices:
		return common.Classify(common.ErrValidation, fmt.Errorf("swarm stack %s is not running", stackName))
	case len(services) == 0:
		if _, persistedErr := s.getPersistedStackSourceSummary(ctx, environmentID, stackName); persistedErr != nil {
			return persistedErr
		}
	default:
		if removeStackServicesErr := s.removeStackServices(ctx, stackName, services); removeStackServicesErr != nil {
			return removeStackServicesErr
		}
	}

	dockerClient, err := s.docker.GetClient(ctx)
	if err != nil {
		return fmt.Errorf("failed to connect to Docker: %w", err)
	}

	if removeStackResourcesErr := swarm.RemoveStackResources(ctx, dockerClient, stackName); removeStackResourcesErr != nil {
		return classifySwarmStackError(removeStackResourcesErr)
	}
	return nil
}

func swarmStopGracePeriod(containerSpec *mobySwarm.ContainerSpec) time.Duration {
	if containerSpec == nil || containerSpec.StopGracePeriod == nil {
		return 10 * time.Second
	}
	return *containerSpec.StopGracePeriod
}

func (s *Service) removeStackServices(ctx context.Context, stackName string, services []mobySwarm.Service) error {
	taskFilters := make(mobyClient.Filters).Add("label", fmt.Sprintf("%s=%s", types.SwarmStackNamespaceLabel, stackName))
	tasksResult, taskListErr := s.docker.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.TaskListResult, error) {
		return dockerClient.TaskList(ctx, mobyClient.TaskListOptions{Filters: taskFilters})
	})
	if taskListErr != nil {
		return fmt.Errorf("failed to list stack tasks: %w", taskListErr)
	}

	var stopGracePeriod time.Duration
	for _, task := range tasksResult.Items {
		if !slices.Contains(stoppedSwarmTaskStates, task.Status.State) {
			stopGracePeriod = max(stopGracePeriod, swarmStopGracePeriod(task.Spec.ContainerSpec))
		}
	}

	serviceIDs := make(map[string]struct{}, len(services))
	for _, service := range services {
		serviceIDs[service.ID] = struct{}{}
		stopGracePeriod = max(stopGracePeriod, swarmStopGracePeriod(service.Spec.TaskTemplate.ContainerSpec))
		if _, err := s.docker.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ServiceRemoveResult, error) {
			return dockerClient.ServiceRemove(ctx, service.ID, mobyClient.ServiceRemoveOptions{})
		}); err != nil && !errdefs.IsNotFound(err) {
			return fmt.Errorf("failed to remove swarm service %s: %w", service.Spec.Name, err)
		}
	}

	if err := s.waitForRemovedServiceTasks(ctx, stackName, serviceIDs, s.docker.CallTimeout(dockerInternal.TimeoutSwarm)+stopGracePeriod); err != nil {
		return err
	}

	return nil
}

func (s *Service) ListStackServicesPaginated(ctx context.Context, environmentID, stackName string, params pagination.QueryParams) ([]types.SwarmServiceSummary, pagination.Response, error) {
	if err := s.ensureManager(ctx); err != nil {
		return nil, pagination.Response{}, err
	}

	services, err := s.listStackServicesRaw(ctx, stackName)
	if err != nil {
		return nil, pagination.Response{}, err
	}
	if len(services) == 0 {
		if _, err = s.getPersistedStackSourceSummary(ctx, environmentID, stackName); err != nil {
			return nil, pagination.Response{}, err
		}
		return []types.SwarmServiceSummary{}, pagination.BuildResponse(0, 0, params), nil
	}

	return s.paginateServices(ctx, services, params)
}

func (s *Service) ListStackTasksPaginated(ctx context.Context, environmentID, stackName string, params pagination.QueryParams) ([]types.SwarmTaskSummary, pagination.Response, error) {
	if err := s.ensureManager(ctx); err != nil {
		return nil, pagination.Response{}, err
	}

	services, err := s.listStackServicesRaw(ctx, stackName)
	if err != nil {
		return nil, pagination.Response{}, err
	}
	if len(services) == 0 {
		if _, err = s.getPersistedStackSourceSummary(ctx, environmentID, stackName); err != nil {
			return nil, pagination.Response{}, err
		}
		return []types.SwarmTaskSummary{}, pagination.BuildResponse(0, 0, params), nil
	}

	filters := make(mobyClient.Filters)
	for _, service := range services {
		filters.Add("service", service.ID)
	}

	return s.listTasks(ctx, filters, params)
}

func (s *Service) RenderStackConfig(ctx context.Context, environmentID string, req types.SwarmStackRenderConfigRequest) (*types.SwarmStackRenderConfigResponse, error) {
	if err := s.ensureManager(ctx); err != nil {
		return nil, err
	}

	_, stackSourceDir, err := s.resolveSwarmStackSourceDir(ctx, environmentID, req.Name)
	if err != nil {
		return nil, err
	}
	dockerClient, err := s.docker.GetClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to Docker: %w", err)
	}
	pm := projects.NewPathMapperForConfiguredDirectory(
		ctx,
		s.settingsService.GetStringSetting(ctx, "swarmStackSourcesDirectory"),
		defaultSwarmStackSourceRootDir,
		dockerClient,
	)

	result, err := swarm.RenderStackConfig(ctx, swarm.StackRenderOptions{
		Name:              req.Name,
		ComposeContent:    req.ComposeContent,
		OverrideContent:   req.OverrideContent,
		EnvContent:        req.EnvContent,
		WorkingDir:        stackSourceDir,
		PathMapper:        pm,
		ProjectsDirectory: s.projectsDirectory(ctx),
	})
	if err != nil {
		return nil, classifySwarmStackError(err)
	}

	return &types.SwarmStackRenderConfigResponse{
		Name:            result.Name,
		RenderedCompose: result.RenderedCompose,
		Services:        result.Services,
		Networks:        result.Networks,
		Volumes:         result.Volumes,
		Configs:         result.Configs,
		Secrets:         result.Secrets,
		Warnings:        result.Warnings,
	}, nil
}

func (s *Service) StackState(ctx context.Context, environmentID, stackName string) (string, []mobySwarm.Service, error) {
	_, dir, err := s.resolveSwarmStackSourceDir(ctx, environmentID, stackName)
	if err != nil {
		return "", nil, err
	}
	services, err := s.listStackServicesRaw(ctx, stackName)
	return dir, services, err
}

func (s *Service) listStackServicesRaw(ctx context.Context, stackName string) ([]mobySwarm.Service, error) {
	stackName = strings.TrimSpace(stackName)
	if stackName == "" {
		return nil, errors.New("stack name is required")
	}

	stackFilter := make(mobyClient.Filters).Add("label", fmt.Sprintf("%s=%s", types.SwarmStackNamespaceLabel, stackName))
	servicesResult, err := s.docker.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ServiceListResult, error) {
		return dockerClient.ServiceList(ctx, mobyClient.ServiceListOptions{
			Filters: stackFilter,
			Status:  true,
		})
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list stack services: %w", err)
	}

	return servicesResult.Items, nil
}

func (s *Service) waitForRemovedServiceTasks(ctx context.Context, stackName string, serviceIDs map[string]struct{}, timeout time.Duration) error {
	if len(serviceIDs) == 0 {
		return nil
	}

	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	// Docker rejects a service filter naming a removed service, so filter by stack label.
	taskFilters := make(mobyClient.Filters).Add("label", fmt.Sprintf("%s=%s", types.SwarmStackNamespaceLabel, stackName))

	for {
		tasksResult, err := s.docker.Call(waitCtx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.TaskListResult, error) {
			return dockerClient.TaskList(ctx, mobyClient.TaskListOptions{Filters: taskFilters})
		})
		if err != nil {
			return fmt.Errorf("failed to list tasks while waiting for stack removal: %w", err)
		}

		hasActiveTasks := slices.ContainsFunc(tasksResult.Items, func(task mobySwarm.Task) bool {
			if _, removed := serviceIDs[task.ServiceID]; !removed {
				return false
			}
			return !slices.Contains(stoppedSwarmTaskStates, task.Status.State)
		})
		if !hasActiveTasks {
			return nil
		}

		select {
		case <-waitCtx.Done():
			return fmt.Errorf("timed out waiting for stack task convergence: %w", waitCtx.Err())
		case <-ticker.C:
		}
	}
}

func (s *Service) upsertStackSource(ctx context.Context, environmentID, stackName, composeContent, overrideContent, envContent string, files []types.SwarmSyncFile) error {
	stackName = strings.TrimSpace(stackName)
	if stackName == "" {
		return errors.New("stack name is required")
	}

	rootDir, stackSourceDir, err := s.resolveSwarmStackSourceDir(ctx, environmentID, stackName)
	if err != nil {
		return err
	}

	stackLogical, err := acfs.Root{Path: rootDir}.LogicalPath(stackSourceDir)
	if err != nil {
		return fmt.Errorf("swarm stack source directory is outside its root: %w", err)
	}
	if mkdirAllErr := (acfs.Host{}).MkdirAll(ctx, rootDir, kitfs.DirPerm); mkdirAllErr != nil {
		return fmt.Errorf("failed to create swarm stack source root: %w", mkdirAllErr)
	}
	if mkdirAllErr := (acfs.Root{Path: rootDir}).MkdirAll(ctx, stackLogical, kitfs.DirPerm); mkdirAllErr != nil {
		return fmt.Errorf("failed to create swarm stack source directory: %w", mkdirAllErr)
	}

	syncFiles := make([]projects.SyncFile, 0, len(files)+3)
	syncFiles = append(syncFiles, projects.SyncFile{
		RelativePath: swarmStackComposeFilename,
		Content:      []byte(composeContent),
	})
	if overrideContent != "" {
		syncFiles = append(syncFiles, projects.SyncFile{
			RelativePath: swarmStackOverrideFilename,
			Content:      []byte(overrideContent),
		})
	}
	if envContent != "" {
		syncFiles = append(syncFiles, projects.SyncFile{
			RelativePath: swarmStackEnvFilename,
			Content:      []byte(envContent),
		})
	}

	for _, file := range files {
		relativePath := filepath.ToSlash(filepath.Clean(file.RelativePath))
		if relativePath == "." {
			return errors.New("swarm stack file path is required")
		}
		if relativePath == swarmStackComposeFilename || relativePath == swarmStackOverrideFilename || relativePath == swarmStackEnvFilename {
			continue
		}
		syncFiles = append(syncFiles, projects.SyncFile{RelativePath: relativePath, Content: file.Content})
	}

	existingFiles := make([]string, 0)
	if _, walkErr := (acfs.Root{Path: stackSourceDir}).Walk(
		ctx,
		"/",
		acfs.WalkOptions{},
		func(entry acfs.Entry) error {
			if entry.IsDirectory || entry.IsSymlink {
				return nil
			}
			existingFiles = append(existingFiles, strings.TrimPrefix(entry.Path, "/"))
			return nil
		},
	); walkErr != nil {
		return fmt.Errorf("failed to inspect existing swarm stack files: %w", walkErr)
	}

	writtenFiles, err := projects.WriteSyncedDirectory(ctx, rootDir, stackSourceDir, syncFiles)
	if err != nil {
		return fmt.Errorf("failed to write swarm stack files: %w", err)
	}
	if cleanupRemovedFilesErr := projects.CleanupRemovedFiles(ctx, rootDir, stackSourceDir, existingFiles, writtenFiles); cleanupRemovedFilesErr != nil {
		return fmt.Errorf("failed to remove stale swarm stack files: %w", cleanupRemovedFilesErr)
	}

	return nil
}

// reservedFileContent returns content, or when it is empty the workspace file saved under the reserved name,
// so a file created as ".env" or "compose.override.yaml" is applied instead of silently dropped.
func reservedFileContent(content, filename string, files []types.SwarmSyncFile) string {
	index := slices.IndexFunc(files, func(file types.SwarmSyncFile) bool {
		return filepath.ToSlash(filepath.Clean(file.RelativePath)) == filename
	})
	if content != "" || index < 0 {
		return content
	}
	return string(files[index].Content)
}

func (s *Service) deleteStackSource(ctx context.Context, environmentID, stackName string) error {
	if strings.TrimSpace(stackName) == "" {
		return errors.New("stack name is required")
	}

	rootDir, stackSourceDir, err := s.resolveSwarmStackSourceDir(ctx, environmentID, stackName)
	if err != nil {
		return err
	}

	stackLogical, err := acfs.Root{Path: rootDir}.LogicalPath(stackSourceDir)
	if err != nil {
		return fmt.Errorf("swarm stack source directory is outside its root: %w", err)
	}
	if removeAllErr := (acfs.Root{Path: rootDir}).RemoveAll(ctx, stackLogical); removeAllErr != nil {
		return fmt.Errorf("failed to remove swarm stack source directory: %w", removeAllErr)
	}

	environmentDir := filepath.Dir(stackSourceDir)
	if environmentDir != rootDir {
		if removeErr := (acfs.Root{Path: rootDir}).Remove(ctx, path.Dir(stackLogical)); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			slog.DebugContext(ctx, "swarm stack source environment directory cleanup skipped", "dir", environmentDir, "error", removeErr)
		}
	}

	return nil
}

func (s *Service) resolveSwarmStackSourceDir(ctx context.Context, environmentID, stackName string) (string, string, error) {
	normalizedStackName := projects.SanitizeProjectName(strings.TrimSpace(stackName))
	if normalizedStackName == "" || strings.Trim(normalizedStackName, "_") == "" {
		return "", "", errors.New("invalid stack name")
	}

	rootDir, environmentDir, err := s.resolveSwarmStackSourceEnvironmentDir(ctx, environmentID)
	if err != nil {
		return "", "", err
	}

	stackSourceDir := filepath.Clean(filepath.Join(environmentDir, normalizedStackName))
	if !paths.IsSafeSubdirectory(rootDir, stackSourceDir) {
		return "", "", errors.New("swarm stack source path escapes storage root")
	}

	return rootDir, stackSourceDir, nil
}

func (s *Service) resolveSwarmStackSourceEnvironmentDir(ctx context.Context, environmentID string) (string, string, error) {
	normalizedEnvironmentID := projects.SanitizeProjectName(cmp.Or(strings.TrimSpace(environmentID), "0"))
	if normalizedEnvironmentID == "" || strings.Trim(normalizedEnvironmentID, "_") == "" {
		normalizedEnvironmentID = "0"
	}

	rootDir := paths.ResolveConfiguredContainerDirectory(ctx, s.settingsService.GetStringSetting(ctx, "swarmStackSourcesDirectory"), defaultSwarmStackSourceRootDir)

	environmentDir := filepath.Clean(filepath.Join(rootDir, normalizedEnvironmentID))
	if !paths.IsSafeSubdirectory(rootDir, environmentDir) {
		return "", "", errors.New("swarm stack source environment path escapes storage root")
	}

	return rootDir, environmentDir, nil
}

func classifySwarmStackError(err error) error {
	if errors.Is(err, swarm.ErrInvalidStack) {
		return common.Classify(common.ErrBadRequest, err)
	}
	return err
}
