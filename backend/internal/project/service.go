package project

import (
	"bufio"
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"github.com/containerd/errdefs"
	composeapi "github.com/docker/compose/v5/pkg/api"
	"go.uber.org/fx"
	"golang.org/x/sync/errgroup"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/fs"
	"kit.getarcane.app/sys/cgroup"
	"kit.getarcane.app/updater"
	"kit.getarcane.app/updater/labels"
	"kit.getarcane.app/updater/pkg/utils/tagpolicy"
	"kit.getarcane.app/updater/refs"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	imageInternal "getarcane.dev/arcane/v3/internal/image"
	imageupdateInternal "getarcane.dev/arcane/v3/internal/imageupdate"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/internal/project/children/deployment"
	projectdetails "getarcane.dev/arcane/v3/internal/project/children/details"
	"getarcane.dev/arcane/v3/internal/project/children/lifecycle"
	"getarcane.dev/arcane/v3/internal/project/children/listing"
	projectstatus "getarcane.dev/arcane/v3/internal/project/children/status"
	projectsync "getarcane.dev/arcane/v3/internal/project/children/sync"
	"getarcane.dev/arcane/v3/internal/project/children/tags"
	"getarcane.dev/arcane/v3/internal/project/children/update"
	"getarcane.dev/arcane/v3/internal/project/children/workspace"
	registryInternal "getarcane.dev/arcane/v3/internal/registry"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	uploadInternal "getarcane.dev/arcane/v3/internal/upload"
	volumeInternal "getarcane.dev/arcane/v3/internal/volume"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/iconcatalog"
	"getarcane.dev/arcane/v3/pkg/imageref"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/paths"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/arcane/v3/pkg/selfcontainer"
	"getarcane.dev/arcane/v3/pkg/sqlite"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/arcane/v3/pkg/volumes"
	workspacepkg "getarcane.dev/arcane/v3/pkg/workspace"
	"getarcane.dev/types/v3"
)

type (
	RedeployRequest struct {
		Options   *types.ProjectDeployOptions
		Sync      *GitOpsSync
		Actor     types.Actor
		ProjectID string
	}

	ProjectService struct {
		composeCoordinator types.ComposeCoordinator

		parsedCompose types.ComposeCache[*composeTypes.Project]
		// metaCache is validated by compose/include/env file mtimes, not a TTL, since each entry costs a full compose load.
		metaCache types.ComposeCache[projects.ArcaneComposeMetadata]
		// composeIdentities lets a sync re-parse only projects whose compose or env files changed.
		composeIdentities types.ComposeCache[types.ComposeIdentity]

		db                       *database.DB
		settingsService          *settingsInternal.SettingsService
		eventService             *eventInternal.EventService
		imageService             *imageInternal.ImageService
		dockerService            *dockerInternal.DockerClientService
		lifecycleService         *LifecycleService
		workspace                *workspace.Service
		details                  *projectdetails.Service
		listing                  *listing.Service
		statuses                 *projectstatus.Service
		deployment               *deployment.Service
		updates                  *update.Service
		containerRegistryService *registryInternal.ContainerRegistryService
		uploads                  *uploadInternal.UploadService
		config                   *config.Config
		Deployments              *concurrency.Signal[types.NotificationDispatchDeployment]
		FilesChanged             *concurrency.Signal[string]
		Deleted                  *concurrency.Signal[string]
		VolumeRenaming           *concurrency.Signal[VolumeRenameLease]

		opLock concurrency.KeyedMutex

		composeNames composeNameCache

		// syncMu keeps one sync's discovery walk and cleanup pass from interleaving with another's.
		syncMu sync.Mutex
	}

	VolumeRenameLease struct {
		Ctx   context.Context
		Done  <-chan struct{}
		Names []string
	}

	CreateProjectOptions struct {
		EnvContent      *string
		GitOpsSync      *GitOpsSync
		Uploads         map[int][]byte
		TagColors       map[string]types.ProjectTagColor
		Restore         func(ctx context.Context, projectPath string) error
		Actor           types.Actor
		Manifest        types.CreateProjectWorkspaceManifest
		Name            string
		ComposeContent  string
		ComposeFileName string
		Directory       string
		Archive         io.Reader
		ID              string
		Tags            []string
		ExactName       bool
	}

	projectArchiveUnpack struct {
		Archive            io.Reader
		Staged             string
		ProjectsDirectory  string
		GlobalEnvDirectory string
		ProjectPath        string
		DirName            string
		Name               string
	}

	GitOpsProjectRequest struct {
		Sync      *GitOpsSync
		Project   *database.Project
		Promote   func(context.Context) error
		Actor     types.Actor
		SkipEvent bool
	}

	ProjectServiceParams struct {
		DB                       *database.DB
		SettingsService          *settingsInternal.SettingsService
		EventService             *eventInternal.EventService
		ImageService             *imageInternal.ImageService
		ImageUpdateService       *imageupdateInternal.ImageUpdateService
		DockerService            *dockerInternal.DockerClientService
		BuildService             builder
		LifecycleService         *LifecycleService
		ContainerRegistryService *registryInternal.ContainerRegistryService
		Uploads                  *uploadInternal.UploadService
		Config                   *config.Config
		KVService                *kvInternal.KVService
	}

	// The pre-deploy script is trusted like the repo's compose.yaml; configuring its path is the trust event.
	LifecycleService struct {
		db              *database.DB
		settingsService *settingsInternal.SettingsService
		eventService    *eventInternal.EventService
		hooks           *lifecycle.Service
	}

	LifecycleServiceParams struct {
		fx.In

		DB              *database.DB
		SettingsService *settingsInternal.SettingsService
		EventService    *eventInternal.EventService
		DockerService   *dockerInternal.DockerClientService
		ImageService    *imageInternal.ImageService
	}

	ServiceUpdateOptions struct {
		PatchTargets map[string]string // Approved container ID to project/service; nil for normal updates.
		PinnedImages map[string]string
		User         types.Actor
		Services     []string
		DiscoverTags bool
		// The updater verifies each replacement after Compose returns.
		DeferPrune bool
		// KeepLocalImages continues with the local image when a pull fails.
		KeepLocalImages bool
	}

	ProjectTagUpdate struct {
		Name     string
		Color    types.ProjectTagColor
		Attached bool
	}
)

const (
	maxConcurrentComposeReads = 8
	leaseWaitTimeout          = 30 * time.Second
)

var (
	composeStopProjectServices = projects.ComposeStop
	composeUpProjectServices   = projects.ComposeUp
)

func (s *ProjectService) EnsureGitOpsProjectLinked(ctx context.Context, gitOpsSync *GitOpsSync, project *database.Project) error {
	if gitOpsSync == nil || project == nil {
		return nil
	}
	if kit.FromPtr(project.GitOpsManagedBy) != "" && kit.FromPtr(project.GitOpsManagedBy) != gitOpsSync.ID {
		return fmt.Errorf("project %s is already managed by a different GitOps sync", project.ID)
	}

	if kit.FromPtr(gitOpsSync.ProjectID) != project.ID || kit.FromPtr(project.GitOpsManagedBy) != gitOpsSync.ID {
		if err := s.db.InTx(ctx, func(tx *database.Queries) error {
			return linkGitOpsProject(ctx, tx, gitOpsSync, project)
		}); err != nil {
			return err
		}
	}
	gitOpsSync.ProjectID = &project.ID
	return nil
}

func (s *ProjectService) ValidateComposeDirectory(ctx context.Context, projectName, projectPath, composeFileName string) (int, error) {
	env := s.newProjectMetadataEnv(ctx, nil)
	if env.projectsDirectoryErr != nil {
		return 0, env.projectsDirectoryErr
	}
	composeProject, err := projects.LoadComposeProject(ctx, projects.LoadOptions{
		ComposeFile:       filepath.Join(projectPath, composeFileName),
		ProjectName:       projects.NormalizeProjectName(projectName),
		ProjectsDirectory: env.projectsDirectory,
		AutoInjectEnv:     env.autoInjectEnv,
		PathMapper:        env.pathMapper(),
		Lenient:           true,
	})
	if err != nil {
		return 0, err
	}
	return len(composeProject.Services), nil
}

func (s *ProjectService) CreateGitOpsManagedProject(ctx context.Context, req GitOpsProjectRequest) error {
	if req.Sync == nil || req.Project == nil {
		return errors.New("GitOps sync and project are required")
	}
	commitCtx := context.WithoutCancel(ctx)
	if err := s.db.InTx(commitCtx, func(tx *database.Queries) error {
		return cmp.Or(insertProject(commitCtx, tx, req.Sync, req.Project), ctx.Err())
	}); err != nil {
		return fmt.Errorf("failed to create project: %w", err)
	}
	if req.Promote != nil {
		if err := req.Promote(commitCtx); err != nil {
			return errors.Join(err, s.db.InTx(commitCtx, func(tx *database.Queries) error {
				return deleteCreatedProject(commitCtx, tx, req.Sync, req.Project.ID)
			}))
		}
	}
	req.Sync.ProjectID = &req.Project.ID
	if err := s.reconcileComposeTagsForProject(ctx, req.Project, types.ComposeIdentity{}, nil); err != nil {
		slog.WarnContext(ctx, "failed to reconcile Compose project tags during GitOps project creation", "projectId", req.Project.ID, "error", err)
	}
	if !req.SkipEvent {
		s.logProjectEvent(
			ctx, eventInternal.EventTypeProjectCreate, req.Project.ID, req.Project.Name, req.Actor,
			database.JSON{"action": "create", "projectID": req.Project.ID, "projectName": req.Project.Name, "path": req.Project.Path},
			"could not log project creation",
		)
	}
	return nil
}

func (s *ProjectService) newProjectMetadataEnv(ctx context.Context, projectsList []database.Project) *projectMetadataEnv {
	projectsDirectory, projectsDirectoryErr := s.GetProjectsDirectory(ctx)
	if projectsDirectoryErr != nil {
		slog.WarnContext(ctx, "failed to resolve projects directory for compose selection", "error", projectsDirectoryErr)
	}
	env := &projectMetadataEnv{
		projectsDirectoryErr: projectsDirectoryErr,
		projectsDirectory:    projectsDirectory,
		autoInjectEnv:        s.settingsService.GetBoolSetting(ctx, "autoInjectEnv"),
		gitOpsSyncs:          make(map[string]database.ListGitOpsSyncSourcesRow),
		pathMapper:           sync.OnceValue(func() *projects.PathMapper { return s.projectPathMapper(ctx) }),
		projectsRoots: sync.OnceValue(func() []types.ProjectsDirectoryStatus {
			roots, rootsErr := s.projectsRoots(ctx)
			if rootsErr != nil {
				slog.WarnContext(ctx, "failed to resolve projects directories for listing", "error", rootsErr)
			}
			return roots
		}),
		composeFiles: make(map[string]string, len(projectsList)),
	}
	s.preloadGitOpsSyncs(ctx, env, projectsList)
	return env
}

func (s *ProjectService) preloadGitOpsSyncs(ctx context.Context, env *projectMetadataEnv, projectsList []database.Project) {
	syncIDs := make([]string, 0, len(projectsList))
	for _, proj := range projectsList {
		if id := strings.TrimSpace(kit.FromPtr(proj.GitOpsManagedBy)); id != "" {
			syncIDs = append(syncIDs, id)
		}
	}
	if len(syncIDs) == 0 {
		return
	}
	syncRecords, err := s.db.ListGitOpsSyncSources(ctx, syncIDs)
	if err != nil {
		// Unloaded IDs fall back to a per-project lookup that surfaces the failure.
		slog.WarnContext(ctx, "failed to batch resolve GitOps compose paths", "error", err)
		return
	}
	for _, id := range syncIDs {
		env.gitOpsSyncs[id] = database.ListGitOpsSyncSourcesRow{}
	}
	for _, record := range syncRecords {
		env.gitOpsSyncs[record.ID] = record
	}
}

func NewProjectService(p ProjectServiceParams) *ProjectService {
	var s *ProjectService
	s = &ProjectService{
		composeCoordinator: projects.NewCoordinator(types.ComposeCommands{Stop: composeStopProjectServices, Up: composeUpProjectServices, Create: projects.ComposeCreate}),
		db:                 p.DB,
		settingsService:    p.SettingsService,
		eventService:       p.EventService,
		imageService:       p.ImageService,
		dockerService:      p.DockerService,
		lifecycleService:   p.LifecycleService,
		workspace:          workspace.New(p.SettingsService),
		details:            projectdetails.New(p.DB, p.DockerService, p.ImageService),
		listing: listing.New(
			func(ctx context.Context) ([]mobyContainer.Summary, error) { return s.details.ComposeContainers(ctx) },
			p.ImageService,
			func(imageRefs []string, services []types.ProjectRuntimeService, scoped map[string]*types.ImageUpdateInfo) *types.ProjectUpdateInfo {
				return buildUpdateInfoSummary(imageRefs, projectdetails.MergeProjectContainerUpdateInfo(nil, services, scoped), nil)
			},
		),
		statuses: projectstatus.New(p.DockerService, func(ctx context.Context) error {
			return s.reconcileProjectStatuses(ctx)
		}),
		deployment: deployment.New(deployment.Params{ //exhaustruct:enforce
			ImageService:       p.ImageService,
			ImageUpdateService: p.ImageUpdateService,
			DockerService:      p.DockerService,
			BuildService:       p.BuildService,
		}),
		// Rename recovery compares the stored name and path against its journal and rolls the row back.
		updates: update.New(update.Params{
			KVService:       p.KVService,
			DockerService:   p.DockerService,
			RegistryService: p.ContainerRegistryService,
			ProjectState: func(ctx context.Context, projectID string) (string, string, bool, error) {
				proj, found, err := s.FindProjectByID(ctx, projectID)
				if err != nil || !found {
					return "", "", found, err
				}
				return proj.Name, proj.Path, true, nil
			},
			RestoreState: func(ctx context.Context, journal *types.ProjectRenameJournal) error {
				stored, found, err := s.FindProjectByID(ctx, journal.ProjectID)
				if err != nil || !found {
					return err
				}
				var renamed []types.VolumeJournalVolume
				if stored.Name == journal.NewName && len(journal.Volumes) > 0 {
					dockerClient, clientErr := p.DockerService.GetClient(ctx)
					if clientErr != nil {
						return fmt.Errorf("failed to connect to Docker: %w", clientErr)
					}
					for _, volume := range journal.Volumes {
						sourceExists, existsErr := volumes.VolumeExists(ctx, dockerClient, volume.OldName)
						if existsErr != nil {
							return existsErr
						}
						if sourceExists {
							renamed = append(renamed, volume)
						}
					}
				}
				return p.DB.InTx(ctx, func(tx *database.Queries) error {
					for _, volume := range renamed {
						if renameErr := volumeInternal.RenameBackupMetadata(ctx, p.DB, tx, volume.NewName, volume.OldName); renameErr != nil {
							return renameErr
						}
					}
					return tx.RestoreProjectName(ctx, database.RestoreProjectNameParams{ //exhaustruct:enforce
						Name:      journal.OldName,
						DirName:   journal.OldDirName,
						Path:      journal.OldPath,
						UpdatedAt: new(time.Now().UTC()),
						ID:        journal.ProjectID,
					})
				})
			},
			ResolveEnv: func(ctx context.Context, projectPath string, effective *composeTypes.Project, values map[string]string) (*composeTypes.Project, string, error) {
				return s.resolveServiceImageEnv(ctx, projectPath, effective, values)
			},
			PersistEnv: func(ctx context.Context, projectPath, content string) error {
				return s.persistServiceImageEnv(ctx, projectPath, content)
			},
		}),
		containerRegistryService: p.ContainerRegistryService,
		uploads:                  p.Uploads,
		config:                   p.Config,
		parsedCompose:            projects.NewComposeCache(2048, projects.CloneComposeProject),
		metaCache:                projects.NewComposeCache[projects.ArcaneComposeMetadata](1024, nil),
		composeIdentities:        projects.NewComposeCache[types.ComposeIdentity](2048, nil),
		composeNames:             composeNameCache{byName: make(map[string]string)},
		Deployments:              concurrency.NewSignal[types.NotificationDispatchDeployment](),
		FilesChanged:             concurrency.NewSignal[string](),
		Deleted:                  concurrency.NewSignal[string](),
		VolumeRenaming:           concurrency.NewSignal[VolumeRenameLease](),
	}
	return s
}

func (s *ProjectService) RecoverProjectRenameJournals(ctx context.Context) error {
	return s.updates.RecoverAll(ctx)
}

func (s *ProjectService) RemoveRestoreScratchDirectories(ctx context.Context) error {
	roots, err := s.EnabledProjectsRoots(ctx)
	if err != nil {
		return err
	}
	var errs error
	for _, projectsRoot := range roots {
		entries, listErr := acfs.Root{Path: projectsRoot}.List(ctx, "/")
		if listErr != nil && !errors.Is(listErr, os.ErrNotExist) {
			errs = errors.Join(errs, listErr)
		}
		for _, entry := range entries {
			if entry.IsDirectory && strings.HasPrefix(entry.Name, projects.RestoreScratchPrefix) {
				errs = errors.Join(errs, acfs.Root{Path: projectsRoot}.RemoveAll(ctx, entry.Path))
			}
		}
	}
	return errs
}

func (s *ProjectService) RecoverStuckProjectStatuses(ctx context.Context) error {
	stuck, listErr := s.db.ListInterruptedProjects(ctx)
	if listErr != nil {
		return fmt.Errorf("list projects with interrupted status: %w", listErr)
	}

	var firstErr error
	recovered := 0
	for _, proj := range stuck {
		err := func() error {
			unlock, err := s.LockProject(ctx, "recover project status", proj.ID)
			if err != nil {
				return err
			}
			defer unlock()

			services, err := s.projectServices(ctx, proj.ID)
			if err != nil {
				return fmt.Errorf("load services for project %s: %w", proj.ID, err)
			}
			status := listing.ProjectStatus(services)
			if status == ProjectStatusUnknown {
				slog.WarnContext(ctx, "Leaving interrupted project status unchanged: runtime status unknown", "projectId", proj.ID, "status", proj.Status)
				return nil
			}
			if updateErr := s.persistProjectStatusAndCounts(ctx, proj.ID, services, kit.Some(status)); updateErr != nil {
				return updateErr
			}
			recovered++
			return nil
		}()
		if err != nil {
			slog.WarnContext(ctx, "Failed to recover interrupted project status", "projectId", proj.ID, "error", err)
			firstErr = cmp.Or(firstErr, err)
		}
	}

	if len(stuck) > 0 {
		slog.InfoContext(ctx, "Recovered interrupted project statuses", "found", len(stuck), "recovered", recovered)
	}
	return firstErr
}

func (s *ProjectService) GetProjectsDirectory(ctx context.Context) (string, error) {
	projectsDir, err := paths.GetProjectsDirectory(ctx, s.settingsService.GetStringSetting(ctx, "projectsDirectory"))
	if err != nil {
		return "", err
	}

	return filepath.Clean(projectsDir), nil
}

func (s *ProjectService) projectsRoots(ctx context.Context) ([]types.ProjectsDirectoryStatus, error) {
	primary, err := s.GetProjectsDirectory(ctx)
	if err != nil {
		return nil, err
	}
	entries, err := s.settingsService.ProjectsDirectories()
	if err != nil {
		return nil, err
	}
	roots := make([]types.ProjectsDirectoryStatus, 0, len(entries)+1)
	roots = append(roots, types.ProjectsDirectoryStatus{
		Path:          s.settingsService.GetStringSetting(ctx, "projectsDirectory"),
		ContainerPath: primary,
		Primary:       true,
		Enabled:       true,
	})
	for _, entry := range entries {
		roots = append(roots, types.ProjectsDirectoryStatus{
			Path:          entry.Path,
			ContainerPath: filepath.Clean(paths.ResolveConfiguredContainerDirectory(ctx, entry.Path, "")),
			Enabled:       entry.Enabled,
		})
	}
	return roots, nil
}

func (s *ProjectService) ProjectFolders(ctx context.Context) ([]string, error) {
	statuses, err := s.projectsRoots(ctx)
	if err != nil {
		return nil, err
	}
	roots := make([]string, 0, len(statuses))
	for _, root := range statuses {
		roots = append(roots, root.ContainerPath)
	}
	if !s.settingsService.GetBoolSetting(ctx, "followProjectSymlinks") {
		return roots, nil
	}
	folders := slices.Clone(roots)
	for _, root := range roots {
		discovered, discoverErr := projects.DiscoverProjectDirectories(ctx, s.discoverOptions(ctx, root, roots[0]))
		if errors.Is(discoverErr, os.ErrNotExist) {
			continue
		}
		if discoverErr != nil {
			return nil, fmt.Errorf("find linked projects in %s: %w", root, discoverErr)
		}
		for _, project := range discovered {
			if resolved, resolveErr := filepath.EvalSymlinks(project.Path); resolveErr == nil && resolved != filepath.Clean(project.Path) {
				folders = append(folders, resolved)
			}
		}
	}
	return folders, nil
}

func (s *ProjectService) EnabledProjectsRoots(ctx context.Context) ([]string, error) {
	roots, err := s.projectsRoots(ctx)
	if err != nil {
		return nil, err
	}
	enabled := make([]string, 0, len(roots))
	for _, root := range roots {
		if root.Enabled {
			enabled = append(enabled, root.ContainerPath)
		}
	}
	return enabled, nil
}

func (s *ProjectService) ProjectRootDirectory(ctx context.Context, projectPath string) (string, error) {
	roots, err := s.projectsRoots(ctx)
	if err != nil {
		return "", err
	}
	return listing.ProjectRoot(roots, projectPath).OrElse(roots[0]).ContainerPath, nil
}

func (s *ProjectService) ListProjectsDirectories(ctx context.Context) ([]types.ProjectsDirectoryStatus, error) {
	roots, err := s.projectsRoots(ctx)
	if err != nil {
		return nil, err
	}
	// A missing primary directory is created on first use, so an unmounted one silently lists nothing and loses its files on recreate.
	var mounts []selfcontainer.HostMount
	mountsKnown := false
	if selfcontainer.RunningInContainer() {
		found, mountsErr := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, selfcontainer.GetCurrentContainerMounts)
		mounts, mountsKnown = found, mountsErr == nil
	}
	statuses := make([]types.ProjectsDirectoryStatus, 0, len(roots))
	for _, root := range roots {
		_, listErr := acfs.Host{}.List(ctx, root.ContainerPath)
		resolved, evalErr := filepath.EvalSymlinks(root.ContainerPath)
		statuses = append(statuses, types.ProjectsDirectoryStatus{
			Path:          root.Path,
			ContainerPath: root.ContainerPath,
			Error:         kit.Ternary(listErr == nil, "", fmt.Sprint(listErr)),
			Primary:       root.Primary,
			Enabled:       root.Enabled,
			Exists:        listErr == nil,
			NotMounted:    mountsKnown && listErr == nil && selfcontainer.ResolveHostPath(mounts, kit.Ternary(evalErr == nil, resolved, root.ContainerPath)).IsAbsent(),
		})
	}
	return statuses, nil
}

func (s *ProjectService) LockMutableProjectWorkspace(ctx context.Context, op, projectID string) (*database.Project, func(), error) {
	unlock, err := s.LockProject(ctx, op, projectID)
	if err != nil {
		return nil, nil, err
	}
	proj, err := s.getMutableProject(ctx, projectID)
	if err != nil {
		unlock()
		return nil, nil, err
	}
	if rootErr := s.EnsureProjectPathUnderRoot(ctx, proj); rootErr != nil {
		unlock()
		return nil, nil, rootErr
	}
	return proj, unlock, nil
}

func discoveredProjectName(projectID string) (string, bool) {
	name, ok := strings.CutPrefix(projectID, types.DiscoveredProjectIDPrefix)
	return name, ok && strings.TrimSpace(name) != ""
}

func (s *ProjectService) discoveredProjectContainers(ctx context.Context, projectName string) ([]mobyContainer.Summary, error) {
	containers, err := s.dockerService.ListContainers(ctx, true)
	if err != nil {
		return nil, err
	}
	matched := make([]mobyContainer.Summary, 0)
	for _, c := range containers {
		if docker.ComposeProjectLabel(c.Labels) != projectName {
			continue
		}
		if c.Labels[composeapi.HookLabel] != "" || c.Labels[projects.JobRunLabel] != "" || c.Labels[composeapi.OneoffLabel] == "True" {
			continue
		}
		if hidden, _ := kit.ParseBool(c.Labels[selfcontainer.HiddenResourceLabel]); hidden {
			continue
		}
		matched = append(matched, c)
	}
	if len(matched) == 0 {
		return nil, common.ErrProjectNotFound
	}
	slices.SortFunc(matched, func(a, b mobyContainer.Summary) int {
		return cmp.Or(
			strings.Compare(docker.ComposeServiceLabel(a.Labels), docker.ComposeServiceLabel(b.Labels)),
			strings.Compare(docker.ContainerNameFromNames(a.Names), docker.ContainerNameFromNames(b.Names)),
			strings.Compare(a.ID, b.ID),
		)
	})
	return matched, nil
}

func (s *ProjectService) getMutableProject(ctx context.Context, projectID string) (*database.Project, error) {
	if _, external := discoveredProjectName(projectID); external {
		return nil, common.ErrProjectExternal
	}
	proj, err := s.GetProjectFromDatabaseByID(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if proj.IsArchived {
		return nil, common.Classify(common.ErrProjectArchived, errors.New("project is archived and must be unarchived before this action"))
	}
	return proj, nil
}

func (s *ProjectService) stopProject(ctx context.Context, projectID string, services []string, user types.Actor) error {
	dockerHost, err := s.dockerService.DockerHost()
	if err != nil {
		return err
	}
	proj, err := s.getMutableProject(ctx, projectID)
	if err != nil {
		return err
	}
	model, err := s.loadComposeProjectForProject(ctx, proj, nil)
	if err != nil {
		return fmt.Errorf("failed to load compose project: %w", err)
	}
	services = knownServices(model, services)
	if len(services) == 0 {
		return nil
	}
	defer s.eventService.Correlation.BeginComposeWindow(model.Name)()
	// A stop cancelled partway would leave a slow container to exit after the restart skipped it.
	if stopErr := composeStopProjectServices(context.WithoutCancel(ctx), types.ComposeTarget{
		Project:    model,
		DockerHost: dockerHost,
		Services:   services,
	}); stopErr != nil {
		return stopErr
	}
	s.logProjectEvent(ctx, eventInternal.EventTypeProjectStop, projectID, proj.Name, user, database.JSON{
		"action":      "stop",
		"projectID":   projectID,
		"projectName": proj.Name,
		"services":    services,
	}, "could not log project stop action")
	return s.updateProjectStatusAndCounts(context.WithoutCancel(ctx), projectID, kit.Some(ProjectStatusStopped))
}

func (s *ProjectService) startProject(ctx context.Context, projectID string, services []string, user types.Actor) error {
	dockerHost, err := s.dockerService.DockerHost()
	if err != nil {
		return err
	}
	proj, err := s.getMutableProject(ctx, projectID)
	if err != nil {
		return err
	}
	// Callers restart uncancelled while holding the project's locks, so the load is bounded by the project timeout.
	loadCtx, cancel := context.WithTimeout(ctx, s.dockerService.CallTimeout(dockerInternal.TimeoutProject))
	model, err := s.loadComposeProjectForProject(loadCtx, proj, nil)
	cancel()
	if err != nil {
		return fmt.Errorf("failed to load compose project: %w", err)
	}
	services = knownServices(model, services)
	if len(services) == 0 {
		return nil
	}
	defer s.eventService.Correlation.BeginComposeWindow(model.Name)()
	if startErr := projects.ComposeStart(ctx, types.ComposeTarget{
		Project:    model,
		DockerHost: dockerHost,
		Services:   services,
	}); startErr != nil {
		return startErr
	}
	s.logProjectEvent(ctx, eventInternal.EventTypeProjectStart, projectID, proj.Name, user, database.JSON{
		"action":      "start",
		"projectID":   projectID,
		"projectName": proj.Name,
		"services":    services,
	}, "could not log project start action")
	return s.updateRuntimeProjectStatus(context.WithoutCancel(ctx), projectID, ProjectStatusRunning)
}

func (s *ProjectService) externalContainerAction(
	ctx context.Context,
	projectID string,
	projectName string,
	action string,
	eventType eventInternal.EventType,
	services []string,
	user types.Actor,
	run func(ctx context.Context, c mobyContainer.Summary) error,
) error {
	containers, err := s.discoveredProjectContainers(ctx, projectName)
	if err != nil {
		return err
	}
	if len(services) > 0 {
		selected := make(map[string]struct{}, len(services))
		for _, name := range services {
			selected[name] = struct{}{}
		}
		filtered := make([]mobyContainer.Summary, 0, len(containers))
		for _, c := range containers {
			svcName := cmp.Or(docker.ComposeServiceLabel(c.Labels), docker.ContainerNameFromNames(c.Names), c.ID)
			if _, ok := selected[svcName]; ok {
				filtered = append(filtered, c)
			}
		}
		if len(filtered) == 0 {
			return common.Classify(common.ErrBadRequest, fmt.Errorf("no matching services found in project %s", projectName))
		}
		containers = filtered
	}

	defer s.eventService.Correlation.BeginComposeWindow(projectName)()

	var (
		mu   sync.Mutex
		errs []error
		g    errgroup.Group
	)
	g.SetLimit(4)
	for _, c := range containers {
		g.Go(func() error {
			if runErr := run(ctx, c); runErr != nil {
				mu.Lock()
				errs = append(errs, fmt.Errorf("%s: %w", cmp.Or(docker.ContainerNameFromNames(c.Names), c.ID), runErr))
				mu.Unlock()
			}
			return nil
		})
	}
	_ = g.Wait()
	if len(errs) > 0 {
		return errors.Join(errs...)
	}

	metadata := database.JSON{
		"action":      action,
		"projectID":   projectID,
		"projectName": projectName,
		"external":    true,
	}
	if len(services) > 0 {
		metadata["services"] = append([]string(nil), services...)
	}
	s.logProjectEvent(ctx, eventType, projectID, projectName, user, metadata, "could not log external project "+action+" action")
	return nil
}

func (s *ProjectService) StartProject(ctx context.Context, projectID string, services []string, user types.Actor) error {
	unlock, err := s.LockProject(ctx, "start project", projectID)
	if err != nil {
		return err
	}
	defer unlock()

	if projectName, external := discoveredProjectName(projectID); external {
		return s.externalContainerAction(ctx, projectID, projectName, "start", eventInternal.EventTypeProjectStart, services, user,
			func(ctx context.Context, c mobyContainer.Summary) error {
				if strings.EqualFold(string(c.State), "running") {
					return nil
				}
				_, startErr := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerStartResult, error) {
					return dockerClient.ContainerStart(ctx, c.ID, mobyClient.ContainerStartOptions{})
				})
				return startErr
			},
		)
	}

	proj, err := s.getMutableProject(ctx, projectID)
	if err != nil {
		return err
	}
	if len(services) == 0 {
		model, loadErr := s.loadComposeProjectForProject(ctx, proj, nil)
		if loadErr != nil {
			return fmt.Errorf("failed to load compose project: %w", loadErr)
		}
		services = model.ServiceNames()
	}
	return s.startProject(ctx, projectID, services, user)
}

