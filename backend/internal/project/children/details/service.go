package details

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/compose/v5/pkg/api"
	"golang.org/x/sync/errgroup"

	mobyContainer "github.com/moby/moby/api/types/container"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/sys/cgroup"
	"kit.getarcane.app/updater/labels"
	"kit.getarcane.app/updater/refs"

	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	imageInternal "getarcane.dev/arcane/v3/internal/image"
	imageupdateInternal "getarcane.dev/arcane/v3/internal/imageupdate"
	"getarcane.dev/arcane/v3/pkg/iconcatalog"
	"getarcane.dev/arcane/v3/pkg/imageref"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/arcane/v3/pkg/selfcontainer"
	"getarcane.dev/types/v3"
)

type (
	IncludeFilesOptions struct {
		ComposeFile       string
		ProjectsDirectory string
		AutoInjectEnv     bool
	}

	Service struct {
		db            *database.DB
		dockerService *dockerInternal.DockerClientService
		imageService  *imageInternal.ImageService
	}
)

func New(db *database.DB, dockerService *dockerInternal.DockerClientService, imageService *imageInternal.ImageService) *Service {
	return &Service{
		db:            db,
		dockerService: dockerService,
		imageService:  imageService,
	}
}

func (s *Service) ComposeContainers(ctx context.Context) ([]mobyContainer.Summary, error) {
	containers, err := s.dockerService.ListContainers(ctx, false)
	if err != nil {
		return nil, err
	}
	composeContainers := make([]mobyContainer.Summary, 0, len(containers))
	for _, c := range containers {
		if _, compose := c.Labels[api.ProjectLabel]; compose {
			composeContainers = append(composeContainers, c)
		}
	}
	return composeContainers, nil
}

func RuntimeProjectName(fallback string, runtimeContainers []mobyContainer.Summary) string {
	if len(runtimeContainers) == 0 {
		return fallback
	}
	return cmp.Or(docker.ComposeProjectLabel(runtimeContainers[0].Labels), fallback)
}

func (s *Service) ComposeServices(
	ctx context.Context,
	composeProject *composeTypes.Project,
	runtimeContainers []mobyContainer.Summary,
	meta projects.ArcaneComposeMetadata,
	catalog string,
) ([]types.ProjectRuntimeService, error) {
	dockerHost, err := s.dockerService.DockerHost()
	if err != nil {
		return nil, err
	}
	runtimeName := RuntimeProjectName(composeProject.Name, runtimeContainers)
	containers, err := projects.ComposePs(ctx, types.ComposePsOptions{
		Project:    &composeTypes.Project{Name: runtimeName},
		DockerHost: dockerHost,
		All:        true,
	})
	if err != nil {
		slog.ErrorContext(ctx, "compose ps error", "projectName", runtimeName, "error", err)
		return nil, fmt.Errorf("failed to get compose services status: %w", err)
	}
	imageIDs := make(map[string]string, len(runtimeContainers))
	for _, c := range runtimeContainers {
		if c.ImageID != "" {
			imageIDs[c.ID] = c.ImageID
		}
	}
	currentContainerID, currentContainerErr := cgroup.CurrentContainerID()

	have := map[string]bool{}
	var services []types.ProjectRuntimeService
	for _, c := range containers {
		if c.Labels[projects.JobRunLabel] != "" || c.Labels[api.OneoffLabel] == "True" {
			continue
		}
		resolvedIcon := iconcatalog.Resolve(catalog, cmp.Or(
			projects.FindArcaneIconSet(c.Labels),
			meta.ServiceIconSets[c.Service],
			meta.ProjectIcon,
		))
		services = append(services, types.ProjectRuntimeService{
			Name:          c.Service,
			Image:         c.Image,
			Status:        string(c.State),
			ContainerID:   c.ID,
			ContainerName: c.Name,
			Ports:         projects.FormatPorts(c.Publishers),
			Health:        kit.Ternary(c.Health != "", new(string(c.Health)), nil),
			IconLightURL:  resolvedIcon.IconLightURL,
			IconDarkURL:   resolvedIcon.IconDarkURL,
			ServiceConfig: func() *composeTypes.ServiceConfig {
				if cfg, ok := composeProject.Services[c.Service]; ok {
					return &cfg
				}
				return nil
			}(),
			ContainerLabels: c.Labels,
			RedeployDisabled: labels.ShouldDisableArcaneServerRedeploy(labels.RedeployCheck{
				CurrentErr:         currentContainerErr,
				Labels:             c.Labels,
				ContainerID:        c.ID,
				CurrentContainerID: currentContainerID,
			}),
			ImageID:       imageIDs[c.ID],
			ExitedCleanly: strings.HasPrefix(c.Status, "Exited (0)"),
		})
		have[c.Service] = true
	}

	for _, svc := range composeProject.Services {
		if !have[svc.Name] {
			resolvedIcon := iconcatalog.Resolve(catalog, cmp.Or(
				meta.ServiceIconSets[svc.Name],
				meta.ProjectIcon,
			))
			services = append(services, types.ProjectRuntimeService{
				Name:          svc.Name,
				Image:         svc.Image,
				Status:        "stopped",
				Ports:         []string{},
				IconLightURL:  resolvedIcon.IconLightURL,
				IconDarkURL:   resolvedIcon.IconDarkURL,
				ServiceConfig: new(svc),
			})
		}
	}

	return services, nil
}

