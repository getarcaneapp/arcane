package bootstrap

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/subosito/gotenv"
	"go.opentelemetry.io/contrib/bridges/otelslog"
	"go.opentelemetry.io/otel"
	"go.uber.org/fx"
	"go.uber.org/fx/fxevent"

	mobySwarm "github.com/moby/moby/api/types/swarm"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/buildables"
	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	buildInternal "getarcane.dev/arcane/v3/internal/build"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/config/schema"
	containerInternal "getarcane.dev/arcane/v3/internal/container"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/internal/di"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	gitopsInternal "getarcane.dev/arcane/v3/internal/gitops"
	imageInternal "getarcane.dev/arcane/v3/internal/image"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	notificationInternal "getarcane.dev/arcane/v3/internal/notification"
	podmanInternal "getarcane.dev/arcane/v3/internal/podman"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	swarmInternal "getarcane.dev/arcane/v3/internal/swarm"
	systemInternal "getarcane.dev/arcane/v3/internal/system"
	variableInternal "getarcane.dev/arcane/v3/internal/variable"
	volumeInternal "getarcane.dev/arcane/v3/internal/volume"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/francis"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/logging"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/arcane/v3/pkg/selfcontainer"
	"getarcane.dev/arcane/v3/pkg/standby"
	"getarcane.dev/arcane/v3/pkg/startup"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/arcane/v3/pkg/volumes"
	"getarcane.dev/types/v3"
)

type (
	initializeStartupStateParams struct {
		fx.In

		AppCtx context.Context
		Config *config.Config
		DB     *database.DB

		Volume      *volumeInternal.VolumeService
		Settings    *settingsInternal.SettingsService
		Environment *environmentInternal.EnvironmentService
		Activity    *activityInternal.ActivityService
		Event       *eventInternal.EventService
		GitOpsSync  *gitopsInternal.GitOpsSyncService
		Project     *projectInternal.ProjectService
		Container   *containerInternal.ContainerService
		Image       *imageInternal.ImageService
		Build       *buildInternal.BuildService
		KV          *kvInternal.KVService
		Docker      *dockerInternal.DockerClientService
	}
)

const (
	startupTaskTimeout = 30 * time.Second
	lockAwareKey       = "managers/lock"
)

