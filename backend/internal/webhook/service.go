package webhook

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/containerd/errdefs"
	"go.uber.org/fx"
	"gorm.io/gorm"

	kit "kit.getarcane.app"
	"kit.getarcane.app/concurrency"
	dockertypes "kit.getarcane.app/docker/types"
	"kit.getarcane.app/normalization"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/common"
	containerInternal "getarcane.dev/arcane/v3/internal/container"
	"getarcane.dev/arcane/v3/internal/database"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	gitopsInternal "getarcane.dev/arcane/v3/internal/gitops"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	updaterInternal "getarcane.dev/arcane/v3/internal/updater"
	variableInternal "getarcane.dev/arcane/v3/internal/variable"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

type (
	remoteWebhookTarget struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}

	remoteWebhookCall struct {
		Method     string
		Path       string
		Body       []byte
		WantResult bool
		WantCheck  bool
	}

	webhookActivityConfig struct {
		ActivityType    types.ActivityType
		Step            string
		StartMessage    string
		WriterStep      string
		CompleteMessage string
		Queue           bool
		ProgressWriter  bool
	}

	WebhookService struct {
		tokenHashes map[string]struct{}

		db                 *database.DB
		containerService   *containerInternal.ContainerService
		updaterService     *updaterInternal.UpdaterService
		projectService     *projectInternal.ProjectService
		gitOpsSyncService  *gitopsInternal.GitOpsSyncService
		eventService       *eventInternal.EventService
		activityService    activity.Service
		environmentService *environmentInternal.EnvironmentService
		variableService    *variableInternal.VariableService

		actions      sync.WaitGroup
		tokenMu      sync.RWMutex
		tokenWriteMu sync.Mutex
	}

	WebhookServiceParams struct {
		fx.In

		DB                 *database.DB
		ContainerService   *containerInternal.ContainerService
		UpdaterService     *updaterInternal.UpdaterService
		ProjectService     *projectInternal.ProjectService
		GitOpsSyncService  *gitopsInternal.GitOpsSyncService
		EventService       *eventInternal.EventService
		ActivityService    activity.Service
		EnvironmentService *environmentInternal.EnvironmentService
		VariableService    *variableInternal.VariableService
	}
)

const (
	webhookTokenPrefix    = "arc_wh_"
	webhookTokenLength    = 32 // raw bytes → 64 hex chars
	webhookTokenPrefixLen = 8  // chars of the hex portion used as lookup prefix
	// hex length of a generated token's ciphertext: GCM nonce (12) + encrypted secretHex + GCM tag (16)
	webhookTokenHexLen = 2 * (12 + webhookTokenLength*2 + 16)
)

var (
	webhookPagination = pagination.Config[types.Webhook]{
		SearchAccessors: []pagination.SearchAccessor[types.Webhook]{
			func(wh types.Webhook) (string, error) {
				return wh.ID, nil
			},
			func(wh types.Webhook) (string, error) {
				return wh.Name, nil
			},
			func(wh types.Webhook) (string, error) {
				return wh.TargetName, nil
			},
			func(wh types.Webhook) (string, error) {
				return wh.TargetType, nil
			},
			func(wh types.Webhook) (string, error) {
				return wh.ActionType, nil
			},
			func(wh types.Webhook) (string, error) {
				return wh.TokenPrefix, nil
			},
		},
		SortBindings: []pagination.SortBinding[types.Webhook]{
			{
				Key: "createdAt",
				Fn: func(a, b types.Webhook) int {
					return a.CreatedAt.Compare(b.CreatedAt)
				},
			},
			{
				Key: "name",
				Fn: func(a, b types.Webhook) int {
					return strings.Compare(a.Name, b.Name)
				},
			},
			{
				Key: "enabled",
				Fn: func(a, b types.Webhook) int {
					return cmp.Compare(kit.Ternary(a.Enabled, 1, 0), kit.Ternary(b.Enabled, 1, 0))
				},
			},
			{
				Key: "tokenPrefix",
				Fn: func(a, b types.Webhook) int {
					return strings.Compare(a.TokenPrefix, b.TokenPrefix)
				},
			},
			{
				Key: "targetType",
				Fn: func(a, b types.Webhook) int {
					return strings.Compare(a.TargetType, b.TargetType)
				},
			},
			{
				Key: "actionType",
				Fn: func(a, b types.Webhook) int {
					return strings.Compare(a.ActionType, b.ActionType)
				},
			},
			{
				Key: "targetName",
				Fn: func(a, b types.Webhook) int {
					return strings.Compare(a.TargetName, b.TargetName)
				},
			},
			{
				Key: "lastTriggeredAt",
				Fn: func(a, b types.Webhook) int {
					return kit.FromPtr(a.LastTriggeredAt).Compare(kit.FromPtr(b.LastTriggeredAt))
				},
			},
		},
	}

	ErrWebhookNotFound           = common.Classify(common.ErrNotFound, errors.New("webhook not found"))
	ErrWebhookInvalid            = errors.New("invalid webhook token")
	ErrWebhookDisabled           = errors.New("webhook is disabled")
	ErrWebhookInvalidType        = common.Classify(common.ErrValidation, errors.New("invalid target type, must be 'container', 'project', 'updater', 'gitops', or 'provider'"))
	ErrWebhookInvalidAction      = common.Classify(common.ErrValidation, errors.New("invalid action type for target type"))
	ErrWebhookMissingName        = common.Classify(common.ErrValidation, errors.New("webhook name is required"))
	ErrWebhookMissingTarget      = common.Classify(common.ErrValidation, errors.New("target ID is required for container, project, gitops, and provider webhook types"))
	ErrWebhookProviderLocal      = common.Classify(common.ErrValidation, errors.New("provider webhooks run on the manager; create them on the local environment"))
	ErrWebhookForbidden          = common.Classify(common.ErrForbidden, errors.New("you do not have permission to run this webhook action"))
	remoteWebhookTargetListPaths = map[string]string{
		WebhookTargetTypeProject: "/api/agents/" + types.LocalDockerEnvironmentID + "/projects/references",
		WebhookTargetTypeGitOps:  "/api/agents/" + types.LocalDockerEnvironmentID + "/gitops/syncs?limit=-1",
	}

	webhookActionPermissions = map[string]map[string][]string{
		WebhookTargetTypeContainer: {
			WebhookActionTypeUpdate:   {authz.PermImageUpdatesApply},
			WebhookActionTypeStart:    {authz.PermContainersStart},
			WebhookActionTypeStop:     {authz.PermContainersStop},
			WebhookActionTypeRestart:  {authz.PermContainersRestart},
			WebhookActionTypeRedeploy: {authz.PermContainersRedeploy},
		},
		WebhookTargetTypeProject: {
			WebhookActionTypeUpdate:   {authz.PermImageUpdatesCheck, authz.PermImageUpdatesApply},
			WebhookActionTypeUp:       {authz.PermProjectsDeploy},
			WebhookActionTypeDown:     {authz.PermProjectsDown},
			WebhookActionTypeRestart:  {authz.PermProjectsRestart},
			WebhookActionTypeRedeploy: {authz.PermProjectsDeploy},
		},
		WebhookTargetTypeUpdater: {
			WebhookActionTypeRun: {authz.PermImageUpdatesApply},
		},
		WebhookTargetTypeGitOps: {
			WebhookActionTypeSync: {authz.PermGitOpsSync},
		},
		WebhookTargetTypeProvider: {
			WebhookActionTypeRefresh: {authz.PermVariablesProvidersRefresh},
		},
	}

	containerWebhookActivities = map[string]webhookActivityConfig{
		WebhookActionTypeStart: {
			ActivityType:    types.ActivityTypeContainerStart,
			Step:            "Starting container",
			StartMessage:    "Container start requested",
			CompleteMessage: "Container started",
		},
		WebhookActionTypeStop: {
			ActivityType:    types.ActivityTypeContainerStop,
			Step:            "Stopping container",
			StartMessage:    "Container stop requested",
			CompleteMessage: "Container stopped",
		},
		WebhookActionTypeRestart: {
			ActivityType:    types.ActivityTypeContainerRestart,
			Step:            "Restarting container",
			StartMessage:    "Container restart requested",
			CompleteMessage: "Container restarted",
		},
		WebhookActionTypeRedeploy: {
			ActivityType:    types.ActivityTypeContainerRedeploy,
			Step:            "Starting redeploy",
			StartMessage:    "Container redeploy requested",
			WriterStep:      "Redeploying container",
			CompleteMessage: "Container redeployed",
			Queue:           true,
			ProgressWriter:  true,
		},
	}

	projectWebhookActivities = map[string]webhookActivityConfig{
		WebhookActionTypeUp: {
			ActivityType:    types.ActivityTypeProjectDeploy,
			Step:            "Starting deployment",
			StartMessage:    "Project deployment started",
			WriterStep:      "Deploying project",
			CompleteMessage: "Project deployment completed",
			Queue:           true,
			ProgressWriter:  true,
		},
		WebhookActionTypeDown: {
			ActivityType:    types.ActivityTypeProjectDown,
			Step:            "Stopping project",
			StartMessage:    "Project stop requested",
			WriterStep:      "Stopping project",
			CompleteMessage: "Project stopped",
			ProgressWriter:  true,
		},
		WebhookActionTypeRestart: {
			ActivityType:    types.ActivityTypeProjectRestart,
			Step:            "Restarting project",
			StartMessage:    "Project restart requested",
			WriterStep:      "Restarting project",
			CompleteMessage: "Project restarted",
			ProgressWriter:  true,
		},
		WebhookActionTypeRedeploy: {
			ActivityType:    types.ActivityTypeProjectRedeploy,
			Step:            "Starting redeploy",
			StartMessage:    "Project redeploy started",
			WriterStep:      "Redeploying project",
			CompleteMessage: "Project redeploy completed",
			Queue:           true,
			ProgressWriter:  true,
		},
	}
)

