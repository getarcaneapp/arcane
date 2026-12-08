package di

import (
	"context"
	"net/http"
	"os"

	mobyClient "github.com/moby/moby/client"
	"go.uber.org/fx"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/activity"
	"getarcane.dev/arcane/v3/internal/apikey"
	"getarcane.dev/arcane/v3/internal/apns"
	"getarcane.dev/arcane/v3/internal/auth"
	"getarcane.dev/arcane/v3/internal/backup"
	"getarcane.dev/arcane/v3/internal/build"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/container"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/internal/diagnostics"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	"getarcane.dev/arcane/v3/internal/environment"
	"getarcane.dev/arcane/v3/internal/event"
	"getarcane.dev/arcane/v3/internal/gitops"
	"getarcane.dev/arcane/v3/internal/gitrepo"
	"getarcane.dev/arcane/v3/internal/health"
	"getarcane.dev/arcane/v3/internal/image"
	"getarcane.dev/arcane/v3/internal/imageupdate"
	"getarcane.dev/arcane/v3/internal/job"
	"getarcane.dev/arcane/v3/internal/kv"
	"getarcane.dev/arcane/v3/internal/ldap"
	"getarcane.dev/arcane/v3/internal/network"
	"getarcane.dev/arcane/v3/internal/notification"
	"getarcane.dev/arcane/v3/internal/podman"
	"getarcane.dev/arcane/v3/internal/port"
	"getarcane.dev/arcane/v3/internal/project"
	registryInternal "getarcane.dev/arcane/v3/internal/registry"
	"getarcane.dev/arcane/v3/internal/role"
	s3domain "getarcane.dev/arcane/v3/internal/s3"
	"getarcane.dev/arcane/v3/internal/scheduler"
	"getarcane.dev/arcane/v3/internal/session"
	"getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/internal/swarm"
	"getarcane.dev/arcane/v3/internal/system"
	"getarcane.dev/arcane/v3/internal/template"
	"getarcane.dev/arcane/v3/internal/updater"
	"getarcane.dev/arcane/v3/internal/upload"
	"getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/arcane/v3/internal/variable"
	"getarcane.dev/arcane/v3/internal/version"
	"getarcane.dev/arcane/v3/internal/volume"
	"getarcane.dev/arcane/v3/internal/vulnerability"
	"getarcane.dev/arcane/v3/internal/webhook"
	activitylib "getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/agent"
	libpodman "getarcane.dev/arcane/v3/pkg/podman"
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
			fx.Annotate(activity.NewActivityService, fx.As(fx.Self()), fx.As(new(activitylib.Service))),
			fx.Annotate(event.NewEventService, fx.OnStop(func(ctx context.Context, service *event.EventService) error { return service.Stop(ctx) })),
			job.NewJobService,
			fx.Annotate(role.NewRoleService, fx.OnStop((*role.RoleService).Stop)),
			fx.Annotate(apikey.NewApiKeyService, fx.OnStop((*apikey.ApiKeyService).Stop)),
			fx.Annotate(
				func(db *database.DB, roles *role.RoleService, settingsService *settings.SettingsService) *user.UserService {
					return user.NewUserService(user.UserServiceParams{
						DB:                   db,
						RoleService:          roles,
						SettingsService:      settingsService,
						RevokeSessionsExcept: session.RevokeAllUserSessionsExceptInDB,
					})
				},
				fx.OnStop((*user.UserService).Stop),
			),
			kv.NewKVService,
			session.NewSessionService,
			environment.NewLister,
			fx.Annotate(environment.NewRemoteTransport, fx.As(fx.Self()), fx.As(new(environment.RemoteProxy))),
			func(users *user.UserService, roles *role.RoleService, tokens *auth.TokenCache) environment.UserInvalidator {
				return func(userID string) {
					users.InvalidateUser(userID)
					roles.InvalidateUser(userID)
					tokens.InvalidateUser(userID)
				}
			},
			fx.Annotate(environment.NewEnvironmentService,
				fx.OnStart(func(ctx context.Context, service *environment.EnvironmentService) error {
					return service.LoadAccessTokens(ctx)
				}),
			),
			apns.NewApnsService,
			notification.NewNotificationService,
			fx.Annotate(provideWithWorkflows(vulnerability.NewVulnerabilityService), fx.As(fx.Self()), fx.As(new(vulnerability.ImageScanner))),
			provideImageUpdateService,
			provideWithWorkflows(image.NewImageService),
			build.NewBuildService,
			project.NewLifecycleService,
			container.NewContainerService,
			network.NewNetworkService,
			port.NewPortService,
			swarm.NewSwarmService,
			template.NewTemplateService,
			fx.Annotate(provideSystemService, fx.As(fx.Self()), fx.As(new(updater.SelfUpgrader))),
			diagnostics.NewDiagnosticsService,
			provideWithWorkflows(gitops.NewGitOpsSyncService),
			fx.Annotate(variable.NewVariableService, fx.As(fx.Self()), fx.As(new(environment.VariableSyncer))),
			backup.NewRecoveryKeyStore,
			backup.NewPolicies,
			upload.NewUploadService,
			health.NewService,
			fx.Annotate(auth.NewTokenCache, fx.OnStop((*auth.TokenCache).Stop)),
			auth.NewAuthService,
			ldap.NewLdapService,
			settings.NewSettingsSearchService,
			fx.Annotate(settings.NewSettingsService, fx.OnStop(func(ctx context.Context, service *settings.SettingsService) error { return service.Stop(ctx) })),
			provideVolumeService,
			webhook.NewWebhookService,
		),
		fx.Provide(
			provideDockerClientService,
			func(
				db *database.DB,
				localSettings *settings.SettingsService,
				localEvent *event.EventService,
				localImage *image.ImageService,
				localDocker *dockerInternal.DockerClientService,
				localBuild *build.BuildService,
				lifecycleService *project.LifecycleService,
				localKv *kv.KVService,
				localRegistry *registryInternal.ContainerRegistryService,
				localUploads *upload.UploadService,
				cfg *config.Config,
			) *project.ProjectService {
				return project.NewProjectService(project.ProjectServiceParams{
					DB:                       db,
					SettingsService:          localSettings,
					EventService:             localEvent,
					ImageService:             localImage,
					DockerService:            localDocker,
					BuildService:             localBuild,
					LifecycleService:         lifecycleService,
					ContainerRegistryService: localRegistry,
					Uploads:                  localUploads,
					Config:                   cfg,
					KVService:                localKv,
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
				eventService *event.EventService,
				imageUpdate *imageupdate.ImageUpdateService,
				settingsService *settings.SettingsService,
			) *version.VersionService {
				return version.NewVersionService(version.VersionServiceParams{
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
			func(
				db *database.DB,
				cfg *config.Config,
				eventService *event.EventService,
				settingsService *settings.SettingsService,
				localEnvironment *environment.EnvironmentService,
			) *gitrepo.GitRepositoryService {
				return gitrepo.NewGitRepositoryService(gitrepo.GitRepositoryServiceParams{
					DB:                    db,
					WorkDir:               cfg.GitWorkDir,
					EventService:          eventService,
					SettingsService:       settingsService,
					CheckRemoteReferences: localEnvironment.CheckGitRepositoryReferences,
				})
			},
			func(db *database.DB, localEnvironment *environment.EnvironmentService) *s3domain.S3DestinationService {
				return s3domain.NewS3DestinationService(db, localEnvironment.CheckS3DestinationReferences)
			},
			func(db *database.DB, localDocker *dockerInternal.DockerClientService, kvService *kv.KVService, settingsService *settings.SettingsService) *registryInternal.ContainerRegistryService {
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
			func(localDocker *dockerInternal.DockerClientService, notificationService *notification.NotificationService) *podman.Service {
				return podman.NewService(podman.Config{
					Engine: localDocker.Engine,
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
					NewSystemd: func(rootless bool) libpodman.Systemd {
						// Podman detection resolved the host before it asks for systemd.
						host, _ := localDocker.DockerHost()
						return libpodman.NewSystemd(libpodman.SystemdConfig{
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
			event.New,
			gitrepo.New,
			job.New,
			image.New,
			container.New,
			swarm.New,
			podman.New,
			system.New,
			volume.New,
			updater.New,
			vulnerability.New,
			provideProjectModule,
			gitops.New,
			variable.New,
			upload.New,
			health.New,
			func(service *activity.ActivityService, localEnvironment *environment.EnvironmentService, eventService *event.EventService) *activity.Module {
				return activity.New(service, activity.EnvironmentDependencies{
					ProxyJSONRequest:               localEnvironment.ProxyJSONRequest,
					ListActiveRemoteEnvironments:   localEnvironment.ListActiveRemoteEnvironments,
					GetActiveRemoteEnvironment:     localEnvironment.GetActiveRemoteEnvironmentSnapshot,
					ProxyJSONRequestForEnvironment: localEnvironment.ProxyJSONRequestForEnvironment,
					ResolveEnvironmentName:         localEnvironment.ResolveEnvironmentName,
					Changes:                        eventService.Changes,
					EnvironmentChanges:             eventService.EnvironmentChanges,
				})
			},
			func(service *imageupdate.ImageUpdateService, imageService *image.ImageService) *imageupdate.Module {
				return imageupdate.New(service, imageService.GetUpdateInfoByImageRefs)
			},
			func(service *settings.SettingsService, search *settings.SettingsSearchService, localEnvironment *environment.EnvironmentService, cfg *config.Config, mtls *agent.MTLS) *settings.Module {
				return settings.New(settings.ModuleParams{
					Service:         service,
					Search:          search,
					ProxyRemoteJSON: localEnvironment.ProxyJSONRequest,
					Config:          cfg,
					MTLS:            mtls,
				})
			},
			func(service *s3domain.S3DestinationService, localEnvironment *environment.EnvironmentService) *s3domain.Module {
				return s3domain.New(service, func(ctx context.Context) {
					localEnvironment.QueueRemoteSync(ctx, "S3 destinations", localEnvironment.SyncS3DestinationsToEnvironment)
				})
			},
			func(service *registryInternal.ContainerRegistryService, localEnvironment *environment.EnvironmentService) *registryInternal.Module {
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
			scheduler.NewPruningVolumeHelperJob,
			scheduler.NewScheduledPruneJob,
			provideFilesystemWatcherJob,
			fx.Annotate(scheduler.NewVulnerabilityScanJob, fx.ResultTags(`name:"vulnerability-scan"`)),
			scheduler.NewVulnerabilityRiskJob,
			fx.Annotate(scheduler.NewAutoPatchJob, fx.ResultTags(`name:"auto-patch"`)),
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
