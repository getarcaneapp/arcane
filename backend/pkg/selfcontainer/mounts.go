package selfcontainer

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"

	mobyMount "github.com/moby/moby/api/types/mount"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/updater/labels"

	"getarcane.dev/arcane/v3/pkg/paths"
)

type (
	HostMount struct {
		Destination string // container-side mount path, e.g. "/app/data/projects/homeassistant"
		Source      string // host-side path, e.g. "/home/user/homeassistant"
	}

	currentMounts struct {
		client *mobyClient.Client
		mounts []HostMount
	}
)

// A running container's mounts never change, so the first successful inspect per client is reused.
var currentMountsCache atomic.Pointer[currentMounts]

func ResolveHostPath(mounts []HostMount, containerPath string) kit.Option[string] {
	cleaned := filepath.Clean(containerPath)

	var (
		bestSource string
		bestRel    string
		bestLen    = -1
	)
	for i := range mounts {
		dest := filepath.Clean(mounts[i].Destination)
		rel, err := filepath.Rel(dest, cleaned)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			continue
		}
		if len(dest) > bestLen {
			bestLen = len(dest)
			bestSource = mounts[i].Source
			bestRel = rel
		}
	}
	if bestLen < 0 {
		return kit.None[string]()
	}

	host := bestSource
	if bestRel != "." {
		host = paths.JoinHostRelativePath(host, bestRel)
	}
	return kit.Some(host)
}

func GetCurrentContainerMounts(ctx context.Context, dockerCli *mobyClient.Client) ([]HostMount, error) {
	if dockerCli == nil {
		return nil, nil
	}
	if cached := currentMountsCache.Load(); cached != nil && cached.client == dockerCli {
		return cached.mounts, nil
	}

	inspect, err := InspectCurrentArcaneContainer(ctx, dockerCli)
	if err != nil {
		return nil, err
	}

	mounts := make([]HostMount, 0, len(inspect.Mounts))
	for i := range inspect.Mounts {
		m := &inspect.Mounts[i]
		if m.Type != mobyMount.TypeBind && m.Type != mobyMount.TypeVolume {
			continue
		}
		if strings.TrimSpace(m.Source) == "" || strings.TrimSpace(m.Destination) == "" {
			continue
		}
		mounts = append(mounts, HostMount{Destination: m.Destination, Source: m.Source})
	}
	slices.SortFunc(mounts, func(a, b HostMount) int {
		return strings.Compare(a.Destination, b.Destination)
	})
	// Unlabeled hits can be a network_mode sidecar fallback, so only a labeled Arcane container is trusted for reuse.
	if inspect.Config != nil && labels.IsArcaneContainer(inspect.Config.Labels) {
		currentMountsCache.Store(&currentMounts{client: dockerCli, mounts: mounts})
	}
	return mounts, nil
}

func GetHostPathForContainerPath(ctx context.Context, dockerCli *mobyClient.Client, containerPath string) (string, error) {
	mounts, err := GetCurrentContainerMounts(ctx, dockerCli)
	if err != nil {
		return "", err
	}

	if host, ok := ResolveHostPath(mounts, containerPath).Get(); ok {
		return host, nil
	}

	return "", nil
}
