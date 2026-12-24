package container

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyNetwork "github.com/moby/moby/api/types/network"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/container/children/stats"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	"getarcane.dev/arcane/v3/internal/middleware"
	volumeInternal "getarcane.dev/arcane/v3/internal/volume"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

type (
	ContainerHandler struct {
		volumeService    *volumeInternal.VolumeService
		containerService *ContainerService
		dockerService    *dockerInternal.DockerClientService
		activityService  *activityInternal.ActivityService
		appCtx           context.Context
	}

	ContainerPaginatedResponse struct {
		Data                  []types.ContainerSummary      `json:"data"`
		Groups                []types.ContainerSummaryGroup `json:"groups,omitempty"`
		FailedEnvironments    []types.EnvironmentFailure    `json:"failedEnvironments,omitempty" doc:"Environments whose results are missing from a multi-environment response"`
		Pagination            types.PaginationResponse      `json:"pagination"`
		Counts                types.ContainerStatusCounts   `json:"counts"`
		Success               bool                          `json:"success"`
		ResourceSortSupported bool                          `json:"resourceSortSupported"`
	}

	ListContainersInput struct {
		EnvironmentID   string `path:"id" doc:"Environment ID"`
		Search          string `query:"search" doc:"Search query"`
		Sort            string `query:"sort" doc:"Column to sort by"`
		Order           string `query:"order" default:"asc" doc:"Sort direction"`
		GroupBy         string `query:"groupBy" doc:"Optional grouping mode (for example: project)"`
		Updates         string `query:"updates" doc:"Filter by update status (has_update, up_to_date, error, unknown)"`
		Standalone      string `query:"standalone" doc:"Filter standalone containers only (true/false)"`
		Label           string `query:"label" doc:"Filter by label key or key=value"`
		Status          string `query:"status" doc:"Filter by state (running, exited, paused, restarting, created, dead, stopped, unhealthy)"`
		Start           int    `query:"start" default:"0" doc:"Start index"`
		Limit           int    `query:"limit" default:"20" doc:"Limit"`
		IncludeInternal bool   `query:"includeInternal" default:"false" doc:"Include internal containers"`
		IncludeHidden   bool   `query:"includeHidden" default:"false" doc:"Include hidden containers"`
	}

	ListContainersOutput struct {
		Body ContainerPaginatedResponse
	}

	GetContainerStatusCountsInput struct {
		EnvironmentID   string `path:"id" doc:"Environment ID"`
		IncludeInternal bool   `query:"includeInternal" default:"false" doc:"Include internal containers"`
		IncludeHidden   bool   `query:"includeHidden" default:"false" doc:"Include hidden containers"`
	}

	CreateContainerInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		types.Create[types.Container]
	}

	GetContainerInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ContainerID   string `path:"containerId" doc:"Container ID"`
	}

	GetSwarmTaskHostnamesInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		Body          struct {
			ContainerIDs []string `json:"containerIds" minItems:"1" maxItems:"100"`
		}
	}

	ContainerActionInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ContainerID   string `path:"containerId" doc:"Container ID"`
		Action        string `query:"action" required:"true" enum:"start,stop,restart,kill,pause,unpause" doc:"Lifecycle action"`
		Signal        string `query:"signal" doc:"Signal to send for kill (for example SIGTERM, SIGKILL). Defaults to SIGKILL."`
	}

	DeleteContainerInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ContainerID   string `path:"containerId" doc:"Container ID"`
		Force         bool   `query:"force" default:"false" doc:"Force delete running container"`
		RemoveVolumes bool   `query:"volumes" default:"false" doc:"Remove associated volumes"`
	}

	SetAutoUpdateInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ContainerID   string `path:"containerId" doc:"Container ID"`
		Body          types.ContainerSetAutoUpdateRequest
	}

	CommitContainerInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ContainerID   string `path:"containerId" doc:"Container ID"`
		Body          types.ContainerCommitRequest
	}

	GetContainerEditConfigInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ContainerID   string `path:"containerId" doc:"Container ID"`
	}

	EditContainerInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ContainerID   string `path:"containerId" doc:"Container ID"`
		Body          types.ContainerEdit
	}

	GenerateComposeInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		Body          types.ContainerGenerateComposeRequest
	}

	containerActionConfig struct {
		Action          func(context.Context, string, types.Actor) error
		ActivityType    types.ActivityType
		Verb            string
		Step            string
		StartMessage    string
		CompleteMessage string
		SuccessMessage  string
	}
)

