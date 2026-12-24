package projects

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"

	composePaths "github.com/compose-spec/compose-go/v2/paths"
	composeTypes "github.com/compose-spec/compose-go/v2/types"

	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/pkg/paths"
	"getarcane.dev/arcane/v3/pkg/selfcontainer"
	"getarcane.dev/types/v3"
)

type (
	PathMapper struct {
		containerPrefix string                    // e.g., "/app/data/projects" (single-prefix mode)
		hostPrefix      string                    // e.g., "D:/self-hosted/arcane/projects" (single-prefix mode)
		mounts          []selfcontainer.HostMount // when set, sources resolve by longest-prefix match (auto-discovery mode)
		isNonMatching   bool
	}

	remapTarget struct {
		apply   func(hostPath string)
		kind    string
		name    string
		key     string
		current string
	}
)

func NewPathMapper(containerDir, hostDir string) *PathMapper {
	container := filepath.Clean(containerDir)
	host := filepath.Clean(cmp.Or(hostDir, container))

	return &PathMapper{
		containerPrefix: container,
		hostPrefix:      host,
		isNonMatching:   container != host,
	}
}

func NewPathMapperFromMounts(mounts []selfcontainer.HostMount) *PathMapper {
	nonMatching := false
	for i := range mounts {
		if filepath.Clean(mounts[i].Source) != filepath.Clean(mounts[i].Destination) {
			nonMatching = true
			break
		}
	}

	return &PathMapper{
		mounts:        mounts,
		isNonMatching: nonMatching,
	}
}

func NewPathMapperForConfiguredDirectory(ctx context.Context, configuredPath, defaultDir string, dockerClient *mobyClient.Client) *PathMapper {
	configuredPath = cmp.Or(strings.TrimSpace(configuredPath), defaultDir)

	containerDir := configuredPath
	hostDir := ""
	if parts := strings.SplitN(configuredPath, ":", 2); len(parts) == 2 &&
		!paths.IsWindowsDrivePath(configuredPath) &&
		strings.HasPrefix(parts[0], "/") {
		containerDir = parts[0]
		hostDir = parts[1]
	}

	containerDir, err := paths.GetProjectsDirectory(ctx, strings.TrimSpace(containerDir))
	if err != nil {
		slog.WarnContext(ctx, "unable to resolve configured source directory, using default", "path", configuredPath, "error", err)
		containerDir = filepath.Clean(defaultDir)
	}

	if strings.TrimSpace(hostDir) != "" {
		pathMapper := NewPathMapper(containerDir, filepath.Clean(strings.TrimSpace(hostDir)))
		return kit.Ternary(pathMapper.isNonMatching, pathMapper, nil)
	}

	mounts, err := selfcontainer.GetCurrentContainerMounts(ctx, dockerClient)
	if err != nil || len(mounts) == 0 {
		return nil
	}

	pathMapper := NewPathMapperFromMounts(mounts)
	return kit.Ternary(pathMapper.isNonMatching, pathMapper, nil)
}

func (pm *PathMapper) ContainerToHost(containerPath string) (string, bool, error) {
	if !filepath.IsAbs(containerPath) && composePaths.IsWindowsAbs(containerPath) {
		return containerPath, false, nil
	}

	cleaned := filepath.Clean(containerPath)
	trailingSlash := kit.Ternary(cleaned == "/", "", containerPath[len(strings.TrimRight(containerPath, "/")):])

	// Auto-discovery mode: resolve against Arcane's real mount table so nested,
	// independently bind-mounted directories map to their own host path.
	if len(pm.mounts) > 0 {
		if host, ok := selfcontainer.ResolveHostPath(pm.mounts, containerPath).Get(); ok {
			return host + trailingSlash, true, nil
		}
		return cleaned + trailingSlash, false, nil
	}

	relPath, err := filepath.Rel(pm.containerPrefix, cleaned)
	if err != nil {
		return "", false, fmt.Errorf("failed to calculate relative path: %w", err)
	}

	if relPath == ".." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) || filepath.IsAbs(relPath) {
		return cleaned + trailingSlash, false, nil
	}

	hostPath := filepath.Join(pm.hostPrefix, relPath)

	if strings.Contains(pm.hostPrefix, ":") || strings.HasPrefix(pm.hostPrefix, "\\") {
		hostPath = filepath.ToSlash(hostPath)
	}

	return hostPath + trailingSlash, true, nil
}

