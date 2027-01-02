package environment

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/docker/streams/agg"

	apikeyInternal "getarcane.dev/arcane/v3/internal/apikey"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	"getarcane.dev/arcane/v3/internal/middleware"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/types/v3"
)

type (
	EnvironmentHandler struct {
		environmentService *EnvironmentService
		settingsService    *settingsInternal.SettingsService
		apiKeyService      *apikeyInternal.ApiKeyService
		eventService       *eventInternal.EventService
		cfg                *config.Config
		mtls               *agent.MTLS
		streamHub          *agg.Hub[environmentStreamSnapshot]
		changeHub          *agg.Hub[struct{}]
		changeCursors      *concurrency.StateMap[string, types.EnvironmentChanges]
		activityService    activity.Service
		appCtx             context.Context
		localVersion       func(context.Context, bool) *types.VersionInfo
	}

	environmentStreamSnapshot struct {
		environments []types.Environment
		fingerprint  uint64
	}

	ListEnvironmentsInput struct {
		Search string `query:"search" doc:"Search query for filtering by name or API URL"`
		Sort   string `query:"sort" doc:"Column to sort by"`
		Order  string `query:"order" default:"asc" doc:"Sort direction (asc or desc)"`
		Type   string `query:"type" doc:"Filter by environment type (comma-separated: http,agent,websocket,grpc)"`
		Start  int    `query:"start" default:"0" doc:"Start index for pagination"`
		Limit  int    `query:"limit" default:"20" doc:"Items per page"`
	}

	CreateEnvironmentInput struct {
		types.Create[types.Environment]
	}

	GetEnvironmentInput struct {
		ID string `path:"id" doc:"Environment ID"`
	}

	UpdateEnvironmentInput struct {
		ID string `path:"id" doc:"Environment ID"`
		types.Update[types.Environment]
	}

	DeleteEnvironmentInput struct {
		ID string `path:"id" doc:"Environment ID"`
	}

	TestConnectionInput struct {
		ID string `path:"id" doc:"Environment ID"`
	}

	RestartTunnelInput struct {
		ID string `path:"id" doc:"Environment ID"`
	}

	SyncEnvironmentInput struct {
		ID string `path:"id" doc:"Environment ID"`
	}

	PairEnvironmentInput struct {
		XAPIKey string `header:"X-API-Key" doc:"API key for environment pairing"`
	}

	CreateDeploymentSnippetsInput struct {
		ID string `path:"id" doc:"Environment ID"`
	}

	CreateEnrollmentTokenInput struct {
		Body types.CreateEnrollmentTokenRequest
	}

	DeleteEnrollmentTokenInput struct {
		ID string `path:"id" doc:"Enrollment token ID"`
	}

	GetEnrollmentTokenSecretInput struct {
		ID string `path:"id" doc:"Enrollment token ID"`
	}

	GetEnvironmentVersionInput struct {
		ID           string `path:"id" doc:"Environment ID"`
		ReleaseNotes bool   `query:"releaseNotes" default:"true" doc:"Include release notes"`
	}

	DownloadAgentMTLSCAInput struct{}

	DownloadEnvironmentMTLSBundleInput struct {
		ID string `path:"id" doc:"Environment ID"`
	}

	DownloadEnvironmentMTLSFileInput struct {
		ID       string `path:"id" doc:"Environment ID"`
		FileName string `path:"fileName" doc:"mTLS asset filename"`
	}

	HandlerParams struct {
		EnvironmentService *EnvironmentService
		SettingsService    *settingsInternal.SettingsService
		APIKeyService      *apikeyInternal.ApiKeyService
		EventService       *eventInternal.EventService
		Config             *config.Config
		MTLS               *agent.MTLS
		ActivityService    activity.Service
	}
)

const (
	// Re-applies runtime state to cached rows so live tunnel metrics stay current.
	environmentStreamRuntimeInterval = 5 * time.Second
	// Safety net for writes that bypass the runtime-change signal.
	environmentStreamReloadInterval = 60 * time.Second
	environmentStreamRefreshFloor   = 30 * time.Second
	environmentStreamChangeWindow   = 500 * time.Millisecond
	environmentStreamHubKey         = "environments"
	remoteChangeReconcileInterval   = 30 * time.Second
	remoteChangeMinBackoff          = time.Second
	remoteChangeMaxBackoff          = 30 * time.Second
	remoteChangeUnsupportedDelay    = 60 * time.Second
	remoteChangeWaitMargin          = 5 * time.Second

	agentMTLSCertificateExpiryWarningWindow = 30 * 24 * time.Hour
)

