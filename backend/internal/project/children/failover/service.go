package failover

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	composeTypes "github.com/compose-spec/compose-go/v2/types"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/docker/streams/agg"
	"kit.getarcane.app/mapping"
	"kit.getarcane.app/sys/crypto"
	"kit.getarcane.app/updater/labels"

	"getarcane.dev/arcane/v3/internal/database"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	"getarcane.dev/arcane/v3/internal/project/children/transfer"
	"getarcane.dev/arcane/v3/internal/scheduler/flow"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

type (
	Dependencies struct {
		DB           *database.DB
		Environments *environmentInternal.EnvironmentService
		Events       *eventInternal.EventService
		Tunnels      *agent.TunnelRegistry
		Environment  func(environmentID string) transfer.Environment
		Timeout      func() time.Duration
	}

	Service struct {
		deps     Dependencies
		flow     *flow.Engine
		workflow *flow.Workflow
	}

	workload struct {
		kind       string
		name       string
		id         string
		containers []types.ContainerSummary
		project    types.Project
	}

	definition struct {
		Backup    *types.ProjectBackup `json:"backup,omitempty"`
		Container *types.Container     `json:"container,omitempty"`
		Project   string               `json:"project,omitempty"`
		Directory string               `json:"directory,omitempty"`
		Networks  []types.Network      `json:"networks,omitempty"`
		Archive   []byte               `json:"archive,omitempty"`
	}

	assessment struct {
		reason     string
		detail     string
		definition definition
	}
)

const (
	kindProject   = "project"
	kindContainer = "container"

	statusProtected   = "protected"
	statusUnprotected = "unprotected"
	statusMoving      = "moving"
	statusMoved       = "moved"
	statusFailed      = "failed"
	reasonFailed      = "failed"

	maxArchiveSize    = 5 << 20
	offlineDelay      = 2 * time.Minute
	maxRetryDelay     = time.Hour
	settleDelay       = 15 * time.Second
	reconcileInterval = 30 * time.Second

	agentPrefix       = "/api/agents/" + environmentInternal.LocalEnvironmentID
	swarmServiceLabel = "com.docker.swarm.service.id"
	failoverLabel     = "com.getarcaneapp.arcane.failover"

	composeDirectoryLabel = "com.docker.compose.project.working_dir"
)

var (
	watchedChanges  = []string{"all", "container", "project", "network", "gitops", "environment"}
	fileChanges     = []string{"all", "project", "gitops"}
	builtinNetworks = []string{"default", "bridge", "host", "none"}
	hostClockFiles  = []string{"/etc/localtime", "/etc/timezone"}
)

func New(deps Dependencies) *Service {
	return &Service{deps: deps}
}

func (s *Service) List(ctx context.Context, environmentID string) ([]types.FailoverWorkload, error) {
	rows, err := s.deps.DB.ListFailoverWorkloads(ctx, environmentID)
	if err != nil {
		return nil, fmt.Errorf("list failover workloads: %w", err)
	}
	workloads := make([]types.FailoverWorkload, 0, len(rows))
	for _, row := range rows {
		targetName := ""
		if row.TargetEnvironmentID != "" {
			targetName = s.deps.Environments.ResolveEnvironmentName(ctx, row.TargetEnvironmentID)
		}
		workloads = append(workloads, types.FailoverWorkload{ //exhaustruct:enforce
			BackupAt:              row.BackupAt,
			Kind:                  row.Kind,
			Name:                  row.Name,
			Status:                row.Status,
			Reason:                row.Reason,
			Detail:                row.Detail,
			TargetEnvironmentID:   row.TargetEnvironmentID,
			TargetEnvironmentName: targetName,
		})
	}
	return workloads, nil
}

func (s *Service) Watch(ctx context.Context, relayChanges func(context.Context, *authz.PermissionSet)) {
	agg.ReconcilePollersByKey(ctx, agg.PollerConfig[database.Environment]{
		List: s.deps.DB.ListFailoverEnvironments,
		Key: func(environment database.Environment) string {
			return environment.ID
		},
		Version: func(environment database.Environment) string {
			return strconv.FormatBool(environment.Failover)
		},
		Run: func(ctx context.Context, environment database.Environment) {
			go relayChanges(ctx, authz.EnvironmentPermissionSet(environment.ID))
			s.watch(ctx, environment)
		},
		Label:    "failover",
		Interval: reconcileInterval,
	})
}