func (pm *PathMapper) TranslateVolumeSources(project *composeTypes.Project, translateFileResources bool) error {
	if !pm.isNonMatching {
		return nil
	}

	for si := range project.Services {
		service := project.Services[si]
		for vi := range service.Volumes {
			volume := service.Volumes[vi]

			if volume.Type != composeTypes.VolumeTypeBind {
				continue
			}

			hostPath, _, err := pm.ContainerToHost(volume.Source)
			if err != nil {
				return fmt.Errorf("failed to translate volume source %q: %w", volume.Source, err)
			}

			volume.Source = hostPath
			service.Volumes[vi] = volume
		}
		project.Services[si] = service
	}

	for _, jobs := range []composeTypes.Jobs{project.Jobs, project.DisabledJobs} {
		for _, job := range jobs {
			for vi := range job.Volumes {
				volume := &job.Volumes[vi]
				if volume.Type != composeTypes.VolumeTypeBind {
					continue
				}

				hostPath, _, err := pm.ContainerToHost(volume.Source)
				if err != nil {
					return fmt.Errorf("failed to translate volume source %q: %w", volume.Source, err)
				}
				volume.Source = hostPath
			}
		}
	}

	if !translateFileResources {
		return nil
	}

	for name, secret := range project.Secrets {
		if secret.File != "" {
			hostPath, _, err := pm.ContainerToHost(secret.File)
			if err != nil {
				return fmt.Errorf("failed to translate secret file %q: %w", secret.File, err)
			}
			secret.File = hostPath
			project.Secrets[name] = secret
		}
	}

	for name, config := range project.Configs {
		if config.File != "" {
			hostPath, _, err := pm.ContainerToHost(config.File)
			if err != nil {
				return fmt.Errorf("failed to translate config file %q: %w", config.File, err)
			}
			config.File = hostPath
			project.Configs[name] = config
		}
	}

	for name, volume := range project.Volumes {
		device, ok := BindVolumeDevice(volume.Driver, volume.DriverOpts)
		if !ok || (!filepath.IsAbs(device) && !paths.IsWindowsDrivePath(device)) {
			continue
		}

		hostPath, _, err := pm.ContainerToHost(device)
		if err != nil {
			return fmt.Errorf("failed to translate volume device %q: %w", device, err)
		}
		volume.DriverOpts["device"] = hostPath
		project.Volumes[name] = volume
	}

	return nil
}

func BindVolumeDevice(driver string, options map[string]string) (string, bool) {
	if driver != "" && driver != "local" {
		return "", false
	}
	if !hasBindMountOption(options["o"]) {
		return "", false
	}

	device := strings.TrimSpace(options["device"])
	return device, device != ""
}

func hasBindMountOption(opts string) bool {
	for opt := range strings.SplitSeq(opts, ",") {
		switch strings.TrimSpace(opt) {
		case "bind", "rbind":
			return true
		}
	}
	return false
}

func RemapEscapedRelativeSources(
	ctx context.Context,
	pathMapper types.VolumeSourcePathMapper,
	project *composeTypes.Project,
	containerWorkingDir string,
	rawSources map[string]string,
	includeFileResources bool,
) {
	if project == nil || pathMapper == nil || len(rawSources) == 0 || containerWorkingDir == "" {
		return
	}

	hostWorkingDir := "" // resolved on first use, so a project with nothing to remap logs nothing
	for _, target := range remapTargets(project, includeFileResources) {
		// A missing key yields "", which is not remappable, so absent raw sources
		// fall out here along with absolute ones.
		rawSource := rawSources[target.key]
		if !isRemappableSource(rawSource) {
			continue
		}
		if target.current != filepath.Clean(filepath.Join(containerWorkingDir, rawSource)) {
			continue // already translated through the mount table
		}

		if hostWorkingDir == "" {
			resolved, ok := resolveHostWorkingDir(ctx, pathMapper, containerWorkingDir)
			if !ok {
				return // without a host project directory nothing can be anchored
			}
			hostWorkingDir = resolved
		}

		hostPath := paths.JoinHostRelativePath(hostWorkingDir, rawSource)
		if hostPath == target.current {
			continue // identity mount: the Docker host already resolves it the same way
		}
		target.apply(hostPath)
		slog.WarnContext(ctx,
			"compose relative path resolves outside the mounted projects directory; remapped so the Docker host resolves it the same way `docker compose up` would",
			"kind", target.kind, "name", target.name, "spec", rawSource,
			"containerPath", target.current, "hostPath", hostPath,
		)
	}
}

