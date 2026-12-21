package build

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	"go.uber.org/fx"
	"gorm.io/gorm"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"
	"kit.getarcane.app/builds/api"
	"kit.getarcane.app/builds/pkg/contextsource"
	"kit.getarcane.app/cache"
	"kit.getarcane.app/capture"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/docker"
	gitkit "kit.getarcane.app/git"
	"kit.getarcane.app/updater"
	"kit.getarcane.app/updater/refs"

	"getarcane.dev/arcane/v3/internal/build/children/workspace"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	gitrepoInternal "getarcane.dev/arcane/v3/internal/gitrepo"
	"getarcane.dev/arcane/v3/internal/middleware"
	registryInternal "getarcane.dev/arcane/v3/internal/registry"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	vulnerabilityInternal "getarcane.dev/arcane/v3/internal/vulnerability"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/gitutil"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/imageref"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

type (
	BuildService struct {
		db              *database.DB
		settings        *settingsInternal.SettingsService
		dockerService   *dockerInternal.DockerClientService
		registryService *registryInternal.ContainerRegistryService
		gitRepository   *gitrepoInternal.GitRepositoryService
		eventService    *eventInternal.EventService
		workspace       *workspace.Service
		builder         api.Builder
		gitProbeFn      func(context.Context, string, git.AuthConfig) error
		gitCloneFn      func(context.Context, string, string, git.AuthConfig) (string, error)
		gitCleanupFn    func(string) error
		vulnerabilities *vulnerabilityInternal.VulnerabilityService
		// gated remembers the limits and scan settings each image passed the update gate under.
		gated *cache.Cache[string, string]
		// sourceRebuilds serializes source rebuilds per image tag they check or move.
		sourceRebuilds concurrency.KeyedMutex
	}

	BuildServiceParams struct {
		fx.In

		DB                   *database.DB
		LocalSettings        *settingsInternal.SettingsService
		DockerService        *dockerInternal.DockerClientService
		RegistryService      *registryInternal.ContainerRegistryService
		GitRepository        *gitrepoInternal.GitRepositoryService
		EventService         *eventInternal.EventService
		VulnerabilityService *vulnerabilityInternal.VulnerabilityService
	}

	SourceRebuildOptions struct {
		RecordSource func(context.Context, string, mobyClient.ImageInspectResult, SourceCheck)
		Progress     io.Writer
		User         *types.Actor
		// ScanCurrent gates an already-current image whatever its containers run, for callers
		// that know they move older containers onto it.
		ScanCurrent bool
	}

	sourceBuildCacheKey struct{}

	sourceBuild struct {
		source *contextsource.GitBuildContextSource
		tags   []string
	}

	SourceCheck struct {
		Current   string
		Latest    string
		Tracked   bool
		HasUpdate bool
	}
)

const (
	buildHistoryOutputLimitBytes = 2 * 1024 * 1024
	deleteBuildsBatchSize        = 500
	gatedImagesCapacity          = 256
	// gatedImageTTL covers an update handing its gated image on without trusting an old scan.
	gatedImageTTL = time.Hour
)

func NewBuildService(p BuildServiceParams) (*BuildService, error) {
	svc := &BuildService{
		db:              p.DB,
		settings:        p.LocalSettings,
		dockerService:   p.DockerService,
		registryService: p.RegistryService,
		gitRepository:   p.GitRepository,
		eventService:    p.EventService,
		gitProbeFn:      p.GitRepository.ProbeRemote,
		gitCloneFn:      p.GitRepository.CloneRef,
		gitCleanupFn:    os.RemoveAll,
		vulnerabilities: p.VulnerabilityService,
		gated:           &cache.Cache[string, string]{Capacity: gatedImagesCapacity, TTL: gatedImageTTL},
		workspace:       workspace.NewService(p.LocalSettings),
	}

	// registry.ContainerRegistryService already implements api.RegistryAuthProvider,
	// so the builder consumes it directly instead of through forwarding methods on BuildService.
	builder, err := api.NewService(api.Config{
		SettingsProvider:     svc,
		DockerClientProvider: p.DockerService,
		RegistryAuthProvider: p.RegistryService,
	})
	if err != nil {
		return nil, fmt.Errorf("create builder: %w", err)
	}
	svc.builder = builder

	return svc, nil
}

func (s *BuildService) BuildSettings() api.BuildSettings {
	localSettings := s.settings.GetSettingsConfig()
	return api.BuildSettings{
		DepotProjectID:   localSettings.DepotProjectId.Value,
		DepotToken:       localSettings.DepotToken.Value,
		BuildProvider:    localSettings.BuildProvider.Value,
		BuildTimeoutSecs: localSettings.BuildTimeout.AsInt(),
	}
}