func (s *Service) watch(ctx context.Context, environment database.Environment) {
	changes := make(chan types.EnvironmentChanges, 1)
	defer s.deps.Events.Changes.Subscribe(func(change types.EnvironmentChanges) {
		if change.EnvironmentID != environment.ID {
			return
		}
		select {
		case <-changes:
		default:
		}
		select {
		case changes <- change:
		default:
		}
	})()
	connections, unsubscribe := s.deps.Environments.SubscribeRuntimeChanges()
	defer unsubscribe()

	online := s.deps.Tunnels.Active(environment.ID).IsPresent()
	settle := time.After(0)
	var down <-chan time.Time
	if !online {
		down = time.After(offlineDelay)
	}
	retryDelay := offlineDelay
	filesChanged := true
	waiting := false
	var seen, seenFiles uint64
	for {
		select {
		case <-ctx.Done():
			return
		case <-connections:
			connected := s.deps.Tunnels.Active(environment.ID).IsPresent()
			switch {
			case connected && !online:
				settle, down, filesChanged = time.After(0), nil, true
			case !connected && online:
				down, retryDelay = time.After(offlineDelay), offlineDelay
			case connected && waiting:
				settle = time.After(0)
			}
			online = connected
		case change := <-changes:
			revision, fileRevision := latest(change, watchedChanges), latest(change, fileChanges)
			if revision > seen && settle == nil {
				settle = time.After(settleDelay)
			}
			filesChanged = filesChanged || fileRevision > seenFiles
			seen, seenFiles = max(seen, revision), max(seenFiles, fileRevision)
		case <-down:
			retryDelay = min(2*retryDelay, maxRetryDelay)
			down = time.After(retryDelay)
			if !environment.Failover {
				continue
			}
			if err := s.start(ctx, environment); err != nil {
				slog.WarnContext(ctx, "Failed to move the workloads of an offline agent", "environmentId", environment.ID, "error", err)
			}
		case <-settle:
			settle = nil
			if !online {
				continue
			}
			var err error
			waiting, err = s.removeMoved(ctx, environment)
			if err == nil && environment.Failover {
				err = s.refresh(ctx, environment.ID, filesChanged)
			}
			if err != nil {
				slog.WarnContext(ctx, "Failed to refresh the stored workloads of an agent", "environmentId", environment.ID, "error", err)
				settle = time.After(settleDelay)
				continue
			}
			filesChanged = false
		}
	}
}

func latest(change types.EnvironmentChanges, kinds []string) uint64 {
	var revision uint64
	for _, kind := range kinds {
		revision = max(revision, change.Kinds[kind])
	}
	return revision
}

func (s *Service) containers(ctx context.Context, environmentID string) ([]types.ContainerSummary, error) {
	var page types.Paginated[types.ContainerSummary]
	err := s.deps.Environments.ProxyJSONRequest(ctx, environmentID, http.MethodGet, agentPrefix+"/containers?limit=-1&includeHidden=true", nil, &page)
	return page.Data, err
}