func NewHandler(p HandlerParams) *EnvironmentHandler {
	return &EnvironmentHandler{
		environmentService: p.EnvironmentService,
		settingsService:    p.SettingsService,
		apiKeyService:      p.APIKeyService,
		eventService:       p.EventService,
		cfg:                p.Config,
		mtls:               p.MTLS,
		streamHub:          &agg.Hub[environmentStreamSnapshot]{},
		changeHub:          &agg.Hub[struct{}]{},
		changeCursors:      concurrency.NewStateMap[string, types.EnvironmentChanges](),
		activityService:    p.ActivityService,
	}
}

func (h *EnvironmentHandler) ListEnvironments(ctx context.Context, input *ListEnvironmentsInput) (*handlerutil.Page[types.Environment], error) {
	ps, ok := middleware.PermissionsFromContext(ctx)
	if !ok {
		return nil, huma.Error403Forbidden("permission denied")
	}

	params := handlerutil.PaginationParams(input.Start, input.Limit, input.Sort, input.Order, input.Search)
	if input.Type != "" {
		params.Filters["type"] = input.Type
	}

	page, err := h.environmentService.ListAccessibleEnvironments(ctx, ps, params)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to fetch agents")
	}

	return &handlerutil.Page[types.Environment]{Body: page}, nil
}

func (h *EnvironmentHandler) RunStreamProducer(ctx context.Context, ps *authz.PermissionSet, events chan<- types.EnvironmentStreamEvent) {
	var lastFingerprint uint64
	var haveFingerprint bool
	var lastSentAt time.Time
	accessibleEnvIDs := ps.AccessibleEnvironmentIDs()

	h.streamHub.Subscribe(ctx, environmentStreamHubKey, func(ctx context.Context, publish func(environmentStreamSnapshot)) {
		changes, unsubscribe := h.environmentService.SubscribeRuntimeChanges()
		defer unsubscribe()

		var rows []types.Environment
		loaded := false
		publishRuntime := func() {
			if !loaded {
				return
			}
			envs := make([]types.Environment, 0, len(rows))
			for _, row := range rows {
				envs = append(envs, h.environmentService.ApplyRuntimeState(row))
			}
			publish(environmentStreamSnapshot{ //exhaustruct:enforce
				environments: envs,
				fingerprint:  kit.Fingerprint(envs),
			})
		}
		reload := func() {
			envs, err := h.environmentService.ListVisibleEnvironments(ctx)
			if err != nil {
				// A failed read must not end the stream; the next wake-up retries.
				if ctx.Err() == nil {
					slog.WarnContext(ctx, "environment stream failed to list environments", "error", err)
				}
				return
			}
			rows = envs
			loaded = true
			publishRuntime()
		}

		reload()

		runtimeTicker := time.NewTicker(environmentStreamRuntimeInterval)
		defer runtimeTicker.Stop()
		reloadTicker := time.NewTicker(environmentStreamReloadInterval)
		defer reloadTicker.Stop()

		ready := changes
		var window <-chan time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case <-ready:
				ready, window = nil, time.After(environmentStreamChangeWindow)
				reload()
			case <-window:
				ready = changes
			case <-reloadTicker.C:
				reload()
			case <-runtimeTicker.C:
				if !loaded {
					reload()
					continue
				}
				publishRuntime()
			}
		}
	}, func(snapshot environmentStreamSnapshot) bool {
		envs, fingerprint := snapshot.environments, snapshot.fingerprint
		if accessibleEnvIDs != nil {
			envs = make([]types.Environment, 0, min(len(accessibleEnvIDs), len(snapshot.environments)))
			for _, env := range snapshot.environments {
				if _, ok := slices.BinarySearch(accessibleEnvIDs, env.ID); ok {
					envs = append(envs, env)
				}
			}
			fingerprint = kit.Fingerprint(envs)
		}
		// Re-send unchanged state on a floor so relative UI timestamps keep advancing.
		if haveFingerprint && fingerprint == lastFingerprint && time.Since(lastSentAt) < environmentStreamRefreshFloor {
			return true
		}
		lastFingerprint = fingerprint
		haveFingerprint = true
		lastSentAt = time.Now()

		return agg.Send(ctx, events, types.EnvironmentStreamEvent{
			Type:         "snapshot",
			Environments: envs,
			Timestamp:    time.Now(),
		})
	})
}

