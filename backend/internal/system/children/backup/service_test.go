package backup

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyClient "github.com/moby/moby/client"

	"kit.getarcane.app/sys/crypto"

	backupInternal "getarcane.dev/arcane/v3/internal/backup"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	"getarcane.dev/arcane/v3/internal/scheduler/flow/flowtest"
	"getarcane.dev/arcane/v3/internal/scheduler/jobcontext"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/types/v3"
)

type recordingTransport struct {
	environmentInternal.RemoteTransport

	failing string
	calls   map[string]types.CreateSystemBackupRequest
	paths   []string
}

func TestBackupWorkflowDefinitions(t *testing.T) {
	harness := flowtest.New(t, nil)
	require.NoError(t, NewService(Dependencies{}).RegisterWorkflows(harness.Engine, nil))
	flowtest.AssertDefinitions(t, harness)
}

func TestRecoveryEnvironmentIncludesRuntimeSecrets(t *testing.T) {
	cfg := &config.Config{
		EncryptionKey:     "encryption-secret",
		AdminStaticAPIKey: "admin-key",
		FilePerm:          0o640,
	}
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&settingsInternal.SettingVariable{}))
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     &database.DB{DB: db},
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(t.Context()))) })
	recovered := NewService(Dependencies{
		Config:   cfg,
		Settings: settingsService,
	}).recoveryEnvironment(t.Context())
	require.Equal(t, "encryption-secret", recovered["ARCANE_ENCRYPTION_KEY"])
	require.Equal(t, "admin-key", recovered["ARCANE_ADMIN_STATIC_API_KEY"])
	require.Equal(t, "0640", recovered["ARCANE_FILE_PERM"])
}

func TestRecoveryEnvironmentIncludesEnvSourcedSettings(t *testing.T) {
	settingsEnv := settingsInternal.Env{
		"oidcClientSecret":  "oidc-secret",
		"dockerHost":        "tcp://docker:2375",
		"projectsDirectory": "/srv/projects",
	}
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&settingsInternal.SettingVariable{}))
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     &database.DB{DB: db},
		Config: &config.Config{},
		Env:    settingsEnv,
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(t.Context()))) })
	recovered := NewService(Dependencies{
		Config:      &config.Config{},
		Settings:    settingsService,
		SettingsEnv: settingsEnv,
	}).recoveryEnvironment(t.Context())
	require.Equal(t, "oidc-secret", recovered["ARCANE_OIDC_CLIENT_SECRET"])
	require.Equal(t, "tcp://docker:2375", recovered["DOCKER_HOST"])
	require.Equal(t, "/srv/projects", recovered["ARCANE_PROJECTS_DIRECTORY"])
	require.NotContains(t, recovered, "PROJECTS_DIRECTORY")
}

func newSettingsDockerService(t *testing.T, dockerClient *mobyClient.Client) *dockerInternal.DockerClientService {
	t.Helper()

	gormDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := gormDB.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, gormDB.AutoMigrate(&settingsInternal.SettingVariable{}))
	db := &database.DB{DB: gormDB}
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(t.Context()))) })
	return dockerInternal.NewDockerClientService(t.Context(), db, settingsService, dockerInternal.ClientServiceOptions{}).WithClient(dockerClient)
}

func (t *recordingTransport) ProxyJSONRequestForEnvironment(_ context.Context, env environmentInternal.Environment, method, path string, body []byte, _ any) error {
	var request types.CreateSystemBackupRequest
	if err := json.Unmarshal(body, &request); err != nil {
		return err
	}
	t.calls[env.ID] = request
	t.paths = append(t.paths, method+" "+path)
	if env.ID == t.failing {
		return errors.New("agent is not connected")
	}
	return nil
}