func NewWebhookService(p WebhookServiceParams) *WebhookService {
	return &WebhookService{
		db:                 p.DB,
		containerService:   p.ContainerService,
		updaterService:     p.UpdaterService,
		projectService:     p.ProjectService,
		gitOpsSyncService:  p.GitOpsSyncService,
		eventService:       p.EventService,
		activityService:    p.ActivityService,
		environmentService: p.EnvironmentService,
		variableService:    p.VariableService,
		tokenHashes:        make(map[string]struct{}),
	}
}

func generateWebhookToken() (raw, hash, prefix string, err error) {
	b := make([]byte, webhookTokenLength)
	if _, err = rand.Read(b); err != nil {
		return "", "", "", fmt.Errorf("failed to generate webhook token: %w", err)
	}
	secretHex := hex.EncodeToString(b)
	encrypted, err := crypto.Encrypt(secretHex)
	if err != nil {
		return "", "", "", fmt.Errorf("failed to encrypt webhook token: %w", err)
	}
	encryptedBytes, err := base64.StdEncoding.DecodeString(encrypted)
	if err != nil {
		return "", "", "", fmt.Errorf("failed to decode encrypted webhook token: %w", err)
	}
	tokenHex := hex.EncodeToString(encryptedBytes)
	raw = webhookTokenPrefix + tokenHex
	hash = kit.SHA256Hex(raw)
	prefix = webhookTokenPrefix + tokenHex[:webhookTokenPrefixLen]
	return raw, hash, prefix, nil
}

func parseWebhookPrefix(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	hexPart, ok := strings.CutPrefix(raw, webhookTokenPrefix)
	if !ok || len(hexPart) < webhookTokenPrefixLen {
		return "", ErrWebhookInvalid
	}
	return webhookTokenPrefix + hexPart[:webhookTokenPrefixLen], nil
}

func (s *WebhookService) LoadTokenHashes(ctx context.Context) error {
	s.tokenWriteMu.Lock()
	defer s.tokenWriteMu.Unlock()

	var hashes []string
	if err := s.db.WithContext(ctx).Model(&Webhook{}).Pluck("token_hash", &hashes).Error; err != nil {
		return fmt.Errorf("failed to load webhook token hashes: %w", err)
	}
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	s.tokenHashes = make(map[string]struct{}, len(hashes))
	for _, hash := range hashes {
		s.tokenHashes[hash] = struct{}{}
	}
	return nil
}

func (s *WebhookService) IsKnownToken(raw string) bool {
	if len(raw) > len(webhookTokenPrefix)+webhookTokenHexLen || !strings.HasPrefix(raw, webhookTokenPrefix) {
		return false
	}
	hash := kit.SHA256Hex(raw)
	s.tokenMu.RLock()
	defer s.tokenMu.RUnlock()
	_, ok := s.tokenHashes[hash]
	return ok
}

