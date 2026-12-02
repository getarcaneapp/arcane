package selfcontainer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyNetwork "github.com/moby/moby/api/types/network"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker/compat"
	"kit.getarcane.app/sys/cgroup"
	"kit.getarcane.app/updater/labels"
)

const (
	UpgradeLogDirectory   = "/app/data"
	InternalResourceLabel = "com.getarcaneapp.internal.resource"
	HiddenResourceLabel   = "com.getarcaneapp.arcane.hidden"
	LabelArcaneUpgrader   = "com.getarcaneapp.arcane.upgrader"
	UpgraderAlias         = "arcane-upgrader"
	mountInfoPath         = "/proc/self/mountinfo"
)

func UpgraderNetworking(networkMode mobyContainer.NetworkMode) *mobyNetwork.NetworkingConfig {
	if networkMode == "" || !networkMode.IsUserDefined() {
		return nil
	}
	return &mobyNetwork.NetworkingConfig{
		EndpointsConfig: map[string]*mobyNetwork.EndpointSettings{
			string(networkMode): {Aliases: []string{UpgraderAlias}},
		},
	}
}

// HelperSecurityOpt inherits the current container's SecurityOpt slice and
// appends "label=disable" on non-privileged SELinux hosts when no label option
// is already configured, allowing short-lived helper containers to access the
// Docker socket.
func HelperSecurityOpt(
	ctx context.Context,
	hostConfig *mobyContainer.HostConfig,
	queryInfo func(context.Context) (mobyClient.SystemInfoResult, error),
) []string {
	cfg := kit.FromPtr(hostConfig)
	securityOpt := slices.Clone(cfg.SecurityOpt)
	// On SELinux-enforcing hosts the socket is container_var_run_t, so without a label opt helper containers exit with EACCES.
	if cfg.Privileged || slices.ContainsFunc(securityOpt, func(opt string) bool {
		return strings.HasPrefix(strings.TrimSpace(opt), "label")
	}) || queryInfo == nil {
		return securityOpt
	}

	infoResult, infoErr := queryInfo(ctx)
	if infoErr != nil {
		slog.DebugContext(ctx, "Failed to query daemon info for SELinux detection", "error", infoErr)
		return securityOpt
	}
	if slices.Contains(infoResult.Info.SecurityOptions, "name=selinux") {
		securityOpt = append(securityOpt, "label=disable")
	}
	return securityOpt
}

func CurrentContainerID() (string, error) {
	return currentContainerID(cgroup.CurrentContainerID, func() (string, error) {
		data, err := os.ReadFile(mountInfoPath)
		if err != nil {
			return "", err
		}
		return string(data), nil
	})
}

func RunningInContainer() bool {
	return runningInContainer(os.Getenv, func(path string) bool {
		_, err := os.Stat(path)
		return err == nil
	}, CurrentContainerID)
}

func currentContainerID(detectCgroup, readMountInfo func() (string, error)) (string, error) {
	var cgroupErr error
	if detectCgroup != nil {
		if id, err := detectCgroup(); err == nil {
			if id = strings.TrimSpace(id); id != "" {
				return id, nil
			}
		} else {
			cgroupErr = err
		}
	}
	if readMountInfo != nil {
		if data, err := readMountInfo(); err == nil {
			if id := containerIDFromMountInfo(data); id != "" {
				return id, nil
			}
		}
	}
	if cgroupErr != nil {
		return "", cgroupErr
	}
	return "", errors.New("no container ID found")
}

func runningInContainer(getenv func(string) string, pathExists func(string) bool, detectID func() (string, error)) bool {
	if inContainer, ok := kit.ParseBool(getenv("ARCANE_IN_CONTAINER")); ok && inContainer {
		return true
	}
	if strings.TrimSpace(getenv("container")) != "" {
		return true
	}
	for _, marker := range []string{"/.dockerenv", "/run/.containerenv"} {
		if pathExists(marker) {
			return true
		}
	}
	if detectID != nil {
		if id, err := detectID(); err == nil && strings.TrimSpace(id) != "" {
			return true
		}
	}
	return false
}

