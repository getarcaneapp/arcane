package webhook

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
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
	"uuid"

	"github.com/containerd/errdefs"
	"go.uber.org/fx"

	kit "kit.getarcane.app"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/normalization"
	"kit.getarcane.app/sys/crypto"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	"getarcane.dev/arcane/v3/internal/common"
	containerInternal "getarcane.dev/arcane/v3/internal/container"
	"getarcane.dev/arcane/v3/internal/database"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	gitopsInternal "getarcane.dev/arcane/v3/internal/gitops"
	"getarcane.dev/arcane/v3/internal/middleware"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	"getarcane.dev/arcane/v3/internal/scheduler/flow"
	updaterInternal "getarcane.dev/arcane/v3/internal/updater"
	variableInternal "getarcane.dev/arcane/v3/internal/variable"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

type (
	remoteWebhookTarget struct {
		ProjectID    *string              `json:"projectId,omitempty"`
		ParentSyncID *string              `json:"parentSyncId,omitempty"`
		Repository   *types.GitRepository `json:"repository,omitempty"`
		RepositoryID string               `json:"repositoryId,omitempty"`
		Branch       string               `json:"branch,omitempty"`
		Mode         string               `json:"mode,omitempty"`
		ID           string               `json:"id"`
		Name         string               `json:"name"`
		AutoSync     bool                 `json:"autoSync,omitempty"`
	}

	remoteWebhookCall struct {
		Method     string
		Path       string
		Body       []byte
		WantResult bool
		WantCheck  bool
		WantStream bool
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
		activityService    *activityInternal.ActivityService
		environmentService *environmentInternal.EnvironmentService
		variableService    *variableInternal.VariableService
		roles              *roleInternal.RoleService
		engine             *flow.Engine
		fanout             *flow.Workflow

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
		ActivityService    *activityInternal.ActivityService
		EnvironmentService *environmentInternal.EnvironmentService
		VariableService    *variableInternal.VariableService
		Roles              *roleInternal.RoleService
	}
)

