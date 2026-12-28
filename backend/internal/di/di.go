package di

import (
	"context"
	"net/http"
	"os"
	"time"

	"go.uber.org/fx"

	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	apikeyInternal "getarcane.dev/arcane/v3/internal/apikey"
	apnsInternal "getarcane.dev/arcane/v3/internal/apns"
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
	gitopsInternal "getarcane.dev/arcane/v3/internal/gitops"
	gitrepoInternal "getarcane.dev/arcane/v3/internal/gitrepo"
	healthInternal "getarcane.dev/arcane/v3/internal/health"
	imageInternal "getarcane.dev/arcane/v3/internal/image"
	imageupdateInternal "getarcane.dev/arcane/v3/internal/imageupdate"
	jobInternal "getarcane.dev/arcane/v3/internal/job"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	ldapInternal "getarcane.dev/arcane/v3/internal/ldap"
	metricsInternal "getarcane.dev/arcane/v3/internal/metrics"
	networkInternal "getarcane.dev/arcane/v3/internal/network"
	notificationInternal "getarcane.dev/arcane/v3/internal/notification"
	pluginInternal "getarcane.dev/arcane/v3/internal/plugin"
	podmanInternal "getarcane.dev/arcane/v3/internal/podman"
	portInternal "getarcane.dev/arcane/v3/internal/port"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	registryInternal "getarcane.dev/arcane/v3/internal/registry"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	"getarcane.dev/arcane/v3/internal/scheduler"
	sessionInternal "getarcane.dev/arcane/v3/internal/session"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	swarmInternal "getarcane.dev/arcane/v3/internal/swarm"
	systemInternal "getarcane.dev/arcane/v3/internal/system"
	templateInternal "getarcane.dev/arcane/v3/internal/template"
	updaterInternal "getarcane.dev/arcane/v3/internal/updater"
	uploadInternal "getarcane.dev/arcane/v3/internal/upload"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	variableInternal "getarcane.dev/arcane/v3/internal/variable"
	versionInternal "getarcane.dev/arcane/v3/internal/version"
	volumeInternal "getarcane.dev/arcane/v3/internal/volume"
	vulnerabilityInternal "getarcane.dev/arcane/v3/internal/vulnerability"
	webhookInternal "getarcane.dev/arcane/v3/internal/webhook"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/podman"
	"getarcane.dev/arcane/v3/resources"
	"getarcane.dev/types/v3"
)