func (h *EnvironmentHandler) RunRemoteChangePollers(ctx context.Context, ps *authz.PermissionSet) {
	accessible := ps.AccessibleEnvironmentIDs()
	agg.ReconcilePollersByKey(ctx, agg.PollerConfig[database.Environment]{
		List: func(ctx context.Context) ([]database.Environment, error) {
			environments, err := h.environmentService.ListActiveRemoteEnvironments(ctx)
			if err != nil {
				return nil, err
			}
			if _, removeErr := h.changeCursors.RemoveWhere(ctx, "environment change cursor", func(environmentID string, _ types.EnvironmentChanges) bool {
				return !slices.ContainsFunc(environments, func(environment database.Environment) bool {
					return environment.ID == environmentID
				})
			}); removeErr != nil {
				return nil, removeErr
			}
			return slices.DeleteFunc(environments, func(environment database.Environment) bool {
				return accessible != nil && !slices.Contains(accessible, environment.ID)
			}), nil
		},
		Key: func(environment database.Environment) string {
			return environment.ID
		},
		Version: ConnectionKey,
		Run: func(pollCtx context.Context, environment database.Environment) {
			h.changeHub.Subscribe(pollCtx, ConnectionKey(environment),
				func(runCtx context.Context, _ func(struct{})) {
					h.runRemoteChangePoller(runCtx, environment)
				},
				func(struct{}) bool {
					return true
				})
		},
		Label:    "environment changes",
		Interval: remoteChangeReconcileInterval,
	})
}

func ConnectionKey(environment database.Environment) string {
	return strings.Join([]string{
		environment.ID,
		environment.ApiURL,
		kit.SHA256Hex(kit.FromPtr(environment.AccessToken)),
		strconv.FormatBool(environment.Enabled),
	}, "|")
}

func (h *EnvironmentHandler) runRemoteChangePoller(ctx context.Context, environment database.Environment) {
	var delay time.Duration
	for {
		if delay > 0 {
			wait := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				wait.Stop()
				return
			case <-wait.C:
			}
		}

		previous, _ := h.changeCursors.Get(environment.ID)
		var since uint64
		for _, revision := range previous.Kinds {
			since = max(since, revision)
		}
		var out types.ApiResponse[types.EnvironmentChanges]
		err := h.environmentService.ProxyJSONRequestForEnvironment(ctx, environment, http.MethodGet,
			"/api/agents/0/events/changes?"+url.Values{
				"epoch": {previous.Epoch},
				"since": {strconv.FormatUint(since, 10)},
				"wait":  {strconv.Itoa(max(int((timeouts.GetDuration(h.settingsService.GetSettingsConfig().ProxyRequestTimeout.AsInt(), timeouts.DefaultProxyRequest) - remoteChangeWaitMargin).Seconds()), 1))},
			}.Encode(), nil, &out)
		statusError, isStatusError := errors.AsType[*agent.StatusError](err)
		_, isDecodeError := errors.AsType[*agent.DecodeError](err)
		switch {
		case ctx.Err() != nil:
		case err == nil:
			if previous.Epoch != out.Data.Epoch || !maps.Equal(previous.Kinds, out.Data.Kinds) {
				h.eventService.RelayChanges(environment.ID, previous, out.Data)
				if _, _, storeErr := h.changeCursors.Store(ctx, "environment change cursor", environment.ID, out.Data); storeErr != nil {
					slog.WarnContext(ctx, "Failed to store environment change cursor", "environmentId", environment.ID, "error", storeErr)
					break
				}
			}
			delay = 0
		case isDecodeError || isStatusError && statusError.StatusCode == http.StatusNotFound:
			delay = remoteChangeUnsupportedDelay
		default:
			delay = min(max(delay*2, remoteChangeMinBackoff), remoteChangeMaxBackoff)
			slog.DebugContext(ctx, "environment change poll failed", "environmentId", environment.ID, "error", err)
		}
		if ctx.Err() != nil {
			return
		}
	}
}

func (h *EnvironmentHandler) CreateEnvironment(ctx context.Context, input *CreateEnvironmentInput) (*handlerutil.Out[types.Environment], error) {
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	submitted, err := input.SubmittedFields()
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid agent body")
	}

	created, err := h.environmentService.CreateEnvironment(ctx, &database.Environment{
		Name:    input.Body.Name,
		Status:  string(EnvironmentStatusPending),
		Enabled: !submitted["enabled"] || input.Body.Enabled,
	}, &user.ID, &user.Username)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), apiErr.Message)
	}

	out := h.environmentService.ApplyRuntimeState(toDTO(created))
	return &handlerutil.Out[types.Environment]{
		Body: types.ApiResponse[types.Environment]{
			Success: true,
			Data:    out,
		},
	}, nil
}

