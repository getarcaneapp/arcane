package recovery

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	"github.com/libtnb/sqlite"
	"github.com/spf13/cobra"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"
	"kit.getarcane.app/docker/compat"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/cli/upgrade"
	backupInternal "getarcane.dev/arcane/v3/internal/backup"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/config/schema"
	"getarcane.dev/arcane/v3/internal/database"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/francis"
	"getarcane.dev/arcane/v3/pkg/imageref"
	"getarcane.dev/arcane/v3/pkg/rustic"
	"getarcane.dev/types/v3"
)

type arcaneContainer struct {
	stop  func(ctx context.Context) error
	start func(ctx context.Context) error
}

var (
	requestPath string

	RestoreCmd = &cobra.Command{
		Use:    "recovery-restore",
		Short:  "Apply a prepared Arcane recovery snapshot",
		Hidden: true,
		RunE:   runRestore,
	}
)

func init() {
	RestoreCmd.Flags().StringVar(&requestPath, "request", "/app/data/.arcane-recovery-request.json", "Prepared recovery request")
}

func runRestore(cmd *cobra.Command, _ []string) error {
	ctx := cmd.Context()
	requestFile, err := filepath.Abs(requestPath)
	if err != nil {
		return fmt.Errorf("read recovery request: %w", err)
	}
	data, err := acfs.Host{}.ReadFile(ctx, requestFile)
	if err != nil {
		return fmt.Errorf("read recovery request: %w", err)
	}
	var request types.RecoveryRestoreRequest
	if unmarshalErr := json.Unmarshal(data, &request); unmarshalErr != nil {
		return fmt.Errorf("decode recovery request: %w", unmarshalErr)
	}
	_ = acfs.Host{}.Remove(ctx, requestFile)
	if len(request.Stages) == 0 {
		return errors.New("recovery request has no restore stages")
	}
	if request.SafetyBackup == nil || strings.TrimSpace(request.SafetyBackup.ID) == "" || len(request.RollbackStages) == 0 {
		return errors.New("no pre-restore system backup is available for rollback")
	}
	dockerClient, err := mobyClient.New(mobyClient.FromEnv)
	if err != nil {
		return fmt.Errorf("connect to Docker: %w", err)
	}
	defer func() { _ = dockerClient.Close() }()
	inspect, err := compat.ContainerInspectWithCompatibility(ctx, dockerClient, request.ContainerID, mobyClient.ContainerInspectOptions{})
	if err != nil {
		return fmt.Errorf("inspect Arcane container: %w", err)
	}
	if _, imageInspectErr := dockerClient.ImageInspect(ctx, rustic.DefaultImage); imageInspectErr != nil {
		if pullErr := errors.Join(imageref.Pull(ctx, dockerClient, rustic.DefaultImage, mobyClient.ImagePullOptions{}, nil)); pullErr != nil {
			return fmt.Errorf("pull Arcane tools image for Rustic: %w", pullErr)
		}
	}
	arcane := arcaneContainer{
		stop: func(ctx context.Context) error {
			_, stopErr := dockerClient.ContainerStop(ctx, request.ContainerID, mobyClient.ContainerStopOptions{Timeout: new(30)})
			return stopErr
		},
		start: func(ctx context.Context) error {
			_, startErr := dockerClient.ContainerStart(ctx, request.ContainerID, mobyClient.ContainerStartOptions{})
			return startErr
		},
	}
	restoreStage := func(ctx context.Context, stage types.RecoveryRestoreStage) error {
		trust, trustErr := rustic.TrustMounts(ctx, dockerClient, "/app/data", inspect.Container.Mounts)
		if trustErr != nil {
			return trustErr
		}
		command := backupInternal.RestoreCommand(stage.SnapshotID, stage.Target.Path, backupInternal.RestoreOptions{
			SourcePath:    stage.SourcePath,
			Globs:         stage.Globs,
			DeleteExtra:   true,
			TrustExisting: true,
		})
		mounts := slices.Concat(stage.Repository.Mounts, stage.Target.Mounts, trust)
		_, runErr := rustic.Run(ctx, dockerClient, request.RecoveryKey, command, stage.Repository.Environment, mounts, mobyContainer.NetworkMode(request.NetworkMode))
		return runErr
	}
	var manifest types.RecoveryManifest
	if restoreErr := restoreData(ctx, request, restoreStage, arcane, func(ctx context.Context) error {
		loaded, manifestErr := readRestoredManifest(ctx, "/app/data")
		if manifestErr != nil {
			return manifestErr
		}
		if config.DirectAgentRequested(func(name string) string {
			return loaded.Environment[name]
		}) && loaded.Environment["ARCANE_AGENT"] != "true" {
			return fmt.Errorf("refusing to recover Arcane container: %w", config.ErrDirectAgentRemoved)
		}
		if pgErr := restorePostgresFromManifest(ctx, loaded, "/app/data"); pgErr != nil {
			return pgErr
		}
		manifest = loaded
		return nil
	}); restoreErr != nil {
		return restoreErr
	}
	if !request.ProjectsIncluded {
		slog.WarnContext(ctx, "the restored system backup did not include the projects directory; the current projects directory was left untouched")
	}
	// Projects were restored into the current directory, so the recovered
	// configuration must keep pointing there rather than at the backup-time path.
	manifest.Environment[settingsInternal.EnvName("projectsDirectory", "")] = cmp.Or(request.ProjectsSetting, manifest.Environment[settingsInternal.EnvName("projectsDirectory", "")])
	for key, value := range map[string]string{
		"projectsDirectories":   request.ProjectsDirectoriesSetting,
		"templatesDirectory":    request.TemplatesSetting,
		"followProjectSymlinks": request.FollowSymlinksSetting,
		"projectScanMaxDepth":   request.ProjectScanMaxDepthSetting,
		"projectScanSkipDirs":   request.ProjectScanSkipDirsSetting,
	} {
		if name := settingsInternal.EnvName(key, ""); manifest.Environment[name] != "" {
			manifest.Environment[name] = cmp.Or(value, manifest.Environment[name])
		}
	}
	if finalizeRestoredBackupErr := finalizeRestoredBackup(ctx, manifest.Environment, manifest.BackupID, manifest.ActivityID, request); finalizeRestoredBackupErr != nil {
		return fmt.Errorf("finalize restored system backup: %w", finalizeRestoredBackupErr)
	}
	if upgradeContainerErr := upgrade.UpgradeContainer(ctx, dockerClient, inspect.Container, request.ContainerImage, "", manifest.Environment); upgradeContainerErr != nil {
		return fmt.Errorf("recreate Arcane container with recovered configuration: %w", upgradeContainerErr)
	}
	return nil
}

