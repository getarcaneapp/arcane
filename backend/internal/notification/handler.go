package notification

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/internal/notification/children/templates"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/notifications"
	"getarcane.dev/types/v3"
)

type (
	NotificationHandler struct {
		notificationService *NotificationService
		config              *config.Config
	}

	GetAllNotificationSettingsOutput struct {
		Body []types.NotificationSettings
	}

	GetNotificationSettingsInput struct {
		Provider string `path:"provider" doc:"Provider"`
	}

	GetNotificationSettingsOutput struct {
		Body types.NotificationSettings
	}

	CreateOrUpdateNotificationSettingsInput struct {
		types.Create[types.NotificationSettings]
	}

	CreateOrUpdateNotificationSettingsOutput struct {
		Body types.NotificationSettings
	}

	DeleteNotificationSettingsInput struct {
		Provider string `path:"provider" doc:"Provider"`
	}

	NotificationSettingsActionInput struct {
		Provider string `path:"provider" doc:"Provider"`
		Action   string `query:"action" required:"true" enum:"test" doc:"Notification settings action"`
		Type     string `query:"type" default:"simple"`
	}

	DispatchNotificationInput struct {
		Body   types.NotificationDispatchRequest
		APIKey string `header:"X-API-Key" doc:"Remote environment access token"`
	}

	PreviewEmailTemplateInput struct {
		Body types.EmailTemplatePreviewRequest
	}
)

func toNotificationSettingsDTO(setting database.NotificationSetting) types.NotificationSettings {
	//exhaustruct:enforce
	return types.NotificationSettings{
		ID:       setting.ID,
		Provider: types.NotificationProvider(setting.Provider),
		Enabled:  kit.FromPtr(setting.Enabled),
		Config:   types.JsonObject(RedactNotificationConfigCredentials(notifications.NotificationProvider(setting.Provider), setting.Config)),
	}
}

func (h *NotificationHandler) rejectOnAgent() error {
	if h.config.AgentEnabled {
		return huma.Error400BadRequest("notifications are managed on the Arcane manager")
	}
	return nil
}

func (h *NotificationHandler) GetAllNotificationSettings(ctx context.Context, _ *struct{}) (*GetAllNotificationSettingsOutput, error) {
	if err := h.rejectOnAgent(); err != nil {
		return nil, err
	}
	settings, err := h.notificationService.GetAllSettings(ctx)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to list notification settings: " + err.Error())
	}

	responses := make([]types.NotificationSettings, len(settings))
	for i, setting := range settings {
		responses[i] = toNotificationSettingsDTO(setting)
	}

	return &GetAllNotificationSettingsOutput{Body: responses}, nil
}

func (h *NotificationHandler) GetNotificationSettings(ctx context.Context, input *GetNotificationSettingsInput) (*GetNotificationSettingsOutput, error) {
	if err := h.rejectOnAgent(); err != nil {
		return nil, err
	}
	provider := notifications.NotificationProvider(input.Provider)

	settings, err := h.notificationService.GetSettingsByProvider(ctx, provider)
	if err != nil {
		return nil, huma.Error404NotFound("Settings not found")
	}

	return &GetNotificationSettingsOutput{Body: toNotificationSettingsDTO(*settings)}, nil
}

func (h *NotificationHandler) CreateOrUpdateNotificationSettings(ctx context.Context, input *CreateOrUpdateNotificationSettingsInput) (*CreateOrUpdateNotificationSettingsOutput, error) {
	if err := h.rejectOnAgent(); err != nil {
		return nil, err
	}
	provider := notifications.NotificationProvider(input.Body.Provider)
	if !notifications.IsValidNotificationProvider(provider) {
		return nil, huma.Error400BadRequest("invalid provider")
	}

	settings, err := h.notificationService.CreateOrUpdateSettings(
		ctx,
		provider,
		input.Body.Enabled,
		database.JSON(input.Body.Config),
	)
	if err != nil {
		apiErr := common.ToAPIError(err)
		if apiErr.HTTPStatus() == http.StatusInternalServerError {
			return nil, huma.Error500InternalServerError("Failed to update notification settings")
		}
		return nil, handlerutil.APIError(err)
	}

	return &CreateOrUpdateNotificationSettingsOutput{Body: toNotificationSettingsDTO(*settings)}, nil
}

func (h *NotificationHandler) DeleteNotificationSettings(ctx context.Context, input *DeleteNotificationSettingsInput) (*handlerutil.Out[types.MessageResponse], error) {
	if err := h.rejectOnAgent(); err != nil {
		return nil, err
	}
	provider := notifications.NotificationProvider(input.Provider)

	if err := h.notificationService.DeleteSettings(ctx, provider); err != nil {
		return nil, handlerutil.APIError(err)
	}

	return handlerutil.MessageOutput("Settings deleted successfully", ""), nil
}

func (h *NotificationHandler) TestNotification(ctx context.Context, input *NotificationSettingsActionInput) (*handlerutil.Out[types.NotificationTestResponse], error) {
	if err := h.rejectOnAgent(); err != nil {
		return nil, err
	}
	provider := notifications.NotificationProvider(input.Provider)

	warning, err := h.notificationService.TestNotification(ctx, provider, input.Type)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to send test notification: "+apiErr.Message)
	}

	//exhaustruct:enforce
	return handlerutil.OK(types.NotificationTestResponse{
		Message: "Test notification sent successfully",
		Warning: warning,
	}), nil
}

func (h *NotificationHandler) GetDefaultEmailTemplate(_ context.Context, _ *struct{}) (*handlerutil.Out[types.EmailTemplate], error) {
	if err := h.rejectOnAgent(); err != nil {
		return nil, err
	}
	return handlerutil.OK(templates.DefaultEmailTemplate()), nil
}

func (h *NotificationHandler) PreviewEmailTemplate(ctx context.Context, input *PreviewEmailTemplateInput) (*handlerutil.Out[types.EmailTemplatePreview], error) {
	if err := h.rejectOnAgent(); err != nil {
		return nil, err
	}
	subject, html, err := h.notificationService.PreviewEmailTemplate(ctx, input.Body.EmailTemplate, input.Body.Type)
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	//exhaustruct:enforce
	return handlerutil.OK(types.EmailTemplatePreview{Subject: subject, HTML: html}), nil
}

func (h *NotificationHandler) DispatchNotification(ctx context.Context, input *DispatchNotificationInput) (*handlerutil.Out[types.NotificationDispatchResponse], error) {
	if err := h.rejectOnAgent(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(input.APIKey) == "" {
		return nil, huma.Error401Unauthorized("missing remote agent access token")
	}
	dispatchResponse, err := h.notificationService.DispatchNotification(ctx, input.APIKey, input.Body)
	if err != nil {
		if errors.Is(err, ErrUnsupportedDispatchKind) {
			return nil, huma.Error400BadRequest("unsupported dispatch kind")
		}
		if errors.Is(err, ErrUnauthorizedNotificationDispatch) {
			return nil, huma.Error401Unauthorized("unauthorized")
		}
		if errors.Is(err, common.ErrValidation) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return nil, huma.Error500InternalServerError("dispatch failed")
	}

	return handlerutil.OK(dispatchResponse), nil
}