func TestBackUpRemoteEnvironments(t *testing.T) {
	const managerKey = "QWERTY-ABCDEF-234567-GHIJKL-MNOPQR-STUVWX-YZ2345-ZXCVBN"
	gormDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := gormDB.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, gormDB.AutoMigrate(&backupInternal.SystemBackupRecoveryConfig{}, &environmentInternal.Environment{}))
	crypto.InitEncryption(crypto.Config{EncryptionKey: "system-backup-fanout-test-key-32byte", Environment: "test"})
	db := &database.DB{DB: gormDB}
	recoveryKeys := backupInternal.NewRecoveryKeyStore(db)
	require.NoError(t, recoveryKeys.Set(t.Context(), backupInternal.RecoveryKeyConfigID, managerKey))
	for _, id := range []string{"env-new", "env-offline", "env-done"} {
		require.NoError(t, gormDB.Create(&environmentInternal.Environment{
			BaseModel: database.BaseModel{ID: id},
			Name:      id,
			ApiUrl:    "http://" + id,
			Enabled:   true,
		}).Error)
	}
	require.NoError(t, gormDB.Create(&environmentInternal.Environment{
		BaseModel: database.BaseModel{ID: "env-disabled"},
		Name:      "env-disabled",
		ApiUrl:    "http://env-disabled",
	}).Error)
	run := &types.SystemBackupRun{
		ID:              "system-run",
		Destination:     types.SystemBackupDestinationLocalS3,
		S3DestinationID: "offsite",
	}
	previous := types.SchedulerRun{Outcome: types.SchedulerOutcome{Targets: []types.TargetOutcome{
		{ResourceType: "environment", ID: "environment:env-done", Status: types.RunStatusSucceeded},
		{ResourceType: "environment", ID: "environment:env-offline", Status: types.RunStatusFailed},
	}}}

	transport := &recordingTransport{failing: "env-offline", calls: map[string]types.CreateSystemBackupRequest{}}
	service := NewService(Dependencies{
		Config:       &config.Config{},
		RecoveryKeys: recoveryKeys,
	})
	service.environments = environmentInternal.NewEnvironmentService(environmentInternal.EnvironmentServiceParams{
		DB:              db,
		RemoteTransport: transport,
	})
	recorded := map[string]types.TargetOutcome{}
	ctx := jobcontext.WithExecution(t.Context(), previous, func(target types.TargetOutcome) error {
		recorded[target.ID] = target
		return nil
	})
	summary := service.backUpRemoteEnvironments(ctx, run, "", types.SystemVolumeSelectionAll, nil)
	mixed, err := summary.outcome(types.SchedulerOutcome{})
	require.NoError(t, err)
	require.Equal(t, types.RunStatusPartial, mixed.Status)

	require.Equal(t, []string{"POST /api/backups", "POST /api/backups"}, transport.paths)
	require.Equal(t, map[string]types.CreateSystemBackupRequest{
		"env-new": {
			ID:              "system-run",
			Destination:     types.SystemBackupDestinationLocalS3,
			S3DestinationID: "offsite",
			RecoveryKey:     backupInternal.EnvironmentRecoveryKey(managerKey, "env-new"),
		},
		"env-offline": {
			ID:              "system-run",
			Destination:     types.SystemBackupDestinationLocalS3,
			S3DestinationID: "offsite",
			RecoveryKey:     backupInternal.EnvironmentRecoveryKey(managerKey, "env-offline"),
		},
	}, transport.calls)
	require.Equal(t, map[string]types.TargetOutcome{
		"environment:env-new":     {ResourceType: "environment", ID: "environment:env-new", Status: types.RunStatusSucceeded},
		"environment:env-offline": {ResourceType: "environment", ID: "environment:env-offline", Status: types.RunStatusFailed, Message: "agent is not connected"},
	}, recorded)

	offline := service.backUpRemoteEnvironments(t.Context(), run, "", types.SystemVolumeSelectionAllowlist, []string{"env-offline"})
	remoteOnly, err := offline.outcome(types.SchedulerOutcome{})
	require.Error(t, err)
	require.Equal(t, types.RunStatusFailed, remoteOnly.Status)
	manager := types.TargetOutcome{ResourceType: "system_backup", ID: run.ID, Status: types.RunStatusSucceeded}
	combined, err := offline.outcome(types.SchedulerOutcome{Status: types.RunStatusSucceeded, Targets: []types.TargetOutcome{manager}})
	require.NoError(t, err)
	require.Equal(t, types.RunStatusPartial, combined.Status)
	require.Equal(t, []types.TargetOutcome{manager, recorded["environment:env-offline"]}, combined.Targets)

	scopedTransport := &recordingTransport{calls: map[string]types.CreateSystemBackupRequest{}}
	service.environments = environmentInternal.NewEnvironmentService(environmentInternal.EnvironmentServiceParams{
		DB:              db,
		RemoteTransport: scopedTransport,
	})
	service.backUpRemoteEnvironments(t.Context(), run, "", types.SystemVolumeSelectionAllowlist, []string{"env-new"})
	require.Equal(t, []string{"env-new"}, func() []string {
		ids := make([]string, 0, len(scopedTransport.calls))
		for id := range scopedTransport.calls {
			ids = append(ids, id)
		}
		return ids
	}())

	blocklistTransport := &recordingTransport{calls: map[string]types.CreateSystemBackupRequest{}}
	service.environments = environmentInternal.NewEnvironmentService(environmentInternal.EnvironmentServiceParams{
		DB:              db,
		RemoteTransport: blocklistTransport,
	})
	service.backUpRemoteEnvironments(t.Context(), run, "", types.SystemVolumeSelectionBlocklist, []string{"env-offline", "env-done"})
	require.Contains(t, blocklistTransport.calls, "env-new")
	require.NotContains(t, blocklistTransport.calls, "env-offline")
	require.NotContains(t, blocklistTransport.calls, "env-done")

	agentTransport := &recordingTransport{calls: map[string]types.CreateSystemBackupRequest{}}
	agentService := NewService(Dependencies{
		Config:       &config.Config{AgentEnabled: true},
		RecoveryKeys: recoveryKeys,
	})
	agentService.environments = environmentInternal.NewEnvironmentService(environmentInternal.EnvironmentServiceParams{
		DB:              db,
		RemoteTransport: agentTransport,
	})
	agentService.backUpRemoteEnvironments(t.Context(), run, "", types.SystemVolumeSelectionAll, nil)
	require.Empty(t, agentTransport.calls)
}

