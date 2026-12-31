package version

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/distribution/reference"

	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/cache"
	"kit.getarcane.app/docker/compat"
	"kit.getarcane.app/docker/streams/agg"
	"kit.getarcane.app/semver"
	"kit.getarcane.app/sys/cgroup"
	"kit.getarcane.app/updater/labels"

	"getarcane.dev/arcane/v3/buildables"
	apnsInternal "getarcane.dev/arcane/v3/internal/apns"
	"getarcane.dev/arcane/v3/internal/config"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	imageupdateInternal "getarcane.dev/arcane/v3/internal/imageupdate"
	registryInternal "getarcane.dev/arcane/v3/internal/registry"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/registry"
	"getarcane.dev/arcane/v3/pkg/selfcontainer"
	"getarcane.dev/types/v3"
)

type (
	latestRelease struct {
		TagName     string
		Body        string
		PublishedAt string
	}

	nextImage struct {
		Version  string
		Revision string
	}

	currentImageInfo struct {
		Tag            string
		Digest         string
		ImageRef       string
		ImageID        string
		SwarmServiceID string
		DigestPinned   bool
	}

	VersionService struct {
		httpClient               *http.Client
		cache                    *cache.Cache[struct{}, latestRelease]
		commitNotesCache         *cache.Cache[string, string]
		containerRegistryService *registryInternal.ContainerRegistryService
		dockerService            *dockerInternal.DockerClientService
		eventService             *eventInternal.EventService
		imageUpdateService       *imageupdateInternal.ImageUpdateService
		settingsService          *settingsInternal.SettingsService
		streamHub                *agg.Hub[types.VersionStreamEvent]
		currentImage             *cache.Cache[struct{}, currentImageInfo]
		signInProvider           *atomic.Pointer[string]
		version                  string
		revision                 string
	}

	VersionServiceParams struct {
		SignInProvider           *atomic.Pointer[string]
		HTTPClient               *http.Client
		ContainerRegistryService *registryInternal.ContainerRegistryService
		DockerService            *dockerInternal.DockerClientService
		EventService             *eventInternal.EventService
		ImageUpdateService       *imageupdateInternal.ImageUpdateService
		SettingsService          *settingsInternal.SettingsService
		AppVersion               string
		Revision                 string
	}
)

const (
	versionStreamPollInterval = 5 * time.Minute
	versionTTL                = 3 * time.Hour
	versionCheckURL           = "https://api.github.com/repos/getarcaneapp/arcane/releases/latest"
	commitNotesTTL            = 24 * time.Hour
	defaultRequestTimeout     = 15 * time.Second
)

func NewVersionService(p VersionServiceParams) *VersionService {
	var service *VersionService
	service = &VersionService{
		signInProvider: cmp.Or(p.SignInProvider, new(atomic.Pointer[string])),
		httpClient:     cmp.Or(p.HTTPClient, http.DefaultClient),
		cache: &cache.Cache[struct{}, latestRelease]{
			Load: func(struct{}) (latestRelease, bool, error) {
				ctx, cancel := context.WithTimeout(context.Background(), defaultRequestTimeout) //nolint:forbidigo // Cache revalidation runs independently of request cancellation.
				defer cancel()
				release, err := service.fetchLatestRelease(ctx)
				if err != nil {
					slog.WarnContext(ctx, "Failed to fetch latest Arcane release; skipping update checks until the cache expires", "error", err)
					return latestRelease{}, true, nil
				}
				return release, true, nil
			},
			Revalidate: func(struct{}) (latestRelease, bool, error) {
				ctx, cancel := context.WithTimeout(context.Background(), defaultRequestTimeout) //nolint:forbidigo // Cache revalidation runs independently of request cancellation.
				defer cancel()
				release, err := service.fetchLatestRelease(ctx)
				if err != nil {
					return latestRelease{}, false, err
				}
				return release, true, nil
			},
			Capacity:        1,
			TTL:             versionTTL,
			RevalidateAfter: 24 * time.Hour,
		},
		version:                  p.AppVersion,
		revision:                 p.Revision,
		containerRegistryService: p.ContainerRegistryService,
		dockerService:            p.DockerService,
		eventService:             p.EventService,
		imageUpdateService:       p.ImageUpdateService,
		settingsService:          p.SettingsService,
		streamHub:                &agg.Hub[types.VersionStreamEvent]{},
		currentImage: &cache.Cache[struct{}, currentImageInfo]{
			Capacity: 1,
		},
		commitNotesCache: &cache.Cache[string, string]{
			Capacity: 16,
			TTL:      commitNotesTTL,
		},
	}
	return service
}