func (h *ContainerHandler) ListContainers(ctx context.Context, input *ListContainersInput) (*ListContainersOutput, error) {
	params := handlerutil.PaginationParams(input.Start, input.Limit, input.Sort, input.Order, input.Search)
	if input.Updates != "" {
		params.Filters["updates"] = input.Updates
	}
	if input.Standalone != "" {
		params.Filters["standalone"] = input.Standalone
	}
	if input.Label != "" {
		params.Filters["label"] = input.Label
	}
	if input.Status != "" {
		params.Filters["status"] = input.Status
	}

	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := h.containerService.AggregateContainers(ctx, params, input.GroupBy)
		if err != nil {
			return nil, huma.Error500InternalServerError("Failed to list containers: " + err.Error())
		}
		return &ListContainersOutput{Body: body}, nil
	}

	if ps, _ := middleware.PermissionsFromContext(ctx); stats.ContainerResourceSortPermissionDenied(ps, input.EnvironmentID, input.Sort) {
		return nil, huma.Error403Forbidden("permission denied: " + authz.PermContainersRead)
	}

	result, err := h.containerService.ListContainersPaginated(ctx, params, true, input.IncludeInternal, input.IncludeHidden, input.GroupBy)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to list containers: " + err.Error())
	}

	return &ListContainersOutput{
		Body: ContainerPaginatedResponse{
			Success:               true,
			Data:                  result.Items,
			Groups:                result.Groups,
			Counts:                result.Counts,
			Pagination:            handlerutil.PaginationResponse(result.Pagination),
			ResourceSortSupported: true,
		},
	}, nil
}

func (h *ContainerHandler) GetContainerStatusCounts(ctx context.Context, input *GetContainerStatusCountsInput) (*handlerutil.Out[types.ContainerStatusCounts], error) {
	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := h.containerService.AggregateContainerCounts(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("Failed to get container counts: " + err.Error())
		}
		return &handlerutil.Out[types.ContainerStatusCounts]{Body: body}, nil
	}

	if ps, ok := middleware.PermissionsFromContext(ctx); ok && !ps.Allows(authz.PermContainersList, input.EnvironmentID) {
		return nil, huma.Error403Forbidden("permission denied: " + authz.PermContainersList)
	}

	counts, err := h.containerService.GetContainerStatusCounts(ctx, StatusCountOptions{
		IncludeInternal: input.IncludeInternal,
		IncludeHidden:   input.IncludeHidden,
	})
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to get container counts: " + err.Error())
	}

	return &handlerutil.Out[types.ContainerStatusCounts]{
		Body: types.ApiResponse[types.ContainerStatusCounts]{
			Success: true,
			Data:    counts,
		},
	}, nil
}