func (s *Service) refresh(ctx context.Context, environmentID string, filesChanged bool) error {
	containers, err := s.containers(ctx, environmentID)
	if err != nil {
		return fmt.Errorf("list containers: %w", err)
	}
	managed, err := s.deps.Environment(environmentID).Projects(ctx, "")
	if err != nil {
		return fmt.Errorf("list projects: %w", err)
	}
	stored, err := s.deps.DB.ListFailoverWorkloads(ctx, environmentID)
	if err != nil {
		return fmt.Errorf("load stored workloads: %w", err)
	}
	var rows []database.CreateFailoverWorkloadParams
	for _, found := range group(environmentID, containers, managed) {
		var previous definition
		index := slices.IndexFunc(stored, func(row database.FailoverWorkload) bool { return row.ResourceID == found.id })
		if index >= 0 && (stored[index].Status == statusMoving || stored[index].Status == statusMoved) {
			continue
		}
		if index >= 0 && !filesChanged {
			if previous, err = decode(stored[index].Definition); err != nil {
				return fmt.Errorf("read the stored definition of %s: %w", found.name, err)
			}
		}
		assessed, assessErr := s.assess(ctx, environmentID, found, previous)
		if assessErr != nil && !s.deps.Tunnels.Active(environmentID).IsPresent() {
			return fmt.Errorf("check workload %s: %w", found.name, assessErr)
		}
		if assessErr != nil {
			assessed = assessment{reason: reasonFailed, detail: assessErr.Error()}
		}
		encoded := ""
		if assessed.reason == "" {
			plain, encodeErr := json.Marshal(assessed.definition)
			if encodeErr != nil {
				return fmt.Errorf("encode workload %s: %w", found.name, encodeErr)
			}
			if encoded, err = crypto.Encrypt(string(plain)); err != nil {
				return fmt.Errorf("encrypt workload %s: %w", found.name, err)
			}
		}
		rows = append(rows, database.CreateFailoverWorkloadParams{ //exhaustruct:enforce
			EnvironmentID:       environmentID,
			ResourceID:          found.id,
			Kind:                found.kind,
			Name:                found.name,
			Status:              kit.Ternary(assessed.reason == "", statusProtected, statusUnprotected),
			Reason:              assessed.reason,
			Detail:              assessed.detail,
			Definition:          encoded,
			BackupAt:            kit.FromPtr(assessed.definition.Backup).CompletedAt,
			TargetEnvironmentID: "",
		})
	}
	storeErr := s.deps.DB.InTx(ctx, func(tx *database.Queries) error {
		current, lockErr := tx.GetEnvironmentForUpdate(ctx, environmentID)
		if lockErr != nil {
			return fmt.Errorf("lock the agent: %w", lockErr)
		}
		if deleteErr := tx.DeleteFailoverWorkloads(ctx, environmentID); deleteErr != nil {
			return fmt.Errorf("replace stored workloads: %w", deleteErr)
		}
		if !current.Failover {
			return nil
		}
		for _, row := range rows {
			if createErr := tx.CreateFailoverWorkload(ctx, row); createErr != nil {
				return fmt.Errorf("store workload %s: %w", row.Name, createErr)
			}
		}
		return nil
	})
	s.deps.Events.PublishChange(environmentID, "failover")
	return storeErr
}

func decode(encrypted string) (definition, error) {
	var stored definition
	if encrypted == "" {
		return stored, nil
	}
	plain, err := crypto.Decrypt(encrypted)
	if err != nil {
		return stored, err
	}
	err = json.Unmarshal([]byte(plain), &stored)
	return stored, err
}

func identity(environmentID string, container types.ContainerSummary) string {
	plain, err := crypto.Decrypt(container.Labels[failoverLabel])
	id, moved := strings.CutPrefix(plain, environmentID+"/")
	return kit.Ternary(err == nil && moved, id, container.ID)
}

func group(environmentID string, containers []types.ContainerSummary, managed []types.Project) []workload {
	byKey := map[string]workload{}
	skipped := map[string]bool{}
	for _, container := range containers {
		if container.Labels[swarmServiceLabel] != "" || len(container.Names) == 0 {
			continue
		}
		found := workload{
			kind: kindContainer,
			name: strings.TrimPrefix(container.Names[0], "/"),
			id:   identity(environmentID, container),
		}
		if name := docker.ComposeProjectLabel(container.Labels); name != "" {
			found = workload{kind: kindProject, name: name, id: kindProject + "/" + name}
			if index := slices.IndexFunc(managed, func(project types.Project) bool { return composeName(project) == name }); index >= 0 {
				found.project, found.id = managed[index], managed[index].ID
			}
		}
		skipped[found.id] = skipped[found.id] || labels.IsArcaneContainer(container.Labels)
		found.containers = slices.Concat(byKey[found.id].containers, []types.ContainerSummary{container})
		byKey[found.id] = found
	}
	maps.DeleteFunc(byKey, func(id string, _ workload) bool { return skipped[id] })
	return slices.Collect(maps.Values(byKey))
}

func composeName(project types.Project) string {
	return cmp.Or(project.ComposeName, projects.NormalizeProjectName(project.Name))
}

func (w workload) running() bool {
	return slices.ContainsFunc(w.containers, func(container types.ContainerSummary) bool {
		return container.State != "exited" && container.State != "created" && container.State != "dead"
	})
}

