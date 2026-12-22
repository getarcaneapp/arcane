package di

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"gorm.io/gorm"

	mobyEvents "github.com/moby/moby/api/types/events"

	"kit.getarcane.app/sys/crypto"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	apikeyInternal "getarcane.dev/arcane/v3/internal/apikey"
	appimagesInternal "getarcane.dev/arcane/v3/internal/appimages"
	authInternal "getarcane.dev/arcane/v3/internal/auth"
	backupInternal "getarcane.dev/arcane/v3/internal/backup"
	buildInternal "getarcane.dev/arcane/v3/internal/build"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	containerInternal "getarcane.dev/arcane/v3/internal/container"
	"getarcane.dev/arcane/v3/internal/database"
	diagnosticsInternal "getarcane.dev/arcane/v3/internal/diagnostics"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	federatedInternal "getarcane.dev/arcane/v3/internal/federated"
	gitopsInternal "getarcane.dev/arcane/v3/internal/gitops"
	gitrepoInternal "getarcane.dev/arcane/v3/internal/gitrepo"
	imageInternal "getarcane.dev/arcane/v3/internal/image"
	imageupdateInternal "getarcane.dev/arcane/v3/internal/imageupdate"
	jobInternal "getarcane.dev/arcane/v3/internal/job"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	networkInternal "getarcane.dev/arcane/v3/internal/network"
	notificationInternal "getarcane.dev/arcane/v3/internal/notification"
	oidcInternal "getarcane.dev/arcane/v3/internal/oidc"
	passkeyInternal "getarcane.dev/arcane/v3/internal/passkey"
	podmanInternal "getarcane.dev/arcane/v3/internal/podman"
	portInternal "getarcane.dev/arcane/v3/internal/port"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	registryInternal "getarcane.dev/arcane/v3/internal/registry"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	s3Internal "getarcane.dev/arcane/v3/internal/s3"
	"getarcane.dev/arcane/v3/internal/scheduler"
	"getarcane.dev/arcane/v3/internal/scheduler/flow"
	sessionInternal "getarcane.dev/arcane/v3/internal/session"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	swarmInternal "getarcane.dev/arcane/v3/internal/swarm"
	systemInternal "getarcane.dev/arcane/v3/internal/system"
	templateInternal "getarcane.dev/arcane/v3/internal/template"
	updaterInternal "getarcane.dev/arcane/v3/internal/updater"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	variableInternal "getarcane.dev/arcane/v3/internal/variable"
	versionInternal "getarcane.dev/arcane/v3/internal/version"
	volumeInternal "getarcane.dev/arcane/v3/internal/volume"
	vulnerabilityInternal "getarcane.dev/arcane/v3/internal/vulnerability"
	webhookInternal "getarcane.dev/arcane/v3/internal/webhook"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/oidc"
	"getarcane.dev/types/v3"
)

