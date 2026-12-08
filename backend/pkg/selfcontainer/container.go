package selfcontainer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strconv"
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
	cgroupPath            = "/proc/self/cgroup"
	mountInfoPath         = "/proc/self/mountinfo"
)

var mountInfoContainerPrefixes = []string{
	"/containers/",
	"/overlay-containers/",
	"/vfs-containers/",
	"/btrfs-containers/",
	"/zfs-containers/",
}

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
	return currentContainerID(cgroup.CurrentContainerID, os.ReadFile)
}

func RunningInContainer() bool {
	return runningInContainer(os.Getenv, func(path string) bool {
		_, err := os.Stat(path)
		return err == nil
	}, CurrentContainerID)
}

func currentContainerID(detectCgroup func() (string, error), readFile func(string) ([]byte, error)) (string, error) {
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
	if readFile != nil {
		if data, err := readFile(cgroupPath); err == nil {
			if id := containerIDFromCgroup(string(data)); id != "" {
				return id, nil
			}
		}
		if data, err := readFile(mountInfoPath); err == nil {
			if id := containerIDFromMountInfo(string(data)); id != "" {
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

func containerIDFromCgroup(data string) string {
	for line := range strings.SplitSeq(data, "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), ":", 3)
		if len(parts) != 3 {
			continue
		}
		// Podman places containers in libpod-<64-hex>.scope (systemd) or libpod-<64-hex> (cgroupfs),
		// while pods use libpod-pod-<64-hex>.slice and conmon uses libpod-conmon-<64-hex>.scope.
		for segment := range strings.SplitSeq(parts[2], "/") {
			after, ok := strings.CutPrefix(segment, "libpod-")
			if !ok {
				continue
			}
			candidate := strings.TrimSuffix(after, ".scope")
			if isHexContainerID(candidate) {
				return candidate
			}
		}
	}
	return ""
}

func containerIDFromMountInfo(data string) string {
	var fallback string
	for line := range strings.SplitSeq(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		id := containerIDFromMountRoot(fields[3])
		if id == "" {
			continue
		}
		// In Podman pods, /etc/hosts and /etc/resolv.conf can come from the infra
		// container, while /run/.containerenv always belongs to this container.
		if fields[4] == "/run/.containerenv" {
			return id
		}
		fallback = cmp.Or(fallback, id)
	}
	return fallback
}

func containerIDFromMountRoot(root string) string {
	// TrueNAS SCALE mounts Docker's data-root on its own ZFS dataset (/containers/<64-hex>/...),
	// and Podman's containers/storage places runtime files under /<driver>-containers/<64-hex>/userdata/...
	for _, prefix := range mountInfoContainerPrefixes {
		if _, after, ok := strings.Cut(root, prefix); ok {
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
	agentMode, _ := strconv.ParseBool(kit.TrimQuotes(os.Getenv("ARCANE_AGENT")))
	return findArcaneContainerIDByLabel(ctx, dockerClient, agentMode)
}

func findArcaneContainerIDByLabel(ctx context.Context, dockerClient *mobyClient.Client, agentMode bool) string {
	if agentMode {
		if id := findContainerIDByLabel(ctx, dockerClient, labels.LabelArcaneAgent, labels.IsArcaneAgentContainer); id != "" {
			return id
		}
		return findContainerIDByLabel(ctx, dockerClient, labels.LabelArcane, labels.IsArcaneContainer)
	}
	return findContainerIDByLabel(ctx, dockerClient, labels.LabelArcane, labels.IsArcaneServerContainer)
}

func findContainerIDByLabel(ctx context.Context, dockerClient *mobyClient.Client, labelKey string, match func(map[string]string) bool) string {
	filters := make(mobyClient.Filters)
	filters = filters.Add("label", labelKey+"=true")

	list, err := dockerClient.ContainerList(ctx, mobyClient.ContainerListOptions{All: true, Filters: filters})
	if err != nil {
		slog.DebugContext(ctx, "find arcane container by label: list failed", "label", labelKey, "error", err)
		return ""
	}

	var fallbackID string
	for _, c := range list.Items {
		if v, ok := c.Labels[LabelArcaneUpgrader]; ok && strings.EqualFold(strings.TrimSpace(v), "true") {
			continue
		}
		if match != nil && !match(c.Labels) {
			continue
		}
		if c.State == mobyContainer.StateRunning {
			return c.ID
		}
		fallbackID = cmp.Or(fallbackID, c.ID)
	}

	slog.DebugContext(ctx, "find arcane container by label", "label", labelKey, "candidates", len(list.Items), "selected", fallbackID)
	return fallbackID
}

func InspectCurrentArcaneContainer(ctx context.Context, dockerClient *mobyClient.Client) (*mobyContainer.InspectResponse, error) {
	// Behind a network_mode sidecar, hostname and cgroup resolve the sidecar, so only a labeled hit is trusted (#3544, #3693).
	var unlabeled *mobyContainer.InspectResponse
	if target, err := CurrentContainerInspectTarget(CurrentContainerID, os.Hostname); err == nil && target != "" {
		if inspect, inspectErr := compat.ContainerInspectWithCompatibility(ctx, dockerClient, target, mobyClient.ContainerInspectOptions{}); inspectErr == nil {
			if inspect.Container.Config != nil && labels.IsArcaneContainer(inspect.Container.Config.Labels) {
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