func (
	s *BuildService,
) BuildImage(
	ctx context.Context,
	environmentID string,
	req types.BuildRequest,
	progressWriter io.Writer,
	serviceName string,
	user *types.Actor,
) (
	*api.BuildResult,
	error,
) {
	permissions, _ := middleware.PermissionsFromContext(ctx)
	for _, perm := range authz.BuildPushConditions.Required("push", strconv.FormatBool(req.Push)) {
		if !permissions.Allows(perm, environmentID) {
			return nil, common.Classify(common.ErrForbidden, errors.New("permission denied: "+perm))
		}
	}

	// The builder emits raw docker-CLI text. The log capture stores it verbatim
	// for build history; the progress writer gets it framed as {"log":...} lines.
	logCapture := capture.New(buildHistoryOutputLimitBytes)
	writer := io.Writer(logCapture)
	var logWriter io.WriteCloser
	if progressWriter != nil {
		logWriter = docker.NewLogLineWriter(progressWriter)
		writer = io.MultiWriter(logWriter, logCapture)
	}

	buildRecordID := ""
	if strings.TrimSpace(environmentID) != "" {
		if record, err := s.createBuildRecord(ctx, environmentID, req, user); err != nil {
			slog.WarnContext(ctx, "failed to create build history record", "error", err)
		} else {
			buildRecordID = record.ID
		}
	}

	startedAt := time.Now()
	cleanupResolvedContext := func() error { return nil }
	defer func() {
		if cleanupErr := cleanupResolvedContext(); cleanupErr != nil {
			slog.WarnContext(ctx, "failed to cleanup temporary git build context", "error", cleanupErr)
		}
	}()
	var (
		result *api.BuildResult
		err    error
	)

	if resolvedReq, cleanupFn, resolveErr := s.resolveBuildRequest(ctx, req, writer, serviceName, buildRecordID); resolveErr != nil {
		err = resolveErr
	} else {
		cleanupResolvedContext = cleanupFn
		result, err = s.builder.BuildImage(ctx, api.BuildRequest(resolvedReq), writer, serviceName)
	}

	completedAt := time.Now()
	if logWriter != nil {
		_ = logWriter.Close()
	}

	if buildRecordID != "" {
		output := logCapture.String()
		digest := kit.FromPtr(result).Digest
		var errMsg *string
		if err != nil {
			errMsg = new(err.Error())
		}

		writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if updateErr := s.completeBuildRecord(
			writeCtx,
			buildRecordID,
			kit.Ternary(err != nil, ImageBuildStatusFailed, ImageBuildStatusSuccess),
			kit.Ternary(output != "", &output, nil),
			logCapture.Truncated(),
			errMsg,
			kit.Ternary(digest != "", &digest, nil),
			cmp.Or(kit.FromPtr(result).Provider, s.effectiveBuildProvider(req.Provider)),
			completedAt,
			new(completedAt.Sub(startedAt).Milliseconds()),
		); updateErr != nil {
			slog.WarnContext(ctx, "failed to update build history record", "error", updateErr)
		}
	}
	s.eventService.PublishChange(environmentID, "build")

	if err != nil {
		s.logBuildFailureEvent(ctx, environmentID, req, serviceName, buildRecordID, err, user)
	}

	return result, err
}

func (s *BuildService) logBuildFailureEvent(ctx context.Context, environmentID string, req types.BuildRequest, serviceName, buildRecordID string, err error, user *types.Actor) {
	if err == nil {
		return
	}

	metadata := database.JSON{
		"action":     "build",
		"provider":   s.effectiveBuildProvider(req.Provider),
		"contextDir": sanitizeBuildContextForEvent(req.ContextDir),
		"dockerfile": req.Dockerfile,
		"tags":       append([]string(nil), req.Tags...),
	}
	if service := strings.TrimSpace(serviceName); service != "" {
		metadata["serviceName"] = service
	}
	if buildRecordID != "" {
		metadata["buildRecordId"] = buildRecordID
	}

	s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
		Type:          eventInternal.EventTypeImageError,
		ResourceType:  "image",
		ResourceName:  cmp.Or(cmp.Or(kit.TrimNonEmpty(req.Tags)...), strings.TrimSpace(serviceName), sanitizeBuildContextForEvent(req.ContextDir)),
		UserID:        kit.FromPtr(user).ID,
		Username:      kit.FromPtr(user).Username,
		EnvironmentID: environmentID,
		Metadata:      metadata,
	}, err)
}

func sanitizeBuildContextForEvent(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}

	address, fragment, hasFragment := strings.Cut(trimmed, "#")
	parsed, err := url.Parse(address)
	if err != nil {
		return kit.Ternary(strings.Contains(address, "@"), "[unparseable URL]", trimmed)
	}
	if parsed.User == nil {
		return trimmed
	}

	parsed.User = url.User("redacted")
	sanitized := parsed.String()
	if hasFragment {
		sanitized += "#" + fragment
	}
	return sanitized
}

func (s *BuildService) effectiveBuildProvider(provider string) string {
	if provider = strings.ToLower(strings.TrimSpace(provider)); provider != "" {
		return provider
	}
	return cmp.Or(strings.ToLower(strings.TrimSpace(s.settings.GetSettingsConfig().BuildProvider.Value)), "local")
}