func Bootstrap(ctx context.Context) (err error) {
	if err = gotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("load .env: %w", err)
	}
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}
	if err = cfg.Validate(); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	if legacyEnvErr := schema.CheckLegacyEnv(ctx); legacyEnvErr != nil {
		return legacyEnvErr
	}
	settingsEnv, err := settingsInternal.LoadEnv()
	if err != nil {
		return fmt.Errorf("load settings environment: %w", err)
	}
	runtimeIdentityCfg := &startup.RuntimeIdentityConfig{
		PUID:              cfg.PUID,
		PGID:              cfg.PGID,
		DockerHost:        startup.ResolveDockerHost(settingsEnv.ValueOrDefault("dockerHost"), os.Stat),
		DockerConfig:      cfg.DockerConfig,
		DatabaseURL:       cfg.DatabaseURL,
		ProjectsDirectory: settingsEnv.ValueOrDefault("projectsDirectory"),
		InContainer:       cfg.InContainer,
	}
	if err = startup.ApplyRequestedRuntimeIdentity(ctx, runtimeIdentityCfg); err != nil {
		return fmt.Errorf("apply runtime identity: %w", err)
	}
	cfg.DockerConfig = runtimeIdentityCfg.DockerConfig
	settingsEnv, err = settingsInternal.LoadEnv()
	if err != nil {
		return fmt.Errorf("reload settings environment: %w", err)
	}

	if cfg, err = joinManagers(ctx, cfg); err != nil {
		return fmt.Errorf("join the other managers: %w", err)
	}

	SetupSlogLogger(cfg, nil)
	defer FlushLogs()
	slog.InfoContext(ctx, "Arcane is starting...", "version", config.Version)
	if strings.TrimSpace(buildables.EnabledFeatures) != "" {
		slog.WarnContext(ctx, "Buildables are deprecated. Configure plugins in data/plugins.yaml and rebuild without ENABLED_FEATURES.", "buildables", buildables.EnabledFeatures)
	}
	startup.ApplyMemoryLimit(ctx)
	slog.InfoContext(ctx, "Arcane Identity Configuration", "puid", os.Getuid(), "pgid", os.Getgid())

	appCtx, cancelApp := context.WithCancelCause(ctx)
	appCtx = activity.WithAppLifecycleContext(appCtx)
	defer func() {
		switch {
		case err == nil || ctx.Err() != nil:
		case errors.Is(context.Cause(appCtx), common.ErrRestartRequested):
			err = common.ErrRestartRequested
		case cfg.DatabaseImportURL != "":
			slog.ErrorContext(ctx, "Could not move to PostgreSQL; this manager keeps using SQLite", "error", err)
			err = cmp.Or(os.Remove(config.ManagerSetupPath), common.ErrRestartRequested)
		}
	}()

	sharesDatabase := !cfg.AgentEnabled && strings.HasPrefix(cfg.DatabaseURL, "postgres")
	managers := &standby.Managers{}
	if sharesDatabase {
		lock, lockErr := standby.Wait(appCtx, cfg, managers)
		if lockErr != nil {
			cancelApp(nil)
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("wait for the manager lock: %w", lockErr)
		}
		defer lock.Hold(ctx, cancelApp)()
	}

	db, err := database.Initialize(appCtx, cfg.DatabaseURL, database.MigrationOptions{AllowDowngrade: cfg.AllowDowngrade, AgentMode: cfg.AgentEnabled})
	if err != nil {
		cancelApp(nil)
		return fmt.Errorf("failed to initialize database: %w", err)
	}
	slog.InfoContext(appCtx, "Database initialized successfully")
	defer func() {
		cancelApp(nil)
		if closeErr := db.Close(); closeErr != nil {
			slog.ErrorContext(ctx, "Error closing database", "error", closeErr)
		}
	}()

	if importErr := importDatabase(appCtx, cfg, db); importErr != nil {
		return fmt.Errorf("copy the SQLite database to PostgreSQL: %w", importErr)
	}

	encryptionKey, err := settingsInternal.ResolveEncryptionKey(appCtx, db, cfg)
	if err != nil {
		return fmt.Errorf("resolve encryption key: %w", err)
	}
	crypto.InitEncryption(crypto.Config{
		EncryptionKey: encryptionKey,
		Environment:   string(cfg.Environment),
	})
	kvService := kvInternal.NewKVService(db)
	if sharesDatabase {
		if takeOverErr := clearPreviousActorHost(appCtx, cfg, kvService); takeOverErr != nil {
			slog.WarnContext(appCtx, "Failed to remove the previous manager's actor host registration", "error", takeOverErr)
		}
	}

	instanceID, err := settingsInternal.EnsureInstanceID(appCtx, db)
	if err != nil {
		return err
	}
	volumes.SetOwner(instanceID)
	providers, err := setupTelemetry(ctx, cfg, slog.Default(), instanceID)
	if err != nil {
		return fmt.Errorf("setup telemetry: %w", err)
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
		defer cancel()
		if shutdownErr := providers.Shutdown(shutdownCtx); shutdownErr != nil {
			slog.ErrorContext(shutdownCtx, "Error shutting down telemetry", "error", shutdownErr)
		}
	}()
	if providers.loggerProvider != nil {
		SetupSlogLogger(cfg, otelslog.NewHandler(logging.InstrumentationName, otelslog.WithLoggerProvider(providers.loggerProvider)))
	}
	if providers.tracerProvider != nil || providers.meterProvider != nil || providers.loggerProvider != nil {
		slog.InfoContext(ctx, "OpenTelemetry export enabled", "traces", providers.tracerProvider != nil, "metrics", providers.meterProvider != nil, "logs", providers.loggerProvider != nil)
	}

	app := fx.New(applicationOptions(appCtx, cfg, settingsEnv, db, encryptionKey, cancelApp, providers, managers))

	startCtx, cancelStart := context.WithTimeout(appCtx, app.StartTimeout())
	defer cancelStart()
	if startErr := app.Start(startCtx); startErr != nil {
		return fmt.Errorf("start application: %w", errors.Join(startErr, context.Cause(appCtx)))
	}
	if sharesDatabase {
		if _, markerErr := kvService.CreateIfAbsent(appCtx, lockAwareKey, "true"); markerErr != nil {
			slog.WarnContext(appCtx, "Failed to record that this manager uses the manager lock", "error", markerErr)
		}
	}

	// appCtx also ends when a component stops the app itself; its cause is then the run error.
	var runErr error
	select {
	case <-appCtx.Done():
		if ctx.Err() == nil {
			runErr = context.Cause(appCtx)
		} else {
			slog.InfoContext(appCtx, "Context canceled")
		}
	case signal := <-app.Done():
		slog.InfoContext(appCtx, "Received shutdown signal", "signal", signal)
	}

	stopCtx, cancelStop := context.WithTimeout(context.WithoutCancel(ctx), app.StopTimeout())
	defer cancelStop()
	if stopErr := app.Stop(stopCtx); stopErr != nil {
		slog.ErrorContext(stopCtx, "Arcane did not shut down cleanly", "error", stopErr)
		return errors.Join(runErr, fmt.Errorf("stop application: %w", stopErr))
	}

	slog.InfoContext(context.WithoutCancel(appCtx), "Arcane shutdown complete")
	return runErr
}

