package notification

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"
	"golang.org/x/sync/errgroup"

	kit "kit.getarcane.app"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/sys/crypto"

	apnsInternal "getarcane.dev/arcane/v3/internal/apns"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	"getarcane.dev/arcane/v3/internal/notification/children/templates"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/logging"
	"getarcane.dev/arcane/v3/pkg/notifications"
	"getarcane.dev/arcane/v3/pkg/validation"
	"getarcane.dev/types/v3"
)

type (
	NotificationService struct {
		db              *database.DB
		config          *config.Config
		environmentSvc  *environmentInternal.EnvironmentService
		eventSvc        *eventInternal.EventService
		apnsSvc         *apnsInternal.ApnsService
		settingsService *settingsInternal.SettingsService
		templates       *templates.Service
	}

	// DeliveryProgress belongs to a single notification. A nil failed set means the first attempt.
	DeliveryProgress struct {
		failed     map[notifications.NotificationProvider]bool
		pushFailed bool
	}

	NotificationTarget struct {
		EnvironmentID   string
		EnvironmentName string
	}

	NotificationServiceParams struct {
		fx.In

		DB              *database.DB
		Config          *config.Config
		EnvironmentSvc  *environmentInternal.EnvironmentService
		EventSvc        *eventInternal.EventService
		APNSSvc         *apnsInternal.ApnsService
		SettingsService *settingsInternal.SettingsService
	}

	// Only vulnerabilities with a fixed version should trigger this notification.
	VulnerabilityNotificationPayload struct {
		CVEID            string // e.g. CVE-2024-1234
		CVELink          string // e.g. https://nvd.nist.gov/vuln/detail/CVE-2024-1234
		Severity         string // CRITICAL, HIGH, MEDIUM, LOW, UNKNOWN
		ImageName        string // e.g. nginx:latest
		FixedVersion     string
		PkgName          string
		InstalledVersion string
	}

	ContainerUpdateEvent struct {
		ContainerName string
		ImageRef      string
		OldDigest     string
		NewDigest     string
	}
)

const (
	notificationDispatchConcurrency          = 4
	notificationTestTypeSimple               = "simple"
	notificationTestTypeImageUpdate          = "image-update"
	notificationTestTypeBatchImageUpdate     = "batch-image-update"
	notificationTestTypeVulnerability        = "vulnerability-found"
	notificationTestTypePruneReport          = "prune-report"
	notificationTestTypeAutoHeal             = "auto-heal"
	notificationTestTypeMetricsAlert         = "metrics-alert"
	notificationTestTypeRiskAlert            = "risk-alert"
	notificationTestTypeContainerEvent       = "container-event"
	notificationTestTypeDeploymentSuccessful = "deployment-successful"
	notificationTestTypeDeploymentFailed     = "deployment-failed"
)

var (
	notificationCredentialFieldsByProvider = map[notifications.NotificationProvider][]string{
		notifications.NotificationProviderDiscord:  {"token"},
		notifications.NotificationProviderEmail:    {"smtpPassword"},
		notifications.NotificationProviderTelegram: {"botToken"},
		notifications.NotificationProviderSignal:   {"password", "token"},
		notifications.NotificationProviderSlack:    {"token"},
		notifications.NotificationProviderNtfy:     {"password"},
		notifications.NotificationProviderPushover: {"token"},
		notifications.NotificationProviderGotify:   {"token"},
		notifications.NotificationProviderMatrix:   {"password"},
		// The Google Chat webhook URL embeds its key and token, so the whole URL is a credential.
		notifications.NotificationProviderGoogleChat: {"webhookUrl"},
	}

	notificationTargetFieldByProvider = map[notifications.NotificationProvider]string{
		notifications.NotificationProviderEmail:  "smtpHost",
		notifications.NotificationProviderSignal: "host",
		notifications.NotificationProviderNtfy:   "host",
		notifications.NotificationProviderGotify: "host",
		notifications.NotificationProviderMatrix: "host",
	}

	notificationTestEventTypes = map[string]notifications.NotificationEventType{
		notificationTestTypeSimple:               "",
		notificationTestTypeImageUpdate:          notifications.NotificationEventImageUpdate,
		notificationTestTypeBatchImageUpdate:     notifications.NotificationEventImageUpdate,
		notificationTestTypeVulnerability:        notifications.NotificationEventVulnerabilityFound,
		notificationTestTypePruneReport:          notifications.NotificationEventPruneReport,
		notificationTestTypeAutoHeal:             notifications.NotificationEventAutoHeal,
		notificationTestTypeMetricsAlert:         notifications.NotificationEventMetricsAlert,
		notificationTestTypeRiskAlert:            notifications.NotificationEventRiskAlert,
		notificationTestTypeContainerEvent:       notifications.NotificationEventContainerDied,
		notificationTestTypeDeploymentSuccessful: notifications.NotificationEventDeploymentSuccessful,
		notificationTestTypeDeploymentFailed:     notifications.NotificationEventDeploymentFailed,
	}

	ErrUnauthorizedNotificationDispatch = errors.New("unauthorized notification dispatch")
	ErrUnsupportedDispatchKind          = errors.New("unsupported notification dispatch kind")

	notificationsSent = func() metric.Int64Counter {
		counter, err := otel.Meter(logging.InstrumentationName).Int64Counter("arcane.notifications.sent",
			metric.WithDescription("Notification provider sends by outcome"), metric.WithUnit("{notification}"))
		if err != nil {
			otel.Handle(err)
		}
		return counter
	}()
)

func logManagerDispatchNotification(ctx context.Context, target NotificationTarget, kind types.NotificationDispatchKind) {
	slog.InfoContext(ctx,
		"Manager dispatching notification on behalf of agent",
		"environmentId", target.EnvironmentID,
		"environmentName", target.EnvironmentName,
		"kind", string(kind),
	)
}

func NewNotificationService(p NotificationServiceParams) *NotificationService {
	return &NotificationService{
		db:              p.DB,
		config:          p.Config,
		environmentSvc:  p.EnvironmentSvc,
		eventSvc:        p.EventSvc,
		apnsSvc:         p.APNSSvc,
		settingsService: p.SettingsService,
		templates:       templates.NewService(p.Config.GetAppURL),
	}
}

func (s *NotificationService) ResolveNotificationTarget(ctx context.Context, environmentID string) (NotificationTarget, error) {
	trimmedEnvironmentID := cmp.Or(strings.TrimSpace(environmentID), "0")

	env, err := s.environmentSvc.GetEnvironmentByID(ctx, trimmedEnvironmentID)
	if err == nil && env != nil {
		return NotificationTarget{
			EnvironmentID:   env.ID,
			EnvironmentName: cmp.Or(strings.TrimSpace(env.Name), kit.Ternary(env.ID == "0", "Local Docker", "")),
		}, nil
	}
	if trimmedEnvironmentID != "0" {
		if err != nil {
			return NotificationTarget{}, fmt.Errorf("failed to resolve notification environment: %w", err)
		}
		return NotificationTarget{}, nil
	}
	if err != nil {
		slog.WarnContext(ctx, "Failed to resolve local environment, falling back to 'Local Docker'", "error", err)
	}

	return NotificationTarget{
		EnvironmentID:   "0",
		EnvironmentName: "Local Docker",
	}, nil
}