func defaultWebhookActionType(targetType string) (string, error) {
	switch targetType {
	case WebhookTargetTypeContainer, WebhookTargetTypeProject:
		return WebhookActionTypeUpdate, nil
	case WebhookTargetTypeUpdater:
		return WebhookActionTypeRun, nil
	case WebhookTargetTypeGitOps:
		return WebhookActionTypeSync, nil
	case WebhookTargetTypeProvider:
		return WebhookActionTypeRefresh, nil
	default:
		return "", ErrWebhookInvalidType
	}
}

func resolveWebhookActionType(targetType, actionType string) (string, error) {
	switch targetType {
	case WebhookTargetTypeContainer, WebhookTargetTypeProject, WebhookTargetTypeUpdater, WebhookTargetTypeGitOps, WebhookTargetTypeProvider:
	default:
		return "", ErrWebhookInvalidType
	}

	normalizedActionType := strings.TrimSpace(strings.ToLower(actionType))
	if normalizedActionType == "" {
		return defaultWebhookActionType(targetType)
	}

	if targetType == WebhookTargetTypeProject && normalizedActionType == "deploy" {
		normalizedActionType = WebhookActionTypeUp
	}

	switch targetType {
	case WebhookTargetTypeContainer:
		switch normalizedActionType {
		case WebhookActionTypeUpdate, WebhookActionTypeStart, WebhookActionTypeStop, WebhookActionTypeRestart, WebhookActionTypeRedeploy:
			return normalizedActionType, nil
		}
	case WebhookTargetTypeProject:
		switch normalizedActionType {
		case WebhookActionTypeUpdate, WebhookActionTypeUp, WebhookActionTypeDown, WebhookActionTypeRestart, WebhookActionTypeRedeploy:
			return normalizedActionType, nil
		}
	case WebhookTargetTypeUpdater:
		if normalizedActionType == WebhookActionTypeRun {
			return normalizedActionType, nil
		}
	case WebhookTargetTypeGitOps:
		if normalizedActionType == WebhookActionTypeSync {
			return normalizedActionType, nil
		}
	case WebhookTargetTypeProvider:
		if normalizedActionType == WebhookActionTypeRefresh {
			return normalizedActionType, nil
		}
	}

	return "", ErrWebhookInvalidAction
}

func authorizeWebhookAction(callerPerms *authz.PermissionSet, targetType, actionType, environmentID string) error {
	permissions, ok := webhookActionPermissions[targetType][actionType]
	if !ok {
		return ErrWebhookForbidden
	}
	// Provider refresh runs on the manager and syncs across environments.
	if targetType == WebhookTargetTypeProvider {
		environmentID = ""
	}
	for _, permission := range permissions {
		if !callerPerms.Allows(permission, environmentID) {
			return ErrWebhookForbidden
		}
	}
	return nil
}

func (s *WebhookService) authorizeGitOpsSyncMode(ctx context.Context, callerPerms *authz.PermissionSet, environmentID, syncID string) error {
	mode, err := s.gitOpsSyncMode(ctx, environmentID, syncID)
	if err != nil {
		return err
	}
	for _, permission := range authz.GitOpsSyncModeConditions.Required("mode", mode) {
		if !callerPerms.Allows(permission, environmentID) {
			return ErrWebhookForbidden
		}
	}
	return nil
}

func (s *WebhookService) gitOpsSyncMode(ctx context.Context, environmentID, syncID string) (string, error) {
	if environmentID != "" && environmentID != types.LocalDockerEnvironmentID {
		var out types.ApiResponse[types.GitOpsSync]
		if err := s.environmentService.ProxyJSONRequest(ctx, environmentID, http.MethodGet, "/api/agents/"+types.LocalDockerEnvironmentID+"/gitops/syncs/"+url.PathEscape(syncID), nil, &out); err != nil {
			return "", fmt.Errorf("failed to load gitops sync: %w", err)
		}
		return out.Data.Mode, nil
	}
	var localSync projectInternal.GitOpsSync
	err := s.db.WithContext(ctx).
		Select("mode").
		Where("id = ? AND environment_id = ?", syncID, cmp.Or(environmentID, types.LocalDockerEnvironmentID)).
		First(&localSync).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", common.Classify(common.ErrNotFound, errors.New("gitops sync not found"))
	}
	if err != nil {
		return "", fmt.Errorf("failed to load gitops sync: %w", err)
	}
	return localSync.Mode, nil
}

func resolvedWebhookActionType(targetType, actionType string) string {
	resolvedActionType, err := resolveWebhookActionType(targetType, actionType)
	if err != nil {
		return strings.TrimSpace(strings.ToLower(actionType))
	}
	return resolvedActionType
}

func (s *WebhookService) CreateWebhook(
	ctx context.Context,
	name, targetType, actionType, targetID, environmentID string,
	actor types.Actor,
	callerPerms *authz.PermissionSet,
) (*Webhook, string, error) {
	input := types.Webhook{Name: name, TargetType: targetType, ActionType: actionType, TargetID: targetID}
	if err := normalization.Normalize(&input); err != nil {
		return nil, "", common.Classify(common.ErrValidation, err)
	}
	if input.Name == "" {
		return nil, "", ErrWebhookMissingName
	}
	resolvedActionType, err := resolveWebhookActionType(targetType, actionType)
	if err != nil {
		return nil, "", err
	}
	if authorizeErr := authorizeWebhookAction(callerPerms, targetType, resolvedActionType, environmentID); authorizeErr != nil {
		return nil, "", authorizeErr
	}

	targetRef := ""

	// The updater target type operates environment-wide and has no specific target resource.
	if targetType == WebhookTargetTypeUpdater {
		targetID = ""
	} else if strings.TrimSpace(targetID) == "" {
		return nil, "", ErrWebhookMissingTarget
	}
	if targetType == WebhookTargetTypeProvider {
		if environmentID != "" && environmentID != types.LocalDockerEnvironmentID {
			return nil, "", ErrWebhookProviderLocal
		}
		if _, providerErr := s.variableService.GetProvider(ctx, targetID); providerErr != nil {
			return nil, "", providerErr
		}
	}
	if targetType == WebhookTargetTypeGitOps {
		if modeErr := s.authorizeGitOpsSyncMode(ctx, callerPerms, environmentID, targetID); modeErr != nil {
			return nil, "", modeErr
		}
	}

	// Container references can only be resolved against the local Docker daemon;
	// remote-environment webhooks keep the raw target and resolve on trigger.
	if targetType == WebhookTargetTypeContainer && (environmentID == "" || environmentID == types.LocalDockerEnvironmentID) {
		targetRef, err = s.resolveContainerWebhookTargetRef(ctx, targetID)
		if err != nil {
			return nil, "", err
		}
	}

	raw, hash, prefix, err := generateWebhookToken()
	if err != nil {
		return nil, "", err
	}

	wh := &Webhook{
		Name:          input.Name,
		TokenHash:     hash,
		TokenPrefix:   prefix,
		TargetType:    targetType,
		ActionType:    resolvedActionType,
		TargetID:      targetID,
		TargetRef:     targetRef,
		EnvironmentID: environmentID,
		Enabled:       true,
	}

	s.tokenWriteMu.Lock()
	defer s.tokenWriteMu.Unlock()
	if createWebhookErr := s.db.WithContext(ctx).Create(wh).Error; createWebhookErr != nil {
		return nil, "", fmt.Errorf("failed to create webhook: %w", createWebhookErr)
	}

	s.tokenMu.Lock()
	s.tokenHashes[hash] = struct{}{}
	s.tokenMu.Unlock()

	_, _ = s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
		Type:          eventInternal.EventTypeWebhookCreate,
		Severity:      eventInternal.EventSeveritySuccess,
		Title:         "Webhook created: " + wh.Name,
		Description:   fmt.Sprintf("Created webhook '%s' targeting %s (%s)", wh.Name, wh.TargetType, wh.ActionType),
		ResourceType:  new("webhook"),
		ResourceID:    &wh.ID,
		ResourceName:  &wh.Name,
		UserID:        &actor.ID,
		Username:      &actor.Username,
		EnvironmentID: &wh.EnvironmentID,
	})

	return wh, raw, nil
}