func (s *ProjectService) StopProject(ctx context.Context, projectID string, services []string, user types.Actor) error {
	unlock, err := s.LockProject(ctx, "stop project", projectID)
	if err != nil {
		return err
	}
	defer unlock()

	if projectName, external := discoveredProjectName(projectID); external {
		return s.externalContainerAction(ctx, projectID, projectName, "stop", eventInternal.EventTypeProjectStop, services, user,
			func(ctx context.Context, c mobyContainer.Summary) error {
				switch strings.ToLower(string(c.State)) {
				case "running", "paused", "restarting":
				default:
					return nil
				}
				_, stopErr := s.dockerService.Call(context.WithoutCancel(ctx), dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerStopResult, error) {
					return dockerClient.ContainerStop(ctx, c.ID, mobyClient.ContainerStopOptions{})
				})
				if errdefs.IsNotModified(stopErr) {
					return nil
				}
				return stopErr
			},
		)
	}

	proj, err := s.getMutableProject(ctx, projectID)
	if err != nil {
		return err
	}
	if len(services) == 0 {
		model, loadErr := s.loadComposeProjectForProject(ctx, proj, nil)
		if loadErr != nil {
			return fmt.Errorf("failed to load compose project: %w", loadErr)
		}
		services = model.ServiceNames()
	}
	return s.stopProject(ctx, projectID, services, user)
}

func (s *ProjectService) LockProject(ctx context.Context, op, projectID string) (func(), error) {
	waitCtx, cancel := context.WithTimeout(ctx, leaseWaitTimeout)
	defer cancel()
	unlock, err := s.opLock.LockContext(waitCtx, "0:project:"+projectID)
	if err != nil {
		err = fmt.Errorf("%s %s: waiting for in-progress operation: %w", op, projectID, err)
		if ctx.Err() == nil {
			err = fmt.Errorf("%w: %w", common.ErrProjectLocked, err)
		}
		return nil, err
	}
	return unlock, nil
}

func (s *ProjectService) logProjectEvent(ctx context.Context, eventType eventInternal.EventType, projectID, projectName string, user types.Actor, metadata database.JSON, action string) {
	if logErr := s.eventService.LogResourceEvent(ctx, eventInternal.ResourceEvent{
		Type:          eventType,
		ResourceType:  "project",
		ResourceID:    projectID,
		ResourceName:  projectName,
		UserID:        user.ID,
		Username:      user.Username,
		EnvironmentID: "0",
		Metadata:      metadata,
	}); logErr != nil {
		slog.ErrorContext(ctx, "could not log project event", "action", action, "error", logErr)
	}
}

func (s *ProjectService) GetProjectRelativePath(ctx context.Context, projectPath string) string {
	projectRoot, err := s.ProjectRootDirectory(ctx, projectPath)
	if err != nil {
		return ""
	}

	return listing.RelativePath(projectRoot, projectPath)
}

func (s *ProjectService) GetProjectFromDatabaseByID(ctx context.Context, id string) (*database.Project, error) {
	projectModel, found, err := s.FindProjectByID(ctx, id)
	if err != nil {
		switch {
		case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
			return nil, common.Classify(common.ErrTimeout, fmt.Errorf("request canceled or timed out: %w", err))
		case sqlite.IsRetryableWriteError(err):
			return nil, common.Classify(common.ErrUnavailable, fmt.Errorf("failed to get project: %w", err))
		default:
			return nil, fmt.Errorf("failed to get project: %w", err)
		}
	}
	if !found {
		return nil, common.Classify(common.ErrNotFound, errors.New("project not found"))
	}
	return projectModel, nil
}

func (s *ProjectService) FindProjectByID(ctx context.Context, projectID string) (*database.Project, bool, error) {
	project, err := s.db.GetProject(ctx, projectID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &project, true, nil
}

func (s *ProjectService) GetProjectByComposeName(ctx context.Context, name string) (*database.Project, error) {
	if name == "" {
		return nil, errors.New("project name is empty")
	}

	normalized := projects.NormalizeProjectName(name)
	proj, err := s.db.GetProjectByName(ctx, database.GetProjectByNameParams{Name: name, NormalizedName: normalized})
	if err == nil {
		s.composeNames.put(normalized, proj.ID)
		return &proj, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("failed to get project by name: %w", err)
	}

	for attempt := range 2 {
		if projectID, ok := s.composeNames.projectID(normalized).Get(); ok {
			projectModel, lookupErr := s.db.GetProject(ctx, projectID)
			switch {
			case errors.Is(lookupErr, sql.ErrNoRows), lookupErr == nil && projects.NormalizeProjectName(projectModel.Name) != normalized:
				s.composeNames.invalidate(normalized)
			case errors.Is(lookupErr, context.Canceled), errors.Is(lookupErr, context.DeadlineExceeded):
				return nil, fmt.Errorf("request canceled or timed out: %w", lookupErr)
			case lookupErr != nil:
				return nil, fmt.Errorf("failed to get project by cached compose name: %w", lookupErr)
			default:
				return &projectModel, nil
			}
		}
		if attempt > 0 {
			break
		}
		projectModels, listErr := s.db.ListProjectNames(ctx, nil)
		if listErr != nil {
			return nil, fmt.Errorf("failed to list projects by compose name: %w", listErr)
		}
		byName := make(map[string]string, len(projectModels))
		for _, projectModel := range projectModels {
			if normalizedName := projects.NormalizeProjectName(projectModel.Name); normalizedName != "" && byName[normalizedName] == "" {
				byName[normalizedName] = projectModel.ID
			}
		}
		s.composeNames.replace(byName)
	}

	return nil, common.Classify(common.ErrNotFound, fmt.Errorf("project not found: %s", name))
}

func (s *ProjectService) ComposeServiceImage(ctx context.Context, composeName, serviceName string) (projectID, imageRef string, err error) {
	proj, err := s.GetProjectByComposeName(ctx, composeName)
	if err != nil {
		return "", "", err
	}
	effective, err := s.loadComposeProjectForProject(ctx, proj, nil, serviceName)
	if err != nil {
		return "", "", fmt.Errorf("load project %s: %w", proj.Name, err)
	}
	service, ok := effective.Services[serviceName]
	if !ok {
		return "", "", fmt.Errorf("service %s is not active in project %s", serviceName, proj.Name)
	}
	return proj.ID, service.Image, nil
}

func (s *ProjectService) EnsureProjectPathUnderRoot(ctx context.Context, proj *database.Project) error {
	roots, err := s.projectsRoots(ctx)
	if err != nil {
		return fmt.Errorf("failed to get projects directory: %w", err)
	}

	projPathAbs, absErr := filepath.Abs(proj.Path)
	for _, root := range roots {
		rootAbs, _ := filepath.Abs(root.ContainerPath)
		if paths.IsSafeSubdirectory(rootAbs, kit.Ternary(absErr == nil, projPathAbs, proj.Path)) {
			return nil
		}
	}

	return common.Classify(common.ErrValidation, errors.New("project is outside the configured projects directories"))
}

func (s *ProjectService) projectPathMapper(ctx context.Context) *projects.PathMapper {
	dockerClient, _ := s.dockerService.GetClient(ctx)
	entries, err := s.settingsService.ProjectsDirectories()
	if err != nil {
		slog.WarnContext(ctx, "failed to read additional projects directories for path mapping", "error", err)
	}
	if len(entries) == 0 {
		return projects.NewPathMapperForConfiguredDirectory(ctx, s.settingsService.GetStringSetting(ctx, "projectsDirectory"), "/app/data/projects", dockerClient)
	}
	configuredDirs := []string{s.settingsService.GetStringSetting(ctx, "projectsDirectory")}
	for _, entry := range entries {
		configuredDirs = append(configuredDirs, entry.Path)
	}
	var mounts []selfcontainer.HostMount
	for _, configured := range configuredDirs {
		containerDir, hostDir, mapped := strings.Cut(strings.TrimSpace(configured), ":")
		if mapped && !paths.IsWindowsDrivePath(configured) && strings.HasPrefix(containerDir, "/") && strings.TrimSpace(hostDir) != "" {
			mounts = append(mounts, selfcontainer.HostMount{
				Destination: filepath.Clean(containerDir),
				Source:      filepath.Clean(strings.TrimSpace(hostDir)),
			})
		}
	}
	containerMounts, mountsErr := selfcontainer.GetCurrentContainerMounts(ctx, dockerClient)
	if mountsErr != nil {
		slog.DebugContext(ctx, "failed to read container mounts for path mapping", "error", mountsErr)
	}
	if len(mounts)+len(containerMounts) == 0 {
		return nil
	}
	return projects.NewPathMapperFromMounts(slices.Concat(mounts, containerMounts))
}

func (s *ProjectService) invalidateProjectCaches(projectID string) {
	s.parsedCompose.Invalidate(projectID)
	s.metaCache.Invalidate(projectID)
}

func (s *ProjectService) ResolveProjectComposeFile(ctx context.Context, proj *database.Project) (string, error) {
	return s.resolveProjectComposeFile(ctx, proj, nil)
}

// resolveProjectComposeFile resolves request-scoped inputs per call when env is nil.
func (s *ProjectService) resolveProjectComposeFile(ctx context.Context, proj *database.Project, env *projectMetadataEnv) (string, error) {
	if proj == nil {
		return "", errors.New("project is nil")
	}
	return env.composeFile(proj.ID, func() (string, error) {
		projectsDirectory, preloadedSyncs := func() (string, map[string]database.ListGitOpsSyncSourcesRow) {
			if env != nil {
				return env.projectsDirectory, env.gitOpsSyncs
			}
			dir, dirErr := s.GetProjectsDirectory(ctx)
			if dirErr != nil {
				// The .env.global layer is skipped for an empty projects directory; surface the misconfiguration.
				slog.WarnContext(ctx, "failed to resolve projects directory for compose selection", "projectId", proj.ID, "error", dirErr)
			}
			return dir, nil
		}()
		if files, selErr := projects.ComposeFileEnvSelection(env.withGitCommit(ctx, proj), projectsDirectory, proj.Path); selErr != nil {
			return "", selErr
		} else if len(files) > 0 {
			return files[0], nil
		}

		// A GitOps sync's compose path comes from the preloaded request map when available; a missing row resolves to "".
		composePath, err := func() (string, error) {
			if strings.TrimSpace(kit.FromPtr(proj.GitOpsManagedBy)) == "" {
				return "", nil
			}
			if preloaded, ok := preloadedSyncs[strings.TrimSpace(kit.FromPtr(proj.GitOpsManagedBy))]; ok {
				return preloaded.ComposePath, nil
			}
			composePath, err := s.db.GetGitOpsComposePath(ctx, strings.TrimSpace(kit.FromPtr(proj.GitOpsManagedBy)))
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return "", fmt.Errorf("failed to resolve GitOps compose path for project %s: %w", proj.ID, err)
			}
			return composePath, nil
		}()
		if err != nil {
			return "", err
		}
		if composeFileName := strings.TrimSpace(filepath.Base(composePath)); composeFileName != "" && composeFileName != "." {
			entry, statErr := (acfs.Host{}).Stat(ctx, filepath.Join(proj.Path, composeFileName), acfs.StatOptions{FollowFinal: true})
			if statErr == nil && !entry.IsDirectory {
				return filepath.Join(proj.Path, composeFileName), nil
			}
			if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
				return "", fmt.Errorf("failed to inspect GitOps compose file %s: %w", filepath.Join(proj.Path, composeFileName), statErr)
			}
		}

		composeFile, err := projects.DetectDirectoryComposeFile(ctx, proj.Path)
		if err != nil {
			return "", common.Classify(common.ErrProjectComposeFileNotFound, fmt.Errorf("Project compose file not found: %w", err))
		}
		return composeFile, nil
	})
}

// identifyProjectComposeFile falls back to the compose file's identity when the env is unreadable; the unreadable-env error is still returned beside the path.
func (s *ProjectService) identifyProjectComposeFile(ctx context.Context, proj *database.Project, env *projectMetadataEnv) (string, error) {
	composeFile, composeErr := s.resolveProjectComposeFile(ctx, proj, env)
	if !errors.Is(composeErr, common.ErrProjectEnvUnreadable) {
		return composeFile, composeErr
	}
	identified, detectErr := projects.DetectComposeFile(ctx, env.projectsDirectory, proj.Path)
	if detectErr != nil && (!errors.Is(detectErr, common.ErrProjectEnvUnreadable) || identified == "") {
		return "", fmt.Errorf("failed to identify project compose file: %w", detectErr)
	}
	return identified, composeErr
}

// loadComposeProjectForProject runs prepare before host path translation; read paths pass nil.
func (s *ProjectService) loadComposeProjectForProject(ctx context.Context, proj *database.Project, prepare projects.PrepareProjectFunc, services ...string) (*composeTypes.Project, error) {
	env := s.newProjectMetadataEnv(ctx, []database.Project{*proj})
	composeFileFullPath, err := s.resolveProjectComposeFile(ctx, proj, env)
	if err != nil {
		return nil, err
	}

	composeProject, loadErr := projects.LoadComposeProject(env.withGitCommit(ctx, proj), projects.LoadOptions{
		ComposeFile:       composeFileFullPath,
		ProjectName:       projects.NormalizeProjectName(proj.Name),
		ProjectsDirectory: env.projectsDirectory,
		AutoInjectEnv:     env.autoInjectEnv,
		PathMapper:        env.pathMapper(),
		Services:          services,
		Prepare:           prepare,
	})
	if loadErr != nil {
		return nil, loadErr
	}
	return composeProject, nil
}

func (s *ProjectService) getCachedComposeProject(ctx context.Context, proj *database.Project, env *projectMetadataEnv) (*composeTypes.Project, error) {
	if proj == nil {
		return nil, errors.New("project is nil")
	}
	if env == nil {
		env = s.newProjectMetadataEnv(ctx, []database.Project{*proj})
	}
	composePath, err := s.resolveProjectComposeFile(ctx, proj, env)
	if err != nil {
		return nil, err
	}
	return projects.LoadCachedComposeProject(
		env.withGitCommit(ctx, proj),
		s.parsedCompose,
		proj.ID,
		proj.Path,
		composePath,
		projects.NormalizeProjectName(proj.Name),
		env.projectsDirectory,
		env.autoInjectEnv,
		env.pathMapper(),
	)
}

func (s *ProjectService) refreshComposeProjectName(ctx context.Context, proj *database.Project, env *projectMetadataEnv) {
	if env == nil {
		env = s.newProjectMetadataEnv(ctx, nil)
	}
	ctx = env.withGitCommit(ctx, proj)
	meta, err := func() (types.ComposeIdentity, error) {
		if env.projectsDirectoryErr != nil {
			return types.ComposeIdentity{}, env.projectsDirectoryErr
		}
		return projectsync.LoadComposeMetadata(ctx, s.composeIdentities, proj.Path, cmp.Or(kit.FromPtr(proj.DirName), proj.Name), env.projectsDirectory, env.autoInjectEnv, env.pathMapper())
	}()
	if err != nil {
		if errors.Is(err, common.ErrProjectEnvUnreadable) {
			slog.DebugContext(ctx, "skipped compose project name refresh; project env is unreadable", "projectId", proj.ID, "path", proj.Path, "error", err)
			return
		}
		slog.WarnContext(ctx, "failed to refresh compose project name", "projectId", proj.ID, "path", proj.Path, "error", err)
		return
	}

	name := kit.Ternary(
		(meta.ExplicitProjectName || projects.NormalizeProjectName(proj.Name) != proj.Name) && meta.ResolvedProjectName != "",
		meta.ResolvedProjectName,
		proj.Name,
	)
	if name == proj.Name && kit.PointerToOption(proj.ComposeProjectName) == kit.PointerToOption(meta.ComposeProjectName) {
		return
	}
	if nameErr := s.ensureProjectNameAvailable(ctx, meta.ResolvedProjectName, proj.ID); nameErr != nil {
		slog.WarnContext(ctx, "kept the stored compose project name; the resolved name is not available", "projectId", proj.ID, "resolvedName", meta.ResolvedProjectName, "error", nameErr)
		return
	}
	if persistComposeNameErr := s.db.SetProjectComposeName(ctx, database.SetProjectComposeNameParams{ //exhaustruct:enforce
		Name:               name,
		ComposeProjectName: meta.ComposeProjectName,
		UpdatedAt:          new(time.Now().UTC()),
		ID:                 proj.ID,
	}); persistComposeNameErr != nil {
		slog.WarnContext(ctx, "failed to persist refreshed compose project name", "projectId", proj.ID, "error", persistComposeNameErr)
		return
	}

	*proj = database.Project{ //exhaustruct:enforce
		ID:                 proj.ID,
		CreatedAt:          proj.CreatedAt,
		UpdatedAt:          proj.UpdatedAt,
		Name:               name,
		DirName:            proj.DirName,
		Path:               proj.Path,
		Status:             proj.Status,
		StatusReason:       proj.StatusReason,
		ServiceCount:       proj.ServiceCount,
		RunningCount:       proj.RunningCount,
		GitOpsManagedBy:    proj.GitOpsManagedBy,
		ComposeProjectName: meta.ComposeProjectName,
		ImageRefsJSON:      proj.ImageRefsJSON,
		BuildImageRefsJSON: proj.BuildImageRefsJSON,
		IsArchived:         proj.IsArchived,
		ArchivedAt:         proj.ArchivedAt,
	}
}

func NewLifecycleService(p LifecycleServiceParams) *LifecycleService {
	return &LifecycleService{
		db:              p.DB,
		settingsService: p.SettingsService,
		eventService:    p.EventService,
		hooks:           lifecycle.New(p.DockerService, p.ImageService),
	}
}

func (s *LifecycleService) runPreDeploy(ctx context.Context, project *database.Project, actor types.Actor) error {
	if strings.TrimSpace(kit.FromPtr(project.GitOpsManagedBy)) == "" || !s.settingsService.GetBoolSetting(ctx, "lifecycleEnabled") {
		return nil
	}

	syncRecord, err := s.db.GetProjectGitOpsSync(ctx, &project.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to load gitops sync for lifecycle hook: %w", err)
	}
	if strings.TrimSpace(kit.FromPtr(syncRecord.PreDeployScriptPath)) == "" {
		return nil
	}

	runnerImage := cmp.Or(
		strings.TrimSpace(kit.FromPtr(syncRecord.PreDeployRunnerImage)),
		strings.TrimSpace(s.settingsService.GetStringSetting(ctx, "lifecycleDefaultRunnerImage")),
	)
	if runnerImage == "" {
		return fmt.Errorf("pre-deploy script %q is configured but no runner image is set on the GitOps sync or lifecycleDefaultRunnerImage setting", *syncRecord.PreDeployScriptPath)
	}

	scriptPath := strings.TrimSpace(*syncRecord.PreDeployScriptPath)
	if validateErr := lifecycle.ValidateScriptPath(ctx, project.Path, scriptPath); validateErr != nil {
		return fmt.Errorf("invalid pre-deploy script path: %w", validateErr)
	}

	hookEnv, err := ParseEnvText(syncRecord.PreDeployEnv)
	if err != nil {
		return fmt.Errorf("invalid lifecycle env config: %w", err)
	}
	extraMounts, err := ParseExtraMountsText(syncRecord.PreDeployExtraMounts)
	if err != nil {
		return fmt.Errorf("invalid lifecycle extra mounts config: %w", err)
	}

	maxTimeoutSec := s.settingsService.GetIntSetting(ctx, "lifecycleMaxTimeoutSec")
	timeoutSec := kit.Ternary(syncRecord.PreDeployTimeoutSec > 0, syncRecord.PreDeployTimeoutSec, types.LifecycleDefaultTimeoutSec)
	timeout := time.Duration(kit.Ternary(maxTimeoutSec > 0, min(timeoutSec, maxTimeoutSec), timeoutSec)) * time.Second
	slog.InfoContext(ctx, "running pre-deploy lifecycle hook",
		"projectId", project.ID,
		"syncId", syncRecord.ID,
		"scriptPath", scriptPath,
		"runnerImage", runnerImage,
		"timeoutSec", int(timeout/time.Second),
	)

	start := time.Now()
	stdoutContent, stderrContent, exitCode, runErr := s.hooks.RunScript(ctx, runnerImage, project.Path, scriptPath, hookEnv, extraMounts, syncRecord.PreDeployNetworkMode, timeout, actor)
	durationMs := time.Since(start).Milliseconds()
	status := func() string {
		switch {
		case errors.Is(runErr, context.DeadlineExceeded):
			return lifecycle.LifecycleStatusTimeout
		case runErr != nil || exitCode != 0:
			return lifecycle.LifecycleStatusFailed
		default:
			return lifecycle.LifecycleStatusSuccess
		}
	}()

	// Each stream is already bounded; cutting the combined output again could split a UTF-8 codepoint.
	if persistErr := s.db.RecordPreDeployRun(context.WithoutCancel(ctx), database.RecordPreDeployRunParams{ //exhaustruct:enforce
		PreDeployLastRunAt:     new(start.UTC()),
		PreDeployLastRunStatus: &status,
		PreDeployLastRunOutput: new(lifecycle.CombineLifecycleOutput(stdoutContent, stderrContent)),
		UpdatedAt:              new(time.Now().UTC()),
		ID:                     syncRecord.ID,
	}); persistErr != nil {
		slog.WarnContext(ctx, "failed to persist lifecycle last-run state", "syncId", syncRecord.ID, "error", persistErr)
	}

	if _, eventErr := s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
		Type:     eventInternal.EventTypeLifecycleExecute,
		Severity: kit.Ternary(status == lifecycle.LifecycleStatusSuccess, eventInternal.EventSeveritySuccess, eventInternal.EventSeverityWarning),
		Title: kit.Ternary(
			status == lifecycle.LifecycleStatusSuccess,
			"Pre-deploy lifecycle hook succeeded: "+project.Name,
			fmt.Sprintf("Pre-deploy lifecycle hook %s: %s", status, project.Name),
		),
		Description: kit.Ternary(
			status != lifecycle.LifecycleStatusSuccess && runErr != nil,
			fmt.Sprint(runErr),
			fmt.Sprintf("Script %s exited with code %d in %dms", *syncRecord.PreDeployScriptPath, exitCode, durationMs),
		),
		ResourceType:  new("project"),
		ResourceID:    new(project.ID),
		ResourceName:  new(project.Name),
		EnvironmentID: new(syncRecord.EnvironmentID),
		UserID:        new(actor.ID),
		Username:      new(actor.Username),
		Metadata: database.JSON{
			"scriptPath":   *syncRecord.PreDeployScriptPath,
			"runnerImage":  runnerImage,
			"exitCode":     exitCode,
			"durationMs":   durationMs,
			"gitopsSyncId": syncRecord.ID,
			"status":       status,
		},
	}); eventErr != nil {
		slog.WarnContext(ctx, "failed to emit lifecycle.execute event", "syncId", syncRecord.ID, "error", eventErr)
	}

	if runErr != nil {
		return runErr
	}
	if exitCode != 0 {
		return fmt.Errorf("pre-deploy script exited with status %d", exitCode)
	}
	return nil
}

// ParseEnvText reuses the strict .env parser: POSIX keys, blank and "#" lines ignored.
func ParseEnvText(raw *string) (map[string]string, error) {
	if strings.TrimSpace(kit.FromPtr(raw)) == "" {
		return map[string]string{}, nil
	}
	env, err := lifecycle.ParseKeyValueEnv(*raw)
	if err != nil {
		return nil, fmt.Errorf("invalid env entry: %w", err)
	}
	return env, nil
}

// ParseExtraMountsText parses docker-CLI "src:tgt[:ro|:rw]" lines with absolute paths, read-write by default.
func ParseExtraMountsText(raw *string) ([]types.LifecycleExtraMount, error) {
	if strings.TrimSpace(kit.FromPtr(raw)) == "" {
		return nil, nil
	}

	var mounts []types.LifecycleExtraMount
	scanner := bufio.NewScanner(strings.NewReader(*raw))
	scanner.Buffer(make([]byte, 0, 4*1024), 64*1024)

	lineNum := 0
	for scanner.Scan() {
		lineNum++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		parts := strings.Split(line, ":")
		if len(parts) < 2 || len(parts) > 3 {
			return nil, fmt.Errorf("line %d: expected src:tgt[:ro|:rw], got %q", lineNum, line)
		}

		if len(parts) == 3 && parts[2] != "ro" && parts[2] != "rw" {
			return nil, fmt.Errorf("line %d: invalid mode %q (expected \"ro\" or \"rw\")", lineNum, parts[2])
		}
		mount := types.LifecycleExtraMount{Source: parts[0], Target: parts[1], Readonly: len(parts) == 3 && parts[2] == "ro"}

		// path.IsAbs, not filepath.IsAbs: the daemon reads these as POSIX paths on every host OS.
		if !path.IsAbs(filepath.ToSlash(mount.Source)) {
			return nil, fmt.Errorf("line %d: source %q must be an absolute path", lineNum, mount.Source)
		}
		if !path.IsAbs(filepath.ToSlash(mount.Target)) {
			return nil, fmt.Errorf("line %d: target %q must be an absolute path", lineNum, mount.Target)
		}

		mounts = append(mounts, mount)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read extra mounts config: %w", err)
	}
	return mounts, nil
}

func (s *ProjectService) UpdateProjectServices(ctx context.Context, projectID string, options ServiceUpdateOptions) error {
	unlock, err := s.LockProject(ctx, "update project services", projectID)
	if err != nil {
		return err
	}
	tagsSaved := false
	defer s.publishTagSave(projectID, &tagsSaved)
	defer unlock()
	tagsSaved, err = s.updateProjectServices(ctx, projectID, options)
	return err
}

// publishTagSave is deferred to run after the project unlock: the on-save Git sync takes that lock and gives up after leaseWaitTimeout.
func (s *ProjectService) publishTagSave(projectID string, saved *bool) {
	if *saved {
		s.FilesChanged.Publish(projectID)
	}
}

// updateProjectServices reports whether it wrote discovered tags to the project files.
func (s *ProjectService) updateProjectServices(ctx context.Context, projectID string, options ServiceUpdateOptions) (bool, error) {
	tagsSaved := false
	dockerHost, err := s.dockerService.DockerHost()
	if err != nil {
		return tagsSaved, err
	}
	proj, err := s.getMutableProject(ctx, projectID)
	if err != nil {
		return tagsSaved, err
	}
	if options.DiscoverTags {
		effective, loadErr := s.loadComposeProjectForProject(ctx, proj, nil, options.Services...)
		if loadErr != nil {
			return tagsSaved, fmt.Errorf("load project for service image checks: %w", loadErr)
		}
		gitOwnedSync, ownedErr := s.gitOwnedProjectSync(ctx, proj)
		if ownedErr != nil {
			return tagsSaved, ownedErr
		}
		changes, changesErr := s.updates.ImageChanges(ctx, effective, options.Services, gitOwnedSync != nil)
		if changesErr != nil {
			return tagsSaved, changesErr
		}
		if len(changes) > 0 {
			saved, saveErr := s.saveProjectServiceImages(ctx, projectID, changes, &options)
			if saveErr != nil {
				return tagsSaved, saveErr
			}
			tagsSaved = true
			options.Services = options.servicesAfterTagSave(saved)
		}
	}
	previousStatus := proj.Status

	prepare := deployment.PrepareProjectBindDirectories(proj.Path)
	compProj, err := s.loadComposeProjectForProject(ctx, proj, prepare, options.Services...)
	if err != nil {
		return tagsSaved, fmt.Errorf("failed to load compose project: %w", err)
	}
	dependents, stoppedDependents := s.deployment.NamespaceDependents(ctx, compProj, options.Services)
	if len(dependents)+len(stoppedDependents) > 0 {
		slog.InfoContext(ctx, "recreating namespace dependents with updated services", "projectId", projectID, "services", options.Services, "dependents", dependents, "stoppedDependents", stoppedDependents)
		if compProj, err = s.loadComposeProjectForProject(ctx, proj, prepare, slices.Concat(options.Services, dependents, stoppedDependents)...); err != nil {
			return tagsSaved, fmt.Errorf("failed to load compose project with dependents: %w", err)
		}
	}
	before, err := s.checkUpdateScope(ctx, projectID, compProj, options, slices.Concat(dependents, stoppedDependents))
	if err != nil {
		return tagsSaved, err
	}
	for name, svc := range compProj.Services {
		if options.PatchTargets != nil && !slices.Contains(options.Services, name) {
			// Compose must not pull a different image when recreating a dependent.
			svc.PullPolicy = composeTypes.PullPolicyNever
			compProj.Services[name] = svc
		}
		prepared, imageName, generated := projects.PrepareDeployServiceConfig(projectID, compProj.Name, name, svc)
		if !generated {
			continue
		}
		built, _, existsErr := s.imageService.InspectLocalImage(ctx, imageName)
		if existsErr != nil {
			return tagsSaved, existsErr
		}
		if built {
			compProj.Services[name] = prepared
		}
	}

	defer s.eventService.Correlation.BeginComposeWindow(compProj.Name)()

	if updateProjectStatusErr := s.updateProjectStatus(ctx, projectID, ProjectStatusDeploying); updateProjectStatusErr != nil {
		return tagsSaved, updateProjectStatusErr
	}
	restoreStatus := func(ctx context.Context) {
		if statusErr := s.updateProjectStatus(ctx, projectID, previousStatus); statusErr != nil {
			slog.ErrorContext(ctx, "failed to restore project status before service update", "projectId", projectID, "error", statusErr)
		}
	}

	progressWriter, _ := ctx.Value(docker.ProgressWriterKey{}).(io.Writer)
	// Build and pull_policy never services are skipped by the image pull, so Git-built ones are rebuilt here.
	if rebuildErr := s.deployment.RebuildSourceServices(ctx, compProj, options.Services, progressWriter, &options.User); rebuildErr != nil {
		restoreStatus(context.WithoutCancel(ctx))
		return tagsSaved, rebuildErr
	}
	authConfigs, authErr := s.containerRegistryService.GetAllRegistryAuthConfigs(ctx)
	if authErr != nil {
		slog.WarnContext(ctx, "failed to load registry auth for compose pulls", "error", authErr)
	}
	var previous map[string]string
	if !options.DeferPrune {
		previous = s.imagesBeforeUpdate(ctx, before, slices.Concat(options.Services, dependents))
	}
	if updateServicesErr := s.composeCoordinator.UpdateServices(ctx, types.ComposeServiceUpdate{
		Project: compProj, DockerHost: dockerHost, Services: options.Services, Dependents: dependents, StoppedDependents: stoppedDependents,
		Images: s.deployment.ImageOperations(&options.User, nil, options.PinnedImages), Progress: progressWriter,
		AuthConfigs: authConfigs, WaitTimeout: timeouts.GetDuration(s.settingsService.GetSettingsConfig().DeployWaitTimeout.AsInt(), timeouts.DefaultDeployWait),
		RestoreBeforeMutation: restoreStatus, KeepLocalImages: options.KeepLocalImages,
		Recover: func(ctx context.Context) {
			s.restoreRuntimeProjectStatus(ctx, projectID)
		},
	}); updateServicesErr != nil {
		return tagsSaved, updateServicesErr
	}

	s.reconcileSourcePreviews(ctx, proj, compProj)
	if statusErr := s.updateRuntimeProjectStatus(context.WithoutCancel(ctx), projectID, ProjectStatusRunning); statusErr != nil {
		return tagsSaved, statusErr
	}

	metadata := database.JSON{
		"action":      "update_services",
		"projectID":   projectID,
		"projectName": proj.Name,
		"services":    append([]string(nil), options.Services...),
	}
	if len(dependents) > 0 {
		metadata["dependents"] = dependents
	}
	if len(stoppedDependents) > 0 {
		metadata["stoppedDependents"] = stoppedDependents
	}
	s.logProjectEvent(ctx, eventInternal.EventTypeProjectUpdate, projectID, proj.Name, options.User, metadata, "could not log project service update action")

	if len(previous) > 0 {
		s.imageService.PruneAfterUpdate(ctx, previous, options.User)
	}
	return tagsSaved, nil
}