var (
	ActorOptions = fx.Options(
		fx.Provide(provideActorRuntime, provideRunCoordinator),
		fx.Provide(provideAdmissionGate),
		fx.Provide(fx.Annotate(provideJobScheduler, fx.As(fx.Self()), fx.As(new(types.DynamicScheduler)), fx.As(new(types.JobController)))),
		fx.Provide(provideWorkflowEngine),
		fx.Provide(provideTunnelRegistry),
	)

	ServiceOptions = fx.Options(
		fx.Supply(
			resources.FS,
		),
		fx.Provide(
			fx.Annotate(activityInternal.NewActivityService, fx.As(fx.Self()), fx.As(new(activity.Service))),
			fx.Annotate(eventInternal.NewEventService, fx.OnStop(func(ctx context.Context, service *eventInternal.EventService) error { return service.Stop(ctx) })),
			jobInternal.NewJobService,
			fx.Annotate(roleInternal.NewRoleService, fx.OnStop((*roleInternal.RoleService).Stop)),
			fx.Annotate(apikeyInternal.NewApiKeyService, fx.OnStop((*apikeyInternal.ApiKeyService).Stop)),
			fx.Annotate(
				func(db *database.DB, roles *roleInternal.RoleService, settingsService *settingsInternal.SettingsService) *userInternal.UserService {
					return userInternal.NewUserService(userInternal.UserServiceParams{
						DB:                   db,
						RoleService:          roles,
						SettingsService:      settingsService,
						RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
					})
				},
				fx.OnStop((*userInternal.UserService).Stop),
			),
			kvInternal.NewKVService,
			sessionInternal.NewSessionService,
			environmentInternal.NewLister,
			fx.Annotate(environmentInternal.NewRemoteTransport, fx.As(fx.Self()), fx.As(new(environmentInternal.RemoteProxy))),
			func(users *userInternal.UserService, roles *roleInternal.RoleService, tokens *authInternal.TokenCache) environmentInternal.UserInvalidator {
				return func(userID string) {
					users.InvalidateUser(userID)
					roles.InvalidateUser(userID)
					tokens.InvalidateUser(userID)
				}
			},
			fx.Annotate(environmentInternal.NewEnvironmentService,
				fx.OnStart(func(ctx context.Context, service *environmentInternal.EnvironmentService) error {
					return service.LoadAccessTokens(ctx)
				}),
			),
			apnsInternal.NewApnsService,
			notificationInternal.NewNotificationService,
			fx.Annotate(provideWithWorkflows(vulnerabilityInternal.NewVulnerabilityService), fx.As(fx.Self()), fx.As(new(vulnerabilityInternal.ImageScanner))),
			provideImageUpdateService,
			imageInternal.NewImageService,
			buildInternal.NewBuildService,
			projectInternal.NewLifecycleService,
			containerInternal.NewContainerService,
			networkInternal.NewNetworkService,
			portInternal.NewPortService,
			metricsInternal.NewMetricsService,
			swarmInternal.NewSwarmService,
			templateInternal.NewTemplateService,
			fx.Annotate(provideSystemService, fx.As(fx.Self()), fx.As(new(updaterInternal.SelfUpgrader))),
			diagnosticsInternal.NewDiagnosticsService,
			provideWithWorkflows(gitopsInternal.NewGitOpsSyncService),
			fx.Annotate(variableInternal.NewVariableService, fx.As(fx.Self()), fx.As(new(environmentInternal.VariableSyncer))),
			backupInternal.NewRecoveryKeyStore,
			backupInternal.NewPolicies,
			uploadInternal.NewUploadService,
			healthInternal.NewService,
			fx.Annotate(authInternal.NewTokenCache, fx.OnStop((*authInternal.TokenCache).Stop)),
			authInternal.NewAuthService,
			pluginInternal.NewService,
			ldapInternal.NewLdapService,
			settingsInternal.NewSettingsSearchService,
			fx.Annotate(settingsInternal.NewSettingsService, fx.OnStop(func(ctx context.Context, service *settingsInternal.SettingsService) error { return service.Stop(ctx) })),
			provideVolumeService,
			provideWithWorkflows(webhookInternal.NewWebhookService),
		),
		fx.Provide(
			provideDockerClientService,
			func(
				db *database.DB,
				localSettings *settingsInternal.SettingsService,
				localEvent *eventInternal.EventService,
				localImage *imageInternal.ImageService,
				imageUpdates *imageupdateInternal.ImageUpdateService,
				localDocker *dockerInternal.DockerClientService,
				localBuild *buildInternal.BuildService,
				lifecycleService *projectInternal.LifecycleService,
				localKv *kvInternal.KVService,
				localRegistry *registryInternal.ContainerRegistryService,
				localUploads *uploadInternal.UploadService,
				cfg *config.Config,
				policies *backupInternal.Policies,
			) *projectInternal.ProjectService {
				return projectInternal.NewProjectService(projectInternal.ProjectServiceParams{
					DB:                       db,
					SettingsService:          localSettings,
					EventService:             localEvent,
					ImageService:             localImage,
					ImageUpdateService:       imageUpdates,
					DockerService:            localDocker,
					BuildService:             localBuild,
					LifecycleService:         lifecycleService,
					ContainerRegistryService: localRegistry,
					Uploads:                  localUploads,
					Config:                   cfg,
					KVService:                localKv,
					Policies:                 policies,
				})
			},
			provideBackupEngine,
			provideVolumeRepository,
			provideBackupContainers,
			func(
				httpClient *http.Client,
				cfg *config.Config,
				localRegistry *registryInternal.ContainerRegistryService,
				localDocker *dockerInternal.DockerClientService,
				eventService *eventInternal.EventService,
				imageUpdate *imageupdateInternal.ImageUpdateService,
				settingsService *settingsInternal.SettingsService,
			) *versionInternal.VersionService {
				return versionInternal.NewVersionService(versionInternal.VersionServiceParams{
					SignInProvider:           &cfg.SignInProvider,
					HTTPClient:               httpClient,
					AppVersion:               config.Version,
					Revision:                 config.Revision,
					ContainerRegistryService: localRegistry,
					DockerService:            localDocker,
					EventService:             eventService,
					ImageUpdateService:       imageUpdate,
					SettingsService:          settingsService,
				})
			},
			provideGitRepositoryService,
			func(db *database.DB, localEnvironment *environmentInternal.EnvironmentService) *destinationInternal.RemoteDestinationService {
				return destinationInternal.NewRemoteDestinationService(destinationInternal.RemoteDestinationServiceParams{
					DB:                     db,
					CheckRemoteReferences:  localEnvironment.CheckRemoteDestinationReferences,
					ForgetRemoteReferences: localEnvironment.ForgetRemoteDestinationReferences,
				})
			},
			func(
				db *database.DB,
				localDocker *dockerInternal.DockerClientService,
				kvService *kvInternal.KVService,
				settingsService *settingsInternal.SettingsService,
			) *registryInternal.ContainerRegistryService {
				return registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
					DB: db,
					DockerClient: func(ctx context.Context) (registryInternal.RegistryDaemonClient, error) {
						return localDocker.GetClient(ctx)
					},
					Engine:          localDocker.Engine,
					KVService:       kvService,
					SettingsService: settingsService,
				})
			},
			func(localDocker *dockerInternal.DockerClientService, notificationService *notificationInternal.NotificationService) *podmanInternal.Service {
				return podmanInternal.NewService(podmanInternal.Config{
					Engine: localDocker.Engine,
					ProbeTimeout: func() time.Duration {
						return localDocker.CallTimeout(dockerInternal.TimeoutDockerAPI)
					},
					ContainerLabels: func(ctx context.Context, containerRef string) (map[string]string, error) {
						inspect, err := localDocker.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerInspectResult, error) {
							return dockerClient.ContainerInspect(ctx, containerRef, mobyClient.ContainerInspectOptions{})
						})
						if err != nil {
							return nil, err
						}
						return kit.FromPtr(inspect.Container.Config).Labels, nil
					},
					Host: localDocker.DockerHost,
					NewSystemd: func(rootless bool) podman.Systemd {
						// Podman detection resolved the host before it asks for systemd.
						host, _ := localDocker.DockerHost()
						return podman.NewSystemd(podman.SystemdConfig{
							Getenv:   os.Getenv,
							Stat:     os.Stat,
							Host:     host,
							Rootless: rootless,
						})
					},
					NotifyUpdates: notificationService.SendBatchContainerUpdateNotification,
				})
			},
			provideUpdaterService,
			provideAuthMiddleware,
		),
		fx.Provide(
			eventInternal.New,
			gitrepoInternal.New,
			jobInternal.New,
			imageInternal.New,
			containerInternal.New,
			swarmInternal.New,
			podmanInternal.New,
			systemInternal.New,
			volumeInternal.New,
			updaterInternal.New,
			vulnerabilityInternal.New,
			provideProjectModule,
			gitopsInternal.New,
			variableInternal.New,
			uploadInternal.New,
			healthInternal.New,
			metricsInternal.New,
			func(service *activityInternal.ActivityService, localEnvironment *environmentInternal.EnvironmentService, eventService *eventInternal.EventService) *activityInternal.Module {
				return activityInternal.New(service, activityInternal.EnvironmentDependencies{
					ProxyJSONRequest:               localEnvironment.ProxyJSONRequest,
					ListActiveRemoteEnvironments:   localEnvironment.ListActiveRemoteEnvironments,
					GetActiveRemoteEnvironment:     localEnvironment.GetActiveRemoteEnvironmentSnapshot,
					ProxyJSONRequestForEnvironment: localEnvironment.ProxyJSONRequestForEnvironment,
					ResolveEnvironmentName:         localEnvironment.ResolveEnvironmentName,
					Changes:                        eventService.Changes,
					EnvironmentChanges:             eventService.EnvironmentChanges,
				})
			},
			func(service *imageupdateInternal.ImageUpdateService, imageService *imageInternal.ImageService) *imageupdateInternal.Module {
				return imageupdateInternal.New(service, imageService.GetUpdateInfoByImageRefs)
			},
			func(
				service *settingsInternal.SettingsService,
				search *settingsInternal.SettingsSearchService,
				localEnvironment *environmentInternal.EnvironmentService,
				cfg *config.Config,
				mtls *agent.MTLS,
			) *settingsInternal.Module {
				return settingsInternal.New(settingsInternal.ModuleParams{
					Service:         service,
					Search:          search,
					ProxyRemoteJSON: localEnvironment.ProxyJSONRequest,
					Config:          cfg,
					MTLS:            mtls,
				})
			},
			func(service *destinationInternal.RemoteDestinationService, localEnvironment *environmentInternal.EnvironmentService) *destinationInternal.Module {
				return destinationInternal.New(service, func(ctx context.Context) {
					localEnvironment.QueueRemoteSync(ctx, "remote destinations", localEnvironment.SyncRemoteDestinationsToEnvironment)
				})
			},
			func(service *registryInternal.ContainerRegistryService, localEnvironment *environmentInternal.EnvironmentService) *registryInternal.Module {
				return registryInternal.New(service, func(ctx context.Context) {
					localEnvironment.QueueRemoteSync(ctx, "registries", localEnvironment.SyncRegistriesToEnvironment)
				})
			},
		),
		managerServiceOptions,
	)

	JobOptions = fx.Options(
		fx.Provide(
			fx.Annotate(scheduler.NewAutoUpdateJob, fx.ResultTags(`name:"auto-update"`)),
			scheduler.NewImageUpdateWatcher,
			scheduler.NewDockerClientRefreshJob,
			scheduler.NewAnalyticsJob,
			scheduler.NewEventCleanupJob,
			scheduler.NewMetricsSamplerWatcher,
			scheduler.NewPruningVolumeHelperJob,
			scheduler.NewScheduledPruneJob,
			provideFilesystemWatcherJob,
			fx.Annotate(scheduler.NewVulnerabilityScanJob, fx.ResultTags(`name:"vulnerability-scan"`)),
			scheduler.NewVulnerabilityRiskJob,
			fx.Annotate(provideAutoPatchJob, fx.ResultTags(`name:"auto-patch"`)),
			scheduler.NewAutoHealJob,
			scheduler.NewActivitySweepJob,
			scheduler.NewUploadSessionsCleanupJob,
			scheduler.NewGitCloneCleanupJob,
			scheduler.NewBackupRepositoryPruneJob,
			scheduler.NewProjectBackupDiscoveryJob,
			fx.Annotate(scheduler.NewUpgradeLogCleanupJob, fx.ResultTags(`name:"upgrade-log-cleanup"`)),
		),
		managerJobOptions,
	)
)