func TestRecoveryHelperHostConfigSELinux(t *testing.T) {
	newService := func(t *testing.T, status int, body string, infoHits *int) *Service {
		t.Helper()

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if strings.HasSuffix(r.URL.Path, "/info") {
				*infoHits++
				if status != http.StatusOK {
					w.WriteHeader(status)
					return
				}
				if _, writeErr := w.Write([]byte(body)); writeErr != nil {
					t.Errorf("write /info response: %v", writeErr)
				}
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(server.Close)

		dockerClient, err := mobyClient.New(
			mobyClient.WithHost("tcp://"+strings.TrimPrefix(server.URL, "http://")),
			mobyClient.WithAPIVersion("1.41"),
		)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, dockerClient.Close()) })

		return NewService(Dependencies{
			Docker: newSettingsDockerService(t, dockerClient),
		})
	}

	t.Run("appends label=disable on selinux daemon without mutating host security opts", func(t *testing.T) {
		infoHits := 0
		service := newService(t, http.StatusOK, `{"SecurityOptions":["name=apparmor","name=selinux"]}`, &infoHits)
		base := []string{"no-new-privileges:true"}
		current := &mobyContainer.InspectResponse{
			HostConfig: &mobyContainer.HostConfig{
				SecurityOpt: base,
			},
		}

		hostConfig := service.recoveryHelperHostConfig(t.Context(), current, "bridge", nil)
		require.Equal(t, 1, infoHits)
		require.Equal(t, []string{"no-new-privileges:true", "label=disable"}, hostConfig.SecurityOpt)
		require.Equal(t, []string{"no-new-privileges:true"}, base)
		require.False(t, hostConfig.Privileged)
		require.True(t, hostConfig.AutoRemove)

		// Existing label options and privileged mode skip querying daemon /info.
		labeled := &mobyContainer.InspectResponse{
			HostConfig: &mobyContainer.HostConfig{
				SecurityOpt: []string{" label=type:container_runtime_t"},
			},
		}
		require.Equal(t, []string{" label=type:container_runtime_t"}, service.recoveryHelperHostConfig(t.Context(), labeled, "bridge", nil).SecurityOpt)

		privileged := &mobyContainer.InspectResponse{
			HostConfig: &mobyContainer.HostConfig{
				Privileged: true,
			},
		}
		privilegedCfg := service.recoveryHelperHostConfig(t.Context(), privileged, "bridge", nil)
		require.True(t, privilegedCfg.Privileged)
		require.Empty(t, privilegedCfg.SecurityOpt)
		require.Equal(t, 1, infoHits)
	})

	t.Run("preserves existing security opts when daemon lacks selinux or info fails", func(t *testing.T) {
		appArmorHits := 0
		appArmorService := newService(t, http.StatusOK, `{"SecurityOptions":["name=apparmor"]}`, &appArmorHits)
		current := &mobyContainer.InspectResponse{
			HostConfig: &mobyContainer.HostConfig{
				SecurityOpt: []string{"seccomp=unconfined"},
			},
		}
		require.Equal(t, []string{"seccomp=unconfined"}, appArmorService.recoveryHelperHostConfig(t.Context(), current, "bridge", nil).SecurityOpt)
		require.Equal(t, 1, appArmorHits)

		errHits := 0
		errService := newService(t, http.StatusInternalServerError, "", &errHits)
		require.Equal(t, []string{"seccomp=unconfined"}, errService.recoveryHelperHostConfig(t.Context(), current, "bridge", nil).SecurityOpt)
		require.Equal(t, 1, errHits)
	})
}
