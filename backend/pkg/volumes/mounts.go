package volumes

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/format"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/docker/compat"
)

type PreserveMountsOptions struct {
	Platform    string
	Binds       []string
	Mounts      []mobyMount.Mount
	MountPoints []mobyContainer.MountPoint
}

func ContainerPath(linuxPath string) string {
	if runtime.GOOS != "windows" || !strings.HasPrefix(linuxPath, "/") {
		return linuxPath
	}
	return "C:" + filepath.FromSlash(linuxPath)
}

func LinuxPath(containerPath string) string {
	return strings.TrimPrefix(pathKey(containerPath), kit.Ternary(runtime.GOOS == "windows", "c:", ""))
}

func LinuxMounts(mounts []mobyContainer.MountPoint) []mobyContainer.MountPoint {
	var result []mobyContainer.MountPoint
	for _, m := range mounts {
		result = append(result, mobyContainer.MountPoint{ //exhaustruct:enforce
			Type:        m.Type,
			Name:        m.Name,
			Source:      m.Source,
			Destination: LinuxPath(m.Destination),
			Driver:      m.Driver,
			Mode:        m.Mode,
			RW:          m.RW,
			Propagation: m.Propagation,
		})
	}
	return result
}

func PathsOverlap(a, b string) bool {
	a, b = pathKey(a), pathKey(b)
	return kit.FilePathMatches(a, b) || kit.FilePathMatches(b, a)
}

func pathKey(p string) string {
	if runtime.GOOS != "windows" {
		return p
	}
	return strings.TrimPrefix(strings.ToLower(filepath.ToSlash(filepath.Clean(p))), "//?/")
}

func EngineName(name string) string {
	return kit.Ternary(runtime.GOOS == "windows", strings.ToLower(name), name)
}

func ContainerMounts(mounts []mobyMount.Mount) []mobyMount.Mount {
	var result []mobyMount.Mount
	for _, m := range mounts {
		result = append(result, mobyMount.Mount{ //exhaustruct:enforce
			Type:           m.Type,
			Source:         m.Source,
			Target:         ContainerPath(m.Target),
			ReadOnly:       m.ReadOnly,
			Consistency:    m.Consistency,
			BindOptions:    m.BindOptions,
			VolumeOptions:  m.VolumeOptions,
			ImageOptions:   m.ImageOptions,
			TmpfsOptions:   m.TmpfsOptions,
			ClusterOptions: m.ClusterOptions,
		})
	}
	return result
}

func SamePath(platform, a, b string) bool {
	if !strings.EqualFold(platform, "windows") {
		return path.Clean(a) == path.Clean(b)
	}
	clean := func(p string) string { return strings.TrimRight(strings.ReplaceAll(p, "/", `\`), `\`) }
	return strings.EqualFold(clean(a), clean(b))
}

func PreserveMounts(ctx context.Context, opts PreserveMountsOptions) ([]string, []mobyMount.Mount, error) {
	if !strings.EqualFold(opts.Platform, "windows") {
		return docker.PreserveVolumeMounts(ctx, opts.Binds, opts.Mounts, opts.MountPoints)
	}
	binds, mounts := slices.Clone(opts.Binds), slices.Clone(opts.Mounts)
	for _, mp := range opts.MountPoints {
		if mp.Type != mobyMount.TypeVolume {
			continue
		}
		if mp.Name == "" {
			return nil, nil, fmt.Errorf("volume mounted at %s has no volume name", mp.Destination)
		}
		if i := slices.IndexFunc(mounts, func(m mobyMount.Mount) bool {
			return SamePath(opts.Platform, m.Target, mp.Destination)
		}); i >= 0 {
			if mounts[i].Type == mobyMount.TypeVolume {
				mounts[i].Source = mp.Name
			}
			continue
		}
		var anonymous bool
		if i := slices.IndexFunc(binds, func(bind string) bool {
			spec, err := format.ParseVolume(bind)
			anonymous = spec.Source == ""
			return err == nil && SamePath(opts.Platform, spec.Target, mp.Destination)
		}); i >= 0 {
			if anonymous {
				binds[i] = mp.Name + ":" + binds[i]
			}
			continue
		}
		// Windows matches -v binds, not Mounts targets, against image VOLUME paths case-insensitively.
		binds = append(binds, mp.Name+":"+mp.Destination+kit.Ternary(mp.RW, "", ":ro"))
	}
	return binds, mounts, nil
}

func BindSubpaths(ctx context.Context, dockerClient *mobyClient.Client, mounts []mobyMount.Mount) ([]mobyMount.Mount, error) {
	if compat.IsDockerAPIVersionAtLeast(compat.DetectDockerAPIVersion(ctx, dockerClient), "1.45") {
		return mounts, nil
	}
	result := slices.Clone(mounts)
	for index, resolved := range result {
		if resolved.Type != mobyMount.TypeVolume || kit.FromPtr(resolved.VolumeOptions).Subpath == "" {
			continue
		}
		inspect, err := dockerClient.VolumeInspect(ctx, resolved.Source, mobyClient.VolumeInspectOptions{})
		if err != nil {
			return nil, fmt.Errorf("inspect volume %s: %w", resolved.Source, err)
		}
		result[index] = mobyMount.Mount{
			Type:     mobyMount.TypeBind,
			Source:   filepath.Join(inspect.Volume.Mountpoint, resolved.VolumeOptions.Subpath),
			Target:   resolved.Target,
			ReadOnly: resolved.ReadOnly,
		}
	}
	return result, nil
}