func (h *EnvironmentHandler) GetEnvironment(ctx context.Context, input *GetEnvironmentInput) (*handlerutil.Out[types.Environment], error) {
	env, err := h.environmentService.GetEnvironmentByID(ctx, input.ID)
	if err != nil {
		return nil, huma.Error404NotFound("Agent not found")
	}

	out := h.environmentService.ApplyRuntimeState(toDTO(env))
	if env.ID != LocalEnvironmentID {
		out.AgentMTLSCertificate = func() *types.AgentMTLSCertificate { // keep: optional field on a 22-field mapped DTO
			cert, certErr := h.mtls.ClientCertificate(ctx, env.ID)
			if certErr != nil {
				return nil
			}

			expiresAt := cert.NotAfter.UTC()
			now := time.Now().UTC()
			return &types.AgentMTLSCertificate{
				CommonName:    kit.Ternary(strings.TrimSpace(cert.Subject.CommonName) != "", new(strings.TrimSpace(cert.Subject.CommonName)), nil),
				ExpiresAt:     &expiresAt,
				DaysRemaining: new(int(math.Ceil(max(expiresAt.Sub(now), 0).Hours() / 24))),
				Expired:       now.After(expiresAt),
				ExpiringSoon:  now.Before(expiresAt) && expiresAt.Sub(now) <= agentMTLSCertificateExpiryWarningWindow,
			}
		}()
	}

	return &handlerutil.Out[types.Environment]{
		Body: types.ApiResponse[types.Environment]{
			Success: true,
			Data:    out,
		},
	}, nil
}

func (h *EnvironmentHandler) UpdateEnvironment(ctx context.Context, input *UpdateEnvironmentInput) (*handlerutil.Out[types.Environment], error) {
	submitted, err := input.SubmittedFields()
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid agent update body")
	}
	var enabled *bool
	if input.ID != LocalEnvironmentID && submitted["enabled"] {
		enabled = &input.Body.Enabled
	}

	permissions, _ := middleware.PermissionsFromContext(ctx)
	if submitted["failover"] && !permissions.IsGlobalAdmin() {
		return nil, huma.Error403Forbidden("only a global admin can change failover, because it starts workloads on other agents")
	}

	userID, username := currentUserRefs(ctx)
	updated, updateErr := h.environmentService.UpdateEnvironment(ctx, database.UpdateEnvironmentParams{
		ID:       input.ID,
		Name:     kit.Ternary(submitted["name"], &input.Body.Name, nil),
		Enabled:  enabled,
		Failover: kit.Ternary(input.ID != LocalEnvironmentID && submitted["failover"], &input.Body.Failover, nil),
	}, userID, username)
	if updateErr != nil {
		apiErr := common.ToAPIError(updateErr)
		if apiErr.HTTPStatus() == http.StatusInternalServerError {
			return nil, huma.Error500InternalServerError("Failed to update agent")
		}
		return nil, huma.NewError(apiErr.HTTPStatus(), apiErr.Message)
	}

	if updated.Enabled {
		go func(syncCtx context.Context, envID, envName string) {
			status, testErr := h.environmentService.TestConnection(syncCtx, envID)
			if testErr != nil {
				slog.WarnContext(syncCtx, "Failed to test connection after environment update",
					"environmentId", envID, "environmentName", envName, "status", status, "error", testErr)
			}
		}(context.WithoutCancel(ctx), input.ID, updated.Name)
	}

	out := h.environmentService.ApplyRuntimeState(toDTO(updated))
	return &handlerutil.Out[types.Environment]{
		Body: types.ApiResponse[types.Environment]{
			Success: true,
			Data:    out,
		},
	}, nil
}

func currentUserRefs(ctx context.Context) (userID, username *string) {
	if user, _ := handlerutil.CurrentUserFromContext(ctx); user != nil {
		return new(user.ID), new(user.Username)
	}
	return nil, nil
}

func (h *EnvironmentHandler) DeleteEnvironment(ctx context.Context, input *DeleteEnvironmentInput) (*handlerutil.Out[types.MessageResponse], error) {
	if input.ID == LocalEnvironmentID {
		return nil, huma.Error400BadRequest("Cannot delete local agent")
	}

	userID, username := currentUserRefs(ctx)
	if err := h.environmentService.DeleteEnvironment(ctx, input.ID, userID, username); err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to delete agent: "+apiErr.Message)
	}

	return handlerutil.MessageOutput("Agent deleted successfully", ""), nil
}