func (s *ProjectService) ArchiveProject(ctx context.Context, projectID string, user types.Actor) error {
	if _, external := discoveredProjectName(projectID); external {
		return common.ErrProjectExternal
	}
	unlock, err := s.LockProject(ctx, "archive project", projectID)
	if err != nil {
		return err
	}
	defer unlock()

	proj, err := s.GetProjectFromDatabaseByID(ctx, projectID)
	if err != nil {
		return err
	}
	if proj.IsArchived {
		return nil
	}

	// Live Docker state, not the possibly stale status row; a project without a compose file is allowed through.
	services, servicesErr := s.projectServices(ctx, projectID)
	switch {
	case servicesErr != nil && !errors.Is(servicesErr, common.ErrProjectComposeFileNotFound):
		return fmt.Errorf("cannot verify project is stopped before archiving: %w", servicesErr)
	case servicesErr == nil:
		if _, running := listing.ServiceCounts(services); running > 0 {
			return common.Classify(common.ErrProjectMustBeStopped, errors.New("project must be stopped before archiving"))
		}
	}

	now := time.Now().UTC()
	if archiveProjectErr := s.db.SetProjectArchived(ctx, database.SetProjectArchivedParams{ //exhaustruct:enforce
		IsArchived: true,
		ArchivedAt: &now,
		UpdatedAt:  &now,
		ID:         projectID,
	}); archiveProjectErr != nil {
		return fmt.Errorf("failed to archive project: %w", archiveProjectErr)
	}

	s.logProjectEvent(
		ctx, eventInternal.EventTypeProjectUpdate, projectID, proj.Name, user,
		database.JSON{"action": "archived", "projectID": projectID, "projectName": proj.Name},
		"could not log project archive action",
	)

	return nil
}

func (s *ProjectService) UnarchiveProject(ctx context.Context, projectID string, user types.Actor) error {
	if _, external := discoveredProjectName(projectID); external {
		return common.ErrProjectExternal
	}
	unlock, err := s.LockProject(ctx, "unarchive project", projectID)
	if err != nil {
		return err
	}
	defer unlock()

	proj, err := s.GetProjectFromDatabaseByID(ctx, projectID)
	if err != nil {
		return err
	}
	if !proj.IsArchived {
		return nil
	}

	if unarchiveProjectErr := s.db.SetProjectArchived(ctx, database.SetProjectArchivedParams{ //exhaustruct:enforce
		IsArchived: false,
		ArchivedAt: nil,
		UpdatedAt:  new(time.Now().UTC()),
		ID:         projectID,
	}); unarchiveProjectErr != nil {
		return fmt.Errorf("failed to unarchive project: %w", unarchiveProjectErr)
	}

	s.logProjectEvent(
		ctx, eventInternal.EventTypeProjectUpdate, projectID, proj.Name, user,
		database.JSON{"action": "unarchived", "projectID": projectID, "projectName": proj.Name},
		"could not log project unarchive action",
	)

	return nil
}

func (s *ProjectService) DeployProject(ctx context.Context, projectID string, user types.Actor, options *types.ProjectDeployOptions) error {
	unlock, err := s.LockProject(ctx, "deploy project", projectID)
	if err != nil {
		return err
	}
	defer unlock()
	return s.deployProject(ctx, projectID, user, options)
}

func (s *ProjectService) projectForDeployment(ctx context.Context, projectID string, options *types.ProjectDeployOptions) (*database.Project, error) {
	proj, err := s.getMutableProject(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if _, resolveErr := s.ResolveProjectComposeFile(ctx, proj); resolveErr != nil {
		return nil, resolveErr
	}
	if model, loadErr := s.getCachedComposeProject(ctx, proj, nil); loadErr == nil {
		return proj, s.refuseOrphanRemoval(ctx, proj, model, options)
	}
	return proj, nil
}

func (s *ProjectService) refuseOrphanRemoval(ctx context.Context, proj *database.Project, model *composeTypes.Project, options *types.ProjectDeployOptions) error {
	envOptions, _ := projects.ParseComposeEnvOptions(ctx, model.WorkingDir, projects.EnvMap(model.Environment))
	if !envOptions.RemoveOrphans && !projects.ResolveRemoveOrphans(strings.TrimSpace(kit.FromPtr(proj.GitOpsManagedBy)) != "", options) {
		return nil
	}
	return s.refuseSharedComposeName(ctx, proj, model.Name, false)
}

func (s *ProjectService) deployProject(ctx context.Context, projectID string, user types.Actor, options *types.ProjectDeployOptions) error {
	dockerHost, err := s.dockerService.DockerHost()
	if err != nil {
		return err
	}
	projectFromDb, err := s.projectForDeployment(ctx, projectID, options)
	if err != nil {
		return err
	}
	before, err := s.deploymentContainers(ctx, projectRecord(*projectFromDb), nil)
	if err != nil {
		return err
	}

	if updateProjectStatusErr := s.updateProjectStatus(ctx, projectID, ProjectStatusDeploying); updateProjectStatusErr != nil {
		return fmt.Errorf("failed to update project status to deploying: %w", updateProjectStatusErr)
	}
	var closeSuppression func()
	defer func() {
		if closeSuppression != nil {
			closeSuppression()
		}
	}()

	authConfigs, authErr := s.containerRegistryService.GetAllRegistryAuthConfigs(ctx)
	if authErr != nil {
		slog.WarnContext(ctx, "failed to load registry auth for compose pulls", "error", authErr)
	}
	progressWriter, _ := ctx.Value(docker.ProgressWriterKey{}).(io.Writer)
	previous := s.imagesBeforeUpdate(ctx, before, nil)
	projectModel, err := s.composeCoordinator.Deploy(ctx, types.ComposeDeployment{
		ProjectID: projectID, ProjectPath: projectFromDb.Path, DockerHost: dockerHost, Options: options,
		DefaultPullPolicy: s.settingsService.GetStringSetting(ctx, "defaultDeployPullPolicy"),
		GitOpsManaged:     strings.TrimSpace(kit.FromPtr(projectFromDb.GitOpsManagedBy)) != "",
		WaitTimeout:       timeouts.GetDuration(s.settingsService.GetSettingsConfig().DeployWaitTimeout.AsInt(), timeouts.DefaultDeployWait),
		AuthConfigs:       authConfigs,
		Progress:          progressWriter,
		PreDeploy: func(ctx context.Context) error {
			return s.lifecycleService.runPreDeploy(ctx, projectFromDb, user)
		},
		Load: func(ctx context.Context) (*composeTypes.Project, error) {
			model, loadComposeProjectForProjectErr := s.loadComposeProjectForProject(ctx, projectFromDb, deployment.PrepareProjectBindDirectories(projectFromDb.Path))
			if loadComposeProjectForProjectErr != nil {
				return nil, loadComposeProjectForProjectErr
			}
			// A top-level Compose name can override the stored project name.
			if model.Name != projects.NormalizeProjectName(projectFromDb.Name) {
				if _, guardErr := s.deploymentContainers(ctx, types.ProjectRecord{Name: model.Name}, nil); guardErr != nil {
					return nil, guardErr
				}
			}
			if orphanErr := s.refuseOrphanRemoval(ctx, projectFromDb, model, options); orphanErr != nil {
				return nil, orphanErr
			}
			closeSuppression = s.eventService.Correlation.BeginComposeWindow(model.Name)
			return model, nil
		},
		ResolveImages: func(ctx context.Context) (types.ComposeImageOperations, error) {
			operations := s.deployment.ImageOperations(&user, nil, nil)
			return types.ComposeImageOperations{
				Inspect: operations.Inspect,
				// Deployment pulls are recorded as system actions; builds retain the requesting actor.
				Pull:          s.deployment.ImageOperations(nil, nil, nil).Pull,
				Build:         operations.Build,
				BuildProvider: operations.BuildProvider,
			}, nil
		},
		Recover: func(ctx context.Context) {
			s.restoreRuntimeProjectStatus(ctx, projectID)
		},
	})
	if err != nil {
		return err
	}

	s.reconcileSourcePreviews(ctx, projectFromDb, projectModel)
	s.recordGitOpsDeployment(context.WithoutCancel(ctx), projectFromDb, projectModel)
	s.logProjectEvent(
		ctx, eventInternal.EventTypeProjectDeploy, projectID, projectModel.Name, user,
		database.JSON{"action": "deploy", "projectID": projectID, "projectName": projectModel.Name},
		"could not log project deployment action",
	)

	if statusErr := s.updateRuntimeProjectStatus(context.WithoutCancel(ctx), projectID, ProjectStatusRunning); statusErr != nil {
		slog.ErrorContext(ctx, "failed to update project status and counts after deploy", "projectId", projectID, "error", statusErr)
	}
	if len(previous) > 0 {
		s.imageService.PruneAfterUpdate(ctx, previous, user)
	}
	return nil
}

func (s *ProjectService) DownProject(ctx context.Context, projectID string, user types.Actor) error {
	unlock, err := s.LockProject(ctx, "down project", projectID)
	if err != nil {
		return err
	}
	defer unlock()

	projectFromDb, err := s.getMutableProject(ctx, projectID)
	if err != nil {
		return err
	}
	proj, err := s.loadComposeProjectForProject(ctx, projectFromDb, nil)
	if err != nil {
		return fmt.Errorf("failed to load compose project: %w", err)
	}
	if nameErr := s.refuseSharedComposeName(ctx, projectFromDb, proj.Name, false); nameErr != nil {
		return nameErr
	}
	return s.downProject(ctx, projectFromDb, proj, user)
}

func (s *ProjectService) downProject(ctx context.Context, projectFromDb *database.Project, proj *composeTypes.Project, user types.Actor) error {
	dockerHost, err := s.dockerService.DockerHost()
	if err != nil {
		return err
	}
	projectID := projectFromDb.ID

	if updateProjectStatusErr := s.updateProjectStatus(ctx, projectID, ProjectStatusStopped); updateProjectStatusErr != nil {
		return fmt.Errorf("failed to update project status to stopping: %w", updateProjectStatusErr)
	}

	defer s.eventService.Correlation.BeginComposeWindow(proj.Name)()

	if composeDownErr := projects.ComposeDown(ctx, types.ComposeDownOptions{
		Project:    proj,
		DockerHost: dockerHost,
	}); composeDownErr != nil {
		_ = s.updateProjectStatus(context.WithoutCancel(ctx), projectID, projectFromDb.Status)
		return fmt.Errorf("failed to bring down project: %w", composeDownErr)
	}

	s.recordGitOpsDeployment(context.WithoutCancel(ctx), projectFromDb, nil)
	s.logProjectEvent(ctx, eventInternal.EventTypeProjectStop, projectID, projectFromDb.Name, user, database.JSON{
		"action":      "down",
		"projectID":   projectID,
		"projectName": projectFromDb.Name,
	}, "could not log project down action")

	return s.updateProjectStatusAndCounts(context.WithoutCancel(ctx), projectID, kit.Some(ProjectStatusStopped))
}

func (s *ProjectService) CreateProject(ctx context.Context, opts CreateProjectOptions) (*database.Project, error) {
	normalizedUITags, err := projects.NormalizeProjectTags(opts.Tags)
	if err != nil {
		return nil, fmt.Errorf("invalid project tags: %w", err)
	}
	normalizedTagColors, err := tags.NormalizeProjectTagColors(opts.TagColors)
	if err != nil {
		return nil, fmt.Errorf("invalid project tag colors: %w", err)
	}
	envContent := opts.EnvContent
	// A top-level `name:` in the compose file is authoritative over the submitted project name.
	name := cmp.Or(projects.ComposeContentProjectName(opts.ComposeContent), opts.Name)

	env := s.newProjectMetadataEnv(ctx, nil)
	if env.projectsDirectoryErr != nil {
		return nil, fmt.Errorf("failed to get projects directory: %w", env.projectsDirectoryErr)
	}
	globalEnvDirectory := env.projectsDirectory
	projectsDirectory, err := s.createRootDirectory(ctx, opts.Directory)
	if err != nil {
		return nil, err
	}

	staged, cleanupStaged, err := stageRestore(ctx, projectsDirectory, opts.Restore)
	if err != nil {
		return nil, err
	}
	defer cleanupStaged()

	// Held through the DB insert so concurrent creates and syncs cannot claim a half-written directory.
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if nameErr := s.ensureProjectNameAvailable(ctx, name, ""); nameErr != nil {
		return nil, nameErr
	}

	basePath := filepath.Join(projectsDirectory, projects.SanitizeProjectName(name))
	projectPath, folderName, reused, err := kit.Ternary(!opts.ExactName, func() (string, string, bool, error) {
		// Projects at or nested beneath an existing directory claim it.
		return projects.CreateUniqueDir(ctx, projectsDirectory, basePath, name, fs.DirPerm, func(dir string) (bool, error) {
			nestedPattern := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(dir+string(filepath.Separator)) + "%"
			claims, countErr := s.db.CountProjectsInDirectory(ctx, database.CountProjectsInDirectoryParams{Path: dir, NestedPattern: nestedPattern})
			return claims > 0, countErr
		})
	}, func() (string, string, bool, error) {
		exactPath, exactFolder, exactErr := projects.CreateExactDir(ctx, projectsDirectory, basePath, name, fs.DirPerm)
		return exactPath, exactFolder, false, exactErr
	})()
	if err != nil {
		return nil, fmt.Errorf("failed to create project directory: %w", err)
	}
	projectLogical, err := acfs.Root{Path: projectsDirectory}.LogicalPath(projectPath)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve created project directory: %w", err)
	}

	// A reused directory only gains absent paths, so rollback removes just what was added.
	cleanupCtx := context.WithoutCancel(ctx)
	undo := func() error { return acfs.Root{Path: projectsDirectory}.RemoveAll(cleanupCtx, projectLogical) }
	if reused {
		targets := []string{cmp.Or(opts.ComposeFileName, projects.DefaultComposeFileName), projects.EffectiveEnvFileName}
		for _, change := range opts.Manifest.FileChanges {
			targets = append(targets, workspace.ChangeTargetPaths(change)...)
		}
		var absentPaths []string
		for _, target := range targets {
			entry, statErr := acfs.Root{Path: projectPath}.Stat(ctx, "/"+target, acfs.StatOptions{})
			switch {
			case errors.Is(statErr, os.ErrNotExist):
				absentPaths = append(absentPaths, target)
			case statErr != nil:
				return nil, workspace.WrapProjectWorkspaceError(statErr)
			case target != projects.EffectiveEnvFileName || entry.IsDirectory:
				return nil, common.Classify(common.ErrProjectWorkspaceConflict, fmt.Errorf("%s already exists in existing directory %q and cannot be changed", target, folderName))
			}
		}
		envContent = kit.Ternary(strings.TrimSpace(kit.FromPtr(envContent)) == "", nil, envContent)
		if envContent != nil {
			currentEnv, readEnvErr := acfs.Host{}.ReadFile(ctx, filepath.Join(projectPath, projects.EffectiveEnvFileName))
			if !errors.Is(readEnvErr, os.ErrNotExist) && (readEnvErr != nil || string(currentEnv) != *envContent) {
				return nil, common.Classify(common.ErrProjectWorkspaceConflict, fmt.Errorf(".env already exists in %q with different content; clear the environment content to keep it", folderName))
			}
		}
		backup, cleanupBackup, backupProjectDirectoryErr := projects.BackupProjectDirectory(
			ctx, projectsDirectory, projectPath, ".project-update-backup-*", projects.ProjectUpdateBackupScope{Paths: absentPaths},
		)
		if backupProjectDirectoryErr != nil {
			return nil, backupProjectDirectoryErr
		}
		defer cleanupBackup()
		undo = func() error {
			return projects.RestoreProjectDirectoryBackup(cleanupCtx, projectsDirectory, projectPath, backup)
		}
	}
	rollback := func(cause error) error {
		if undoErr := undo(); undoErr != nil {
			return errors.Join(cause, fmt.Errorf("roll back project directory: %w", undoErr))
		}
		return cause
	}

	composePath := filepath.Join(projectPath, cmp.Or(opts.ComposeFileName, projects.DefaultComposeFileName))
	if opts.Archive != nil || staged != "" {
		detected, unpackErr := s.unpackProjectArchive(ctx, projectArchiveUnpack{
			Staged:             staged,
			Archive:            opts.Archive,
			ProjectsDirectory:  projectsDirectory,
			GlobalEnvDirectory: globalEnvDirectory,
			ProjectPath:        projectPath,
			DirName:            folderName,
			Name:               name,
		}, env)
		if unpackErr != nil {
			return nil, rollback(unpackErr)
		}
		composePath = detected
	} else {
		if applyProjectWorkspaceChangesErr := workspacepkg.Apply(ctx, projectPath, opts.Manifest.FileChanges, opts.Uploads, workspacepkg.Options{
			ProtectedFiles:   projects.ProtectedProjectFilePaths(opts.ComposeFileName),
			MaxFileSizeBytes: workspacepkg.MaxFileSizeBytes(s.settingsService.GetIntSetting(ctx, "projectWorkspaceMaxFileSizeMb")),
		}); applyProjectWorkspaceChangesErr != nil {
			return nil, rollback(workspace.WrapProjectWorkspaceError(applyProjectWorkspaceChangesErr))
		}

		// GitOps creates tolerate unset ${VAR} references like git sync updates; interactive creates stay strict.
		if validateComposeContentForUpdateErr := projects.ValidateComposeContentForUpdate(ctx, projects.ValidateComposeRequest{
			ProjectsDirectory: globalEnvDirectory,
			ProjectPath:       projectPath,
			ProjectName:       name,
			ComposeContent:    opts.ComposeContent,
			EnvContent:        envContent,
			Lenient:           opts.ExactName,
		}); validateComposeContentForUpdateErr != nil {
			return nil, rollback(fmt.Errorf("invalid compose file: %w", validateComposeContentForUpdateErr))
		}

		if writeProjectFilesErr := projects.WriteProjectFiles(ctx, projects.ComposeFileWrite{
			ProjectsRoot:       projectsDirectory,
			GlobalEnvDirectory: globalEnvDirectory,
			DirPath:            projectPath,
			Content:            opts.ComposeContent,
			FileName:           opts.ComposeFileName,
		}, envContent); writeProjectFilesErr != nil {
			return nil, rollback(fmt.Errorf("failed to save project files: %w", writeProjectFilesErr))
		}
	}
	composeMeta, err := projects.ParseArcaneComposeMetadata(
		ctx,
		composePath,
		env.projectsDirectory,
		env.autoInjectEnv,
	)
	if err != nil {
		slog.WarnContext(ctx, "failed to read Compose project tags during creation", "projectName", name, "error", err)
	}
	// Compose owns the tags it declares, so they are not attached as UI tags.
	normalizedUITags = slices.DeleteFunc(normalizedUITags, func(tag string) bool {
		return slices.ContainsFunc(kit.Ternary(err == nil, composeMeta.ProjectTags, nil), func(composeTag types.ProjectTagOption) bool { return composeTag.Name == tag })
	})

	proj := &database.Project{
		ID:      opts.ID,
		Name:    name,
		DirName: &folderName,
		Path:    projectPath,
		Status:  ProjectStatusStopped,
	}

	if transactionErr := s.db.InTx(cleanupCtx, func(tx *database.Queries) error {
		if createProjectErr := insertProject(cleanupCtx, tx, opts.GitOpsSync, proj); createProjectErr != nil {
			return createProjectErr
		}
		return cmp.Or(tags.AttachInitial(cleanupCtx, tx, proj.ID, normalizedUITags, normalizedTagColors), ctx.Err())
	}); transactionErr != nil {
		return nil, rollback(fmt.Errorf("failed to create project: %w", transactionErr))
	}
	s.refreshComposeProjectName(ctx, proj, env)
	s.refreshProjectImageRefs(ctx, proj, env)
	if reconcileComposeProjectTagsErr := s.reconcileComposeProjectTags(ctx, proj.ID, kit.Ternary(err == nil, composeMeta.ProjectTags, nil)); reconcileComposeProjectTagsErr != nil {
		databaseCleanupErr := s.db.InTx(cleanupCtx, func(tx *database.Queries) error {
			return deleteCreatedProject(cleanupCtx, tx, opts.GitOpsSync, proj.ID)
		})
		return nil, rollback(errors.Join(
			fmt.Errorf("reconcile Compose project tags: %w", reconcileComposeProjectTagsErr),
			kit.Ternary(databaseCleanupErr == nil, nil, fmt.Errorf("rollback project database state after tag reconciliation failure: %w", databaseCleanupErr)),
		))
	}
	if opts.GitOpsSync != nil {
		opts.GitOpsSync.ProjectID = &proj.ID
	}

	s.logProjectEvent(
		ctx, eventInternal.EventTypeProjectCreate, proj.ID, proj.Name, opts.Actor,
		database.JSON{"action": "create", "projectID": proj.ID, "projectName": proj.Name, "path": projectPath, "reusedDirectory": reused},
		"could not log project creation",
	)

	return proj, nil
}

func stageRestore(ctx context.Context, projectsDirectory string, restore func(ctx context.Context, projectPath string) error) (string, func(), error) {
	if restore == nil {
		return "", func() {}, nil
	}
	root := acfs.Root{Path: projectsDirectory}
	staged, err := root.MkdirTemp(ctx, "/", projects.RestoreScratchPrefix+"*")
	if err != nil {
		return "", nil, fmt.Errorf("failed to create project restore directory: %w", err)
	}
	cleanup := func() {
		if removeErr := root.RemoveAll(context.WithoutCancel(ctx), staged); removeErr != nil {
			slog.WarnContext(ctx, "failed to remove project restore directory", "path", staged, "error", removeErr)
		}
	}
	if chmodErr := root.Chmod(ctx, staged, fs.DirPerm); chmodErr != nil {
		cleanup()
		return "", nil, fmt.Errorf("failed to prepare project restore directory: %w", chmodErr)
	}
	if restoreErr := restore(ctx, filepath.Join(projectsDirectory, filepath.FromSlash(strings.TrimPrefix(staged, "/")))); restoreErr != nil {
		cleanup()
		return "", nil, fmt.Errorf("restore the project files: %w", restoreErr)
	}
	return staged, cleanup, nil
}

// unpackProjectArchive extracts an imported project, renames its Compose
// identity to the requested name, and returns the compose file path.
func (s *ProjectService) unpackProjectArchive(ctx context.Context, unpack projectArchiveUnpack, env *projectMetadataEnv) (string, error) {
	if unpack.Staged != "" {
		root := acfs.Root{Path: unpack.ProjectsDirectory}
		projectLogical, err := root.LogicalPath(unpack.ProjectPath)
		if err == nil {
			err = root.Remove(ctx, projectLogical)
		}
		if err == nil {
			err = root.Rename(ctx, unpack.Staged, projectLogical)
		}
		if err != nil {
			return "", fmt.Errorf("move the restored project files into place: %w", err)
		}
	} else if unpackErr := projects.UnpackProjectDirectory(ctx, unpack.ProjectPath, unpack.Archive); unpackErr != nil {
		return "", common.Classify(common.ErrValidation, fmt.Errorf("invalid project archive: %w", unpackErr))
	}
	detected, detectErr := projects.DetectComposeFile(ctx, unpack.ProjectsDirectory, unpack.ProjectPath)
	if detected == "" {
		return "", common.Classify(common.ErrValidation, fmt.Errorf("project archive has no compose file: %w", cmp.Or(detectErr, common.ErrComposeFileNotFound)))
	}
	// The imported files must deploy under the requested name, not the source project's.
	composeName := projects.NormalizeProjectName(unpack.Name)
	if rewriteErr := projects.RewriteComposeProjectName(ctx, projects.ComposeProjectNameRewrite{
		ProjectsDirectory: unpack.GlobalEnvDirectory,
		ProjectPath:       unpack.ProjectPath,
		ComposeFile:       detected,
		Name:              composeName,
	}); rewriteErr != nil {
		return "", common.Classify(common.ErrValidation, fmt.Errorf("apply project name to imported compose files: %w", rewriteErr))
	}
	composeContent, readErr := acfs.Host{}.ReadFile(ctx, detected)
	if readErr != nil {
		return "", fmt.Errorf("read imported compose file: %w", readErr)
	}
	if validateErr := projects.ValidateComposeContentForUpdate(ctx, projects.ValidateComposeRequest{
		ProjectsDirectory: unpack.GlobalEnvDirectory,
		ProjectPath:       unpack.ProjectPath,
		ProjectName:       unpack.Name,
		ComposeContent:    string(composeContent),
		Lenient:           true,
	}); validateErr != nil {
		return "", common.Classify(common.ErrValidation, fmt.Errorf("invalid compose file: %w", validateErr))
	}
	identity, identityErr := projectsync.LoadComposeMetadata(
		ctx, s.composeIdentities, unpack.ProjectPath, unpack.DirName, env.projectsDirectory,
		env.autoInjectEnv, env.pathMapper(),
	)
	if identityErr == nil && identity.ExplicitProjectName && identity.ResolvedProjectName != composeName {
		return "", common.Classify(common.ErrValidation, fmt.Errorf(
			"project archive declares Compose project name %q, which could not be changed to the requested name %q; use a literal top-level name or COMPOSE_PROJECT_NAME",
			identity.ResolvedProjectName, composeName,
		))
	}
	return detected, nil
}

func (s *ProjectService) ImportProjectArchive(ctx context.Context, request types.ImportProjectArchive, user types.Actor) (*database.Project, error) {
	archive, _, cleanupSession, err := s.uploads.Consume(ctx, types.UploadKindProjectArchive, request.UploadID)
	if err != nil {
		return nil, err
	}
	defer cleanupSession()
	return s.importArchive(ctx, CreateProjectOptions{
		Archive:   archive,
		Actor:     user,
		Name:      request.Name,
		ID:        request.ProjectID,
		Tags:      request.Tags,
		ExactName: true,
	})
}

func (s *ProjectService) importArchive(ctx context.Context, opts CreateProjectOptions) (*database.Project, error) {
	proj, err := s.CreateProject(ctx, opts)
	if errors.Is(err, projects.ErrProjectDirExists) {
		return nil, common.Classify(common.ErrProjectWorkspaceConflict, fmt.Errorf("a project directory for %q already exists", opts.Name))
	}
	return proj, err
}

func (s *ProjectService) rewriteComposeName(ctx context.Context, projectID, name string) error {
	projectsDir, err := s.GetProjectsDirectory(ctx)
	if err != nil {
		return err
	}
	proj, err := s.GetProjectFromDatabaseByID(ctx, projectID)
	if err != nil {
		return err
	}
	composeFile, err := s.ResolveProjectComposeFile(ctx, proj)
	if err != nil {
		return fmt.Errorf("resolve the compose file of project %s: %w", proj.Name, err)
	}
	return projects.RewriteComposeProjectName(ctx, projects.ComposeProjectNameRewrite{
		ProjectsDirectory: projectsDir,
		ProjectPath:       proj.Path,
		ComposeFile:       composeFile,
		Name:              name,
	})
}