func (h *ContainerHandler) CreateContainer(ctx context.Context, input *CreateContainerInput) (*handlerutil.Out[types.ContainerCreated], error) {
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	exposedPorts := mobyNetwork.PortSet{}
	portBindings := mobyNetwork.PortMap{}
	for containerPort, hostPort := range input.Body.Ports {
		port, parsePortErr := mobyNetwork.ParsePort(containerPort + "/tcp")
		if parsePortErr != nil {
			return nil, huma.Error400BadRequest("Invalid port format: " + parsePortErr.Error())
		}
		exposedPorts[port] = struct{}{}
		portBindings[port] = []mobyNetwork.PortBinding{{HostPort: hostPort}}
	}
	for portSpec := range input.Body.ExposedPorts {
		port, parsePortErr := mobyNetwork.ParsePort(kit.Ternary(strings.Contains(portSpec, "/"), portSpec, portSpec+"/tcp"))
		if parsePortErr != nil {
			return nil, huma.Error400BadRequest("Invalid port format: " + parsePortErr.Error())
		}
		exposedPorts[port] = struct{}{}
	}

	hostConfig := kit.FromPtr(input.Body.HostConfig)
	hostBindings, err := portMapFromCreate(hostConfig.PortBindings)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid port format: " + err.Error())
	}
	for port, bindings := range hostBindings {
		exposedPorts[port] = struct{}{}
		if len(bindings) > 0 {
			portBindings[port] = append(portBindings[port], bindings...)
		}
	}

	endpoints := map[string]*mobyNetwork.EndpointSettings{}
	for name, endpoint := range kit.FromPtr(input.Body.NetworkingConfig).EndpointsConfig {
		ipam, ipamErr := endpointIPAMFromCreate(endpoint)
		if ipamErr != nil {
			return nil, huma.Error400BadRequest("Invalid network configuration: " + ipamErr.Error())
		}
		endpoints[name] = &mobyNetwork.EndpointSettings{Aliases: endpoint.Aliases, IPAMConfig: ipam}
	}
	if len(endpoints) == 0 {
		for _, networkName := range input.Body.Networks {
			endpoints[networkName] = &mobyNetwork.EndpointSettings{}
		}
	}

	createLabels := map[string]string{"com.arcane.created": "true"}
	maps.Copy(createLabels, input.Body.Labels)

	containerJSON, err := h.containerService.CreateContainer(
		ctx,
		&mobyContainer.Config{
			Image:           input.Body.Image,
			Cmd:             kit.Ternary(len(input.Body.Command) > 0, input.Body.Command, input.Body.Cmd),
			Entrypoint:      input.Body.Entrypoint,
			WorkingDir:      input.Body.WorkingDir,
			User:            input.Body.User,
			Env:             kit.Ternary(len(input.Body.Environment) > 0, input.Body.Environment, input.Body.Env),
			ExposedPorts:    exposedPorts,
			Labels:          createLabels,
			Healthcheck:     healthConfigFromCreate(input.Body.Healthcheck),
			Hostname:        input.Body.Hostname,
			Domainname:      input.Body.Domainname,
			AttachStdout:    input.Body.AttachStdout,
			AttachStderr:    input.Body.AttachStderr,
			AttachStdin:     input.Body.AttachStdin,
			Tty:             input.Body.Tty,
			OpenStdin:       input.Body.OpenStdin,
			StdinOnce:       input.Body.StdinOnce,
			NetworkDisabled: input.Body.NetworkDisabled,
		},
		&mobyContainer.HostConfig{
			Binds:        kit.Ternary(len(hostConfig.Binds) > 0, hostConfig.Binds, input.Body.Volumes),
			NetworkMode:  mobyContainer.NetworkMode(hostConfig.NetworkMode),
			PortBindings: portBindings,
			RestartPolicy: mobyContainer.RestartPolicy{
				Name:              mobyContainer.RestartPolicyMode(kit.Ternary(hostConfig.RestartPolicy != nil, kit.FromPtr(hostConfig.RestartPolicy).Name, input.Body.RestartPolicy)),
				MaximumRetryCount: kit.FromPtr(hostConfig.RestartPolicy).MaximumRetryCount,
			},
			AutoRemove:      kit.PointerToOption(hostConfig.AutoRemove).OrElse(input.Body.AutoRemove),
			CapAdd:          kit.Ternary(len(hostConfig.CapAdd) > 0, hostConfig.CapAdd, nil),
			CapDrop:         kit.Ternary(len(hostConfig.CapDrop) > 0, hostConfig.CapDrop, nil),
			Privileged:      kit.PointerToOption(hostConfig.Privileged).OrElse(input.Body.Privileged),
			PublishAllPorts: kit.FromPtr(hostConfig.PublishAllPorts),
			ReadonlyRootfs:  kit.FromPtr(hostConfig.ReadonlyRootfs),
			Memory:          kit.Ternary(input.Body.Memory > 0, input.Body.Memory, max(hostConfig.Memory, 0)),
			MemorySwap:      max(hostConfig.MemorySwap, 0),
			NanoCPUs:        kit.Ternary(input.Body.CPUs > 0, int64(input.Body.CPUs*1e9), max(hostConfig.NanoCPUs, 0)),
			CPUShares:       max(hostConfig.CPUShares, 0),
			Mounts:          kit.Ternary(len(hostConfig.Mounts) > 0, mergeEditMounts(nil, hostConfig.Mounts), nil),
		},
		func() *mobyNetwork.NetworkingConfig {
			if len(endpoints) == 0 {
				return nil
			}
			return &mobyNetwork.NetworkingConfig{EndpointsConfig: endpoints}
		}(),
		input.Body.Name,
		*user,
		input.Body.Credentials,
	)
	if err != nil {
		return nil, handlerutil.APIError(common.ClassifyDockerError(err))
	}

	return &handlerutil.Out[types.ContainerCreated]{
		Body: types.ApiResponse[types.ContainerCreated]{
			Success: true,
			Data: types.ContainerCreated{
				ID:      containerJSON.ID,
				Name:    containerJSON.Name,
				Image:   containerJSON.Config.Image,
				Status:  string(containerJSON.State.Status),
				Created: containerJSON.Created,
			},
		},
	}, nil
}

