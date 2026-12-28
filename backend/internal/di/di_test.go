package di

import (
	"context"
	"net/http"
	"testing"

	"github.com/go-openapi/testify/v2/require"
	"go.uber.org/fx"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	apikeyInternal "getarcane.dev/arcane/v3/internal/apikey"
	appimagesInternal "getarcane.dev/arcane/v3/internal/appimages"
	authInternal "getarcane.dev/arcane/v3/internal/auth"
	backupInternal "getarcane.dev/arcane/v3/internal/backup"
	buildInternal "getarcane.dev/arcane/v3/internal/build"
	"getarcane.dev/arcane/v3/internal/config"
	containerInternal "getarcane.dev/arcane/v3/internal/container"
	"getarcane.dev/arcane/v3/internal/database"
	destinationInternal "getarcane.dev/arcane/v3/internal/destination"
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
		RemoteDestination *destinationInternal.Module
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