func (s *VersionService) getLatestRelease(ctx context.Context) (latestRelease, error) {
	type lookup struct {
		err     error
		release latestRelease
		found   bool
	}
	result := make(chan lookup, 1)
	go func() {
		release, found, err := s.cache.Get(struct{}{})
		result <- lookup{
			release: release,
			found:   found,
			err:     err,
		}
	}()

	select {
	case <-ctx.Done():
		return latestRelease{}, fmt.Errorf("wait for latest release: %w", ctx.Err())
	case res := <-result:
		if res.err != nil {
			return latestRelease{}, res.err
		}
		if !res.found {
			return latestRelease{}, errors.New("latest release cache loader returned no release")
		}
		return res.release, nil
	}
}

func (s *VersionService) fetchLatestRelease(ctx context.Context) (latestRelease, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, versionCheckURL, http.NoBody)
	if err != nil {
		return latestRelease{}, fmt.Errorf("create GitHub request: %w", err)
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return latestRelease{}, fmt.Errorf("get latest release: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return latestRelease{}, fmt.Errorf("GitHub API returned status %d", resp.StatusCode)
	}

	var payload struct {
		TagName     string `json:"tag_name"`
		Body        string `json:"body"`
		PublishedAt string `json:"published_at"`
	}
	if unmarshalReadErr := json.UnmarshalRead(resp.Body, &payload); unmarshalReadErr != nil {
		return latestRelease{}, fmt.Errorf("decode payload: %w", unmarshalReadErr)
	}
	if payload.TagName == "" {
		return latestRelease{}, errors.New("GitHub API returned empty tag name")
	}

	return latestRelease{
		TagName:     payload.TagName,
		Body:        payload.Body,
		PublishedAt: payload.PublishedAt,
	}, nil
}

func (s *VersionService) GetLatestVersion(ctx context.Context) (string, error) {
	rel, err := s.getLatestRelease(ctx)
	if err != nil {
		return "", err
	}
	return rel.TagName, nil
}

func (s *VersionService) IsNewer(latest, current string) bool {
	latest = s.normalizeVersion(latest)
	current = s.normalizeVersion(current)

	return semver.Compare(latest, current) > 0
}

func (s *VersionService) normalizeVersion(ver string) string {
	ver = strings.TrimSpace(ver)
	if ver == "" {
		return "v0.0.0"
	}
	trimmed := strings.TrimPrefix(ver, "v")
	if trimmed == "" || trimmed[0] < '0' || trimmed[0] > '9' {
		return ver
	}
	ver = kit.EnsurePrefix(ver, "v")
	if !semver.IsValid(ver) {
		if idx := strings.IndexAny(ver, "-+"); idx > 0 {
			ver = ver[:idx]
		}
		parts := strings.Split(strings.TrimPrefix(ver, "v"), ".")
		for len(parts) < 3 {
			parts = append(parts, "0")
		}
		ver = "v" + strings.Join(parts[:3], ".")
	}
	return ver
}

func (s *VersionService) ReleaseURL(localVersion string) string {
	if strings.TrimSpace(localVersion) == "" {
		return "https://github.com/getarcaneapp/arcane/releases/latest"
	}

	return "https://github.com/getarcaneapp/arcane/releases/tag/" + kit.EnsurePrefix(localVersion, "v")
}