func (s *BuildService) resolveBuildRequest(
	ctx context.Context,
	req types.BuildRequest,
	progressWriter io.Writer,
	serviceName string,
	buildRecordID string,
) (types.BuildRequest, func() error, error) {
	source, ok, err := contextsource.ParseGitBuildContextSource(req.ContextDir)
	if err != nil {
		return types.BuildRequest{}, func() error { return nil }, err
	}
	if !ok || source == nil {
		if gitkit.IsSupportedRepositoryURL(req.ContextDir) {
			return types.BuildRequest{}, func() error { return nil }, fmt.Errorf("unsupported remote build context source %q: only git repository URLs are supported", req.ContextDir)
		}
		return req, func() error { return nil }, nil
	}

	writeBuildProgressStatus(ctx, progressWriter, serviceName, "resolving remote git context "+source.RepositoryURL)

	authConfig, matchedRepository, err := s.resolveGitBuildAuth(ctx, source.RepositoryURL)
	if err != nil {
		return types.BuildRequest{}, func() error { return nil }, err
	}
	if matchedRepository {
		writeBuildProgressStatus(ctx, progressWriter, serviceName, "using saved git credentials for "+source.RepositoryURL)
	}
	if gitkit.RequiresRemoteProbe(source.RepositoryURL) {
		writeBuildProgressStatus(ctx, progressWriter, serviceName, "verifying remote git repository "+source.RepositoryURL)
		if probeGitContextErr := s.gitProbeFn(ctx, source.RepositoryURL, authConfig); probeGitContextErr != nil {
			return types.BuildRequest{}, func() error { return nil }, fmt.Errorf("failed to verify remote git repository %q: %w", source.RepositoryURL, probeGitContextErr)
		}
	}

	repoPath, err := s.gitCloneFn(ctx, source.RepositoryURL, source.Ref, authConfig)
	if err != nil {
		return types.BuildRequest{}, func() error { return nil }, err
	}

	contextDir := repoPath
	if source.Subdir != "" {
		if validatePathErr := git.ValidatePath(repoPath, filepath.FromSlash(source.Subdir)); validatePathErr != nil {
			_ = s.cleanupGitContext(repoPath)
			return types.BuildRequest{}, func() error { return nil }, fmt.Errorf("invalid git build context subdir: %w", validatePathErr)
		}
		contextDir = filepath.Join(repoPath, filepath.FromSlash(source.Subdir))
	}

	entry, err := acfs.Root{Path: repoPath}.Stat(ctx, path.Join("/", source.Subdir), acfs.StatOptions{FollowFinal: true})
	if err != nil {
		_ = s.cleanupGitContext(repoPath)
		return types.BuildRequest{}, func() error { return nil }, fmt.Errorf("failed to stat resolved git build context: %w", err)
	}
	if !entry.IsDirectory {
		_ = s.cleanupGitContext(repoPath)
		return types.BuildRequest{}, func() error { return nil }, errors.New("resolved git build context is not a directory")
	}

	writeBuildProgressStatus(ctx, progressWriter, serviceName, "using remote build context "+source.Raw)

	commit, err := s.gitRepository.GetCurrentCommit(ctx, repoPath)
	if err != nil {
		slog.WarnContext(ctx, "failed to read git build context commit; the image will not track its source", "error", err)
	}
	labels := make(map[string]string, len(req.Labels)+3)
	maps.Copy(labels, req.Labels)
	if commit != "" {
		labels[registryInternal.OCIImageRevisionLabel] = cmp.Or(labels[registryInternal.OCIImageRevisionLabel], commit)
	}
	if commit != "" && buildRecordID != "" && !req.Push && req.DockerfileInline == "" && s.effectiveBuildProvider(req.Provider) == "local" {
		labels[imageref.SourceRevisionLabel] = commit
		labels[imageref.SourceBuildLabel] = buildRecordID
	}

	return types.BuildRequest{ //exhaustruct:enforce
		BuildArgs:        req.BuildArgs,
		Labels:           labels,
		Ulimits:          req.Ulimits,
		Network:          req.Network,
		Dockerfile:       req.Dockerfile,
		DockerfileInline: req.DockerfileInline,
		Provider:         req.Provider,
		Target:           req.Target,
		ContextDir:       contextDir,
		Isolation:        req.Isolation,
		Entitlements:     req.Entitlements,
		CacheTo:          req.CacheTo,
		CacheFrom:        req.CacheFrom,
		ExtraHosts:       req.ExtraHosts,
		Platforms:        req.Platforms,
		Tags:             req.Tags,
		ShmSize:          req.ShmSize,
		Pull:             req.Pull,
		NoCache:          req.NoCache,
		Privileged:       req.Privileged,
		Push:             req.Push,
		Load:             req.Load,
	}, func() error { return s.cleanupGitContext(repoPath) }, nil
}