func (s *WebhookService) ListWebhooks(ctx context.Context, environmentID string) ([]Webhook, error) {
	var webhooks []Webhook
	if err := s.db.WithContext(ctx).
		Where("environment_id = ?", environmentID).
		Order("created_at DESC").
		Find(&webhooks).Error; err != nil {
		return nil, fmt.Errorf("failed to list webhooks: %w", err)
	}
	return webhooks, nil
}

func (s *WebhookService) ListWebhookSummaries(ctx context.Context, environmentID string, params pagination.QueryParams) ([]types.Webhook, pagination.Response, error) {
	webhooks, err := s.ListWebhooks(ctx, environmentID)
	if err != nil {
		return nil, pagination.Response{}, err
	}

	remoteNames := s.remoteWebhookTargetNames(ctx, environmentID, webhooks)
	summaries := make([]types.Webhook, len(webhooks))
	for i := range webhooks {
		wh := webhooks[i]
		targetName, ok := remoteNames[wh.TargetType][wh.TargetID]
		if !ok {
			targetName = s.resolveWebhookTargetName(ctx, &wh)
		}
		summaries[i] = types.Webhook{
			ID:              wh.ID,
			Name:            wh.Name,
			TokenPrefix:     wh.TokenPrefix,
			TargetType:      wh.TargetType,
			ActionType:      resolvedWebhookActionType(wh.TargetType, wh.ActionType),
			TargetID:        wh.TargetID,
			TargetName:      targetName,
			EnvironmentID:   wh.EnvironmentID,
			Enabled:         wh.Enabled,
			LastTriggeredAt: wh.LastTriggeredAt,
			CreatedAt:       wh.CreatedAt,
		}
	}

	result := webhookPagination.SearchOrderAndPaginate(summaries, params)
	return result.Items, pagination.BuildResponse(result.TotalCount, result.TotalAvailable, params), nil
}

func (s *WebhookService) remoteWebhookTargetNames(ctx context.Context, environmentID string, webhooks []Webhook) map[string]map[string]string {
	names := map[string]map[string]string{}
	if environmentID == "" || environmentID == types.LocalDockerEnvironmentID {
		return names
	}

	for targetType, path := range remoteWebhookTargetListPaths {
		if !slices.ContainsFunc(webhooks, func(wh Webhook) bool { return wh.TargetType == targetType }) {
			continue
		}
		var out types.ApiResponse[[]remoteWebhookTarget]
		if err := s.environmentService.ProxyJSONRequest(ctx, environmentID, http.MethodGet, path, nil, &out); err != nil {
			slog.WarnContext(ctx, "failed to resolve remote webhook target names", "environmentId", environmentID, "targetType", targetType, "error", err)
			continue
		}
		names[targetType] = make(map[string]string, len(out.Data))
		for _, target := range out.Data {
			names[targetType][target.ID] = target.Name
		}
	}
	return names
}

func (s *WebhookService) resolveWebhookTargetName(ctx context.Context, wh *Webhook) string {
	switch wh.TargetType {
	case WebhookTargetTypeContainer:
		// Remote containers cannot be resolved against the local Docker daemon.
		if wh.EnvironmentID != "" && wh.EnvironmentID != types.LocalDockerEnvironmentID {
			if strings.TrimSpace(wh.TargetRef) != "" {
				return wh.TargetRef
			}
			return wh.TargetID
		}
		if strings.TrimSpace(wh.TargetRef) != "" {
			name, err := s.containerService.GetContainerNameByReference(ctx, wh.TargetRef)
			if err == nil {
				return name
			}
			return wh.TargetRef
		}
		name, err := s.containerService.GetContainerNameByReference(ctx, wh.TargetID)
		return kit.Ternary(err != nil, "", name)
	case WebhookTargetTypeProject:
		var localProject projectInternal.Project
		if err := s.db.WithContext(ctx).
			Select("name").
			Where("id = ?", wh.TargetID).
			First(&localProject).Error; err != nil {
			return ""
		}
		return localProject.Name
	case WebhookTargetTypeUpdater:
		return "Environment updater"
	case WebhookTargetTypeGitOps:
		var localSync projectInternal.GitOpsSync
		if err := s.db.WithContext(ctx).
			Select("name").
			Where("id = ? AND environment_id = ?", wh.TargetID, wh.EnvironmentID).
			First(&localSync).Error; err != nil {
			return ""
		}
		return localSync.Name
	case WebhookTargetTypeProvider:
		item, _ := s.variableService.GetProvider(ctx, wh.TargetID)
		return item.Name
	default:
		return ""
	}
}

func (s *WebhookService) GetWebhookByID(ctx context.Context, id, environmentID string) (*Webhook, error) {
	var wh Webhook
	err := s.db.WithContext(ctx).
		Where("id = ? AND environment_id = ?", id, environmentID).
		First(&wh).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrWebhookNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get webhook: %w", err)
	}
	return &wh, nil
}

