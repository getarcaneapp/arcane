package volumes

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"

	ref "github.com/distribution/reference"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker/compat"
	"kit.getarcane.app/semver"

	"getarcane.dev/arcane/v3/pkg/registry"
	"getarcane.dev/arcane/v3/pkg/selfcontainer"
	"getarcane.dev/types/v3"
)

type (
	ToolsImage struct {
		Repository string
		Registry   string
		Version    string
		AlwaysPull bool
	}

	PullImage func(ctx context.Context, image string, progress io.Writer, user types.Actor, credentials []types.ContainerRegistryCredential) error

	HelperHost struct {
		Image       string
		NetworkMode mobyContainer.NetworkMode
		Binds       []string
		Mounts      []mobyMount.Mount
		Keep        bool
	}

	RuntimeImage struct {
		Image      string
		Source     string
		Entrypoint []string
		Command    []string
	}
)

const (
	toolsRepoPath   = "getarcaneapp/tools"
	RusticRepoPath  = "getarcaneapp/rustic"
	ToolsImageLabel = "org.opencontainers.image.source=https://github.com/getarcaneapp/tools"
	ContainerLabel  = "com.getarcaneapp.volume-helper"
	OwnerLabel      = "com.getarcaneapp.volume-helper.owner"
)

var owner atomic.Pointer[string]

func (image ToolsImage) Reference() string {
	return registry.ArcaneRegistryHost(image.Registry) + "/" + cmp.Or(image.Repository, toolsRepoPath) + ":" + cmp.Or(image.Version, "latest")
}

func IsToolsVersion(tag string) bool {
	version, err := semver.ParseStrict(tag)
	return err == nil && version.IsStable() && version.Metadata() == "" && tag == version.String()
}

func IsRusticVersion(tag string) bool {
	version, ok := strings.CutPrefix(tag, "v")
	return ok && IsToolsVersion(version)
}

func IsToolsImage(tag string) bool {
	name, err := ref.ParseNormalizedNamed(tag)
	return err == nil && (ref.Path(name) == toolsRepoPath || ref.Path(name) == RusticRepoPath) && (ref.Domain(name) == registry.GHCRRegistryHost || ref.Domain(name) == registry.DefaultRegistryDomain)
}

func SetOwner(instanceID string) {
	owner.Store(&instanceID)
}

func Labels() map[string]string {
	labels := map[string]string{
		selfcontainer.InternalResourceLabel: "true",
		ContainerLabel:                      "true",
	}
	if instanceID := kit.FromPtr(owner.Load()); instanceID != "" {
		labels[OwnerLabel] = instanceID
	}
	return labels
}

func IsOwned(labels map[string]string) bool {
	instanceID := labels[OwnerLabel]
	return instanceID == "" || instanceID == kit.FromPtr(owner.Load())
}

func RemoveOptions() mobyClient.ContainerRemoveOptions {
	return mobyClient.ContainerRemoveOptions{
		Force:         true,
		RemoveVolumes: true,
	}
}

func IsHelperContainer(c mobyContainer.Summary) bool {
	if internal, _ := kit.ParseBool(c.Labels[selfcontainer.InternalResourceLabel]); !internal {
		return false
	}
	if strings.EqualFold(c.Labels[ContainerLabel], "true") {
		return true
	}
	command := strings.ToLower(c.Command)
	return strings.Contains(command, "sleep") && strings.Contains(command, "infinity") && slices.ContainsFunc(c.Mounts, func(mounted mobyContainer.MountPoint) bool {
		return mounted.Destination == "/volume"
	})
}

func ListRunningContainers(ctx context.Context, dockerClient *mobyClient.Client) ([]mobyContainer.Summary, error) {
	running, err := dockerClient.ContainerList(ctx, mobyClient.ContainerListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list containers: %w", err)
	}
	return slices.DeleteFunc(running.Items, IsHelperContainer), nil
}

func HostConfig(host HelperHost) *mobyContainer.HostConfig {
	var tmpfs map[string]string
	if runtime.GOOS == "linux" {
		if named, err := ref.ParseNormalizedNamed(strings.TrimSpace(host.Image)); err != nil || ref.Path(named) != toolsRepoPath {
			tmpfs = map[string]string{
				"/app/data": "rw,noexec,nosuid,nodev",
			}
		}
	}

	var binds []string
	for _, bind := range host.Binds {
		source, target, _ := strings.Cut(bind, ":")
		binds = append(binds, source+":"+ContainerPath(target))
	}

	return &mobyContainer.HostConfig{
		Binds:       binds,
		Mounts:      ContainerMounts(host.Mounts),
		AutoRemove:  !host.Keep,
		NetworkMode: host.NetworkMode,
		Tmpfs:       tmpfs,
		Isolation:   kit.Ternary(runtime.GOOS == "windows", mobyContainer.IsolationProcess, mobyContainer.IsolationEmpty),
	}
}