func (h *ContainerHandler) GetContainer(ctx context.Context, input *GetContainerInput) (*handlerutil.Out[types.ContainerDetails], error) {
	if err := h.containerService.CheckContainerAccess(ctx, input.EnvironmentID, authz.PermContainersRead, input.ContainerID); err != nil {
		return nil, err
	}
	details, err := h.containerService.GetContainerDetails(ctx, input.ContainerID)
	if err != nil {
		apiErr := common.ToAPIError(common.ClassifyDockerError(err))
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to retrieve container: "+apiErr.Message)
	}

	return &handlerutil.Out[types.ContainerDetails]{
		Body: types.ApiResponse[types.ContainerDetails]{
			Success: true,
			Data:    details,
		},
	}, nil
}

func (h *ContainerHandler) GetSwarmTaskHostnames(ctx context.Context, input *GetSwarmTaskHostnamesInput) (*handlerutil.Out[map[string]string], error) {
	hostnames, err := h.containerService.GetSwarmTaskHostnames(ctx, input.EnvironmentID, input.Body.ContainerIDs)
	if err != nil {
		if statusErr, ok := errors.AsType[huma.StatusError](err); ok {
			return nil, statusErr
		}
		return nil, huma.Error500InternalServerError("Failed to retrieve Swarm task hostnames", err)
	}
	return &handlerutil.Out[map[string]string]{
		Body: types.ApiResponse[map[string]string]{
			Success: true,
			Data:    hostnames,
		},
	}, nil
}

func (h *ContainerHandler) GetContainerProcesses(ctx context.Context, input *GetContainerInput) (*handlerutil.Out[types.ContainerProcesses], error) {
	if err := h.containerService.CheckContainerAccess(ctx, input.EnvironmentID, authz.PermContainersRead, input.ContainerID); err != nil {
		return nil, err
	}
	processes, err := h.containerService.GetContainerProcesses(ctx, input.ContainerID)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to retrieve container processes: "+apiErr.Message)
	}

	return &handlerutil.Out[types.ContainerProcesses]{
		Body: types.ApiResponse[types.ContainerProcesses]{
			Success: true,
			Data:    processes,
		},
	}, nil
}

func (h *ContainerHandler) DownloadContainerLogs(ctx context.Context, input *GetContainerInput) (*huma.StreamResponse, error) {
	if err := h.containerService.CheckContainerAccess(ctx, input.EnvironmentID, authz.PermContainersLogs, input.ContainerID); err != nil {
		return nil, err
	}
	reader, filename, err := h.containerService.DownloadLogs(ctx, input.ContainerID)
	if err != nil {
		apiErr := common.ToAPIError(common.ClassifyDockerError(err))
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to download container logs: "+apiErr.Message)
	}
	return handlerutil.DownloadResponse(reader, -1, filename), nil
}

func (h *ContainerHandler) GenerateCompose(ctx context.Context, input *GenerateComposeInput) (*handlerutil.Out[types.ContainerGenerateComposeResponse], error) {
	containerIDs := make([]string, 0, len(input.Body.ContainerIDs))
	for _, containerID := range input.Body.ContainerIDs {
		if err := h.containerService.CheckContainerAccess(ctx, input.EnvironmentID, authz.PermContainersRead, containerID); err != nil {
			return nil, err
		}
		inspected, err := h.containerService.GetContainerByReference(ctx, containerID)
		if err != nil {
			apiErr := common.ToAPIError(common.ClassifyDockerError(err))
			return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to generate compose file: "+apiErr.Message)
		}
		containerIDs = append(containerIDs, inspected.ID)
	}
	dockerHost, err := h.dockerService.DockerHost()
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), apiErr.Message)
	}
	composeContent, err := projects.ComposeGenerate(ctx, dockerHost, "", containerIDs)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to generate compose file: " + err.Error())
	}

	return &handlerutil.Out[types.ContainerGenerateComposeResponse]{
		Body: types.ApiResponse[types.ContainerGenerateComposeResponse]{
			Success: true,
			Data:    types.ContainerGenerateComposeResponse{ComposeContent: composeContent},
		},
	}, nil
}