func (s *VersionService) GetVersionInformation(ctx context.Context, currentVersion string) (*types.VersionCheck, error) {
	cur := s.normalizeVersion(cmp.Or(currentVersion, s.version))

	latest, err := func() (string, error) {
		if !s.settingsService.GetBoolSetting(ctx, "updateCheckEnabled") {
			return "", nil
		}
		return s.GetLatestVersion(ctx)
	}()
	// Skip when latest is semver-older than current (e.g. a prerelease build
	// asking the stable release feed) — a downgrade is not a newest version.
	newest := kit.Ternary(err == nil && latest != "" && !s.IsNewer(cur, latest), latest, "")
	return &types.VersionCheck{
		CurrentVersion:  cur,
		NewestVersion:   newest,
		UpdateAvailable: newest != "" && s.IsNewer(newest, cur),
		ReleaseURL:      s.ReleaseURL(newest),
	}, err
}

func (s *VersionService) isChannelBuild(currentTag string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(s.version)), "-next.") ||
		strings.Contains(strings.ToLower(strings.TrimSpace(s.version)), "-beta.") ||
		strings.TrimSpace(currentTag) == "next" ||
		strings.HasSuffix(strings.TrimSpace(currentTag), "-beta")
}

func (s *VersionService) resolveNextImage(ctx context.Context, imageRef, tag, newestDigest string) nextImage {
	newestDigest, tag = strings.TrimSpace(newestDigest), strings.TrimSpace(tag)
	if strings.TrimSpace(imageRef) == "" || (newestDigest == "" && tag == "") {
		return nextImage{}
	}

	lookupRef := kit.Ternary(newestDigest != "", imageRef+"@"+newestDigest, imageRef+":"+tag)

	cfg, err := s.containerRegistryService.ImageConfig(ctx, lookupRef, registryInternal.ImageConfigOptions{})
	if err != nil {
		slog.WarnContext(ctx, "Failed to resolve next-channel image config", "imageRef", lookupRef, "error", err)
		return nextImage{}
	}
	if strings.TrimSpace(cfg.Config.Labels[registryInternal.OCIImageVersionLabel]) == "" {
		slog.WarnContext(ctx, "Next-channel image has no version label", "imageRef", lookupRef)
		return nextImage{}
	}

	normalized := s.normalizeVersion(cfg.Config.Labels[registryInternal.OCIImageVersionLabel])
	if !semver.IsValid(normalized) {
		slog.WarnContext(ctx, "Next-channel image version label is not valid semver", "imageRef", lookupRef, "label", cfg.Config.Labels[registryInternal.OCIImageVersionLabel])
	}
	return nextImage{
		Version:  kit.Ternary(semver.IsValid(normalized), normalized, ""),
		Revision: strings.TrimSpace(cfg.Config.Labels[registryInternal.OCIImageRevisionLabel]),
	}
}

func (s *VersionService) updateCheckImageRef(currentImageRef string) string {
	target := strings.TrimSpace(s.settingsService.GetSettingsConfig().UpdateCheckRegistry.Value)
	if target == "" || target == "auto" {
		return currentImageRef
	}

	named, err := reference.ParseNormalizedNamed(strings.TrimSpace(currentImageRef))
	if err != nil || !strings.HasPrefix(reference.Path(named), "getarcaneapp/") {
		return currentImageRef
	}

	host := registry.ArcaneImageRegistryHost(target)
	repoPath := reference.Path(named)
	// Docker Hub and ECR Public publish the images under the manager and agent names only
	if host == registry.DefaultRegistryDomain || host == registry.ECRPublicRegistryHost {
		switch repoPath {
		case "getarcaneapp/arcane":
			repoPath = "getarcaneapp/manager"
		case "getarcaneapp/arcane-headless":
			repoPath = "getarcaneapp/agent"
		}
	}
	return kit.Ternary(host == reference.Domain(named) && repoPath == reference.Path(named), currentImageRef, host+"/"+repoPath)
}