func (s *ProjectService) ExportProjectArchive(ctx context.Context, projectID string) (*types.UploadSession, error) {
	proj, err := s.GetProjectFromDatabaseByID(ctx, projectID)
	if err != nil {
		return nil, err
	}
	pack := func(w io.Writer) error {
		return projects.PackProjectDirectory(ctx, proj.Path, w)
	}
	session, err := s.uploads.WriteSession(ctx, uploadInternal.WriteSessionOptions{
		Write:    pack,
		Kind:     types.UploadKindProjectArchive,
		Filename: projects.SanitizeProjectName(proj.Name) + ".tar.gz",
		Target:   proj.ID,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to package project %s: %w", proj.Name, err)
	}
	return session, nil
}

func (s *ProjectService) createRootDirectory(ctx context.Context, directory string) (string, error) {
	roots, err := s.projectsRoots(ctx)
	if err != nil {
		return "", fmt.Errorf("failed to get projects directory: %w", err)
	}
	if strings.TrimSpace(directory) == "" {
		return roots[0].ContainerPath, nil
	}
	for _, root := range roots {
		if root.Enabled && root.ContainerPath == filepath.Clean(strings.TrimSpace(directory)) {
			return root.ContainerPath, nil
		}
	}
	return "", common.Classify(common.ErrValidation, &types.FieldError{
		Field: "directory",
		Err:   fmt.Errorf("directory %q is not an enabled projects directory", directory),
	})
}

func (s *ProjectService) DestroyProject(ctx context.Context, projectID string, opts types.ProjectDestroyOptions, user types.Actor) error {
	if _, external := discoveredProjectName(projectID); external {
		return common.ErrProjectExternal
	}
	slog.DebugContext(ctx, "DestroyProject service called",
		"projectId", projectID,
		"removeFiles", opts.RemoveFiles,
		"removeVolumes", opts.RemoveVolumes,
		"userId", user.ID,
		"username", user.Username)

	unlock, err := s.LockProject(ctx, "destroy project", projectID)
	if err != nil {
		return err
	}
	defer unlock()
	return s.destroyProject(ctx, projectID, opts, user)
}

func (s *ProjectService) destroyProject(ctx context.Context, projectID string, opts types.ProjectDestroyOptions, user types.Actor) error {
	proj, err := s.GetProjectFromDatabaseByID(ctx, projectID)
	if err != nil {
		return err
	}

	slog.DebugContext(ctx, "Found project to destroy",
		"projectName", proj.Name,
		"projectPath", proj.Path)

	quarantine := false
	if !opts.RemoveFiles {
		if projectsDir, dirErr := s.ProjectRootDirectory(ctx, proj.Path); dirErr != nil {
			slog.WarnContext(ctx, "Failed to resolve projects directory for quarantine", "error", dirErr)
		} else {
			quarantine = paths.IsSafeSubdirectory(projectsDir, proj.Path) && filepath.Clean(projectsDir) != filepath.Clean(proj.Path)
		}
	}
	if opts.RemoveFiles || quarantine {
		if soleErr := s.soleDirectory(ctx, types.Project{
			ID:   proj.ID,
			Name: proj.Name,
			Path: proj.Path,
		}); soleErr != nil {
			return soleErr
		}
	}

	var compProj *composeTypes.Project
	if !opts.KeepContainers || opts.RemoveVolumes {
		var loadErr error
		if compProj, loadErr = s.loadComposeProjectForProject(ctx, proj, nil); loadErr != nil {
			slog.WarnContext(ctx, "compose file could not be loaded; identifying the project by its container labels", "projectId", projectID, "path", proj.Path, "error", loadErr)
			if compProj, err = s.deployedComposeProject(ctx, proj, opts.RemoveVolumes); err != nil {
				return fmt.Errorf("failed to identify the project's containers: %w", err)
			}
		}
	}

	if compProj != nil {
		if nameErr := s.refuseSharedComposeName(ctx, proj, compProj.Name, opts.RemoveVolumes); nameErr != nil {
			return nameErr
		}
	}
	if compProj != nil && !opts.KeepContainers {
		if downErr := s.downProject(ctx, proj, compProj, types.SystemUser); downErr != nil && !errdefs.IsNotFound(downErr) {
			return fmt.Errorf("failed to bring down project: %w", downErr)
		}
	}

	if compProj != nil && opts.RemoveVolumes {
		dockerHost, hostErr := s.dockerService.DockerHost()
		if hostErr != nil {
			return hostErr
		}
		release, prepareErr := opts.PrepareVolumeRemoval(ctx, removableVolumeNames(compProj))
		if prepareErr != nil {
			return fmt.Errorf("failed to prepare project volumes for removal: %w", prepareErr)
		}
		defer release()
		defer s.eventService.Correlation.BeginComposeWindow(compProj.Name)()
		if derr := projects.ComposeDown(ctx, types.ComposeDownOptions{
			Project:       compProj,
			DockerHost:    dockerHost,
			RemoveVolumes: true,
		}); derr != nil && !errdefs.IsNotFound(derr) {
			return fmt.Errorf("failed to remove project volumes: %w", derr)
		}
	}

	if opts.RemoveFiles {
		slog.DebugContext(ctx, "Removing project files", "path", proj.Path)
		// An imported project can live anywhere, so removal is rooted at its parent directory.
		if removeAllErr := (acfs.Root{Path: filepath.Dir(proj.Path)}).RemoveAll(ctx, "/"+filepath.Base(proj.Path)); removeAllErr != nil {
			slog.ErrorContext(ctx, "Failed to remove project files", "path", proj.Path, "error", removeAllErr)
			if errors.Is(removeAllErr, os.ErrPermission) {
				return fmt.Errorf(
					"failed to remove project files: %s or its parent directory is not writable by the runtime user (uid %d, gid %d); fix their ownership or set PUID/PGID to a user that can write to both: %w",
					proj.Path, os.Geteuid(), os.Getegid(), removeAllErr,
				)
			}
			return fmt.Errorf("failed to remove project files: %w", removeAllErr)
		}
		slog.InfoContext(ctx, "Project files removed successfully", "path", proj.Path)
		ctx = context.WithoutCancel(ctx)
	}

	if transactionErr := s.db.InTx(ctx, func(tx *database.Queries) error {
		return deleteProject(ctx, tx, projectID)
	}); transactionErr != nil {
		return fmt.Errorf("failed to delete project from database: %w", transactionErr)
	}
	s.Deleted.Publish(projectID)

	if quarantine {
		trashName := fmt.Sprintf("%s%s-%d", projects.ArcaneTrashPrefix, filepath.Base(proj.Path), time.Now().Unix())
		trashPath := filepath.Join(filepath.Dir(proj.Path), trashName)
		if renameErr := (acfs.Root{Path: filepath.Dir(proj.Path)}).Rename(ctx, "/"+filepath.Base(proj.Path), "/"+trashName); renameErr != nil {
			slog.WarnContext(ctx, "Failed to quarantine project files", "path", proj.Path, "trashPath", trashPath, "error", renameErr)
		} else {
			slog.InfoContext(ctx, "Project files quarantined successfully", "path", proj.Path, "trashPath", trashPath)
		}
	}
	s.invalidateProjectCaches(projectID)

	s.logProjectEvent(ctx, eventInternal.EventTypeProjectDelete, projectID, proj.Name, user, database.JSON{
		"action":        "destroy",
		"projectID":     projectID,
		"projectName":   proj.Name,
		"removeFiles":   opts.RemoveFiles,
		"removeVolumes": opts.RemoveVolumes,
	}, "could not log project destroy action")

	return nil
}

func (s *ProjectService) refuseSharedComposeName(ctx context.Context, proj *database.Project, composeName string, removeVolumes bool) error {
	containers, err := s.dockerService.ListContainers(ctx, true)
	if err != nil {
		return err
	}
	startedFrom := make(map[string]string)
	for _, c := range containers {
		if dir := c.Labels[composeapi.WorkingDirLabel]; dir != "" && docker.ComposeProjectLabel(c.Labels) == composeName {
			startedFrom[filepath.Clean(dir)] = docker.ContainerNameFromNames(c.Names)
		}
	}
	others, err := s.db.ListProjectIdentities(ctx)
	if err != nil {
		return fmt.Errorf("list projects: %w", err)
	}
	mapper := s.projectPathMapper(ctx)
	for _, other := range others {
		if other.ID == proj.ID {
			continue
		}
		container := startedFrom[filepath.Clean(other.Path)]
		if mapper != nil {
			if hostPath, _, mapErr := mapper.ContainerToHost(other.Path); mapErr == nil && hostPath != "" {
				container = cmp.Or(container, startedFrom[filepath.Clean(hostPath)])
			}
		}
		switch {
		case container != "":
			return common.Classify(common.ErrConflict, fmt.Errorf(
				"container %s belongs to project %s in %s, which uses the same Compose name %q, so it would be removed too; give one of the two projects its own name: in its Compose file",
				container, other.Name, other.Path, composeName,
			))
		case removeVolumes && cmp.Or(kit.FromPtr(other.ComposeProjectName), projects.NormalizeProjectName(other.Name)) == composeName:
			return common.Classify(common.ErrConflict, fmt.Errorf(
				"project %s in %s uses the same Compose name %q, so its volumes could be removed too; "+
					"delete this project without its volumes, or give one of the two projects its own name: in its Compose file",
				other.Name, other.Path, composeName,
			))
		}
	}
	return nil
}

func (s *ProjectService) deployedComposeProject(ctx context.Context, proj *database.Project, removeVolumes bool) (*composeTypes.Project, error) {
	containers, err := s.dockerService.ListContainers(ctx, true)
	if err != nil {
		return nil, err
	}
	dirs := []string{filepath.Clean(proj.Path)}
	if mapper := s.projectPathMapper(ctx); mapper != nil {
		hostPath, _, mapErr := mapper.ContainerToHost(proj.Path)
		if mapErr != nil {
			return nil, mapErr
		}
		dirs = append(dirs, filepath.Clean(hostPath))
	}

	deployed := ""
	mounted := make(map[string]struct{})
	for _, c := range containers {
		name := docker.ComposeProjectLabel(c.Labels)
		if name == "" || !slices.Contains(dirs, filepath.Clean(c.Labels[composeapi.WorkingDirLabel])) {
			continue
		}
		if deployed != "" && deployed != name {
			return nil, common.Classify(common.ErrConflict, fmt.Errorf(
				"the compose file can't be loaded, and %s has containers from two Compose projects, %q and %q, so some may belong to another project; "+
					"repair the compose file, then delete the project again. Only remove containers yourself if you know they belong to this project",
				proj.Path, deployed, name,
			))
		}
		deployed = name
		for _, mount := range c.Mounts {
			mounted[mount.Name] = struct{}{}
		}
	}

	name := cmp.Or(deployed, kit.FromPtr(proj.ComposeProjectName), projects.NormalizeProjectName(proj.Name))
	for _, c := range containers {
		if docker.ComposeProjectLabel(c.Labels) == name && !slices.Contains(dirs, filepath.Clean(c.Labels[composeapi.WorkingDirLabel])) {
			return nil, common.Classify(common.ErrConflict, fmt.Errorf(
				"the compose file can't be loaded, and container %s of Compose project %q was started from %q instead of %s, so it may belong to another project; "+
					"repair the compose file and give this project a unique name, then delete it again. Only remove the container if you know it belongs to this project",
				docker.ContainerNameFromNames(c.Names), name, c.Labels[composeapi.WorkingDirLabel], proj.Path,
			))
		}
	}

	removable := composeTypes.Volumes{}
	if removeVolumes {
		listed, listErr := s.dockerService.ListVolumes(ctx)
		if listErr != nil {
			return nil, fmt.Errorf("failed to list volumes: %w", listErr)
		}
		for _, volume := range listed.Items {
			if docker.ComposeProjectLabel(volume.Labels) != name {
				continue
			}
			if _, ok := mounted[volume.Name]; !ok {
				return nil, common.Classify(common.ErrConflict, fmt.Errorf(
					"the compose file can't be loaded, and no container of this project uses volume %s, so it may belong to another project named %q; "+
						"delete the project without removing volumes. Only remove the volume yourself if you know it belongs to this project",
					volume.Name, name,
				))
			}
			removable[volume.Name] = composeTypes.VolumeConfig{Name: volume.Name}
		}
	}
	if deployed == "" {
		return nil, nil
	}
	return &composeTypes.Project{
		Name:    name,
		Volumes: removable,
	}, nil
}

func removableVolumeNames(compProj *composeTypes.Project) []string {
	names := make([]string, 0, len(compProj.Volumes))
	for _, vol := range compProj.Volumes {
		if !vol.External {
			names = append(names, volumes.EngineName(vol.Name))
		}
	}
	return names
}

func (s *ProjectService) projectContainers(ctx context.Context, project types.ProjectRecord) ([]mobyContainer.Summary, error) {
	containers, err := s.dockerService.ListContainers(ctx, true)
	if err != nil {
		return nil, err
	}
	return listing.IndexComposeContainers(containers).ProjectContainers(project), nil
}

func (s *ProjectService) deploymentContainers(ctx context.Context, project types.ProjectRecord, scope composeTypes.Services) ([]mobyContainer.Summary, error) {
	containers, err := s.projectContainers(ctx, project)
	if err != nil {
		return nil, fmt.Errorf("check project for self-redeploy: %w", err)
	}
	if runsArcane(containers, scope) {
		return nil, common.ErrSelfRedeployBlocked
	}
	return containers, nil
}

func (s *ProjectService) imagesBeforeUpdate(ctx context.Context, containers []mobyContainer.Summary, services []string) map[string]string {
	if !s.settingsService.GetBoolSetting(ctx, "pruneAfterUpdating") {
		return nil
	}
	previous := make(map[string]string, len(containers))
	for _, c := range containers {
		service := docker.ComposeServiceLabel(c.Labels)
		if service != "" && (len(services) == 0 || slices.Contains(services, service)) {
			previous[docker.ContainerNameFromNames(c.Names)] = c.ImageID
		}
	}
	return previous
}

func runsArcane(containers []mobyContainer.Summary, scope composeTypes.Services) bool {
	currentContainerID, currentContainerErr := cgroup.CurrentContainerID()
	return slices.ContainsFunc(containers, func(c mobyContainer.Summary) bool {
		if _, included := scope[docker.ComposeServiceLabel(c.Labels)]; scope != nil && !included {
			return false
		}
		return labels.ShouldDisableArcaneServerRedeploy(labels.RedeployCheck{
			CurrentErr:         currentContainerErr,
			Labels:             c.Labels,
			ContainerID:        c.ID,
			CurrentContainerID: currentContainerID,
		})
	})
}

func (s *ProjectService) soleDirectory(ctx context.Context, project types.Project) error {
	roots, err := s.projectsRoots(ctx)
	if err != nil {
		return err
	}
	resolve := func(path string) string {
		resolved, _ := projects.ResolveDirectoryIdentity(path)
		return cmp.Or(resolved, path)
	}
	dir := resolve(project.Path)
	holds := func(path string) bool {
		return paths.IsSafeSubdirectory(project.Path, path) || paths.IsSafeSubdirectory(dir, resolve(path))
	}
	for _, root := range roots {
		if holds(root.ContainerPath) {
			return common.Classify(common.ErrValidation, fmt.Errorf(
				"project %s is the projects directory %s, which is shared with other projects", project.Name, root.ContainerPath,
			))
		}
	}
	others, err := s.db.ListProjectIdentities(ctx)
	if err != nil {
		return fmt.Errorf("list projects: %w", err)
	}
	for _, other := range others {
		if other.ID != project.ID && holds(other.Path) {
			return common.Classify(common.ErrValidation, fmt.Errorf(
				"the directory of project %s holds project %s, so its files are shared with another project", project.Name, other.Name,
			))
		}
	}
	return nil
}

func changedServices(before, after []mobyContainer.Summary) []string {
	previous := make(map[string]mobyContainer.Summary)
	for _, c := range before {
		if name := docker.ComposeServiceLabel(c.Labels); name != "" {
			previous[name] = c
		}
	}
	var changes []string
	seen := make(map[string]bool)
	for _, c := range after {
		name := docker.ComposeServiceLabel(c.Labels)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		old, exists := previous[name]
		delete(previous, name)
		switch {
		case !exists || old.Image != c.Image:
			changes = append(changes, fmt.Sprintf("%s: %s → %s", name, cmp.Or(old.Image, "—"), c.Image))
		case old.ImageID != "" && c.ImageID != "" && old.ImageID != c.ImageID:
			changes = append(changes, fmt.Sprintf("%s: %s (%.12s → %.12s)", name, c.Image, strings.TrimPrefix(old.ImageID, "sha256:"), strings.TrimPrefix(c.ImageID, "sha256:")))
		}
	}
	for name, old := range previous {
		changes = append(changes, fmt.Sprintf("%s: %s → removed", name, old.Image))
	}
	slices.Sort(changes)
	return changes
}

func (s *ProjectService) RedeployProject(ctx context.Context, req RedeployRequest) error {
	unlock, err := s.LockProject(ctx, "redeploy project", req.ProjectID)
	if err != nil {
		return err
	}
	defer unlock()

	proj, err := s.projectForDeployment(ctx, req.ProjectID, req.Options)
	if err != nil {
		return err
	}
	started := time.Now()
	record := projectRecord(*proj)
	before, deployErr := s.deploymentContainers(ctx, record, nil)
	if errors.Is(deployErr, common.ErrSelfRedeployBlocked) {
		return deployErr
	}
	var changes []string
	if deployErr == nil {
		defaultPullPolicy := s.settingsService.GetStringSetting(ctx, "defaultDeployPullPolicy")
		progressWriter, _ := ctx.Value(docker.ProgressWriterKey{}).(io.Writer)
		if pullErr := s.pullProjectImages(ctx, proj, cmp.Or(progressWriter, io.Discard), req.Actor, nil, func(model *composeTypes.Project) []string {
			return projects.RedeployPullImageRefs(model, kit.FromPtr(req.Options).PullPolicy, defaultPullPolicy)
		}); pullErr != nil {
			slog.WarnContext(ctx, "failed to pull project images", "error", pullErr)
			logWriter := docker.NewLogLineWriter(progressWriter)
			_, _ = io.WriteString(logWriter, "WARNING: failed to pull project images; deploying with local images:\n"+pullErr.Error()+"\n")
			_ = logWriter.Close()
		}
		deployErr = s.deployProject(ctx, proj.ID, req.Actor, req.Options)
		if after, afterErr := s.projectContainers(ctx, record); afterErr == nil {
			changes = changedServices(before, after)
		}
	}
	elapsed := time.Since(started).Round(time.Millisecond)
	var failure string
	if deployErr != nil {
		failure = deployErr.Error()
	}
	report := types.NotificationDispatchDeployment{ //exhaustruct:enforce
		Project:         proj.Name,
		Source:          kit.Ternary(req.Actor.ID == types.SystemUser.ID, "Webhook", "Manual"),
		Revision:        nil,
		ChangedServices: changes,
		Elapsed:         elapsed.String(),
		Failure:         failure,
	}
	if req.Sync != nil {
		req.Sync.Deployment = &report
	} else if ctx.Err() == nil {
		s.Deployments.Publish(report)
	}
	return deployErr
}

func (s *ProjectService) PullProjectImages(ctx context.Context, projectID string, progressWriter io.Writer, user types.Actor, credentials []types.ContainerRegistryCredential) error {
	proj, err := s.getMutableProject(ctx, projectID)
	if err != nil {
		return err
	}
	return s.pullProjectImages(ctx, proj, progressWriter, user, credentials, projects.PullableImageRefs)
}

func (s *ProjectService) pullProjectImages(
	ctx context.Context,
	proj *database.Project,
	progressWriter io.Writer,
	user types.Actor,
	credentials []types.ContainerRegistryCredential,
	selectImageRefs func(*composeTypes.Project) []string,
) error {
	compProj, lerr := s.loadComposeProjectForProject(ctx, proj, nil)
	if lerr != nil {
		return fmt.Errorf("failed to load compose project: %w", lerr)
	}

	imageRefs := selectImageRefs(compProj)
	if len(imageRefs) == 0 {
		return nil
	}

	defer s.eventService.Correlation.BeginComposeWindow(compProj.Name)()

	pull := s.deployment.ImageOperations(&user, credentials, nil).Pull
	var pullErrs []error
	for _, imageRef := range imageRefs {
		if pullErr := pull(ctx, imageRef, progressWriter); pullErr != nil {
			pullErrs = append(pullErrs, fmt.Errorf("pull %s: %w", imageRef, pullErr))
		}
	}
	s.reconcileSourcePreviews(ctx, proj, compProj)
	return errors.Join(pullErrs...)
}

// A rebuilt tag satisfies a project preview only once every running replica uses it.
func (s *ProjectService) reconcileSourcePreviews(ctx context.Context, proj *database.Project, model *composeTypes.Project) {
	previews := s.details.ServiceUpdateRecords(ctx, []string{proj.ID})
	loadContainers := sync.OnceValues(func() ([]mobyContainer.Summary, error) {
		return s.projectContainers(ctx, projectRecord(*proj))
	})
	for _, preview := range previews {
		if !preview.HasUpdate || preview.UpdateType != imageupdateInternal.UpdateTypeSource {
			continue
		}
		service, ok := model.Services[preview.ServiceName]
		if !ok || preview.PolicyKey != imageref.UpdatePolicyKey(service.Image, service.Labels) {
			continue
		}
		imageID, err := s.imageService.LocalImageID(ctx, service.Image)
		if err != nil || imageID == "" {
			continue
		}
		containers, listErr := loadContainers()
		if listErr != nil {
			slog.WarnContext(ctx, "failed to verify project source images", "projectId", proj.ID, "error", listErr)
			return
		}
		if slices.ContainsFunc(containers, func(c mobyContainer.Summary) bool {
			return c.State == mobyContainer.StateRunning && docker.ComposeServiceLabel(c.Labels) == preview.ServiceName && c.ImageID != imageID
		}) {
			continue
		}
		_, tag, repositories, valid := imageref.ParseUpdateLookup(service.Image)
		if !valid {
			continue
		}
		fresh, err := s.db.GetNewerSourceCheck(ctx, database.GetNewerSourceCheckParams{ //exhaustruct:enforce
			ImageID:      imageID,
			Tag:          tag,
			Repositories: slices.Collect(maps.Keys(repositories)),
			CheckedAfter: preview.CheckTime.UTC(),
		})
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			slog.WarnContext(ctx, "failed to load current source update", "imageRef", service.Image, "error", err)
			continue
		}
		if fresh.ID == "" || fresh.HasUpdate || kit.FromPtr(fresh.LastError) != "" {
			continue
		}
		if err = s.db.SetProjectSourceCheck(ctx, database.SetProjectSourceCheckParams{ //exhaustruct:enforce
			CurrentVersion: fresh.CurrentVersion,
			LatestVersion:  fresh.LatestVersion,
			CheckTime:      fresh.CheckTime.UTC(),
			UpdatedAt:      new(time.Now().UTC()),
			ID:             preview.ID,
			PolicyKey:      preview.PolicyKey,
			CheckedTime:    preview.CheckTime.UTC(),
		}); err != nil {
			slog.WarnContext(ctx, "failed to refresh project source preview", "projectId", proj.ID, "service", preview.ServiceName, "error", err)
		}
	}
}

func (s *ProjectService) RunProjectJob(ctx context.Context, projectID, jobName string, user types.Actor) error {
	dockerHost, err := s.dockerService.DockerHost()
	if err != nil {
		return err
	}
	unlock, err := s.LockProject(ctx, "run project job", projectID)
	if err != nil {
		return err
	}
	defer unlock()

	proj, err := s.getMutableProject(ctx, projectID)
	if err != nil {
		return err
	}
	compProj, err := s.loadComposeProjectForProject(ctx, proj, deployment.PrepareProjectBindDirectories(proj.Path))
	if err != nil {
		return fmt.Errorf("failed to load compose project: %w", err)
	}
	for name, svc := range compProj.Services {
		compProj.Services[name], _, _ = projects.PrepareDeployServiceConfig(projectID, compProj.Name, name, svc)
	}

	authConfigs, authErr := s.containerRegistryService.GetAllRegistryAuthConfigs(ctx)
	if authErr != nil {
		slog.WarnContext(ctx, "failed to load registry auth for compose pulls", "error", authErr)
	}

	defer s.eventService.Correlation.BeginComposeWindow(compProj.Name)()

	jobTimeout := timeouts.GetDuration(s.settingsService.GetSettingsConfig().JobRunTimeout.AsInt(), timeouts.DefaultJobRun)
	exitCode, runErr := projects.ComposeRunJob(ctx, types.ComposeRunJobOptions{
		AuthConfigs: authConfigs,
		Project:     compProj,
		DockerHost:  dockerHost,
		Job:         jobName,
		Timeout:     jobTimeout,
	})
	if errors.Is(runErr, composeapi.ErrJobsNotSupported) {
		return common.Classify(common.ErrValidation, runErr)
	}
	if errors.Is(runErr, context.DeadlineExceeded) {
		runErr = fmt.Errorf("job %q did not finish within the job run timeout of %s", jobName, jobTimeout)
	}
	if runErr == nil && exitCode != 0 {
		runErr = fmt.Errorf("job %q exited with code %d", jobName, exitCode)
	}
	metadata := database.JSON{
		"projectID":   projectID,
		"projectName": proj.Name,
		"job":         jobName,
		"exitCode":    exitCode,
	}
	if runErr != nil {
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Metadata:      metadata,
			Type:          eventInternal.EventTypeProjectJobRun,
			ResourceType:  "project",
			ResourceID:    projectID,
			ResourceName:  proj.Name,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
		}, runErr)
		return runErr
	}
	s.logProjectEvent(ctx, eventInternal.EventTypeProjectJobRun, projectID, proj.Name, user, metadata, "could not log project job run")
	return nil
}

func (s *ProjectService) BuildProjectServices(ctx context.Context, projectID string, options types.ProjectBuildOptions, progressWriter io.Writer, user *types.Actor) error {
	projectFromDb, err := s.getMutableProject(ctx, projectID)
	if err != nil {
		return err
	}

	projectModel, derr := s.loadComposeProjectForProject(ctx, projectFromDb, nil)
	if derr != nil {
		return fmt.Errorf("failed to load compose project in %s: %w", projectFromDb.Path, derr)
	}

	defer s.eventService.Correlation.BeginComposeWindow(projectModel.Name)()

	return s.composeCoordinator.BuildServices(ctx, projectID, projectModel, options, progressWriter, s.deployment.ImageOperations(user, nil, nil))
}

func (s *ProjectService) RestartProject(ctx context.Context, projectID string, services []string, user types.Actor) error {
	unlock, err := s.LockProject(ctx, "restart project", projectID)
	if err != nil {
		return err
	}
	defer unlock()

	if projectName, external := discoveredProjectName(projectID); external {
		return s.externalContainerAction(ctx, projectID, projectName, "restart", eventInternal.EventTypeProjectStart, services, user,
			func(ctx context.Context, c mobyContainer.Summary) error {
				_, restartErr := s.dockerService.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerRestartResult, error) {
					return dockerClient.ContainerRestart(ctx, c.ID, mobyClient.ContainerRestartOptions{})
				})
				return restartErr
			},
		)
	}

	dockerHost, err := s.dockerService.DockerHost()
	if err != nil {
		return err
	}

	proj, err := s.getMutableProject(ctx, projectID)
	if err != nil {
		return err
	}
	if _, resolveProjectComposeFileErr := s.ResolveProjectComposeFile(ctx, proj); resolveProjectComposeFileErr != nil {
		return resolveProjectComposeFileErr
	}

	compProj, lerr := s.loadComposeProjectForProject(ctx, proj, nil)
	if lerr != nil {
		return fmt.Errorf("failed to load compose project: %w", lerr)
	}

	if updateProjectStatusErr := s.updateProjectStatus(ctx, projectID, ProjectStatusRestarting); updateProjectStatusErr != nil {
		return fmt.Errorf("failed to update project status to restarting: %w", updateProjectStatusErr)
	}

	defer s.eventService.Correlation.BeginComposeWindow(compProj.Name)()

	if composeRestartErr := projects.ComposeRestart(ctx, types.ComposeTarget{
		Project:    compProj,
		DockerHost: dockerHost,
		Services:   services,
	}); composeRestartErr != nil {
		s.restoreRuntimeProjectStatus(ctx, projectID)
		return fmt.Errorf("failed to restart project: %w", composeRestartErr)
	}

	metadata := database.JSON{
		"action":      "restart",
		"projectID":   projectID,
		"projectName": proj.Name,
	}
	if len(services) > 0 {
		metadata["services"] = append([]string(nil), services...)
	}
	s.logProjectEvent(ctx, eventInternal.EventTypeProjectStart, projectID, proj.Name, user, metadata, "could not log project restart action")

	return s.updateProjectStatusAndCounts(context.WithoutCancel(ctx), projectID, kit.Some(ProjectStatusRunning))
}

func (s *ProjectService) updateProjectStatusAndCounts(ctx context.Context, projectID string, status kit.Option[string]) error {
	services, err := s.projectServices(ctx, projectID)
	if err != nil {
		slog.ErrorContext(ctx, "loading project services failed during status update", "projectId", projectID, "error", err)
		if value, ok := status.Get(); ok {
			return s.updateProjectStatus(ctx, projectID, value)
		}
		return nil
	}

	return s.persistProjectStatusAndCounts(ctx, projectID, services, status)
}

func (s *ProjectService) persistProjectStatusAndCounts(ctx context.Context, projectID string, services []types.ProjectRuntimeService, status kit.Option[string]) error {
	serviceCount, runningCount := listing.ServiceCounts(services)
	if updateStatusErr := s.db.SetProjectRuntime(ctx, database.SetProjectRuntimeParams{ //exhaustruct:enforce
		Status:       status.ToPointer(),
		ServiceCount: serviceCount,
		RunningCount: runningCount,
		UpdatedAt:    new(time.Now().UTC()),
		ID:           projectID,
	}); updateStatusErr != nil {
		return fmt.Errorf("failed to update project status and counts: %w", updateStatusErr)
	}
	return nil
}

func (s *ProjectService) updateRuntimeProjectStatus(ctx context.Context, projectID, fallback string) error {
	services, err := s.projectServices(ctx, projectID)
	if err != nil {
		slog.ErrorContext(ctx, "loading project services failed during status update", "projectId", projectID, "error", err)
		return s.updateProjectStatus(ctx, projectID, fallback)
	}
	status := listing.ProjectStatus(services)
	return s.persistProjectStatusAndCounts(ctx, projectID, services, kit.Some(status))
}

func (s *ProjectService) restoreRuntimeProjectStatus(ctx context.Context, projectID string) {
	if err := s.updateRuntimeProjectStatus(context.WithoutCancel(ctx), projectID, ProjectStatusStopped); err != nil {
		slog.WarnContext(ctx, "failed to restore project status after deploy failure", "projectId", projectID, "error", err)
	}
}

func (s *ProjectService) WatchStatuses(ctx context.Context) error {
	return s.statuses.Run(ctx)
}

func (s *ProjectService) reconcileProjectStatuses(ctx context.Context) error {
	projectsList, err := s.db.ListProjectIdentities(ctx)
	if err != nil {
		return fmt.Errorf("list projects for status reconcile: %w", err)
	}
	changed, err := s.listing.ReconcileStatuses(ctx, identityRecords(projectsList))
	if err != nil {
		return fmt.Errorf("derive live project statuses: %w", err)
	}
	for _, proj := range projectsList {
		status, ok := changed[proj.ID]
		if !ok {
			continue
		}
		if updateErr := s.db.ReconcileProjectStatus(ctx, database.ReconcileProjectStatusParams{ //exhaustruct:enforce
			Status:         status,
			ID:             proj.ID,
			PreviousStatus: proj.Status,
		}); updateErr != nil {
			return fmt.Errorf("persist status for project %s: %w", proj.ID, updateErr)
		}
	}
	return nil
}

func (s *ProjectService) updateProjectStatus(ctx context.Context, id, status string) error {
	if err := s.db.SetProjectStatus(ctx, database.SetProjectStatusParams{ //exhaustruct:enforce
		Status:    status,
		UpdatedAt: new(time.Now().UTC()),
		ID:        id,
	}); err != nil {
		return fmt.Errorf("failed to update project status: %w", err)
	}
	return nil
}

// projectContent takes the result of identifyProjectComposeFile; an identified path outweighs its error.
func projectContent(ctx context.Context, projectPath, composePath string, composeErr error) (composeContent, envContent, overrideContent string, err error) {
	if composeErr != nil && composePath == "" && !errors.Is(composeErr, common.ErrProjectComposeFileNotFound) {
		return "", "", "", composeErr
	}

	composeContent, envContent, err = projects.ReadProjectFiles(ctx, projectPath, composePath)
	if err != nil {
		return "", "", "", err
	}

	return composeContent, envContent, projects.ReadComposeOverrideContent(ctx, projectPath), nil
}

func (s *ProjectService) discoveredProjectDetails(ctx context.Context, projectName string, opts types.ProjectDetailsOptions) (types.Project, error) {
	containers, err := s.discoveredProjectContainers(ctx, projectName)
	if err != nil {
		return types.Project{}, err
	}
	catalog := IconCatalogForContext(ctx)
	currentContainerID, currentContainerErr := cgroup.CurrentContainerID()
	services := make([]types.ProjectRuntimeService, 0, len(containers))
	var (
		projectPath string
		earliest    int64
		latest      int64
		projectIcon projects.IconSet
	)
	for _, c := range containers {
		svc := listing.RuntimeServiceFromContainer(catalog, c, projects.ArcaneComposeMetadata{}, currentContainerID, currentContainerErr)
		if svc.Name == "" {
			svc.Name = cmp.Or(docker.ContainerNameFromNames(c.Names), c.ID)
		}
		services = append(services, svc)
		if projectPath == "" {
			if workingDir := strings.TrimSpace(c.Labels[composeapi.WorkingDirLabel]); workingDir != "" {
				projectPath = filepath.Clean(workingDir)
			}
		}
		if c.Created > 0 {
			if earliest == 0 || c.Created < earliest {
				earliest = c.Created
			}
			if c.Created > latest {
				latest = c.Created
			}
		}
		if projectIcon.IsEmpty() {
			projectIcon = projects.FindArcaneIconSet(c.Labels)
		}
	}
	slices.SortFunc(services, func(a, b types.ProjectRuntimeService) int {
		return cmp.Or(
			strings.Compare(a.Name, b.Name),
			strings.Compare(a.ContainerName, b.ContainerName),
			strings.Compare(a.ContainerID, b.ContainerID),
		)
	})
	icon := iconcatalog.Resolve(catalog, projectIcon)
	serviceCount, runningCount := listing.ServiceCounts(services)
	var updateInfo *types.ProjectUpdateInfo
	if opts.IncludeUpdateInfo {
		configured := s.details.ConfiguredRuntimeServices(ctx, services)[0]
		imageRefs := projects.ImageRefsFrom(configured, func(svc types.ProjectRuntimeService) string { return svc.Image })
		updateInfoByRef, updateInfoErr := s.imageService.GetUpdateInfoByImageRefs(ctx, imageRefs)
		if updateInfoErr != nil {
			slog.WarnContext(ctx, "failed to fetch external project update info", "projectName", projectName, "error", updateInfoErr)
		}
		scoped := s.details.ContainerUpdateInfo(ctx, configured)
		updateInfo = buildUpdateInfoSummary(imageRefs, projectdetails.MergeProjectContainerUpdateInfo(updateInfoByRef, configured, scoped), nil)
	}
	return types.Project{
		ID:               types.DiscoveredProjectIDPrefix + projectName,
		Name:             projectName,
		ComposeName:      projectName,
		Path:             projectPath,
		Status:           listing.ProjectStatus(services),
		ServiceCount:     serviceCount,
		RunningCount:     runningCount,
		RuntimeServices:  kit.Ternary(opts.IncludeRuntimeServices, services, nil),
		UpdateInfo:       updateInfo,
		IconLightURL:     icon.IconLightURL,
		IconDarkURL:      icon.IconDarkURL,
		CreatedAt:        kit.Ternary(earliest > 0, time.Unix(earliest, 0).UTC().Format(time.RFC3339), ""),
		UpdatedAt:        kit.Ternary(latest > 0, time.Unix(latest, 0).UTC().Format(time.RFC3339), ""),
		Tags:             []types.ProjectTag{},
		IsDiscovered:     true,
		RedeployDisabled: slices.ContainsFunc(services, func(svc types.ProjectRuntimeService) bool { return svc.RedeployDisabled }),
	}, nil
}

