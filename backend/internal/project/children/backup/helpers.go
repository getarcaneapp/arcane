package backup

import (
	"cmp"
	"context"
	"fmt"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	composeTypes "github.com/compose-spec/compose-go/v2/types"

	mobyMount "github.com/moby/moby/api/types/mount"
	mobyClient "github.com/moby/moby/client"

	"kit.getarcane.app/docker"

	backupInternal "getarcane.dev/arcane/v3/internal/backup"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/internal/scheduler/runs"
	"getarcane.dev/arcane/v3/pkg/volumes"
	"getarcane.dev/types/v3"
)

func (s *Service) binds(ctx context.Context, project types.Project) ([]types.ProjectVolume, error) {
	var declared []string
	for _, service := range project.Services {
		for _, mount := range service.Volumes {
			if mount.Type == composeTypes.VolumeTypeBind && !mount.ReadOnly && filepath.IsAbs(mount.Source) {
				declared = append(declared, mount.Source)
			}
		}
	}
	if len(declared) == 0 {
		return nil, nil
	}
	// An edit to Compose alone must not grant access to a new host path.
	containers, err := s.deps.ProjectContainers(ctx, project.ID)
	if err != nil {
		return nil, err
	}
	client, err := s.deps.Docker.GetClient(ctx)
	if err != nil {
		return nil, err
	}
	mounts, _, err := backupInternal.CurrentMounts(ctx, client)
	if err != nil {
		return nil, err
	}
	protected := []string{project.Path, "/backups"}
	for _, dir := range protected {
		if m := docker.MountForSubpath(mounts, volumes.LinuxPath(dir), dir); m != nil && m.Type == mobyMount.TypeBind {
			protected = append(protected, m.Source)
		}
	}
	protected = append(protected, "/dev", "/proc", "/sys", "/run", "/var/run", "/etc", "/var/lib/docker", "/var/lib/containers", `C:\Windows`, `C:\ProgramData\docker`)
	var sources []string
	for _, container := range containers {
		for _, mount := range container.Mounts {
			if mount.Type == mobyMount.TypeBind && mount.RW && slices.ContainsFunc(declared, func(source string) bool { return volumes.SamePath(runtime.GOOS, source, mount.Source) }) {
				sources = append(sources, volumes.EngineName(mount.Source))
			}
		}
	}
	slices.Sort(sources)
	var binds []types.ProjectVolume
	for _, source := range sources {
		if filepath.Dir(source) == source || strings.HasSuffix(source, ".sock") || slices.ContainsFunc(protected, func(dir string) bool {
			return volumes.PathsOverlap(source, dir)
		}) {
			continue
		}
		protected = append(protected, source)
		binds = append(binds, types.ProjectVolume{Key: source, Name: source, Kind: types.ProjectVolumeBind, Included: true})
	}
	return binds, nil
}