func readRestoredManifest(ctx context.Context, directory string) (types.RecoveryManifest, error) {
	root := acfs.Root{Path: directory}
	manifestData, err := root.ReadFile(ctx, "/.arcane-recovery.json")
	if err != nil {
		return types.RecoveryManifest{}, fmt.Errorf("read restored recovery manifest: %w", err)
	}
	var manifest types.RecoveryManifest
	if err = json.Unmarshal(manifestData, &manifest); err != nil {
		return types.RecoveryManifest{}, fmt.Errorf("decode restored recovery manifest: %w", err)
	}
	_ = root.Remove(ctx, "/.arcane-recovery.json")
	if manifest.FormatVersion < 1 || manifest.FormatVersion > types.RecoveryManifestFormatVersion || len(manifest.Environment) == 0 {
		return types.RecoveryManifest{}, errors.New("unsupported or incomplete Arcane recovery manifest")
	}
	manifest.Environment = schema.ManifestEnvironment(manifest)
	return manifest, nil
}

func restorePostgresFromManifest(ctx context.Context, manifest types.RecoveryManifest, directory string) error {
	databaseURL := manifest.Environment["ARCANE_DATABASE_URL"]
	if !strings.HasPrefix(databaseURL, "postgres") {
		return nil
	}
	dumpName, err := kit.NormalizeRelativePath(manifest.DatabasePath)
	if err != nil {
		return fmt.Errorf("invalid PostgreSQL dump path in recovery manifest: %w", err)
	}
	dumpPath := filepath.Join(directory, filepath.FromSlash(dumpName))
	if restoreErr := database.RestorePostgres(ctx, databaseURL, dumpPath); restoreErr != nil {
		return restoreErr
	}
	_ = acfs.Host{}.Remove(ctx, dumpPath)
	return nil
}