func (s *BuildService) resolveGitBuildAuth(ctx context.Context, rawURL string) (git.AuthConfig, bool, error) {
	repository, err := s.gitRepository.FindEnabledRepositoryByURL(ctx, rawURL)
	if err != nil {
		return git.AuthConfig{}, false, fmt.Errorf("failed to resolve git repository credentials: %w", err)
	}
	if repository == nil {
		return git.AuthConfig{}, false, nil
	}

	authConfig, err := s.gitRepository.GetAuthConfig(ctx, repository)
	if err != nil {
		return git.AuthConfig{}, true, fmt.Errorf("failed to load git repository credentials: %w", err)
	}

	return authConfig, true, nil
}

// WithSourceBuildCache shares build lookups across the passes of one container inventory.
func WithSourceBuildCache(ctx context.Context) context.Context {
	if ctx.Value(sourceBuildCacheKey{}) != nil {
		return ctx
	}
	return context.WithValue(ctx, sourceBuildCacheKey{}, &cache.Cache[string, sourceBuild]{CacheMisses: true})
}

func (s *BuildService) loadSourceBuild(ctx context.Context, buildID string) (sourceBuild, bool, error) {
	load := func(id string) (sourceBuild, bool, error) {
		var build ImageBuild
		if err := s.db.WithContext(ctx).Select("context_dir", "tags").Where("id = ? AND status = ?", id, ImageBuildStatusSuccess).Limit(1).Find(&build).Error; err != nil {
			return sourceBuild{}, false, fmt.Errorf("failed to load source build: %w", err)
		}
		source, isGit, err := contextsource.ParseGitBuildContextSource(build.ContextDir)
		if err != nil || !isGit {
			return sourceBuild{}, false, nil
		}
		return sourceBuild{source: source, tags: build.Tags}, true, nil
	}
	if builds, ok := ctx.Value(sourceBuildCacheKey{}).(*cache.Cache[string, sourceBuild]); ok {
		return builds.GetOrLoad(buildID, load)
	}
	return load(buildID)
}

// SourceBuild returns the Git source of the successful build that labels name when imageRef
// is one of that build's tags. Images that only inherit a stamped base's labels have none.
func (s *BuildService) SourceBuild(ctx context.Context, imageRef string, labels map[string]string) (*contextsource.GitBuildContextSource, bool, error) {
	revision, buildID := labels[imageref.SourceRevisionLabel], labels[imageref.SourceBuildLabel]
	if revision == "" || buildID == "" {
		return nil, false, nil
	}
	build, found, err := s.loadSourceBuild(ctx, buildID)
	if err != nil || !found {
		return nil, false, err
	}
	wanted := refs.NormalizeImageUpdateRef(imageRef)
	if wanted == "" || !slices.ContainsFunc(build.tags, func(tag string) bool { return refs.NormalizeImageUpdateRef(tag) == wanted }) {
		return nil, false, nil
	}
	return build.source, true, nil
}

// TagPolicy returns the update selection policy of a container running imageRef. A tag of a
// Git build recorded here updates by rebuilding from its source, so it keeps digest selection.
func (s *BuildService) TagPolicy(ctx context.Context, imageRef string, labels map[string]string) updater.Policy {
	policy := updater.DefaultLabelPolicy().TagPolicy(labels)
	if labels[imageref.SourceBuildLabel] == "" || policy == (updater.Policy{}) {
		return policy
	}
	_, found, err := s.SourceBuild(ctx, imageRef, labels)
	if err != nil {
		slog.WarnContext(ctx, "failed to look up the source build of an image; keeping its tag policy", "imageRef", imageRef, "error", err)
	}
	if !found {
		return policy
	}
	return updater.Policy{Strategy: "digest", Constraint: "", TagPattern: ""}
}

func (s *BuildService) CheckSource(ctx context.Context, imageRef string, labels map[string]string) (SourceCheck, error) {
	source, found, err := s.SourceBuild(ctx, imageRef, labels)
	if err != nil || !found {
		return SourceCheck{}, err
	}

	revision := labels[imageref.SourceRevisionLabel]
	current := revision[:min(12, len(revision))]
	authConfig, _, err := s.resolveGitBuildAuth(ctx, source.RepositoryURL)
	if err != nil {
		return SourceCheck{Current: current, Tracked: true}, err
	}
	head, found, err := s.gitRepository.RemoteRefHead(ctx, source.RepositoryURL, source.Ref, authConfig)
	switch {
	case err != nil:
		return SourceCheck{Current: current, Tracked: true}, fmt.Errorf("failed to resolve git ref of %s: %w", sanitizeBuildContextForEvent(source.RepositoryURL), err)
	case !found && git.IsHexPrefix(source.Ref) && strings.HasPrefix(revision, strings.ToLower(source.Ref)):
		head = revision
	case !found:
		return SourceCheck{Current: current, Tracked: true}, fmt.Errorf("git ref %q not found in %s", source.Ref, sanitizeBuildContextForEvent(source.RepositoryURL))
	}
	return SourceCheck{Current: current, Latest: head[:min(12, len(head))], Tracked: true, HasUpdate: head != revision}, nil
}