func joinManagers(ctx context.Context, cfg *config.Config) (*config.Config, error) {
	if _, err := os.Stat(config.ManagerSetupPath); cfg.JoinToken == "" || !errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	setup, err := startup.JoinManager(ctx, startup.JoinManagerOptions{
		Token:  cfg.JoinToken,
		URL:    kit.Ternary(cfg.AgentListen == "", cfg.AgentURL, ""),
		Scheme: kit.Ternary(cfg.TLSEnabled, "https", "http"),
		Port:   cfg.Port,
	})
	if err != nil {
		return nil, err
	}
	if saveErr := config.SaveManagerSetup(setup); saveErr != nil {
		return nil, saveErr
	}
	return config.Load()
}

func clearPreviousActorHost(ctx context.Context, cfg *config.Config, store *kvInternal.KVService) error {
	_, lockAware, err := store.Get(ctx, lockAwareKey)
	if err != nil || !lockAware {
		return err
	}
	return francis.ClearHosts(ctx, cfg.DatabaseURL)
}

func importDatabase(ctx context.Context, cfg *config.Config, target *database.DB) error {
	if cfg.DatabaseImportURL == "" {
		return nil
	}
	instanceID, err := target.GetSetting(ctx, "instanceId")
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("check whether the PostgreSQL database is unused: %w", err)
	}
	if instanceID == "" {
		source, sourceErr := database.Initialize(ctx, cfg.DatabaseImportURL, database.MigrationOptions{})
		if sourceErr != nil {
			return sourceErr
		}
		defer func() { _ = source.Close() }()
		slog.InfoContext(ctx, "Copying the SQLite database to PostgreSQL")
		if err = francis.CopyStore(ctx, cfg.DatabaseImportURL, cfg.DatabaseURL); err != nil {
			return fmt.Errorf("copy the job history: %w", err)
		}
		rows, importErr := database.ImportSQLite(ctx, source, cfg.DatabaseURL)
		if importErr != nil {
			return importErr
		}
		slog.InfoContext(ctx, "Copied the SQLite database to PostgreSQL", "rows", rows)
	}
	saved := types.ManagerSetup{
		DatabaseURL: cfg.DatabaseURL,
		URL:         cfg.ManagerURL,
	}
	cfg.DatabaseImportURL = ""
	return config.SaveManagerSetup(saved)
}