func (s *ProjectService) GetProjectDetails(ctx context.Context, projectID string, opts types.ProjectDetailsOptions) (types.Project, error) {
	if projectName, external := discoveredProjectName(projectID); external {
		return s.discoveredProjectDetails(ctx, projectName, opts)
	}
	proj, err := s.GetProjectFromDatabaseByID(ctx, projectID)
	if err != nil {
		return types.Project{}, err
	}
	env := s.newProjectMetadataEnv(ctx, []database.Project{*proj})
	ctx = env.withGitCommit(ctx, proj)
	projectsDir := env.projectsDirectory
	projectRoot := listing.ProjectRoot(env.projectsRoots(), proj.Path).OrEmpty().ContainerPath
	projectTags, err := s.GetProjectTags(ctx, projectID)
	if err != nil {
		return types.Project{}, err
	}

	// COMPOSE_FILE selects the deployed file set (no auto-overrides); a broken selection is logged only.
	composeSelection, selErr := projects.ComposeFileEnvSelection(ctx, projectsDir, proj.Path)
	if selErr != nil {
		slog.Log(ctx, kit.Ternary(errors.Is(selErr, common.ErrProjectEnvUnreadable), slog.LevelDebug, slog.LevelWarn),
			"failed to resolve COMPOSE_FILE selection for project details", "projectId", proj.ID, "path", proj.Path, "error", selErr)
	}
	// With an unreadable env only the compose file's identity is known; interpolation-backed enrichment is skipped.
	composeFile, composeErr := s.identifyProjectComposeFile(ctx, proj, env)
	if composeErr != nil && composeFile == "" && !errors.Is(composeErr, common.ErrProjectComposeFileNotFound) {
		slog.WarnContext(ctx, "failed to identify project compose file", "projectId", proj.ID, "error", composeErr)
	}
	composeContent, _, overrideContent, err := kit.Ternary(opts.IncludeComposeContent, projectContent, func(context.Context, string, string, error) (string, string, string, error) {
		return "", "", "", nil
	})(ctx, proj.Path, composeFile, composeErr)
	if err != nil {
		return types.Project{}, fmt.Errorf("failed to read project compose content: %w", err)
	}
	var hash, overrideFileName string
	if opts.IncludeComposeContent {
		files := snapshotFiles{
			file:         composeFile,
			overridePath: projectdetails.SelectedOverridePath(ctx, proj.Path, composeSelection),
			multiFile:    len(composeSelection) > 1,
		}
		snapshot := files.snapshot(composeContent, overrideContent)
		overrideFileName, overrideContent = kit.FromPtr(snapshot.OverrideFileName), kit.FromPtr(snapshot.OverrideContent)
		if composeFile != "" {
			hash = composeHash(snapshot)
		}
	}
	envContent, envFileExists, err := kit.Ternary(opts.IncludeEnvState, projectEnvDetails, func(context.Context, string) (string, bool, error) {
		return "", false, nil
	})(ctx, proj.Path)
	if err != nil {
		return types.Project{}, err
	}

	composeProj := func() *composeTypes.Project {
		if composeErr != nil || (!opts.IncludeServiceConfigs && !opts.IncludeUpdateInfo) {
			return nil
		}
		loaded, loadErr := s.getCachedComposeProject(ctx, proj, env)
		if loadErr != nil {
			slog.WarnContext(ctx, "failed to load compose service configs", "path", composeFile, "error", loadErr)
			return nil
		}
		return loaded
	}()
	composeServices := slices.Collect(maps.Values(kit.FromPtr(composeProj).Services))

	var syncRecord database.GetProjectGitSourceRow
	if syncID := strings.TrimSpace(kit.FromPtr(proj.GitOpsManagedBy)); syncID != "" {
		syncRecord, _ = s.db.GetProjectGitSource(ctx, syncID)
	}

	// Runtime status/counts refresh even without the full runtime service array; DB values are only a fallback.
	var services []types.ProjectRuntimeService
	var serr error
	if !opts.SkipRuntime {
		services, serr = s.projectRuntimeServices(ctx, proj, env)
	}
	_, runningCount := listing.ServiceCounts(services)
	runtimeServices := kit.Ternary(serr == nil && services != nil && (opts.IncludeRuntimeServices || opts.IncludeUpdateInfo), services, nil)
	meta := s.ProjectMetadata(ctx, *proj, env)
	icon := iconcatalog.Resolve(IconCatalogForContext(ctx), meta.ProjectIcon)
	return types.Project{
		Tags:            projectTags,
		StatusReason:    proj.StatusReason,
		LastSyncCommit:  syncRecord.LastSyncCommit,
		GitOpsManagedBy: proj.GitOpsManagedBy,
		UpdateInfo: func() *types.ProjectUpdateInfo {
			if !opts.IncludeUpdateInfo {
				return nil
			}
			configured := s.details.ConfiguredRuntimeServices(ctx, runtimeServices)[0]
			imageRefs := projects.ImageRefsFrom(composeServices, func(svc composeTypes.ServiceConfig) string { return svc.Image })
			if len(imageRefs) == 0 {
				imageRefs = projects.ImageRefsFrom(configured, func(svc types.ProjectRuntimeService) string { return svc.Image })
			}
			updateInfoByRef, updateInfoErr := s.imageService.GetUpdateInfoByImageRefs(ctx, imageRefs)
			if updateInfoErr != nil {
				slog.WarnContext(ctx, "failed to fetch project update info", "projectId", proj.ID, "projectName", proj.Name, "error", updateInfoErr)
			}
			scoped := s.details.ContainerUpdateInfo(ctx, configured)
			if len(composeServices) > 0 {
				return BuildConfiguredUpdateInfo(
					proj.ID,
					composeServices,
					updateInfoByRef,
					s.details.ServiceUpdateRecords(ctx, []string{proj.ID}),
					projectdetails.ConfiguredRuntimeServiceUpdateInfo(composeServices, configured, scoped),
				)
			}
			return buildUpdateInfoSummary(imageRefs, projectdetails.MergeProjectContainerUpdateInfo(updateInfoByRef, configured, scoped), nil)
		}(),
		ArchivedAt:            proj.ArchivedAt,
		Status:                kit.Ternary(serr == nil && services != nil, listing.ProjectStatus(services), proj.Status),
		DirName:               kit.FromPtr(proj.DirName),
		ComposeContent:        composeContent,
		ComposeFileName:       kit.Ternary(composeFile != "", filepath.Base(composeFile), ""),
		ComposeHash:           hash,
		ComposeHistoryLimit:   s.settingsService.GetIntSetting(ctx, "composeHistoryLimit"),
		ComposeFiles:          projectdetails.ComposeSelectionRelativePaths(proj.Path, kit.Ternary(selErr == nil, composeSelection, nil)),
		EnvContent:            envContent,
		OverrideContent:       overrideContent,
		OverrideFileName:      overrideFileName,
		EnvFileExists:         envFileExists,
		Name:                  proj.Name,
		GitRepositoryURL:      kit.FromPtr(syncRecord.URL),
		GitRepositoryProvider: kit.FromPtr(syncRecord.Provider),
		GitOpsSyncMode:        syncRecord.Mode,
		IconLightURL:          icon.IconLightURL,
		RelativePath:          listing.RelativePath(projectRoot, proj.Path),
		ProjectsRoot:          projectRoot,
		ID:                    proj.ID,
		IconDarkURL:           icon.IconDarkURL,
		Path:                  proj.Path,
		UpdatedAt:             proj.UpdatedAt.Format(time.RFC3339),
		CreatedAt:             proj.CreatedAt.Format(time.RFC3339),
		RuntimeServices:       kit.Ternary(opts.IncludeRuntimeServices, runtimeServices, nil),
		Services:              kit.Ternary(opts.IncludeServiceConfigs, composeServices, nil),
		Jobs:                  kit.Ternary(opts.IncludeServiceConfigs, projects.ProjectJobs(composeProj), nil),
		ComposeName:           kit.FromPtr(composeProj).Name,
		Volumes:               kit.Ternary(opts.IncludeServiceConfigs, kit.FromPtr(composeProj).Volumes, nil),
		Networks:              kit.Ternary(opts.IncludeServiceConfigs, kit.FromPtr(composeProj).Networks, nil),
		URLs:                  meta.ProjectURLS,
		IncludeFiles: func() []types.ProjectIncludeFile {
			if composeErr != nil || !opts.IncludeIncludeFiles {
				return nil
			}
			return projectdetails.IncludeFiles(ctx, projectdetails.IncludeFilesOptions{
				ComposeFile:       composeFile,
				ProjectsDirectory: env.projectsDirectory,
				AutoInjectEnv:     env.autoInjectEnv,
			})
		}(),
		RunningCount: kit.Ternary(serr == nil && services != nil, runningCount, proj.RunningCount),
		ServiceCount: kit.Ternary(serr == nil && services != nil, len(services), proj.ServiceCount),
		IsArchived:   proj.IsArchived,
		HasBuildDirective: len(imageref.ParseImageRefsJSON(kit.FromPtr(proj.BuildImageRefsJSON))) > 0 ||
			slices.ContainsFunc(composeServices, func(svc composeTypes.ServiceConfig) bool { return svc.Build != nil }),
		RedeployDisabled:   slices.ContainsFunc(runtimeServices, func(svc types.ProjectRuntimeService) bool { return svc.RedeployDisabled }),
		ConfigurationError: projects.CheckProjectEnvAccess(ctx, projectsDir, proj.Path),
	}, nil
}

func (s *ProjectService) enrichProjectsWithUpdateInfo(
	ctx context.Context,
	projectsList []database.Project,
	details []types.Project,
	includeHidden bool,
	env *projectMetadataEnv,
) []types.Project {
	if len(projectsList) == 0 || len(details) == 0 {
		return details
	}
	if env == nil {
		env = s.newProjectMetadataEnv(ctx, projectsList)
	}

	runtimeByIndex, hiddenServicesByProjectID, hiddenRefsByProjectID := func() ([][]types.ProjectRuntimeService, map[string]map[string]bool, map[string]map[string]bool) {
		if includeHidden {
			runtime := make([][]types.ProjectRuntimeService, len(details))
			for i, d := range details {
				runtime[i] = d.RuntimeServices
			}
			return runtime, nil, nil
		}
		return projectdetails.ExcludeHiddenRuntimeServices(details)
	}()

	// A cancelled request leaves the remaining projects without configured services.
	refsByIndex := make([][]string, len(projectsList))
	servicesByIndex := make([][]composeTypes.ServiceConfig, len(projectsList))
	var g errgroup.Group
	g.SetLimit(maxConcurrentComposeReads)
	for i, proj := range projectsList {
		g.Go(func() error {
			if ctx.Err() != nil {
				return nil
			}
			composeProject, err := s.getCachedComposeProject(ctx, &proj, env)
			if err != nil {
				slog.WarnContext(ctx, "failed to resolve project services for update summary", "projectId", proj.ID, "projectName", proj.Name, "error", err)
				refsByIndex[i] = slices.DeleteFunc(imageref.ParseImageRefsJSON(proj.ImageRefsJSON), func(ref string) bool { return hiddenRefsByProjectID[proj.ID][ref] })
				return nil
			}
			services := make([]composeTypes.ServiceConfig, 0, len(composeProject.Services))
			for _, service := range composeProject.Services {
				hidden, _ := kit.ParseBool(service.Labels[selfcontainer.HiddenResourceLabel])
				if includeHidden || (!hidden && !hiddenServicesByProjectID[proj.ID][service.Name]) {
					services = append(services, service)
				}
			}
			refsByIndex[i], servicesByIndex[i] = projects.ImageRefsFrom(services, func(svc composeTypes.ServiceConfig) string { return svc.Image }), services
			return nil
		})
	}
	_ = g.Wait()

	projectIDs := make([]string, len(projectsList))
	imageRefsByProjectID := make(map[string][]string, len(projectsList))
	servicesByProjectID := make(map[string][]composeTypes.ServiceConfig, len(projectsList))
	for i, proj := range projectsList {
		projectIDs[i] = proj.ID
		imageRefsByProjectID[proj.ID], servicesByProjectID[proj.ID] = refsByIndex[i], servicesByIndex[i]
	}

	updateInfoByRef, err := s.imageService.GetUpdateInfoByImageRefs(ctx, slices.Concat(refsByIndex...))
	if err != nil {
		slog.WarnContext(ctx, "failed to fetch project list update info", "error", err)
	}

	recordsByProjectID := make(map[string][]database.ImageUpdate)
	for _, record := range s.details.ServiceUpdateRecords(ctx, projectIDs) {
		recordsByProjectID[record.ProjectID] = append(recordsByProjectID[record.ProjectID], record)
	}
	configuredByIndex := s.details.ConfiguredRuntimeServices(ctx, runtimeByIndex...)
	scoped := s.details.ContainerUpdateInfo(ctx, slices.Concat(configuredByIndex...))
	out := make([]types.Project, 0, len(details))
	for i, d := range details {
		out = append(out, types.Project{ //exhaustruct:enforce
			EnvironmentTag:  d.EnvironmentTag,
			Tags:            d.Tags,
			StatusReason:    d.StatusReason,
			ActivityID:      d.ActivityID,
			LastSyncCommit:  d.LastSyncCommit,
			GitOpsManagedBy: d.GitOpsManagedBy,
			UpdateInfo: func() *types.ProjectUpdateInfo {
				if services := servicesByProjectID[d.ID]; services != nil {
					return BuildConfiguredUpdateInfo(
						d.ID,
						services,
						updateInfoByRef,
						recordsByProjectID[d.ID],
						projectdetails.ConfiguredRuntimeServiceUpdateInfo(services, configuredByIndex[i], scoped),
					)
				}
				refs := imageRefsByProjectID[d.ID]
				if len(refs) == 0 {
					refs = projects.ImageRefsFrom(configuredByIndex[i], func(svc types.ProjectRuntimeService) string { return svc.Image })
				}
				return buildUpdateInfoSummary(refs, projectdetails.MergeProjectContainerUpdateInfo(updateInfoByRef, configuredByIndex[i], scoped), nil)
			}(),
			ArchivedAt:            d.ArchivedAt,
			Status:                d.Status,
			DirName:               d.DirName,
			ComposeContent:        d.ComposeContent,
			ComposeFileName:       d.ComposeFileName,
			ComposeHash:           d.ComposeHash,
			ComposeHistoryLimit:   d.ComposeHistoryLimit,
			ComposeFiles:          d.ComposeFiles,
			EnvContent:            d.EnvContent,
			OverrideContent:       d.OverrideContent,
			OverrideFileName:      d.OverrideFileName,
			EnvFileExists:         d.EnvFileExists,
			Name:                  d.Name,
			GitRepositoryURL:      d.GitRepositoryURL,
			GitRepositoryProvider: d.GitRepositoryProvider,
			GitOpsSyncMode:        env.gitOpsSyncs[strings.TrimSpace(kit.FromPtr(d.GitOpsManagedBy))].Mode,
			IconLightURL:          d.IconLightURL,
			RelativePath:          d.RelativePath,
			ProjectsRoot:          d.ProjectsRoot,
			ID:                    d.ID,
			IconDarkURL:           d.IconDarkURL,
			Path:                  d.Path,
			UpdatedAt:             d.UpdatedAt,
			CreatedAt:             d.CreatedAt,
			RuntimeServices:       runtimeByIndex[i],
			Services:              d.Services,
			Jobs:                  d.Jobs,
			ComposeName:           d.ComposeName,
			Volumes:               d.Volumes,
			Networks:              d.Networks,
			URLs:                  d.URLs,
			IncludeFiles:          d.IncludeFiles,
			RunningCount:          d.RunningCount,
			ServiceCount:          d.ServiceCount,
			IsDiscovered:          d.IsDiscovered,
			IsArchived:            d.IsArchived,
			HasBuildDirective:     d.HasBuildDirective,
			RedeployDisabled:      d.RedeployDisabled,
			ConfigurationError:    d.ConfigurationError,
		})
	}
	return out
}

func BuildConfiguredUpdateInfo(
	projectID string,
	services []composeTypes.ServiceConfig,
	byRef map[string]*types.ImageUpdateInfo,
	records []database.ImageUpdate,
	runtimeUpdates ...map[string]*types.ImageUpdateInfo,
) *types.ProjectUpdateInfo {
	checks := make(map[string]*database.ImageUpdate)
	for i := range records {
		if records[i].ProjectID == projectID {
			checks[records[i].ServiceName] = &records[i]
		}
	}
	serviceUpdates := make(map[string]types.ProjectServiceUpdateInfo, len(services))
	selected := make(map[string]*types.ImageUpdateInfo)
	runtime := make([]types.ProjectRuntimeService, 0, len(services))
	unknownRefs := make(map[string]bool)
	for _, service := range services {
		imageRef := strings.TrimSpace(service.Image)
		if imageRef == "" {
			continue
		}
		record := checks[service.Name]
		policy, policyErr := tagpolicy.Resolve(imageRef, updater.DefaultLabelPolicy().TagPolicy(service.Labels))
		info := func() *types.ImageUpdateInfo {
			switch {
			case record != nil && record.PolicyKey == imageref.UpdatePolicyKey(imageRef, service.Labels):
				return record.UpdateInfo()
			case policyErr == nil && policy.Strategy == "digest" && !imageref.IsUpdateCheckDisabled(service.Labels):
				return byRef[imageRef]
			default:
				return nil
			}
		}()

		if len(runtimeUpdates) > 0 && runtimeUpdates[0][service.Name] != nil {
			// A newer clean runtime check clears a stale preview (#4306); digest checks must match the configured reference.
			runtime := runtimeUpdates[0][service.Name]
			stored := byRef[imageRef]
			attributed := policyErr == nil && (policy.Strategy != "digest" || (stored != nil && !stored.HasUpdate && stored.Error == "" &&
				stored.CheckTime.Equal(runtime.CheckTime) && stored.CurrentDigest == runtime.CurrentDigest && stored.LatestDigest == runtime.LatestDigest))
			info = projectdetails.MergeProjectContainerUpdateInfo(
				nil,
				[]types.ProjectRuntimeService{
					{
						ContainerID: "preview",
						Image:       imageRef,
					},
					{
						ContainerID: "runtime",
						Image:       imageRef,
					},
				},
				map[string]*types.ImageUpdateInfo{
					"preview": kit.Ternary(attributed && info != nil && info.HasUpdate && !runtime.HasUpdate && runtime.Error == "" && !runtime.CheckTime.Before(info.CheckTime), nil, info),
					"runtime": runtime,
				},
			)[imageRef]
		}
		serviceUpdates[service.Name] = types.ProjectServiceUpdateInfo{ImageRef: imageRef, UpdateInfo: info}
		selected[service.Name] = info
		runtime = append(runtime, types.ProjectRuntimeService{ContainerID: service.Name, Image: imageRef})
		if info == nil {
			unknownRefs[imageRef] = true
		}
	}
	merged := projectdetails.MergeProjectContainerUpdateInfo(nil, runtime, selected)
	for imageRef := range unknownRefs {
		if info := merged[imageRef]; info == nil || !info.HasUpdate {
			delete(merged, imageRef)
		}
	}
	return buildUpdateInfoSummary(projects.ImageRefsFrom(services, func(svc composeTypes.ServiceConfig) string { return svc.Image }), merged, serviceUpdates)
}

func buildUpdateInfoSummary(
	imageRefs []string,
	updateInfoByRef map[string]*types.ImageUpdateInfo,
	serviceUpdates map[string]types.ProjectServiceUpdateInfo,
) *types.ProjectUpdateInfo {
	checkedByRef := make(map[string]types.ImageUpdateInfo)
	var updatedRefs, notPulledRefs []string
	var errorMessages []string
	var latestCheckTime *time.Time
	for _, imageRef := range imageRefs {
		info := updateInfoByRef[imageRef]
		if info == nil {
			continue
		}
		checkedByRef[imageRef] = *info
		if info.HasUpdate {
			updatedRefs = append(updatedRefs, imageRef)
		}
		if info.UpdateType == imageupdateInternal.UpdateTypeNotPulled {
			notPulledRefs = append(notPulledRefs, imageRef)
		}
		if strings.TrimSpace(info.Error) != "" {
			errorMessages = append(errorMessages, strings.TrimSpace(info.Error))
		}
		if !info.CheckTime.IsZero() && (latestCheckTime == nil || info.CheckTime.After(*latestCheckTime)) {
			latestCheckTime = new(info.CheckTime)
		}
	}

	return &types.ProjectUpdateInfo{
		ServiceUpdates: serviceUpdates,
		Status: func() string {
			switch {
			case len(imageRefs) == 0:
				return "unknown"
			case len(updatedRefs) > 0:
				return "has_update"
			case len(errorMessages) > 0:
				return "error"
			case len(notPulledRefs) > 0:
				return "not_pulled"
			case len(checkedByRef) == len(imageRefs):
				return "up_to_date"
			default:
				return "unknown"
			}
		}(),
		HasUpdate:         len(updatedRefs) > 0,
		ImageCount:        len(imageRefs),
		CheckedImageCount: len(checkedByRef),
		ImagesWithUpdates: len(updatedRefs),
		ImagesNotPulled:   len(notPulledRefs),
		ErrorCount:        len(errorMessages),
		ErrorMessage: func() *string {
			if len(errorMessages) == 0 {
				return nil
			}
			return new(errorMessages[0])
		}(),
		ImageRefs:          append([]string(nil), imageRefs...),
		UpdatedImageRefs:   updatedRefs,
		NotPulledImageRefs: notPulledRefs,
		UpdateInfoByRef:    kit.Ternary(len(checkedByRef) > 0, checkedByRef, nil),
		LastCheckedAt:      latestCheckTime,
	}
}

func (s *ProjectService) CountServicesFromCompose(ctx context.Context, p database.Project) (int, error) {
	proj, err := s.loadComposeProjectForProject(ctx, &p, nil)
	if err != nil {
		return 0, err
	}

	return len(proj.Services), nil
}

func (s *ProjectService) ListAllProjects(ctx context.Context) ([]database.Project, error) {
	items, err := s.db.ListAllProjects(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	return items, nil
}

func (s *ProjectService) ListProjects(ctx context.Context, params pagination.QueryParams) ([]types.Project, pagination.Response, error) {
	updatesFilter := strings.TrimSpace(params.Filters["updates"])
	allowedIDs := middleware.AllowedProjectIDs(ctx, types.LocalDockerEnvironmentID, authz.PermProjectsList)
	if allowedIDs != nil && len(allowedIDs) == 0 {
		return []types.Project{}, pagination.BuildResponse(0, 0, params), nil
	}
	var archived *bool
	onlyArchived := false
	if archivedFilter := strings.TrimSpace(params.Filters["archived"]); !strings.EqualFold(archivedFilter, "all") {
		onlyArchived, _ = kit.ParseBool(archivedFilter)
		archived = &onlyArchived
	}
	var search, tagSearch *string
	if term := strings.TrimSpace(params.Search); term != "" {
		search, tagSearch = new("%"+term+"%"), new("%"+strings.ToLower(term)+"%")
	}

	includeDiscovered := allowedIDs == nil && !onlyArchived && strings.TrimSpace(params.Filters["tags"]) == ""
	snapshot := s.listing.Snapshot(ctx)
	var discovered []types.Project
	if includeDiscovered && snapshot.Err == nil {
		if identities, knownErr := s.db.ListProjectIdentities(ctx); knownErr != nil {
			slog.WarnContext(ctx, "failed to load known project names for external compose discovery", "error", knownErr)
		} else {
			known := listing.KnownTrackedComposeProjects(identityRecords(identities), snapshot.ContainerIndex)
			discovered = listing.DiscoveredRows(snapshot, known, IconCatalogForContext(ctx))
		}
	}

	// Update, label, and external project rows page in memory over the container snapshot; otherwise the database pages.
	paginateInDB := updatesFilter == "" && strings.TrimSpace(params.Filters["label"]) == "" && len(discovered) == 0
	if !paginateInDB && params.Limit != -1 {
		params.Limit = kit.Ternary(params.Limit <= 0, 20, min(params.Limit, 100))
	}
	filter := database.CountProjectsParams{ //exhaustruct:enforce
		Ids:       allowedIDs,
		Archived:  archived,
		Tags:      listing.TagFilter(params.Filters["tags"]),
		Names:     pagination.FilterValues(strings.TrimSpace(params.Filters["name"])),
		Statuses:  nil,
		Search:    search,
		TagSearch: tagSearch,
	}
	offset, limit := 0, -1
	sortName := ""
	totalItems := kit.FromPtr(params.KnownTotal)
	if paginateInDB {
		filter.Statuses = pagination.FilterValues(strings.ToLower(strings.TrimSpace(params.Filters["status"])))
		offset, limit = params.OffsetLimit()
		if params.Sort != "" {
			sortName = strings.ToLower(params.Sort[:1]) + params.Sort[1:]
		}
		if params.NeedsCount() {
			var countErr error
			if totalItems, countErr = s.db.CountProjects(ctx, filter); countErr != nil {
				return nil, pagination.Response{}, fmt.Errorf("failed to paginate projects: %w", countErr)
			}
		}
	}
	projectsArray, err := s.db.ListProjects(ctx, database.ListProjectsParams{ //exhaustruct:enforce
		Ids:       filter.Ids,
		Archived:  filter.Archived,
		Tags:      filter.Tags,
		Names:     filter.Names,
		Statuses:  filter.Statuses,
		Search:    filter.Search,
		TagSearch: filter.TagSearch,
		SortDesc:  kit.Ternary(params.Order == pagination.SortDesc, sortName, ""),
		SortAsc:   kit.Ternary(params.Order == pagination.SortDesc, "", sortName),
		PageSize:  kit.Ternary(limit < 0, math.MaxInt64, int64(limit)),
		PageStart: int64(offset),
	})
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("failed to list projects: %w", err)
	}
	var paginationResp pagination.Response
	if paginateInDB {
		projectsArray, paginationResp = pagination.Page(params.Params, projectsArray, totalItems)
	}

	byID := make(map[string]database.Project, len(projectsArray))
	for _, proj := range projectsArray {
		byID[proj.ID] = proj
	}
	tagRows, err := s.db.ListProjectTags(ctx, slices.Collect(maps.Keys(byID)))
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("load project tags: %w", err)
	}
	env := s.newProjectMetadataEnv(ctx, nil)
	// Live-inferred service counts are persisted over stored zeros, since SQL sorts and paginates on service_count.
	items, inferredCounts := listing.Rows(env.projectsRoots(), IconCatalogForContext(ctx), projectRecords(projectsArray), snapshot, tags.Group(tagRows))
	if len(inferredCounts) > 0 {
		if updateErr := s.db.SetInferredServiceCounts(ctx, database.SetInferredServiceCountsParams{ //exhaustruct:enforce
			UpdatedAt: new(time.Now().UTC()),
			Counts:    database.JSONFromMap(inferredCounts),
		}); updateErr != nil {
			slog.WarnContext(ctx, "failed to persist inferred project service counts", "count", len(inferredCounts), "error", updateErr)
		}
	}
	if updatesFilter != "" {
		s.preloadGitOpsSyncs(ctx, env, projectsArray)
		items = s.enrichProjectsWithUpdateInfo(ctx, projectsArray, items, true, env)
		if len(discovered) > 0 {
			items = append(items, s.listing.EnrichDiscoveredRows(ctx, discovered)...)
		}
	} else if len(discovered) > 0 {
		items = append(items, discovered...)
	}

	result, pageIndexes := func() (pagination.FilterResult[types.Project], []int) {
		if paginateInDB {
			indexes := make([]int, len(items))
			for i := range items {
				indexes[i] = i
			}
			return pagination.FilterResult[types.Project]{Items: items}, indexes
		}
		return listing.Page(items, params, func(id string) bool {
			_, tracked := byID[id]
			return tracked
		})
	}()
	pageProjects := make([]database.Project, 0, len(pageIndexes))
	pageDetails := make([]types.Project, 0, len(pageIndexes))
	for _, i := range pageIndexes {
		pageProjects = append(pageProjects, byID[result.Items[i].ID])
		pageDetails = append(pageDetails, result.Items[i])
	}
	if updatesFilter == "" {
		s.preloadGitOpsSyncs(ctx, env, pageProjects)
		pageDetails = s.enrichProjectsWithUpdateInfo(ctx, pageProjects, pageDetails, true, env)
		if len(discovered) > 0 {
			var (
				discoveredIndexes []int
				discoveredItems   []types.Project
			)
			for i, item := range result.Items {
				if item.IsDiscovered {
					discoveredIndexes = append(discoveredIndexes, i)
					discoveredItems = append(discoveredItems, item)
				}
			}
			for k, enriched := range s.listing.EnrichDiscoveredRows(ctx, discoveredItems) {
				result.Items[discoveredIndexes[k]] = enriched
			}
		}
	}
	metas := make([]projects.ArcaneComposeMetadata, len(pageProjects))
	var metaGroup errgroup.Group
	metaGroup.SetLimit(maxConcurrentComposeReads)
	for i := range pageProjects {
		metaGroup.Go(func() (workerErr error) {
			defer concurrency.RecoverToError(&workerErr, "project metadata worker", "projectID", pageProjects[i].ID)
			metas[i] = s.ProjectMetadata(ctx, pageProjects[i], env)
			return nil
		})
	}
	if metaErr := metaGroup.Wait(); metaErr != nil {
		slog.WarnContext(ctx, "project metadata resolution failed", "error", metaErr)
	}
	for k, d := range listing.ApplyPresentation(ctx, env.projectsDirectory, IconCatalogForContext(ctx), projectRecords(pageProjects), pageDetails, metas) {
		result.Items[pageIndexes[k]] = d
	}
	return result.Items, kit.Ternary(paginateInDB, paginationResp, pagination.BuildResponse(result.TotalCount, result.TotalAvailable, params)), nil
}