func (h *EnvironmentHandler) TestConnection(ctx context.Context, input *TestConnectionInput) (*handlerutil.Out[types.EnvironmentTest], error) {
	status, err := h.environmentService.TestConnection(ctx, input.ID)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), apiErr.Message)
	}

	return &handlerutil.Out[types.EnvironmentTest]{
		Body: types.ApiResponse[types.EnvironmentTest]{
			Success: true,
			Data:    types.EnvironmentTest{Status: status},
		},
	}, nil
}

func (h *EnvironmentHandler) RestartTunnel(ctx context.Context, input *RestartTunnelInput) (*handlerutil.Out[types.EnvironmentTunnelRestart], error) {
	userID, username := currentUserRefs(ctx)
	result, err := h.environmentService.RestartTunnel(ctx, input.ID, userID, username)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to restart agent tunnel: "+apiErr.Message)
	}

	return &handlerutil.Out[types.EnvironmentTunnelRestart]{
		Body: types.ApiResponse[types.EnvironmentTunnelRestart]{
			Success: true,
			Data:    result,
		},
	}, nil
}

func (h *EnvironmentHandler) SyncEnvironment(ctx context.Context, input *SyncEnvironmentInput) (*handlerutil.Out[types.MessageResponse], error) {
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	runtimeCtx := activity.ActivityRuntimeContext(ctx, h.appCtx)
	activityID, err := h.environmentService.SyncResourcesToEnvironment(runtimeCtx, input.ID, user, h.activityService)
	if err != nil {
		return nil, huma.NewError(common.ToAPIError(err).HTTPStatus(), err.Error())
	}

	return handlerutil.MessageOutput("Agent synced successfully", activityID), nil
}

func (h *EnvironmentHandler) triggerEnvironmentResourceSync(ctx context.Context, environmentID, environmentName, reason string) {
	h.environmentService.ForgetSyncState(environmentID)
	detachedCtx := context.WithoutCancel(ctx)

	for _, resource := range h.environmentService.resourceSyncs() {
		go func() {
			syncCtx, cancel := context.WithTimeout(detachedCtx, timeouts.DefaultAgentProxy)
			defer cancel()
			if err := resource.sync(syncCtx, environmentID); err != nil {
				slog.WarnContext(syncCtx, "Failed to sync resources to environment",
					"kind", resource.kind, "environmentId", environmentID, "environmentName", environmentName, "reason", reason, "error", err.Error())
			}
		}()
	}
}

func (h *EnvironmentHandler) PairEnvironment(ctx context.Context, input *PairEnvironmentInput) (*handlerutil.Out[types.MessageResponse], error) {
	if input.XAPIKey == "" {
		return nil, huma.Error400BadRequest("X-API-Key header is required")
	}

	envID, err := h.apiKeyService.GetEnvironmentByApiKey(ctx, input.XAPIKey)
	if err != nil {
		slog.ErrorContext(ctx, "Failed to validate API key for pairing", "error", err.Error())
		return nil, huma.Error401Unauthorized("Invalid API key")
	}

	if envID == nil {
		return nil, huma.Error400BadRequest("API key is not linked to an agent")
	}

	env, err := h.environmentService.GetEnvironmentByID(ctx, *envID)
	if err != nil {
		slog.ErrorContext(ctx, "Failed to get environment", "environmentId", *envID, "error", err.Error())
		return nil, huma.Error404NotFound("Agent not found")
	}

	if env.Status != string(EnvironmentStatusPending) {
		return nil, huma.Error400BadRequest("Agent is not in pending status")
	}

	_, err = h.environmentService.UpdateEnvironment(ctx, database.UpdateEnvironmentParams{
		ID:     *envID,
		Status: new(string(EnvironmentStatusOnline)),
	}, nil, nil)
	if err != nil {
		slog.ErrorContext(ctx, "Failed to update environment status", "environmentId", *envID, "error", err.Error())
		return nil, huma.Error500InternalServerError("Failed to complete pairing")
	}

	slog.InfoContext(ctx, "Environment pairing completed", "environmentId", *envID, "environmentName", env.Name)
	h.triggerEnvironmentResourceSync(ctx, *envID, env.Name, "environment pairing")

	return handlerutil.MessageOutput("Agent pairing completed successfully", ""), nil
}