func (s *BuildService) RebuildFromSource(
	ctx context.Context,
	imageRef string,
	options SourceRebuildOptions,
) (handled bool, err error) {
	inspect := func(ref string) (mobyClient.ImageInspectResult, error) {
		return s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageInspectResult, error) {
			return dockerClient.ImageInspect(ctx, ref)
		})
	}
	tagKeys := func(image mobyClient.ImageInspectResult) []string {
		keys := []string{refs.NormalizeImageUpdateRef(imageRef)}
		for _, tag := range image.RepoTags {
			keys = append(keys, refs.NormalizeImageUpdateRef(tag))
		}
		slices.Sort(keys)
		return slices.Compact(keys)
	}
	replaced, err := inspect(imageRef)
	// Hold the lock of every tag the image still has once locked, so the check, rebuild,
	// acceptance and rollback never overlap another rebuild of them, even one arriving
	// after the tags moved to an image that is not accepted yet.
	release := func() {}
	for err == nil && kit.FromPtr(replaced.Config).Labels[imageref.SourceBuildLabel] != "" {
		keys := tagKeys(replaced)
		unlock, lockErr := s.lockSourceTags(ctx, keys)
		if lockErr != nil {
			return true, lockErr
		}
		if replaced, err = inspect(imageRef); err == nil && slices.Equal(keys, tagKeys(replaced)) {
			release = unlock
			break
		}
		unlock()
	}
	defer release()
	if err != nil {
		return false, kit.Ternary(errdefs.IsNotFound(err), nil, err)
	}
	labels := kit.FromPtr(replaced.Config).Labels
	check, err := s.CheckSource(ctx, imageRef, labels)
	if !check.Tracked || err != nil {
		return check.Tracked, err
	}
	if !check.HasUpdate {
		err = s.gateSourceImage(ctx, imageRef, replaced.ID, options, true)
		if err == nil && options.RecordSource != nil {
			options.RecordSource(ctx, imageRef, replaced, check)
		}
		return true, err
	}

	var build ImageBuild
	if err = s.db.WithContext(ctx).Omit("output").First(&build, "id = ?", labels[imageref.SourceBuildLabel]).Error; err != nil {
		return true, fmt.Errorf("failed to load source build: %w", err)
	}
	// Tags of the original build that were since moved to another image are left alone.
	tags := slices.DeleteFunc(slices.Clone(build.Tags), func(tag string) bool {
		normalized := refs.NormalizeImageUpdateRef(tag)
		return normalized != refs.NormalizeImageUpdateRef(imageRef) && !slices.ContainsFunc(replaced.RepoTags, func(repoTag string) bool {
			return refs.NormalizeImageUpdateRef(repoTag) == normalized
		})
	})
	defer s.holdReplacedImage(ctx, imageRef, replaced.ID)()
	result, err := s.BuildImage(ctx, build.EnvironmentID, types.BuildRequest{ //exhaustruct:enforce
		BuildArgs:        build.BuildArgs.ToStringMap(),
		Labels:           build.Labels.ToStringMap(),
		Ulimits:          build.Ulimits.ToStringMap(),
		Network:          build.BuildNetwork,
		Dockerfile:       build.Dockerfile,
		DockerfileInline: "",
		Provider:         build.Provider,
		Target:           build.Target,
		ContextDir:       build.ContextDir,
		Isolation:        build.Isolation,
		Entitlements:     build.Entitlements,
		CacheTo:          build.CacheTo,
		CacheFrom:        build.CacheFrom,
		ExtraHosts:       build.ExtraHosts,
		Platforms:        build.Platforms,
		Tags:             tags,
		ShmSize:          build.ShmSize,
		Pull:             build.Pull,
		NoCache:          build.NoCache,
		Privileged:       build.Privileged,
		Push:             build.Push,
		Load:             build.Load,
	}, options.Progress, "", options.User)
	if err != nil {
		return true, err
	}
	// The build's own image, not whatever the mutable tag points to by now.
	builtID := kit.FromPtr(result).Digest
	rebuilt, err := inspect(cmp.Or(builtID, imageRef))
	if builtID != "" && errdefs.IsNotFound(err) {
		rebuilt, err = inspect(imageRef)
	}
	if err != nil {
		return true, fmt.Errorf("failed to inspect rebuilt image: %w", err)
	}
	current := rebuilt.ID == replaced.ID
	if err = s.gateSourceImage(ctx, imageRef, rebuilt.ID, options, current); err != nil {
		if !current {
			s.restoreReplacedImage(ctx, tags, replaced.ID, rebuilt.ID)
		}
		return true, err
	}
	if options.RecordSource != nil {
		// The Git head may have moved while the build was running.
		fresh, checkErr := s.CheckSource(ctx, imageRef, kit.FromPtr(rebuilt.Config).Labels)
		if checkErr != nil {
			slog.WarnContext(ctx, "failed to check rebuilt image source", "imageRef", imageRef, "error", checkErr)
		} else if fresh.Tracked {
			options.RecordSource(ctx, imageRef, rebuilt, fresh)
		}
	}
	return true, nil
}