func (s *WebhookService) CountProjectWebhooks(ctx context.Context, environmentID, projectID string) (int64, error) {
	var count int64
	if err := s.db.WithContext(ctx).
		Model(&Webhook{}).
		Where("target_type = ? AND environment_id = ? AND target_id = ?", WebhookTargetTypeProject, environmentID, projectID).
		Count(&count).Error; err != nil {
		return 0, fmt.Errorf("failed to count project webhooks: %w", err)
	}
	return count, nil
}

func (s *WebhookService) RetargetProjectWebhooks(ctx context.Context, retarget types.ProjectWebhookRetarget) (int64, error) {
	result := s.db.WithContext(ctx).
		Model(&Webhook{}).
		Where("target_type = ? AND environment_id = ? AND target_id = ?", WebhookTargetTypeProject, retarget.SourceEnvironmentID, retarget.SourceProjectID).
		Updates(map[string]any{
			"environment_id": retarget.TargetEnvironmentID,
			"target_id":      retarget.TargetProjectID,
		})
	if result.Error != nil {
		return 0, fmt.Errorf("failed to retarget project webhooks: %w", result.Error)
	}
	return result.RowsAffected, nil
}

func (s *WebhookService) DeleteWebhook(ctx context.Context, id, environmentID string, actor types.Actor) error {
	wh, err := s.GetWebhookByID(ctx, id, environmentID)
	if err != nil {
		return err
	}

	s.tokenWriteMu.Lock()
	defer s.tokenWriteMu.Unlock()
	result := s.db.WithContext(ctx).
		Where("id = ? AND environment_id = ?", id, environmentID).
		Delete(&Webhook{})
	if result.Error != nil {
		return fmt.Errorf("failed to delete webhook: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return ErrWebhookNotFound
	}

	s.tokenMu.Lock()
	delete(s.tokenHashes, wh.TokenHash)
	s.tokenMu.Unlock()

	_, _ = s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
		Type:          eventInternal.EventTypeWebhookDelete,
		Severity:      eventInternal.EventSeverityInfo,
		Title:         "Webhook deleted: " + wh.Name,
		Description:   fmt.Sprintf("Deleted webhook '%s'", wh.Name),
		ResourceType:  new("webhook"),
		ResourceID:    &wh.ID,
		ResourceName:  &wh.Name,
		UserID:        &actor.ID,
		Username:      &actor.Username,
		EnvironmentID: &wh.EnvironmentID,
	})

	return nil
}

func (s *WebhookService) UpdateWebhook(
	ctx context.Context,
	id, environmentID string,
	update types.Webhook,
	submitted map[string]bool,
	actor types.Actor,
	callerPerms *authz.PermissionSet,
) (*Webhook, error) {
	var wh Webhook
	err := s.db.WithContext(ctx).
		Where("id = ? AND environment_id = ?", id, environmentID).
		First(&wh).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrWebhookNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get webhook: %w", err)
	}
	if authorizeErr := authorizeWebhookAction(callerPerms, wh.TargetType, resolvedWebhookActionType(wh.TargetType, wh.ActionType), wh.EnvironmentID); authorizeErr != nil {
		return nil, authorizeErr
	}

	enabled := kit.Ternary(submitted["enabled"], update.Enabled, wh.Enabled)
	if enabled && wh.TargetType == WebhookTargetTypeGitOps {
		if modeErr := s.authorizeGitOpsSyncMode(ctx, callerPerms, wh.EnvironmentID, wh.TargetID); modeErr != nil {
			return nil, modeErr
		}
	}
	if updateWebhookErr := s.db.WithContext(ctx).Model(&wh).Update("enabled", enabled).Error; updateWebhookErr != nil {
		return nil, fmt.Errorf("failed to update webhook: %w", updateWebhookErr)
	}

	_, _ = s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
		Type:          eventInternal.EventTypeWebhookUpdate,
		Severity:      eventInternal.EventSeveritySuccess,
		Title:         "Webhook updated: " + wh.Name,
		Description:   fmt.Sprintf("Updated webhook '%s' enabled=%v", wh.Name, enabled),
		ResourceType:  new("webhook"),
		ResourceID:    &wh.ID,
		ResourceName:  &wh.Name,
		UserID:        &actor.ID,
		Username:      &actor.Username,
		EnvironmentID: &wh.EnvironmentID,
	})

	return &wh, nil
}

func (s *WebhookService) TriggerByToken(ctx context.Context, rawToken string) error {
	prefix, err := parseWebhookPrefix(rawToken)
	if err != nil {
		return ErrWebhookInvalid
	}

	// Narrow by prefix first (indexed), then verify hash
	var candidates []Webhook
	if findWebhookErr := s.db.WithContext(ctx).
		Where("token_prefix = ?", prefix).
		Find(&candidates).Error; findWebhookErr != nil {
		return fmt.Errorf("failed to look up webhook: %w", findWebhookErr)
	}

	hash := kit.SHA256Hex(rawToken)
	var wh *Webhook
	for i := range candidates {
		if candidates[i].TokenHash == hash {
			wh = &candidates[i]
			break
		}
	}
	if wh == nil {
		return ErrWebhookNotFound
	}
	if !wh.Enabled {
		return ErrWebhookDisabled
	}

	actionType, err := resolveWebhookActionType(wh.TargetType, wh.ActionType)
	if err != nil {
		return err
	}

	// Record trigger time on accept — best-effort, do not fail the request if this update fails.
	now := time.Now()
	_ = s.db.WithContext(ctx).Model(wh).Update("last_triggered_at", now).Error

	execCtx := context.WithoutCancel(ctx)
	s.actions.Go(func() {
		defer func() {
			if panicErr := concurrency.PanicToError(recover()); panicErr != nil {
				slog.ErrorContext(execCtx, "webhook action panicked", "webhookId", wh.ID, "webhookName", wh.Name, "actionType", actionType, "error", panicErr)
			}
		}()
		result, executeWebhookActionErr := s.executeWebhookAction(execCtx, wh, actionType)
		if executeWebhookActionErr == nil {
			if failedErr := failedUpdateError(result); failedErr != nil {
				executeWebhookActionErr = s.wrapWebhookActionError(execCtx, wh, wh.TargetType, actionType, failedErr)
			}
		}
		if executeWebhookActionErr != nil {
			// Action failures are recorded as error events by wrapWebhookActionError.
			slog.ErrorContext(execCtx, "webhook action failed", "webhookId", wh.ID, "webhookName", wh.Name, "actionType", actionType, "error", executeWebhookActionErr)
			return
		}
		s.logWebhookEvent(execCtx, wh, actionType, eventInternal.EventSeveritySuccess, "")
	})

	return nil
}