func (s *VersionService) GetAppVersionInfo(ctx context.Context, releaseNotes bool) *types.VersionInfo {
	isSemver := semver.IsValid(strings.TrimSpace(s.version))
	ver := s.normalizeVersion(s.version)
	// Semver versions (including prereleases like 2.4.0-next.1) display as v<version>.
	displayVersion := strings.TrimPrefix(strings.TrimSpace(s.version), "v")

	current := s.detectCurrentImageInfo(ctx)

	// Update fields stay empty when update checks are disabled.
	update := func() types.VersionInfo {
		if !s.settingsService.GetBoolSetting(ctx, "updateCheckEnabled") {
			return types.VersionInfo{}
		}
		checkImageRef := s.updateCheckImageRef(current.ImageRef)
		digestUpdateAvailable, latestDigest := s.storedOrDigestBasedUpdate(ctx, current, checkImageRef)

		switch {
		case isSemver && s.isChannelBuild(current.Tag):
			next := s.resolveNextImage(ctx, checkImageRef, current.Tag, latestDigest)
			info := types.VersionInfo{
				NewestDigest:    latestDigest,
				NewestVersion:   kit.Ternary(next.Version != "" && semver.Compare(next.Version, ver) >= 0, next.Version, ""),
				UpdateAvailable: digestUpdateAvailable || (next.Version != "" && s.IsNewer(next.Version, ver)),
			}
			if !commitSHAPattern.MatchString(strings.ToLower(strings.TrimSpace(s.revision))) ||
				!commitSHAPattern.MatchString(strings.ToLower(strings.TrimSpace(next.Revision))) ||
				strings.EqualFold(s.revision, next.Revision) {
				return info
			}
			return types.VersionInfo{
				NewestDigest:    info.NewestDigest,
				NewestVersion:   info.NewestVersion,
				UpdateAvailable: info.UpdateAvailable,
				ReleaseURL:      (repoURL + "/compare/" + s.revision + "..." + next.Revision),
				ReleaseNotes:    s.commitNotes(ctx, s.revision, next.Revision),
			}
		case isSemver:
			// Never surface a release older than the running version as the target.
			rel, err := s.getLatestRelease(ctx)
			if err != nil || rel.TagName == "" || s.IsNewer(ver, rel.TagName) {
				return types.VersionInfo{NewestDigest: latestDigest}
			}
			return types.VersionInfo{
				NewestDigest:    latestDigest,
				NewestVersion:   rel.TagName,
				UpdateAvailable: s.IsNewer(rel.TagName, ver),
				ReleaseURL:      s.ReleaseURL(rel.TagName),
				ReleaseNotes:    rel.Body,
				ReleasedAt:      rel.PublishedAt,
			}
		}

		// Best-effort: pull release notes for non-semver track too, so the modal can preview
		// the latest tagged release even when the running build is digest-tracking.
		rel, err := s.getLatestRelease(ctx)
		if err != nil || rel.TagName == "" {
			return types.VersionInfo{NewestDigest: latestDigest, UpdateAvailable: digestUpdateAvailable}
		}
		return types.VersionInfo{
			NewestDigest:    latestDigest,
			UpdateAvailable: digestUpdateAvailable,
			ReleaseURL:      s.ReleaseURL(rel.TagName),
			ReleaseNotes:    rel.Body,
			ReleasedAt:      rel.PublishedAt,
		}
	}()

	legacy := kit.Unique(kit.TrimNonEmpty(strings.Split(strings.ToLower(buildables.EnabledFeatures), ",")))
	return &types.VersionInfo{
		CurrentVersion:   ver,
		CurrentTag:       current.Tag,
		CurrentDigest:    current.Digest,
		DigestPinned:     current.DigestPinned,
		SwarmServiceID:   current.SwarmServiceID,
		DisplayVersion:   kit.Ternary(isSemver, "v"+displayVersion, displayVersion),
		Revision:         s.revision,
		ShortRevision:    config.ShortRevision(),
		GoVersion:        runtime.Version(),
		NodeVersion:      config.NodeVersion,
		SvelteKitVersion: config.SvelteKitVersion,
		EnabledFeatures:  kit.Unique(append(legacy, apnsInternal.FeatureName)),
		SignInProvider:   kit.FromPtr(s.signInProvider.Load()),
		Buildables:       legacy,
		BuildTime:        config.BuildTime,
		IsSemverVersion:  isSemver,
		IsStableVersion:  semver.IsStable(strings.TrimSpace(s.version)),
		NewestVersion:    update.NewestVersion,
		NewestDigest:     update.NewestDigest,
		UpdateAvailable:  update.UpdateAvailable,
		ReleaseURL:       update.ReleaseURL,
		ReleaseNotes:     kit.Ternary(releaseNotes, update.ReleaseNotes, ""),
		ReleasedAt:       update.ReleasedAt,
	}
}

