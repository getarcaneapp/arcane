package projects

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"uuid"

	composetemplate "github.com/compose-spec/compose-go/v2/template"
	composeTypes "github.com/compose-spec/compose-go/v2/types"
	cerrdefs "github.com/containerd/errdefs"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/opencontainers/go-digest"
	"go.yaml.in/yaml/v4"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"
	mobyNetwork "github.com/moby/moby/api/types/network"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/updater/labels"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/arcane/v3/pkg/volumes"
	"getarcane.dev/types/v3"
)

type (
	ResolveProjectVolumesOptions struct {
		Inspect     func(ctx context.Context, name string) (types.Volume, bool, error)
		InUse       map[string]bool
		BackupStore string
		Project     types.Project
	}

	VolumeMigrationPlanConfig struct {
		DockerClient   *mobyClient.Client
		UsageCache     *docker.VolumeUsageCache
		ComposeProject *composeTypes.Project
		PullImage      volumes.PullImage
		OldComposeName string
		NewComposeName string
		ToolsImage     volumes.ToolsImage
	}
)

const restoreOwnerLabel = "com.getarcaneapp.arcane.restore-owner"

func PlanVolumeMigration(ctx context.Context, cfg VolumeMigrationPlanConfig) (types.VolumeMigration, error) {
	if cfg.ComposeProject == nil || len(cfg.ComposeProject.Volumes) == 0 {
		return nil, nil
	}
	if strings.TrimSpace(cfg.OldComposeName) == "" || strings.TrimSpace(cfg.NewComposeName) == "" || cfg.OldComposeName == cfg.NewComposeName {
		return nil, nil
	}

	explicitVolumeNames, err := composeVolumeKeysWithExplicitName(ctx, cfg.ComposeProject.ComposeFiles)
	if err != nil {
		return nil, fmt.Errorf("failed to parse compose volume names: %w", err)
	}

	entries, err := collectProjectRenameVolumeEntries(ctx, cfg.DockerClient, cfg.ComposeProject.Volumes, explicitVolumeNames, cfg.OldComposeName, cfg.NewComposeName)
	if err != nil {
		return nil, err
	}

	if len(entries) == 0 {
		return nil, nil
	}

	return volumes.NewMigration(volumes.MigrationConfig{
		DockerClient: cfg.DockerClient,
		UsageCache:   cfg.UsageCache,
		Entries:      entries,
		OldProject:   cfg.OldComposeName,
		NewProject:   cfg.NewComposeName,
		ToolsImage:   cfg.ToolsImage,
		PullImage:    cfg.PullImage,
	}), nil
}