func applicationOptions(
	appCtx context.Context,
	cfg *config.Config,
	settingsEnv settingsInternal.Env,
	db *database.DB,
	encryptionKey string,
	cancelApp context.CancelCauseFunc,
	providers *telemetryProviders,
	managers *standby.Managers,
) fx.Option {
	return fx.Options(
		fx.Supply(
			managers,
			cfg,
			settingsEnv,
			db,
			cancelApp,
			fx.Annotated{Name: "encryptionKey", Target: encryptionKey},
		),
		fx.Provide(
			func() context.Context { return appCtx },
			func(settingsService *settingsInternal.SettingsService) *http.Client {
				return httpx.NewHTTPClient(httpx.ClientConfig{
					Timeout:             timeouts.GetDuration(settingsService.GetSettingsConfig().HTTPClientTimeout.AsInt(), timeouts.DefaultHTTPClient),
					MaxIdleConnsPerHost: 32,
				})
			},
		),
		di.ActorOptions,
		di.ServiceOptions,
		di.JobOptions,
		serverOptions(cfg.AgentEnabled),
		fx.Invoke(
			func(lc fx.Lifecycle) {
				lc.Append(fx.Hook{
					OnStop: func(context.Context) error {
						cancelApp(nil)
						return nil
					},
				})
			},
			initializeStartupState,
		),
		managerOptions(cfg.AgentEnabled),
		fx.Invoke(
			startJobScheduler,
			registerJobs,
			func(
				lc fx.Lifecycle,
				router *echo.Echo,
				dockerService *dockerInternal.DockerClientService,
				settingsService *settingsInternal.SettingsService,
				systemService *systemInternal.SystemService,
				kvService *kvInternal.KVService,
				_ *http.Server,
			) {
				if !cfg.AgentEnabled {
					return
				}
				var stop func(context.Context) error
				lc.Append(fx.Hook{
					OnStart: func(context.Context) error {
						tunnelStop, err := agent.NewTunnelClient(agent.TunnelClientConfig{
							Config:  buildAgentRuntimeConfig(cfg, cfg.AgentToken, agentHostInfo(appCtx, dockerService)),
							Handler: router,
							Store:   kvService,
							StreamWindowMiB: func() int {
								return settingsService.GetSettingsConfig().AgentTunnelStreamWindowMb.AsInt()
							},
							ReadinessProbe: systemService.PingDocker,
						}).Start(appCtx)
						if err != nil {
							return fmt.Errorf("failed to start agent tunnel client: %w", err)
						}
						stop = tunnelStop
						slog.InfoContext(appCtx, "Agent tunnel client started", "managerUrl", cfg.ManagerApiUrl)
						return nil
					},
					OnStop: func(ctx context.Context) error {
						if stop == nil {
							return nil
						}
						return stop(ctx)
					},
				})
			},
			func(lc fx.Lifecycle, variables *variableInternal.VariableService, _ *http.Server) {
				// Secret provider values live only in memory; refuse deploys until the first sync loads them.
				// Set before any start hook so scheduled work cannot deploy first; an agent waits for its manager.
				projects.SetRuntimeGlobalEnv(nil, []string{"startup sync in progress"})
				if cfg.AgentEnabled {
					return
				}
				lc.Append(fx.Hook{OnStart: func(context.Context) error {
					go variables.SyncAll(appCtx)
					return nil
				}})
			},
			func(lc fx.Lifecycle, dockerService *dockerInternal.DockerClientService, swarmService *swarmInternal.SwarmService, _ *http.Server) {
				if !dockerService.LocalDockerEnabled() {
					slog.InfoContext(appCtx, "Local Docker is disabled; skipping the Docker connection test and swarm sync")
					return
				}
				lc.Append(fx.Hook{OnStart: func(context.Context) error {
					go func() {
						dockerCtx, cancelDocker := context.WithTimeout(appCtx, startupTaskTimeout)
						defer cancelDocker()
						startup.TestDockerConnection(dockerCtx, func(ctx context.Context) error {
							_, err := dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (struct{}, error) {
								version, err := dockerClient.ServerVersion(ctx, mobyClient.ServerVersionOptions{})
								if err != nil {
									return struct{}{}, err
								}

								effectiveAPIVersion := cmp.Or(strings.TrimSpace(dockerClient.ClientVersion()), strings.TrimSpace(version.APIVersion))
								slog.InfoContext(ctx, "Docker API versions detected", "clientApiVersion", dockerClient.ClientVersion(), "serverApiVersion", version.APIVersion, "effectiveApiVersion", effectiveAPIVersion)
								return struct{}{}, nil
							})
							return err
						})
						startup.WarnDeprecatedImage(dockerCtx, func(ctx context.Context) (string, error) {
							return dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (string, error) {
								self, err := selfcontainer.InspectCurrentArcaneContainer(ctx, dockerClient)
								if err != nil {
									return "", err
								}
								return kit.FromPtr(self.Config).Image, nil
							})
						})
						if err := swarmService.SyncSwarmEnabledState(dockerCtx); err != nil {
							slog.WarnContext(appCtx, "Failed to persist swarm enabled state", "error", err)
						}
					}()
					return nil
				}})
			},
			func(lc fx.Lifecycle, projectService *projectInternal.ProjectService, dockerService *dockerInternal.DockerClientService, _ *http.Server) {
				if !dockerService.LocalDockerEnabled() {
					return
				}
				var stop func(context.Context) error
				lc.Append(fx.Hook{
					OnStart: func(context.Context) error {
						stop = concurrency.Supervise(appCtx, concurrency.SuperviseConfig{
							Run:  projectService.WatchStatuses,
							Name: "project status watcher",
						}).Stop
						return nil
					},
					OnStop: func(stopCtx context.Context) error {
						if stop == nil {
							return nil
						}
						return stop(stopCtx)
					},
				})
			},
			func(
				lc fx.Lifecycle,
				notificationService *notificationInternal.NotificationService,
				dockerService *dockerInternal.DockerClientService,
				podmanService *podmanInternal.Service,
				projectService *projectInternal.ProjectService,
			) {
				projectService.Deployments.Subscribe(func(report types.NotificationDispatchDeployment) {
					go notificationService.SendDeploymentNotification(appCtx, report)
				})
				if !dockerService.LocalDockerEnabled() {
					return
				}
				var stop func(context.Context) error
				lc.Append(fx.Hook{
					OnStart: func(context.Context) error {
						stop = concurrency.Supervise(appCtx, concurrency.SuperviseConfig{
							Run: func(ctx context.Context) error {
								return notificationService.WatchContainerEvents(ctx, dockerService.EventBus(), podmanService)
							},
							Name: "container event notifier",
						}).Stop
						return nil
					},
					OnStop: func(stopCtx context.Context) error {
						if stop == nil {
							return nil
						}
						return stop(stopCtx)
					},
				})
			},
			func(lc fx.Lifecycle, swarmService *swarmInternal.SwarmService, syncService *gitopsInternal.GitOpsSyncService) {
				meter := otel.Meter(logging.InstrumentationName)
				if err := syncService.ObserveMetrics(meter); err != nil {
					otel.Handle(err)
				}
				if err := swarmService.ObserveMetrics(meter); err != nil {
					otel.Handle(err)
				}
				if providers.meterProvider != nil {
					lc.Append(fx.Hook{OnStop: providers.meterProvider.Shutdown})
				}
			},
		),
		fx.WithLogger(func() fxevent.Logger {
			logger := &fxevent.SlogLogger{Logger: slog.Default()}
			logger.UseLogLevel(slog.LevelDebug)
			return logger
		}),
		fx.StartTimeout(5*time.Minute),
		fx.StopTimeout(francis.ShutdownGracePeriod+3*time.Second),
	)
}