func (h *ContainerHandler) RunContainerAction(ctx context.Context, input *ContainerActionInput) (*handlerutil.Out[types.MessageResponse], error) {
	actionPerm := map[string]string{
		"start":   authz.PermContainersStart,
		"stop":    authz.PermContainersStop,
		"restart": authz.PermContainersRestart,
		"kill":    authz.PermContainersKill,
		"pause":   authz.PermContainersPause,
		"unpause": authz.PermContainersPause,
	}[input.Action]
	if actionPerm != "" {
		if err := h.containerService.CheckContainerAccess(ctx, input.EnvironmentID, actionPerm, input.ContainerID); err != nil {
			return nil, err
		}
	}
	cfg := map[string]containerActionConfig{
		"start": {
			ActivityType:    types.ActivityTypeContainerStart,
			Verb:            "start",
			Step:            "Starting container",
			StartMessage:    "Container start requested",
			CompleteMessage: "Container started",
			SuccessMessage:  "Container started successfully",
			Action:          h.containerService.StartContainer,
		},
		"stop": {
			ActivityType:    types.ActivityTypeContainerStop,
			Verb:            "stop",
			Step:            "Stopping container",
			StartMessage:    "Container stop requested",
			CompleteMessage: "Container stopped",
			SuccessMessage:  "Container stopped successfully",
			Action:          h.containerService.StopContainer,
		},
		"restart": {
			ActivityType:    types.ActivityTypeContainerRestart,
			Verb:            "restart",
			Step:            "Restarting container",
			StartMessage:    "Container restart requested",
			CompleteMessage: "Container restarted",
			SuccessMessage:  "Container restarted successfully",
			Action:          h.containerService.RestartContainer,
		},
		"kill": {
			ActivityType:    types.ActivityTypeContainerKill,
			Verb:            "kill",
			Step:            "Killing container",
			StartMessage:    "Container kill requested",
			CompleteMessage: "Container killed",
			SuccessMessage:  "Container killed successfully",
			Action: func(runtimeCtx context.Context, containerID string, user types.Actor) error {
				return h.containerService.KillContainer(runtimeCtx, containerID, strings.TrimSpace(input.Signal), user)
			},
		},
		"pause": {
			ActivityType:    types.ActivityTypeContainerPause,
			Verb:            "pause",
			Step:            "Pausing container",
			StartMessage:    "Container pause requested",
			CompleteMessage: "Container paused",
			SuccessMessage:  "Container paused successfully",
			Action:          h.containerService.PauseContainer,
		},
		"unpause": {
			ActivityType:    types.ActivityTypeContainerUnpause,
			Verb:            "unpause",
			Step:            "Unpausing container",
			StartMessage:    "Container unpause requested",
			CompleteMessage: "Container unpaused",
			SuccessMessage:  "Container unpaused successfully",
			Action:          h.containerService.UnpauseContainer,
		},
	}[input.Action]
	return h.runContainerAction(ctx, input, cfg)
}

func (h *ContainerHandler) containerActivityName(ctx context.Context, containerID string) string {
	name, err := h.containerService.GetContainerNameByReference(ctx, containerID)
	if err != nil {
		return containerID
	}
	return cmp.Or(name, containerID)
}