func (s *NotificationService) dispatchNotificationToManager(ctx context.Context, payload types.NotificationDispatchRequest) (types.NotificationDispatchResponse, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return types.NotificationDispatchResponse{}, fmt.Errorf("failed to marshal notification dispatch payload: %w", err)
	}

	if publishErr := agent.PublishEventToManager(ctx, &agent.TunnelEvent{
		Type:         agent.TunnelEventTypeNotificationDispatch,
		Title:        string(payload.Kind),
		MetadataJSON: body,
	}); publishErr != nil {
		return types.NotificationDispatchResponse{}, fmt.Errorf("failed to dispatch notification over agent tunnel: %w", publishErr)
	}
	return types.NotificationDispatchResponse{Message: "notification dispatched via agent tunnel", Delivered: 1}, nil
}

func (s *NotificationService) DispatchNotification(ctx context.Context, accessToken string, payload types.NotificationDispatchRequest) (types.NotificationDispatchResponse, error) {
	if s.config.AgentEnabled {
		return types.NotificationDispatchResponse{}, errors.New("notification dispatch is manager-only")
	}

	env, err := s.environmentSvc.ResolveEnvironmentByAccessToken(ctx, accessToken)
	if err != nil {
		if errors.Is(err, environmentInternal.ErrEnvironmentAccessTokenRequired) || errors.Is(err, environmentInternal.ErrInvalidEnvironmentAccessToken) {
			return types.NotificationDispatchResponse{}, ErrUnauthorizedNotificationDispatch
		}
		return types.NotificationDispatchResponse{}, err
	}
	if !env.Enabled {
		return types.NotificationDispatchResponse{}, ErrUnauthorizedNotificationDispatch
	}

	target := NotificationTarget{
		EnvironmentID:   env.ID,
		EnvironmentName: cmp.Or(strings.TrimSpace(env.Name), kit.Ternary(env.ID == "0", "Local Docker", "")),
	}
	return s.dispatchForTarget(ctx, target, payload)
}

// DispatchNotificationForEnvironment dispatches for an agent already identified by its agent tunnel session (#3002).
func (s *NotificationService) DispatchNotificationForEnvironment(ctx context.Context, environmentID string, payload types.NotificationDispatchRequest) (types.NotificationDispatchResponse, error) {
	if s.config.AgentEnabled {
		return types.NotificationDispatchResponse{}, errors.New("notification dispatch is manager-only")
	}

	target, err := s.ResolveNotificationTarget(ctx, environmentID)
	if err != nil {
		return types.NotificationDispatchResponse{}, err
	}

	return s.dispatchForTarget(ctx, target, payload)
}

func (s *NotificationService) dispatchForTarget(ctx context.Context, target NotificationTarget, payload types.NotificationDispatchRequest) (types.NotificationDispatchResponse, error) {
	delivered, err := s.deliverForTarget(ctx, target, payload)
	if err != nil && delivered == 0 {
		return types.NotificationDispatchResponse{}, err
	}
	if err != nil {
		slog.WarnContext(ctx, "Notification dispatch partially failed", "kind", payload.Kind, "delivered", delivered, "error", err)
		return types.NotificationDispatchResponse{
			Message:   "Notification dispatched with errors: " + err.Error(),
			Delivered: delivered,
		}, nil
	}
	return types.NotificationDispatchResponse{
		Message:   "Notification dispatched successfully",
		Delivered: delivered,
	}, nil
}

func (s *NotificationService) deliverForTarget(ctx context.Context, target NotificationTarget, payload types.NotificationDispatchRequest) (int, error) {
	switch payload.Kind {
	case types.NotificationDispatchKindImageUpdate:
		if payload.ImageUpdate == nil {
			return 0, common.Classify(common.ErrValidation, errors.New("image update payload is required"))
		}
		logManagerDispatchNotification(ctx, target, payload.Kind)
		imageUpdate := payload.ImageUpdate
		return s.sendImageUpdateNotificationForTarget(ctx, target, imageUpdate.ImageRef, &imageUpdate.UpdateInfo, notifications.NotificationEventImageUpdate)
	case types.NotificationDispatchKindBatchImageUpdate:
		if payload.BatchImageUpdate == nil {
			return 0, common.Classify(common.ErrValidation, errors.New("batch image update payload is required"))
		}
		logManagerDispatchNotification(ctx, target, payload.Kind)
		return s.sendBatchImageUpdateNotificationForTarget(ctx, target, payload.BatchImageUpdate.Updates)
	case types.NotificationDispatchKindContainerUpdate:
		if payload.ContainerUpdate == nil {
			return 0, common.Classify(common.ErrValidation, errors.New("container update payload is required"))
		}
		logManagerDispatchNotification(ctx, target, payload.Kind)
		update := payload.ContainerUpdate
		return s.sendContainerUpdateNotificationForTarget(ctx, target, update.ContainerName, update.ImageRef, update.OldDigest, update.NewDigest)
	case types.NotificationDispatchKindBatchContainerUpdate:
		if payload.BatchContainerUpdate == nil {
			return 0, common.Classify(common.ErrValidation, errors.New("batch container update payload is required"))
		}
		logManagerDispatchNotification(ctx, target, payload.Kind)
		entries := make([]notifications.ContainerUpdateBatchEntry, 0, len(payload.BatchContainerUpdate.Updates))
		for _, update := range payload.BatchContainerUpdate.Updates {
			entries = append(entries, notifications.ContainerUpdateBatchEntry{
				ContainerName: update.ContainerName,
				ImageRef:      update.ImageRef,
				OldDigest:     update.OldDigest,
				NewDigest:     update.NewDigest,
			})
		}
		return s.sendBatchContainerUpdateNotificationForTarget(ctx, target, entries)
	case types.NotificationDispatchKindVulnerabilityFound:
		if payload.VulnerabilityFound == nil {
			return 0, common.Classify(common.ErrValidation, errors.New("vulnerability payload is required"))
		}
		logManagerDispatchNotification(ctx, target, payload.Kind)
		return s.sendVulnerabilityNotificationForTarget(ctx, target, VulnerabilityNotificationPayload(*payload.VulnerabilityFound))
	case types.NotificationDispatchKindPruneReport:
		if payload.PruneReport == nil {
			return 0, common.Classify(common.ErrValidation, errors.New("prune report payload is required"))
		}
		logManagerDispatchNotification(ctx, target, payload.Kind)
		return s.sendPruneReportNotificationForTarget(ctx, target, &payload.PruneReport.Result)
	case types.NotificationDispatchKindAutoHeal:
		if payload.AutoHeal == nil {
			return 0, common.Classify(common.ErrValidation, errors.New("auto-heal payload is required"))
		}
		logManagerDispatchNotification(ctx, target, payload.Kind)
		return s.sendAutoHealNotificationForTarget(ctx, target, payload.AutoHeal.ContainerName, payload.AutoHeal.ContainerID)
	case types.NotificationDispatchKindMetricsAlert:
		if payload.MetricsAlert == nil {
			return 0, common.Classify(common.ErrValidation, errors.New("metrics alert payload is required"))
		}
		return s.sendMetricsAlertNotificationForTarget(ctx, target, *payload.MetricsAlert, nil)
	case types.NotificationDispatchKindRiskAlert:
		if payload.RiskAlert == nil {
			return 0, common.Classify(common.ErrValidation, errors.New("risk alert payload is required"))
		}
		return s.sendRiskAlertNotificationForTarget(ctx, target, *payload.RiskAlert)
	case types.NotificationDispatchKindDeployment:
		deployment := payload.Deployment
		if deployment == nil || strings.TrimSpace(deployment.Project) == "" || strings.TrimSpace(deployment.Source) == "" {
			return 0, common.Classify(common.ErrValidation, errors.New("deployment project and source are required"))
		}
		eventType := kit.Ternary(deployment.Failure == "", notifications.NotificationEventDeploymentSuccessful, notifications.NotificationEventDeploymentFailed)
		content := s.templates.Deployment(target.EnvironmentName, *deployment)
		content.Vars = notifications.EventVars(target.EnvironmentName, target.EnvironmentID, eventType)
		metadata := database.JSON{"eventType": string(eventType), "source": deployment.Source, "elapsed": deployment.Elapsed}
		return s.notifyEnabledProviders(ctx, target, eventType, deployment.Project, metadata, content, nil)
	case types.NotificationDispatchKindContainerEvent:
		if payload.ContainerEvent == nil {
			return 0, common.Classify(common.ErrValidation, errors.New("container event payload is required"))
		}
		logManagerDispatchNotification(ctx, target, payload.Kind)
		return s.sendContainerEventNotificationForTarget(ctx, target, *payload.ContainerEvent)
	default:
		return 0, fmt.Errorf("%s: %w", payload.Kind, ErrUnsupportedDispatchKind)
	}
}