func (s *Service) assess(ctx context.Context, environmentID string, found workload, previous definition) (assessment, error) {
	if !found.running() {
		return assessment{reason: "stopped"}, nil
	}
	var images []string
	for _, container := range found.containers {
		if !slices.Contains(images, container.ImageID) {
			images = append(images, container.ImageID)
		}
	}
	for _, image := range images {
		var detail types.ApiResponse[types.ImageDetailSummary]
		if err := s.deps.Environments.ProxyJSONRequest(ctx, environmentID, http.MethodGet, agentPrefix+"/images/"+url.PathEscape(image), nil, &detail); err != nil {
			return assessment{}, fmt.Errorf("inspect image: %w", err)
		}
		if kit.PointerToOption(detail.Data.LocalOnly).OrElse(true) {
			return assessment{reason: "localImage", detail: slices.Concat(detail.Data.RepoTags, []string{image})[0]}, nil
		}
	}
	if found.kind == kindContainer {
		return s.assessContainer(ctx, environmentID, found.containers[0])
	}
	return s.assessProject(ctx, environmentID, found, previous)
}

func (s *Service) assessContainer(ctx context.Context, environmentID string, container types.ContainerSummary) (assessment, error) {
	for _, mount := range container.Mounts {
		if mount.Type != composeTypes.VolumeTypeTmpfs && (mount.RW || !slices.Contains(hostClockFiles, mount.Source)) {
			return assessment{
				reason: kit.Ternary(mount.Type == composeTypes.VolumeTypeBind, "bindMount", "volume"),
				detail: cmp.Or(mount.Name, mount.Source),
			}, nil
		}
	}
	var response types.ApiResponse[types.ContainerEditConfig]
	if err := s.deps.Environments.ProxyJSONRequest(ctx, environmentID, http.MethodGet, agentPrefix+"/containers/"+url.PathEscape(container.ID)+"/config", nil, &response); err != nil {
		return assessment{}, fmt.Errorf("read container settings: %w", err)
	}
	config := response.Data
	if len(config.Unsupported) > 0 {
		return assessment{reason: "settings", detail: strings.Join(config.Unsupported, ", ")}, nil
	}
	if strings.HasPrefix(config.HostConfig.NetworkMode, "container:") {
		return assessment{reason: "network", detail: config.HostConfig.NetworkMode}, nil
	}
	hostConfig, err := mapping.MapOne[types.ContainerEditConfigHostConfig, types.ContainerHostConfigCreate](config.HostConfig)
	if err != nil {
		return assessment{}, fmt.Errorf("map host settings: %w", err)
	}
	endpoints := map[string]types.ContainerEndpointSettingsCreate{}
	for name, endpoint := range config.Networks {
		if !slices.Contains(builtinNetworks, name) {
			endpoints[name] = types.ContainerEndpointSettingsCreate(endpoint)
		}
	}
	networks, unsupported, err := s.networks(ctx, environmentID, slices.Sorted(maps.Keys(endpoints)))
	if err != nil {
		return assessment{}, err
	}
	return assessment{
		reason: kit.Ternary(unsupported != "", "network", ""),
		detail: unsupported,
		definition: definition{
			Networks: networks,
			Container: &types.Container{
				Labels:           config.Labels,
				Healthcheck:      config.Healthcheck,
				HostConfig:       &hostConfig,
				NetworkingConfig: &types.ContainerNetworkingConfigCreate{EndpointsConfig: endpoints},
				Name:             config.Name,
				Image:            config.Image,
				WorkingDir:       config.WorkingDir,
				User:             config.User,
				Hostname:         config.Hostname,
				Command:          config.Command,
				Entrypoint:       config.Entrypoint,
				Environment:      config.Environment,
			},
		},
	}, nil
}

func (s *Service) networks(ctx context.Context, environmentID string, names []string) (networks []types.Network, unsupported string, err error) {
	for _, name := range names {
		network, exists, inspectErr := s.deps.Environment(environmentID).Network(ctx, name)
		if inspectErr != nil {
			return nil, "", fmt.Errorf("inspect network %s: %w", name, inspectErr)
		}
		if !exists || network.Driver != "bridge" {
			return nil, name, nil
		}
		networks = append(networks, transfer.NetworkDefinition(network))
	}
	return networks, "", nil
}