// gateSourceImage holds the image a source rebuild leaves on imageRef to the update gate. An
// image the tag already had is gated when containers created from the tag still run another
// image, and an image that passed is not scanned again by the update handing it on.
func (s *BuildService) gateSourceImage(ctx context.Context, imageRef, imageID string, options SourceRebuildOptions, current bool) error {
	gate := vulnerabilityInternal.NewUpdateGate(ctx, s.settings)
	if !gate.Enabled {
		return nil
	}
	approval := gate.Policy + ";" + s.vulnerabilities.ScanPolicy()
	if passed, _, _ := s.gated.Get(imageID); passed == approval {
		return nil
	}
	if current && !options.ScanCurrent {
		wanted := refs.NormalizeImageUpdateRef(imageRef)
		behind, err := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (bool, error) {
			listed, listErr := dockerClient.ContainerList(ctx, mobyClient.ContainerListOptions{All: true})
			return slices.ContainsFunc(listed.Items, func(summary mobyContainer.Summary) bool {
				return summary.ImageID != imageID && refs.NormalizeImageUpdateRef(imageref.ConfiguredImage(ctx, dockerClient, summary)) == wanted
			}), listErr
		})
		if err != nil {
			return fmt.Errorf("%slist containers of %s: %w", vulnerabilityInternal.UpdateGateScanFailedPrefix, imageRef, err)
		}
		if !behind {
			return nil
		}
	}
	writeBuildProgressStatus(ctx, options.Progress, "", "Scanning "+imageRef+" for vulnerabilities")
	if err := gate.Check(ctx, s.vulnerabilities, imageID, *cmp.Or(options.User, &types.SystemUser)); err != nil {
		return err
	}
	s.gated.Set(cache.Entry[string, string]{Key: imageID, Value: approval})
	return nil
}

// lockSourceTags locks keys in their sorted order, so rebuilds sharing tags cannot deadlock.
func (s *BuildService) lockSourceTags(ctx context.Context, keys []string) (func(), error) {
	unlocks := make([]func(), 0, len(keys))
	release := func() {
		for _, unlock := range slices.Backward(unlocks) {
			unlock()
		}
	}
	for _, key := range keys {
		unlock, err := s.sourceRebuilds.LockContext(ctx, key)
		if err != nil {
			release()
			return nil, err
		}
		unlocks = append(unlocks, unlock)
	}
	return release, nil
}

func (s *BuildService) holdReplacedImage(ctx context.Context, imageRef, imageID string) func() {
	holdRef := fmt.Sprintf("arcane-rebuild-hold:%x", sha256.Sum256([]byte(refs.NormalizeImageUpdateRef(imageRef))))
	endSuppression := s.eventService.BeginDockerResourceSuppressionWindow("image", "", holdRef)
	hold := func(ctx context.Context, source string) error {
		_, err := s.dockerService.Call(ctx, dockerInternal.TimeoutImage, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageTagResult, error) {
			return dockerClient.ImageTag(ctx, mobyClient.ImageTagOptions{Source: source, Target: holdRef})
		})
		return err
	}
	if err := hold(ctx, imageID); err != nil {
		slog.WarnContext(ctx, "failed to hold the image a source rebuild replaces", "image", imageRef, "error", err)
	}
	return func() {
		defer endSuppression()
		releaseCtx := context.WithoutCancel(ctx)
		moveErr := hold(releaseCtx, imageRef)
		_, removeErr := s.dockerService.Call(releaseCtx, dockerInternal.TimeoutImage, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageRemoveResult, error) {
			return dockerClient.ImageRemove(ctx, holdRef, mobyClient.ImageRemoveOptions{Force: false, PruneChildren: false})
		})
		if err := errors.Join(moveErr, removeErr); err != nil {
			slog.WarnContext(ctx, "failed to release the held image of a source rebuild", "image", imageRef, "error", err)
		}
	}
}

func (s *BuildService) restoreReplacedImage(ctx context.Context, tags []string, replacedID, rebuiltID string) {
	ctx = context.WithoutCancel(ctx)
	for _, tag := range tags {
		// A tag another build has since moved keeps that build's image.
		current, inspectErr := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageInspectResult, error) {
			return dockerClient.ImageInspect(ctx, tag)
		})
		if inspectErr == nil && current.ID != rebuiltID {
			continue
		}
		if _, err := s.dockerService.Call(ctx, dockerInternal.TimeoutImage, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageTagResult, error) {
			return dockerClient.ImageTag(ctx, mobyClient.ImageTagOptions{Source: replacedID, Target: tag})
		}); err != nil {
			slog.ErrorContext(ctx, "failed to restore the image a refused source rebuild replaced", "tag", tag, "error", err)
			return
		}
	}
	if _, err := s.dockerService.Call(ctx, dockerInternal.TimeoutImage, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageRemoveResult, error) {
		return dockerClient.ImageRemove(ctx, rebuiltID, mobyClient.ImageRemoveOptions{Force: false, PruneChildren: true})
	}); err != nil && !errdefs.IsNotFound(err) {
		slog.WarnContext(ctx, "failed to remove a refused source rebuild", "image", rebuiltID, "error", err)
	}
}

