package container

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"go.opentelemetry.io/otel"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	"getarcane.dev/arcane/v3/internal/middleware"
	volumeInternal "getarcane.dev/arcane/v3/internal/volume"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/logging"
)

type (
	Module struct {
		volumeService   *volumeInternal.VolumeService
		service         *ContainerService
		dockerService   *dockerInternal.DockerClientService
		activityService *activityInternal.ActivityService
	}
)

func New(service *ContainerService, dockerService *dockerInternal.DockerClientService, activityService *activityInternal.ActivityService, volumeService *volumeInternal.VolumeService) *Module {
	if err := service.stats.ObserveResources(otel.Meter(logging.InstrumentationName), service.dockerService.ListContainers); err != nil {
		otel.Handle(err)
	}
	return &Module{
		volumeService:   volumeService,
		service:         service,
		dockerService:   dockerService,
		activityService: activityService,
	}
}

func (m *Module) Service() *ContainerService {
	if m == nil {
		return nil
	}
	return m.service
}

func (m *Module) RegisterRoutes(api huma.API, appCtx handlerutil.ActivityAppContext) {
	if m == nil {
		RegisterContainers(api, nil, nil, nil, nil, appCtx)
		return
	}
	RegisterContainers(api, m.service, m.dockerService, m.activityService, m.volumeService, appCtx)
}

func RegisterContainers(
	api huma.API,
	containerSvc *ContainerService,
	dockerSvc *dockerInternal.DockerClientService,
	activitySvc *activityInternal.ActivityService,
	volumeSvc *volumeInternal.VolumeService,
	appCtx handlerutil.ActivityAppContext,
) {
	h := &ContainerHandler{
		volumeService:    volumeSvc,
		containerService: containerSvc,
		dockerService:    dockerSvc,
		activityService:  activitySvc,
		appCtx:           appCtx.Context(),
	}

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "list-containers",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/containers",
		Summary:     "List containers",
		Description: "Paginated list of containers",
		Tags:        []string{"Containers"},
		Security:    handlerutil.DefaultOperationSecurity(),
		Metadata:    map[string]any{authz.MetaEnvironmentAggregate: true},
	}, authz.PermContainersList, h.ListContainers)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "container-status-counts",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/containers/counts",
		Summary:     "Container status counts",
		Tags:        []string{"Containers"},
		Security:    handlerutil.DefaultOperationSecurity(),
		Metadata:    map[string]any{authz.MetaEnvironmentAggregate: true},
	}, authz.PermContainersList, h.GetContainerStatusCounts)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "create-container",
		Method:      http.MethodPost,
		Path:        "/agents/{id}/containers",
		Summary:     "Create container",
		Tags:        []string{"Containers"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermContainersCreate, h.CreateContainer)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "get-container",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/containers/{containerId}",
		Summary:     "Get container",
		Tags:        []string{"Containers"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermContainersRead, h.GetContainer)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "get-swarm-task-hostnames",
		Method:      http.MethodPost,
		Path:        "/agents/{id}/containers/swarm-tasks/hostnames",
		Summary:     "Get Swarm task hostnames",
		Tags:        []string{"Containers"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermContainersRead, h.GetSwarmTaskHostnames)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "get-container-processes",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/containers/{containerId}/processes",
		Summary:     "Get container processes",
		Description: "Snapshot of the processes running inside the container, as reported by Docker",
		Tags:        []string{"Containers"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermContainersRead, h.GetContainerProcesses)

	middleware.RegisterWithActionPermissions(api, huma.Operation{
		OperationID: "container-action",
		Method:      http.MethodPost,
		Path:        "/agents/{id}/containers/{containerId}",
		Summary:     "Run container lifecycle action",
		Description: "Start, stop, restart, kill, pause, or unpause a container. Kill accepts an optional signal (default SIGKILL).",
		Tags:        []string{"Containers"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, "action", map[string]string{
		"start":   authz.PermContainersStart,
		"stop":    authz.PermContainersStop,
		"restart": authz.PermContainersRestart,
		"kill":    authz.PermContainersKill,
		"pause":   authz.PermContainersPause,
		"unpause": authz.PermContainersPause,
	}, h.RunContainerAction)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "commit-container",
		Method:      http.MethodPost,
		Path:        "/agents/{id}/containers/{containerId}/commit",
		Summary:     "Commit container",
		Description: "Create an image from a container",
		Tags:        []string{"Containers", "Images"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermImagesCommit, h.CommitContainer)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "redeploy-container",
		Method:      http.MethodPost,
		Path:        "/agents/{id}/containers/{containerId}/redeploy",
		Summary:     "Redeploy container",
		Description: "Pull latest image and recreate container",
		Tags:        []string{"Containers"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermContainersRedeploy, h.RedeployContainer)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "generate-compose",
		Method:      http.MethodPost,
		Path:        "/agents/{id}/containers/compose",
		Summary:     "Generate compose file",
		Description: "Generate a compose file from existing containers",
		Tags:        []string{"Containers"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermContainersRead, h.GenerateCompose)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "get-container-edit-config",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/containers/{containerId}/config",
		Summary:     "Get container edit config",
		Description: "Editable configuration snapshot backing the container edit form",
		Tags:        []string{"Containers"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermContainersRead, h.GetContainerEditConfig)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "edit-container",
		Method:      http.MethodPut,
		Path:        "/agents/{id}/containers/{containerId}/config",
		Summary:     "Edit container",
		Description: "Apply configuration changes and recreate the container",
		Tags:        []string{"Containers"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermContainersUpdate, h.EditContainer)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "delete-container",
		Method:      http.MethodDelete,
		Path:        "/agents/{id}/containers/{containerId}",
		Summary:     "Delete container",
		Tags:        []string{"Containers"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermContainersDelete, h.DeleteContainer)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "download-container-logs",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/containers/{containerId}/logs/download",
		Summary:     "Download container logs",
		Description: "Download every log line Docker retains for the container as a text file",
		Tags:        []string{"Containers"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermContainersLogs, h.DownloadContainerLogs)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "set-container-auto-update",
		Method:      http.MethodPut,
		Path:        "/agents/{id}/containers/{containerId}/autoupdate",
		Summary:     "Set container auto-update",
		Description: "Enable or disable auto-update for a specific container",
		Tags:        []string{"Containers", "Updater"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermContainersAutoUpdate, h.SetAutoUpdate)
}
