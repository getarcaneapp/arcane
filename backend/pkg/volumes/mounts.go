package volumes

import (
	"context"
	"fmt"
	"path/filepath"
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

func PreserveMounts(ctx context.Context, opts PreserveMountsOptions) ([]string, []mobyMount.Mount, error) {
	if !strings.EqualFold(opts.Platform, "windows") {
		return docker.PreserveVolumeMounts(ctx, opts.Binds, opts.Mounts, opts.MountPoints)
	}
	return preserveWindowsVolumeMounts(opts.Binds, opts.Mounts, opts.MountPoints)
}

func preserveWindowsVolumeMounts(binds []string, mounts []mobyMount.Mount, mountPoints []mobyContainer.MountPoint) ([]string, []mobyMount.Mount, error) {
	binds = slices.Clone(binds)
	mounts = slices.Clone(mounts)

	cleanDest := func(p string) string {
		return strings.TrimRight(strings.ReplaceAll(p, "/", `\`), `\`)
	}

	for _, mp := range mountPoints {
		if mp.Type != mobyMount.TypeVolume {
			continue
		}
		volumeName := strings.TrimSpace(mp.Name)
		if volumeName == "" {
			return nil, nil, fmt.Errorf("volume mounted at %s has no volume name", mp.Destination)
		}
		dest := cleanDest(mp.Destination)

		if i := slices.IndexFunc(mounts, func(m mobyMount.Mount) bool {
			return strings.EqualFold(cleanDest(m.Target), dest)
		}); i >= 0 {
			if mounts[i].Type == mobyMount.TypeVolume {
				mounts[i] = mobyMount.Mount{ //exhaustruct:enforce
					Type:           mounts[i].Type,
					Source:         volumeName,
					Target:         mounts[i].Target,
					ReadOnly:       mounts[i].ReadOnly,
					Consistency:    mounts[i].Consistency,
					BindOptions:    mounts[i].BindOptions,
					VolumeOptions:  mounts[i].VolumeOptions,
					ImageOptions:   mounts[i].ImageOptions,
					TmpfsOptions:   mounts[i].TmpfsOptions,
					ClusterOptions: mounts[i].ClusterOptions,
				}
			}
			continue
		}

		matchedBind := false
		for i, bind := range binds {
			spec, err := format.ParseVolume(bind)
			if err != nil || !strings.EqualFold(cleanDest(spec.Target), dest) {
				continue
			}
			if spec.Source == "" {
				binds[i] = volumeName + ":" + bind
			}
			matchedBind = true
			break
		}
		if matchedBind {
			continue
		}

		// Windows matches -v binds, not Mounts targets, against image VOLUME paths case-insensitively.
		binds = append(binds, volumeName+":"+mp.Destination+kit.Ternary(mp.RW, "", ":ro"))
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