type (
	graphParams struct {
		fx.In

		AppImages         *appimagesInternal.ApplicationImagesService
		User              *userInternal.UserService
		Project           *projectInternal.ProjectService
		Environment       *environmentInternal.EnvironmentService
		Settings          *settingsInternal.SettingsService
		KV                *kvInternal.KVService
		JobSchedule       *jobInternal.JobService
		Container         *containerInternal.Module
		Image             *imageInternal.ImageService
		Build             *buildInternal.BuildService
		Lifecycle         *projectInternal.LifecycleService
		Volume            *volumeInternal.Module
		BackupEngine      *backupInternal.Engine
		S3Destination     *s3Internal.Module
		Network           *networkInternal.NetworkService
		Port              *portInternal.PortService
		Swarm             *swarmInternal.SwarmService
		ImageUpdate       *imageupdateInternal.ImageUpdateService
		Session           *sessionInternal.SessionService
		Auth              *authInternal.AuthService
		Oidc              *oidcInternal.OidcService
		Passkey           *passkeyInternal.PasskeyService
		Docker            *dockerInternal.DockerClientService
		Template          *templateInternal.TemplateService
		ContainerRegistry *registryInternal.ContainerRegistryService
		System            *systemInternal.Module
		Diagnostics       *diagnosticsInternal.DiagnosticsService
		Updater           *updaterInternal.Module
		Event             *eventInternal.EventService
		Activity          *activityInternal.ActivityService
		Version           *versionInternal.VersionService
		Notification      *notificationInternal.NotificationService
		ApiKey            *apikeyInternal.ApiKeyService
		Federated         *federatedInternal.FederatedCredentialService
		GitRepository     *gitrepoInternal.GitRepositoryService
		GitOpsSync        *gitopsInternal.GitOpsSyncService
		Webhook           *webhookInternal.Module
		Vulnerability     *vulnerabilityInternal.VulnerabilityService
		Podman            *podmanInternal.Module
		Role              *roleInternal.RoleService
		Variable          *variableInternal.VariableService
		AuthMiddleware    *authInternal.AuthMiddleware
		JWKSetManager     *oidc.KeySetManager

		AutoUpdate             *flow.Job `name:"auto-update"`
		ImageUpdateWatcher     *scheduler.ImageUpdateWatcher
		DockerClientRefresh    *scheduler.DockerClientRefreshJob
		Analytics              *scheduler.AnalyticsJob
		EventCleanup           *scheduler.EventCleanupJob
		PruningVolumeHelper    *scheduler.PruningVolumeHelperJob
		ExpiredSessionsCleanup *scheduler.ExpiredSessionsCleanupJob
		ScheduledPrune         *scheduler.ScheduledPruneJob
		FilesystemWatcher      *scheduler.FilesystemWatcherJob
		VulnerabilityScan      *flow.Job `name:"vulnerability-scan"`
		AutoHeal               *scheduler.AutoHealJob
	}
)

func TestOptionsValidate(t *testing.T) {
	_, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	err := fx.ValidateApp(
		fx.Supply(
			cancel,
			&config.Config{},
			settingsInternal.Env{},
			(*database.DB)(nil),
			&http.Client{},
			&agent.MTLS{},
			fx.Annotated{Name: "encryptionKey", Target: "test-encryption-key"},
		),
		fx.Provide(func() context.Context { return t.Context() }),
		ActorOptions,
		ServiceOptions,
		JobOptions,
		fx.Invoke(func(graphParams) {}),
	)
	require.NoError(t, err)
}

func TestDockerEventLifecycle(t *testing.T) {
	for _, mode := range []string{"manager", "agent"} {
		t.Run(mode, func(t *testing.T) {
			streamStopped := make(chan struct{})
			var stopped sync.Once
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/_ping") {
					w.Header().Set("Api-Version", "1.56")
					return
				}
				if !strings.HasSuffix(r.URL.Path, "/events") {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				err := json.MarshalWrite(
					w,
					mobyEvents.Message{
						Type:   mobyEvents.ContainerEventType,
						Action: mobyEvents.ActionStart,
						Actor: mobyEvents.Actor{
							ID:         "daemon-container",
							Attributes: map[string]string{"name": "external"},
						},
					},
				)
				if err != nil {
					return
				}
				w.(http.Flusher).Flush()
				<-r.Context().Done()
				stopped.Do(func() { close(streamStopped) })
			}))
			t.Cleanup(server.Close)
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
			require.NoError(t, db.AutoMigrate(&eventInternal.Event{}, &settingsInternal.SettingVariable{}))
			databaseDB := &database.DB{DB: db}
			cfg := &config.Config{AgentEnabled: mode == "agent"}
			settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
				Ctx:    t.Context(),
				DB:     databaseDB,
				Config: cfg,
				Env:    settingsInternal.Env{"dockerHost": server.URL},
			})
			require.NoError(t, err)
			lifecycle := fxtest.NewLifecycle(t)
			eventService := eventInternal.NewEventService(databaseDB, cfg, nil)
			provideDockerClientService(dockerClientServiceParams{
				Ctx:           t.Context(),
				Lifecycle:     lifecycle,
				DB:            databaseDB,
				LocalSettings: settingsService,
				EventService:  eventService,
				Config:        &config.Config{LocalDockerEnabled: true},
			})
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 3*time.Second)
				defer cancel()
				require.NoError(t, lifecycle.Stop(ctx))
			})
			require.NoError(t, lifecycle.Start(t.Context()))
			require.Eventually(t, func() bool {
				var count int64
				return db.Model(&eventInternal.Event{}).Count(&count).Error == nil && count == 1
			}, 2*time.Second, 10*time.Millisecond)
			var record eventInternal.Event
			require.NoError(t, db.First(&record).Error)
			require.Equal(t, eventInternal.EventTypeContainerStart, record.Type)
			require.Equal(t, "System", *record.Username)
			require.Equal(t, "0", *record.EnvironmentID)
			require.Equal(t, "docker", record.Metadata["source"])
			stopCtx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			require.NoError(t, lifecycle.Stop(stopCtx))
			select {
			case <-streamStopped:
			case <-stopCtx.Done():
				t.Fatal("Docker event stream was not joined")
			}
		})
	}
}

