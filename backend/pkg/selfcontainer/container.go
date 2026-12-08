package selfcontainer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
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

// ResolveNetworkModeForEndpoints aligns HostConfig.NetworkMode with the
// container's attached EndpointsConfig. Special modes (host, none, container)
// and empty endpoint maps are preserved; stale or alias modes ("default", a
// network ID, or a disconnected network) resolve to an attached endpoint name.
func ResolveNetworkModeForEndpoints(mode mobyContainer.NetworkMode, endpoints map[string]*mobyNetwork.EndpointSettings) mobyContainer.NetworkMode {
	if len(endpoints) == 0 {
		return mode
	}

	trimmed := mobyContainer.NetworkMode(strings.TrimSpace(string(mode)))
	if trimmed.IsHost() || trimmed.IsNone() || trimmed.IsContainer() {
		return mode
	}

	if _, ok := endpoints[string(trimmed)]; ok {
		return trimmed
	}

	if trimmed.IsDefault() {
		if _, ok := endpoints[mobyNetwork.NetworkBridge]; ok {
			return mobyContainer.NetworkMode(mobyNetwork.NetworkBridge)
		}
	}

	names := slices.Sorted(maps.Keys(endpoints))
	if trimmed != "" {
		if matched, ok := matchEndpointByNetworkID(string(trimmed), names, endpoints); ok {
			return mobyContainer.NetworkMode(matched)
		}
	}

	return mobyContainer.NetworkMode(names[0])
}

func matchEndpointByNetworkID(mode string, names []string, endpoints map[string]*mobyNetwork.EndpointSettings) (string, bool) {
	lowerMode := strings.ToLower(mode)
	hexPrefix := isHexIDPrefix(lowerMode)

	var prefixMatch string
	prefixMatches := 0
	for _, name := range names {
		networkID := strings.ToLower(strings.TrimSpace(kit.FromPtr(endpoints[name]).NetworkID))
		if networkID == "" {
			continue
		}
		if networkID == lowerMode {
			return name, true
		}
		if hexPrefix && strings.HasPrefix(networkID, lowerMode) {
			prefixMatch = name
			prefixMatches++
		}
	}

	if prefixMatches == 1 {
		return prefixMatch, true
	}

	return "", false
}

func isHexIDPrefix(s string) bool {
	if len(s) < 12 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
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

func RunningInContainer() bool {
	return runningInContainer(os.Getenv, func(path string) bool {
		_, err := os.Stat(path)
		return err == nil
	}, cgroup.CurrentContainerID)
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
	if target, err := CurrentContainerInspectTarget(cgroup.CurrentContainerID, os.Hostname); err == nil && target != "" {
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