func collectProjectRenameVolumeEntries(ctx context.Context,
	dockerClient *mobyClient.Client,
	localVolumes map[string]composeTypes.VolumeConfig,
	explicitVolumeNames map[string]struct{},
	oldComposeName,
	newComposeName string) ([]types.VolumeRenameEntry,
	error,
) {
	entries := make([]types.VolumeRenameEntry, 0, len(localVolumes))
	for key, volumeConfig := range localVolumes {
		entry, ok, err := inspectProjectRenameVolumeEntry(ctx, dockerClient, key, volumeConfig, explicitVolumeNames, oldComposeName, newComposeName)
		if err != nil {
			return nil, err
		}
		if ok {
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

func inspectProjectRenameVolumeEntry(ctx context.Context,
	dockerClient *mobyClient.Client,
	key string,
	volumeConfig composeTypes.VolumeConfig,
	explicitVolumeNames map[string]struct{},
	oldComposeName,
	newComposeName string) (types.VolumeRenameEntry,
	bool,
	error,
) {
	if _, explicit := explicitVolumeNames[key]; explicit || bool(volumeConfig.External) {
		return types.VolumeRenameEntry{}, false, nil
	}

	oldName := oldComposeName + "_" + key
	newName := newComposeName + "_" + key
	if oldName == newName || (volumeConfig.Name != oldName && volumeConfig.Name != newName) {
		return types.VolumeRenameEntry{}, false, nil
	}
	composeName := newName
	oldName, newName = volumes.EngineName(oldName), volumes.EngineName(newName)

	if err := volumes.EnsureRenameTargetAbsent(ctx, dockerClient, newName); err != nil {
		return types.VolumeRenameEntry{}, false, err
	}

	oldVolume, err := dockerClient.VolumeInspect(ctx, oldName, mobyClient.VolumeInspectOptions{})
	if err != nil {
		if cerrdefs.IsNotFound(err) {
			return types.VolumeRenameEntry{}, false, nil
		}
		return types.VolumeRenameEntry{}, false, fmt.Errorf("inspect source volume %s: %w", oldName, err)
	}
	if ensureRenameSourceDetachedErr := volumes.EnsureRenameSourceDetached(ctx, dockerClient, oldName); ensureRenameSourceDetachedErr != nil {
		return types.VolumeRenameEntry{}, false, ensureRenameSourceDetachedErr
	}

	newConfig := ComposeVolumeConfig(volumeConfig, key, composeName, newComposeName)
	createOptions, err := ComposeVolumeCreateOptions(newConfig, oldVolume.Volume.Labels)
	if err != nil {
		return types.VolumeRenameEntry{}, false, err
	}
	return types.VolumeRenameEntry{
		Key:           key,
		OldName:       oldName,
		NewName:       newName,
		OldVolume:     oldVolume.Volume,
		CreateOptions: createOptions,
	}, true, nil
}

func ClassifyProjectVolumes(project types.Project) []types.ProjectVolume {
	classified := make([]types.ProjectVolume, 0, len(project.Volumes))
	for _, key := range slices.Sorted(maps.Keys(project.Volumes)) {
		config := project.Volumes[key]
		local := cmp.Or(config.Driver, "local") == "local" && len(config.DriverOpts) == 0
		kind := types.ProjectVolumeNamed
		switch {
		case bool(config.External):
			kind = types.ProjectVolumeExternal
		case !local:
			kind = types.ProjectVolumeDriverOpts
		}
		classified = append(classified, types.ProjectVolume{ //exhaustruct:enforce
			Labels:       config.Labels,
			DockerLabels: nil,
			Key:          key,
			Name:         volumes.EngineName(config.Name),
			Kind:         kind,
			Driver:       config.Driver,
			Archive:      "",
			Included:     local,
			Missing:      false,
			InUse:        false,
			BackupStore:  false,
		})
	}
	return classified
}

func ResolveProjectVolumes(ctx context.Context, opts ResolveProjectVolumesOptions) ([]types.ProjectVolume, map[string]types.Volume, error) {
	classified := ClassifyProjectVolumes(opts.Project)
	resolved := make([]types.ProjectVolume, 0, len(classified))
	inspected := map[string]types.Volume{}
	existsByName := map[string]bool{}
	for _, volume := range classified {
		if opts.BackupStore != "" && volume.Name == volumes.EngineName(opts.BackupStore) {
			resolved = append(resolved, types.ProjectVolume{ //exhaustruct:enforce
				Labels:       volume.Labels,
				DockerLabels: volume.DockerLabels,
				Key:          volume.Key,
				Name:         volume.Name,
				Kind:         volume.Kind,
				Driver:       volume.Driver,
				Archive:      volume.Archive,
				Included:     false,
				Missing:      false,
				InUse:        false,
				BackupStore:  true,
			})
			continue
		}
		if !volume.Included {
			resolved = append(resolved, volume)
			continue
		}
		existing, cached := inspected[volume.Name]
		if !cached {
			var err error
			existing, existsByName[volume.Name], err = opts.Inspect(ctx, volume.Name)
			if err != nil {
				return nil, nil, fmt.Errorf("inspect volume %s: %w", volume.Name, err)
			}
			inspected[volume.Name] = existing
		}
		exists := existsByName[volume.Name]
		included := exists && cmp.Or(existing.Driver, "local") == "local" && len(existing.Options) == 0
		kind := volume.Kind
		if exists && !included && kind == types.ProjectVolumeNamed {
			kind = types.ProjectVolumeDriverOpts
		}
		resolved = append(resolved, types.ProjectVolume{ //exhaustruct:enforce
			Labels:       volume.Labels,
			DockerLabels: nil,
			Key:          volume.Key,
			Name:         volume.Name,
			Kind:         kind,
			Driver:       volume.Driver,
			Archive:      "",
			Included:     included,
			Missing:      !exists,
			InUse:        included && opts.InUse[volume.Name],
			BackupStore:  false,
		})
	}
	return resolved, inspected, nil
}

func ProjectContainerUse(ctx context.Context, dockerClient *mobyClient.Client, composeName string, containers []mobyContainer.Summary) ([]mobyContainer.Summary, map[string]bool, error) {
	daemon, err := url.Parse(dockerClient.DaemonHost())
	if err != nil {
		return nil, nil, fmt.Errorf("parse Docker host: %w", err)
	}
	daemonIPs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", daemon.Hostname())
	if dnsErr, _ := errors.AsType[*net.DNSError](err); err != nil && !kit.FromPtr(dnsErr).IsNotFound {
		return nil, nil, fmt.Errorf("resolve Docker host: %w", err)
	}
	servesDaemon := func(endpoint *mobyNetwork.EndpointSettings) bool {
		return slices.ContainsFunc(daemonIPs, func(ip netip.Addr) bool {
			return slices.Contains([]netip.Addr{endpoint.IPAddress, endpoint.GlobalIPv6Address}, ip.Unmap())
		})
	}
	var active []mobyContainer.Summary
	inUse := map[string]bool{}
	for _, c := range containers {
		if composeName != "" && docker.ComposeProjectLabel(c.Labels) == composeName && !labels.IsArcaneContainer(c.Labels) &&
			!slices.ContainsFunc(slices.Collect(maps.Values(kit.FromPtr(c.NetworkSettings).Networks)), servesDaemon) {
			if c.State == mobyContainer.StateRunning || c.State == mobyContainer.StateRestarting {
				active = append(active, c)
			}
			continue
		}
		for _, m := range c.Mounts {
			switch m.Type {
			case mobyMount.TypeVolume:
				inUse[m.Name] = true
			case mobyMount.TypeBind:
				inUse[m.Source] = true
			}
		}
	}
	return active, inUse, nil
}

func NewComposeVolumeTarget(composeName string, volume types.ProjectVolume, recordedLabels map[string]string) types.ComposeVolumeTarget {
	external := volume.Kind == types.ProjectVolumeExternal
	return types.ComposeVolumeTarget{ //exhaustruct:enforce
		Labels:   kit.Ternary(external, recordedLabels, volume.Labels),
		Project:  composeName,
		Key:      volume.Key,
		Driver:   volume.Driver,
		External: external,
	}
}

// ComposeVolumeTargetCreateOptions creates a restore target as Compose would, or as its own volume when it is external.
func ComposeVolumeTargetCreateOptions(name string, target types.ComposeVolumeTarget) (mobyClient.VolumeCreateOptions, error) {
	if target.External {
		return mobyClient.VolumeCreateOptions{Name: name, Driver: target.Driver, Labels: target.Labels}, nil
	}
	return ComposeVolumeCreateOptions(ComposeVolumeConfig(composeTypes.VolumeConfig{
		Driver: target.Driver,
		Labels: target.Labels,
	}, target.Key, name, target.Project), nil)
}

func CreateNewVolume(ctx context.Context, dockerClient *mobyClient.Client, options mobyClient.VolumeCreateOptions) error {
	if common.HasDotSegment(options.Name) {
		return common.Classify(common.ErrBadRequest, common.ErrDotSegmentReference)
	}
	_, err := dockerClient.VolumeInspect(ctx, options.Name, mobyClient.VolumeInspectOptions{})
	if err == nil {
		return common.Classify(common.ErrConflict, fmt.Errorf("volume %s already exists", options.Name))
	}
	if !cerrdefs.IsNotFound(err) {
		return fmt.Errorf("inspect volume %s: %w", options.Name, err)
	}
	owner := uuid.New().String()
	owned := maps.Clone(options.Labels)
	if owned == nil {
		owned = map[string]string{}
	}
	owned[restoreOwnerLabel] = owner
	created, err := dockerClient.VolumeCreate(ctx, mobyClient.VolumeCreateOptions{ //exhaustruct:enforce
		Name:              options.Name,
		Driver:            options.Driver,
		DriverOpts:        options.DriverOpts,
		Labels:            owned,
		ClusterVolumeSpec: options.ClusterVolumeSpec,
	})
	if err != nil {
		return fmt.Errorf("create volume %s: %w", options.Name, err)
	}
	if created.Volume.Labels[restoreOwnerLabel] != owner {
		return common.Classify(common.ErrConflict, fmt.Errorf("volume %s was created by another restore at the same time", options.Name))
	}
	return nil
}

func ComposeVolumeConfig(volumeConfig composeTypes.VolumeConfig, key, newName, newComposeName string) composeTypes.VolumeConfig {
	newConfig := volumeConfig
	newConfig.Name = newName
	newConfig.CustomLabels = composeTypes.Labels{
		api.VolumeLabel:  key,
		api.ProjectLabel: newComposeName,
		api.VersionLabel: api.ComposeVersion,
	}
	return newConfig
}

func ComposeVolumeCreateOptions(config composeTypes.VolumeConfig, oldLabels map[string]string) (mobyClient.VolumeCreateOptions, error) {
	volumeLabels := map[string]string{}
	maps.Copy(volumeLabels, oldLabels)
	maps.Copy(volumeLabels, config.Labels)
	maps.Copy(volumeLabels, config.CustomLabels)
	raw, err := json.Marshal(composeTypes.VolumeConfig{
		Name:       config.Name,
		Driver:     cmp.Or(config.Driver, "local"),
		DriverOpts: config.DriverOpts,
		External:   config.External,
		Labels:     config.Labels,
	}, json.Deterministic(true), json.OmitZeroStructFields(true), jsontext.EscapeForHTML(true))
	if err != nil {
		return mobyClient.VolumeCreateOptions{}, fmt.Errorf("hash target volume %s: %w", config.Name, err)
	}
	volumeLabels[api.ConfigHashLabel] = digest.SHA256.FromBytes(raw).Encoded()
	return mobyClient.VolumeCreateOptions{Name: config.Name, Driver: config.Driver, DriverOpts: config.DriverOpts, Labels: volumeLabels}, nil
}

func composeVolumeKeysWithExplicitName(ctx context.Context, composeFiles []string) (map[string]struct{}, error) {
	explicit := make(map[string]struct{})
	for _, composeFile := range composeFiles {
		composeFile = strings.TrimSpace(composeFile)
		if composeFile == "" {
			continue
		}
		keys, err := composeVolumeKeysWithExplicitNameInFile(ctx, composeFile)
		if err != nil {
			return nil, err
		}
		for key := range keys {
			explicit[key] = struct{}{}
		}
	}
	return explicit, nil
}

func composeVolumeKeysWithExplicitNameInFile(ctx context.Context, path string) (map[string]struct{}, error) {
	content, err := acfs.Host{}.ReadFile(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("read compose file: %w", err)
	}

	composeData := map[string]any{}
	if unmarshalErr := yaml.Unmarshal(content, &composeData); unmarshalErr != nil {
		return nil, fmt.Errorf("parse compose file: %w", unmarshalErr)
	}

	rawVolumes, ok := composeData["volumes"]
	if !ok || rawVolumes == nil {
		return map[string]struct{}{}, nil
	}

	localVolumes, ok := rawVolumes.(map[string]any)
	if !ok {
		return nil, errors.New("parse compose file: volumes must be a mapping")
	}

	explicit := make(map[string]struct{})
	for key, rawVolume := range localVolumes {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		volumeConfig, localOk := rawVolume.(map[string]any)
		if !localOk {
			continue
		}
		rawName, hasName := volumeConfig["name"]
		if !hasName {
			continue
		}
		name, localOk := rawName.(string)
		if localOk && len(composetemplate.ExtractVariables(map[string]any{"name": name}, nil)) == 0 {
			explicit[key] = struct{}{}
		}
	}

	return explicit, nil
}

func ApplyRenameVolumeMigration(ctx context.Context,
	operations types.ProjectRenameRecoveryOperations,
	volumeMigration types.VolumeMigration,
	renameJournal *types.ProjectRenameJournal,
	applied *bool,
) error {
	if volumeMigration == nil {
		return nil
	}
	// Mark target volumes active before copying so crash recovery cleans up partial copies.
	if err := operations.WriteJournal(ctx, renameJournal, types.ProjectRenameJournalPhaseTargetsCopied); err != nil {
		return err
	}
	if err := volumeMigration.Apply(ctx); err != nil {
		return fmt.Errorf("failed to rename project volumes: %w", err)
	}
	*applied = true
	return nil
}

func FinalizeRenameAfterCommit(ctx context.Context,
	operations types.ProjectRenameRecoveryOperations,
	projectID string,
	volumeMigration types.VolumeMigration,
	renameJournal *types.ProjectRenameJournal,
	journalActive *bool,
) {
	finalizeCtx, cancelFinalize := context.WithTimeout(context.WithoutCancel(ctx), timeouts.DefaultDockerAPI)
	defer cancelFinalize()
	if renameJournal != nil {
		if err := operations.WriteJournal(finalizeCtx, renameJournal, types.ProjectRenameJournalPhaseProjectStateCommitted); err != nil {
			slog.WarnContext(finalizeCtx, "failed to mark project rename journal committed", "projectId", projectID, "error", err)
		}
	}

	if committer, ok := volumeMigration.(types.VolumeRenameCommitter); ok {
		if err := committer.Commit(finalizeCtx); err != nil {
			slog.WarnContext(finalizeCtx, "failed to clean up project source volumes after committed rename", "projectId", projectID, "error", err)
			if _, localOk := errors.AsType[*types.SourceCleanupError](err); localOk {
				if writeErr := operations.WriteJournal(finalizeCtx, renameJournal, types.ProjectRenameJournalPhaseSourceCleanupPending); writeErr != nil {
					slog.WarnContext(finalizeCtx, "failed to mark project rename source cleanup pending", "projectId", projectID, "error", writeErr)
				}
			}
			return
		} else if writeJournalErr := operations.WriteJournal(finalizeCtx, renameJournal, types.ProjectRenameJournalPhaseOldVolumesRemoved); writeJournalErr != nil {
			slog.WarnContext(finalizeCtx, "failed to mark old project rename volumes removed", "projectId", projectID, "error", writeJournalErr)
		}
	}

	completeRenameJournal(finalizeCtx, operations, renameJournal, projectID, journalActive)
}

func completeRenameJournal(ctx context.Context, operations types.ProjectRenameRecoveryOperations, renameJournal *types.ProjectRenameJournal, projectID string, journalActive *bool) {
	if renameJournal == nil {
		return
	}
	if clearErr := operations.ClearJournal(ctx, projectID); clearErr != nil {
		slog.WarnContext(ctx, "failed to clear project rename journal", "projectId", projectID, "error", clearErr)
		return
	}
	*journalActive = false
}

func renameJournalTargetsCopied(phase string) bool {
	switch phase {
	case types.ProjectRenameJournalPhaseTargetsCopied,
		types.ProjectRenameJournalPhaseOldVolumesRemoved,
		types.ProjectRenameJournalPhaseProjectStateCommitted,
		types.ProjectRenameJournalPhaseSourceCleanupPending:
		return true
	default:
		return false
	}
}

func RenameJournalFilesystemSyncPending(phase string) bool {
	switch phase {
	case types.ProjectRenameJournalPhaseStarted,
		types.ProjectRenameJournalPhaseTargetsCopied:
		return true
	default:
		return false
	}
}

func cleanupRenameJournalSources(ctx context.Context, operations types.ProjectRenameRecoveryOperations, journal *types.ProjectRenameJournal) error {
	dockerClient, err := operations.Docker(ctx, len(journal.Volumes) > 0)
	if err != nil {
		return err
	}

	if ensureTargetsReadyForCleanupErr := volumes.EnsureTargetsReadyForCleanup(ctx, dockerClient, journal.Volumes); ensureTargetsReadyForCleanupErr != nil {
		if missingWithSource, ok := errors.AsType[*types.TargetMissingWithSourceError](ensureTargetsReadyForCleanupErr); ok {
			slog.WarnContext(ctx,
				"rolling back project rename because target volume is missing and source volume remains",
				"projectId",
				journal.ProjectID,
				"sourceVolume",
				missingWithSource.SourceVolume,
				"targetVolume",
				missingWithSource.TargetVolume)
			return rollbackRenameJournal(ctx, operations, journal)
		}
		if externallyRemoved, ok := errors.AsType[*types.VolumesExternallyRemovedError](ensureTargetsReadyForCleanupErr); ok {
			slog.WarnContext(ctx,
				"project rename cleanup found source and target volumes externally removed",
				"projectId",
				journal.ProjectID,
				"volumeCount",
				len(externallyRemoved.Volumes),
				"error",
				externallyRemoved)
		} else {
			return ensureTargetsReadyForCleanupErr
		}
	}

	if removeErr := volumes.RemoveSourceVolumes(ctx, dockerClient, journal.Volumes); removeErr != nil {
		return removeErr
	}
	if operations.InvalidateVolumeUsage != nil {
		operations.InvalidateVolumeUsage(dockerClient)
	}
	return nil
}

func rollbackRenameJournal(ctx context.Context, operations types.ProjectRenameRecoveryOperations, journal *types.ProjectRenameJournal) error {
	pathsMissing, directoryErr := RollbackRenamedProjectDirectory(ctx, journal.OldPath, journal.NewPath)

	volumeErr := rollbackRenameJournalVolumes(ctx, operations, journal)

	if err := operations.RestoreState(ctx, journal); err != nil {
		return errors.Join(directoryErr, volumeErr, fmt.Errorf("restore project database state: %w", err))
	}

	if directoryErr != nil {
		slog.WarnContext(ctx,
			"keeping project rename journal after restoring database state because directory rollback failed",
			"projectId",
			journal.ProjectID,
			"pathsMissing",
			pathsMissing,
			"error",
			directoryErr)
	}

	if volumeErr != nil {
		if volumes.OnlyPreservedTargetErrors(volumeErr) {
			slog.WarnContext(ctx, "clearing project rename journal after preserving target volume data", "projectId", journal.ProjectID, "pathsMissing", pathsMissing, "error", volumeErr)
		} else {
			if cleanupErr := operations.WriteRollbackCleanup(ctx, journal); cleanupErr != nil {
				return errors.Join(directoryErr, volumeErr, cleanupErr)
			}
			slog.WarnContext(ctx,
				"queued project rename target volume cleanup after restoring database state despite volume rollback failure",
				"projectId",
				journal.ProjectID,
				"pathsMissing",
				pathsMissing,
				"error",
				volumeErr)
		}
	}

	return directoryErr
}

func rollbackRenameJournalVolumes(ctx context.Context, operations types.ProjectRenameRecoveryOperations, journal *types.ProjectRenameJournal) error {
	if !renameJournalTargetsCopied(journal.Phase) {
		return nil
	}

	dockerClient, err := operations.Docker(ctx, len(journal.Volumes) > 0)
	if err != nil {
		return err
	}

	rollbackErr := volumes.RollbackVolumes(ctx, dockerClient, journal.Volumes)
	if len(journal.Volumes) > 0 && operations.InvalidateVolumeUsage != nil {
		operations.InvalidateVolumeUsage(dockerClient)
	}
	return rollbackErr
}

func RecoverRenameJournal(ctx context.Context, journal *types.ProjectRenameJournal, projectCommitted bool, operations types.ProjectRenameRecoveryOperations) error {
	if projectCommitted {
		if journal.Phase == types.ProjectRenameJournalPhaseSourceCleanupPending {
			if err := cleanupRenameJournalSources(ctx, operations, journal); err != nil {
				return err
			}
			return operations.ClearJournal(ctx, journal.ProjectID)
		}
		if err := cleanupRenameJournalSources(ctx, operations, journal); err != nil {
			if _, ok := errors.AsType[*types.SourceCleanupError](err); ok {
				if writeErr := operations.WriteJournal(ctx, journal, types.ProjectRenameJournalPhaseSourceCleanupPending); writeErr != nil {
					return errors.Join(err, writeErr)
				}
			}
			return err
		}
		return operations.ClearJournal(ctx, journal.ProjectID)
	}

	if err := rollbackRenameJournal(ctx, operations, journal); err != nil {
		return err
	}
	if err := operations.WriteJournal(ctx, journal, types.ProjectRenameJournalPhaseProjectStateRolledBack); err != nil {
		return err
	}
	return operations.ClearJournal(ctx, journal.ProjectID)
}

func CleanupRenameRollbackTargets(ctx context.Context, cleanup *types.ProjectRenameRollbackCleanup, operations types.ProjectRenameRecoveryOperations) error {
	dockerClient, err := operations.Docker(ctx, len(cleanup.Volumes) > 0)
	if err != nil {
		return err
	}

	if cleanupRollbackTargetVolumesErr := volumes.CleanupRollbackTargetVolumes(ctx, dockerClient, cleanup.Volumes); cleanupRollbackTargetVolumesErr != nil {
		if volumes.OnlyPreservedTargetErrors(cleanupRollbackTargetVolumesErr) {
			slog.WarnContext(ctx, "clearing project rename rollback cleanup after preserving target volume data", "projectId", cleanup.ProjectID, "error", cleanupRollbackTargetVolumesErr)
			return operations.ClearRollbackCleanup(ctx, cleanup.ProjectID)
		}
		return cleanupRollbackTargetVolumesErr
	}

	if operations.InvalidateVolumeUsage != nil {
		operations.InvalidateVolumeUsage(dockerClient)
	}
	return operations.ClearRollbackCleanup(ctx, cleanup.ProjectID)
}