func (s *NotificationService) GetAllSettings(ctx context.Context) ([]database.NotificationSetting, error) {
	notificationSettings, err := s.db.ListNotificationSettings(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get notification settings: %w", err)
	}
	return notificationSettings, nil
}

func (s *NotificationService) GetSettingsByProvider(ctx context.Context, provider notifications.NotificationProvider) (*database.NotificationSetting, error) {
	setting, err := s.db.GetNotificationSetting(ctx, string(provider))
	if err != nil {
		return nil, err
	}
	return &setting, nil
}

func (s *NotificationService) CreateOrUpdateSettings(ctx context.Context, provider notifications.NotificationProvider, enabled bool, localConfig database.JSON) (*database.NotificationSetting, error) {
	switch {
	case provider == notifications.NotificationProviderGeneric:
		genericConfig, decodeErr := notifications.DecodeConfig[notifications.GenericConfig](localConfig, "Generic")
		if decodeErr != nil {
			return nil, common.Classify(common.ErrValidation, decodeErr)
		}
		if validateErr := notifications.ValidateGenericPayloadTemplate(genericConfig); validateErr != nil {
			return nil, common.Classify(common.ErrInvalidNotificationPayloadTemplate, validateErr)
		}
	case provider == notifications.NotificationProviderEmail:
		emailConfig, decodeErr := notifications.DecodeConfig[notifications.EmailConfig](localConfig, "email")
		if decodeErr != nil {
			return nil, common.Classify(common.ErrValidation, decodeErr)
		}
		// A disabled provider keeps its template, so check it either way.
		if validateErr := s.templates.ValidateEmailTemplate(emailConfig.EmailTemplate); validateErr != nil {
			return nil, common.Classify(common.ErrInvalidNotificationEmailTemplate, validateErr)
		}
		if !enabled {
			break
		}
		if validateErr := notifications.ValidateEmailAddresses(emailConfig); validateErr != nil {
			return nil, common.Classify(common.ErrValidation, validateErr)
		}
	case enabled && provider == notifications.NotificationProviderTelegram:
		telegramConfig, decodeErr := notifications.DecodeConfig[notifications.TelegramConfig](localConfig, "Telegram")
		if decodeErr != nil {
			return nil, common.Classify(common.ErrValidation, decodeErr)
		}
		if validateErr := notifications.ValidateTelegramChatIDs(telegramConfig); validateErr != nil {
			return nil, common.Classify(common.ErrValidation, validateErr)
		}
	}

	var setting database.NotificationSetting
	save := func(q *database.Queries) error {
		existing, err := q.GetNotificationConfig(ctx, string(provider))
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("failed to get notification settings: %w", err)
		}

		encryptedConfig, err := encryptNotificationConfigCredentials(provider, localConfig, existing.Config)
		if err != nil {
			return err
		}
		if _, ok := encryptedConfig["events"]; !ok {
			if existingEvents, localOk := existing.Config["events"]; localOk {
				encryptedConfig["events"] = existingEvents
			}
		}

		setting, err = q.SaveNotificationSetting(ctx, database.SaveNotificationSettingParams{
			Provider: string(provider),
			Enabled:  &enabled,
			Config:   encryptedConfig,
			Now:      new(time.Now().UTC()),
			Previous: existing.Stored,
		})
		if err != nil {
			return fmt.Errorf("failed to save notification settings: %w", err)
		}
		return nil
	}

	err := save(s.db.Queries)
	for errors.Is(err, sql.ErrNoRows) {
		err = s.db.InTx(ctx, save)
	}
	if err != nil {
		return nil, err
	}
	return &setting, nil
}

func RedactNotificationConfigCredentials(provider notifications.NotificationProvider, localConfig database.JSON) database.JSON {
	redacted := cloneNotificationConfig(localConfig)
	for _, field := range notificationCredentialFieldsByProvider[provider] {
		value, ok := redacted[field]
		if !ok {
			continue
		}
		if value == "" {
			delete(redacted, field)
			continue
		}
		redacted[field] = ""
	}
	return redacted
}