// storedOrDigestBasedUpdate uses the stored poller row only when the check targets the running, unpinned reference.
func (s *VersionService) storedOrDigestBasedUpdate(ctx context.Context, current currentImageInfo, checkImageRef string) (bool, string) {
	if strings.TrimSpace(current.ImageID) != "" && checkImageRef == current.ImageRef && !current.DigestPinned {
		record, found, err := s.imageUpdateService.StoredUpdateByImageID(ctx, current.ImageID)
		if err != nil {
			slog.WarnContext(ctx, "Failed to read stored Arcane image update state", "imageId", current.ImageID, "error", err)
		} else if found {
			return record.HasUpdate, kit.FromPtr(record.LatestDigest)
		}
	}

	if current.Tag == "" || current.Digest == "" || checkImageRef == "" {
		return false, ""
	}

	latestDigest, err := s.containerRegistryService.ImageDigest(ctx, checkImageRef+":"+current.Tag)
	if err != nil {
		slog.WarnContext(ctx, "Failed to fetch latest digest for tag", "tag", current.Tag, "error", err)
		return false, ""
	}

	updateAvailable := current.Digest != latestDigest && latestDigest != ""
	if updateAvailable {
		slog.InfoContext(ctx, "Digest-based update available", "tag", current.Tag, "currentDigest", current.Digest, "latestDigest", latestDigest)
	}
	return updateAvailable, latestDigest
}

