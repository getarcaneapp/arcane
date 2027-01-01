package upgrade

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/sse"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
)

type (
	Handler struct {
		service *Service
		cfg     *config.Config
		appCtx  context.Context
	}

	CheckUpgradeOutput struct {
		Body types.UpgradeCheckResult
	}

	TriggerUpgradeInput struct {
		Body          *TriggerUpgradeBody `doc:"Optional upgrade parameters"`
		EnvironmentID string              `path:"id" doc:"Environment ID"`
	}

	TriggerUpgradeBody struct {
		TargetVersion string `json:"targetVersion,omitempty" doc:"Release version to upgrade to; overrides this instance's own version check"`
	}

	TriggerUpgradeData struct {
		Message  string `json:"message" doc:"Response message"`
		UpToDate bool   `json:"upToDate" doc:"Environment already runs the newest image, so no restart is expected"`
	}
)

func NewHandler(service *Service, cfg *config.Config, appCtx context.Context) *Handler {
	return &Handler{service: service, cfg: cfg, appCtx: appCtx}
}

func (h *Handler) CheckUpgradeAvailable(ctx context.Context, input *types.EnvironmentInput) (*CheckUpgradeOutput, error) {
	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := h.service.AggregateUpgradeChecks(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("Failed to check for updates: " + err.Error())
		}
		return &CheckUpgradeOutput{Body: body}, nil
	}
	if !h.cfg.AgentEnabled && input.EnvironmentID != environmentInternal.LocalEnvironmentID {
		body, err := h.service.CheckAgentUpgrade(ctx, input.EnvironmentID)
		if err != nil {
			return nil, handlerutil.TranslateRemoteProxyError(err)
		}
		return &CheckUpgradeOutput{Body: body}, nil
	}
	canUpgrade, err := h.service.CanUpgrade(ctx)
	if err != nil {
		slog.DebugContext(ctx, "System upgrade check failed", "error", err)
		return &CheckUpgradeOutput{
			Body: types.UpgradeCheckResult{
				CanUpgrade: false,
				Error:      true,
				Message:    "Failed to check for updates: " + err.Error(),
			},
		}, nil
	}

	return &CheckUpgradeOutput{
		Body: types.UpgradeCheckResult{
			CanUpgrade: canUpgrade,
			Error:      false,
			Message:    upgradeAvailableMessage,
		},
	}, nil
}

func (h *Handler) TriggerUpgrade(ctx context.Context, input *TriggerUpgradeInput) (*handlerutil.Out[TriggerUpgradeData], error) {
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	slog.InfoContext(ctx, "System upgrade triggered", "user", user.Username, "userId", user.ID)

	// Resolved before triggering, while the version check still describes the running container.
	upToDate := h.service.versionService.GetAppVersionInfo(ctx, false).AlreadyOnNewest()

	targetVersion := kit.FromPtr(input.Body).TargetVersion
	if !h.cfg.AgentEnabled && input.EnvironmentID != environmentInternal.LocalEnvironmentID {
		upToDate, err = h.service.TriggerAgentUpgrade(ctx, *user, input.EnvironmentID, targetVersion)
	} else {
		err = h.service.TriggerUpgradeAsync(activity.ActivityRuntimeContext(ctx, h.appCtx), *user, targetVersion)
	}
	if agentErr, ok := errors.AsType[huma.StatusError](err); ok {
		return nil, agentErr
	}
	if err != nil {
		slog.ErrorContext(ctx, "System upgrade failed", "error", err, "user", user.Username)
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to initiate upgrade: "+err.Error())
	}

	message := kit.Ternary(
		upToDate,
		"Already running the newest version. Arcane does not need to restart.",
		"Upgrade initiated successfully. Arcane will restart on the new version shortly.",
	)

	return &handlerutil.Out[TriggerUpgradeData]{
		Body: types.ApiResponse[TriggerUpgradeData]{
			Success: true,
			Data: TriggerUpgradeData{
				Message:  message,
				UpToDate: upToDate,
			},
		},
	}, nil
}

func (h *Handler) StartUpgradeJob(ctx context.Context, input *types.EnvironmentInput) (*handlerutil.Out[types.UpgradeJob], error) {
	if h.cfg.AgentEnabled {
		return nil, huma.Error400BadRequest("upgrade jobs are managed on the Arcane manager")
	}

	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	slog.InfoContext(ctx, "Upgrade job triggered", "user", user.Username, "userId", user.ID, "environments", input.EnvironmentID)

	job, err := h.service.StartUpgradeJob(ctx, *user, kit.Unique(strings.Split(input.EnvironmentID, ",")))
	if err != nil {
		if apiErr := common.ToAPIError(err); apiErr.HTTPStatus() != http.StatusInternalServerError {
			return nil, huma.NewError(apiErr.HTTPStatus(), apiErr.Message)
		}
		return nil, huma.Error500InternalServerError("Failed to initiate upgrade: " + err.Error())
	}

	body, err := handlerutil.MapOneAPIResponse[*database.UpgradeJob, types.UpgradeJob](job, func(mapErr error) string {
		return "Failed to initiate upgrade: " + mapErr.Error()
	})
	if err != nil {
		return nil, err
	}
	return &handlerutil.Out[types.UpgradeJob]{Body: body}, nil
}

func (h *Handler) GetCurrentUpgradeJob(ctx context.Context, input *types.EnvironmentInput) (*handlerutil.Out[types.UpgradeJob], error) {
	if h.cfg.AgentEnabled {
		return nil, huma.Error400BadRequest("upgrade jobs are managed on the Arcane manager")
	}

	job, err := h.service.db.GetLatestUpgradeJob(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, huma.Error404NotFound("no upgrade job found")
	}
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	permissions, _ := middleware.PermissionsFromContext(ctx)
	job.Results = slices.DeleteFunc(job.Results, func(r types.UpgradeJobResult) bool {
		return !permissions.Allows(authz.PermSystemRead, r.EnvironmentID)
	})

	body, err := handlerutil.MapOneAPIResponse[database.UpgradeJob, types.UpgradeJob](job, func(mapErr error) string {
		return mapErr.Error()
	})
	if err != nil {
		return nil, err
	}
	return &handlerutil.Out[types.UpgradeJob]{Body: body}, nil
}

func (h *Handler) StreamUpgradeProgress(ctx context.Context, input *types.EnvironmentInput, send sse.Sender) {
	deliver := func(event types.UpgradeProgressEvent) bool { return send.Data(event) == nil }
	if !h.cfg.AgentEnabled && input.EnvironmentID != environmentInternal.LocalEnvironmentID {
		h.service.StreamAgentRollout(ctx, input.EnvironmentID, deliver)
		return
	}
	h.service.StreamProgress(ctx, deliver)
}