func (s *WebhookService) DrainActions(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return concurrency.WaitGroup(ctx, &s.actions)
}

func (s *WebhookService) executeWebhookAction(ctx context.Context, wh *Webhook, actionType string) (*types.UpdaterResult, error) {
	// Webhooks are stored and triggered on the manager; actions against remote
	// environments are forwarded through the environment proxy.
	if wh.EnvironmentID != "" && wh.EnvironmentID != types.LocalDockerEnvironmentID {
		return s.executeRemoteWebhookAction(ctx, wh, actionType)
	}

	switch wh.TargetType {
	case WebhookTargetTypeContainer:
		return s.executeContainerWebhookAction(ctx, wh, actionType)
	case WebhookTargetTypeProject:
		return s.executeProjectWebhookAction(ctx, wh, actionType)
	case WebhookTargetTypeUpdater:
		return s.executeUpdaterWebhookAction(ctx, wh, actionType)
	case WebhookTargetTypeGitOps:
		return s.executeGitOpsWebhookAction(ctx, wh, actionType)
	case WebhookTargetTypeProvider:
		return s.executeProviderWebhookAction(ctx, wh, actionType)
	default:
		return nil, ErrWebhookInvalidType
	}
}

func remoteWebhookRequest(wh *Webhook, actionType string) ([]remoteWebhookCall, error) {
	apiPrefix := "/api/agents/" + types.LocalDockerEnvironmentID

	switch wh.TargetType {
	case WebhookTargetTypeContainer:
		ref := cmp.Or(strings.TrimSpace(wh.TargetRef), strings.TrimSpace(wh.TargetID))
		if ref == "" {
			return nil, ErrWebhookMissingTarget
		}
		containerPath := apiPrefix + "/containers/" + url.PathEscape(ref)
		switch actionType {
		case WebhookActionTypeUpdate:
			return []remoteWebhookCall{{Method: http.MethodPost, Path: containerPath + "/update", WantResult: true}}, nil
		case WebhookActionTypeStart, WebhookActionTypeStop, WebhookActionTypeRestart:
			return []remoteWebhookCall{{Method: http.MethodPost, Path: containerPath + "?action=" + actionType}}, nil
		case WebhookActionTypeRedeploy:
			return []remoteWebhookCall{{Method: http.MethodPost, Path: containerPath + "/redeploy"}}, nil
		}
		return nil, ErrWebhookInvalidAction
	case WebhookTargetTypeProject:
		projectPath := apiPrefix + "/projects/" + url.PathEscape(wh.TargetID)
		switch actionType {
		case WebhookActionTypeUpdate:
			// Same check-then-apply the UI's project update uses.
			body, err := json.Marshal(types.UpdaterOptions{Type: "project", ResourceIds: []string{wh.TargetID}})
			if err != nil {
				return nil, fmt.Errorf("encode project update request: %w", err)
			}
			return []remoteWebhookCall{
				{Method: http.MethodPost, Path: apiPrefix + "/updater/projects/" + url.PathEscape(wh.TargetID) + "/check", WantCheck: true},
				{Method: http.MethodPost, Path: apiPrefix + "/updater/run", Body: body, WantResult: true},
			}, nil
		case WebhookActionTypeDown, WebhookActionTypeRestart:
			return []remoteWebhookCall{{Method: http.MethodPost, Path: projectPath + "?action=" + actionType}}, nil
		case WebhookActionTypeUp, WebhookActionTypeRedeploy:
			return []remoteWebhookCall{{Method: http.MethodPost, Path: projectPath + "/deploy?action=" + actionType}}, nil
		}
		return nil, ErrWebhookInvalidAction
	case WebhookTargetTypeUpdater:
		if actionType != WebhookActionTypeRun {
			return nil, ErrWebhookInvalidAction
		}
		return []remoteWebhookCall{{Method: http.MethodPost, Path: apiPrefix + "/updater/run?automatic=true", WantResult: true}}, nil
	case WebhookTargetTypeGitOps:
		if actionType != WebhookActionTypeSync {
			return nil, ErrWebhookInvalidAction
		}
		return []remoteWebhookCall{{Method: http.MethodPost, Path: apiPrefix + "/gitops/syncs/" + url.PathEscape(wh.TargetID) + "?action=sync"}}, nil
	default:
		return nil, ErrWebhookInvalidType
	}
}

func (s *WebhookService) executeRemoteWebhookAction(ctx context.Context, wh *Webhook, actionType string) (*types.UpdaterResult, error) {
	calls, err := remoteWebhookRequest(wh, actionType)
	if err != nil {
		return nil, err
	}

	var result *types.UpdaterResult
	var checkErr error
	for _, call := range calls {
		switch {
		case call.WantResult:
			var out types.ApiResponse[*types.UpdaterResult]
			if proxyJSONRequestErr := s.environmentService.ProxyJSONRequest(ctx, wh.EnvironmentID, call.Method, call.Path, call.Body, &out); proxyJSONRequestErr != nil {
				return nil, s.wrapWebhookActionError(ctx, wh, wh.TargetType, actionType, errors.Join(checkErr, proxyJSONRequestErr))
			}
			result = out.Data
		case call.WantCheck:
			var out types.ApiResponse[*types.ProjectUpdateInfo]
			if proxyCheckErr := s.environmentService.ProxyJSONRequest(ctx, wh.EnvironmentID, call.Method, call.Path, call.Body, &out); proxyCheckErr != nil {
				return nil, s.wrapWebhookActionError(ctx, wh, wh.TargetType, actionType, proxyCheckErr)
			}
			checkErr = projectCheckError(out.Data)
		default:
			var out types.ApiResponse[any]
			if proxyServiceActionErr := s.environmentService.ProxyJSONRequest(ctx, wh.EnvironmentID, call.Method, call.Path, call.Body, &out); proxyServiceActionErr != nil {
				return nil, s.wrapWebhookActionError(ctx, wh, wh.TargetType, actionType, proxyServiceActionErr)
			}
		}
	}
	if checkErr != nil {
		return nil, s.wrapWebhookActionError(ctx, wh, wh.TargetType, actionType, errors.Join(checkErr, failedUpdateError(result)))
	}

	return result, nil
}