func (h *ContainerHandler) runContainerAction(ctx context.Context, input *ContainerActionInput, cfg containerActionConfig) (*handlerutil.Out[types.MessageResponse], error) {
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	runtimeCtx := activity.ActivityRuntimeContext(ctx, h.appCtx)
	containerName := h.containerActivityName(runtimeCtx, input.ContainerID)
	runtimeCtx = context.WithValue(runtimeCtx, containerNameContextKey{}, containerName)
	activityID, runtimeCtx := activity.StartHandlerActivity(runtimeCtx, h.activityService, activity.HandlerOptions{
		EnvironmentID: input.EnvironmentID,
		Type:          cfg.ActivityType,
		ResourceType:  "container",
		ResourceID:    input.ContainerID,
		ResourceName:  containerName,
		User:          user,
		Step:          cfg.Step,
		Message:       cfg.StartMessage,
		Metadata: database.JSON{
			"containerID": input.ContainerID,
		},
	})
	if actionErr := cfg.Action(runtimeCtx, input.ContainerID, *user); actionErr != nil {
		activity.CompleteHandlerActivity(runtimeCtx, h.activityService, activityID, cfg.CompleteMessage, actionErr)
		apiErr := common.ToAPIError(common.ClassifyDockerError(actionErr))
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to "+cfg.Verb+" container: "+apiErr.Message)
	}
	activity.CompleteHandlerActivity(runtimeCtx, h.activityService, activityID, cfg.CompleteMessage, nil)

	return handlerutil.MessageOutput(cfg.SuccessMessage, activityID), nil
}

func (h *ContainerHandler) CommitContainer(ctx context.Context, input *CommitContainerInput) (*handlerutil.Out[types.ContainerCommitResult], error) {
	if strings.TrimSpace(input.ContainerID) == "" {
		return nil, huma.Error400BadRequest("container ID is required")
	}
	if err := h.containerService.CheckContainerAccess(ctx, input.EnvironmentID, authz.PermContainersRead, input.ContainerID); err != nil {
		return nil, err
	}
	if ps, ok := middleware.PermissionsFromContext(ctx); ok && !ps.Allows(authz.PermImagesCommit, input.EnvironmentID) {
		details, err := h.containerService.GetContainerDetails(ctx, input.ContainerID)
		if err != nil || (!ps.AllowsResource(authz.PermImagesCommit, input.EnvironmentID, authz.ResourceTypeImage, details.ImageID) &&
			!ps.AllowsResource(authz.PermImagesCommit, input.EnvironmentID, authz.ResourceTypeImage, details.Image)) {
			return nil, huma.Error403Forbidden("permission denied: " + authz.PermImagesCommit)
		}
	}
	if repository := strings.TrimSpace(input.Body.Repository); repository != "" {
		reference := strings.TrimSuffix(repository+":"+strings.TrimSpace(input.Body.Tag), ":")
		if exists, _, existsErr := h.containerService.imageService.InspectLocalImage(ctx, reference); existsErr != nil || exists {
			if accessErr := h.containerService.imageService.CheckImageAccess(ctx, input.EnvironmentID, authz.PermImagesCommit, reference); accessErr != nil {
				return nil, accessErr
			}
		}
	}

	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	out, err := h.containerService.CommitContainer(ctx, input.ContainerID, input.Body, *user)
	if err != nil {
		return nil, huma.NewError(common.ToAPIError(common.ClassifyDockerError(err)).HTTPStatus(), fmt.Sprintf("failed to commit container: %v", err))
	}

	return &handlerutil.Out[types.ContainerCommitResult]{
		Body: types.ApiResponse[types.ContainerCommitResult]{
			Success: true,
			Data:    *out,
		},
	}, nil
}

func (h *ContainerHandler) RedeployContainer(ctx context.Context, input *GetContainerInput) (*handlerutil.Out[types.ContainerDetails], error) {
	if err := h.containerService.CheckContainerAccess(ctx, input.EnvironmentID, authz.PermContainersRedeploy, input.ContainerID); err != nil {
		return nil, err
	}
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	runtimeCtx := activity.ActivityRuntimeContext(ctx, h.appCtx)
	activityID, runtimeCtx := activity.StartHandlerActivity(runtimeCtx, h.activityService, activity.HandlerOptions{
		EnvironmentID: input.EnvironmentID,
		Type:          types.ActivityTypeContainerRedeploy,
		ResourceType:  "container",
		ResourceID:    input.ContainerID,
		ResourceName: h.containerActivityName(
			runtimeCtx,
			input.ContainerID,
		),
		User:    user,
		Step:    "Starting redeploy",
		Message: "Container redeploy requested",
		Metadata: database.JSON{
			"containerID": input.ContainerID,
		},
		Queue: true,
	})
	activity.AwaitHandlerActivitySlot(runtimeCtx, h.activityService, activityID, input.EnvironmentID)
	activityWriter := activity.NewWriter(runtimeCtx, activity.WriterOptions{
		Service:     h.activityService,
		ActivityID:  activityID,
		Output:      io.Discard,
		DefaultStep: "Redeploying container",
	})
	redeployCtx := context.WithValue(runtimeCtx, docker.ProgressWriterKey{}, activityWriter)
	newContainerID, err := h.containerService.RedeployContainer(redeployCtx, input.ContainerID, *user)
	if err != nil {
		activity.FlushWriter(activityWriter)
		activity.CompleteHandlerActivity(runtimeCtx, h.activityService, activityID, "Container redeploy failed", err)
		apiErr := common.ToAPIError(common.ClassifyDockerError(err))
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to redeploy container: "+apiErr.Message)
	}
	activity.FlushWriter(activityWriter)
	activity.CompleteHandlerActivity(runtimeCtx, h.activityService, activityID, "Container redeployed", nil)

	return h.recreatedContainerOutput(runtimeCtx, newContainerID, activityID), nil
}