func (h *EnvironmentHandler) CreateDeploymentSnippets(ctx context.Context, input *CreateDeploymentSnippetsInput) (*handlerutil.Out[types.DeploymentSnippet], error) {
	snippets, err := h.environmentService.MintDeploymentSnippets(ctx, input.ID, h.mtls)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), apiErr.Message)
	}

	return &handlerutil.Out[types.DeploymentSnippet]{
		Body: types.ApiResponse[types.DeploymentSnippet]{
			Success: true,
			Data: types.DeploymentSnippet{
				DockerRun:       snippets.DockerRun,
				DockerCompose:   snippets.DockerCompose,
				InstallCommand:  snippets.InstallCommand,
				EnrollmentToken: snippets.EnrollmentToken,
				MTLS: func() *types.DeploymentSnippetMTLS {
					if snippets.MTLS == nil {
						return nil
					}
					files := make([]types.DeploymentSnippetFile, 0, len(snippets.MTLS.Files))
					for _, file := range snippets.MTLS.Files {
						files = append(files, types.DeploymentSnippetFile{
							Name:          file.Name,
							Content:       file.Content,
							DownloadURL:   fmt.Sprintf("/api/agents/%s/deployment/mtls/%s", input.ID, file.Name),
							ContainerPath: file.ContainerPath,
							Permissions:   file.Permissions,
						})
					}
					return &types.DeploymentSnippetMTLS{
						DockerRun:      snippets.MTLS.DockerRun,
						DockerCompose:  snippets.MTLS.DockerCompose,
						InstallCommand: snippets.MTLS.InstallCommand,
						Files:          files,
						HostDirHint:    snippets.MTLS.HostDirHint,
					}
				}(),
			},
		},
	}, nil
}

func (h *EnvironmentHandler) ListEnrollmentTokens(ctx context.Context, _ *struct{}) (*handlerutil.Out[[]types.EnrollmentToken], error) {
	tokens, err := h.environmentService.ListEnrollmentTokens(ctx)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), apiErr.Message)
	}
	return &handlerutil.Out[[]types.EnrollmentToken]{
		Body: types.ApiResponse[[]types.EnrollmentToken]{
			Success: true,
			Data:    tokens,
		},
	}, nil
}

func (h *EnvironmentHandler) CreateEnrollmentToken(ctx context.Context, input *CreateEnrollmentTokenInput) (*handlerutil.Out[types.EnrollmentTokenCreated], error) {
	created, err := h.environmentService.CreateEnrollmentToken(ctx, CreateEnrollmentTokenParams{
		Request: input.Body,
		Actor:   handlerutil.CurrentActor(ctx),
	})
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), apiErr.Message)
	}
	return &handlerutil.Out[types.EnrollmentTokenCreated]{
		Body: types.ApiResponse[types.EnrollmentTokenCreated]{
			Success: true,
			Data:    *created,
		},
	}, nil
}

func (h *EnvironmentHandler) GetEnrollmentTokenSecret(ctx context.Context, input *GetEnrollmentTokenSecretInput) (*handlerutil.Out[types.EnrollmentTokenSecret], error) {
	ps, _ := middleware.PermissionsFromContext(ctx)
	secret, err := h.environmentService.RevealEnrollmentToken(ctx, RevealEnrollmentTokenParams{
		Permissions: ps,
		ID:          input.ID,
		Actor:       handlerutil.CurrentActor(ctx),
	})
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), apiErr.Message)
	}
	return &handlerutil.Out[types.EnrollmentTokenSecret]{
		Body: types.ApiResponse[types.EnrollmentTokenSecret]{
			Success: true,
			Data:    *secret,
		},
	}, nil
}

func (h *EnvironmentHandler) DeleteEnrollmentToken(ctx context.Context, input *DeleteEnrollmentTokenInput) (*handlerutil.Out[types.MessageResponse], error) {
	if err := h.environmentService.DeleteEnrollmentToken(ctx, input.ID, handlerutil.CurrentActor(ctx)); err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), apiErr.Message)
	}
	return handlerutil.MessageOutput("Enrollment token revoked", ""), nil
}

func (h *EnvironmentHandler) GetEnvironmentVersion(ctx context.Context, input *GetEnvironmentVersionInput) (*handlerutil.Out[types.VersionInfo], error) {
	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := httpx.CollectEnvironmentData(ctx, nil, func([]types.EnvironmentData[types.VersionInfo]) types.VersionInfo {
			return types.VersionInfo{}
		})
		if err != nil {
			return nil, huma.Error500InternalServerError("Failed to get agent versions: " + err.Error())
		}
		return &handlerutil.Out[types.VersionInfo]{Body: body}, nil
	}

	env, err := h.environmentService.GetEnvironmentByID(ctx, input.ID)
	if err != nil {
		return nil, huma.Error404NotFound("Agent not found")
	}

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	var versionInfo types.VersionInfo
	if env.ID == LocalEnvironmentID {
		versionInfo = *h.localVersion(reqCtx, input.ReleaseNotes)
	} else if proxyErr := h.environmentService.ProxyJSONRequestForEnvironment(
		reqCtx, *env, http.MethodGet, "/api/app/version?releaseNotes="+strconv.FormatBool(input.ReleaseNotes), nil, &versionInfo,
	); proxyErr != nil {
		return nil, handlerutil.TranslateRemoteProxyError(proxyErr)
	}

	// A successful reply proves the environment is online.
	if updateErr := h.environmentService.UpdateEnvironmentHeartbeat(ctx, input.ID); updateErr != nil {
		slog.WarnContext(ctx, "Failed to update environment heartbeat", "environmentId", input.ID, "error", updateErr)
	}

	return &handlerutil.Out[types.VersionInfo]{
		Body: types.ApiResponse[types.VersionInfo]{
			Success: true,
			Data:    versionInfo,
		},
	}, nil
}