func describeAgentHost(ctx context.Context, dockerClient *mobyClient.Client) (types.AgentEnrollRequest, error) {
	result, err := dockerClient.Info(ctx, mobyClient.InfoOptions{})
	if err != nil {
		return types.AgentEnrollRequest{}, fmt.Errorf("failed to read Docker info: %w", err)
	}
	info := result.Info.Swarm
	if info.LocalNodeState != mobySwarm.LocalNodeStateActive || info.NodeID == "" {
		return types.AgentEnrollRequest{Hostname: result.Info.Name}, nil
	}

	// Workers see manager node IDs, not the cluster ID. Standalone agents need not wait for a manager.
	var managerIDs []string
	if !info.ControlAvailable && selfcontainer.RunningInContainer() {
		self, inspectErr := selfcontainer.InspectCurrentArcaneContainer(ctx, dockerClient)
		if inspectErr != nil {
			return types.AgentEnrollRequest{}, fmt.Errorf("inspect agent container on Swarm worker: %w", inspectErr)
		}
		if kit.FromPtr(self.Config).Labels["com.docker.swarm.service.id"] != "" {
			for _, manager := range info.RemoteManagers {
				if manager.NodeID != "" {
					managerIDs = append(managerIDs, manager.NodeID)
				}
			}
			if len(managerIDs) == 0 {
				return types.AgentEnrollRequest{}, startup.ErrAwaitingSwarmManagers
			}
		}
	}
	return types.AgentEnrollRequest{
		Hostname:        result.Info.Name,
		SwarmNodeID:     info.NodeID,
		SwarmClusterID:  kit.FromPtr(info.Cluster).ID,
		SwarmManagerIDs: managerIDs,
	}, nil
}