func openRestoredDB(databaseURL string) (*gorm.DB, error) {
	switch {
	case strings.HasPrefix(databaseURL, "file:"):
		dsn, err := database.ParseSQLiteConnectionString(databaseURL)
		if err != nil {
			return nil, err
		}
		return gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	case strings.HasPrefix(databaseURL, "postgres"):
		return gorm.Open(postgres.Open(databaseURL), &gorm.Config{})
	default:
		return nil, errors.New("unsupported restored Arcane database provider")
	}
}

func finalizeRestoredBackup(ctx context.Context, environment map[string]string, manifestBackupID, manifestActivityID string, request types.RecoveryRestoreRequest) error {
	databaseURL := environment["ARCANE_DATABASE_URL"]
	db, err := openRestoredDB(databaseURL)
	if err != nil {
		return err
	}
	defer func() {
		if sqlDB, dbErr := db.DB(); dbErr == nil {
			_ = sqlDB.Close()
		}
	}()
	db = db.WithContext(ctx)
	restored := &database.DB{DB: db, Queries: database.New(db.Statement.ConnPool)}
	encryptionKey, err := settingsInternal.ResolveEncryptionKey(ctx, restored, &config.Config{
		EncryptionKey: environment["ARCANE_ENCRYPTION_KEY"],
		Environment:   config.AppEnvironment(environment["ARCANE_ENVIRONMENT"]),
		AgentEnabled:  environment["ARCANE_AGENT"] == "true",
	})
	if err != nil {
		return err
	}
	crypto.InitEncryption(crypto.Config{
		EncryptionKey: encryptionKey,
		Environment:   environment["ARCANE_ENVIRONMENT"],
	})
	if finalizeRestoredRunErr := finalizeRestoredRun(ctx, restored, manifestBackupID, request); finalizeRestoredRunErr != nil {
		return finalizeRestoredRunErr
	}
	if strings.TrimSpace(request.RecoveryKey) != "" {
		if setRecoveryKeyErr := backupInternal.NewRecoveryKeyStore(restored).Set(ctx, backupInternal.RecoveryKeyConfigID, request.RecoveryKey); setRecoveryKeyErr != nil {
			return setRecoveryKeyErr
		}
	}
	if preserveSafetyBackupErr := preserveSafetyBackup(ctx, restored, request.SafetyBackup); preserveSafetyBackupErr != nil {
		return preserveSafetyBackupErr
	}
	for key, value := range map[string]string{
		"projectsDirectory":                       request.ProjectsSetting,
		"projectsDirectories":                     request.ProjectsDirectoriesSetting,
		"templatesDirectory":                      request.TemplatesSetting,
		"followProjectSymlinks":                   request.FollowSymlinksSetting,
		"projectScanMaxDepth":                     request.ProjectScanMaxDepthSetting,
		"projectScanSkipDirs":                     request.ProjectScanSkipDirsSetting,
		backupInternal.ProjectDiscoveryPendingKey: "true",
	} {
		if strings.TrimSpace(value) == "" {
			continue
		}
		if operationErr := restored.SetSetting(ctx, database.SetSettingParams{Key: key, Value: value}); operationErr != nil {
			return operationErr
		}
	}
	if finalizeRestoredActivityErr := finalizeRestoredActivity(db, manifestActivityID); finalizeRestoredActivityErr != nil {
		return finalizeRestoredActivityErr
	}
	if failRestoredProjectRestoresErr := failRestoredProjectRestores(db); failRestoredProjectRestoresErr != nil {
		return failRestoredProjectRestoresErr
	}
	return francis.ClearRestoredHosts(ctx, databaseURL)
}

