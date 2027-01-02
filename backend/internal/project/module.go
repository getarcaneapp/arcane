package project

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	mobyContainer "github.com/moby/moby/api/types/container"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	backupInternal "getarcane.dev/arcane/v3/internal/backup"
	destinationInternal "getarcane.dev/arcane/v3/internal/destination"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	"getarcane.dev/arcane/v3/internal/middleware"
	projectbackup "getarcane.dev/arcane/v3/internal/project/children/backup"
	"getarcane.dev/arcane/v3/internal/project/children/bundle"
	"getarcane.dev/arcane/v3/internal/project/children/failover"
	"getarcane.dev/arcane/v3/internal/project/children/listing"
	"getarcane.dev/arcane/v3/internal/project/children/transfer"
	"getarcane.dev/arcane/v3/internal/scheduler/flow"
	"getarcane.dev/arcane/v3/internal/scheduler/runs"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/types/v3"
)

type (
	Module struct {
		service              *ProjectService
		activity             *activityInternal.ActivityService
		transfer             *transfer.Service
		failover             *failover.Service
		backups              *projectbackup.Service
		bundles              *bundle.Service
		prepareVolumeRemoval func(ctx context.Context, names []string) (func(), error)
	}

	ModuleParams struct {
		Service          *ProjectService
		Activity         *activityInternal.ActivityService
		Transfer         TransferDependencies
		Backups          BackupDependencies
		StopVolumeHelper func(ctx context.Context, volumeName string) error
	}

	BackupDependencies struct {
		Ctx                context.Context
		Scheduler          types.DynamicScheduler
		Admission          *runs.Admission
		Environments       *environmentInternal.EnvironmentService
		Engine             *backupInternal.Engine
		Repository         *backupInternal.VolumeRepository
		Policies           *backupInternal.Policies
		Containers         *backupInternal.Containers
		RemoteDestinations *destinationInternal.RemoteDestinationService
		LockVolumes        func(ctx context.Context, names []string) (func(), error)
	}
)

