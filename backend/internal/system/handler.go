package system

import (
	"context"
	"errors"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"kit.getarcane.app/docker/convert"
	converttypes "kit.getarcane.app/docker/convert/types"

	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/types/v3"
)

type (
	SystemHandler struct {
		systemService *SystemService
		appCtx        context.Context
	}

	GetDockerInfoOutput struct {
		Body types.DockerInfo
	}

	ContainersActionInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		Action        string `query:"action" required:"true" enum:"startall,startstopped,stopall" doc:"Bulk container action"`
	}

	containersAction struct {
		Run   func(context.Context, string) (*types.ContainerActionResult, error)
		Error string
	}

	ConvertDockerRunInput struct {
		EnvironmentID string                        `path:"id" doc:"Environment ID"`
		Body          types.ConvertDockerRunRequest `doc:"Docker run command"`
	}

	ConvertDockerRunOutput struct {
		Body types.ConvertDockerRunResponse
	}
)

func NewHandler(systemService *SystemService, appCtx context.Context) *SystemHandler {
	return &SystemHandler{systemService: systemService, appCtx: appCtx}
}

func (h *SystemHandler) Health(ctx context.Context, input *types.EnvironmentInput) (*struct{}, error) {
	if err := h.systemService.PingDocker(ctx); err != nil {
		return nil, huma.Error503ServiceUnavailable("Docker is not responsive: " + err.Error())
	}

	return nil, nil
}

func (h *SystemHandler) GetDockerInfo(ctx context.Context, input *types.EnvironmentInput) (*GetDockerInfoOutput, error) {
	info, err := h.systemService.GetDockerInfo(ctx)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to get Docker info: " + err.Error())
	}

	return &GetDockerInfoOutput{Body: info}, nil
}

func (h *SystemHandler) GetHostTemperatures(ctx context.Context, input *types.EnvironmentInput) (*handlerutil.Out[types.HostTemperatures], error) {
	return &handlerutil.Out[types.HostTemperatures]{
		Body: types.ApiResponse[types.HostTemperatures]{
			Success: true,
			Data:    h.systemService.host.Temperatures(ctx),
		},
	}, nil
}

func (h *SystemHandler) RunContainersAction(ctx context.Context, input *ContainersActionInput) (*handlerutil.Out[types.ContainerActionResult], error) {
	action := map[string]containersAction{
		"startall": {
			Run:   h.systemService.StartAllContainers,
			Error: "Failed to start containers: ",
		},
		"startstopped": {
			Run:   h.systemService.StartAllStoppedContainers,
			Error: "Failed to start stopped containers: ",
		},
		"stopall": {
			Run:   h.systemService.StopAllContainers,
			Error: "Failed to stop containers: ",
		},
	}[input.Action]
	result, err := action.Run(activity.ActivityRuntimeContext(ctx, h.appCtx), input.EnvironmentID)
	if err != nil {
		return nil, huma.Error500InternalServerError(action.Error + err.Error())
	}

	return &handlerutil.Out[types.ContainerActionResult]{
		Body: types.ApiResponse[types.ContainerActionResult]{
			Success: true,
			Data:    *result,
		},
	}, nil
}

func (h *SystemHandler) ConvertDockerRun(ctx context.Context, input *ConvertDockerRunInput) (*ConvertDockerRunOutput, error) {
	result, err := convert.Convert(input.Body.DockerRunCommand, converttypes.Options{})
	if err != nil {
		if errors.Is(err, converttypes.ErrParse) {
			return nil, huma.Error400BadRequest("Failed to parse docker run command. Please check the syntax.")
		}
		return nil, huma.Error500InternalServerError("Failed to convert to Docker Compose format.")
	}

	return &ConvertDockerRunOutput{
		Body: types.ConvertDockerRunResponse{
			Success:       true,
			DockerCompose: string(result.YAML),
			EnvVars:       strings.TrimSuffix(string(result.EnvFile), "\n"),
			ServiceName: func() string {
				if len(result.Services) == 0 {
					return ""
				}
				return result.Services[0].Name
			}(),
		},
	}, nil
}