func IncludeFiles(ctx context.Context, opts IncludeFilesOptions) []types.ProjectIncludeFile {
	if strings.TrimSpace(opts.ComposeFile) == "" {
		return nil
	}

	// Loaded so include paths with ${VAR} references are expanded.
	envMap, _, _ := projects.NewEnvLoader(opts.ProjectsDirectory, filepath.Dir(opts.ComposeFile), opts.AutoInjectEnv).LoadEnvironment(ctx)

	includes, parseErr := projects.ParseIncludes(ctx, opts.ComposeFile, envMap, false)
	if parseErr != nil {
		slog.WarnContext(ctx, "Failed to parse includes", "error", parseErr, "path", opts.ComposeFile)
		return nil
	}
	var includeFiles []types.ProjectIncludeFile
	for _, inc := range includes {
		includeFiles = append(includeFiles, types.ProjectIncludeFile{
			Path:         inc.Path,
			RelativePath: inc.RelativePath,
		})
	}
	return includeFiles
}

func (s *Service) ContainerUpdateInfo(ctx context.Context, services []types.ProjectRuntimeService) map[string]*types.ImageUpdateInfo {
	var containers []mobyContainer.Summary
	for _, service := range services {
		if service.ContainerID != "" {
			containers = append(containers, mobyContainer.Summary{
				ID:      service.ContainerID,
				Image:   service.Image,
				ImageID: service.ImageID,
				Labels:  service.ContainerLabels,
			})
		}
	}
	scoped, err := s.imageService.GetUpdateInfoByContainers(ctx, containers)
	if err != nil {
		slog.WarnContext(ctx, "failed to fetch project container update info", "error", err)
		return nil
	}
	return scoped
}

func (s *Service) ServiceUpdateRecords(ctx context.Context, projectIDs []string) []imageupdateInternal.ImageUpdateRecord {
	if len(projectIDs) == 0 {
		return nil
	}
	var records []imageupdateInternal.ImageUpdateRecord
	if err := s.db.WithContext(ctx).Where("project_id <> ? AND project_id IN ?", "", projectIDs).Find(&records).Error; err != nil {
		slog.WarnContext(ctx, "failed to fetch project service update checks", "error", err)
		return nil
	}
	return records
}