func ResolveHelperImage(ctx context.Context, dockerClient *mobyClient.Client, tools ToolsImage, pull PullImage) (string, error) {
	toolsImage := tools.Reference()
	if !tools.AlwaysPull {
		if _, err := dockerClient.ImageInspect(ctx, toolsImage); err == nil {
			slog.InfoContext(ctx, "helper image strategy selected", "strategy", "tools-local", "image", toolsImage)
			return toolsImage, nil
		}
	}

	pullErr := pull(ctx, toolsImage, io.Discard, types.SystemUser, nil)
	if pullErr == nil {
		slog.InfoContext(ctx, "helper image strategy selected", "strategy", "tools-pulled", "image", toolsImage)
		return toolsImage, nil
	}
	slog.WarnContext(ctx, "failed to pull tools helper image, attempting arcane fallback", "error", pullErr.Error())

	if fallback, ok := ResolveArcaneRuntimeImage(ctx, dockerClient).Get(); ok && strings.TrimSpace(fallback.Image) != "" {
		slog.InfoContext(ctx, "helper image strategy selected", "strategy", "arcane-fallback", "source", fallback.Source, "image", fallback.Image)
		return fallback.Image, nil
	}

	return "", fmt.Errorf("failed to resolve helper image: tools image unavailable and arcane fallback not found: %w", pullErr)
}

func ResolveArcaneRuntimeImage(ctx context.Context, dockerClient *mobyClient.Client) kit.Option[RuntimeImage] {
	hostname, _ := os.Hostname()
	if hostname != "" {
		if inspect,
			err := compat.ContainerInspectWithCompatibility(ctx,
			dockerClient,
			hostname,
			mobyClient.ContainerInspectOptions{}); err == nil && inspect.Container.Config != nil && strings.TrimSpace(inspect.Container.Config.Image) != "" {
			return kit.Some(buildRuntimeImage(inspect.Container.Config.Image, inspect.Container.Config.Entrypoint, inspect.Container.Config.Cmd, "hostname"))
		}
	}

	for _, label := range []string{"com.getarcaneapp.arcane=true", "com.getarcaneapp.arcane.agent=true"} {
		containers, err := dockerClient.ContainerList(ctx, mobyClient.ContainerListOptions{
			Filters: mobyClient.Filters{}.Add("label", label),
			All:     true,
		})
		if err != nil || len(containers.Items) == 0 {
			continue
		}

		if resolved, ok := resolveRuntimeImageFromContainers(ctx, dockerClient, containers.Items, label, true).Get(); ok {
			return kit.Some(resolved)
		}
		if resolved, ok := resolveRuntimeImageFromContainers(ctx, dockerClient, containers.Items, label, false).Get(); ok {
			return kit.Some(resolved)
		}
	}

	return kit.None[RuntimeImage]()
}

func resolveRuntimeImageFromContainers(ctx context.Context, dockerClient *mobyClient.Client, containers []mobyContainer.Summary, label string, runningOnly bool) kit.Option[RuntimeImage] {
	source := kit.Ternary(strings.Contains(label, ".agent="), "arcane-agent-label", "arcane-label")

	for _, c := range containers {
		if runningOnly && c.State != mobyContainer.StateRunning {
			continue
		}
		if !runningOnly && c.State == mobyContainer.StateRunning {
			continue
		}
		inspect, err := compat.ContainerInspectWithCompatibility(ctx, dockerClient, c.ID, mobyClient.ContainerInspectOptions{})
		if err == nil && inspect.Container.Config != nil && strings.TrimSpace(inspect.Container.Config.Image) != "" {
			return kit.Some(buildRuntimeImage(inspect.Container.Config.Image, inspect.Container.Config.Entrypoint, inspect.Container.Config.Cmd, source))
		}
		if strings.TrimSpace(c.Image) != "" {
			return kit.Some(buildRuntimeImage(c.Image, nil, nil, source))
		}
	}

	return kit.None[RuntimeImage]()
}

func buildRuntimeImage(image string, entrypoint, command []string, source string) RuntimeImage {
	return RuntimeImage{
		Image:      strings.TrimSpace(image),
		Entrypoint: append([]string(nil), entrypoint...),
		Command:    append([]string(nil), command...),
		Source:     source,
	}
}