func (s *Service) assessProject(ctx context.Context, environmentID string, found workload, previous definition) (assessment, error) {
	source := s.deps.Environment(environmentID)
	if found.project.ID == "" {
		return assessment{reason: "unmanaged"}, nil
	}
	if kit.FromPtr(found.project.GitOpsManagedBy) != "" {
		return assessment{reason: "gitops"}, nil
	}
	project, err := source.Project(ctx, found.id)
	if err != nil {
		return assessment{}, fmt.Errorf("load project: %w", err)
	}
	if project.ComposeName == "" {
		return assessment{}, errors.New("the compose files cannot be loaded")
	}
	writable := ""
	var binds []composeTypes.ServiceVolumeConfig
	for _, service := range project.Services {
		for _, mount := range service.Volumes {
			if mount.Type != composeTypes.VolumeTypeBind {
				continue
			}
			binds = append(binds, mount)
			switch {
			case mount.ReadOnly && slices.Contains(hostClockFiles, mount.Source):
			case !kit.FilePathMatches(filepath.Clean(mount.Source), filepath.Clean(project.Path)):
				return assessment{reason: "bindMount", detail: mount.Source}, nil
			case !mount.ReadOnly:
				writable = mount.Source
			}
		}
	}
	var names, volumes []string
	for _, volume := range project.Volumes {
		volumes = append(volumes, volume.Name)
	}
	for _, container := range found.containers {
		for _, mount := range container.Mounts {
			switch {
			case mount.Type == composeTypes.VolumeTypeVolume:
				volumes = append(volumes, mount.Name)
			case mount.Type == composeTypes.VolumeTypeBind && !slices.ContainsFunc(binds, func(declared composeTypes.ServiceVolumeConfig) bool {
				return declared.Target == mount.Destination && declared.ReadOnly != mount.RW &&
					strings.HasSuffix(mount.Source, strings.TrimPrefix(declared.Source, filepath.Clean(project.Path)))
			}):
				return assessment{reason: "bindMount", detail: mount.Source}, nil
			}
		}
	}
	external := slices.DeleteFunc(slices.Collect(maps.Values(project.Networks)), func(network composeTypes.NetworkConfig) bool {
		return !bool(network.External)
	})
	for _, network := range external {
		names = append(names, network.Name)
	}
	networks, unsupported, err := s.networks(ctx, environmentID, names)
	if err != nil {
		return assessment{}, err
	}
	if unsupported != "" {
		return assessment{reason: "network", detail: unsupported}, nil
	}
	protected := assessment{
		definition: definition{
			Project:   project.Name,
			Directory: found.containers[0].Labels[composeDirectoryLabel],
			Networks:  networks,
			Archive:   previous.Archive,
		},
	}
	if writable != "" || len(volumes) > 0 {
		backup, findErr := s.backup(ctx, environmentID, project.ID, volumes)
		protected.definition.Backup, protected.definition.Archive = backup, nil
		if backup == nil {
			protected.reason = kit.Ternary(len(volumes) > 0, "volume", "writableBindMount")
			protected.detail = slices.Concat(volumes, []string{writable})[0]
		}
		return protected, findErr
	}
	if protected.definition.Archive != nil {
		return protected, nil
	}
	session, err := source.ExportProject(ctx, project.ID, types.ExportProjectArchive{}, types.SystemUser)
	if err != nil {
		return assessment{}, fmt.Errorf("export project files: %w", err)
	}
	defer func() { _ = source.DeleteUpload(context.WithoutCancel(ctx), session.Kind, session.ID) }()
	if session.Size > maxArchiveSize {
		return assessment{reason: "tooLarge"}, nil
	}
	protected.definition.Archive, err = source.ReadChunk(ctx, session.Kind, session.ID, 0)
	return protected, err
}

func (s *Service) backup(ctx context.Context, environmentID, projectID string, volumes []string) (*types.ProjectBackup, error) {
	var page types.Paginated[types.ProjectBackup]
	if err := s.deps.Environments.ProxyJSONRequest(ctx, environmentID, http.MethodGet, agentPrefix+"/projects/"+url.PathEscape(projectID)+"/backups?limit=-1", nil, &page); err != nil {
		return nil, fmt.Errorf("list project backups: %w", err)
	}
	var newest *types.ProjectBackup
	for _, candidate := range page.Data {
		usable := candidate.Status == types.VolumeBackupStatusSucceeded && candidate.CompletedAt != nil && candidate.Files &&
			candidate.RemoteSnapshotID != "" && kit.PointerToOption(candidate.RemoteAvailable).OrElse(true)
		missing := slices.ContainsFunc(volumes, func(name string) bool {
			return !slices.ContainsFunc(candidate.Volumes, func(volume types.ProjectBackupVolume) bool {
				return volume.Included && volume.Name == name
			})
		})
		partial := slices.ContainsFunc(candidate.Volumes, func(volume types.ProjectBackupVolume) bool { return !volume.Included })
		if usable && !missing && !partial && (newest == nil || candidate.CreatedAt.After(newest.CreatedAt)) {
			newest = &candidate
		}
	}
	return newest, nil
}