func containerIDFromMountInfo(data string) string {
	for line := range strings.SplitSeq(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		// TrueNAS SCALE mounts Docker's data-root on its own ZFS dataset, so the
		// mountinfo root field is /containers/<64-hex>/... without a /docker/ prefix.
		if _, after, ok := strings.Cut(fields[3], "/containers/"); ok {
			candidate, _, _ := strings.Cut(after, "/")
			if isHexContainerID(candidate) {
				return candidate
			}
		}
	}
	return ""
}

func isHexContainerID(id string) bool {
	if len(id) != 64 {
		return false
	}
	for i := range len(id) {
		c := id[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func FindArcaneContainerIDByLabel(ctx context.Context, dockerClient *mobyClient.Client) string {
	filters := make(mobyClient.Filters)
	filters = filters.Add("label", labels.LabelArcane+"=true")

	list, err := dockerClient.ContainerList(ctx, mobyClient.ContainerListOptions{All: true, Filters: filters})
	if err != nil {
		slog.DebugContext(ctx, "find arcane container by label: list failed", "error", err)
		return ""
	}

	var fallbackID string
	for _, c := range list.Items {
		if v, ok := c.Labels[LabelArcaneUpgrader]; ok && strings.EqualFold(strings.TrimSpace(v), "true") {
			continue
		}
		if c.State == mobyContainer.StateRunning {
			return c.ID
		}
		fallbackID = cmp.Or(fallbackID, c.ID)
	}

	slog.DebugContext(ctx, "find arcane container by label", "candidates", len(list.Items), "selected", fallbackID)
	return fallbackID
}

func InspectCurrentArcaneContainer(ctx context.Context, dockerClient *mobyClient.Client) (*mobyContainer.InspectResponse, error) {
	// Behind a network_mode sidecar, hostname and cgroup resolve the sidecar, so only a labeled hit is trusted (#3544, #3693).
	var unlabeled *mobyContainer.InspectResponse
	if target, err := CurrentContainerInspectTarget(CurrentContainerID, os.Hostname); err == nil && target != "" {
		if inspect, inspectErr := compat.ContainerInspectWithCompatibility(ctx, dockerClient, target, mobyClient.ContainerInspectOptions{}); inspectErr == nil {
			if inspect.Container.Config != nil && strings.EqualFold(strings.TrimSpace(inspect.Container.Config.Labels[labels.LabelArcane]), "true") {
				return &inspect.Container, nil
			}
			unlabeled = &inspect.Container
		}
	}

	if containerID := FindArcaneContainerIDByLabel(ctx, dockerClient); containerID != "" {
		inspect, err := compat.ContainerInspectWithCompatibility(ctx, dockerClient, containerID, mobyClient.ContainerInspectOptions{})
		if err != nil {
			return nil, fmt.Errorf("inspect Arcane container: %w", err)
		}
		// A labeled match overrides an unlabeled hit only when it shares that hit's network namespace.
		if unlabeled == nil || sharesNetworkNamespace(&inspect.Container, unlabeled) {
			return &inspect.Container, nil
		}
	}

	if unlabeled != nil {
		return unlabeled, nil
	}

	return nil, errors.New("could not detect Arcane container")
}

func sharesNetworkNamespace(candidate, owner *mobyContainer.InspectResponse) bool {
	if candidate.HostConfig == nil || !candidate.HostConfig.NetworkMode.IsContainer() {
		return false
	}
	ref := strings.TrimSpace(candidate.HostConfig.NetworkMode.ConnectedContainer())
	if ref == "" {
		return false
	}
	return strings.HasPrefix(owner.ID, ref) || strings.EqualFold(ref, strings.TrimPrefix(owner.Name, "/"))
}

func CurrentContainerInspectTarget(currentContainerID, hostname func() (string, error)) (string, error) {
	if currentContainerID != nil {
		if containerID, err := currentContainerID(); err == nil {
			if containerID = strings.TrimSpace(containerID); containerID != "" {
				return containerID, nil
			}
		}
	}

	if hostname == nil {
		hostname = os.Hostname
	}

	value, err := hostname()
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(value), nil
}