func New(p ModuleParams) *Module {
	base := localTransferEnvironment{
		projects: p.Service,
		deps:     p.Transfer,
	}
	backups := projectbackup.NewService(projectbackup.Dependencies{
		DB:                 p.Service.db,
		Docker:             p.Service.dockerService,
		Engine:             p.Backups.Engine,
		Repository:         p.Backups.Repository,
		Policies:           p.Backups.Policies,
		RemoteDestinations: p.Backups.RemoteDestinations,
		Settings:           p.Service.settingsService,
		PullImage:          p.Service.imageService.PullImage,
		LockVolumes:        p.Backups.LockVolumes,
		Project:            p.Service.GetProjectDetails,
		StopProject:        p.Service.stopProject,
		Containers:         p.Backups.Containers,
		Volume:             base.Volume,
		BackupStore:        p.Backups.Repository.StorageVolume,
		LockProject:        p.Service.LockProject,
		SoleDirectory:      p.Service.soleDirectory,
		RunsArcane: func(ctx context.Context, projectID string) (bool, error) {
			proj, err := p.Service.GetProjectFromDatabaseByID(ctx, projectID)
			if err != nil {
				return false, err
			}
			containers, listErr := p.Service.projectContainers(ctx, projectRecord(*proj))
			return runsArcane(containers, nil), listErr
		},
		ProjectContainers: func(ctx context.Context, projectID string) ([]mobyContainer.Summary, error) {
			proj, err := p.Service.GetProjectFromDatabaseByID(ctx, projectID)
			if err != nil {
				return nil, err
			}
			containers, err := p.Service.details.ComposeContainers(ctx)
			return listing.IndexComposeContainers(containers).ProjectContainers(projectRecord(*proj)), err
		},
		GitOpsOwned: func(ctx context.Context, projectID string) (bool, error) {
			proj, err := p.Service.GetProjectFromDatabaseByID(ctx, projectID)
			if err != nil {
				return false, err
			}
			owned, err := p.Service.gitOpsOwnedWorkspacePaths(ctx, proj)
			return len(owned) > 0, err
		},
		Deploy:             p.Service.deployProject,
		RewriteComposeName: p.Service.rewriteComposeName,
		ProjectName: func(ctx context.Context, projectID string) (string, error) {
			proj, err := p.Service.GetProjectFromDatabaseByID(ctx, projectID)
			if err != nil {
				return "", err
			}
			return proj.Name, nil
		},
		ListProjects: p.Service.ListProjectReferences,
		SyncProjects: p.Service.SyncProjectsFromFileSystem,
		ProjectRoot:  p.Service.ProjectRootDirectory,
		Projects: func(ctx context.Context) ([]types.ProjectRecord, error) {
			all, err := p.Service.ListAllProjects(ctx)
			if err != nil {
				return nil, err
			}
			return projectRecords(all), nil
		},
		DeleteVolume: base.DeleteVolume,
		Changed:      func() { p.Service.eventService.PublishChange("0", "project") },
		Activities:   p.Activity,
		Config:       p.Service.config,
		Environments: p.Backups.Environments,
		Ctx:          p.Backups.Ctx,
		Scheduler:    p.Backups.Scheduler,
		Admission:    p.Backups.Admission,
	})
	p.Service.Deleted.Subscribe(func(projectID string) { backups.RemovePolicies(p.Backups.Ctx, projectID) })
	prepareVolumeRemoval := func(ctx context.Context, names []string) (func(), error) {
		unlock, err := p.Backups.LockVolumes(ctx, names)
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			if stopErr := p.StopVolumeHelper(ctx, name); stopErr != nil {
				slog.WarnContext(ctx, "could not stop volume browse helper before removing project volumes", "volume", name, "error", stopErr.Error())
			}
		}
		return unlock, nil
	}
	p.Service.VolumeRenaming.Subscribe(func(lease VolumeRenameLease) {
		release, err := prepareVolumeRemoval(lease.Ctx, lease.Names)
		if err != nil {
			slog.WarnContext(lease.Ctx, "could not prepare project volumes for rename", "volumes", lease.Names, "error", err.Error())
			return
		}
		go func() {
			<-lease.Done
			release()
		}()
	})
	bundles := bundle.New(bundle.Dependencies{
		Backups:             backups,
		Docker:              p.Service.dockerService,
		Uploads:             p.Service.uploads,
		BackupStore:         p.Backups.Repository.StorageVolume,
		Project:             base.Project,
		Volume:              base.Volume,
		ComposeProjectInUse: base.ComposeProjectInUse,
		ExportProject:       p.Service.ExportProjectArchive,
		ImportProject: func(ctx context.Context, request types.ImportProjectArchive, user types.Actor) (string, error) {
			imported, err := p.Service.ImportProjectArchive(ctx, request, user)
			if err != nil {
				return "", err
			}
			return imported.ID, nil
		},
		LockProject:    p.Service.LockProject,
		StopProject:    p.Service.stopProject,
		StartProject:   p.Service.startProject,
		DeployProject:  p.Service.deployProject,
		RemoveProject:  p.Service.destroyProject,
		LockVolumes:    p.Backups.LockVolumes,
		ArchiveVolumes: p.Transfer.ArchiveVolumes,
		RestoreVolume:  p.Transfer.RestoreVolume,
		DeleteVolume:   base.DeleteVolume,
		CreateProject: func(ctx context.Context, project bundle.NewProject) (string, error) {
			proj, err := p.Service.importArchive(ctx, CreateProjectOptions{
				Restore:   project.Fill,
				Actor:     project.User,
				Name:      project.Name,
				ID:        project.ID,
				ExactName: true,
			})
			if err != nil {
				return "", err
			}
			return proj.ID, nil
		},
		Activities: p.Activity,
	})
	environments := transfer.Environments{
		Local: localTransferEnvironment{
			projects: p.Service,
			deps:     p.Transfer,
			bundles:  bundles,
		},
		Transport: p.Transfer.Transport,
		Tunnels:   p.Transfer.Tunnels,
	}
	timeout := func() time.Duration {
		return timeouts.GetDuration(p.Service.settingsService.GetSettingsConfig().ProjectTransferTimeout.AsInt(), timeouts.DefaultProjectTransfer)
	}
	return &Module{
		service:  p.Service,
		activity: p.Activity,
		bundles:  bundles,
		failover: failover.New(failover.Dependencies{
			DB:           p.Service.db,
			Environments: p.Backups.Environments,
			Events:       p.Service.eventService,
			Tunnels:      p.Transfer.Tunnels,
			Environment:  environments.Get,
			Timeout:      timeout,
		}),
		transfer: transfer.NewService(transfer.Dependencies{
			Environment:      environments.Get,
			RetargetWebhooks: p.Transfer.RetargetWebhooks,
			CountWebhooks:    p.Transfer.CountWebhooks,
			VolumeSizes:      p.Transfer.VolumeSizes,
			BackupStore:      p.Backups.Repository.StorageVolume,
			Timeout:          timeout,
			Activities:       p.Activity,
			Backups:          p.Transfer.Backups,
		}),
		backups:              backups,
		prepareVolumeRemoval: prepareVolumeRemoval,
	}
}

