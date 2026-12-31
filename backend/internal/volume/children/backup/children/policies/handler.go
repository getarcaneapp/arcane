package policies

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/types/v3"
)

type (
	Handler struct {
		service            *Service
		activityService    *activityInternal.ActivityService
		environmentService *environmentInternal.EnvironmentService
		appCtx             context.Context
		checkVolumeAccess  func(ctx context.Context, envID, perm, volumeName string) error
	}

	GetVolumeBackupPolicyInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		VolumeName    string `path:"volumeName" doc:"Volume name"`
	}

	UpdateVolumeBackupPolicyInput struct {
		EnvironmentID string                           `path:"id" doc:"Environment ID"`
		VolumeName    string                           `path:"volumeName" doc:"Volume name"`
		Body          types.UpdateVolumeBackupPolicies `doc:"Scheduled volume backup policies"`
	}
)

func NewHandler(
	service *Service,
	activityService *activityInternal.ActivityService,
	environmentService *environmentInternal.EnvironmentService,
	appCtx context.Context,
	checkVolumeAccess func(ctx context.Context, envID, perm, volumeName string) error,
) *Handler {
	return &Handler{service: service, activityService: activityService, environmentService: environmentService, appCtx: appCtx, checkVolumeAccess: checkVolumeAccess}
}

func (h *Handler) GetBackupPolicy(ctx context.Context, input *GetVolumeBackupPolicyInput) (*handlerutil.Out[types.VolumeBackupPolicyCollection], error) {
	if input.EnvironmentID != "0" {
		remotePath := fmt.Sprintf("/api/agents/0/volumes/%s/backups/policy", url.PathEscape(input.VolumeName))
		response, err := handlerutil.RemoteJSONProxy(
			h.environmentService.ProxyJSONRequest,
		).JSON[types.ApiResponse[types.VolumeBackupPolicyCollection]](
			context.WithValue(ctx, middleware.ContextKeyForwardPermissions, true),
			input.EnvironmentID,
			http.MethodGet,
			remotePath,
			nil,
		)
		if err != nil {
			return nil, err
		}
		return &handlerutil.Out[types.VolumeBackupPolicyCollection]{Body: *response}, nil
	}
	if h.checkVolumeAccess != nil {
		if err := h.checkVolumeAccess(ctx, input.EnvironmentID, authz.PermVolumesRead, input.VolumeName); err != nil {
			return nil, err
		}
	}

	policies, err := h.service.GetBackupPolicies(ctx, input.VolumeName)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	return &handlerutil.Out[types.VolumeBackupPolicyCollection]{Body: types.ApiResponse[types.VolumeBackupPolicyCollection]{Success: true, Data: *policies}}, nil
}

func (h *Handler) UpdateBackupPolicy(ctx context.Context, input *UpdateVolumeBackupPolicyInput) (*handlerutil.Out[types.VolumeBackupPolicyCollection], error) {
	if input.EnvironmentID == "0" && h.checkVolumeAccess != nil {
		if err := h.checkVolumeAccess(ctx, input.EnvironmentID, authz.PermVolumesBackup, input.VolumeName); err != nil {
			return nil, err
		}
	}
	user, _ := handlerutil.CurrentUserFromContext(ctx)
	var policies *types.VolumeBackupPolicyCollection
	var remoteResponse *types.ApiResponse[types.VolumeBackupPolicyCollection]
	var proxyErr error
	errorStatus := http.StatusBadRequest
	runtimeCtx := activity.ActivityRuntimeContext(ctx, h.appCtx)
	_, err := activity.RunHandlerActivity(runtimeCtx, h.activityService, activity.HandlerOptions{
		EnvironmentID:  input.EnvironmentID,
		Type:           types.ActivityTypeResourceAction,
		ResourceType:   "volume_backup_policy",
		ResourceID:     input.VolumeName,
		ResourceName:   input.VolumeName,
		User:           user,
		Step:           "Saving backup policies",
		Message:        "Saving volume backup policies",
		SuccessMessage: "Volume backup policies saved successfully",
		Metadata: database.JSON{
			"action":      "update_volume_backup_policy",
			"policyCount": len(input.Body.Policies),
		},
	}, func(activityCtx context.Context) error {
		if input.EnvironmentID != "0" {
			h.environmentService.RemoteTransport.ForgetSyncState(input.EnvironmentID)
			if syncErr := h.environmentService.SyncRemoteDestinationsToEnvironment(activityCtx, input.EnvironmentID); syncErr != nil {
				refusal, answered := errors.AsType[*agent.StatusError](syncErr)
				if slices.ContainsFunc(input.Body.Policies, func(policy types.UpdateBackupPolicy) bool {
					return policy.S3Enabled && (!answered || refusal.StatusCode != http.StatusConflict || bytes.Contains(refusal.Body, []byte(strings.TrimSpace(policy.S3DestinationID))))
				}) {
					errorStatus = http.StatusBadGateway
					return fmt.Errorf("failed to synchronize remote destinations to environment: %w", syncErr)
				}
				slog.WarnContext(activityCtx, "remote destination sync failed before a volume backup policy write that does not need it", "environmentId", input.EnvironmentID, "error", syncErr)
			}
			remotePath := fmt.Sprintf("/api/agents/0/volumes/%s/backups/policy", url.PathEscape(input.VolumeName))
			remoteResponse, proxyErr = handlerutil.RemoteJSONProxy(
				h.environmentService.ProxyJSONRequest,
			).JSON[types.ApiResponse[types.VolumeBackupPolicyCollection]](
				context.WithValue(activityCtx, middleware.ContextKeyForwardPermissions, true),
				input.EnvironmentID,
				http.MethodPut,
				remotePath,
				input.Body,
			)
			return proxyErr
		}
		var updateErr error
		policies, updateErr = h.service.UpdateBackupPolicies(activityCtx, input.VolumeName, input.Body.Policies)
		return updateErr
	})
	if proxyErr != nil {
		return nil, proxyErr
	}
	if err != nil {
		if errorStatus == http.StatusBadGateway {
			return nil, huma.NewError(errorStatus, err.Error())
		}
		if errors.Is(err, common.ErrValidation) || errors.Is(err, common.ErrConflict) {
			return nil, handlerutil.APIError(err)
		}
		return nil, huma.Error400BadRequest(err.Error())
	}
	if remoteResponse != nil {
		return &handlerutil.Out[types.VolumeBackupPolicyCollection]{Body: *remoteResponse}, nil
	}
	return &handlerutil.Out[types.VolumeBackupPolicyCollection]{Body: types.ApiResponse[types.VolumeBackupPolicyCollection]{Success: true, Data: *policies}}, nil
}