func remapTargetValues(project *composeTypes.Project, includeFileResources bool) map[string]string {
	targets := remapTargets(project, includeFileResources)
	if len(targets) == 0 {
		return nil
	}
	values := make(map[string]string, len(targets))
	for _, target := range targets {
		values[target.key] = target.current
	}
	return values
}

func hasUnmappedRemapTarget(
	pathMapper types.VolumeSourcePathMapper,
	project *composeTypes.Project,
	containerWorkingDir string,
	includeFileResources bool,
	before map[string]string,
) bool {
	if len(before) == 0 || containerWorkingDir == "" {
		return false
	}
	hostWorkingDir, mapped, err := pathMapper.ContainerToHost(containerWorkingDir)
	if err != nil || !mapped || hostWorkingDir == containerWorkingDir {
		return false
	}
	for _, target := range remapTargets(project, includeFileResources) {
		if target.current != "" && target.current == before[target.key] {
			return true
		}
	}
	return false
}

func remapTargets(project *composeTypes.Project, includeFileResources bool) []remapTarget {
	var targets []remapTarget

	for name, service := range project.Services {
		for i := range service.Volumes {
			// Mutating through the pointer is enough: the slice shares its backing
			// array with the ServiceConfig held in project.Services.
			volume := &service.Volumes[i]
			if volume.Type != composeTypes.VolumeTypeBind {
				continue
			}
			targets = append(targets, remapTarget{
				kind:    "service_volume",
				name:    name,
				key:     ("volume:" + name + "\x00" + filepath.Clean(volume.Target)),
				current: volume.Source,
				apply:   func(hostPath string) { volume.Source = hostPath },
			})
		}
	}

	for _, jobs := range []composeTypes.Jobs{project.Jobs, project.DisabledJobs} {
		for name, job := range jobs {
			for i := range job.Volumes {
				volume := &job.Volumes[i]
				if volume.Type != composeTypes.VolumeTypeBind {
					continue
				}
				targets = append(targets, remapTarget{
					kind:    "job_volume",
					name:    name,
					key:     ("job_volume:" + name + "\x00" + filepath.Clean(volume.Target)),
					current: volume.Source,
					apply:   func(hostPath string) { volume.Source = hostPath },
				})
			}
		}
	}

	for name, volume := range project.Volumes {
		device, ok := BindVolumeDevice(volume.Driver, volume.DriverOpts)
		if !ok {
			continue
		}
		targets = append(targets, remapTarget{
			kind:    "volume_device",
			name:    name,
			key:     "volume_device:" + name,
			current: device,
			apply:   func(hostPath string) { volume.DriverOpts["device"] = hostPath },
		})
	}

	if !includeFileResources {
		return targets
	}

	for name, secret := range project.Secrets {
		targets = append(targets, remapTarget{
			kind:    "secret",
			name:    name,
			key:     "secret:" + name,
			current: secret.File,
			apply:   func(hostPath string) { secret.File = hostPath; project.Secrets[name] = secret },
		})
	}

	for name, config := range project.Configs {
		targets = append(targets, remapTarget{
			kind:    "config",
			name:    name,
			key:     "config:" + name,
			current: config.File,
			apply:   func(hostPath string) { config.File = hostPath; project.Configs[name] = config },
		})
	}

	return targets
}

func isRemappableSource(rawSource string) bool {
	rawSource = strings.TrimSpace(rawSource)
	if rawSource == "" || strings.HasPrefix(rawSource, "~") || strings.HasPrefix(rawSource, `\\`) {
		return false
	}
	return !filepath.IsAbs(rawSource) && !paths.IsWindowsDrivePath(rawSource)
}

func resolveHostWorkingDir(ctx context.Context, pathMapper types.VolumeSourcePathMapper, containerWorkingDir string) (string, bool) {
	hostWorkingDir, mapped, err := pathMapper.ContainerToHost(containerWorkingDir)
	if err != nil {
		slog.WarnContext(ctx, "failed to resolve host path for project directory; relative paths outside the projects mount may resolve incorrectly",
			"workingDir", containerWorkingDir, "error", err)
		return "", false
	}

	if !mapped {
		slog.WarnContext(ctx, "project directory is not inside a mounted directory; relative paths outside the projects mount may resolve incorrectly",
			"workingDir", containerWorkingDir)
		return "", false
	}

	return hostWorkingDir, true
}