func TestPasskeyServiceResetMFAInvalidatesTokenCache(t *testing.T) {
	ctx := t.Context()
	crypto.InitEncryption(crypto.Config{EncryptionKey: "test-encryption-key-for-testing-32bytes-min", Environment: "test"})
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(
		&userInternal.User{},
		&roleInternal.Role{},
		&roleInternal.UserRoleAssignment{},
		&sessionInternal.UserSession{},
		&settingsInternal.SettingVariable{},
		&eventInternal.Event{},
		&passkeyInternal.Passkey{},
		&passkeyInternal.PasskeyRecoveryCode{},
		&passkeyInternal.PasskeyCeremony{},
		&passkeyInternal.AuthTransaction{},
	))

	databaseDB := &database.DB{DB: db}
	cfg := &config.Config{
		AppUrl:           "https://arcane.example.test",
		JWTRefreshExpiry: time.Hour,
	}
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     databaseDB,
		Config: cfg,
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(ctx))) })

	roleService := roleInternal.NewRoleService(databaseDB)
	t.Cleanup(roleService.Stop)

	userService := userInternal.NewUserService(userInternal.UserServiceParams{
		DB:                   databaseDB,
		RoleService:          roleService,
		SettingsService:      settingsService,
		RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
	})
	t.Cleanup(userService.Stop)

	tokens := authInternal.NewTokenCache()
	t.Cleanup(tokens.Stop)

	authService := authInternal.NewAuthService(authInternal.AuthServiceParams{
		DB:              databaseDB,
		UserService:     userService,
		SettingsService: settingsService,
		EventService:    eventInternal.NewEventService(databaseDB, cfg, nil),
		SessionService:  sessionInternal.NewSessionService(databaseDB),
		RoleService:     roleService,
		TokenCache:      tokens,
		Config:          cfg,
	})
	passkeyService := providePasskeyService(databaseDB, cfg, userService, tokens)

	localUser := &userInternal.User{
		Username:          "mfa-reset-cache-user",
		PasskeyMFAEnabled: true,
	}
	createdUser, err := userService.CreateUser(ctx, localUser)
	require.NoError(t, err)

	tokenPair, err := authService.CompleteLogin(ctx, createdUser, types.SessionMeta{}, sessionInternal.UserSessionSourcePasskey, sessionInternal.PasskeyMFAMethod)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		var count int64
		return db.Model(&eventInternal.Event{}).Count(&count).Error == nil && count == 1
	}, 2*time.Second, 10*time.Millisecond)

	// Warm the 60-second TokenCache before resetting MFA.
	_, _, _, err = authService.VerifyToken(ctx, tokenPair.AccessToken)
	require.NoError(t, err)

	require.NoError(t, passkeyService.ResetMFAForUser(ctx, createdUser.ID))

	_, _, _, err = authService.VerifyToken(ctx, tokenPair.AccessToken)
	require.ErrorIs(t, err, common.ErrSessionRevoked)
}