func (m *Module) Service() *ProjectService {
	if m == nil {
		return nil
	}
	return m.service
}

func (m *Module) RegisterWorkflows(engine *flow.Engine) error {
	return errors.Join(m.transfer.RegisterWorkflows(engine), m.failover.RegisterWorkflows(engine), m.backups.RegisterWorkflows(engine))
}

func (m *Module) ReconcileInterruptedBackups(ctx context.Context, protectedIDs ...string) error {
	return m.backups.ReconcileInterruptedBackups(ctx, protectedIDs...)
}

func (m *Module) RegisterBackupJobsOnStartup(ctx context.Context) {
	m.backups.RegisterJobsOnStartup(ctx)
}

func (m *Module) DiscoverBackupsAfterRestore(ctx context.Context) error {
	return m.backups.DiscoverAfterRestore(ctx)
}

func (m *Module) PruneUnmanagedBackups(ctx context.Context) error {
	return m.backups.PruneUnmanagedBackups(ctx)
}

func (m *Module) Failover() *failover.Service {
	return m.failover
}

func (m *Module) RegisterRoutes(api huma.API, appCtx handlerutil.ActivityAppContext) {
	if m == nil {
		RegisterProjects(api, &ProjectHandler{appCtx: appCtx.Context()})
		transfer.RegisterRoutes(api, transfer.NewHandler(nil))
		failover.RegisterRoutes(api, nil)
		projectbackup.RegisterRoutes(api, projectbackup.NewHandler(nil, appCtx.Context()))
		return
	}
	RegisterProjects(api, &ProjectHandler{
		projectService:       m.service,
		activityService:      m.activity,
		appCtx:               appCtx.Context(),
		bundles:              m.bundles,
		prepareVolumeRemoval: m.prepareVolumeRemoval,
	})
	transfer.RegisterRoutes(api, transfer.NewHandler(m.transfer))
	failover.RegisterRoutes(api, m.failover)
	projectbackup.RegisterRoutes(api, projectbackup.NewHandler(m.backups, appCtx.Context()))
}

