package upgrade

import (
	"fmt"
	"slices"
	"strings"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"

	kit "kit.getarcane.app"
)

// preserveWindowsVolumeBinds pins the volumes of a Windows container like
// docker.PreserveVolumeMounts does on Linux. That helper splits binds on ':', which
// breaks drive letters, so it misses name:C:\path binds and adds a second mount on
// the same path, which Windows refuses. Volumes are kept as -v binds here, which
// Docker also matches against VOLUME paths declared by the image.
func preserveWindowsVolumeBinds(binds []string, mounts []mobyMount.Mount, mountPoints []mobyContainer.MountPoint) ([]string, []mobyMount.Mount, error) {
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
			parts := splitWindowsBind(bind)
			if !strings.EqualFold(cleanDest(parts[min(1, len(parts)-1)]), dest) {
				continue
			}
			// An anonymous volume bind holds only the destination.
			if len(parts) == 1 {
				binds[i] = volumeName + ":" + bind
			}
			matchedBind = true
			break
		}
		if matchedBind {
			continue
		}

		// Image-declared volume without a bind: name it explicitly.
		binds = append(binds, volumeName+":"+mp.Destination+kit.Ternary(mp.RW, "", ":ro"))
	}
	return binds, mounts, nil
}

// splitWindowsBind splits source:destination[:mode], keeping drive letters (C:\... or C:/...) whole.
func splitWindowsBind(bind string) []string {
	raw := strings.Split(bind, ":")
	parts := make([]string, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		if len(raw[i]) == 1 && i+1 < len(raw) &&
			((raw[i][0] >= 'a' && raw[i][0] <= 'z') || (raw[i][0] >= 'A' && raw[i][0] <= 'Z')) &&
			(strings.HasPrefix(raw[i+1], `\`) || strings.HasPrefix(raw[i+1], "/")) {
			parts = append(parts, raw[i]+":"+raw[i+1])
			i++
			continue
		}
		parts = append(parts, raw[i])
	}
	return parts
}