func Logs(ctx context.Context, dockerHost, projectName string, logsChan chan<- string, opts types.LogStreamOptions) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()

	done := make(chan error, 2)

	go func() {
		// Closing the read half unblocks a pending pw.Write in ComposeLogs after an abandoned tail.
		defer cancel()
		defer func() { _ = pr.CloseWithError(io.ErrClosedPipe) }()

		reader := bufio.NewReaderSize(pr, 64*1024)
		var line []byte
		for {
			chunk, isPrefix, readErr := reader.ReadLine()
			if readErr != nil {
				done <- readErr
				return
			}
			line = append(line, chunk...)
			if isPrefix && len(line) < 1024*1024 {
				continue
			}
			select {
			case <-ctx.Done():
				done <- ctx.Err()
				return
			case logsChan <- string(line):
			}
			line = line[:0]
		}
	}()

	go func() {
		composeLogsErr := projects.ComposeLogs(ctx, dockerHost, projects.NormalizeProjectName(projectName), pw, opts)
		_ = pw.Close()
		done <- composeLogsErr
	}()

	for _, e := range []error{<-done, <-done} {
		if e != nil && !errors.Is(e, io.EOF) && !errors.Is(e, context.Canceled) {
			return e
		}
	}
	return nil
}

func MergeProjectContainerUpdateInfo(base map[string]*types.ImageUpdateInfo, services []types.ProjectRuntimeService, scoped map[string]*types.ImageUpdateInfo) map[string]*types.ImageUpdateInfo {
	result := make(map[string]*types.ImageUpdateInfo, len(base))
	maps.Copy(result, base)
	// Shared image results are dropped for references used only by services that opted out of update checks.
	monitored := make(map[string]bool)
	for _, service := range services {
		imageRef := strings.TrimSpace(service.Image)
		if imageRef == "" {
			continue
		}
		monitored[imageRef] = monitored[imageRef] || !imageref.IsUpdateCheckDisabled(service.ContainerLabels)
	}
	for imageRef, isMonitored := range monitored {
		if !isMonitored {
			delete(result, imageRef)
		}
	}
	seen := make(map[string]bool)
	for _, service := range services {
		info := scoped[service.ContainerID]
		if info == nil {
			continue
		}
		imageRef := strings.TrimSpace(service.Image)
		if imageRef == "" {
			continue
		}
		previous := kit.Ternary(seen[imageRef], result[imageRef], info)
		result[imageRef] = &types.ImageUpdateInfo{ //exhaustruct:enforce
			CheckTime: kit.Ternary(previous.CheckTime.After(info.CheckTime), previous.CheckTime, info.CheckTime),
			UpdateType: kit.Ternary(
				previous.LatestVersion != info.LatestVersion || previous.LatestDigest != info.LatestDigest || previous.UpdateType != info.UpdateType,
				"",
				info.UpdateType,
			),
			CurrentVersion: info.CurrentVersion,
			LatestVersion: kit.Ternary(
				previous.LatestVersion != info.LatestVersion || previous.LatestDigest != info.LatestDigest || previous.UpdateType != info.UpdateType,
				"",
				info.LatestVersion,
			),
			CurrentDigest: info.CurrentDigest,
			LatestDigest: kit.Ternary(
				previous.LatestVersion != info.LatestVersion || previous.LatestDigest != info.LatestDigest || previous.UpdateType != info.UpdateType,
				"",
				info.LatestDigest,
			),
			CurrentCreated: info.CurrentCreated,
			LatestCreated: kit.Ternary(
				previous.LatestVersion != info.LatestVersion || previous.LatestDigest != info.LatestDigest || previous.UpdateType != info.UpdateType,
				nil,
				info.LatestCreated,
			),
			Error:          cmp.Or(info.Error, previous.Error),
			BlockedReason:  cmp.Or(info.BlockedReason, previous.BlockedReason),
			AuthMethod:     info.AuthMethod,
			AuthUsername:   info.AuthUsername,
			AuthRegistry:   info.AuthRegistry,
			ResponseTimeMs: info.ResponseTimeMs,
			HasUpdate:      info.HasUpdate || previous.HasUpdate,
			Blocked:        info.Blocked || previous.Blocked,
			UsedCredential: info.UsedCredential,
		}
		seen[imageRef] = true
	}
	return result
}