func RegisterProjects(api huma.API, h *ProjectHandler) {
	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "get-project-workspace",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/projects/{projectId}/workspace",
		Summary:     "Get project workspace",
		Tags:        []string{"Project Workspace"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermProjectsRead, h.GetProjectWorkspace)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "get-project-workspace-file",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/projects/{projectId}/workspace/file",
		Summary:     "Get project workspace file",
		Tags:        []string{"Project Workspace"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermProjectsRead, h.GetProjectWorkspaceFile)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "download-project-workspace-file",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/projects/{projectId}/workspace/file/download",
		Summary:     "Download project workspace file",
		Tags:        []string{"Project Workspace"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermProjectsRead, h.DownloadProjectWorkspaceFile)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "update-project-workspace",
		Method:      http.MethodPatch,
		Path:        "/agents/{id}/projects/{projectId}/workspace",
		Summary:     "Update project workspace",
		Tags:        []string{"Project Workspace"},
		Security:    handlerutil.DefaultOperationSecurity(),
		RequestBody: handlerutil.WorkspaceMultipartRequestBody("JSON encoded project workspace manifest"),
	}, authz.PermProjectsUpdate, h.UpdateProjectWorkspace)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "list-projects",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/projects",
		Summary:     "List projects",
		Description: "Get a paginated list of Docker Compose projects",
		Tags:        []string{"Projects"},
		Security:    handlerutil.DefaultOperationSecurity(),
		Metadata:    map[string]any{authz.MetaEnvironmentAggregate: true},
	}, authz.PermProjectsList, h.ListProjects)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "get-project-status-counts",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/projects/counts",
		Summary:     "Get project status counts",
		Description: "Get counts of running, stopped, and total projects",
		Tags:        []string{"Projects"},
		Security:    handlerutil.DefaultOperationSecurity(),
		Metadata:    map[string]any{authz.MetaEnvironmentAggregate: true},
	}, authz.PermProjectsList, h.GetProjectStatusCounts)

	middleware.RegisterWithActionPermissions(api, huma.Operation{
		OperationID: "list-project-directories",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/projects/directories",
		Summary:     "List projects directories",
		Description: "Get the configured projects directories and whether each one is available",
		Tags:        []string{"Projects"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, "view", map[string]string{
		"projects": authz.PermProjectsList,
		"settings": authz.PermEnvironmentSettingsRead,
	}, h.ListProjectsDirectories)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "list-project-tags",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/projects/tags",
		Summary:     "List project tags",
		Description: "Get sorted, distinct project tag names",
		Tags:        []string{"Projects"},
		Security:    handlerutil.DefaultOperationSecurity(),
		Metadata:    map[string]any{authz.MetaEnvironmentAggregate: true},
	}, authz.PermProjectsList, h.ListProjectTags)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "list-project-references",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/projects/references",
		Summary:     "List project references",
		Description: "Get the ID and name of every project, including archived projects, without runtime state",
		Tags:        []string{"Projects"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermProjectsList, h.ListProjectReferences)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "update-project-tag",
		Method:      http.MethodPatch,
		Path:        "/agents/{id}/projects/{projectId}/tags",
		Summary:     "Update a project tag",
		Description: "Attach or detach a UI-managed project tag",
		Tags:        []string{"Projects"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermProjectsUpdate, h.UpdateProjectTag)

	middleware.RegisterWithActionPermissions(api, huma.Operation{
		OperationID: "deploy-project",
		Method:      http.MethodPost,
		Path:        "/agents/{id}/projects/{projectId}/deploy",
		Summary:     "Deploy, redeploy, or pull a project",
		Description: "Stream a Docker Compose deploy action: up (docker compose up), redeploy (pull + down + up), or pull (pull all project images). " +
			"The optional deploy options body applies to up and redeploy; pull ignores it.",
		Tags:     []string{"Projects"},
		Security: handlerutil.DefaultOperationSecurity(),
	}, "action", map[string]string{
		"up":       authz.PermProjectsDeploy,
		"redeploy": authz.PermProjectsDeploy,
		"pull":     authz.PermProjectsDeploy,
	}, h.DeployProject)

	middleware.RegisterWithActionPermissions(api, huma.Operation{
		OperationID: "project-action",
		Method:      http.MethodPost,
		Path:        "/agents/{id}/projects/{projectId}",
		Summary:     "Run project action",
		Description: "Bring down, restart, archive, unarchive, or update services of a Docker Compose project. Restart and updateservices accept an optional services list (empty targets all services).",
		Tags:        []string{"Projects"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, "action", map[string]string{
		"down":           authz.PermProjectsDown,
		"restart":        authz.PermProjectsRestart,
		"archive":        authz.PermProjectsArchive,
		"unarchive":      authz.PermProjectsArchive,
		"updateservices": authz.PermProjectsUpdate,
	}, h.RunProjectAction)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "create-project",
		Method:      http.MethodPost,
		Path:        "/agents/{id}/projects",
		Summary:     "Create a project",
		Description: "Create a new Docker Compose project",
		Tags:        []string{"Projects"},
		Security:    handlerutil.DefaultOperationSecurity(),
		RequestBody: &huma.RequestBody{
			Content: map[string]*huma.MediaType{
				"multipart/form-data": {
					Schema: &huma.Schema{
						Type: "object",
						Properties: map[string]*huma.Schema{
							"project":  {Type: "string", Description: "JSON encoded project configuration"},
							"manifest": {Type: "string", Description: "JSON encoded initial project workspace manifest"},
							"files":    {Type: "array", Items: &huma.Schema{Type: "string", Format: "binary"}},
						},
						Required: []string{"project", "manifest"},
					},
				},
			},
		},
	}, authz.PermProjectsCreate, h.CreateProject)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "import-project-archive",
		Method:      http.MethodPost,
		Path:        "/agents/{id}/projects/import",
		Summary:     "Import project archive",
		Description: "Create a project from a complete project-archive upload session holding a project archive or a project bundle. " +
			"A bundle's volumes are restored too, which requires volumes:create and volumes:upload; start deploys the project and requires projects:deploy.",
		Tags:     []string{"Projects"},
		Security: handlerutil.DefaultOperationSecurity(),
		Metadata: map[string]any{authz.MetaPermissionConditions: authz.ProjectImportConditions},
	}, authz.PermProjectsCreate, h.ImportProjectArchive)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "restore-project-backup-as-new",
		Method:      http.MethodPost,
		Path:        "/agents/{id}/projects/{projectId}/backups/{backupId}/restore-as-new",
		Summary:     "Restore project backup as a new project",
		Description: "Create a project from the backup's files and the data of the selected volumes, restored into new volumes; the backed up project is left as it is. " +
			"Requires projects:read, and volumes:create when volumes are restored; start deploys the project and requires projects:deploy.",
		Tags:     []string{"Project Backup"},
		Security: handlerutil.DefaultOperationSecurity(),
		Metadata: map[string]any{authz.MetaPermissionConditions: authz.ProjectImportConditions},
	}, authz.PermProjectsCreate, h.RestoreProjectBackupAsNew)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "get-project-export-options",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/projects/{projectId}/export",
		Summary:     "Get project export options",
		Description: "List the project's volumes, which of them an export includes by default, and whether the project is running",
		Tags:        []string{"Projects"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermProjectsExport, h.GetProjectExportOptions)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "export-project-archive",
		Method:      http.MethodPost,
		Path:        "/agents/{id}/projects/{projectId}/export",
		Summary:     "Export project archive",
		Description: "Package the project's directory as a tar.gz into a complete project-archive upload session. " +
			"With volumes the session holds a project bundle with their data, which requires volumes:backup; stopProject also requires projects:down and projects:deploy.",
		Tags:     []string{"Projects"},
		Security: handlerutil.DefaultOperationSecurity(),
		Metadata: map[string]any{authz.MetaPermissionConditions: authz.ProjectExportConditions},
	}, authz.PermProjectsExport, h.ExportProjectArchive)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "get-project",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/projects/{projectId}",
		Summary:     "Get a project",
		Description: "Get a Docker Compose project by ID",
		Tags:        []string{"Projects"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermProjectsRead, h.GetProject)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "get-project-compose",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/projects/{projectId}/compose",
		Summary:     "Get project compose details",
		Description: "Get compose content, includes, and service configs for a project",
		Tags:        []string{"Projects"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermProjectsRead, h.GetProjectCompose)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "list-project-revisions",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/projects/{projectId}/revisions",
		Summary:     "List project revisions",
		Description: "List revision metadata newest first, without file contents",
		Tags:        []string{"Projects"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermProjectsRead, h.ListProjectRevisions)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "get-project-revision",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/projects/{projectId}/revisions/{revisionId}",
		Summary:     "Get a project revision",
		Description: "Get a saved Compose snapshot for a project revision",
		Tags:        []string{"Projects"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermProjectsRead, h.GetProjectRevision)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "get-project-runtime",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/projects/{projectId}/runtime",
		Summary:     "Get project runtime",
		Description: "Get runtime service state for a project",
		Tags:        []string{"Projects"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermProjectsRead, h.GetProjectRuntime)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "get-project-updates",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/projects/{projectId}/updates",
		Summary:     "Get project updates",
		Description: "Get image update summary for a project",
		Tags:        []string{"Projects"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermProjectsRead, h.GetProjectUpdates)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "destroy-project",
		Method:      http.MethodDelete,
		Path:        "/agents/{id}/projects/{projectId}",
		Summary:     "Destroy a project",
		Description: "Destroy a Docker Compose project and optionally remove files/volumes",
		Tags:        []string{"Projects"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermProjectsDelete, h.DestroyProject)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "update-project",
		Method:      http.MethodPatch,
		Path:        "/agents/{id}/projects/{projectId}",
		Summary:     "Update a project",
		Description: "Update a Docker Compose project configuration",
		Tags:        []string{"Projects"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermProjectsUpdate, h.UpdateProject)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "run-project-job",
		Method:      http.MethodPost,
		Path:        "/agents/{id}/projects/{projectId}/jobs/{jobName}/run",
		Summary:     "Run a project job",
		Description: "Stream a manual run of a Compose job (docker compose run <job>). Requires an engine with the jobs extension enabled.",
		Tags:        []string{"Projects"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermProjectsJobsRun, h.RunProjectJob)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "build-project-images",
		Method:      http.MethodPost,
		Path:        "/agents/{id}/projects/{projectId}/build",
		Summary:     "Build project images",
		Description: "Build Docker Compose services with build directives using BuildKit",
		Tags:        []string{"Projects"},
		Security:    handlerutil.DefaultOperationSecurity(),
		Metadata:    map[string]any{authz.MetaPermissionConditions: authz.BuildPushConditions},
	}, authz.PermProjectsDeploy, h.BuildProjectImages)
}