// Kept separate from CreateOrUpdateSettings to stay under the gocognit limit.
func encryptNotificationConfigCredentials(provider notifications.NotificationProvider, localConfig, existingConfig database.JSON) (database.JSON, error) {
	encryptedConfig := cloneNotificationConfig(localConfig)

	// Switching auth mode drops the stored credential of the other mode.
	preserveConfig := cloneNotificationConfig(existingConfig)
	switch provider {
	case notifications.NotificationProviderSignal:
		user, _ := localConfig["user"].(string)
		password, _ := localConfig["password"].(string)
		token, _ := localConfig["token"].(string)
		if strings.TrimSpace(token) != "" {
			delete(preserveConfig, "password")
		}
		if strings.TrimSpace(user) != "" || strings.TrimSpace(password) != "" {
			delete(preserveConfig, "token")
		}
	case notifications.NotificationProviderEmail:
		if authMode, _ := localConfig["authMode"].(string); authMode == string(notifications.EmailAuthModeNone) {
			delete(preserveConfig, "smtpPassword")
		}
	case notifications.NotificationProviderNtfy:
		if password, ok := localConfig["password"]; ok && password == nil {
			delete(preserveConfig, "password")
			delete(encryptedConfig, "password")
		}
		if host, ok := localConfig["host"].(string); ok && strings.TrimSpace(host) == "" {
			encryptedConfig["host"] = notifications.DefaultNtfyHost
		}
	}

	if targetField := notificationTargetFieldByProvider[provider]; targetField != "" {
		currentTarget, _ := existingConfig[targetField].(string)
		if provider == notifications.NotificationProviderNtfy && strings.TrimSpace(currentTarget) == "" {
			currentTarget = notifications.DefaultNtfyHost
		}
		nextTarget, _ := encryptedConfig[targetField].(string)
		if strings.TrimSpace(nextTarget) == "" && strings.TrimSpace(currentTarget) != "" {
			nextTarget = currentTarget
			encryptedConfig[targetField] = currentTarget
		}

		storedCredentials := make(map[string]bool, len(notificationCredentialFieldsByProvider[provider]))
		updatedCredentials := make(map[string]bool, len(notificationCredentialFieldsByProvider[provider]))
		for _, field := range notificationCredentialFieldsByProvider[provider] {
			preservedValue, _ := preserveConfig[field].(string)
			updatedValue, _ := encryptedConfig[field].(string)
			storedCredentials[field] = preservedValue != ""
			updatedCredentials[field] = updatedValue != ""
		}

		if err := validation.ValidateCredentialTargetChange(
			targetField,
			currentTarget,
			new(nextTarget),
			func(value string) string {
				return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(value), "."))
			},
			storedCredentials,
			updatedCredentials,
		); err != nil {
			return nil, err
		}
	}

	for _, field := range notificationCredentialFieldsByProvider[provider] {
		value, _ := encryptedConfig[field].(string)
		if value == "" {
			if existingValue, ok := preserveConfig[field].(string); ok && existingValue != "" {
				encryptedConfig[field] = existingValue
			}
			continue
		}

		// Already-encrypted values are kept as is.
		if _, decryptErr := crypto.Decrypt(value); decryptErr == nil {
			continue
		}
		encrypted, err := crypto.Encrypt(value)
		if err != nil {
			return nil, fmt.Errorf("failed to encrypt notification credential %q: %w", field, err)
		}
		encryptedConfig[field] = encrypted
	}
	return encryptedConfig, nil
}

func cloneNotificationConfig(localConfig database.JSON) database.JSON {
	if localConfig == nil {
		return database.JSON{}
	}
	cloned := make(database.JSON, len(localConfig))
	maps.Copy(cloned, localConfig)
	return cloned
}

func (s *NotificationService) DeleteSettings(ctx context.Context, provider notifications.NotificationProvider) error {
	deleted, err := s.db.DeleteNotificationSetting(ctx, string(provider))
	if err != nil {
		return fmt.Errorf("failed to delete notification settings: %w", err)
	}
	if deleted == 0 {
		return common.Classify(common.ErrNotFound, fmt.Errorf("no notification settings are saved for %s", provider))
	}
	return nil
}

func (s *NotificationService) isEventEnabled(localConfig database.JSON, eventType notifications.NotificationEventType) bool {
	events, _ := localConfig["events"].(map[string]any)
	enabled, ok := events[string(eventType)].(bool)
	if !ok {
		return eventType.EnabledByDefault()
	}
	return enabled
}

func (s *NotificationService) send(
	ctx context.Context,
	target NotificationTarget,
	eventType notifications.NotificationEventType,
	setting *database.NotificationSetting,
	content notifications.Content,
) (handled bool, err error) {
	providerAttr := attribute.String("arcane.notification.provider", setting.Provider)
	ctx, span := otel.Tracer(logging.InstrumentationName).Start(ctx, "notification.send", trace.WithAttributes(
		providerAttr,
		attribute.String("arcane.notification.kind", string(eventType)),
		attribute.String("arcane.environment.id", target.EnvironmentID),
		attribute.Int64("arcane.notification.setting_id", int64(setting.ID)),
	))
	defer func() {
		// Delivery errors can embed webhook URLs whose paths hold secrets, so spans record only the error type.
		if err != nil {
			span.SetStatus(codes.Error, "notification delivery failed")
			span.SetAttributes(attribute.String("error.type", fmt.Sprintf("%T", err)))
		}
		span.End()
	}()

	content.AppURL = s.config.GetAppURL()
	handled, err = notifications.Deliver(ctx, notifications.NotificationProvider(setting.Provider), setting.Config, content)
	if handled {
		outcomeAttr := attribute.String("arcane.notification.outcome", kit.Ternary(err == nil, "success", "failure"))
		notificationsSent.Add(context.WithoutCancel(ctx), 1, metric.WithAttributes(providerAttr, outcomeAttr))
	}
	return handled, err
}

func (s *NotificationService) notifyEnabledProviders(
	ctx context.Context,
	target NotificationTarget,
	eventType notifications.NotificationEventType,
	logRef string,
	metadata database.JSON,
	content notifications.Content,
	progress *DeliveryProgress,
) (int, error) {
	notificationSettings, err := s.GetAllSettings(ctx)
	if err != nil {
		return 0, fmt.Errorf("failed to get notification settings: %w", err)
	}

	eligible := make([]database.NotificationSetting, 0, len(notificationSettings))
	for _, setting := range notificationSettings {
		if progress != nil && progress.failed != nil && !progress.failed[notifications.NotificationProvider(setting.Provider)] {
			continue
		}
		if kit.FromPtr(setting.Enabled) && s.isEventEnabled(setting.Config, eventType) {
			eligible = append(eligible, setting)
		}
	}

	sendPush := progress == nil || progress.failed == nil || progress.pushFailed
	if progress != nil {
		*progress = DeliveryProgress{failed: make(map[notifications.NotificationProvider]bool)}
	}
	handled := make([]bool, len(eligible))
	sendErrs := make([]error, len(eligible))
	var g errgroup.Group
	g.SetLimit(notificationDispatchConcurrency)
	for i := range eligible {
		g.Go(func() error {
			defer concurrency.RecoverToError(&sendErrs[i], "notification dispatch", "provider", eligible[i].Provider)
			handled[i] = true
			handled[i], sendErrs[i] = s.send(ctx, target, eventType, &eligible[i], content)
			return nil
		})
	}
	var errs []string
	if waitErr := g.Wait(); waitErr != nil {
		errs = append(errs, fmt.Sprintf("notification dispatch: %v", waitErr))
	}

	delivered := 0
	for i, setting := range eligible {
		if !handled[i] {
			slog.WarnContext(ctx, "Unknown notification provider", "provider", setting.Provider)
			continue
		}

		providerName := setting.Provider
		req := eventInternal.CreateEventRequest{
			Type:          eventInternal.EventTypeNotificationSend,
			Severity:      eventInternal.EventSeveritySuccess,
			Title:         "Notification sent via " + providerName,
			Description:   logRef,
			ResourceType:  new("notification"),
			ResourceName:  &providerName,
			EnvironmentID: &target.EnvironmentID,
			Metadata:      cloneNotificationConfig(metadata),
		}
		req.Metadata["provider"] = providerName
		req.Metadata["status"] = "success"
		if sendErrs[i] == nil {
			delivered++
		} else {
			if progress != nil {
				progress.failed[notifications.NotificationProvider(setting.Provider)] = true
			}
			msg := sendErrs[i].Error()
			errs = append(errs, fmt.Sprintf("%s: %s", providerName, msg))
			req.Severity = eventInternal.EventSeverityError
			req.Title = "Notification failed via " + providerName
			req.Description = fmt.Sprintf("%s: %s", logRef, msg)
			req.Metadata["status"] = "failed"
		}

		done := make(chan struct{})
		go func() {
			defer close(done)
			defer concurrency.RecoverToError(nil, "notification event logging", "provider", providerName)
			logCtx, cancelLog := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancelLog()
			if _, createErr := s.eventSvc.CreateEvent(logCtx, req); createErr != nil {
				slog.WarnContext(logCtx, "Failed to log notification event", "provider", providerName, "error", createErr.Error())
			}
		}()
		// Cancellation ends the caller's wait, not persistence of a completed attempt.
		select {
		case <-done:
		case <-ctx.Done():
		}
	}

	// A queued push counts as a delivery, so push-only setups still mark
	// updates notified instead of re-sending them on every poll.
	if sendPush {
		enqueued, enqueueErr := s.apnsSvc.Enqueue(context.WithoutCancel(ctx), target.EnvironmentID, target.EnvironmentName, eventType, logRef, metadata)
		if enqueueErr != nil {
			slog.WarnContext(ctx, "Failed to enqueue mobile push notification", "error", enqueueErr)
			if progress != nil {
				progress.pushFailed = true
				errs = append(errs, "mobile push: "+enqueueErr.Error())
			}
		}
		if enqueued {
			delivered++
		}
	}

	if len(errs) > 0 {
		return delivered, fmt.Errorf("notification errors: %s", strings.Join(errs, "; "))
	}
	return delivered, nil
}