func (s *VersionService) detectCurrentImageInfo(ctx context.Context) (detected currentImageInfo) {
	if !selfcontainer.RunningInContainer() {
		return currentImageInfo{}
	}
	if cached, found, _ := s.currentImage.Get(struct{}{}); found {
		return cached
	}
	defer func() {
		if ctx.Err() != nil {
			return
		}
		if detected.Digest != "" {
			s.currentImage.Set(cache.Entry[struct{}, currentImageInfo]{
				Key:   struct{}{},
				Value: detected,
			})
		} else {
			s.currentImage.Set(cache.Entry[struct{}, currentImageInfo]{
				Key:   struct{}{},
				Value: detected,
				TTL:   time.Minute,
			})
		}
	}()

	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		slog.DebugContext(ctx, "detectCurrentImageInfo: failed to get docker client", "error", err)
		return currentImageInfo{}
	}

	containerId, err := cgroup.CurrentContainerID()
	if err != nil {
		// Fall back to the Arcane label when cgroup/hostname detection fails.
		slog.DebugContext(ctx, "detectCurrentImageInfo: cgroup detection failed, trying label fallback", "error", err)
		containerId = selfcontainer.FindArcaneContainerIDByLabel(ctx, dockerClient)
	}
	if containerId == "" {
		slog.DebugContext(ctx, "detectCurrentImageInfo: could not detect container ID")
		return currentImageInfo{}
	}
	slog.DebugContext(ctx, "detectCurrentImageInfo: detected container", "containerId", containerId)

	inspectResult, err := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.ContainerInspectResult, error) {
		return compat.ContainerInspectWithCompatibility(ctx, cli, containerId, mobyClient.ContainerInspectOptions{})
	})
	if err != nil {
		slog.DebugContext(ctx, "detectCurrentImageInfo: failed to inspect container", "containerId", containerId, "error", err)
		return currentImageInfo{}
	}
	containerConfig := kit.FromPtr(inspectResult.Container.Config)
	configImage := containerConfig.Image
	swarmServiceID, _ := labels.Lookup(containerConfig.Labels, labels.LabelSwarmServiceID)

	// The tag comes from the user-specified config image; the repository falls back to it too.
	tag, imageRef := "latest", configImage
	named, parseErr := reference.ParseNormalizedNamed(configImage)
	if parseErr == nil {
		imageRef = named.Name()
		if tagged, ok := named.(reference.Tagged); ok {
			tag = tagged.Tag()
		}
	}
	_, digestPinned := named.(reference.Digested)
	base := currentImageInfo{
		Tag:            tag,
		ImageRef:       imageRef,
		ImageID:        inspectResult.Container.Image,
		SwarmServiceID: swarmServiceID,
		DigestPinned:   digestPinned,
	}

	if base.ImageID == "" {
		return base
	}
	imageInspect, err := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.ImageInspectResult, error) {
		return cli.ImageInspect(ctx, base.ImageID)
	})
	if err != nil {
		return base
	}
	for _, repoDigest := range imageInspect.RepoDigests {
		repoNamed, repoParseErr := reference.ParseNormalizedNamed(repoDigest)
		if repoParseErr != nil {
			continue
		}
		if digested, ok := repoNamed.(reference.Digested); ok {
			return currentImageInfo{
				Tag:            base.Tag,
				Digest:         string(digested.Digest()),
				ImageRef:       repoNamed.Name(),
				ImageID:        base.ImageID,
				SwarmServiceID: base.SwarmServiceID,
				DigestPinned:   base.DigestPinned,
			}
		}
	}
	return base
}

func (s *VersionService) RunStreamProducer(ctx context.Context, events chan<- types.VersionStreamEvent) {
	s.streamHub.Subscribe(ctx, "local",
		func(runCtx context.Context, publish func(types.VersionStreamEvent)) {
			var last *types.VersionInfo
			poll := func() {
				info := s.GetAppVersionInfo(runCtx, false)
				if runCtx.Err() != nil {
					return
				}
				if last != nil {
					if last.UpdateAvailable == info.UpdateAvailable &&
						last.NewestVersion == info.NewestVersion &&
						last.NewestDigest == info.NewestDigest &&
						last.CurrentTag == info.CurrentTag &&
						last.CurrentDigest == info.CurrentDigest &&
						last.DigestPinned == info.DigestPinned &&
						last.ReleaseURL == info.ReleaseURL &&
						last.ReleasedAt == info.ReleasedAt {
						return
					}
				}
				last = info
				publish(types.VersionStreamEvent{Type: "snapshot", Info: info, Timestamp: time.Now()})
			}

			imageUpdated := make(chan struct{}, 1)
			var lastImageUpdate atomic.Uint64
			lastImageUpdate.Store(s.eventService.EnvironmentChanges("0").Kinds["image_update"])
			unsubscribe := s.eventService.Changes.Subscribe(func(changes types.EnvironmentChanges) {
				if changes.EnvironmentID != "0" || lastImageUpdate.Swap(changes.Kinds["image_update"]) == changes.Kinds["image_update"] {
					return
				}
				select {
				case imageUpdated <- struct{}{}:
				default:
				}
			})
			defer unsubscribe()

			poll()

			ticker := time.NewTicker(versionStreamPollInterval)
			defer ticker.Stop()

			for {
				select {
				case <-runCtx.Done():
					return
				case <-ticker.C:
					poll()
				case <-imageUpdated:
					poll()
				}
			}
		},
		func(event types.VersionStreamEvent) bool {
			return agg.Send(ctx, events, event)
		})
}