func initializeStartupState(p initializeStartupStateParams) error {
	p.Activity.Changes.Subscribe(func(item types.Activity) {
		p.Event.PublishChange(item.EnvironmentID, "activity")
	})

	if p.Docker.LocalDockerEnabled() {
		helperCtx, cancelHelpers := context.WithTimeout(p.AppCtx, startupTaskTimeout)
		startup.CleanupOrphanedVolumeHelpers(helperCtx, p.Volume.CleanupOrphanedVolumeHelpers)
		cancelHelpers()
	}

	for _, task := range []struct {
		run  func(context.Context) error
		name string
	}{
		{name: "normalize projects directory", run: p.Settings.NormalizeProjectsDirectory},
		{name: "normalize builds directory", run: p.Settings.NormalizeBuildsDirectory},
		{name: "encrypt stored sensitive settings", run: p.Settings.EncryptStoredSensitiveSettings},
		{name: "ensure local environment", run: func(ctx context.Context) error {
			return p.Environment.EnsureLocalEnvironment(ctx, cmp.Or(p.Config.AppUrl, "http://localhost:"+p.Config.Port))
		}},
		{name: "clean up orphaned GitOps syncs", run: p.GitOpsSync.CleanupOrphanedSyncsOnStartup},
		{name: "clean up leaked GitOps scratch directories", run: p.GitOpsSync.CleanupLeakedScratchDirsOnStartup},
		{name: "clean up leaked git clone directories", run: p.GitOpsSync.CleanupLeakedCloneDirsOnStartup},
		{name: "reconcile directory GitOps projects", run: p.GitOpsSync.ReconcileDirectorySyncProjectsOnStartup},
		{name: "recover interrupted project renames", run: p.Project.RecoverProjectRenameJournals},
		{name: "recover interrupted container redeploys", run: p.Container.RecoverInterruptedRedeploys},
		{name: "recover stuck project statuses", run: p.Project.RecoverStuckProjectStatuses},
		{name: "remove interrupted project restore directories", run: p.Project.RemoveRestoreScratchDirectories},
		{name: "fail interrupted image patches", run: p.Image.RecoverInterruptedPatches},
		{name: "fail interrupted image builds", run: p.Build.FailInterruptedBuilds},
	} {
		taskCtx, cancelTask := context.WithTimeout(p.AppCtx, startupTaskTimeout)
		if err := task.run(taskCtx); err != nil {
			slog.WarnContext(p.AppCtx, "Startup task failed", "task", task.name, "error", err)
		}
		cancelTask()
	}

	startup.CleanupUnknownSettings(p.AppCtx, p.Settings)

	if p.Config.AgentEnabled {
		if config.DirectAgentRequested(os.Getenv) {
			slog.WarnContext(p.AppCtx, "ARCANE_AGENT_MODE is ignored", "guidance", config.ErrDirectAgentRemoved.Error())
		}
		describeHost := func(ctx context.Context) (types.AgentEnrollRequest, error) {
			return p.Docker.Call(ctx, dockerInternal.TimeoutDockerAPI, describeAgentHost)
		}
		agentToken, err := startup.EnrollAgent(p.AppCtx, startup.EnrollAgentOptions{
			Config:       buildAgentRuntimeConfig(p.Config, p.Config.AgentToken, agent.AgentHostInfo{}),
			Store:        p.KV,
			DescribeHost: describeHost,
		})
		if err != nil {
			return err
		}
		p.Config.AgentToken = agentToken
		if pairErr := startup.PairAgent(p.AppCtx, buildAgentRuntimeConfig(p.Config, p.Config.AgentToken, agent.AgentHostInfo{})); pairErr != nil {
			slog.WarnContext(p.AppCtx, "Failed to auto-pair agent with manager", "error", pairErr)
		}
	}
	return nil
}