func (s *Service) ConfiguredRuntimeServices(ctx context.Context, runtime ...[]types.ProjectRuntimeService) [][]types.ProjectRuntimeService {
	cli, err := s.dockerService.GetClient(ctx)
	if err != nil {
		return runtime
	}
	resolved := make([][]types.ProjectRuntimeService, len(runtime))
	var inspections errgroup.Group
	inspections.SetLimit(8)
	for i, services := range runtime {
		resolved[i] = slices.Clone(services)
		for j, service := range services {
			if !refs.IsImageIDLikeReference(service.Image) || ctx.Err() != nil {
				continue
			}
			inspections.Go(func() error {
				resolved[i][j].Image = imageref.ConfiguredImage(ctx, cli, mobyContainer.Summary{
					ID:    service.ContainerID,
					Image: service.Image,
				})
				return nil
			})
		}
	}
	_ = inspections.Wait()
	return resolved
}

func ConfiguredRuntimeServiceUpdateInfo(services []composeTypes.ServiceConfig, runtime []types.ProjectRuntimeService, scoped map[string]*types.ImageUpdateInfo) map[string]*types.ImageUpdateInfo {
	configs := make(map[string]composeTypes.ServiceConfig, len(services))
	for _, service := range services {
		configs[service.Name] = service
	}
	grouped := make(map[string][]types.ProjectRuntimeService)
	for _, service := range runtime {
		config, ok := configs[cmp.Or(service.Name, docker.ComposeServiceLabel(service.ContainerLabels))]
		if !ok || scoped[service.ContainerID] == nil {
			continue
		}
		if imageref.UpdatePolicyKey(config.Image, config.Labels) != imageref.UpdatePolicyKey(service.Image, service.ContainerLabels) {
			continue
		}
		grouped[config.Name] = append(grouped[config.Name], types.ProjectRuntimeService{
			ContainerLabels: service.ContainerLabels,
			Image:           config.Image,
			ContainerID:     service.ContainerID,
		})
	}
	result := make(map[string]*types.ImageUpdateInfo, len(grouped))
	for name, replicas := range grouped {
		result[name] = MergeProjectContainerUpdateInfo(nil, replicas, scoped)[strings.TrimSpace(configs[name].Image)]
	}
	return result
}

func ExcludeHiddenRuntimeServices(details []types.Project) ([][]types.ProjectRuntimeService, map[string]map[string]bool, map[string]map[string]bool) {
	visibleByIndex := make([][]types.ProjectRuntimeService, len(details))
	hiddenServicesByProjectID := make(map[string]map[string]bool)
	hiddenRefsByProjectID := make(map[string]map[string]bool)
	for i := range details {
		hiddenServices := make(map[string]bool)
		hiddenRefs := make(map[string]bool)
		visibleServices := make([]types.ProjectRuntimeService, 0, len(details[i].RuntimeServices))
		for _, service := range details[i].RuntimeServices {
			if hidden, _ := kit.ParseBool(service.ContainerLabels[selfcontainer.HiddenResourceLabel]); hidden {
				hiddenServices[service.Name] = true
				hiddenRefs[service.Image] = true
				continue
			}
			visibleServices = append(visibleServices, service)
		}
		for _, service := range visibleServices {
			delete(hiddenServices, service.Name)
			delete(hiddenRefs, service.Image)
		}
		hiddenServicesByProjectID[details[i].ID] = hiddenServices
		hiddenRefsByProjectID[details[i].ID] = hiddenRefs
		visibleByIndex[i] = visibleServices
	}
	return visibleByIndex, hiddenServicesByProjectID, hiddenRefsByProjectID
}

func SelectedOverridePath(ctx context.Context, projectPath string, composeSelection []string) string {
	overridePath := projects.DetectComposeOverrideFile(ctx, projectPath)
	if overridePath == "" || len(composeSelection) == 0 {
		return overridePath
	}
	// Full paths keep a same-named subdirectory file from matching.
	absOverride, err := filepath.Abs(filepath.Clean(overridePath))
	if err != nil || !slices.Contains(composeSelection, absOverride) {
		return ""
	}
	return overridePath
}

func ComposeSelectionRelativePaths(projectPath string, selection []string) []string {
	if len(selection) <= 1 {
		return nil
	}
	rels := make([]string, 0, len(selection))
	for _, f := range selection {
		rel, err := filepath.Rel(projectPath, f)
		rels = append(rels, kit.Ternary(err == nil, rel, filepath.Base(f)))
	}
	return rels
}