func (s *BuildService) cleanupGitContext(repoPath string) error {
	if repoPath == "" {
		return nil
	}
	return s.gitCleanupFn(repoPath)
}

func writeBuildProgressStatus(ctx context.Context, progressWriter io.Writer, serviceName, status string) {
	if progressWriter == nil || strings.TrimSpace(status) == "" {
		return
	}

	line := status
	if service := strings.TrimSpace(serviceName); service != "" {
		line = service + ": " + status
	}
	if _, err := io.WriteString(progressWriter, line+"\n"); err != nil {
		slog.DebugContext(ctx, "failed to write build progress status", "error", err)
	}
}

func (s *BuildService) ListImageBuildsByEnvironmentPaginated(ctx context.Context, environmentID string, params pagination.QueryParams) ([]types.ImageBuildRecord, pagination.Response, error) {
	var builds []ImageBuild
	// The list DTO never includes the build output (buildToRecord with
	// includeOutput=false), so skip reading the up-to-2-MiB output column.
	q := s.db.WithContext(ctx).Model(&ImageBuild{}).Omit("output").Where("environment_id = ?", environmentID)

	if term := strings.TrimSpace(params.Search); term != "" {
		searchPattern := "%" + term + "%"
		q = q.Where(
			"context_dir LIKE ? OR COALESCE(dockerfile, '') LIKE ? OR COALESCE(username, '') LIKE ? OR COALESCE(provider, '') LIKE ? OR COALESCE(error_message, '') LIKE ?",
			searchPattern, searchPattern, searchPattern, searchPattern, searchPattern,
		)
	}

	q = pagination.ApplyFilter(q, "status", params.Filters["status"])
	q = pagination.ApplyFilter(q, "provider", params.Filters["provider"])

	params.Sort = cmp.Or(params.Sort, "createdAt")

	paginationResp, err := pagination.PaginateAndSortDB(params, q, &builds)
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("failed to paginate builds: %w", err)
	}

	records := make([]types.ImageBuildRecord, 0, len(builds))
	for _, build := range builds {
		records = append(records, buildToRecord(build, false))
	}

	return records, paginationResp, nil
}

func (s *BuildService) AggregateImageBuilds(ctx context.Context, params pagination.QueryParams) (types.Paginated[types.ImageBuildRecord], error) {
	config := pagination.Config[types.ImageBuildRecord]{SortBindings: []pagination.SortBinding[types.ImageBuildRecord]{
		{
			Key: "createdAt",
			Fn: func(a, b types.ImageBuildRecord) int {
				return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), strings.Compare(a.ID, b.ID))
			},
			DescFn: func(a, b types.ImageBuildRecord) int {
				return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), strings.Compare(a.ID, b.ID))
			},
		},
		{Key: "completedAt", Fn: func(a, b types.ImageBuildRecord) int {
			return kit.FromPtr(a.CompletedAt).Compare(kit.FromPtr(b.CompletedAt))
		}},
		{Key: "status", Fn: func(a, b types.ImageBuildRecord) int {
			return strings.Compare(a.Status, b.Status)
		}},
	}}
	return handlerutil.AggregatePaginated(ctx, config, params)
}

func (s *BuildService) GetImageBuildByID(ctx context.Context, environmentID, buildID string) (*types.ImageBuildRecord, error) {
	var build ImageBuild
	if err := s.db.WithContext(ctx).First(&build, "id = ? AND environment_id = ?", buildID, environmentID).Error; err != nil {
		return nil, err
	}

	return new(buildToRecord(build, true)), nil
}

func (s *BuildService) createBuildRecord(ctx context.Context, environmentID string, req types.BuildRequest, user *types.Actor) (*ImageBuild, error) {
	buildArgs := database.JSONFromMap(req.BuildArgs)
	labels := database.JSONFromMap(req.Labels)
	ulimits := database.JSONFromMap(req.Ulimits)

	var userID *string
	var username *string
	if user != nil {
		userID = &user.ID
		username = &user.Username
	}

	record := &ImageBuild{
		EnvironmentID: environmentID,
		UserID:        userID,
		Username:      username,
		Status:        ImageBuildStatusRunning,
		Provider:      req.Provider,
		ContextDir:    req.ContextDir,
		Dockerfile:    req.Dockerfile,
		Target:        req.Target,
		Tags:          database.StringSlice(req.Tags),
		Platforms:     database.StringSlice(req.Platforms),
		BuildArgs:     buildArgs,
		Labels:        labels,
		CacheFrom:     database.StringSlice(req.CacheFrom),
		CacheTo:       database.StringSlice(req.CacheTo),
		NoCache:       req.NoCache,
		Pull:          req.Pull,
		BuildNetwork:  req.Network,
		Isolation:     req.Isolation,
		ShmSize:       req.ShmSize,
		Ulimits:       ulimits,
		Entitlements:  database.StringSlice(req.Entitlements),
		Privileged:    req.Privileged,
		ExtraHosts:    database.StringSlice(req.ExtraHosts),
		Push:          req.Push,
		Load:          req.Load,
		CreatedAt:     time.Now(),
	}
	if err := s.db.WithContext(ctx).Create(record).Error; err != nil {
		return nil, fmt.Errorf("failed to create build record: %w", err)
	}
	return record, nil
}