func finalizeRestoredRun(ctx context.Context, db *database.DB, manifestBackupID string, request types.RecoveryRestoreRequest) error {
	running, err := db.ListRunningSystemBackupRuns(ctx)
	if err != nil || len(running) == 0 {
		return err
	}
	run := slices.MaxFunc(running, func(a, b database.ListRunningSystemBackupRunsRow) int { return a.CreatedAt.Compare(b.CreatedAt) })
	for _, backupID := range []string{manifestBackupID, request.BackupID} {
		if index := slices.IndexFunc(running, func(run database.ListRunningSystemBackupRunsRow) bool { return run.ID == backupID }); index >= 0 {
			run = running[index]
			break
		}
	}
	return db.CompleteRestoredSystemBackupRun(ctx, database.CompleteRestoredSystemBackupRunParams{ //exhaustruct:enforce
		Size:             cmp.Or(run.Size, request.Size),
		LocalSnapshotID:  new(cmp.Or(kit.FromPtr(run.LocalSnapshotID), request.LocalSnapshotID)),
		RemoteSnapshotID: new(cmp.Or(kit.FromPtr(run.RemoteSnapshotID), request.RemoteSnapshotID)),
		S3DestinationID:  new(cmp.Or(kit.FromPtr(run.S3DestinationID), request.S3DestinationID)),
		UpdatedAt:        new(time.Now().UTC()),
		ID:               run.ID,
	})
}

func preserveSafetyBackup(ctx context.Context, db *database.DB, safetyBackup *types.RecoverySafetyBackup) error {
	if safetyBackup == nil || strings.TrimSpace(safetyBackup.ID) == "" || strings.TrimSpace(safetyBackup.LocalSnapshotID) == "" {
		return nil
	}
	return db.SaveRestoredSafetyBackup(ctx, database.SaveRestoredSafetyBackupParams{ //exhaustruct:enforce
		ID:              safetyBackup.ID,
		Size:            safetyBackup.Size,
		CreatedAt:       safetyBackup.CreatedAt.UTC(),
		UpdatedAt:       new(time.Now().UTC()),
		LocalSnapshotID: &safetyBackup.LocalSnapshotID,
	})
}

func finalizeRestoredActivity(db *gorm.DB, activityID string) error {
	var entry database.Activity
	query := db.Where("status = ?", types.ActivityStatusRunning)
	if strings.TrimSpace(activityID) != "" {
		query = query.Where("id = ?", activityID)
	} else {
		query = query.Where("resource_type = ?", "system_backup").Order("started_at DESC")
	}
	err := query.First(&entry).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	return db.Model(&database.Activity{}).Where("id = ?", entry.ID).Updates(map[string]any{
		"status": types.ActivityStatusSuccess, "progress": 100, "step": "System backup completed",
		"latest_message": "Arcane system backup created successfully", "error": nil,
		"ended_at": now, "duration_ms": now.Sub(entry.StartedAt).Milliseconds(),
	}).Error
}

func failRestoredProjectRestores(db *gorm.DB) error {
	var entries []database.Activity
	if err := db.Where("status = ?", types.ActivityStatusRunning).Find(&entries).Error; err != nil {
		return err
	}
	const message = "Interrupted by a system restore; the project was left as it is"
	for _, entry := range entries {
		if action, _ := entry.Metadata["action"].(string); action != backupInternal.ProjectRestoreAction {
			continue
		}
		now := time.Now().UTC()
		if err := db.Model(&database.Activity{}).Where("id = ?", entry.ID).Updates(map[string]any{
			"status": types.ActivityStatusFailed, "latest_message": message, "error": message,
			"ended_at": now, "duration_ms": now.Sub(entry.StartedAt).Milliseconds(),
		}).Error; err != nil {
			return err
		}
	}
	return nil
}