func (s *NotificationService) SendBatchContainerUpdateNotification(ctx context.Context, entries []notifications.ContainerUpdateBatchEntry) error {
	if len(entries) == 0 {
		return nil
	}

	if s.config.AgentEnabled {
		updates := make([]types.NotificationDispatchContainerUpdate, 0, len(entries))
		for _, entry := range entries {
			updates = append(updates, types.NotificationDispatchContainerUpdate{
				ContainerName: entry.ContainerName,
				ImageRef:      entry.ImageRef,
				OldDigest:     entry.OldDigest,
				NewDigest:     entry.NewDigest,
			})
		}
		_, err := s.dispatchNotificationToManager(ctx, types.NotificationDispatchRequest{
			Kind:                 types.NotificationDispatchKindBatchContainerUpdate,
			BatchContainerUpdate: &types.NotificationDispatchBatchContainerUpdate{Updates: updates},
		})
		return err
	}

	target, err := s.ResolveNotificationTarget(ctx, "")
	if err != nil {
		return err
	}

	_, err = s.sendBatchContainerUpdateNotificationForTarget(ctx, target, entries)
	return err
}

func (s *NotificationService) sendBatchContainerUpdateNotificationForTarget(ctx context.Context, target NotificationTarget, entries []notifications.ContainerUpdateBatchEntry) (int, error) {
	containerNames := make([]string, 0, len(entries))
	for _, entry := range entries {
		containerNames = append(containerNames, entry.ContainerName)
	}

	metadata := database.JSON{
		"containerNames": containerNames,
		"updateCount":    len(entries),
		"eventType":      string(notifications.NotificationEventContainerUpdate),
		"batch":          true,
	}
	content := s.templates.BatchContainerUpdate(target.EnvironmentName, entries)
	content.Vars = notifications.EventVars(target.EnvironmentName, target.EnvironmentID, notifications.NotificationEventContainerUpdate)
	logRef := strings.Join(containerNames, ", ")
	return s.notifyEnabledProviders(ctx, target, notifications.NotificationEventContainerUpdate, logRef, metadata, content, nil)
}

func (s *NotificationService) sendImageUpdateNotificationForTarget(
	ctx context.Context,
	target NotificationTarget,
	imageRef string,
	updateInfo *types.ImageUpdateResponse,
	eventType notifications.NotificationEventType,
) (int, error) {
	metadata := database.JSON{
		"hasUpdate":     updateInfo.HasUpdate,
		"currentDigest": updateInfo.CurrentDigest,
		"latestDigest":  updateInfo.LatestDigest,
		"updateType":    updateInfo.UpdateType,
		"eventType":     string(eventType),
	}
	content := s.templates.ImageUpdate(target.EnvironmentName, imageRef, updateInfo)
	content.Vars = notifications.EventVars(target.EnvironmentName, target.EnvironmentID, eventType)
	return s.notifyEnabledProviders(ctx, target, eventType, imageRef, metadata, content, nil)
}

func (s *NotificationService) SendContainerUpdateNotification(ctx context.Context, update ContainerUpdateEvent) error {
	if s.config.AgentEnabled {
		_, err := s.dispatchNotificationToManager(ctx, types.NotificationDispatchRequest{
			Kind: types.NotificationDispatchKindContainerUpdate,
			ContainerUpdate: &types.NotificationDispatchContainerUpdate{
				ContainerName: update.ContainerName,
				ImageRef:      update.ImageRef,
				OldDigest:     update.OldDigest,
				NewDigest:     update.NewDigest,
			},
		})
		return err
	}

	target, err := s.ResolveNotificationTarget(ctx, "")
	if err != nil {
		return err
	}

	_, err = s.sendContainerUpdateNotificationForTarget(ctx, target, update.ContainerName, update.ImageRef, update.OldDigest, update.NewDigest)
	return err
}

func (s *NotificationService) sendContainerUpdateNotificationForTarget(ctx context.Context, target NotificationTarget, containerName, imageRef, oldDigest, newDigest string) (int, error) {
	metadata := database.JSON{
		"containerName": containerName,
		"oldDigest":     oldDigest,
		"newDigest":     newDigest,
		"eventType":     string(notifications.NotificationEventContainerUpdate),
	}
	content := s.templates.ContainerUpdate(target.EnvironmentName, containerName, imageRef, oldDigest, newDigest)
	content.Vars = notifications.EventVars(target.EnvironmentName, target.EnvironmentID, notifications.NotificationEventContainerUpdate)
	return s.notifyEnabledProviders(ctx, target, notifications.NotificationEventContainerUpdate, imageRef, metadata, content, nil)
}