func (p plan) mountedVolumeNames() []string {
	var names []string
	for _, volume := range p.Volumes {
		if volume.Name != "" {
			names = append(names, volume.Name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

func (p plan) volumeNames() []string {
	var names []string
	for _, volume := range p.Volumes {
		if volume.Included {
			names = append(names, volume.Name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

func admissions(projectID string, volumeNames []string) []types.SchedulerAdmissionKey {
	return append([]types.SchedulerAdmissionKey{{Scope: admissionScope, ID: projectID}}, volumeAdmissions(volumeNames)...)
}

func volumeAdmissions(names []string) []types.SchedulerAdmissionKey {
	keys := make([]types.SchedulerAdmissionKey, 0, len(names))
	for _, name := range names {
		keys = append(keys, types.SchedulerAdmissionKey{Scope: backupInternal.VolumeAdmissionScope, ID: name})
	}
	return keys
}

func release(ctx context.Context, leases []*runs.Lease) {
	for _, lease := range leases {
		lease.Release(ctx)
	}
}

func storageInUse(name string, inUse map[string]bool) bool {
	if !filepath.IsAbs(name) {
		return inUse[name]
	}
	for source := range inUse {
		if filepath.Dir(source) == source || volumes.PathsOverlap(source, name) {
			return true
		}
	}
	return false
}

func markInUse(planned []types.ProjectVolume, inUse map[string]bool) []types.ProjectVolume {
	marked := make([]types.ProjectVolume, 0, len(planned))
	for _, volume := range planned {
		marked = append(marked, types.ProjectVolume{ //exhaustruct:enforce
			Labels:       volume.Labels,
			DockerLabels: volume.DockerLabels,
			Key:          volume.Key,
			Name:         volume.Name,
			Kind:         volume.Kind,
			Driver:       volume.Driver,
			Archive:      volume.Archive,
			Included:     volume.Included,
			Missing:      volume.Missing,
			InUse:        volume.Included && storageInUse(volume.Name, inUse),
			BackupStore:  volume.BackupStore,
		})
	}
	return marked
}

func snapshotTags(entry *database.ProjectBackup) []string {
	tags := []string{backupInternal.ProjectSnapshotTag, projectTagPrefix + entry.ProjectID, triggerTagPrefix + entry.Trigger}
	if entry.PolicyID != "" {
		tags = append(tags, policyTagPrefix+entry.PolicyID)
	}
	if !entry.Files {
		tags = append(tags, volumesOnlyTag)
	}
	return tags
}

func snapshotRun(entry *database.ProjectBackup, p plan) backupInternal.SnapshotRun {
	return backupInternal.SnapshotRun{
		Snapshots:          runSnapshots(entry),
		RunID:              entry.ID,
		Label:              entry.ProjectName,
		Tags:               append(snapshotTags(entry), backupInternal.RunSnapshotTag(entry.ID)),
		DestinationOptions: backupInternal.DestinationOptions{Local: p.LocalEnabled, Remote: p.S3Enabled},
	}
}

func snapshotInput(projectMounts []mobyMount.Mount, metaVolume string, entry *database.ProjectBackup, p plan) backupInternal.CreateSnapshotInput {
	mounts := slices.Clone(projectMounts)
	for _, name := range p.volumeNames() {
		if filepath.IsAbs(name) {
			mounts = append(mounts, mobyMount.Mount{
				Type:     mobyMount.TypeBind,
				Source:   name,
				Target:   path.Join(backupInternal.SnapshotRoot, "volumes", backupInternal.SnapshotDirectory(name)),
				ReadOnly: true,
			})
		} else {
			mounts = append(mounts, backupInternal.VolumePart(name))
		}
	}
	mounts = append(mounts, mobyMount.Mount{Type: mobyMount.TypeVolume, Source: metaVolume, Target: path.Join(backupInternal.SnapshotRoot, "meta"), ReadOnly: true})
	return backupInternal.CreateSnapshotInput{Mounts: mounts, Sources: []string{backupInternal.SnapshotRoot}, AsPath: "/", Tags: snapshotTags(entry)}
}

func nestedTargets(mounts []mobyMount.Mount) []string {
	targets := make([]string, 0, len(mounts)-1)
	for _, nested := range mounts[1:] {
		targets = append(targets, nested.Target)
	}
	return targets
}

func projectSourceMounts(ctx context.Context, dockerClient *mobyClient.Client, source backupInternal.SourceMountOptions) ([]mobyMount.Mount, error) {
	mounts, inContainer, err := backupInternal.CurrentMounts(ctx, dockerClient)
	if err != nil {
		return nil, err
	}
	containerPath, err := filepath.EvalSymlinks(source.ContainerPath)
	if err != nil {
		return nil, fmt.Errorf("resolve project directory: %w", err)
	}
	resolved, err := backupInternal.SourceMounts(backupInternal.SourceMountOptions{
		Mounts:        mounts,
		ContainerPath: containerPath,
		Target:        source.Target,
		InContainer:   inContainer,
		Writable:      source.Writable,
	})
	if err != nil {
		return nil, err
	}
	store := docker.MountForDestination(mounts, "/backups", "/backups")
	if store != nil && store.Type == mobyMount.TypeBind && resolved[0].Type == mobyMount.TypeBind && volumes.PathsOverlap(store.Source, resolved[0].Source) {
		return nil, common.Classify(common.ErrValidation, fmt.Errorf(
			"the project folder %s and Arcane's backup folder %s overlap on the host, so the project cannot be backed up or restored", containerPath, store.Source,
		))
	}
	return volumes.BindSubpaths(ctx, dockerClient, resolved)
}

func backupManifest(project types.Project, p plan, externalEnv bool) types.ProjectManifest {
	resolved, _ := filepath.EvalSymlinks(project.Path)
	return types.ProjectManifest{ //exhaustruct:enforce
		CreatedAt:     time.Now().UTC(),
		Kind:          types.ProjectManifestKindBackup,
		ArcaneVersion: config.Version,
		Project: types.ProjectManifestProject{ //exhaustruct:enforce
			ID:          project.ID,
			Name:        project.Name,
			ComposeName: project.ComposeName,
		},
		ProjectDirs:   slices.Compact([]string{project.Path, cmp.Or(resolved, project.Path)}),
		Volumes:       p.Volumes,
		FormatVersion: types.ProjectManifestFormatVersion,
		Consistent:    p.StopContainers && !slices.ContainsFunc(p.Volumes, func(volume types.ProjectVolume) bool { return volume.InUse }),
		ExternalEnv:   externalEnv,
	}
}

func backupVolumes(classified []types.ProjectVolume) []types.ProjectBackupVolume {
	captured := make([]types.ProjectBackupVolume, 0, len(classified))
	for _, volume := range classified {
		captured = append(captured, types.ProjectBackupVolume{ //exhaustruct:enforce
			Key:      volume.Key,
			Name:     volume.Name,
			Kind:     volume.Kind,
			Included: volume.Included,
		})
	}
	return captured
}