func restoreData(
	ctx context.Context,
	request types.RecoveryRestoreRequest,
	restoreStage func(context.Context, types.RecoveryRestoreStage) error,
	arcane arcaneContainer,
	afterWrite func(context.Context) error,
) error {
	steps := backupInternal.RestoreSteps{
		Subject:    "Arcane",
		SafetyStep: "Using the system backup taken before the restore as the safety backup",
		Report: func(ctx context.Context, message string) {
			slog.InfoContext(ctx, "System restore step", "step", message)
		},
		Stop: func(ctx context.Context, state backupInternal.RestoreState) error {
			if err := arcane.stop(ctx); err != nil && (state.SafetyID == "" || !errdefs.IsNotFound(err)) {
				return err
			}
			return nil
		},
		Deploy: arcane.start,
		Safety: func(context.Context) (string, error) {
			return request.SafetyBackup.ID, nil
		},
		Write: func(ctx context.Context, safetyID string) error {
			if safetyID == "" {
				touched, err := runStages(ctx, request.Stages, restoreStage)
				if err != nil && !touched {
					return fmt.Errorf("%w (%w)", err, backupInternal.ErrRestoreUnchanged)
				}
				return err
			}
			if _, err := runStages(ctx, request.RollbackStages, restoreStage); err != nil {
				return fmt.Errorf("restore the pre-restore system backup: %w", err)
			}
			rollback, err := readRestoredManifest(ctx, "/app/data")
			if err == nil {
				err = restorePostgresFromManifest(ctx, rollback, "/app/data")
			}
			if err == nil {
				err = francis.ClearRestoredHosts(ctx, rollback.Environment["ARCANE_DATABASE_URL"])
			}
			if err != nil {
				return fmt.Errorf("restore safety backup database state: %w", err)
			}
			return nil
		},
		Verify: afterWrite,
	}
	state := backupInternal.RestoreState{
		Redeploy: new(false),
		MayStop:  true,
		Running:  true,
	}
	if err := steps.Apply(ctx, state); err != nil {
		return fmt.Errorf("system restore failed: %w", err)
	}
	return nil
}

func runStages(ctx context.Context, stages []types.RecoveryRestoreStage, restoreStage func(context.Context, types.RecoveryRestoreStage) error) (bool, error) {
	touched := false
	for _, stage := range stages {
		if len(stage.Target.Mounts) == 0 || strings.TrimSpace(stage.Target.Path) == "" {
			return touched, fmt.Errorf("restore stage for %s has no destination", stage.SourcePath)
		}
		if stage.Swap == nil {
			touched = true
			if err := restoreStage(ctx, stage); err != nil {
				slog.ErrorContext(ctx, "Rustic system restore stage failed", "source", stage.SourcePath, "error", err)
				return touched, fmt.Errorf("restore %s: %w", stage.SourcePath, err)
			}
			continue
		}
		directory := stage.Swap.Directory
		if err := backupInternal.RemoveSwapLeftovers(ctx, directory, backupInternal.SwapStagingPrefix); err != nil {
			return touched, fmt.Errorf("remove an earlier restore's staging folders: %w", err)
		}
		if err := restoreStage(ctx, stage); err != nil {
			slog.ErrorContext(ctx, "Rustic system restore stage failed", "source", stage.SourcePath, "error", err)
			return touched, errors.Join(fmt.Errorf("restore %s: %w", stage.SourcePath, err), backupInternal.RemoveSwapLeftovers(context.WithoutCancel(ctx), directory, backupInternal.SwapStagingPrefix))
		}
		plan, err := backupInternal.PlanSwap(ctx, *stage.Swap)
		if err != nil {
			return touched, errors.Join(fmt.Errorf("check the restored data: %w", err), backupInternal.RemoveSwapLeftovers(context.WithoutCancel(ctx), directory, backupInternal.SwapStagingPrefix))
		}
		err = plan.Apply(ctx)
		if errors.Is(err, backupInternal.ErrSwapNotApplied) {
			return touched, errors.Join(
				fmt.Errorf("swap the restored data into %s: %w", directory, err),
				backupInternal.RemoveSwapLeftovers(context.WithoutCancel(ctx), directory, backupInternal.SwapStagingPrefix),
			)
		}
		touched = true
		if err != nil {
			return touched, fmt.Errorf("swap the restored data into %s: %w", directory, err)
		}
	}
	return touched, nil
}