func (s *ProjectService) CountProjectsWithPendingUpdates(ctx context.Context, allContainers []mobyContainer.Summary, allProjects []database.Project) int {
	activeProjects := make([]database.Project, 0, len(allProjects))
	for _, proj := range allProjects {
		if !proj.IsArchived {
			activeProjects = append(activeProjects, proj)
		}
	}

	// Runtime container IDs keep tag-policy updates scoped to their project.
	details := make([]types.Project, 0, len(activeProjects))
	containerIndex := listing.IndexComposeContainers(allContainers)
	for _, proj := range activeProjects {
		var runtimeServices []types.ProjectRuntimeService
		for _, c := range containerIndex.ProjectContainers(projectRecord(proj)) {
			runtimeServices = append(runtimeServices, types.ProjectRuntimeService{
				Name:            docker.ComposeServiceLabel(c.Labels),
				ContainerID:     c.ID,
				Image:           c.Image,
				ImageID:         c.ImageID,
				ContainerLabels: c.Labels,
			})
		}
		details = append(details, types.Project{ID: proj.ID, RuntimeServices: runtimeServices})
	}
	count := 0
	for _, d := range s.enrichProjectsWithUpdateInfo(ctx, activeProjects, details, false, nil) {
		if kit.FromPtr(d.UpdateInfo).HasUpdate {
			count++
		}
	}

	visibleContainers := make([]mobyContainer.Summary, 0, len(allContainers))
	for _, c := range allContainers {
		hidden, _ := kit.ParseBool(c.Labels[selfcontainer.HiddenResourceLabel])
		if !hidden {
			visibleContainers = append(visibleContainers, c)
		}
	}
	// Untracked compose projects count too, so the dashboard badge matches the projects table.
	known := listing.KnownComposeProjectNames(projectRecords(allProjects))
	return count + s.listing.CountDiscoveredUpdates(ctx, visibleContainers, known, IconCatalogForContext(ctx))
}

// ProjectIDsByComposeName omits names without a tracked project.
func (s *ProjectService) ProjectIDsByComposeName(ctx context.Context, names []string) map[string]*string {
	matched := s.resolveProjectsByComposeNames(ctx, names)
	ids := make(map[string]*string, len(matched))
	for name, proj := range matched {
		ids[name] = new(proj.ID)
	}
	return ids
}

// ComposeMetadataByName resolves compose project names the way GetProjectByComposeName does, loading only matched rows.
// Names without a tracked project are omitted.
func (s *ProjectService) ComposeMetadataByName(ctx context.Context, names []string) map[string]projects.ArcaneComposeMetadata {
	result := make(map[string]projects.ArcaneComposeMetadata, len(names))
	if len(names) == 0 {
		return result
	}
	matched := s.resolveProjectsByComposeNames(ctx, names)
	if len(matched) == 0 {
		return result
	}
	matchedProjects := make([]database.Project, 0, len(matched))
	seenIDs := make(map[string]struct{}, len(matched))
	for _, proj := range matched {
		if _, seen := seenIDs[proj.ID]; !seen {
			seenIDs[proj.ID] = struct{}{}
			matchedProjects = append(matchedProjects, proj)
		}
	}
	env := s.newProjectMetadataEnv(ctx, matchedProjects)
	for name, proj := range matched {
		result[name] = s.ProjectMetadata(ctx, proj, env)
	}
	return result
}

func (s *ProjectService) resolveProjectsByComposeNames(ctx context.Context, names []string) map[string]database.Project {
	matched := make(map[string]database.Project, len(names))
	uniqueNames, candidates := composeNameLookupInputs(names)
	if len(uniqueNames) == 0 {
		return matched
	}

	direct, err := s.db.ListProjectFolders(ctx, database.ListProjectFoldersParams{Names: candidates})
	if err != nil {
		slog.WarnContext(ctx, "failed to load projects for compose metadata", "error", err)
		return matched
	}

	byName := make(map[string]database.Project, len(direct))
	byID := make(map[string]database.Project, len(direct))
	seenNormalized := make(map[string]struct{}, len(direct))
	for _, folder := range direct {
		proj := database.Project{ID: folder.ID, Name: folder.Name, Path: folder.Path, GitOpsManagedBy: folder.GitOpsManagedBy}
		byID[proj.ID] = proj
		if _, ok := byName[proj.Name]; !ok {
			byName[proj.Name] = proj
		}
		if normalized := projects.NormalizeProjectName(proj.Name); normalized != "" {
			if _, ok := seenNormalized[normalized]; !ok {
				seenNormalized[normalized] = struct{}{}
				s.composeNames.put(normalized, proj.ID)
			}
		}
	}

	var unresolved []string
	for _, name := range uniqueNames {
		if proj, ok := byName[name]; ok {
			matched[name] = proj
			continue
		}
		normalized := projects.NormalizeProjectName(name)
		if normalized == "" {
			continue
		}
		if proj, ok := byName[normalized]; ok {
			matched[name] = proj
			continue
		}
		unresolved = append(unresolved, name)
	}
	if len(unresolved) == 0 {
		return matched
	}

	stillUnresolved, ok := s.resolveCachedComposeNames(ctx, unresolved, byID, matched)
	if !ok || len(stillUnresolved) == 0 {
		return matched
	}

	s.resolveScannedComposeNames(ctx, stillUnresolved, byID, matched)
	return matched
}

func composeNameLookupInputs(names []string) ([]string, []string) {
	uniqueNames := make([]string, 0, len(names))
	candidates := make([]string, 0, len(names)*2)
	seen := make(map[string]struct{}, len(names))
	for _, name := range names {
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		uniqueNames = append(uniqueNames, name)
		candidates = append(candidates, name)
		if normalized := projects.NormalizeProjectName(name); normalized != "" && normalized != name {
			candidates = append(candidates, normalized)
		}
	}
	return uniqueNames, candidates
}

func (s *ProjectService) loadProjectsForMetadataByIDs(ctx context.Context, ids []string, byID map[string]database.Project) bool {
	missing := make([]string, 0, len(ids))
	for _, id := range ids {
		if _, loaded := byID[id]; !loaded {
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return true
	}
	loaded, err := s.db.ListProjectFolders(ctx, database.ListProjectFoldersParams{Ids: missing})
	if err != nil {
		slog.WarnContext(ctx, "failed to load projects by id for compose metadata", "error", err)
		return false
	}
	for _, folder := range loaded {
		byID[folder.ID] = database.Project{ID: folder.ID, Name: folder.Name, Path: folder.Path, GitOpsManagedBy: folder.GitOpsManagedBy}
	}
	return true
}

func (s *ProjectService) resolveCachedComposeNames(ctx context.Context, unresolved []string, byID, matched map[string]database.Project) ([]string, bool) {
	cachedByNormalized := make(map[string]string, len(unresolved))
	cachedIDs := make([]string, 0, len(unresolved))
	for _, name := range unresolved {
		normalized := projects.NormalizeProjectName(name)
		if projectID, ok := s.composeNames.projectID(normalized).Get(); ok {
			cachedByNormalized[normalized] = projectID
			cachedIDs = append(cachedIDs, projectID)
		}
	}
	if !s.loadProjectsForMetadataByIDs(ctx, cachedIDs, byID) {
		return nil, false
	}

	var stillUnresolved []string
	for _, name := range unresolved {
		normalized := projects.NormalizeProjectName(name)
		projectID, ok := cachedByNormalized[normalized]
		if !ok {
			stillUnresolved = append(stillUnresolved, name)
			continue
		}
		proj, found := byID[projectID]
		if !found || projects.NormalizeProjectName(proj.Name) != normalized {
			s.composeNames.invalidate(normalized)
			stillUnresolved = append(stillUnresolved, name)
			continue
		}
		matched[name] = proj
	}
	return stillUnresolved, true
}

func (s *ProjectService) resolveScannedComposeNames(ctx context.Context, unresolved []string, byID, matched map[string]database.Project) {
	projectModels, err := s.db.ListProjectNames(ctx, nil)
	if err != nil {
		slog.WarnContext(ctx, "failed to list projects for compose metadata", "error", err)
		return
	}
	byNormalized := make(map[string]string, len(projectModels))
	for _, pm := range projectModels {
		if normalizedName := projects.NormalizeProjectName(pm.Name); normalizedName != "" && byNormalized[normalizedName] == "" {
			byNormalized[normalizedName] = pm.ID
		}
	}
	s.composeNames.replace(byNormalized)

	matchedIDs := make([]string, 0, len(unresolved))
	for _, name := range unresolved {
		if projectID := byNormalized[projects.NormalizeProjectName(name)]; projectID != "" {
			matchedIDs = append(matchedIDs, projectID)
		}
	}
	if !s.loadProjectsForMetadataByIDs(ctx, matchedIDs, byID) {
		return
	}
	for _, name := range unresolved {
		normalized := projects.NormalizeProjectName(name)
		if projectID := byNormalized[normalized]; projectID != "" {
			if proj, ok := byID[projectID]; ok && projects.NormalizeProjectName(proj.Name) == normalized {
				matched[name] = proj
			}
		}
	}
}

// ProjectMetadata is cached until a merged compose or env file changes; a nil env resolves inputs here.
func (s *ProjectService) ProjectMetadata(ctx context.Context, p database.Project, env *projectMetadataEnv) projects.ArcaneComposeMetadata {
	empty := projects.ArcaneComposeMetadata{ServiceIconSets: map[string]projects.IconSet{}}

	if env == nil {
		env = s.newProjectMetadataEnv(ctx, []database.Project{p})
	}
	composeFile, err := s.resolveProjectComposeFile(ctx, &p, env)
	if err != nil {
		return empty
	}

	ctx = env.withGitCommit(ctx, &p)
	fingerprint := fmt.Sprintf("%q|%q|%t|%v", composeFile, env.projectsDirectory, env.autoInjectEnv, ctx.Value(projects.GitCommitKey{}))
	if cached, ok := s.metaCache.Get(ctx, p.ID, fingerprint); ok && p.ID != "" {
		return cached
	}

	loadedAt := time.Now()
	meta, err := projects.ParseArcaneComposeMetadata(ctx, composeFile, env.projectsDirectory, env.autoInjectEnv)
	if err != nil {
		slog.WarnContext(ctx, "failed to parse Arcane compose metadata", "path", composeFile, "error", err)
		return empty
	}

	if p.ID == "" {
		return meta
	}
	if setErr := s.metaCache.Set(ctx, p.ID, fingerprint, p.Path, env.projectsDirectory, composeFile, meta.ComposeFiles, meta.EnvFiles, loadedAt, meta); setErr != nil {
		slog.DebugContext(ctx, "failed to cache Compose metadata", "projectId", p.ID, "error", setErr)
	}

	return meta
}

// IconCatalogForContext reads proxied users' X-Arcane-Icon-Catalog preference; background jobs use the default.
func IconCatalogForContext(ctx context.Context) string {
	u, _ := handlerutil.CurrentUserFromContext(ctx)
	return cmp.Or(kit.FromPtr(kit.FromPtr(u).Preferences.IconCatalog), iconcatalog.DefaultCatalog)
}

func (s *ProjectService) refreshProjectImageRefs(ctx context.Context, proj *database.Project, env *projectMetadataEnv) {
	if proj.ID == "" {
		return
	}

	s.invalidateProjectCaches(proj.ID)
	composeProject, err := s.getCachedComposeProject(ctx, proj, env)
	if err != nil {
		if dbErr := s.db.SetProjectImageRefs(ctx, database.SetProjectImageRefsParams{ //exhaustruct:enforce
			ImageRefsJSON:      "",
			BuildImageRefsJSON: nil,
			UpdatedAt:          new(time.Now().UTC()),
			ID:                 proj.ID,
		}); dbErr != nil {
			slog.WarnContext(ctx, "failed to clear stale project image refs", "projectId", proj.ID, "error", dbErr)
		}
		*proj = database.Project{ //exhaustruct:enforce
			ID:                 proj.ID,
			CreatedAt:          proj.CreatedAt,
			UpdatedAt:          proj.UpdatedAt,
			Name:               proj.Name,
			DirName:            proj.DirName,
			Path:               proj.Path,
			Status:             proj.Status,
			StatusReason:       proj.StatusReason,
			ServiceCount:       proj.ServiceCount,
			RunningCount:       proj.RunningCount,
			GitOpsManagedBy:    proj.GitOpsManagedBy,
			ComposeProjectName: proj.ComposeProjectName,
			ImageRefsJSON:      "",
			BuildImageRefsJSON: proj.BuildImageRefsJSON,
			IsArchived:         proj.IsArchived,
			ArchivedAt:         proj.ArchivedAt,
		}
		slog.WarnContext(ctx, "failed to refresh project image refs", "projectId", proj.ID, "projectName", proj.Name, "error", fmt.Errorf("load compose project: %w", err))
		return
	}
	imageRefsJSON := imageref.MarshalImageRefsJSON(projects.ImageRefsFromComposeServices(composeProject.Services))
	buildImageRefsJSON := cmp.Or(imageref.MarshalImageRefsJSON(projects.BuildImageRefsFromComposeProject(composeProject)), "[]")
	if persistImageRefsErr := s.db.SetProjectImageRefs(ctx, database.SetProjectImageRefsParams{ //exhaustruct:enforce
		ImageRefsJSON:      imageRefsJSON,
		BuildImageRefsJSON: &buildImageRefsJSON,
		UpdatedAt:          new(time.Now().UTC()),
		ID:                 proj.ID,
	}); persistImageRefsErr != nil {
		slog.WarnContext(ctx, "failed to persist project image refs", "projectId", proj.ID, "error", persistImageRefsErr)
		return
	}
	*proj = database.Project{ //exhaustruct:enforce
		ID:                 proj.ID,
		CreatedAt:          proj.CreatedAt,
		UpdatedAt:          proj.UpdatedAt,
		Name:               proj.Name,
		DirName:            proj.DirName,
		Path:               proj.Path,
		Status:             proj.Status,
		StatusReason:       proj.StatusReason,
		ServiceCount:       proj.ServiceCount,
		RunningCount:       proj.RunningCount,
		GitOpsManagedBy:    proj.GitOpsManagedBy,
		ComposeProjectName: proj.ComposeProjectName,
		ImageRefsJSON:      imageRefsJSON,
		BuildImageRefsJSON: new(buildImageRefsJSON),
		IsArchived:         proj.IsArchived,
		ArchivedAt:         proj.ArchivedAt,
	}
}

func (s *ProjectService) HandleProjectFilesChanged(ctx context.Context, changedPaths []string) {
	if len(changedPaths) == 0 {
		return
	}

	// Match on paths alone, then load full rows only for the affected projects.
	candidates, err := s.db.ListProjectIdentities(ctx)
	if err != nil {
		slog.WarnContext(ctx, "failed to resolve changed project files", "error", fmt.Errorf("list projects for changed paths: %w", err))
		return
	}
	var changedIDs []string
	for _, candidate := range candidates {
		if slices.ContainsFunc(changedPaths, func(changedPath string) bool { return paths.IsSafeSubdirectory(candidate.Path, changedPath) }) {
			changedIDs = append(changedIDs, candidate.ID)
		}
	}
	if len(changedIDs) == 0 {
		return
	}
	projectsList, err := s.db.ListAllProjects(ctx, changedIDs)
	if err != nil {
		slog.WarnContext(ctx, "failed to resolve changed project files", "error", fmt.Errorf("load projects for changed paths: %w", err))
		return
	}
	env := s.newProjectMetadataEnv(ctx, projectsList)
	for i := range projectsList {
		s.refreshProjectImageRefs(ctx, &projectsList[i], env)
		if tagsErr := s.reconcileComposeTagsForProject(ctx, &projectsList[i], types.ComposeIdentity{}, env); tagsErr != nil {
			slog.WarnContext(ctx, "failed to reconcile Compose project tags after file change", "projectId", projectsList[i].ID, "error", tagsErr)
		}
	}
}

func (s *ProjectService) BackfillProjectImageRefs(ctx context.Context) (int, error) {
	projectsList, err := s.db.ListProjectsWithoutBuildRefs(ctx)
	if err != nil {
		return 0, fmt.Errorf("list projects for image ref backfill: %w", err)
	}
	env := s.newProjectMetadataEnv(ctx, projectsList)
	for i := range projectsList {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return i, ctxErr
		}
		s.refreshProjectImageRefs(ctx, &projectsList[i], env)
	}
	return len(projectsList), nil
}

func (s *ProjectService) discoverOptions(ctx context.Context, root, globalEnvDirectory string) projects.DiscoverOptions {
	return projects.DiscoverOptions{
		Root:               root,
		GlobalEnvDirectory: globalEnvDirectory,
		SkipDirectories:    s.settingsService.GetStringSetting(ctx, "projectScanSkipDirs"),
		MaxDepth:           s.settingsService.GetIntSetting(ctx, "projectScanMaxDepth"),
		FollowSymlinks:     s.settingsService.GetBoolSetting(ctx, "followProjectSymlinks"),
	}
}

func (s *ProjectService) discoverRootProjects(ctx context.Context, roots []types.ProjectsDirectoryStatus, skipPaths map[string]struct{}) (seen, unavailableRoots map[string]struct{}, err error) {
	seen, unavailableRoots = map[string]struct{}{}, map[string]struct{}{}
	env := s.newProjectMetadataEnv(ctx, nil)
	for _, root := range roots {
		if !root.Enabled {
			continue
		}
		discoveredProjects, discoveryErr := projects.DiscoverProjectDirectories(ctx, s.discoverOptions(ctx, root.ContainerPath, roots[0].ContainerPath))
		switch {
		case discoveryErr != nil && root.Primary && errors.Is(discoveryErr, os.ErrNotExist):
			return nil, nil, discoveryErr
		case discoveryErr != nil && root.Primary:
			return nil, nil, fmt.Errorf("Failed to discover projects in %q: %w", root.ContainerPath, discoveryErr) //nolint:staticcheck // Preserve the existing error message.
		case discoveryErr != nil:
			slog.WarnContext(ctx, "unable to discover projects in additional projects directory; keeping its records", "path", root.ContainerPath, "error", discoveryErr)
			unavailableRoots[root.ContainerPath] = struct{}{}
			continue
		}
		for _, discoveredProject := range discoveredProjects {
			if _, skip := skipPaths[filepath.Clean(discoveredProject.Path)]; skip {
				continue
			}
			if _, already := seen[discoveredProject.Path]; already {
				continue
			}
			if uerr := s.upsertProjectForDir(ctx, discoveredProject.DirName, discoveredProject.Path, env); uerr != nil {
				slog.WarnContext(ctx, "failed to sync project from folder", "dir", discoveredProject.Path, "error", uerr)
				continue
			}
			seen[discoveredProject.Path] = struct{}{}
		}
	}
	return seen, unavailableRoots, nil
}

func (s *ProjectService) SyncProjectsFromFileSystem(ctx context.Context) error {
	// Serialized so an older walk's cleanup cannot delete a project a newer walk just upserted.
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	followProjectSymlinks := s.settingsService.GetBoolSetting(ctx, "followProjectSymlinks")
	scanMaxDepth := s.settingsService.GetIntSetting(ctx, "projectScanMaxDepth")
	roots, err := s.projectsRoots(ctx)
	if err != nil {
		slog.WarnContext(ctx, "unable to prepare projects directory", "error", err)
		return nil
	}

	renameSyncState := s.updates.SyncState(ctx)
	seen, unavailableRoots, err := s.discoverRootProjects(ctx, roots, renameSyncState.SkipDiscoveredPaths)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	maps.Copy(seen, renameSyncState.ProtectSeenPaths)

	// Decided up front so the mass-wipe guard can veto a suspicious pass as a whole.
	all, findErr := s.db.ListProjectIdentities(ctx)
	if findErr != nil {
		slog.WarnContext(ctx, "error during DB cleanup of projects", "error", fmt.Errorf("list projects for cleanup failed: %w", findErr))
		return nil
	}
	candidates := map[string]int{}
	pendingDeletions := map[string][]projectCleanupDecision{}
	var deletions []projectCleanupDecision
	for _, p := range all {
		if _, ok := seen[p.Path]; ok {
			continue
		}
		// GitOps-owned compose files may not exist yet during a sync or after a clone failure.
		if strings.TrimSpace(kit.FromPtr(p.GitOpsManagedBy)) != "" {
			continue
		}
		// Rows from Arcane scratch or snapshot dirs are never real projects, so they bypass the mass-wipe guard.
		if projects.IsInternalScratchDirName(p.Name) || projects.IsInternalScratchDirName(filepath.Base(p.Path)) || projects.IsInternalScratchDirName(kit.FromPtr(p.DirName)) {
			deletions = append(deletions, projectCleanupDecision{project: p, reason: "removed internal Arcane scratch record (project-update/gitops temp dir)"})
			continue
		}
		root, underRoot := listing.ProjectRoot(roots, p.Path).Get()
		if _, unavailable := unavailableRoots[root.ContainerPath]; underRoot && unavailable {
			continue
		}
		if underRoot && !root.Enabled {
			deletions = append(deletions, projectCleanupDecision{project: p, reason: "removed project: its projects directory is disabled"})
			continue
		}
		if rel := listing.RelativePath(root.ContainerPath, p.Path); rel != "" && projects.PathHasSegment(rel, projects.IsFilesystemSnapshotDirName) {
			deletions = append(deletions, projectCleanupDecision{project: p, reason: "removed project inside a filesystem snapshot/trash directory"})
			continue
		}
		candidates[root.ContainerPath]++
		// Projects beyond a lowered scan depth are no longer discovered; root-level and outside paths use the disk checks.
		if rel := listing.RelativePath(root.ContainerPath, p.Path); scanMaxDepth > 0 && rel != "" && strings.Count(rel, "/") >= scanMaxDepth {
			pendingDeletions[root.ContainerPath] = append(pendingDeletions[root.ContainerPath], projectCleanupDecision{
				project: p,
				reason:  "removed project: directory is beyond the configured scan depth",
			})
			continue
		}
		if reason := s.missingProjectReason(ctx, p, followProjectSymlinks); reason != "" {
			pendingDeletions[root.ContainerPath] = append(pendingDeletions[root.ContainerPath], projectCleanupDecision{project: p, reason: reason, onDisk: true})
		}
	}
	// Pruning over half the candidates usually means an unmounted projects directory, so keep every record.
	for rootPath, pending := range pendingDeletions {
		if len(pending) <= 1 || len(pending)*2 <= candidates[rootPath] {
			deletions = append(deletions, pending...)
			continue
		}
		slog.WarnContext(ctx,
			"skipping project cleanup: this reconcile would delete most projects in a single pass, which usually "+
				"means the projects directory is empty, unmounted, or mis-mapped; preserving DB records — check the "+
				"projects volume is mounted and mapped correctly",
			"wouldDelete", len(pending),
			"cleanupCandidates", candidates[rootPath],
			"projectsDir", rootPath,
		)
	}

	// Every removal is logged so this destructive reconcile leaves an audit trail.
	for _, decision := range deletions {
		p := decision.project
		removed, deleteErr := s.removeUndiscoveredProject(ctx, decision, followProjectSymlinks)
		if deleteErr != nil {
			slog.ErrorContext(ctx, "failed to delete project during filesystem cleanup", "projectId", p.ID, "name", p.Name, "path", p.Path, "reason", decision.reason, "error", deleteErr)
			continue
		}
		if !removed {
			slog.InfoContext(ctx, "kept project during filesystem cleanup: it is in use or changed during the scan", "projectId", p.ID, "name", p.Name, "path", p.Path)
			continue
		}
		s.Deleted.Publish(p.ID)
		slog.WarnContext(ctx, "deleted project during filesystem cleanup", "projectId", p.ID, "name", p.Name, "path", p.Path, "reason", decision.reason)
	}
	return nil
}

func (s *ProjectService) missingProjectReason(ctx context.Context, p database.ListProjectIdentitiesRow, followProjectSymlinks bool) string {
	validDir, statErr := projects.IsProjectDirectoryPath(ctx, p.Path, followProjectSymlinks)
	switch {
	case errors.Is(statErr, os.ErrNotExist):
		return "removed project: directory no longer exists"
	case statErr != nil:
		slog.WarnContext(ctx, "stat error during cleanup; keeping DB record", "path", p.Path, "error", statErr)
		return ""
	case !validDir:
		return "removed project: path is no longer a valid project directory"
	}
	// Only a directory with no compose file is pruned; an ambiguous, unreadable, or unparsable one is kept.
	_, resolveErr := s.ResolveProjectComposeFile(ctx, &database.Project{ID: p.ID, Name: p.Name, Path: p.Path, GitOpsManagedBy: p.GitOpsManagedBy})
	switch {
	case errors.Is(resolveErr, common.ErrComposeFileNotFound) && !errors.Is(resolveErr, projects.ErrComposeFileUnreadable):
		return "removed orphaned project: directory present but contains no compose file"
	case resolveErr != nil:
		slog.WarnContext(ctx, "project directory present but compose file unresolved during cleanup; keeping DB record", "projectId", p.ID, "path", p.Path, "error", resolveErr)
	}
	return ""
}

func (s *ProjectService) removeUndiscoveredProject(ctx context.Context, decision projectCleanupDecision, followProjectSymlinks bool) (bool, error) {
	p := decision.project
	unlock, idle := s.opLock.TryLock("0:project:" + p.ID)
	if !idle {
		return false, nil
	}
	defer unlock()
	if decision.onDisk && s.missingProjectReason(ctx, p, followProjectSymlinks) == "" {
		return false, nil
	}
	removed := false
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		current, err := tx.GetProjectForUpdate(ctx, p.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reload project: %w", err)
		}
		if current.Path != p.Path || strings.TrimSpace(kit.FromPtr(current.GitOpsManagedBy)) != "" {
			return nil
		}
		removed = true
		return deleteProject(ctx, tx, p.ID)
	})
	return removed, err
}

func (s *ProjectService) upsertProjectForDir(ctx context.Context, dirName, dirPath string, env *projectMetadataEnv) error {
	existing, err := s.db.GetProjectByPath(ctx, dirPath)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("query existing project for %q failed: %w", dirPath, err)
	}

	if env == nil {
		env = s.newProjectMetadataEnv(ctx, nil)
	}
	s.preloadGitOpsSyncs(ctx, env, []database.Project{existing})
	ctx = env.withGitCommit(ctx, &existing)
	composeMetadata, serviceCountErr := func() (types.ComposeIdentity, error) {
		if env.projectsDirectoryErr != nil {
			return types.ComposeIdentity{ResolvedProjectName: projects.NormalizeProjectName(dirName)}, env.projectsDirectoryErr
		}
		return projectsync.LoadComposeMetadata(ctx, s.composeIdentities, dirPath, dirName, env.projectsDirectory, env.autoInjectEnv, env.pathMapper())
	}()

	if errors.Is(err, sql.ErrNoRows) {
		if _, statErr := (acfs.Host{}).Stat(ctx, dirPath, acfs.StatOptions{FollowFinal: true}); errors.Is(statErr, os.ErrNotExist) {
			return nil
		}
		if _, renaming := s.updates.SyncState(ctx).SkipDiscoveredPaths[filepath.Clean(dirPath)]; renaming {
			return nil
		}
		existing = database.Project{
			Name:               composeMetadata.ResolvedProjectName,
			DirName:            new(dirName),
			Path:               dirPath,
			Status:             ProjectStatusUnknown,
			StatusReason:       new("Project discovered from filesystem, status pending Docker service query"),
			ServiceCount:       composeMetadata.ServiceCount,
			ComposeProjectName: composeMetadata.ComposeProjectName,
		}
		slog.InfoContext(ctx, "Discovered new project with unknown status", "project", dirName, "path", dirPath, "reason", *existing.StatusReason)
		if serviceCountErr != nil {
			slog.Log(ctx, kit.Ternary(errors.Is(serviceCountErr, common.ErrProjectEnvUnreadable), slog.LevelDebug, slog.LevelWarn),
				"failed to read compose service count during project discovery", "project", dirName, "path", dirPath, "error", serviceCountErr)
		}
		if cerr := insertProject(ctx, s.db.Queries, nil, &existing); cerr != nil {
			return fmt.Errorf("create project for %q failed: %w", dirPath, cerr)
		}
	} else {
		name, composeName := existing.Name, existing.ComposeProjectName
		var serviceCount *int64
		if serviceCountErr != nil {
			slog.Log(ctx, kit.Ternary(errors.Is(serviceCountErr, common.ErrProjectEnvUnreadable), slog.LevelDebug, slog.LevelWarn),
				"failed to refresh compose service count during project sync", "projectId", existing.ID, "path", dirPath, "error", serviceCountErr)
		} else {
			if existing.ServiceCount != composeMetadata.ServiceCount {
				serviceCount = new(int64(composeMetadata.ServiceCount))
			}
			renamed := kit.PointerToOption(existing.ComposeProjectName) != kit.PointerToOption(composeMetadata.ComposeProjectName) ||
				(composeMetadata.ExplicitProjectName && existing.Name != composeMetadata.ResolvedProjectName)
			switch {
			case renamed && s.ensureProjectNameAvailable(ctx, composeMetadata.ResolvedProjectName, existing.ID) != nil:
				slog.WarnContext(ctx, "kept the stored compose project name; the resolved name is not available", "projectId", existing.ID, "resolvedName", composeMetadata.ResolvedProjectName)
			case renamed:
				composeName = composeMetadata.ComposeProjectName
				name = kit.Ternary(composeMetadata.ExplicitProjectName, composeMetadata.ResolvedProjectName, existing.Name)
			}
			if !composeMetadata.ExplicitProjectName {
				name = projects.NormalizeProjectName(existing.Name)
			}
		}
		if serviceCount == nil && name == existing.Name && kit.PointerToOption(existing.DirName) == kit.Some(dirName) &&
			kit.PointerToOption(composeName) == kit.PointerToOption(existing.ComposeProjectName) {
			return s.reconcileComposeTagsForProject(ctx, &existing, composeMetadata, env)
		}
		updated, uerr := s.db.UpdateDiscoveredProject(ctx, database.UpdateDiscoveredProjectParams{ //exhaustruct:enforce
			Name:                       name,
			DirName:                    &dirName,
			ComposeProjectName:         composeName,
			ServiceCount:               serviceCount,
			UpdatedAt:                  new(time.Now().UTC()),
			ID:                         existing.ID,
			Path:                       dirPath,
			PreviousName:               existing.Name,
			PreviousComposeProjectName: existing.ComposeProjectName,
		})
		if uerr != nil {
			return fmt.Errorf("update project %s failed: %w", existing.ID, uerr)
		}
		if updated == 0 {
			slog.InfoContext(ctx, "skipped project sync: the project changed during the scan", "projectId", existing.ID, "path", dirPath)
			return nil
		}
	}

	if serviceCountErr == nil && strings.TrimSpace(composeMetadata.ResolvedProjectName) != "" {
		duplicates, countErr := s.db.CountProjectNameDuplicates(ctx, database.CountProjectNameDuplicatesParams{ //exhaustruct:enforce
			Name: composeMetadata.ResolvedProjectName,
			Path: dirPath,
			ID:   existing.ID,
		})
		if countErr != nil {
			slog.WarnContext(ctx, "failed to check duplicate compose project names during project sync", "composeProjectName", composeMetadata.ResolvedProjectName, "path", dirPath, "error", countErr)
		} else if duplicates > 0 {
			slog.WarnContext(ctx, "multiple project directories resolve to the same compose project name", "composeProjectName", composeMetadata.ResolvedProjectName, "path", dirPath, "duplicates", duplicates)
		}
	}
	return s.reconcileComposeTagsForProject(ctx, &existing, composeMetadata, env)
}