func (h *ContainerHandler) recreatedContainerOutput(ctx context.Context, containerID, activityID string) *handlerutil.Out[types.ContainerDetails] {
	trimmedActivityID := kit.NonZeroPtr(strings.TrimSpace(activityID))
	details, inspectErr := h.containerService.GetContainerDetails(ctx, containerID)
	if inspectErr != nil {
		// Container was recreated successfully, but we couldn't fetch full details.
		// Return minimal response with just the ID so frontend can still navigate.
		return &handlerutil.Out[types.ContainerDetails]{
			Body: types.ApiResponse[types.ContainerDetails]{
				Success: true,
				Data: types.ContainerDetails{
					ID:         containerID,
					ActivityID: trimmedActivityID,
				},
			},
		}
	}

	return &handlerutil.Out[types.ContainerDetails]{
		Body: types.ApiResponse[types.ContainerDetails]{
			Success: true,
			Data: types.ContainerDetails{ //exhaustruct:enforce
				ID:                details.ID,
				Name:              details.Name,
				Image:             details.Image,
				ImageID:           details.ImageID,
				Created:           details.Created,
				State:             details.State,
				Config:            details.Config,
				HostConfig:        details.HostConfig,
				NetworkSettings:   details.NetworkSettings,
				Ports:             details.Ports,
				Mounts:            details.Mounts,
				Labels:            details.Labels,
				ComposeInfo:       details.ComposeInfo,
				IconLightURL:      details.IconLightURL,
				IconDarkURL:       details.IconDarkURL,
				RedeployDisabled:  details.RedeployDisabled,
				AutoUpdateEnabled: details.AutoUpdateEnabled,
				AutoUpdateInclude: details.AutoUpdateInclude,
				SecretEnvKeys:     details.SecretEnvKeys,
				UpdateInfo:        details.UpdateInfo,
				Hardened:          details.Hardened,
				ActivityID:        trimmedActivityID,
			},
		},
	}
}

func (h *ContainerHandler) GetContainerEditConfig(ctx context.Context, input *GetContainerEditConfigInput) (*handlerutil.Out[types.ContainerEditConfig], error) {
	if err := h.containerService.CheckContainerAccess(ctx, input.EnvironmentID, authz.PermContainersRead, input.ContainerID); err != nil {
		return nil, err
	}
	editConfig, err := h.containerService.GetContainerEditConfig(ctx, input.ContainerID)
	if err != nil {
		apiErr := common.ToAPIError(common.ClassifyDockerError(err))
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to retrieve container: "+apiErr.Message)
	}

	return &handlerutil.Out[types.ContainerEditConfig]{
		Body: types.ApiResponse[types.ContainerEditConfig]{
			Success: true,
			Data:    editConfig,
		},
	}, nil
}