// Only daily summary payloads are sent; legacy per-CVE payloads are ignored.
func (s *NotificationService) SendVulnerabilityNotification(ctx context.Context, payload VulnerabilityNotificationPayload) error {
	if !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(payload.CVEID)), "DAILY SUMMARY") {
		slog.InfoContext(ctx, "skipping legacy individual vulnerability notification payload", "cve", payload.CVEID)
		return nil
	}

	if s.config.AgentEnabled {
		_, err := s.dispatchNotificationToManager(ctx, types.NotificationDispatchRequest{
			Kind: types.NotificationDispatchKindVulnerabilityFound,
			VulnerabilityFound: &types.NotificationDispatchVulnerabilityFound{
				CVEID:            payload.CVEID,
				CVELink:          payload.CVELink,
				Severity:         payload.Severity,
				ImageName:        payload.ImageName,
				FixedVersion:     payload.FixedVersion,
				PkgName:          payload.PkgName,
				InstalledVersion: payload.InstalledVersion,
			},
		})
		return err
	}

	target, err := s.ResolveNotificationTarget(ctx, "")
	if err != nil {
		return err
	}

	_, err = s.sendVulnerabilityNotificationForTarget(ctx, target, payload)
	return err
}

func (s *NotificationService) sendVulnerabilityNotificationForTarget(ctx context.Context, target NotificationTarget, payload VulnerabilityNotificationPayload) (int, error) {
	metadata := database.JSON{
		"cveId":        payload.CVEID,
		"severity":     payload.Severity,
		"fixedVersion": payload.FixedVersion,
		"eventType":    string(notifications.NotificationEventVulnerabilityFound),
	}
	content := s.templates.Vulnerability(target.EnvironmentName, types.NotificationDispatchVulnerabilityFound(payload))
	content.Vars = notifications.EventVars(target.EnvironmentName, target.EnvironmentID, notifications.NotificationEventVulnerabilityFound)
	return s.notifyEnabledProviders(ctx, target, notifications.NotificationEventVulnerabilityFound, payload.ImageName, metadata, content, nil)
}

// Zero means no provider has this event enabled, so callers must not mark the updates notified.
func (s *NotificationService) SendBatchImageUpdateNotification(ctx context.Context, updates map[string]*types.ImageUpdateResponse) (int, error) {
	updatesWithChanges := maps.Clone(updates)
	maps.DeleteFunc(updatesWithChanges, func(_ string, update *types.ImageUpdateResponse) bool { return update == nil || !update.HasUpdate })
	if len(updatesWithChanges) == 0 {
		return 0, nil
	}

	if s.config.AgentEnabled {
		dispatchResponse, err := s.dispatchNotificationToManager(ctx, types.NotificationDispatchRequest{
			Kind: types.NotificationDispatchKindBatchImageUpdate,
			BatchImageUpdate: &types.NotificationDispatchBatchImageUpdate{
				Updates: updatesWithChanges,
			},
		})
		if err != nil {
			return 0, err
		}
		return dispatchResponse.Delivered, nil
	}

	target, err := s.ResolveNotificationTarget(ctx, "")
	if err != nil {
		return 0, err
	}

	return s.sendBatchImageUpdateNotificationForTarget(ctx, target, updatesWithChanges)
}

func (s *NotificationService) sendBatchImageUpdateNotificationForTarget(ctx context.Context, target NotificationTarget, updates map[string]*types.ImageUpdateResponse) (int, error) {
	updatesWithChanges := maps.Clone(updates)
	maps.DeleteFunc(updatesWithChanges, func(_ string, update *types.ImageUpdateResponse) bool { return update == nil || !update.HasUpdate })
	if len(updatesWithChanges) == 0 {
		return 0, nil
	}

	metadata := database.JSON{
		"updateCount": len(updatesWithChanges),
		"eventType":   string(notifications.NotificationEventImageUpdate),
		"batch":       true,
	}
	content := s.templates.BatchImageUpdate(
		target.EnvironmentName,
		updatesWithChanges,
		s.settingsService.GetSettingsConfig().NotificationsIncludeReleaseLinks.IsTrue(),
	)
	content.Vars = notifications.EventVars(target.EnvironmentName, target.EnvironmentID, notifications.NotificationEventImageUpdate)
	return s.notifyEnabledProviders(ctx, target, notifications.NotificationEventImageUpdate, strings.Join(slices.Sorted(maps.Keys(updatesWithChanges)), ", "), metadata, content, nil)
}

func (s *NotificationService) SendPruneReportNotification(ctx context.Context, result *types.PruneAllResult) error {
	if result == nil {
		slog.InfoContext(ctx, "skipping prune report notification because no prune result was reported")
		return nil
	}

	hasChanges := result.SpaceReclaimed > 0 ||
		len(result.ContainersPruned) > 0 ||
		len(result.ImagesDeleted) > 0 ||
		len(result.VolumesDeleted) > 0 ||
		len(result.NetworksDeleted) > 0
	hasErrors := len(result.Errors) > 0
	if !hasChanges && !hasErrors {
		slog.InfoContext(ctx, "skipping prune report notification because no resources were pruned and no errors were reported")
		return nil
	}
	if !hasChanges {
		slog.WarnContext(ctx, "sending prune report notification with errors but no resources were pruned", "errorCount", len(result.Errors))
	}

	if s.config.AgentEnabled {
		_, err := s.dispatchNotificationToManager(ctx, types.NotificationDispatchRequest{
			Kind: types.NotificationDispatchKindPruneReport,
			PruneReport: &types.NotificationDispatchPruneReport{
				Result: *result,
			},
		})
		return err
	}

	target, err := s.ResolveNotificationTarget(ctx, "")
	if err != nil {
		return err
	}

	_, err = s.sendPruneReportNotificationForTarget(ctx, target, result)
	return err
}

func (s *NotificationService) sendPruneReportNotificationForTarget(ctx context.Context, target NotificationTarget, result *types.PruneAllResult) (int, error) {
	metadata := database.JSON{
		"spaceReclaimed": result.SpaceReclaimed,
		"eventType":      string(notifications.NotificationEventPruneReport),
	}
	content := s.templates.PruneReport(target.EnvironmentName, result)
	content.Vars = notifications.EventVars(target.EnvironmentName, target.EnvironmentID, notifications.NotificationEventPruneReport)
	return s.notifyEnabledProviders(ctx, target, notifications.NotificationEventPruneReport, "System Prune Report", metadata, content, nil)
}

func (s *NotificationService) SendAutoHealNotification(ctx context.Context, containerName, containerID string) error {
	if s.config.AgentEnabled {
		_, err := s.dispatchNotificationToManager(ctx, types.NotificationDispatchRequest{
			Kind: types.NotificationDispatchKindAutoHeal,
			AutoHeal: &types.NotificationDispatchAutoHeal{
				ContainerName: containerName,
				ContainerID:   containerID,
			},
		})
		return err
	}

	target, err := s.ResolveNotificationTarget(ctx, "")
	if err != nil {
		return err
	}

	_, err = s.sendAutoHealNotificationForTarget(ctx, target, containerName, containerID)
	return err
}

func (s *NotificationService) SendDeploymentNotification(ctx context.Context, deployment types.NotificationDispatchDeployment) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	payload := types.NotificationDispatchRequest{Kind: types.NotificationDispatchKindDeployment, Deployment: &deployment}
	var err error
	if s.config.AgentEnabled {
		_, err = s.dispatchNotificationToManager(ctx, payload)
	} else {
		_, err = s.DispatchNotificationForEnvironment(ctx, "0", payload)
	}
	if err != nil {
		slog.WarnContext(ctx, "Deployment notification failed", "project", deployment.Project, "error", err)
	}
}