func (h *EnvironmentHandler) DownloadAgentMTLSCA(ctx context.Context, _ *DownloadAgentMTLSCAInput) (*huma.StreamResponse, error) {
	caPath, err := h.mtls.CAPath(ctx)
	if err != nil {
		return nil, huma.Error404NotFound("Arcane-managed agent mTLS CA is not available")
	}

	caAbs, err := filepath.Abs(caPath)
	if err != nil {
		slog.ErrorContext(ctx, "Failed to read generated agent mTLS CA", "path", caPath, "error", err.Error())
		return nil, huma.Error500InternalServerError("Failed to read Arcane-generated agent mTLS CA")
	}
	caPEM, err := acfs.Host{}.ReadFile(ctx, caAbs)
	if err != nil {
		slog.ErrorContext(ctx, "Failed to read generated agent mTLS CA", "path", caPath, "error", err.Error())
		return nil, huma.Error500InternalServerError("Failed to read Arcane-generated agent mTLS CA")
	}

	fileName := cmp.Or(strings.TrimSpace(filepath.Base(caPath)), "ca.crt")
	return h.mtlsDownloadResponse(nil, "application/x-pem-file", fileName, caPEM,
		"mTLS CA downloaded", fmt.Sprintf("Administrator downloaded agent mTLS CA %q", fileName),
		database.JSON{"fileName": fileName, "kind": "ca"}), nil
}

func (h *EnvironmentHandler) DownloadEnvironmentMTLSBundle(ctx context.Context, input *DownloadEnvironmentMTLSBundleInput) (*huma.StreamResponse, error) {
	env, files, err := h.loadEnvironmentMTLSFiles(ctx, input.ID)
	if err != nil {
		return nil, err
	}

	var archive bytes.Buffer
	zipWriter := zip.NewWriter(&archive)

	for _, file := range files {
		downloadName := environmentMTLSAssetDownloadName(env, file.Name)
		header := &zip.FileHeader{
			Name:   downloadName,
			Method: zip.Deflate,
		}
		header.SetMode(func() os.FileMode {
			if parsed, parseErr := strconv.ParseUint(strings.TrimSpace(file.Permissions), 8, 32); parseErr == nil && parsed != 0 {
				return os.FileMode(parsed)
			}
			return 0o644
		}())

		entry, createErr := zipWriter.CreateHeader(header)
		if createErr != nil {
			slog.ErrorContext(ctx, "Failed to create mTLS bundle entry", "environmentId", input.ID, "fileName", downloadName, "error", createErr.Error())
			return nil, huma.Error500InternalServerError("Failed to build mTLS bundle")
		}

		if _, writeErr := entry.Write([]byte(file.Content)); writeErr != nil {
			slog.ErrorContext(ctx, "Failed to write mTLS bundle entry", "environmentId", input.ID, "fileName", downloadName, "error", writeErr.Error())
			return nil, huma.Error500InternalServerError("Failed to build mTLS bundle")
		}
	}

	if closeErr := zipWriter.Close(); closeErr != nil {
		slog.ErrorContext(ctx, "Failed to finalize mTLS bundle", "environmentId", input.ID, "error", closeErr.Error())
		return nil, huma.Error500InternalServerError("Failed to build mTLS bundle")
	}

	fileName := environmentMTLSDownloadBaseName(env) + "-mtls.zip"
	return h.mtlsDownloadResponse(env, "application/zip", fileName, archive.Bytes(),
		"mTLS bundle downloaded", fmt.Sprintf("Administrator downloaded agent mTLS bundle %q (%d files)", fileName, len(files)),
		database.JSON{"fileName": fileName, "kind": "bundle", "fileCount": len(files)}), nil
}