const (
	webhookTokenPrefix    = "arc_wh_"
	webhookTokenLength    = 32 // raw bytes → 64 hex chars
	webhookTokenPrefixLen = 8  // chars of the hex portion used as lookup prefix
	// hex length of a generated token's ciphertext: GCM nonce (12) + encrypted secretHex + GCM tag (16)
	webhookTokenHexLen = 2 * (12 + webhookTokenLength*2 + 16)

	webhookUpdateAttempts = 3
	webhookEventTimeout   = 30 * time.Second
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
	ErrWebhookProviderLocal      = common.Classify(common.ErrValidation, errors.New("provider webhooks run on the manager; create them on the local agent"))
	errWebhookChanged            = common.Classify(common.ErrConflict, errors.New("webhook was changed in the meantime: reload it and try again"))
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
		roles:              p.Roles,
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

func decodeWebhook(row database.Webhook) (*Webhook, error) {
	wh := &Webhook{Webhook: row}
	if err := json.Unmarshal([]byte(row.Targets), &wh.Targets); err != nil {
		return nil, fmt.Errorf("decode webhook targets: %w", err)
	}
	return wh, nil
}

func (s *WebhookService) LoadTokenHashes(ctx context.Context) error {
	s.tokenWriteMu.Lock()
	defer s.tokenWriteMu.Unlock()

	hashes, err := s.db.ListWebhookTokenHashes(ctx)
	if err != nil {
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

func resolveWebhookActionType(targetType, actionType string) (string, error) {
	actions, ok := webhookActionPermissions[targetType]
	if !ok {
		return "", ErrWebhookInvalidType
	}
	action := strings.ToLower(strings.TrimSpace(actionType))
	if action == "" {
		switch targetType {
		case WebhookTargetTypeUpdater:
			action = WebhookActionTypeRun
		case WebhookTargetTypeGitOps:
			action = WebhookActionTypeSync
		case WebhookTargetTypeProvider:
			action = WebhookActionTypeRefresh
		default:
			action = WebhookActionTypeUpdate
		}
	}
	if targetType == WebhookTargetTypeProject && action == "deploy" {
		action = WebhookActionTypeUp
	}
	if _, allowed := actions[action]; !allowed {
		return action, ErrWebhookInvalidAction
	}
	return action, nil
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

func webhookCredentialID(ctx context.Context) string {
	if hash, ok := ctx.Value(middleware.ContextKeyEnvironmentTokenHash).(string); ok {
		return hash
	}
	return kit.As(ctx.Value(middleware.ContextKeyApiKeyID), "")
}

func (s *WebhookService) CreateWebhook(
	ctx context.Context,
	input types.Webhook,
	environmentID string,
	actor types.Actor,
	callerPerms *authz.PermissionSet,
) (*Webhook, string, error) {
	targetType := input.TargetType
	if err := normalization.Normalize(&input); err != nil {
		return nil, "", common.Classify(common.ErrValidation, err)
	}
	if input.Name == "" {
		return nil, "", ErrWebhookMissingName
	}
	resolvedActionType, err := resolveWebhookActionType(targetType, input.ActionType)
	if err != nil {
		return nil, "", err
	}
	targetID, targets, err := normalizeTargets(input)
	if err != nil {
		return nil, "", err
	}
	if authErr := s.authorizeTargets(
		ctx,
		callerPerms,
		&Webhook{
			TargetType:    targetType,
			ActionType:    resolvedActionType,
			TargetID:      targetID,
			EnvironmentID: environmentID,
			Targets:       targets,
		},
	); authErr != nil {
		return nil, "", authErr
	}
	targetRef := ""
	if targetType == WebhookTargetTypeProvider {
		if environmentID != "" && environmentID != types.LocalDockerEnvironmentID {
			return nil, "", ErrWebhookProviderLocal
		}
		if _, providerErr := s.variableService.GetProvider(ctx, targetID); providerErr != nil {
			return nil, "", providerErr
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

	encodedTargets, err := json.Marshal(targets, json.FormatNilSliceAsNull(true))
	if err != nil {
		return nil, "", fmt.Errorf("encode webhook targets: %w", err)
	}

	s.tokenWriteMu.Lock()
	defer s.tokenWriteMu.Unlock()
	now := time.Now()
	row := database.Webhook{
		ID:            uuid.New().String(),
		Name:          input.Name,
		TokenHash:     hash,
		TokenPrefix:   prefix,
		TargetType:    targetType,
		ActionType:    resolvedActionType,
		TargetID:      targetID,
		TargetRef:     targetRef,
		EnvironmentID: environmentID,
		Enabled:       true,
		CreatedAt:     now,
		UpdatedAt:     new(now.UTC()),
		Targets:       string(encodedTargets),
		UserID:        actor.ID,
		ApiKeyID:      webhookCredentialID(ctx),
	}
	wh := &Webhook{Webhook: row, Targets: targets}
	if createWebhookErr := s.db.CreateWebhook(ctx, database.CreateWebhookParams(row)); createWebhookErr != nil {
		return nil, "", fmt.Errorf("failed to create webhook: %w", createWebhookErr)
	}

	s.tokenMu.Lock()
	s.tokenHashes[hash] = struct{}{}
	s.tokenMu.Unlock()

	eventCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), webhookEventTimeout)
	defer cancel()
	_, _ = s.eventService.CreateEvent(eventCtx, eventInternal.CreateEventRequest{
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
	rows, err := s.db.ListWebhooks(ctx, environmentID)
	if err != nil {
		return nil, fmt.Errorf("failed to list webhooks: %w", err)
	}
	webhooks := make([]Webhook, len(rows))
	for i, row := range rows {
		wh, decodeErr := decodeWebhook(row)
		if decodeErr != nil {
			return nil, fmt.Errorf("failed to list webhooks: %w", decodeErr)
		}
		webhooks[i] = *wh
	}
	return webhooks, nil
}

func (s *WebhookService) ListWebhookSummaries(ctx context.Context, environmentID string, params pagination.QueryParams) ([]types.Webhook, pagination.Response, error) {
	webhooks, err := s.ListWebhooks(ctx, environmentID)
	if err != nil {
		return nil, pagination.Response{}, err
	}

	targetNames := s.webhookTargetNames(ctx, environmentID, webhooks)
	summaries := make([]types.Webhook, len(webhooks))
	for i := range webhooks {
		wh := webhooks[i]
		targetName, ok := targetNames[wh.TargetType][wh.TargetID]
		if !ok && wh.TargetType != WebhookTargetTypeProject && wh.TargetType != WebhookTargetTypeGitOps {
			targetName = s.resolveWebhookTargetName(ctx, &wh)
		}
		action, _ := resolveWebhookActionType(wh.TargetType, wh.ActionType)
		summaries[i] = types.Webhook{ //exhaustruct:enforce
			EnvironmentName: "",
			WebhookTargets:  wh.targetConfig(),
			ID:              wh.ID,
			Name:            wh.Name,
			TokenPrefix:     wh.TokenPrefix,
			TargetType:      wh.TargetType,
			ActionType:      action,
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

func (s *WebhookService) webhookTargetNames(ctx context.Context, environmentID string, webhooks []Webhook) map[string]map[string]string {
	names := map[string]map[string]string{}
	for targetType := range remoteWebhookTargetListPaths {
		if !slices.ContainsFunc(webhooks, func(wh Webhook) bool { return wh.TargetType == targetType && wh.TargetID != "" }) {
			continue
		}
		targets, err := s.listTargets(ctx, &Webhook{EnvironmentID: environmentID, TargetType: targetType}, nil)
		if err != nil {
			slog.WarnContext(ctx, "Failed to resolve webhook target names", "environmentId", environmentID, "targetType", targetType, "error", err)
			continue
		}
		names[targetType] = make(map[string]string, len(targets))
		for _, target := range targets {
			names[targetType][target.ID] = target.Name
		}
	}
	return names
}

func (s *WebhookService) resolveWebhookTargetName(ctx context.Context, wh *Webhook) string {
	switch wh.TargetType {
	case WebhookTargetTypeContainer:
		if strings.TrimSpace(wh.TargetRef) != "" {
			return wh.TargetRef
		}
		// Remote containers cannot be resolved against the local Docker daemon.
		if wh.EnvironmentID != "" && wh.EnvironmentID != types.LocalDockerEnvironmentID {
			return wh.TargetID
		}
		name, err := s.containerService.GetContainerNameByReference(ctx, wh.TargetID)
		return kit.Ternary(err != nil, "", name)
	case WebhookTargetTypeUpdater:
		return "Agent updater"
	case WebhookTargetTypeProvider:
		item, _ := s.variableService.GetProvider(ctx, wh.TargetID)
		return item.Name
	default:
		return ""
	}
}

func getWebhook(ctx context.Context, q *database.Queries, id, environmentID string) (*Webhook, error) {
	row, err := q.GetWebhook(ctx, database.GetWebhookParams{ID: id, EnvironmentID: environmentID})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrWebhookNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get webhook: %w", err)
	}
	return decodeWebhook(row)
}

func (s *WebhookService) CountProjectWebhooks(ctx context.Context, environmentID, projectID string) (int64, error) {
	count, err := s.db.CountProjectWebhooks(ctx, database.CountProjectWebhooksParams{EnvironmentID: environmentID, TargetID: projectID})
	if err != nil {
		return 0, fmt.Errorf("failed to count project webhooks: %w", err)
	}
	return count, nil
}

func (s *WebhookService) RetargetProjectWebhooks(ctx context.Context, retarget types.ProjectWebhookRetarget) (int64, error) {
	retargeted, err := s.db.RetargetProjectWebhooks(ctx, database.RetargetProjectWebhooksParams{ //exhaustruct:enforce
		TargetEnvironmentID: retarget.TargetEnvironmentID,
		TargetProjectID:     retarget.TargetProjectID,
		UpdatedAt:           new(time.Now().UTC()),
		SourceEnvironmentID: retarget.SourceEnvironmentID,
		SourceProjectID:     retarget.SourceProjectID,
	})
	if err != nil {
		return 0, fmt.Errorf("failed to retarget project webhooks: %w", err)
	}
	return retargeted, nil
}

func (s *WebhookService) DeleteWebhook(ctx context.Context, id, environmentID string, actor types.Actor) error {
	s.tokenWriteMu.Lock()
	defer s.tokenWriteMu.Unlock()
	wh, err := s.db.DeleteWebhook(ctx, database.DeleteWebhookParams{ID: id, EnvironmentID: environmentID})
	if errors.Is(err, sql.ErrNoRows) {
		return ErrWebhookNotFound
	}
	if err != nil {
		return fmt.Errorf("failed to delete webhook: %w", err)
	}

	s.tokenMu.Lock()
	delete(s.tokenHashes, wh.TokenHash)
	s.tokenMu.Unlock()

	eventCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), webhookEventTimeout)
	defer cancel()
	_, _ = s.eventService.CreateEvent(eventCtx, eventInternal.CreateEventRequest{
		Type:          eventInternal.EventTypeWebhookDelete,
		Severity:      eventInternal.EventSeverityInfo,
		Title:         "Webhook deleted: " + wh.Name,
		Description:   fmt.Sprintf("Deleted webhook '%s'", wh.Name),
		ResourceType:  new("webhook"),
		ResourceID:    &id,
		ResourceName:  &wh.Name,
		UserID:        &actor.ID,
		Username:      &actor.Username,
		EnvironmentID: &environmentID,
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
	wh, err := getWebhook(ctx, s.db.Queries, id, environmentID)
	for attempt := 1; err == nil; attempt++ {
		checked := wh.Webhook
		if applyErr := s.applyUpdate(ctx, wh, update, submitted, actor, callerPerms); applyErr != nil {
			return nil, applyErr
		}
		updated, updateWebhookErr := s.db.UpdateWebhook(ctx, database.UpdateWebhookParams{ //exhaustruct:enforce
			ID:              id,
			EnvironmentID:   environmentID,
			Enabled:         wh.Enabled,
			Targets:         wh.Webhook.Targets,
			TargetID:        wh.TargetID,
			UserID:          wh.UserID,
			ApiKeyID:        wh.ApiKeyID,
			UpdatedAt:       wh.UpdatedAt,
			CheckedEnabled:  checked.Enabled,
			CheckedTargets:  checked.Targets,
			CheckedTargetID: checked.TargetID,
			CheckedUserID:   checked.UserID,
			CheckedApiKeyID: checked.ApiKeyID,
		})
		if updateWebhookErr != nil {
			return nil, fmt.Errorf("failed to update webhook: %w", updateWebhookErr)
		}
		if updated > 0 {
			break
		}
		if attempt == webhookUpdateAttempts {
			return nil, errWebhookChanged
		}
		err = s.db.InTx(ctx, func(tx *database.Queries) error {
			var readErr error
			wh, readErr = getWebhook(ctx, tx, id, environmentID)
			return readErr
		})
	}
	if err != nil {
		return nil, err
	}

	eventCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), webhookEventTimeout)
	defer cancel()
	_, _ = s.eventService.CreateEvent(eventCtx, eventInternal.CreateEventRequest{
		Type:          eventInternal.EventTypeWebhookUpdate,
		Severity:      eventInternal.EventSeveritySuccess,
		Title:         "Webhook updated: " + wh.Name,
		Description:   fmt.Sprintf("Updated webhook '%s' enabled=%v", wh.Name, wh.Enabled),
		ResourceType:  new("webhook"),
		ResourceID:    &wh.ID,
		ResourceName:  &wh.Name,
		UserID:        &actor.ID,
		Username:      &actor.Username,
		EnvironmentID: &wh.EnvironmentID,
	})

	return wh, nil
}

func (s *WebhookService) applyUpdate(
	ctx context.Context,
	wh *Webhook,
	update types.Webhook,
	submitted map[string]bool,
	actor types.Actor,
	callerPerms *authz.PermissionSet,
) error {
	enabled := kit.Ternary(submitted["enabled"], update.Enabled, wh.Enabled)
	var err error
	wh.ActionType, err = resolveWebhookActionType(wh.TargetType, wh.ActionType)
	if err != nil {
		return err
	}
	changed := submitted["targetMode"] || submitted["resourceIds"] || submitted["repositoryId"] || submitted["branch"] ||
		submitted["skipDisabled"] || submitted["changedFilesOnly"] || update.TargetID != ""
	if changed {
		if wh.TargetType != WebhookTargetTypeGitOps && wh.TargetType != WebhookTargetTypeProject {
			return errTargetScope
		}
		current := wh.targetConfig()
		mode := kit.Ternary(submitted["targetMode"], update.TargetMode, current.TargetMode)
		targets := types.WebhookTargets{ //exhaustruct:enforce
			TargetMode:       mode,
			ResourceIDs:      kit.Ternary(mode != current.TargetMode || submitted["resourceIds"] || update.TargetID != "", update.ResourceIDs, current.ResourceIDs),
			RepositoryID:     kit.Ternary(mode != current.TargetMode || submitted["repositoryId"], update.RepositoryID, current.RepositoryID),
			Branch:           kit.Ternary(submitted["branch"], update.Branch, current.Branch),
			SkipDisabled:     kit.Ternary(submitted["skipDisabled"], update.SkipDisabled, current.SkipDisabled),
			ChangedFilesOnly: kit.Ternary(submitted["changedFilesOnly"], update.ChangedFilesOnly, current.ChangedFilesOnly),
		}
		wh.TargetID, wh.Targets, err = normalizeTargets(types.Webhook{
			TargetType: wh.TargetType, TargetID: update.TargetID,
			WebhookTargets: targets,
		})
		if err != nil {
			return err
		}
		wh.UserID = actor.ID
		wh.ApiKeyID = webhookCredentialID(ctx)
	}
	if !changed && !enabled && wh.TargetType == WebhookTargetTypeGitOps {
		err = authorizeWebhookAction(callerPerms, wh.TargetType, wh.ActionType, wh.EnvironmentID)
	} else {
		err = s.authorizeTargets(ctx, callerPerms, wh)
	}
	if err != nil {
		return err
	}
	encodedTargets, err := json.Marshal(wh.Targets, json.FormatNilSliceAsNull(true))
	if err != nil {
		return fmt.Errorf("encode webhook targets: %w", err)
	}
	wh.Enabled = enabled
	wh.Webhook.Targets = string(encodedTargets)
	wh.UpdatedAt = new(time.Now().UTC())
	return nil
}

func (s *WebhookService) TriggerByToken(ctx context.Context, rawToken string) error {
	tokenHex, ok := strings.CutPrefix(strings.TrimSpace(rawToken), webhookTokenPrefix)
	if !ok || len(tokenHex) < webhookTokenPrefixLen {
		return ErrWebhookInvalid
	}

	row, err := s.db.GetWebhookByTokenHash(ctx, kit.SHA256Hex(rawToken))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrWebhookNotFound
	}
	if err != nil {
		return fmt.Errorf("failed to look up webhook: %w", err)
	}
	wh, err := decodeWebhook(row)
	if err != nil {
		return fmt.Errorf("failed to look up webhook: %w", err)
	}
	if !wh.Enabled {
		return ErrWebhookDisabled
	}

	actionType, err := resolveWebhookActionType(wh.TargetType, wh.ActionType)
	if err != nil {
		return err
	}

	if wh.Targets.TargetMode != "" {
		_, err = s.engine.Submit(ctx, s.fanout, webhookRun{ID: wh.ID, EnvironmentID: wh.EnvironmentID}, activity.StartRequest{
			EnvironmentID: wh.EnvironmentID,
			ResourceID:    &wh.ID,
			ResourceName:  &wh.Name,
			Metadata:      database.JSON{"targetType": wh.TargetType, "targetMode": wh.Targets.TargetMode, "actionType": actionType},
		})
		if err != nil {
			return fmt.Errorf("submit webhook workflow: %w", err)
		}
	}

	// Record trigger time on accept — best-effort, do not fail the request if this update fails.
	now := time.Now()
	_ = s.db.SetWebhookTriggered(ctx, database.SetWebhookTriggeredParams{ //exhaustruct:enforce
		ID:              wh.ID,
		LastTriggeredAt: &now,
		UpdatedAt:       new(now.UTC()),
	})

	if wh.Targets.TargetMode != "" {
		return nil
	}

	execCtx := context.WithoutCancel(ctx)
	s.actions.Go(func() {
		defer func() {
			if panicErr := concurrency.PanicToError(recover()); panicErr != nil {
				slog.ErrorContext(execCtx, "webhook action panicked", "webhookId", wh.ID, "webhookName", wh.Name, "actionType", actionType, "error", panicErr)
			}
		}()
		wh.ActionType = actionType
		if authErr := s.authorizeExecution(execCtx, wh, remoteWebhookTarget{ID: wh.TargetID}); authErr != nil {
			s.logWebhookEvent(execCtx, wh, actionType, eventInternal.EventSeverityError, authErr.Error())
			return
		}
		if _, actionErr := s.executeWebhookAction(execCtx, wh, 0); actionErr != nil {
			slog.ErrorContext(execCtx, "webhook action failed", "webhookId", wh.ID, "webhookName", wh.Name, "actionType", actionType, "error", actionErr)
		}
	})

	return nil
}

func (s *WebhookService) DrainActions(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return concurrency.WaitGroup(ctx, &s.actions)
}

func (s *WebhookService) executeWebhookAction(ctx context.Context, wh *Webhook, attempt int) (types.RunStatus, error) {
	var result *types.UpdaterResult
	var err error
	switch {
	case wh.EnvironmentID != "" && wh.EnvironmentID != types.LocalDockerEnvironmentID:
		var skipped bool
		result, skipped, err = s.executeRemoteWebhookAction(ctx, wh, wh.ActionType)
		if err == nil && skipped {
			return types.RunStatusSkipped, nil
		}
	case wh.TargetType == WebhookTargetTypeContainer:
		result, err = s.executeContainerWebhookAction(ctx, wh, wh.ActionType)
	case wh.TargetType == WebhookTargetTypeProject:
		result, err = s.executeProjectWebhookAction(ctx, wh, wh.ActionType)
	case wh.TargetType == WebhookTargetTypeUpdater:
		result, err = s.updaterService.ApplyPending(ctx, types.UpdaterOptions{})
	case wh.TargetType == WebhookTargetTypeGitOps:
		var syncResult *types.GitOpsSyncResult
		syncResult, err = s.gitOpsSyncService.PerformSync(ctx, gitopsInternal.SyncRequest{
			EnvironmentID:    wh.EnvironmentID,
			SyncID:           wh.TargetID,
			ChangedFilesOnly: wh.Targets.ChangedFilesOnly,
			Actor:            types.SystemUser,
			Attempt:          attempt,
		})
		if err == nil && syncResult.Skipped {
			return types.RunStatusSkipped, nil
		}
	case wh.TargetType == WebhookTargetTypeProvider:
		err = s.variableService.RefreshProvider(ctx, wh.TargetID)
	default:
		err = ErrWebhookInvalidType
	}
	if err == nil {
		err = failedUpdateError(result)
	}
	if err != nil {
		failure := fmt.Errorf("%s %s failed: %w", wh.TargetType, wh.ActionType, err)
		s.logWebhookEvent(ctx, wh, wh.ActionType, eventInternal.EventSeverityError, failure.Error())
		return types.RunStatusFailed, failure
	}
	s.logWebhookEvent(ctx, wh, wh.ActionType, eventInternal.EventSeveritySuccess, "")
	return types.RunStatusSucceeded, nil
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
			return []remoteWebhookCall{{Method: http.MethodPost, Path: projectPath + "/deploy?action=" + actionType, WantStream: true}}, nil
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
		path := apiPrefix + "/gitops/syncs/" + url.PathEscape(wh.TargetID) + "?action=sync"
		if wh.Targets.ChangedFilesOnly {
			path += "&changedFilesOnly=true"
		}
		return []remoteWebhookCall{{Method: http.MethodPost, Path: path}}, nil
	default:
		return nil, ErrWebhookInvalidType
	}
}

func (s *WebhookService) executeRemoteWebhookAction(ctx context.Context, wh *Webhook, actionType string) (*types.UpdaterResult, bool, error) {
	calls, err := remoteWebhookRequest(wh, actionType)
	if err != nil {
		return nil, false, err
	}

	var result *types.UpdaterResult
	var checkErr error
	skipped := false
	for _, call := range calls {
		switch {
		case call.WantResult:
			var out types.ApiResponse[*types.UpdaterResult]
			if proxyJSONRequestErr := s.environmentService.ProxyJSONRequest(ctx, wh.EnvironmentID, call.Method, call.Path, call.Body, &out); proxyJSONRequestErr != nil {
				return nil, false, errors.Join(checkErr, proxyJSONRequestErr)
			}
			result = out.Data
		case call.WantCheck:
			var out types.ApiResponse[*types.ProjectUpdateInfo]
			if proxyCheckErr := s.environmentService.ProxyJSONRequest(ctx, wh.EnvironmentID, call.Method, call.Path, call.Body, &out); proxyCheckErr != nil {
				return nil, false, proxyCheckErr
			}
			checkErr = projectCheckError(out.Data)
		case wh.TargetType == WebhookTargetTypeGitOps:
			var out types.ApiResponse[types.GitOpsSyncResult]
			if proxySyncErr := s.environmentService.ProxyJSONRequest(ctx, wh.EnvironmentID, call.Method, call.Path, call.Body, &out); proxySyncErr != nil {
				return nil, false, proxySyncErr
			}
			skipped = out.Data.Skipped
		case call.WantStream:
			if streamErr := s.proxyDeployStream(ctx, wh.EnvironmentID, call); streamErr != nil {
				return nil, false, streamErr
			}
		default:
			var out types.ApiResponse[any]
			if proxyServiceActionErr := s.environmentService.ProxyJSONRequest(ctx, wh.EnvironmentID, call.Method, call.Path, call.Body, &out); proxyServiceActionErr != nil {
				return nil, false, proxyServiceActionErr
			}
		}
	}
	if checkErr != nil {
		return nil, false, errors.Join(checkErr, failedUpdateError(result))
	}

	return result, skipped, nil
}

func (s *WebhookService) proxyDeployStream(ctx context.Context, environmentID string, call remoteWebhookCall) error {
	body, status, err := s.environmentService.ProxyRequest(ctx, environmentID, call.Method, call.Path, call.Body)
	if err != nil {
		return err
	}
	response := agent.RemoteResponse{StatusCode: status, Body: body}
	if successErr := response.RequireSuccess(); successErr != nil {
		return successErr
	}
	return activity.ReadStreamResult(body)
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
		writer = activity.NewWriter(runtimeCtx, activity.WriterOptions{
			Service:     s.activityService,
			ActivityID:  activityID,
			Output:      io.Discard,
			DefaultStep: cfg.WriterStep,
		})
		actionCtx = context.WithValue(runtimeCtx, docker.ProgressWriterKey{}, writer)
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
		return nil, err
	}

	if actionType == WebhookActionTypeUpdate {
		result, updateSingleContainerErr := s.updaterService.UpdateSingleContainer(ctx, containerID)
		if updateSingleContainerErr != nil {
			return nil, updateSingleContainerErr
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
		return nil, actionErr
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
	targetID, targetRef := cmp.Or(containerID, wh.TargetID), cmp.Or(containerName, wh.TargetRef)
	if targetID == wh.TargetID && targetRef == wh.TargetRef {
		return
	}

	_ = s.db.SetWebhookContainer(ctx, database.SetWebhookContainerParams{ //exhaustruct:enforce
		ID:               wh.ID,
		TargetID:         targetID,
		TargetRef:        targetRef,
		UpdatedAt:        new(time.Now().UTC()),
		CheckedTargetID:  wh.TargetID,
		CheckedTargetRef: wh.TargetRef,
	})
	wh.TargetID, wh.TargetRef = targetID, targetRef
}

func (s *WebhookService) executeProjectWebhookAction(ctx context.Context, wh *Webhook, actionType string) (*types.UpdaterResult, error) {
	if actionType == WebhookActionTypeUpdate {
		// Same check-then-apply the UI's project update uses; the webhook names the project, so exclusions do not apply.
		// Failed image checks still let cleanly checked services update, but the webhook reports them as failed.
		info, checkProjectErr := s.updaterService.CheckProjectUpdates(ctx, wh.TargetID)
		if checkProjectErr != nil {
			return nil, checkProjectErr
		}
		checkErr := projectCheckError(info)
		result, applyErr := s.updaterService.ApplyPending(ctx, types.UpdaterOptions{
			Type:                     "project",
			ResourceIds:              []string{wh.TargetID},
			IgnoreSettingsExclusions: true,
		})
		if applyErr != nil {
			return nil, errors.Join(checkErr, applyErr)
		}
		if checkErr != nil {
			return nil, errors.Join(checkErr, failedUpdateError(result))
		}
		return result, nil
	}

	switch actionType {
	case WebhookActionTypeUp:
		return nil, s.projectService.DeployProject(ctx, wh.TargetID, types.SystemUser, nil)
	case WebhookActionTypeDown:
		return nil, s.projectService.DownProject(ctx, wh.TargetID, types.SystemUser)
	case WebhookActionTypeRestart:
		return nil, s.projectService.RestartProject(ctx, wh.TargetID, nil, types.SystemUser)
	case WebhookActionTypeRedeploy:
		return nil, s.projectService.RedeployProject(ctx, projectInternal.RedeployRequest{ProjectID: wh.TargetID, Actor: types.SystemUser})
	default:
		return nil, ErrWebhookInvalidAction
	}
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