func (s *NotificationService) SendContainerEventNotification(ctx context.Context, containerEvent types.NotificationDispatchContainerEvent) error {
	if s.config.AgentEnabled {
		_, err := s.dispatchNotificationToManager(ctx, types.NotificationDispatchRequest{
			Kind:           types.NotificationDispatchKindContainerEvent,
			ContainerEvent: &containerEvent,
		})
		return err
	}

	target, err := s.ResolveNotificationTarget(ctx, "")
	if err != nil {
		return err
	}

	_, err = s.sendContainerEventNotificationForTarget(ctx, target, containerEvent)
	return err
}

func (s *NotificationService) sendContainerEventNotificationForTarget(ctx context.Context, target NotificationTarget, containerEvent types.NotificationDispatchContainerEvent) (int, error) {
	eventType := notifications.NotificationEventType(containerEvent.EventType)
	switch eventType {
	case notifications.NotificationEventContainerOOM, notifications.NotificationEventContainerDied, notifications.NotificationEventContainerUnhealthy:
	default:
		return 0, common.Classify(common.ErrValidation, fmt.Errorf("unsupported container event type %q", containerEvent.EventType))
	}
	metadata := database.JSON{
		"containerID": containerEvent.ContainerID,
		"eventType":   containerEvent.EventType,
	}
	if containerEvent.ExitCode != "" {
		metadata["exitCode"] = containerEvent.ExitCode
	}
	content := s.templates.ContainerEvent(target.EnvironmentName, containerEvent.ContainerName, eventType, containerEvent.ExitCode)
	content.Vars = notifications.EventVars(target.EnvironmentName, target.EnvironmentID, eventType)
	return s.notifyEnabledProviders(ctx, target, eventType, containerEvent.ContainerName, metadata, content, nil)
}

func (s *NotificationService) sendAutoHealNotificationForTarget(ctx context.Context, target NotificationTarget, containerName, containerID string) (int, error) {
	metadata := database.JSON{
		"containerID": containerID,
		"eventType":   string(notifications.NotificationEventAutoHeal),
	}
	content := s.templates.AutoHeal(target.EnvironmentName, containerName)
	content.Vars = notifications.EventVars(target.EnvironmentName, target.EnvironmentID, notifications.NotificationEventAutoHeal)
	return s.notifyEnabledProviders(ctx, target, notifications.NotificationEventAutoHeal, containerName, metadata, content, nil)
}

// SendMetricsAlertNotification reports a host metric crossing or recovering from its threshold; agents forward it to the manager.
func (s *NotificationService) SendMetricsAlertNotification(ctx context.Context, alert types.NotificationDispatchMetricsAlert, progress *DeliveryProgress) error {
	if s.config.AgentEnabled {
		_, err := s.dispatchNotificationToManager(ctx, types.NotificationDispatchRequest{
			Kind:         types.NotificationDispatchKindMetricsAlert,
			MetricsAlert: &alert,
		})
		return err
	}

	target, err := s.ResolveNotificationTarget(ctx, "")
	if err != nil {
		return err
	}

	_, err = s.sendMetricsAlertNotificationForTarget(ctx, target, alert, progress)
	return err
}

func (s *NotificationService) sendMetricsAlertNotificationForTarget(
	ctx context.Context,
	target NotificationTarget,
	alert types.NotificationDispatchMetricsAlert,
	progress *DeliveryProgress,
) (int, error) {
	metadata := database.JSON{
		"metric":    string(alert.Metric),
		"value":     alert.Value,
		"threshold": alert.Threshold,
		"resolved":  alert.Resolved,
		"eventType": string(notifications.NotificationEventMetricsAlert),
	}
	content := s.templates.MetricsAlert(target.EnvironmentName, alert)
	content.Vars = notifications.EventVars(target.EnvironmentName, target.EnvironmentID, notifications.NotificationEventMetricsAlert)
	return s.notifyEnabledProviders(ctx, target, notifications.NotificationEventMetricsAlert, notifications.MetricsAlertLabel(alert), metadata, content, progress)
}

// SendRiskAlertNotification reports the risk score reaching its threshold; it fails only when no provider got the alert.
func (s *NotificationService) SendRiskAlertNotification(ctx context.Context, alert types.NotificationDispatchRiskAlert) error {
	payload := types.NotificationDispatchRequest{Kind: types.NotificationDispatchKindRiskAlert, RiskAlert: &alert}
	var err error
	if s.config.AgentEnabled {
		_, err = s.dispatchNotificationToManager(ctx, payload)
	} else {
		_, err = s.DispatchNotificationForEnvironment(ctx, types.LocalDockerEnvironmentID, payload)
	}
	return err
}

func (s *NotificationService) sendRiskAlertNotificationForTarget(ctx context.Context, target NotificationTarget, alert types.NotificationDispatchRiskAlert) (int, error) {
	metadata := database.JSON{
		"score":           alert.Score,
		"threshold":       alert.Threshold,
		"vulnerabilityId": alert.VulnerabilityID,
		"imageName":       alert.ImageName,
		"eventType":       string(notifications.NotificationEventRiskAlert),
	}
	content := s.templates.RiskAlert(target.EnvironmentName, alert)
	content.Vars = notifications.EventVars(target.EnvironmentName, target.EnvironmentID, notifications.NotificationEventRiskAlert)
	return s.notifyEnabledProviders(ctx, target, notifications.NotificationEventRiskAlert, fmt.Sprintf("Risk score %d of 100", alert.Score), metadata, content, nil)
}

func normalizeNotificationTestType(raw string) (string, notifications.NotificationEventType, error) {
	testType := cmp.Or(strings.TrimSpace(raw), notificationTestTypeSimple)
	eventType, ok := notificationTestEventTypes[testType]
	if !ok {
		return "", "", common.Classify(common.ErrBadRequest, fmt.Errorf("unsupported notification test type: %s", testType))
	}
	return testType, eventType, nil
}