func (s *ProjectService) DropRemovedSyncEnv(ctx context.Context, gitOpsSync *GitOpsSync) error {
	if kit.FromPtr(gitOpsSync.EnvContent) == "" || kit.FromPtr(gitOpsSync.ProjectID) == "" {
		return nil
	}
	if _, found, err := s.FindProjectByID(ctx, *gitOpsSync.ProjectID); err != nil || !found {
		return err
	}
	proj, unlock, err := s.LockMutableProjectWorkspace(ctx, "drop removed sync variables", *gitOpsSync.ProjectID)
	if err != nil {
		return err
	}
	defer unlock()
	projectRoot, err := s.ProjectRootDirectory(ctx, proj.Path)
	if err != nil {
		return fmt.Errorf("failed to get projects directory: %w", err)
	}
	state, err := projects.ReadProjectEnvState(ctx, proj.Path)
	if err != nil {
		return fmt.Errorf("read project env state: %w", err)
	}
	if _, statErr := (acfs.Host{}).Stat(ctx, filepath.Join(proj.Path, projects.EffectiveEnvFileName), acfs.StatOptions{}); statErr == nil && !state.HasEffective {
		return nil
	}
	stored, err := s.db.GetGitOpsSyncEnv(ctx, gitOpsSync.ID)
	if err != nil {
		return fmt.Errorf("failed to load sync variables: %w", err)
	}
	storedSyncEnv := kit.FromPtr(stored.EnvContent)
	if dropErr := state.DropRemovedSyncEnv(stored.EnvContent, stored.AppliedEnvContent, state.DirectContent); dropErr != nil {
		return dropErr
	}
	if remaining := kit.FromPtr(stored.EnvContent); remaining != storedSyncEnv {
		ctx = context.WithoutCancel(ctx)
		backup, cleanupBackup, backupErr := projects.BackupProjectDirectory(ctx, projectRoot, proj.Path, ".project-update-backup-*", projects.ProjectUpdateBackupScope{
			Paths: []string{projects.OverrideEnvFileName, projects.GitSourceEnvFileName},
		})
		if backupErr != nil {
			return backupErr
		}
		defer cleanupBackup()
		if saveErr := func() error {
			if writeErr := projects.WriteManagedEnvFile(ctx, projectRoot, proj.Path, projects.OverrideEnvFileName, state.OverrideUnreadable, state.OverrideContent); writeErr != nil {
				return writeErr
			}
			if writeErr := projects.WriteManagedEnvFile(ctx, projectRoot, proj.Path, projects.GitSourceEnvFileName, state.GitSourceUnreadable, state.GitContent); writeErr != nil {
				return writeErr
			}
			replaced, updateErr := s.db.ReplaceGitOpsSyncEnv(ctx, database.ReplaceGitOpsSyncEnvParams{ //exhaustruct:enforce
				EnvContent:         &remaining,
				UpdatedAt:          new(time.Now().UTC()),
				ID:                 gitOpsSync.ID,
				PreviousEnvContent: &storedSyncEnv,
			})
			if updateErr == nil && replaced == 0 {
				return common.Classify(common.ErrConflict, errors.New("the sync variables changed while the sync was running; sync again"))
			}
			return updateErr
		}(); saveErr != nil {
			if restoreErr := projects.RestoreProjectDirectoryBackup(ctx, projectRoot, proj.Path, backup); restoreErr != nil {
				saveErr = errors.Join(saveErr, common.Classify(common.ErrProjectRollbackFailed, fmt.Errorf("restore env files: %w", restoreErr)))
			}
			return fmt.Errorf("failed to update sync variables: %w", saveErr)
		}
	}
	gitOpsSync.EnvContent = stored.EnvContent
	return nil
}

func (s *ProjectService) ApplyGitSyncEnvToDirectory(ctx context.Context, projectPath, projectsDirectory string, gitEnvContent *string, keepLocal bool) (before, after string, err error) {
	return projectsync.ApplyGitSyncEnv(ctx, projectPath, projectsDirectory, gitEnvContent, keepLocal)
}

func (s *ProjectService) reconcileComposeTagsForProject(ctx context.Context, projectModel *database.Project, identity types.ComposeIdentity, env *projectMetadataEnv) error {
	if projectModel == nil {
		return nil
	}
	if env == nil {
		env = s.newProjectMetadataEnv(ctx, []database.Project{*projectModel})
	}
	composeFile, err := s.resolveProjectComposeFile(ctx, projectModel, env)
	if err != nil {
		return fmt.Errorf("resolve Compose file for tag reconciliation: %w", err)
	}
	if identity.ComposeFile == composeFile {
		if !identity.ProjectTagsAuthoritative {
			return nil
		}
		return s.reconcileComposeProjectTags(ctx, projectModel.ID, identity.ProjectTags)
	}
	if env.projectsDirectoryErr != nil {
		return env.projectsDirectoryErr
	}
	meta, err := projects.ParseArcaneComposeMetadata(env.withGitCommit(ctx, projectModel), composeFile, env.projectsDirectory, env.autoInjectEnv)
	if err != nil {
		return err
	}
	if !meta.ProjectTagsAuthoritative {
		return nil
	}
	return s.reconcileComposeProjectTags(ctx, projectModel.ID, meta.ProjectTags)
}

func (s *ProjectService) UpdateProject(ctx context.Context, projectID string, edit types.ProjectEdit, user types.Actor) (*database.Project, error) {
	name, composeContent, envContent := edit.Name, edit.ComposeContent, edit.EnvContent
	overrideContent := kit.Ternary(edit.RemoveOverride, new(""), edit.OverrideContent)
	unlock, err := s.LockProject(ctx, "update project", projectID)
	if err != nil {
		return nil, err
	}
	defer unlock()
	updated := make(chan struct{})
	defer close(updated)

	recoverErr := s.updates.RecoverProject(ctx, projectID)
	proj, err := s.getMutableProject(ctx, projectID)
	if err != nil {
		return nil, err
	}
	ctx = s.newProjectMetadataEnv(ctx, []database.Project{*proj}).withGitCommit(ctx, proj)
	projectsDirectory, err := s.GetProjectsDirectory(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get projects directory: %w", err)
	}
	if ensureErr := s.EnsureProjectPathUnderRoot(ctx, proj); ensureErr != nil {
		return nil, ensureErr
	}
	projectRoot, err := s.ProjectRootDirectory(ctx, proj.Path)
	if err != nil {
		return nil, fmt.Errorf("failed to get projects directory: %w", err)
	}

	restoreOverrideName, err := s.checkComposeEdit(ctx, proj, projectsDirectory, edit)
	if err != nil {
		return nil, err
	}

	// A top-level `name:` in the compose file is authoritative; name-only renames check the on-disk compose so the API cannot bypass it.
	name = func() *string {
		switch {
		case composeContent != nil:
			yamlName := projects.ComposeContentProjectName(*composeContent)
			return kit.Ternary(yamlName != "", &yamlName, name)
		case name == nil:
			return nil
		}
		onDiskCompose, _, readErr := projects.ReadProjectFiles(ctx, proj.Path, "")
		if readErr != nil {
			return name
		}
		yamlName := projects.ComposeContentProjectName(onDiskCompose)
		return kit.Ternary(yamlName != "", &yamlName, name)
	}()
	newName := strings.TrimSpace(kit.FromPtr(name))
	if recoverErr != nil {
		if newName != "" && proj.Name != newName {
			return nil, recoverErr
		}
		slog.WarnContext(ctx, "project rename journal recovery failed before non-rename update; continuing", "projectId", projectID, "error", recoverErr)
	}
	if ensureProjectEnvReadableErr := update.EnsureProjectEnvReadable(ctx, projectsDirectory, proj.Path); ensureProjectEnvReadableErr != nil {
		return nil, ensureProjectEnvReadableErr
	}

	// A rename requires the stored and the live status to both be stopped.
	volumeMigration, err := func() (types.VolumeMigration, error) {
		if newName == "" || proj.Name == newName {
			return nil, nil
		}
		if validationErr := s.validateProjectRename(ctx, proj, projectRoot, newName); validationErr != nil {
			return nil, validationErr
		}
		services, servicesErr := s.projectServices(ctx, proj.ID)
		if servicesErr != nil {
			slog.WarnContext(ctx, "failed to resolve project status before rename", "projectId", proj.ID, "error", servicesErr)
			return nil, fmt.Errorf("project must be stopped before renaming (current status: %s): failed to verify live status: %w", proj.Status, servicesErr)
		}
		if status := listing.ProjectStatus(services); status != ProjectStatusStopped {
			return nil, fmt.Errorf("project must be stopped before renaming (current status: %s)", status)
		}
		serviceCount, runningCount := listing.ServiceCounts(services)
		*proj = database.Project{ //exhaustruct:enforce
			ID:                 proj.ID,
			CreatedAt:          proj.CreatedAt,
			UpdatedAt:          proj.UpdatedAt,
			Name:               proj.Name,
			DirName:            proj.DirName,
			Path:               proj.Path,
			Status:             ProjectStatusStopped,
			StatusReason:       nil,
			ServiceCount:       serviceCount,
			RunningCount:       runningCount,
			GitOpsManagedBy:    proj.GitOpsManagedBy,
			ComposeProjectName: proj.ComposeProjectName,
			ImageRefsJSON:      proj.ImageRefsJSON,
			BuildImageRefsJSON: proj.BuildImageRefsJSON,
			IsArchived:         proj.IsArchived,
			ArchivedAt:         proj.ArchivedAt,
		}
		return s.prepareProjectRenameVolumeMigration(ctx, proj, newName, projectsDirectory, projectRoot, composeContent, envContent, overrideContent, updated)
	}()
	if err != nil {
		return nil, err
	}

	renameJournal := s.updates.Prepare(update.RenameRequest{
		ProjectID:         proj.ID,
		OldName:           proj.Name,
		OldPath:           proj.Path,
		OldDirName:        proj.DirName,
		Name:              name,
		ProjectsDirectory: projectRoot,
		Migration:         volumeMigration,
	})
	backup, cleanupBackup, err := func() (*projects.ProjectUpdateBackup, func(), error) {
		if composeContent == nil && envContent == nil && overrideContent == nil {
			return nil, func() {}, nil
		}
		return projects.BackupProjectDirectory(ctx, projectRoot, proj.Path, ".project-update-backup-*", projects.ProjectUpdateBackupScope{TopLevelFiles: true})
	}()
	if err != nil {
		return nil, err
	}
	defer cleanupBackup()

	if renameJournal != nil {
		if writeProjectRenameJournalErr := s.updates.WriteJournal(ctx, renameJournal, types.ProjectRenameJournalPhaseStarted); writeProjectRenameJournalErr != nil {
			return nil, writeProjectRenameJournalErr
		}
	}

	original := *proj
	var pending *pendingRevision
	// Only roll back files once their write stage has started.
	var rollbackFiles *projects.ProjectUpdateBackup
	revision := revisionRequest{
		project:   proj,
		directory: projectsDirectory,
		edit: types.ProjectEdit{
			ComposeContent:  composeContent,
			OverrideContent: overrideContent,
			// A new .env may deliberately select a different base; check the old selection before writing it.
			ExpectedComposeHash: kit.Ternary(envContent == nil || edit.RestoreRevisionID != "", edit.ExpectedComposeHash, ""),
		},
		actor:               user.Username,
		source:              kit.Ternary(edit.RestoreRevisionID != "", "restore", "manual"),
		restoreOverrideName: restoreOverrideName,
	}
	files := projectsync.ProjectFilesUpdate{
		ProjectsDirectory:   projectsDirectory,
		ProjectRoot:         projectRoot,
		ComposeContent:      composeContent,
		OverrideContent:     overrideContent,
		EnvContent:          envContent,
		RestoreOverrideName: restoreOverrideName,
		BeforeEnvWrite: func(paths ...string) error {
			if edit.ExpectedComposeHash != "" {
				if _, checkErr := s.currentSnapshot(ctx, revisionRequest{project: proj, directory: projectsDirectory, edit: edit}); checkErr != nil {
					return checkErr
				}
			}
			rollbackFiles = backup.OnlyTopLevelFiles(paths...)
			return nil
		},
		BeforeComposeWrite: func() error {
			var captureErr error
			pending, captureErr = s.captureRevision(ctx, revision)
			if captureErr == nil {
				rollbackFiles = backup
			}
			return captureErr
		},
	}
	if updateErr := s.applyProjectUpdate(ctx, proj, newName, files, volumeMigration, renameJournal); updateErr != nil {
		if errors.Is(updateErr, projects.ErrValidationEnvRestore) {
			rollbackFiles = backup.OnlyTopLevelFiles(projects.EffectiveEnvFileName)
		}
		rollbackErr := s.updates.RollbackFailedUpdate(ctx, projectID, projectRoot, original.Path, proj.Path, rollbackFiles, renameJournal != nil, updateErr)
		s.finishRevision(ctx, pending, original.Path)
		return nil, rollbackErr
	}
	s.finishRevision(ctx, pending, "")
	s.recordProjectUpdate(ctx, proj, files, user)
	return proj, nil
}

func (s *ProjectService) validateProjectRename(ctx context.Context, proj *database.Project, projectRoot, newName string) error {
	if proj.Status != ProjectStatusStopped && proj.Status != ProjectStatusUnknown {
		return fmt.Errorf("project must be stopped before renaming (current status: %s)", proj.Status)
	}
	if filepath.Clean(proj.Path) == filepath.Join(projectRoot, projects.SanitizeProjectName(newName)) {
		return nil
	}
	return s.soleDirectory(ctx, types.Project{
		ID:   proj.ID,
		Name: proj.Name,
		Path: proj.Path,
	})
}

func (s *ProjectService) recordProjectUpdate(ctx context.Context, proj *database.Project, files projectsync.ProjectFilesUpdate, user types.Actor) {
	if files.ComposeContent != nil || files.OverrideContent != nil {
		env := s.newProjectMetadataEnv(ctx, []database.Project{*proj})
		s.refreshComposeProjectName(ctx, proj, env)
		s.refreshProjectImageRefs(ctx, proj, env)
		if reconcileErr := s.reconcileComposeTagsForProject(ctx, proj, types.ComposeIdentity{}, env); reconcileErr != nil {
			slog.WarnContext(ctx, "failed to reconcile Compose project tags after project content update", "projectId", proj.ID, "error", reconcileErr)
		}
		if countsErr := s.updateProjectStatusAndCounts(ctx, proj.ID, kit.None[string]()); countsErr != nil {
			slog.WarnContext(ctx, "failed to update service counts after project content update", "projectId", proj.ID, "error", countsErr)
		}
	}
	metadata := database.JSON{"action": "update", "projectID": proj.ID, "projectName": proj.Name}
	if files.ComposeContent != nil {
		metadata["composeUpdated"] = true
	}
	if files.EnvContent != nil {
		metadata["envUpdated"] = true
	}
	if files.OverrideContent != nil {
		metadata["overrideUpdated"] = true
	}
	s.logProjectEvent(ctx, eventInternal.EventTypeProjectUpdate, proj.ID, proj.Name, user, metadata, "could not log project update action")
	if files.ComposeContent != nil || files.EnvContent != nil || files.OverrideContent != nil {
		s.FilesChanged.Publish(proj.ID)
	}

	slog.InfoContext(ctx, "project updated", "projectId", proj.ID, "name", proj.Name)
}

func (s *ProjectService) applyProjectUpdate(
	ctx context.Context,
	proj *database.Project,
	newName string,
	files projectsync.ProjectFilesUpdate,
	volumeMigration types.VolumeMigration,
	renameJournal *types.ProjectRenameJournal,
) (err error) {
	projectRoot := files.ProjectRoot
	volumeMigrationApplied := false
	defer func() {
		if err != nil && volumeMigrationApplied {
			rollbackCtx, cancelRollback := context.WithTimeout(context.WithoutCancel(ctx), timeouts.DefaultDockerAPI)
			defer cancelRollback()
			if rollbackErr := volumeMigration.Rollback(rollbackCtx); rollbackErr != nil {
				err = errors.Join(err, fmt.Errorf("failed to rollback project volume rename: %w", rollbackErr))
			}
		}
	}()

	// Copy volumes before moving the project directory so the on-disk path and DB row stay consistent while large copies run.
	if migrationErr := projects.ApplyRenameVolumeMigration(ctx, s.updates.Operations(), volumeMigration, renameJournal, &volumeMigrationApplied); migrationErr != nil {
		return migrationErr
	}

	// A rename moves a stopped project's directory to its sanitized new name under the projects directory.
	renamed := newName != "" && proj.Name != newName
	if renamed {
		newDirName := projects.SanitizeProjectName(newName)
		targetPath := filepath.Clean(filepath.Join(projectRoot, newDirName))
		if filepath.Clean(proj.Path) != targetPath {
			targetLogical, logicalErr := acfs.Root{Path: projectRoot}.LogicalPath(targetPath)
			if logicalErr != nil {
				return fmt.Errorf("failed to resolve project directory rename target: %w", logicalErr)
			}
			if renameErr := func() error {
				currentLogical, currentErr := acfs.Root{Path: projectRoot}.LogicalPath(filepath.Clean(proj.Path))
				if currentErr == nil {
					return acfs.Root{Path: projectRoot}.Rename(ctx, currentLogical, targetLogical)
				}
				return acfs.Host{}.Rename(ctx, filepath.Clean(proj.Path), targetPath)
			}(); renameErr != nil {
				return fmt.Errorf("failed to rename project directory: %w", renameErr)
			}
		}
		*proj = database.Project{ //exhaustruct:enforce
			ID:                 proj.ID,
			CreatedAt:          proj.CreatedAt,
			UpdatedAt:          proj.UpdatedAt,
			Name:               newName,
			DirName:            &newDirName,
			Path:               kit.Ternary(filepath.Clean(proj.Path) != targetPath, targetPath, proj.Path),
			Status:             proj.Status,
			StatusReason:       proj.StatusReason,
			ServiceCount:       proj.ServiceCount,
			RunningCount:       proj.RunningCount,
			GitOpsManagedBy:    proj.GitOpsManagedBy,
			ComposeProjectName: proj.ComposeProjectName,
			ImageRefsJSON:      proj.ImageRefsJSON,
			BuildImageRefsJSON: proj.BuildImageRefsJSON,
			IsArchived:         proj.IsArchived,
			ArchivedAt:         proj.ArchivedAt,
		}
	}
	var gitSync database.GetGitOpsSyncEnvRow
	if syncID := kit.FromPtr(proj.GitOpsManagedBy); syncID != "" {
		if gitSync, err = s.db.GetGitOpsSyncEnv(ctx, syncID); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("failed to resolve GitOps sync for project %s: %w", proj.ID, err)
		}
	}
	storedSyncEnv := kit.FromPtr(gitSync.EnvContent)
	if persistFilesErr := projectsync.PersistUpdatedProjectFiles(ctx, projectsync.ProjectFilesUpdate{
		ComposeContent:      files.ComposeContent,
		EnvContent:          files.EnvContent,
		OverrideContent:     files.OverrideContent,
		SyncEnvContent:      gitSync.EnvContent,
		AppliedSyncEnv:      gitSync.AppliedEnvContent,
		ProjectPath:         proj.Path,
		ProjectName:         proj.Name,
		ProjectsDirectory:   files.ProjectsDirectory,
		ProjectRoot:         projectRoot,
		ComposeFileName:     kit.Ternary(gitSync.ComposePath == "", "", filepath.Base(gitSync.ComposePath)),
		RestoreOverrideName: files.RestoreOverrideName,
		BeforeEnvWrite:      files.BeforeEnvWrite,
		BeforeComposeWrite:  files.BeforeComposeWrite,
	}); persistFilesErr != nil {
		return persistFilesErr
	}
	commitCtx := context.WithoutCancel(ctx)
	if saveErr := s.db.InTx(commitCtx, func(tx *database.Queries) error {
		now := time.Now().UTC()
		var updateErr error
		if renamed {
			updateErr = tx.RenameProject(commitCtx, database.RenameProjectParams{ //exhaustruct:enforce
				Name:         proj.Name,
				DirName:      proj.DirName,
				Path:         proj.Path,
				Status:       proj.Status,
				StatusReason: proj.StatusReason,
				ServiceCount: proj.ServiceCount,
				RunningCount: proj.RunningCount,
				UpdatedAt:    &now,
				ID:           proj.ID,
			})
		} else {
			updateErr = tx.SetProjectUpdated(commitCtx, database.SetProjectUpdatedParams{UpdatedAt: &now, ID: proj.ID})
		}
		if updateErr != nil {
			return updateErr
		}
		if remaining := kit.FromPtr(gitSync.EnvContent); remaining != storedSyncEnv {
			replaced, syncErr := tx.ReplaceGitOpsSyncEnv(commitCtx, database.ReplaceGitOpsSyncEnvParams{ //exhaustruct:enforce
				EnvContent:         &remaining,
				UpdatedAt:          &now,
				ID:                 kit.FromPtr(proj.GitOpsManagedBy),
				PreviousEnvContent: &storedSyncEnv,
			})
			if syncErr != nil {
				return syncErr
			}
			if replaced == 0 {
				return common.Classify(common.ErrConflict, errors.New("the sync variables changed while the project was being saved; try again"))
			}
		}
		for _, volume := range kit.FromPtr(renameJournal).Volumes {
			if renameErr := volumeInternal.RenameBackupMetadata(commitCtx, s.db, tx, volume.OldName, volume.NewName); renameErr != nil {
				return renameErr
			}
		}
		return ctx.Err()
	}); saveErr != nil {
		return fmt.Errorf("failed to update project: %w", saveErr)
	}
	projects.FinalizeRenameAfterCommit(ctx, s.updates.Operations(), proj.ID, volumeMigration, renameJournal, new(renameJournal != nil))
	return nil
}

func (s *ProjectService) ApplyGitSyncProjectFiles(
	ctx context.Context,
	projectID, composeContent string,
	gitEnvContent, gitOverrideContent *string,
	gitOverrideFileName string,
	gitOpsSync *GitOpsSync,
	user types.Actor,
) (*database.Project, bool, error) {
	proj, unlock, err := s.LockMutableProjectWorkspace(ctx, "apply git sync project files", projectID)
	if err != nil {
		return nil, false, err
	}
	defer unlock()

	projectsDirectory, err := s.GetProjectsDirectory(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("failed to get projects directory: %w", err)
	}
	projectRoot, err := s.ProjectRootDirectory(ctx, proj.Path)
	if err != nil {
		return nil, false, fmt.Errorf("failed to get projects directory: %w", err)
	}
	// A fresh env per read: the sync below can change which compose file resolves.
	beforePath, beforeResolveErr := s.identifyProjectComposeFile(ctx, proj, s.newProjectMetadataEnv(ctx, nil))
	beforeCompose, beforeEnv, beforeOverride, beforeErr := projectContent(ctx, proj.Path, beforePath, beforeResolveErr)

	envUpdate, err := projectsync.PrepareGitSyncEnvUpdate(ctx, proj.Path, gitEnvContent, false)
	if err != nil {
		return nil, false, fmt.Errorf("failed to resolve git env state: %w", err)
	}

	// Deploys only merge an override beside a standard base name, so a custom base would silently drop it.
	if gitOverrideContent != nil {
		if basePath, detectErr := projects.DetectComposeFile(ctx, projectsDirectory, proj.Path); detectErr == nil && !slices.Contains(projects.ComposeFileCandidates, filepath.Base(basePath)) {
			return nil, false, common.Classify(
				common.ErrValidation,
				fmt.Errorf(
					"project compose file %q has a custom name, so the synced override would not be applied; rename it to %s",
					filepath.Base(basePath),
					projects.DefaultComposeFileName,
				),
			)
		}
	}

	if validateComposeContentForUpdateErr := projects.ValidateComposeContentForUpdate(ctx, projects.ValidateComposeRequest{
		ProjectsDirectory: projectsDirectory,
		ProjectPath:       proj.Path,
		ProjectName:       proj.Name,
		ComposeContent:    composeContent,
		EnvContent:        envUpdate.EffectiveContent,
		OverrideContent:   gitOverrideContent,
		OverrideFileName:  gitOverrideFileName,
		Lenient:           true,
	}); validateComposeContentForUpdateErr != nil {
		return nil, false, fmt.Errorf("invalid compose file: %w", validateComposeContentForUpdateErr)
	}

	backup, cleanupBackup, err := projects.BackupProjectDirectory(ctx, projectRoot, proj.Path, ".project-update-backup-*", projects.ProjectUpdateBackupScope{TopLevelFiles: true})
	if err != nil {
		return nil, false, err
	}
	defer cleanupBackup()

	// Env first, so WriteComposeFile targets the base the new .env selects; a pre-save failure restores the backup.
	if applyErr := func() error {
		if envErr := projectsync.PersistGitSyncEnvFiles(ctx, proj.Path, projectRoot, envUpdate); envErr != nil {
			return fmt.Errorf("failed to sync git env files: %w", envErr)
		}
		if composeErr := projects.WriteComposeFile(ctx, projects.ComposeFileWrite{
			ProjectsRoot:       projectRoot,
			GlobalEnvDirectory: projectsDirectory,
			DirPath:            proj.Path,
			Content:            composeContent,
		}); composeErr != nil {
			return fmt.Errorf("failed to save compose file: %w", composeErr)
		}
		if overrideErr := projects.WriteComposeOverrideFile(ctx, projectRoot, proj.Path, gitOverrideContent, gitOverrideFileName); overrideErr != nil {
			return fmt.Errorf("failed to sync git override file: %w", overrideErr)
		}
		if saveErr := s.db.SetProjectUpdated(ctx, database.SetProjectUpdatedParams{UpdatedAt: new(time.Now().UTC()), ID: proj.ID}); saveErr != nil {
			return fmt.Errorf("failed to update project: %w", saveErr)
		}
		return RecordAppliedSyncEnv(ctx, s.db.Queries, gitOpsSync)
	}(); applyErr != nil {
		if restoreErr := projects.RestoreProjectDirectoryBackup(context.WithoutCancel(ctx), projectRoot, proj.Path, backup); restoreErr != nil {
			return nil, false, errors.Join(applyErr, common.Classify(common.ErrProjectRollbackFailed, fmt.Errorf("failed to restore project files after update failure: %w", restoreErr)))
		}
		return nil, false, applyErr
	}

	env := s.newProjectMetadataEnv(ctx, []database.Project{*proj})
	s.refreshComposeProjectName(ctx, proj, env)
	s.refreshProjectImageRefs(ctx, proj, env)
	if reconcileErr := s.reconcileComposeTagsForProject(ctx, proj, types.ComposeIdentity{}, env); reconcileErr != nil {
		slog.WarnContext(ctx, "failed to reconcile Compose project tags after project content update", "projectId", proj.ID, "error", reconcileErr)
	}
	if countsErr := s.updateProjectStatusAndCounts(ctx, proj.ID, kit.None[string]()); countsErr != nil {
		slog.WarnContext(ctx, "failed to update service counts after project content update", "projectId", proj.ID, "error", countsErr)
	}

	// Unreadable content on either side always compares as changed.
	afterPath, afterResolveErr := s.identifyProjectComposeFile(ctx, proj, s.newProjectMetadataEnv(ctx, nil))
	afterCompose, afterEnv, afterOverride, afterErr := projectContent(ctx, proj.Path, afterPath, afterResolveErr)
	if beforeErr != nil || afterErr != nil {
		slog.WarnContext(ctx, "failed to read project content for git sync change detection; treating as changed", "projectId", proj.ID, "error", errors.Join(beforeErr, afterErr))
	}
	contentChanged := beforeErr != nil || afterErr != nil || beforeCompose != afterCompose || projects.EnvContentChanged(beforeEnv, afterEnv) || beforeOverride != afterOverride
	if contentChanged || (gitEnvContent == nil && envUpdate.State.HasGitSource) {
		metadata := database.JSON{
			"action":          "git_sync_update",
			"projectID":       proj.ID,
			"projectName":     proj.Name,
			"composeUpdated":  beforeErr != nil || afterErr != nil || beforeCompose != afterCompose,
			"envUpdated":      beforeErr != nil || afterErr != nil || projects.EnvContentChanged(beforeEnv, afterEnv),
			"overrideUpdated": beforeErr != nil || afterErr != nil || beforeOverride != afterOverride,
		}
		if gitEnvContent == nil && envUpdate.State.HasGitSource {
			metadata["envSourceRemoved"] = true
		}
		s.logProjectEvent(ctx, eventInternal.EventTypeProjectUpdate, proj.ID, proj.Name, user, metadata, "could not log git sync project update action")
	}

	return proj, contentChanged, nil
}

func (s *ProjectService) ensureProjectNameAvailable(ctx context.Context, name, excludeProjectID string) error {
	others, err := s.db.ListProjectIdentities(ctx)
	if err != nil {
		return fmt.Errorf("failed to check existing project names: %w", err)
	}
	others = slices.DeleteFunc(others, func(other database.ListProjectIdentitiesRow) bool { return other.ID == excludeProjectID })
	if _, taken := listing.KnownComposeProjectNames(identityRecords(others))[projects.NormalizeProjectName(name)]; taken {
		return common.Classify(common.ErrProjectWorkspaceConflict, fmt.Errorf("a project named %q already exists", name))
	}
	return nil
}