func (s *BuildService) completeBuildRecord(
	ctx context.Context,
	buildID string,
	status ImageBuildStatus,
	output *string,
	outputTruncated bool,
	errMsg *string,
	digest *string,
	provider string,
	completedAt time.Time,
	durationMs *int64,
) error {
	updates := map[string]any{
		"status":           status,
		"completed_at":     completedAt,
		"duration_ms":      durationMs,
		"output":           output,
		"output_truncated": outputTruncated,
		"error_message":    errMsg,
		"digest":           digest,
		"provider":         provider,
	}

	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&ImageBuild{}).Where("id = ?", buildID).Updates(updates)
		if result.Error != nil {
			return fmt.Errorf("failed to update build record: %w", result.Error)
		}
		if result.RowsAffected == 0 {
			return errors.New("build record not found")
		}
		return nil
	})
}

func (s *BuildService) RecoverInterruptedBuilds(ctx context.Context) error {
	if err := s.db.WithContext(ctx).Model(&ImageBuild{}).
		Where("status = ?", ImageBuildStatusRunning).
		Updates(map[string]any{
			"status":        ImageBuildStatusFailed,
			"completed_at":  time.Now(),
			"error_message": "Build interrupted by Arcane restart",
		}).Error; err != nil {
		return fmt.Errorf("failed to recover interrupted image builds: %w", err)
	}
	return nil
}

func (s *BuildService) PruneHistory(ctx context.Context, retentionDays int) (int64, error) {
	if retentionDays <= 0 {
		return 0, nil
	}

	stamped, err := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageListResult, error) {
		return dockerClient.ImageList(ctx, mobyClient.ImageListOptions{Filters: make(mobyClient.Filters).Add("label", imageref.SourceBuildLabel)})
	})
	if err != nil {
		return 0, fmt.Errorf("failed to list images built from source: %w", err)
	}
	expired := s.db.WithContext(ctx).Model(&ImageBuild{}).
		Where("status IN ?", []ImageBuildStatus{ImageBuildStatusSuccess, ImageBuildStatusFailed}).
		Where("COALESCE(completed_at, updated_at, created_at) < ?", time.Now().Add(-time.Duration(retentionDays)*24*time.Hour))
	var buildIDs []string
	if err = expired.Pluck("id", &buildIDs).Error; err != nil {
		return 0, fmt.Errorf("failed to find builds older than retention window: %w", err)
	}
	if len(buildIDs) == 0 {
		return 0, nil
	}

	protected := make(map[string]struct{}, len(stamped.Items))
	for _, image := range stamped.Items {
		if len(image.RepoTags) > 0 {
			protected[image.Labels[imageref.SourceBuildLabel]] = struct{}{}
		}
	}
	buildIDs = slices.DeleteFunc(buildIDs, func(id string) bool {
		_, keep := protected[id]
		return keep
	})

	var deleted int64
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for batch := range slices.Chunk(buildIDs, deleteBuildsBatchSize) {
			result := tx.Where("id IN ?", batch).Delete(&ImageBuild{})
			if result.Error != nil {
				return fmt.Errorf("failed to delete builds: %w", result.Error)
			}
			deleted += result.RowsAffected
		}
		return nil
	})
	return deleted, err
}

func buildToRecord(build ImageBuild, includeOutput bool) types.ImageBuildRecord {
	return types.ImageBuildRecord{
		ID:              build.ID,
		EnvironmentID:   build.EnvironmentID,
		UserID:          build.UserID,
		Username:        build.Username,
		Status:          string(build.Status),
		Provider:        build.Provider,
		ContextDir:      build.ContextDir,
		Dockerfile:      build.Dockerfile,
		Target:          build.Target,
		Tags:            build.Tags,
		Platforms:       build.Platforms,
		BuildArgs:       build.BuildArgs.ToStringMap(),
		Labels:          build.Labels.ToStringMap(),
		CacheFrom:       build.CacheFrom,
		CacheTo:         build.CacheTo,
		NoCache:         build.NoCache,
		Pull:            build.Pull,
		Network:         build.BuildNetwork,
		Isolation:       build.Isolation,
		ShmSize:         build.ShmSize,
		Ulimits:         build.Ulimits.ToStringMap(),
		Entitlements:    build.Entitlements,
		Privileged:      build.Privileged,
		ExtraHosts:      build.ExtraHosts,
		Push:            build.Push,
		Load:            build.Load,
		Digest:          build.Digest,
		ErrorMessage:    build.ErrorMessage,
		Output:          kit.Ternary(includeOutput, build.Output, nil),
		OutputTruncated: build.OutputTruncated,
		CompletedAt:     build.CompletedAt,
		DurationMs:      build.DurationMs,
		CreatedAt:       build.CreatedAt,
	}
}