func (s *NotificationService) TestNotification(ctx context.Context, provider notifications.NotificationProvider, testType string) (string, error) {
	setting, err := s.GetSettingsByProvider(ctx, provider)
	if errors.Is(err, sql.ErrNoRows) {
		return "", common.Classify(common.ErrBadRequest, fmt.Errorf("please save your %s settings before testing", provider))
	}
	if err != nil {
		return "", fmt.Errorf("please save your %s settings before testing", provider)
	}
	testType, eventType, err := normalizeNotificationTestType(testType)
	if err != nil {
		return "", err
	}

	var warning string
	switch {
	case !kit.FromPtr(setting.Enabled):
		warning = setting.Provider + " is disabled, so real notifications will not send"
	case eventType != "" && !s.isEventEnabled(setting.Config, eventType):
		warning = fmt.Sprintf("%s events are disabled for %s, so real notifications will not send", eventType, setting.Provider)
	case eventType == "" && !slices.ContainsFunc(notifications.AllNotificationEventTypes, func(candidate notifications.NotificationEventType) bool {
		return s.isEventEnabled(setting.Config, candidate)
	}):
		warning = fmt.Sprintf("no events are subscribed for %s, so real notifications will not send", setting.Provider)
	}

	target, err := s.ResolveNotificationTarget(ctx, "0")
	if err != nil {
		return "", err
	}

	content := s.testContent(target.EnvironmentName, provider, testType)

	// Event vars let the test exercise a generic payload template; the simple test renders image-update content.
	testEventType := cmp.Or(eventType, notifications.NotificationEventImageUpdate)
	content.Vars = notifications.EventVars(target.EnvironmentName, target.EnvironmentID, testEventType)
	handled, sendErr := s.send(ctx, target, testEventType, setting, content)
	if !handled {
		return "", fmt.Errorf("unknown provider: %s", provider)
	}
	if sendErr != nil && !errors.Is(sendErr, common.ErrValidation) {
		return "", common.NewAPIError(sendErr.Error(), common.APIErrorCodeInternalServerError, http.StatusBadGateway)
	}
	return warning, sendErr
}

// PreviewEmailTemplate renders a test type's sample email with a custom template, or the default for any empty part.
func (s *NotificationService) PreviewEmailTemplate(ctx context.Context, custom types.EmailTemplate, testType string) (string, string, error) {
	testType, _, err := normalizeNotificationTestType(testType)
	if err != nil {
		return "", "", err
	}
	target, err := s.ResolveNotificationTarget(ctx, "0")
	if err != nil {
		return "", "", err
	}
	// Strict, so an invalid custom part shows its error instead of falling back to the default layout.
	subject, html, err := s.testContent(target.EnvironmentName, notifications.NotificationProviderEmail, testType).RenderEmail(ctx, notifications.EmailRenderOptions{
		Template: custom,
		Strict:   true,
	})
	if err != nil {
		return "", "", common.Classify(common.ErrInvalidNotificationEmailTemplate, err)
	}
	return subject, html, nil
}

// testContent builds the sample notification each test type sends, also used to preview email templates.
func (s *NotificationService) testContent(environmentName string, provider notifications.NotificationProvider, testType string) notifications.Content {
	switch {
	case provider == notifications.NotificationProviderEmail && testType == notificationTestTypeSimple:
		return s.templates.TestEmail(environmentName)
	case testType == notificationTestTypeVulnerability:
		return s.templates.Vulnerability(environmentName, types.NotificationDispatchVulnerabilityFound{
			CVEID:        "Daily Summary - " + time.Now().UTC().Format("2006-01-02"),
			Severity:     "Critical:1 High:3 Medium:2 Low:1 Unknown:0",
			ImageName:    "5 image(s) scanned, 2 with fixable vulnerabilities",
			FixedVersion: "7 fixable vulnerability record(s)",
			PkgName:      "CVE-2025-1234, CVE-2025-5678, CVE-2026-0001",
		})
	case testType == notificationTestTypeAutoHeal:
		return s.templates.AutoHeal(environmentName, "test-container")
	case testType == notificationTestTypeMetricsAlert:
		return s.templates.MetricsAlert(environmentName, types.NotificationDispatchMetricsAlert{
			Metric:          types.MetricsAlertMetricCPU,
			Value:           94.2,
			Threshold:       90,
			DurationMinutes: 5,
			Resolved:        false,
		})
	case testType == notificationTestTypeRiskAlert:
		return s.templates.RiskAlert(environmentName, types.NotificationDispatchRiskAlert{
			VulnerabilityID: "CVE-2025-1234",
			ImageName:       "nginx:latest",
			Score:           92,
			Threshold:       90,
		})
	case testType == notificationTestTypeDeploymentSuccessful || testType == notificationTestTypeDeploymentFailed:
		return s.templates.Deployment(environmentName, types.NotificationDispatchDeployment{
			Project:         "test-project",
			Source:          "GitOps",
			Revision:        &types.DeploymentRevision{Repository: "example/app", Branch: "main", PreviousCommit: "a1b2c3d", Commit: "d4e5f6a", Message: "Update web service"},
			ChangedServices: []string{"web: nginx:1.27 → nginx:1.28"},
			Elapsed:         "12s",
			Failure:         kit.Ternary(testType == notificationTestTypeDeploymentFailed, "Web service failed its health check", ""),
		})
	case testType == notificationTestTypeContainerEvent:
		return s.templates.ContainerEvent(environmentName, "test-container", notifications.NotificationEventContainerDied, "1")
	case testType == notificationTestTypePruneReport:
		return s.templates.PruneReport(environmentName, &types.PruneAllResult{
			Success:                  true,
			ContainersPruned:         []string{"a1b2c3d4e5f6", "f6e5d4c3b2a1"},
			ImagesDeleted:            []string{"sha256:1111111111111111111111111111111111111111111111111111111111111111"},
			VolumesDeleted:           []string{"arcane_test_volume"},
			NetworksDeleted:          []string{"arcane_test_network"},
			SpaceReclaimed:           3825205248,
			ContainerSpaceReclaimed:  503316480,
			ImageSpaceReclaimed:      2449473536,
			VolumeSpaceReclaimed:     641728512,
			BuildCacheSpaceReclaimed: 230162432,
			Errors:                   []string{},
		})
	case testType == notificationTestTypeBatchImageUpdate:
		return s.templates.BatchImageUpdate(environmentName, map[string]*types.ImageUpdateResponse{
			"nginx:latest": {
				HasUpdate:      true,
				UpdateType:     "digest",
				CurrentDigest:  "sha256:abc123def456789012345678901234567890",
				LatestDigest:   "sha256:xyz789ghi012345678901234567890123456",
				CheckTime:      time.Now(),
				ResponseTimeMs: 100,
				ReleaseURL:     "https://github.com/nginx/nginx/releases",
			},
			"postgres:16-alpine": {
				HasUpdate:      true,
				UpdateType:     "digest",
				CurrentDigest:  "sha256:def456abc123789012345678901234567890",
				LatestDigest:   "sha256:ghi789xyz012345678901234567890123456",
				CheckTime:      time.Now(),
				ResponseTimeMs: 120,
			},
			"redis:7.2-alpine": {
				HasUpdate:      true,
				UpdateType:     "digest",
				CurrentDigest:  "sha256:123456789abc012345678901234567890def",
				LatestDigest:   "sha256:456789012def345678901234567890123abc",
				CheckTime:      time.Now(),
				ResponseTimeMs: 95,
			},
		}, true)
	default:
		imageRef := kit.Ternary(testType == notificationTestTypeSimple, "test/image:latest", "nginx:latest")
		return s.templates.ImageUpdate(environmentName, imageRef, &types.ImageUpdateResponse{
			HasUpdate:      true,
			UpdateType:     "digest",
			CurrentDigest:  "sha256:abc123def456789012345678901234567890",
			LatestDigest:   "sha256:xyz789ghi012345678901234567890123456",
			CheckTime:      time.Now(),
			ResponseTimeMs: 100,
		})
	}
}