func webhookHandlerOptions(
	wh *Webhook,
	resourceType, resourceID, resourceName string,
	metadata database.JSON,
	cfg webhookActivityConfig,
) activity.HandlerOptions {
	return activity.HandlerOptions{
		User:          &types.SystemUser,
		Metadata:      metadata,
		EnvironmentID: cmp.Or(wh.EnvironmentID, types.LocalDockerEnvironmentID),
		Type:          cfg.ActivityType,
		ResourceType:  resourceType,
		ResourceID:    resourceID,
		ResourceName:  resourceName,
		Step:          cfg.Step,
		Message:       cfg.StartMessage,
		Queue:         cfg.Queue,
	}
}

func (s *WebhookService) runWebhookActivity(
	ctx context.Context,
	opts activity.HandlerOptions,
	cfg webhookActivityConfig,
	fn func(context.Context) error,
) error {
	activityID, runtimeCtx := activity.StartHandlerActivity(ctx, s.activityService, opts)
	if cfg.Queue {
		activity.AwaitHandlerActivitySlot(runtimeCtx, s.activityService, activityID, opts.EnvironmentID)
	}

	actionCtx := runtimeCtx
	var writer io.Writer
	if cfg.ProgressWriter {
		if appender, ok := s.activityService.(activity.MessageAppender); ok {
			writer = activity.NewWriter(runtimeCtx, activity.WriterOptions{
				Service:     appender,
				ActivityID:  activityID,
				Output:      io.Discard,
				DefaultStep: cfg.WriterStep,
			})
			actionCtx = context.WithValue(runtimeCtx, dockertypes.ProgressWriterKey{}, writer)
		}
	}

	completed := false
	defer func() {
		if completed {
			return
		}
		if recovered := recover(); recovered != nil {
			if writer != nil {
				activity.FlushWriter(writer)
			}
			activity.CompleteHandlerActivity(runtimeCtx, s.activityService, activityID, cfg.CompleteMessage, concurrency.PanicToError(recovered))
			panic(recovered)
		}
	}()

	actionErr := fn(actionCtx)
	if writer != nil {
		activity.FlushWriter(writer)
	}
	completed = true
	activity.CompleteHandlerActivity(runtimeCtx, s.activityService, activityID, cfg.CompleteMessage, actionErr)
	return actionErr
}

func (s *WebhookService) executeContainerWebhookAction(ctx context.Context, wh *Webhook, actionType string) (*types.UpdaterResult, error) {
	containerID, err := s.resolveContainerWebhookTargetID(ctx, wh)
	if err != nil {
		return nil, s.wrapWebhookActionError(ctx, wh, "container", actionType, err)
	}

	if actionType == WebhookActionTypeUpdate {
		result, updateSingleContainerErr := s.updaterService.UpdateSingleContainer(ctx, containerID)
		if updateSingleContainerErr != nil {
			return nil, s.wrapWebhookActionError(ctx, wh, "container", actionType, updateSingleContainerErr)
		}
		return result, nil
	}

	cfg, ok := containerWebhookActivities[actionType]
	if !ok {
		return nil, ErrWebhookInvalidAction
	}

	var actionFn func(context.Context) error
	switch actionType {
	case WebhookActionTypeStart:
		actionFn = func(opCtx context.Context) error {
			return s.containerService.StartContainer(opCtx, containerID, types.SystemUser)
		}
	case WebhookActionTypeStop:
		actionFn = func(opCtx context.Context) error {
			return s.containerService.StopContainer(opCtx, containerID, types.SystemUser)
		}
	case WebhookActionTypeRestart:
		actionFn = func(opCtx context.Context) error {
			return s.containerService.RestartContainer(opCtx, containerID, types.SystemUser)
		}
	case WebhookActionTypeRedeploy:
		actionFn = func(opCtx context.Context) error {
			// Re-resolve after waiting on the queue slot so a prior recreate does not leave a removed ID.
			currentID, resolveErr := s.resolveContainerWebhookTargetID(opCtx, wh)
			if resolveErr != nil {
				return resolveErr
			}
			_, redeployErr := s.containerService.RedeployContainer(opCtx, currentID, types.SystemUser)
			return redeployErr
		}
	}

	opts := webhookHandlerOptions(wh, "container", containerID, cmp.Or(wh.TargetRef, containerID), database.JSON{"containerID": containerID}, cfg)
	if actionErr := s.runWebhookActivity(ctx, opts, cfg, actionFn); actionErr != nil {
		return nil, s.wrapWebhookActionError(ctx, wh, "container", actionType, actionErr)
	}
	return nil, nil
}

func (s *WebhookService) resolveContainerWebhookTargetRef(ctx context.Context, targetID string) (string, error) {
	containerName, err := s.containerService.GetContainerNameByReference(ctx, targetID)
	if errdefs.IsNotFound(err) {
		return "", common.Classify(common.ErrBadRequest, fmt.Errorf("target container not found: %w", err))
	}
	if err != nil {
		return "", fmt.Errorf("failed to resolve container target reference: %w", err)
	}

	return containerName, nil
}

func (s *WebhookService) resolveContainerWebhookTargetID(ctx context.Context, wh *Webhook) (string, error) {
	references := make([]string, 0, 2)
	if strings.TrimSpace(wh.TargetRef) != "" {
		references = append(references, wh.TargetRef)
	}
	if strings.TrimSpace(wh.TargetID) != "" {
		references = append(references, wh.TargetID)
	}

	var lastErr error
	for _, ref := range references {
		containerInfo, err := s.containerService.GetContainerByReference(ctx, ref)
		if err != nil {
			lastErr = err
			continue
		}

		containerName := strings.TrimPrefix(containerInfo.Name, "/")
		s.syncWebhookContainerTarget(ctx, wh, containerInfo.ID, containerName)
		return containerInfo.ID, nil
	}

	return "", kit.Ternary[error](lastErr != nil, lastErr, ErrWebhookMissingTarget)
}

func (s *WebhookService) syncWebhookContainerTarget(ctx context.Context, wh *Webhook, containerID, containerName string) {
	updates := map[string]any{}
	if containerID != "" && containerID != wh.TargetID {
		updates["target_id"] = containerID
		wh.TargetID = containerID
	}
	if containerName != "" && containerName != wh.TargetRef {
		updates["target_ref"] = containerName
		wh.TargetRef = containerName
	}
	if len(updates) == 0 {
		return
	}

	_ = s.db.WithContext(ctx).Model(wh).Updates(updates).Error
}