func (h *EnvironmentHandler) DownloadEnvironmentMTLSFile(ctx context.Context, input *DownloadEnvironmentMTLSFileInput) (*huma.StreamResponse, error) {
	env, files, err := h.loadEnvironmentMTLSFiles(ctx, input.ID)
	if err != nil {
		return nil, err
	}
	index := slices.IndexFunc(files, func(file types.DeploymentSnippetFile) bool { return file.Name == input.FileName })
	if index < 0 {
		return nil, huma.Error404NotFound("Requested mTLS asset was not found")
	}
	file := files[index]

	return h.mtlsDownloadResponse(env, "application/x-pem-file", environmentMTLSAssetDownloadName(env, file.Name), []byte(file.Content),
		"mTLS asset downloaded", fmt.Sprintf("Administrator downloaded agent mTLS asset %q", file.Name),
		database.JSON{"fileName": file.Name, "kind": "file"}), nil
}

func (h *EnvironmentHandler) loadEnvironmentMTLSFiles(ctx context.Context, environmentID string) (*database.Environment, []types.DeploymentSnippetFile, error) {
	env, err := h.environmentService.GetEnvironmentByID(ctx, environmentID)
	if err != nil {
		return nil, nil, huma.Error404NotFound("Agent not found")
	}
	if env.ID == LocalEnvironmentID {
		return nil, nil, huma.Error400BadRequest("The local agent has no mTLS assets")
	}
	snippets, err := h.environmentService.GenerateAgentDeploymentSnippets(ctx, AgentDeploymentSnippetsParams{
		EnvironmentID: env.ID,
		ManagerURL:    cmp.Or(h.cfg.AgentURL, h.cfg.GetAppURL()),
		MTLS:          h.mtls,
	})
	if err != nil {
		slog.ErrorContext(ctx, "Failed to generate environment mTLS assets", "environmentId", environmentID, "error", err.Error())
		return nil, nil, huma.Error500InternalServerError("Failed to generate agent mTLS assets")
	}

	if snippets.MTLS == nil || len(snippets.MTLS.Files) == 0 {
		return nil, nil, huma.Error404NotFound("mTLS assets are not available for this agent")
	}

	return env, snippets.MTLS.Files, nil
}

func (h *EnvironmentHandler) mtlsDownloadResponse(env *database.Environment, contentType, fileName string, content []byte, title, description string, metadata database.JSON) *huma.StreamResponse {
	return &huma.StreamResponse{
		Body: func(humaCtx huma.Context) { //nolint:contextcheck // context is obtained from humaCtx.Context()
			ctx := humaCtx.Context()
			humaCtx.SetHeader("Content-Type", contentType)
			humaCtx.SetHeader("Content-Disposition", fmt.Sprintf("attachment; filename=%q", fileName))
			humaCtx.SetHeader("Content-Length", strconv.Itoa(len(content)))

			if written, writeErr := humaCtx.BodyWriter().Write(content); writeErr != nil || written != len(content) {
				slog.WarnContext(ctx, "Failed to stream agent mTLS download", "fileName", fileName, "bytesWritten", written, "bytesExpected", len(content), "error", writeErr)
				return
			}

			if remoteAddr := strings.TrimSpace(middleware.GetRemoteAddrFromContext(ctx)); remoteAddr != "" {
				metadata["remoteAddr"] = remoteAddr
			}
			userID, username := currentUserRefs(ctx)
			if _, err := h.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
				Type:          eventInternal.EventTypeEnvironmentMTLSDownload,
				Severity:      eventInternal.EventSeverityInfo,
				Title:         title,
				Description:   description,
				ResourceType:  kit.Ternary(env != nil, new("environment"), nil),
				ResourceID:    kit.Ternary(env != nil, new(kit.FromPtr(env).ID), nil),
				ResourceName:  kit.Ternary(env != nil, new(kit.FromPtr(env).Name), nil),
				UserID:        userID,
				Username:      username,
				EnvironmentID: kit.Ternary(env != nil, new(kit.FromPtr(env).ID), nil),
				Metadata:      metadata,
			}); err != nil {
				slog.WarnContext(ctx, "Failed to record mTLS audit event", "type", string(eventInternal.EventTypeEnvironmentMTLSDownload), "error", err)
			}
		},
	}
}

func environmentMTLSDownloadBaseName(env *database.Environment) string {
	baseName := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			return r
		default:
			return '-'
		}
	}, strings.TrimSpace(env.Name))
	return cmp.Or(strings.Trim(baseName, "-"), "environment") + "-" + env.ID
}

func environmentMTLSAssetDownloadName(env *database.Environment, fileName string) string {
	if fileName == "agent.crt" {
		return environmentMTLSDownloadBaseName(env) + ".pem"
	}
	return fileName
}