func (s *ProjectService) prepareProjectRenameVolumeMigration(
	ctx context.Context,
	proj *database.Project,
	newName, projectsDirectory, projectRoot string,
	composeContent, envContent, overrideContent *string,
	updated <-chan struct{},
) (types.VolumeMigration, error) {
	newDirName := projects.SanitizeProjectName(newName)
	if newDirName == "" || strings.Trim(newDirName, "_") == "" {
		return nil, errors.New("invalid project name: results in empty directory name")
	}
	if nameErr := s.ensureProjectNameAvailable(ctx, newName, proj.ID); nameErr != nil {
		return nil, nameErr
	}
	if targetPath := filepath.Clean(filepath.Join(projectRoot, newDirName)); filepath.Clean(proj.Path) != targetPath {
		targetLogical, logicalErr := acfs.Root{Path: projectRoot}.LogicalPath(targetPath)
		if logicalErr != nil {
			return nil, fmt.Errorf("failed to resolve project directory rename target: %w", logicalErr)
		}
		exists, existsErr := acfs.Root{Path: projectRoot}.Exists(ctx, targetLogical)
		if existsErr != nil {
			return nil, fmt.Errorf("failed to check project directory rename target: %w", existsErr)
		}
		if exists {
			return nil, fmt.Errorf("project directory already exists: %s", targetPath)
		}
	}
	target := proj
	if composeContent != nil || envContent != nil || overrideContent != nil {
		previewLogical, err := acfs.Root{Path: projectRoot}.MkdirTemp(ctx, "/", ".project-update-preview-*")
		if err != nil {
			return nil, fmt.Errorf("failed to create project update preview: %w", err)
		}
		previewPath := filepath.Join(projectRoot, filepath.FromSlash(strings.TrimPrefix(previewLogical, "/")))
		defer func() {
			// acfs refuses a cancelled context, so cleanup runs detached or the preview directory leaks.
			cleanupCtx := context.WithoutCancel(ctx)
			if removeErr := (acfs.Root{Path: projectRoot}).RemoveAll(cleanupCtx, previewLogical); removeErr != nil {
				slog.WarnContext(cleanupCtx, "failed to remove project update preview", "path", previewPath, "error", removeErr)
			}
		}()

		if _, copyDirErr := (acfs.Root{Path: proj.Path}).CopyTo(ctx, acfs.Root{Path: previewPath}, acfs.CopyOptions{}); copyDirErr != nil {
			return nil, fmt.Errorf("failed to prepare project update preview: %w", copyDirErr)
		}
		previewProject := database.Project{ //exhaustruct:enforce
			ID:                 proj.ID,
			CreatedAt:          proj.CreatedAt,
			UpdatedAt:          proj.UpdatedAt,
			Name:               proj.Name,
			DirName:            proj.DirName,
			Path:               previewPath,
			Status:             proj.Status,
			StatusReason:       proj.StatusReason,
			ServiceCount:       proj.ServiceCount,
			RunningCount:       proj.RunningCount,
			GitOpsManagedBy:    proj.GitOpsManagedBy,
			ComposeProjectName: proj.ComposeProjectName,
			ImageRefsJSON:      proj.ImageRefsJSON,
			BuildImageRefsJSON: proj.BuildImageRefsJSON,
			IsArchived:         proj.IsArchived,
			ArchivedAt:         proj.ArchivedAt,
		}
		if persistErr := projectsync.PersistUpdatedProjectFiles(ctx, projectsync.ProjectFilesUpdate{
			ComposeContent:    composeContent,
			EnvContent:        envContent,
			OverrideContent:   overrideContent,
			ProjectPath:       previewProject.Path,
			ProjectName:       previewProject.Name,
			ProjectsDirectory: projectsDirectory,
			ProjectRoot:       projectRoot,
		}); persistErr != nil {
			return nil, fmt.Errorf("failed to prepare project update preview: %w", persistErr)
		}
		target = &previewProject
	}

	oldComposeName, newComposeName := projects.NormalizeProjectName(target.Name), projects.NormalizeProjectName(newName)
	if target.Status != ProjectStatusStopped || oldComposeName == "" || newComposeName == "" || oldComposeName == newComposeName {
		return nil, nil
	}

	composeProject, err := s.loadComposeProjectForProject(ctx, target, nil)
	if err != nil {
		if errors.Is(err, common.ErrProjectComposeFileNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to load compose project for volume rename: %w", err)
	}
	sourceVolumeNames := make([]string, 0, len(composeProject.Volumes))
	for key, volume := range composeProject.Volumes {
		if !volume.External && (volume.Name == oldComposeName+"_"+key || volume.Name == newComposeName+"_"+key) {
			sourceVolumeNames = append(sourceVolumeNames, volumes.EngineName(oldComposeName+"_"+key))
		}
	}
	s.VolumeRenaming.Publish(VolumeRenameLease{
		Ctx:   ctx,
		Done:  updated,
		Names: sourceVolumeNames,
	})
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}

	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to Docker for volume rename: %w", err)
	}

	return projects.PlanVolumeMigration(ctx, projects.VolumeMigrationPlanConfig{
		DockerClient:   dockerClient,
		UsageCache:     s.dockerService.VolumeUsage,
		ComposeProject: composeProject,
		OldComposeName: oldComposeName,
		NewComposeName: newComposeName,
		ToolsImage:     s.settingsService.GetSettingsConfig().ToolsImage(),
		PullImage:      s.imageService.PullImage,
	})
}

func (s *ProjectService) UpdateProjectServiceImages(ctx context.Context, projectID string, changes map[string]updater.ServiceImageChange, options ServiceUpdateOptions) error {
	unlock, err := s.LockProject(ctx, "update project service images", projectID)
	if err != nil {
		return err
	}
	tagsSaved := false
	defer s.publishTagSave(projectID, &tagsSaved)
	defer unlock()

	services, err := s.saveProjectServiceImages(ctx, projectID, changes, &options)
	if err != nil {
		return err
	}
	tagsSaved = true
	// The desired source stays on failure so a partially recreated update remains retryable.
	_, err = s.updateProjectServices(ctx, projectID, ServiceUpdateOptions{
		PatchTargets: options.PatchTargets,
		PinnedImages: options.PinnedImages,
		DeferPrune:   options.DeferPrune,
		User:         options.User,
		Services:     services,
	})
	return err
}

func (s *ProjectService) SaveProjectServiceImages(ctx context.Context, projectID string, changes map[string]updater.ServiceImageChange) ([]string, error) {
	unlock, err := s.LockProject(ctx, "save project service images", projectID)
	if err != nil {
		return nil, err
	}
	tagsSaved := false
	defer s.publishTagSave(projectID, &tagsSaved)
	defer unlock()
	services, err := s.saveProjectServiceImages(ctx, projectID, changes, nil)
	tagsSaved = err == nil
	return services, err
}

func (o ServiceUpdateOptions) servicesAfterTagSave(changed []string) []string {
	if !o.DiscoverTags {
		return changed
	}
	if len(o.Services) == 0 {
		return nil
	}
	return slices.Compact(slices.Sorted(slices.Values(slices.Concat(o.Services, changed))))
}

func (s *ProjectService) saveProjectServiceImages(ctx context.Context, projectID string, changes map[string]updater.ServiceImageChange, deploy *ServiceUpdateOptions) ([]string, error) {
	if len(changes) == 0 {
		return nil, errors.New("service image changes are required")
	}
	proj, err := s.getMutableProject(ctx, projectID)
	if err != nil {
		return nil, err
	}
	gitOwnedSync, err := s.gitOwnedProjectSync(ctx, proj)
	if err != nil {
		return nil, err
	}
	if gitOwnedSync != nil {
		return nil, errors.New("tag updates cannot edit a GitOps-managed project; update image tags in the source repository")
	}
	ctx = s.newProjectMetadataEnv(ctx, []database.Project{*proj}).withGitCommit(ctx, proj)
	// Selecting the changed services keeps profile-gated ones active.
	options := kit.FromPtr(deploy)
	selected := options.servicesAfterTagSave(slices.Collect(maps.Keys(changes)))
	effective, err := s.loadComposeProjectForProject(ctx, proj, nil, selected...)
	if err != nil {
		return nil, fmt.Errorf("load project for tag update: %w", err)
	}
	var pending *pendingRevision
	services, err := s.updates.ApplyImageChanges(ctx, update.ImageChangeRequest{
		ProjectPath:  proj.Path,
		Effective:    effective,
		Changes:      changes,
		PinnedImages: options.PinnedImages,
		BeforeWrite: func(model *composeTypes.Project, services []string, content []byte) error {
			// Save-only system upgrades do not recreate services here.
			if deploy != nil {
				services = options.servicesAfterTagSave(services)
				running, stopped := s.deployment.NamespaceDependents(ctx, model, services)
				if _, scopeErr := s.checkUpdateScope(ctx, projectID, model, ServiceUpdateOptions{
					Services:     services,
					PatchTargets: options.PatchTargets,
				}, slices.Concat(running, stopped)); scopeErr != nil {
					return scopeErr
				}
			}
			if content == nil {
				return nil
			}
			dir, dirErr := s.GetProjectsDirectory(ctx)
			if dirErr != nil {
				return dirErr
			}
			actor, _ := handlerutil.CurrentUserFromContext(ctx)
			var captureErr error
			pending, captureErr = s.captureRevision(ctx, revisionRequest{
				project:   proj,
				directory: dir,
				edit:      types.ProjectEdit{ComposeContent: new(string(content))},
				actor:     cmp.Or(kit.FromPtr(actor).Username, options.User.Username),
				source:    "image_update",
			})
			return captureErr
		},
	})
	s.finishRevision(ctx, pending, kit.Ternary(err != nil, proj.Path, ""))
	if err != nil {
		return nil, err
	}
	s.invalidateProjectCaches(projectID)
	return services, nil
}

// Compose expands a restart to include namespace dependents and their dependencies.
func (s *ProjectService) checkUpdateScope(ctx context.Context, projectID string, model *composeTypes.Project, options ServiceUpdateOptions, dependents []string) ([]mobyContainer.Summary, error) {
	scope, err := projects.SelectServices(model, slices.Concat(options.Services, dependents))
	if err != nil {
		return nil, err
	}
	containers, err := s.deploymentContainers(ctx, types.ProjectRecord{Name: model.Name}, scope.Services)
	if err != nil || options.PatchTargets == nil {
		return containers, err
	}
	return containers, s.checkPatchScope(ctx, projectID, scope, options, containers)
}

func (s *ProjectService) checkPatchScope(ctx context.Context, projectID string, scope *composeTypes.Project, options ServiceUpdateOptions, containers []mobyContainer.Summary) error {
	seen := make(map[string]bool)
	selected := projects.NormalizeBuildSelections(options.Services)
	for _, container := range containers {
		name := docker.ComposeServiceLabel(container.Labels)
		service, included := scope.Services[name]
		if !included {
			continue
		}
		seen[name] = true
		workload := scope.Name + "/" + name
		if projects.ServiceSelected(selected, name) {
			if options.PatchTargets[container.ID] != workload {
				return fmt.Errorf("container %s was not approved for patching %s", container.ID, workload)
			}
			if options.PinnedImages != nil {
				if imageErr := s.imageService.RequireLocalImage(ctx, service.Image, options.PinnedImages[refs.NormalizeImageUpdateRef(service.Image)]); imageErr != nil {
					return fmt.Errorf("image for %s no longer matches the approved patch: %w", workload, imageErr)
				}
			}
			continue
		}
		_, imageName, _ := projects.PrepareDeployServiceConfig(projectID, scope.Name, name, service)
		if imageErr := s.imageService.RequireLocalImage(ctx, imageName, container.ImageID); imageErr != nil {
			return fmt.Errorf("cannot recreate %s without an unapproved image change: %w", workload, imageErr)
		}
	}
	for name := range scope.Services {
		if !seen[name] {
			return fmt.Errorf("cannot verify the current image of %s/%s for patch deployment", scope.Name, name)
		}
	}
	return nil
}

func (s *ProjectService) resolveServiceImageEnv(ctx context.Context, projectPath string, effective *composeTypes.Project, values map[string]string) (*composeTypes.Project, string, error) {
	env := s.newProjectMetadataEnv(ctx, nil)
	if env.projectsDirectoryErr != nil {
		return nil, "", env.projectsDirectoryErr
	}
	projectsDirectory := env.projectsDirectory
	if readableErr := update.EnsureProjectEnvReadable(ctx, projectsDirectory, projectPath); readableErr != nil {
		return nil, "", readableErr
	}
	current, _, err := projectEnvDetails(ctx, projectPath)
	if err != nil {
		return nil, "", err
	}
	currentEnv, err := projects.BuildValidationEnvironment(ctx, projectsDirectory, projectPath, &current)
	if err != nil {
		return nil, "", fmt.Errorf("check project .env: %w", err)
	}
	globalEnv, err := projects.BuildGlobalValidationEnvironment(ctx, projectsDirectory, projectPath)
	if err != nil {
		return nil, "", fmt.Errorf("check project .env: %w", err)
	}
	names := slices.Sorted(maps.Keys(values))
	var overrides strings.Builder
	for _, name := range names {
		overrides.WriteString(name + "=" + values[name] + "\n")
	}
	candidate, err := projects.BuildEffectiveEnvContent(current, overrides.String(), globalEnv)
	if err != nil {
		return nil, "", fmt.Errorf("update project .env: %w", err)
	}
	runtimeEnv, err := projects.BuildValidationEnvironment(ctx, projectsDirectory, projectPath, &candidate)
	if err != nil {
		return nil, "", fmt.Errorf("check project .env: %w", err)
	}
	for _, name := range names {
		if runtimeEnv[name] != values[name] {
			return nil, "", fmt.Errorf("cannot set %s in the project .env: COMPOSE_ENV_FILES or COMPOSE_DISABLE_ENV_FILE overrides it; update %s where it is set", name, name)
		}
	}
	if !slices.Equal(projects.ComposeFileEntriesFromEnv(runtimeEnv), projects.ComposeFileEntriesFromEnv(currentEnv)) {
		return nil, "", fmt.Errorf("cannot set %s in the project .env: COMPOSE_FILE depends on it and would select a different Compose file; update the project manually", strings.Join(names, ", "))
	}
	updated, err := projects.LoadComposeProject(ctx, projects.LoadOptions{
		PathMapper:        env.pathMapper(),
		EnvOverride:       runtimeEnv,
		ComposeFile:       effective.ComposeFiles[0],
		ProjectName:       effective.Name,
		ProjectsDirectory: env.projectsDirectory,
		AutoInjectEnv:     env.autoInjectEnv,
	})
	if err != nil {
		return nil, "", fmt.Errorf("load project with the updated .env: %w", err)
	}
	return updated, candidate, nil
}

func (s *ProjectService) persistServiceImageEnv(ctx context.Context, projectPath, content string) error {
	projectsDirectory, err := s.GetProjectsDirectory(ctx)
	if err != nil {
		return err
	}
	current, _, err := projectEnvDetails(ctx, projectPath)
	if err != nil {
		return err
	}
	if content == current {
		return nil
	}
	return projectsync.PersistUpdatedProjectFiles(ctx, projectsync.ProjectFilesUpdate{
		ProjectPath: projectPath,
		ProjectRoot: projectsDirectory,
		EnvContent:  &content,
	})
}

func (s *ProjectService) GetProjectWorkspace(ctx context.Context, projectID, folderPath string) (*types.Workspace, error) {
	if _, external := discoveredProjectName(projectID); external {
		return nil, common.ErrProjectExternal
	}
	proj, err := s.GetProjectFromDatabaseByID(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if ensureProjectPathUnderRootErr := s.EnsureProjectPathUnderRoot(ctx, proj); ensureProjectPathUnderRootErr != nil {
		return nil, ensureProjectPathUnderRootErr
	}
	ownedPaths, ownedErr := s.gitOpsOwnedWorkspacePaths(ctx, proj)
	return s.workspace.Read(ctx, proj.Path, s.workspaceComposeFileName(ctx, proj), folderPath, kit.Ternary(ownedErr == nil, ownedPaths, nil))
}

func (s *ProjectService) GetProjectWorkspaceFile(ctx context.Context, projectID, relativePath string) (*types.WorkspaceFileContent, error) {
	if _, external := discoveredProjectName(projectID); external {
		return nil, common.ErrProjectExternal
	}
	proj, err := s.GetProjectFromDatabaseByID(ctx, projectID)
	if err != nil {
		return nil, err
	}
	ownedPaths, ownedErr := s.gitOpsOwnedWorkspacePaths(ctx, proj)
	return s.workspace.File(ctx, proj.Path, s.workspaceComposeFileName(ctx, proj), relativePath, kit.Ternary(ownedErr == nil, ownedPaths, nil))
}

func (s *ProjectService) DownloadProjectWorkspaceFile(ctx context.Context, projectID, relativePath string) (io.ReadCloser, int64, string, error) {
	if _, external := discoveredProjectName(projectID); external {
		return nil, 0, "", common.ErrProjectExternal
	}
	proj, err := s.GetProjectFromDatabaseByID(ctx, projectID)
	if err != nil {
		return nil, 0, "", err
	}
	return s.workspace.Download(ctx, proj.Path, s.workspaceComposeFileName(ctx, proj), relativePath)
}

func (s *ProjectService) UpdateProjectWorkspace(
	ctx context.Context,
	projectID string,
	manifest types.ProjectWorkspaceUpdateManifest,
	uploads map[int][]byte,
	user types.Actor,
) error {
	if count := len(manifest.FileChanges); count == 0 || count > 500 {
		return common.Classify(common.ErrProjectWorkspaceBadRequest, errors.New("fileChanges must contain between 1 and 500 changes"))
	}
	unlock, err := s.LockProject(ctx, "update project workspace", projectID)
	if err != nil {
		return err
	}
	defer unlock()

	proj, err := s.getMutableProject(ctx, projectID)
	if err != nil {
		return err
	}
	// Only GitOps-owned paths are locked; the rest is an operator overlay that stays editable (#3634).
	ownedPaths, err := s.gitOpsOwnedWorkspacePaths(ctx, proj)
	if err != nil {
		return err
	}
	if validateWorkspaceChangesAgainstGitOpsErr := workspace.ValidateWorkspaceChangesAgainstGitOps(manifest.FileChanges, ownedPaths); validateWorkspaceChangesAgainstGitOpsErr != nil {
		return validateWorkspaceChangesAgainstGitOpsErr
	}
	if ensureProjectPathUnderRootErr := s.EnsureProjectPathUnderRoot(ctx, proj); ensureProjectPathUnderRootErr != nil {
		return ensureProjectPathUnderRootErr
	}

	projectsDirectory, err := s.GetProjectsDirectory(ctx)
	if err != nil {
		return err
	}
	if ensureProjectEnvReadableErr := update.EnsureProjectEnvReadable(ctx, projectsDirectory, proj.Path); ensureProjectEnvReadableErr != nil {
		return ensureProjectEnvReadableErr
	}
	projectRoot, err := s.ProjectRootDirectory(ctx, proj.Path)
	if err != nil {
		return err
	}
	if filepath.Clean(projectRoot) == filepath.Clean(proj.Path) {
		return common.Classify(common.ErrValidation, errors.New("project files cannot be changed directly in the projects directory"))
	}
	if applyErr := s.workspace.Apply(ctx, proj.Path, s.workspaceComposeFileName(ctx, proj), manifest, uploads); applyErr != nil {
		return applyErr
	}

	s.refreshProjectImageRefs(ctx, proj, nil)
	if updateProjectStatusandCountsErr := s.updateProjectStatusAndCounts(ctx, proj.ID, kit.None[string]()); updateProjectStatusandCountsErr != nil {
		return fmt.Errorf("refresh project after workspace update: %w", updateProjectStatusandCountsErr)
	}
	s.logProjectEvent(ctx, eventInternal.EventTypeProjectUpdate, proj.ID, proj.Name, user, database.JSON{
		"action":          "update_project_workspace",
		"fileChangeCount": len(manifest.FileChanges),
	}, "could not log project workspace update")
	s.FilesChanged.Publish(proj.ID)
	return nil
}

func (s *ProjectService) workspaceComposeFileName(ctx context.Context, proj *database.Project) string {
	if composeFile, err := s.ResolveProjectComposeFile(ctx, proj); err == nil {
		return filepath.Base(composeFile)
	}
	return projects.DefaultComposeFileName
}

// gitOwnedProjectSync returns the live GitOps sync when Git owns the project files,
// or nil without one (including a stale gitops_managed_by marker or a bidirectional sync).
func (s *ProjectService) gitOwnedProjectSync(ctx context.Context, proj *database.Project) (*database.GitOpsSync, error) {
	if strings.TrimSpace(kit.FromPtr(proj.GitOpsManagedBy)) == "" {
		return nil, nil
	}
	syncRecord, err := s.db.GetProjectGitOpsSync(ctx, &proj.ID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("load gitops sync for project: %w", err)
	case syncRecord.Mode == types.GitOpsSyncModeBidirectional:
		return nil, nil
	}
	return &syncRecord, nil
}

// gitOpsOwnedWorkspacePaths returns nil without a live sync, including a stale gitops_managed_by marker.
func (s *ProjectService) gitOpsOwnedWorkspacePaths(ctx context.Context, proj *database.Project) (map[string]struct{}, error) {
	syncRecord, err := s.gitOwnedProjectSync(ctx, proj)
	if err != nil || syncRecord == nil {
		return nil, err
	}
	return workspace.OwnedPaths(syncRecord.SyncedFiles, syncRecord.ComposePath)
}

func (s *ProjectService) projectServices(ctx context.Context, projectID string) ([]types.ProjectRuntimeService, error) {
	projectFromDb, err := s.GetProjectFromDatabaseByID(ctx, projectID)
	if err != nil {
		return nil, err
	}
	return s.projectRuntimeServices(ctx, projectFromDb, nil)
}

// projectRuntimeServices resolves request-scoped inputs per call when env is nil.
func (s *ProjectService) projectRuntimeServices(ctx context.Context, projectFromDb *database.Project, env *projectMetadataEnv) ([]types.ProjectRuntimeService, error) {
	containers, listErr := s.details.ComposeContainers(ctx)
	matched := listing.IndexComposeContainers(containers).ProjectContainers(projectRecord(*projectFromDb))
	composeProject, derr := s.getCachedComposeProject(ctx, projectFromDb, env)
	if errors.Is(derr, common.ErrProjectEnvUnreadable) || (derr != nil && len(matched) > 0) {
		// The Compose file cannot be loaded, so derive services from labeled containers.
		if listErr != nil {
			return nil, listErr
		}
		meta := s.ProjectMetadata(ctx, *projectFromDb, env)
		currentContainerID, currentContainerErr := cgroup.CurrentContainerID()
		services := make([]types.ProjectRuntimeService, 0, len(matched))
		for _, c := range matched {
			services = append(services, listing.RuntimeServiceFromContainer(IconCatalogForContext(ctx), c, meta, currentContainerID, currentContainerErr))
		}
		return services, nil
	}
	if derr != nil {
		return []types.ProjectRuntimeService{}, fmt.Errorf("failed to load compose project in %s: %w", projectFromDb.Path, derr)
	}
	if listErr != nil {
		slog.WarnContext(ctx, "failed to list containers for project image identity", "projectName", composeProject.Name, "error", listErr)
	}

	return s.details.ComposeServices(ctx, composeProject, matched, s.ProjectMetadata(ctx, *projectFromDb, env), IconCatalogForContext(ctx))
}

func (s *ProjectService) StreamProjectLogs(ctx context.Context, projectID string, logsChan chan<- string, opts types.LogStreamOptions) error {
	dockerHost, err := s.dockerService.DockerHost()
	if err != nil {
		return err
	}
	if projectName, external := discoveredProjectName(projectID); external {
		if _, findErr := s.discoveredProjectContainers(ctx, projectName); findErr != nil {
			return findErr
		}
		return projectdetails.Logs(ctx, dockerHost, projectName, logsChan, opts)
	}
	proj, err := s.GetProjectFromDatabaseByID(ctx, projectID)
	if err != nil {
		return err
	}
	containers, listErr := s.details.ComposeContainers(ctx)
	if listErr != nil {
		slog.WarnContext(ctx, "failed to list containers for project log stream", "projectId", projectID, "error", listErr)
	}
	matched := listing.IndexComposeContainers(containers).ProjectContainers(projectRecord(*proj))
	return projectdetails.Logs(ctx, dockerHost, projectdetails.RuntimeProjectName(proj.Name, matched), logsChan, opts)
}

func (s *ProjectService) GetProjectStatusCounts(ctx context.Context) (types.ProjectStatusCounts, error) {
	allowedIDs := middleware.AllowedProjectIDs(ctx, types.LocalDockerEnvironmentID, authz.PermProjectsList)
	if allowedIDs != nil && len(allowedIDs) == 0 {
		return types.ProjectStatusCounts{}, nil
	}
	projectsList, err := s.db.ListAllProjects(ctx, allowedIDs)
	if err != nil {
		return types.ProjectStatusCounts{}, fmt.Errorf("failed to list projects: %w", err)
	}
	snapshot := s.listing.Snapshot(ctx)
	if snapshot.Err != nil {
		return types.ProjectStatusCounts{}, fmt.Errorf("failed to list containers for project update count: %w", snapshot.Err)
	}
	allowedCompose, unrestricted, err := middleware.AllowedComposeProjects(ctx, s.db, s.dockerService.ListContainers, types.LocalDockerEnvironmentID, authz.PermProjectsList)
	if err != nil {
		return types.ProjectStatusCounts{}, err
	}
	containers := make([]mobyContainer.Summary, 0, len(snapshot.Containers))
	for _, c := range snapshot.Containers {
		if _, allowed := allowedCompose[strings.ToLower(docker.ComposeProjectLabel(c.Labels))]; unrestricted || allowed {
			containers = append(containers, c)
		}
	}
	updates := s.CountProjectsWithPendingUpdates(ctx, containers, projectsList)
	counts := listing.StatusCounts(projectRecords(projectsList), snapshot)
	if allowedIDs == nil {
		known := listing.KnownTrackedComposeProjects(projectRecords(projectsList), snapshot.ContainerIndex)
		discovered := listing.DiscoveredRows(snapshot, known, IconCatalogForContext(ctx))
		counts = listing.AddDiscoveredStatusCounts(counts, discovered)
	}
	return types.ProjectStatusCounts{
		RunningProjects:  counts.RunningProjects,
		StoppedProjects:  counts.StoppedProjects,
		TotalProjects:    counts.TotalProjects,
		ArchivedProjects: counts.ArchivedProjects,
		UpdatesAvailable: updates,
	}, nil
}

func (s *ProjectService) AggregateProjects(ctx context.Context, params pagination.QueryParams) (types.Paginated[types.Project], error) {
	byID := func(a, b types.Project) int { return strings.Compare(a.ID, b.ID) }
	listConfig := listing.PaginationConfig()
	result, err := handlerutil.AggregatePaginated(ctx, pagination.Config[types.Project]{
		SearchAccessors: listConfig.SearchAccessors,
		SortBindings:    append([]pagination.SortBinding[types.Project]{{Key: "id", Fn: byID, DescFn: byID}}, listConfig.SortBindings...),
		FilterAccessors: listConfig.FilterAccessors,
	}, params)
	if err != nil {
		return types.Paginated[types.Project]{}, fmt.Errorf("collect environment projects: %w", err)
	}
	return result, nil
}

func (s *ProjectService) AggregateProjectCounts(ctx context.Context) (types.ApiResponse[types.ProjectStatusCounts], error) {
	response, err := httpx.CollectEnvironmentData(ctx, nil, func(environments []types.EnvironmentData[types.ProjectStatusCounts]) types.ProjectStatusCounts {
		var counts types.ProjectStatusCounts
		for _, environment := range environments {
			counts = types.ProjectStatusCounts{
				RunningProjects:  counts.RunningProjects + environment.Data.RunningProjects,
				StoppedProjects:  counts.StoppedProjects + environment.Data.StoppedProjects,
				TotalProjects:    counts.TotalProjects + environment.Data.TotalProjects,
				ArchivedProjects: counts.ArchivedProjects + environment.Data.ArchivedProjects,
				UpdatesAvailable: counts.UpdatesAvailable + environment.Data.UpdatesAvailable,
			}
		}
		return counts
	})
	if err != nil {
		return types.ApiResponse[types.ProjectStatusCounts]{}, fmt.Errorf("collect environment project counts: %w", err)
	}
	return response, nil
}

func (s *ProjectService) AggregateProjectTags(ctx context.Context) (types.ApiResponse[[]types.ProjectTagOption], error) {
	collection, err := httpx.CollectEnvironments[types.ApiResponse[[]types.ProjectTagOption]](ctx, nil)
	if err != nil {
		return types.ApiResponse[[]types.ProjectTagOption]{}, fmt.Errorf("collect environment project tags: %w", err)
	}
	options := make([]types.ProjectTagOption, 0)
	for _, result := range collection.Results {
		for _, option := range result.Value.Data {
			if !slices.ContainsFunc(options, func(existing types.ProjectTagOption) bool { return existing.Name == option.Name }) {
				options = append(options, option)
			}
		}
	}
	slices.SortStableFunc(options, func(a, b types.ProjectTagOption) int { return strings.Compare(a.Name, b.Name) })
	return types.ApiResponse[[]types.ProjectTagOption]{Success: true, Data: options, FailedEnvironments: collection.Failures}, nil
}

func (s *ProjectService) GetProjectTags(ctx context.Context, projectID string) ([]types.ProjectTag, error) {
	rows, err := s.db.ListProjectTags(ctx, []string{projectID})
	if err != nil {
		return nil, fmt.Errorf("load project tags: %w", err)
	}
	return tags.Group(rows)[projectID], nil
}

func (s *ProjectService) ListProjectTagOptions(ctx context.Context) ([]types.ProjectTagOption, error) {
	allowedIDs := middleware.AllowedProjectIDs(ctx, types.LocalDockerEnvironmentID, authz.PermProjectsList)
	if allowedIDs != nil && len(allowedIDs) == 0 {
		return []types.ProjectTagOption{}, nil
	}
	rows, err := s.db.ListProjectTagOptions(ctx, allowedIDs)
	if err != nil {
		return nil, fmt.Errorf("list project tag options: %w", err)
	}
	// Rows are ordered by name with the UI source first, so each name's first row wins.
	options := make([]types.ProjectTagOption, 0)
	for _, row := range rows {
		if len(options) == 0 || options[len(options)-1].Name != row.Name {
			options = append(options, types.ProjectTagOption{Name: row.Name, Color: types.ProjectTagColor(row.Color)})
		}
	}
	return options, nil
}

func (s *ProjectService) ListProjectReferences(ctx context.Context) ([]types.ProjectReference, error) {
	allowedIDs := middleware.AllowedProjectIDs(ctx, types.LocalDockerEnvironmentID, authz.PermProjectsList)
	if allowedIDs != nil && len(allowedIDs) == 0 {
		return []types.ProjectReference{}, nil
	}
	rows, err := s.db.ListProjectReferences(ctx, allowedIDs)
	if err != nil {
		return nil, fmt.Errorf("list project references: %w", err)
	}
	references := make([]types.ProjectReference, len(rows))
	for i, row := range rows {
		references[i] = types.ProjectReference(row)
	}
	return references, nil
}

func (s *ProjectService) UpdateProjectTag(ctx context.Context, projectID string, tagUpdate ProjectTagUpdate, user types.Actor) ([]types.ProjectTag, error) {
	if _, external := discoveredProjectName(projectID); external {
		return nil, common.ErrProjectExternal
	}
	normalized, normalizedColor, err := tags.NormalizeUpdate(tagUpdate.Name, tagUpdate.Color, tagUpdate.Attached)
	if err != nil {
		return nil, err
	}

	var projectModel database.Project
	err = s.db.InTx(ctx, func(tx *database.Queries) error {
		var findProjectErr error
		if projectModel, findProjectErr = tx.GetProjectForUpdate(ctx, projectID); findProjectErr != nil {
			return fmt.Errorf("find project for tag update: %w", findProjectErr)
		}
		return tags.ApplyUpdate(ctx, tx, projectID, tags.TagUpdate{
			Name:     normalized,
			Color:    normalizedColor,
			Attached: tagUpdate.Attached,
		})
	})
	if err != nil {
		return nil, err
	}

	metadata := database.JSON{"action": "update_tags", "projectID": projectID, "projectName": projectModel.Name, "tag": normalized, "attached": tagUpdate.Attached}
	s.logProjectEvent(ctx, eventInternal.EventTypeProjectUpdate, projectID, projectModel.Name, user, metadata, "could not log project tag update")
	return s.GetProjectTags(ctx, projectID)
}

func (s *ProjectService) reconcileComposeProjectTags(ctx context.Context, projectID string, composeTags []types.ProjectTagOption) error {
	normalized, err := tags.NormalizeComposeProjectTags(composeTags)
	if err != nil {
		return err
	}
	return s.db.InTx(ctx, func(tx *database.Queries) error {
		if _, findProjectErr := tx.LockProject(ctx, projectID); findProjectErr != nil {
			return fmt.Errorf("find project for Compose tag reconciliation: %w", findProjectErr)
		}
		return tags.ReplaceCompose(ctx, tx, projectID, normalized)
	})
}