func (s *WebhookService) executeProjectWebhookAction(ctx context.Context, wh *Webhook, actionType string) (*types.UpdaterResult, error) {
	if actionType == WebhookActionTypeUpdate {
		// Same check-then-apply the UI's project update uses; the webhook names the project, so exclusions do not apply.
		// Failed image checks still let cleanly checked services update, but the webhook reports them as failed.
		info, checkProjectErr := s.updaterService.CheckProjectUpdates(ctx, wh.TargetID)
		if checkProjectErr != nil {
			return nil, s.wrapWebhookActionError(ctx, wh, "project", actionType, checkProjectErr)
		}
		checkErr := projectCheckError(info)
		result, applyErr := s.updaterService.ApplyPending(ctx, types.UpdaterOptions{
			Type:                     "project",
			ResourceIds:              []string{wh.TargetID},
			IgnoreSettingsExclusions: true,
		})
		if applyErr != nil {
			return nil, s.wrapWebhookActionError(ctx, wh, "project", actionType, errors.Join(checkErr, applyErr))
		}
		if checkErr != nil {
			return nil, s.wrapWebhookActionError(ctx, wh, "project", actionType, errors.Join(checkErr, failedUpdateError(result)))
		}
		return result, nil
	}

	cfg, ok := projectWebhookActivities[actionType]
	if !ok {
		return nil, ErrWebhookInvalidAction
	}

	var actionFn func(context.Context) error
	switch actionType {
	case WebhookActionTypeUp:
		actionFn = func(opCtx context.Context) error {
			return s.projectService.DeployProject(opCtx, wh.TargetID, types.SystemUser, nil)
		}
	case WebhookActionTypeDown:
		actionFn = func(opCtx context.Context) error {
			return s.projectService.DownProject(opCtx, wh.TargetID, types.SystemUser)
		}
	case WebhookActionTypeRestart:
		actionFn = func(opCtx context.Context) error {
			return s.projectService.RestartProject(opCtx, wh.TargetID, nil, types.SystemUser)
		}
	case WebhookActionTypeRedeploy:
		actionFn = func(opCtx context.Context) error {
			return s.projectService.RedeployProject(opCtx, wh.TargetID, types.SystemUser, nil)
		}
	}

	opts := webhookHandlerOptions(wh, "project", wh.TargetID, cmp.Or(s.resolveWebhookTargetName(ctx, wh), wh.TargetID), database.JSON{"projectID": wh.TargetID}, cfg)
	if actionErr := s.runWebhookActivity(ctx, opts, cfg, actionFn); actionErr != nil {
		return nil, s.wrapWebhookActionError(ctx, wh, "project", actionType, actionErr)
	}
	return nil, nil
}

func (s *WebhookService) executeUpdaterWebhookAction(ctx context.Context, wh *Webhook, actionType string) (*types.UpdaterResult, error) {
	if actionType != WebhookActionTypeRun {
		return nil, ErrWebhookInvalidAction
	}

	result, err := s.updaterService.ApplyPending(ctx, types.UpdaterOptions{})
	if err != nil {
		return nil, s.wrapWebhookActionError(ctx, wh, "updater", actionType, err)
	}

	return result, nil
}

func (s *WebhookService) executeGitOpsWebhookAction(ctx context.Context, wh *Webhook, actionType string) (*types.UpdaterResult, error) {
	if actionType != WebhookActionTypeSync {
		return nil, ErrWebhookInvalidAction
	}

	if _, err := s.gitOpsSyncService.PerformSync(ctx, gitopsInternal.SyncRequest{
		EnvironmentID: wh.EnvironmentID,
		SyncID:        wh.TargetID,
		Actor:         types.SystemUser,
	}); err != nil {
		return nil, s.wrapWebhookActionError(ctx, wh, "gitops", actionType, err)
	}

	return nil, nil
}

func (s *WebhookService) executeProviderWebhookAction(ctx context.Context, wh *Webhook, actionType string) (*types.UpdaterResult, error) {
	if actionType != WebhookActionTypeRefresh {
		return nil, ErrWebhookInvalidAction
	}

	if err := s.variableService.RefreshProvider(ctx, wh.TargetID); err != nil {
		return nil, s.wrapWebhookActionError(ctx, wh, "provider", actionType, err)
	}

	return nil, nil
}

func (s *WebhookService) wrapWebhookActionError(ctx context.Context, wh *Webhook, targetKind, actionType string, err error) error {
	msg := fmt.Sprintf("%s %s failed: %s", targetKind, actionType, err)
	s.logWebhookEvent(ctx, wh, actionType, eventInternal.EventSeverityError, msg)
	if err != nil {
		return fmt.Errorf("%s %s failed: %w", targetKind, actionType, err)
	}
	return nil
}

// projectCheckError reports image checks that failed in a project update check, which the UI shows as a failed check.
func projectCheckError(info *types.ProjectUpdateInfo) error {
	if kit.FromPtr(info).ErrorCount == 0 {
		return nil
	}
	return fmt.Errorf("update check failed for %d image(s): %s", info.ErrorCount, kit.FromPtr(info.ErrorMessage))
}

// failedUpdateError reports failed or blocked items in an update result, which the UI treats as a failed update.
func failedUpdateError(result *types.UpdaterResult) error {
	var errs []error
	for _, item := range kit.FromPtr(result).Items {
		if item.Status == types.UpdaterStatusFailed || item.Status == types.UpdaterStatusBlocked {
			errs = append(errs, fmt.Errorf("%s: %s", cmp.Or(item.ResourceName, item.ResourceID), cmp.Or(item.Error, item.Status)))
		}
	}
	if len(errs) == 0 && kit.FromPtr(result).Failed > 0 {
		errs = append(errs, fmt.Errorf("%d update(s) failed", result.Failed))
	}
	return errors.Join(errs...)
}

func (s *WebhookService) logWebhookEvent(ctx context.Context, wh *Webhook, actionType string, severity eventInternal.EventSeverity, errMsg string) {
	title := "Webhook triggered: " + wh.Name
	if severity == eventInternal.EventSeverityError {
		title = "Webhook trigger failed: " + wh.Name
	}
	description := fmt.Sprintf("Target type: %s, action: %s", wh.TargetType, actionType)
	description = cmp.Or(errMsg, description)
	_, _ = s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
		Type:          eventInternal.EventTypeWebhookTrigger,
		Severity:      severity,
		Title:         title,
		Description:   description,
		ResourceType:  new("webhook"),
		ResourceID:    &wh.ID,
		ResourceName:  &wh.Name,
		EnvironmentID: &wh.EnvironmentID,
		Metadata: database.JSON{
			"targetType":  wh.TargetType,
			"actionType":  actionType,
			"targetId":    wh.TargetID,
			"tokenPrefix": wh.TokenPrefix,
		},
	})
}