func (h *ContainerHandler) EditContainer(ctx context.Context, input *EditContainerInput) (*handlerutil.Out[types.ContainerDetails], error) {
	if err := h.containerService.CheckContainerAccess(ctx, input.EnvironmentID, authz.PermContainersUpdate, input.ContainerID); err != nil {
		return nil, err
	}
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	runtimeCtx := activity.ActivityRuntimeContext(ctx, h.appCtx)
	activityID, runtimeCtx := activity.StartHandlerActivity(runtimeCtx, h.activityService, activity.HandlerOptions{
		EnvironmentID: input.EnvironmentID,
		Type:          types.ActivityTypeContainerEdit,
		ResourceType:  "container",
		ResourceID:    input.ContainerID,
		ResourceName: h.containerActivityName(
			runtimeCtx,
			input.ContainerID,
		),
		User:    user,
		Step:    "Starting edit",
		Message: "Container edit requested",
		Metadata: database.JSON{
			"containerID": input.ContainerID,
		},
		Queue: true,
	})
	activity.AwaitHandlerActivitySlot(runtimeCtx, h.activityService, activityID, input.EnvironmentID)
	activityWriter := activity.NewWriter(runtimeCtx, activity.WriterOptions{
		Service:     h.activityService,
		ActivityID:  activityID,
		Output:      io.Discard,
		DefaultStep: "Editing container",
	})
	editCtx := context.WithValue(runtimeCtx, docker.ProgressWriterKey{}, activityWriter)
	newContainerID, err := h.containerService.EditContainer(editCtx, input.ContainerID, input.Body, *user)
	if err != nil {
		activity.FlushWriter(activityWriter)
		activity.CompleteHandlerActivity(runtimeCtx, h.activityService, activityID, "Container edit failed", err)
		return nil, handlerutil.APIError(common.ClassifyDockerError(err))
	}
	activity.FlushWriter(activityWriter)
	activity.CompleteHandlerActivity(runtimeCtx, h.activityService, activityID, "Container edited", nil)

	return h.recreatedContainerOutput(runtimeCtx, newContainerID, activityID), nil
}

func (h *ContainerHandler) DeleteContainer(ctx context.Context, input *DeleteContainerInput) (*handlerutil.Out[types.MessageResponse], error) {
	if err := h.containerService.CheckContainerAccess(ctx, input.EnvironmentID, authz.PermContainersDelete, input.ContainerID); err != nil {
		return nil, err
	}
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	runtimeCtx := activity.ActivityRuntimeContext(ctx, h.appCtx)
	activityID, runtimeCtx := activity.StartHandlerActivity(runtimeCtx, h.activityService, activity.HandlerOptions{
		EnvironmentID: input.EnvironmentID,
		Type:          types.ActivityTypeContainerDelete,
		ResourceType:  "container",
		ResourceID:    input.ContainerID,
		ResourceName: h.containerActivityName(
			runtimeCtx,
			input.ContainerID,
		),
		User:    user,
		Step:    "Deleting container",
		Message: "Container delete requested",
		Metadata: database.JSON{
			"containerID":   input.ContainerID,
			"force":         input.Force,
			"removeVolumes": input.RemoveVolumes,
		},
	})
	if deleteContainerErr := h.containerService.DeleteContainer(runtimeCtx, input.ContainerID, DeleteContainerOptions{
		DeleteVolume:  h.volumeService.DeleteVolume,
		Force:         input.Force,
		RemoveVolumes: input.RemoveVolumes,
	}, *user); deleteContainerErr != nil {
		activity.CompleteHandlerActivity(runtimeCtx, h.activityService, activityID, "Container deleted", deleteContainerErr)
		apiErr := common.ToAPIError(common.ClassifyDockerError(deleteContainerErr))
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to delete container: "+apiErr.Message)
	}
	activity.CompleteHandlerActivity(runtimeCtx, h.activityService, activityID, "Container deleted", nil)

	return handlerutil.MessageOutput("Container deleted successfully", activityID), nil
}

func (h *ContainerHandler) SetAutoUpdate(ctx context.Context, input *SetAutoUpdateInput) (*handlerutil.Out[types.MessageResponse], error) {
	if err := h.containerService.CheckContainerAccess(ctx, input.EnvironmentID, authz.PermContainersAutoUpdate, input.ContainerID); err != nil {
		return nil, err
	}
	if err := h.containerService.SetAutoUpdate(ctx, SetAutoUpdateOptions{Reference: input.ContainerID, Enabled: input.Body.Enabled}); err != nil {
		apiErr := common.ToAPIError(common.ClassifyDockerError(err))
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to update auto-update setting: "+apiErr.Message)
	}

	return handlerutil.MessageOutput(kit.Ternary(input.Body.Enabled, "Auto-update enabled", "Auto-update disabled"), ""), nil
}
