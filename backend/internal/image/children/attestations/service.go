package attestations

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/containerd/platforms"
	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
	"github.com/klauspost/compress/zstd"
	mobyBuildkitAttestation "github.com/moby/buildkit/util/attestation"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	mobyImage "github.com/moby/moby/api/types/image"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/registry"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/types/v3"
)

type (
	Service struct {
		dockerService  *dockerInternal.DockerClientService
		registryAuth   func(ctx context.Context, imageRef string) (string, error)
		allowPlainHTTP func(ctx context.Context, imageRef string) context.Context
	}

	Query struct {
		Platform         string
		PredicateType    string
		IncludeStatement bool
	}

	reference struct {
		ImageRef      string
		SubjectDigest string
		Platform      string
		Empty         bool
		External      bool
		Local         bool
	}

	remoteSource struct {
		repo         name.Repository
		upstreamRepo name.Repository
		descriptor   *remote.Descriptor
		options      []remote.Option
		usedMirror   bool
	}

	subject struct {
		Descriptor v1.Descriptor
		Digest     string
		Platform   string
	}

	attestationStatementEnvelope struct {
		Type          string                          `json:"_type"`
		PredicateType string                          `json:"predicateType"`
		Subject       []types.ImageAttestationSubject `json:"subject"`
	}
)

const (
	dockerAttestationManifestArtifactType = "application/vnd.docker.attestation.manifest.v1+json"
	inTotoLayerMediaType                  = "application/vnd.in-toto+json"
	inTotoPredicateTypeAnnotation         = "in-toto.io/predicate-type"
	maxAttestationLayerBytes              = 16 << 20
)

var (
	// zstdDecoder is shared because DecodeAll is safe for concurrent use and a decoder is costly to build.
	zstdDecoder = sync.OnceValues(func() (*zstd.Decoder, error) {
		return zstd.NewReader(nil, zstd.WithDecoderMaxMemory(maxAttestationLayerBytes))
	})

	safeRegistryTransport = sync.OnceValues(func() (http.RoundTripper, error) {
		safeClient, err := httpx.NewSafeOutboundHTTPClient(nil, nil)
		if err != nil {
			return nil, err
		}
		return registry.GuardedTransport{Inner: safeClient.Transport}, nil
	})

	errAttestationLayerTooLarge = common.Classify(common.ErrBadRequest, fmt.Errorf("attestation layer exceeds the %d MiB limit", maxAttestationLayerBytes>>20))
)

func NewService(
	dockerService *dockerInternal.DockerClientService,
	registryAuth func(ctx context.Context, imageRef string) (string, error),
	allowPlainHTTP func(ctx context.Context, imageRef string) context.Context,
) *Service {
	registry.GuardDefaultTransport()
	return &Service{
		dockerService:  dockerService,
		registryAuth:   registryAuth,
		allowPlainHTTP: allowPlainHTTP,
	}
}

func (s *Service) GetImageAttestations(ctx context.Context, imageName string, query Query) (*types.ImageAttestationList, error) {
	ctx, cancel := context.WithTimeout(ctx, timeouts.DefaultRegistry)
	defer cancel()

	resolution, err := s.resolveImageAttestationReference(ctx, imageName)
	if err != nil {
		return nil, err
	}

	platform, hasPlatform, err := func() (ocispec.Platform, bool, error) {
		value := strings.TrimSpace(query.Platform)
		if value == "" {
			return ocispec.Platform{}, false, nil
		}
		parsed, parseErr := platforms.Parse(value)
		if parseErr != nil {
			return ocispec.Platform{}, false, common.Classify(common.ErrBadRequest, fmt.Errorf("invalid platform %q: %w", value, parseErr))
		}
		return parsed, true, nil
	}()
	if err != nil {
		return nil, err
	}

	if resolution.Local {
		daemonAttestations, daemonErr := s.readDaemonAttestations(ctx, imageName, resolution, platform, hasPlatform, query)
		switch {
		case errors.Is(daemonErr, errAttestationLayerTooLarge):
			return nil, errAttestationLayerTooLarge
		case daemonErr != nil:
			slog.DebugContext(ctx, "daemon attestation lookup failed, falling back to the registry", "image", imageName, "error", daemonErr)
		case len(daemonAttestations) > 0:
			return &types.ImageAttestationList{
				ImageRef:      resolution.ImageRef,
				SubjectDigest: resolution.SubjectDigest,
				Platform:      kit.Ternary(hasPlatform, platforms.Format(platform), resolution.Platform),
				Source:        types.ImageAttestationSourceDaemon,
				Attestations:  daemonAttestations,
			}, nil
		}
	}

	if resolution.Empty {
		return &types.ImageAttestationList{
			ImageRef:      resolution.ImageRef,
			SubjectDigest: resolution.SubjectDigest,
			Platform:      strings.TrimSpace(query.Platform),
			Attestations:  []types.ImageAttestation{},
		}, nil
	}

	ref, err := name.ParseReference(resolution.ImageRef, name.WeakValidation)
	if err != nil {
		return nil, common.Classify(common.ErrBadRequest, fmt.Errorf("parse image reference %q: %w", resolution.ImageRef, err))
	}

	ctx = s.allowPlainHTTP(ctx, resolution.ImageRef)
	source, err := s.getRemoteDescriptor(ctx, ref, resolution)
	if err != nil {
		return nil, classifyRegistryError(ctx, fmt.Errorf("get image manifest %q: %w", resolution.ImageRef, err))
	}

	index, targets, err := subjects(source.descriptor, platform, hasPlatform)
	if err != nil {
		return nil, err
	}

	var cachedUpstreamOptions []remote.Option
	upstreamOptions := func(callCtx context.Context) ([]remote.Option, error) {
		if !source.usedMirror {
			return append(slices.Clone(source.options), remote.WithContext(callCtx)), nil
		}
		if cachedUpstreamOptions == nil {
			opts, optsErr := s.remoteOptionsForImageRef(ctx, resolution)
			if optsErr != nil {
				return nil, optsErr
			}
			cachedUpstreamOptions = opts
		}
		return append(slices.Clone(cachedUpstreamOptions), remote.WithContext(callCtx)), nil
	}

	attestations := make([]types.ImageAttestation, 0)
	inlineReserve := kit.Ternary(index != nil, 1, 0)
	for i, target := range targets {
		remainingReads := len(targets) - i + inlineReserve
		referrerAttestations, readReferrerAttestationsErr := s.readReferrerAttestationsWithFallback(ctx, source, upstreamOptions, target, remainingReads, query)
		if readReferrerAttestationsErr != nil {
			return nil, readReferrerAttestationsErr
		}
		attestations = append(attestations, referrerAttestations...)
	}

	if index != nil && len(targets) > 0 {
		inlineAttestations, inlineErr := s.readInlineAttestations(ctx, index, source, upstreamOptions, targets, query)
		if inlineErr != nil {
			return nil, inlineErr
		}
		attestations = append(attestations, inlineAttestations...)
	}

	seen := make(map[string]struct{}, len(attestations))
	return &types.ImageAttestationList{
		ImageRef: resolution.ImageRef,
		SubjectDigest: func() string {
			if hasPlatform && len(targets) > 0 {
				return targets[0].Digest
			}
			return cmp.Or(resolution.SubjectDigest, source.descriptor.Digest.String())
		}(),
		Platform: func() string {
			if hasPlatform && len(targets) > 0 {
				return targets[0].Platform
			}
			return strings.TrimSpace(query.Platform)
		}(),
		Source: types.ImageAttestationSourceRegistry,
		Attestations: slices.DeleteFunc(attestations, func(item types.ImageAttestation) bool {
			key := strings.Join([]string{
				item.Digest,
				item.PredicateType,
				item.Platform,
			}, "|")
			_, duplicate := seen[key]
			seen[key] = struct{}{}
			return duplicate
		}),
	}, nil
}

func (s *Service) resolveImageAttestationReference(ctx context.Context, imageName string) (reference, error) {
	imageName = strings.TrimSpace(imageName)
	if imageName == "" {
		return reference{}, common.Classify(common.ErrBadRequest, errors.New("image name is required"))
	}

	if inspect, inspectErr := s.dockerService.Call(ctx, dockerInternal.TimeoutImage, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageInspectResult, error) {
		return dockerClient.ImageInspect(ctx, imageName)
	}); inspectErr == nil {
		imageRef := func() string {
			for _, candidate := range inspect.RepoDigests {
				if trimmed := strings.TrimSpace(candidate); strings.Contains(trimmed, "@sha256:") && !strings.Contains(trimmed, "<none>") {
					return trimmed
				}
			}
			return ""
		}()
		localPlatform := ""
		if inspect.Os != "" && inspect.Architecture != "" {
			localPlatform = platforms.Format(ocispec.Platform{
				Architecture: inspect.Architecture,
				OS:           inspect.Os,
				Variant:      inspect.Variant,
			})
		}
		if imageRef == "" {
			return reference{
				ImageRef:      imageName,
				SubjectDigest: inspect.ID,
				Platform:      localPlatform,
				Empty:         true,
				Local:         true,
			}, nil
		}
		_, subjectDigest, _ := strings.Cut(imageRef, "@")
		return reference{
			ImageRef:      imageRef,
			SubjectDigest: subjectDigest,
			Platform:      localPlatform,
			Local:         true,
		}, nil
	}

	if strings.HasPrefix(imageName, "sha256:") || (len(imageName) == 64 && !strings.ContainsFunc(imageName, func(r rune) bool {
		return (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F')
	})) {
		return reference{}, common.Classify(common.ErrNotFound, fmt.Errorf("image %q does not have a registry reference", imageName))
	}
	if _, err := name.ParseReference(imageName, name.WeakValidation); err != nil {
		return reference{}, common.Classify(common.ErrBadRequest, fmt.Errorf("image %q does not have a registry reference: %w", imageName, err))
	}
	_, subjectDigest, _ := strings.Cut(imageName, "@")
	return reference{
		ImageRef:      imageName,
		SubjectDigest: subjectDigest,
		External:      true,
	}, nil
}

func (s *Service) readDaemonAttestations(
	ctx context.Context,
	imageName string,
	resolution reference,
	platform ocispec.Platform,
	hasPlatform bool,
	query Query,
) ([]types.ImageAttestation, error) {
	options := make([]mobyClient.ImageAttestationsOption, 0, 3)
	if hasPlatform {
		options = append(options, mobyClient.ImageAttestationsWithPlatform(platform))
	}
	if query.PredicateType != "" {
		options = append(options, mobyClient.ImageAttestationsWithPredicateTypes(query.PredicateType))
	}

	summary, err := s.dockerService.Call(ctx, dockerInternal.TimeoutImage, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageAttestationsResult, error) {
		return dockerClient.ImageAttestations(ctx, imageName, options...)
	})
	if err != nil {
		return nil, fmt.Errorf("list daemon attestations for %q: %w", imageName, err)
	}
	if len(summary.Items) == 0 {
		return nil, nil
	}
	for _, item := range summary.Items {
		if item.Descriptor.Size > maxAttestationLayerBytes {
			return nil, fmt.Errorf("read attestation layer %s: %w", item.Descriptor.Digest.String(), errAttestationLayerTooLarge)
		}
	}

	result, err := s.dockerService.Call(ctx, dockerInternal.TimeoutImage, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageAttestationsResult, error) {
		return dockerClient.ImageAttestations(ctx, imageName, append(options, mobyClient.ImageAttestationsWithStatement())...)
	})
	if err != nil {
		return nil, fmt.Errorf("read daemon attestations for %q: %w", imageName, err)
	}
	return daemonStatementsToAttestations(result.Items, kit.Ternary(hasPlatform, platforms.Format(platform), resolution.Platform), query)
}

func daemonStatementsToAttestations(items []mobyImage.AttestationStatement, platform string, query Query) ([]types.ImageAttestation, error) {
	attestations := make([]types.ImageAttestation, 0, len(items))
	for _, item := range items {
		rawStatement := []byte(kit.FromPtr(item.Statement))

		var statement attestationStatementEnvelope
		if err := json.Unmarshal(rawStatement, &statement); err != nil {
			return nil, fmt.Errorf("parse attestation statement %s: %w", item.Descriptor.Digest.String(), err)
		}

		attestations = append(attestations, types.ImageAttestation{
			Digest:        item.Descriptor.Digest.String(),
			MediaType:     item.Descriptor.MediaType,
			ArtifactType:  item.Descriptor.ArtifactType,
			PredicateType: cmp.Or(statement.PredicateType, item.PredicateType),
			StatementType: statement.Type,
			Platform:      platform,
			Subject:       statement.Subject,
			Statement:     kit.Ternary(query.IncludeStatement, rawStatement, nil),
			Size:          cmp.Or(item.Descriptor.Size, int64(len(rawStatement))),
		})
	}
	return attestations, nil
}

func mirrorAttemptTimeout(ctx context.Context, remainingAttempts int) time.Duration {
	deadline, hasDeadline := ctx.Deadline()
	budget := kit.Ternary(hasDeadline, time.Until(deadline), timeouts.DefaultRegistry)
	return budget / time.Duration(max(remainingAttempts, 1))
}

func (s *Service) getRemoteDescriptor(ctx context.Context, ref name.Reference, resolution reference) (remoteSource, error) {
	if !resolution.External {
		info, infoErr := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.SystemInfoResult, error) {
			return dockerClient.Info(ctx, mobyClient.InfoOptions{})
		})
		if infoErr == nil {
			endpoints := registry.ResolveEndpoints(info.Info.RegistryConfig, ref.Context().RegistryStr())
			if upstream := endpoints[len(endpoints)-1]; upstream.Insecure {
				if insecureRef, refErr := registry.WithReferenceRegistry(ref, upstream, name.WeakValidation); refErr == nil {
					ref = insecureRef
				}
			}
			mirrorPuller, err := remote.NewPuller()
			if err != nil {
				return remoteSource{}, fmt.Errorf("configure registry client: %w", err)
			}
			for i, mirror := range endpoints[:len(endpoints)-1] {
				if ctx.Err() != nil {
					break
				}
				mirrorRef, refErr := registry.WithReferenceRegistry(ref, mirror, name.WeakValidation)
				if refErr != nil {
					continue
				}
				// Reserve budget for subsequent mirrors, upstream fallback, and follow-up reads.
				mirrorCtx, cancel := context.WithTimeout(registry.AllowPlainHTTP(ctx, true), mirrorAttemptTimeout(ctx, len(endpoints)-i+1))
				desc, getErr := remote.Get(mirrorRef, remote.WithContext(mirrorCtx), remote.Reuse(mirrorPuller))
				cancel()
				if getErr == nil {
					return remoteSource{ //exhaustruct:enforce
						descriptor:   desc,
						repo:         mirrorRef.Context(),
						options:      []remote.Option{remote.WithContext(registry.AllowPlainHTTP(ctx, true)), remote.Reuse(mirrorPuller)},
						usedMirror:   true,
						upstreamRepo: ref.Context(),
					}, nil
				}
				slog.DebugContext(ctx, "attestation mirror lookup failed, trying next endpoint", "mirror", mirror.Host, "image", resolution.ImageRef, "error", getErr)
			}
		}
	}

	remoteOptions, err := s.remoteOptionsForImageRef(ctx, resolution)
	if err != nil {
		return remoteSource{}, err
	}
	desc, err := remote.Get(ref, remoteOptions...)
	if err != nil {
		return remoteSource{}, err
	}
	return remoteSource{ //exhaustruct:enforce
		descriptor:   desc,
		repo:         ref.Context(),
		options:      remoteOptions,
		usedMirror:   false,
		upstreamRepo: ref.Context(),
	}, nil
}

func (s *Service) readReferrerAttestationsWithFallback(
	ctx context.Context,
	source remoteSource,
	upstreamOptions func(context.Context) ([]remote.Option, error),
	target subject,
	remainingReads int,
	query Query,
) ([]types.ImageAttestation, error) {
	if !source.usedMirror {
		return s.readReferrerAttestations(ctx, source.repo, target, source.options, query)
	}

	mirrorCtx, cancel := context.WithTimeout(registry.AllowPlainHTTP(ctx, true), mirrorAttemptTimeout(ctx, remainingReads+1))
	mirrorItems, mirrorErr := s.readReferrerAttestations(mirrorCtx, source.repo, target, append(slices.Clone(source.options), remote.WithContext(mirrorCtx)), query)
	cancel()
	if errors.Is(mirrorErr, errAttestationLayerTooLarge) {
		return nil, mirrorErr
	}
	if mirrorErr == nil && len(mirrorItems) > 0 {
		return mirrorItems, nil
	}
	if ctx.Err() != nil {
		return nil, classifyRegistryError(ctx, ctx.Err())
	}

	// Mirrors often serve manifests/blobs without OCI referrers; fall back to the source registry
	// with a bounded deadline so an unreachable source cannot starve remaining target or inline reads.
	upstreamCtx, cancelUpstream := context.WithTimeout(ctx, mirrorAttemptTimeout(ctx, remainingReads+1))
	defer cancelUpstream()
	opts, optsErr := upstreamOptions(upstreamCtx)
	if optsErr != nil {
		if mirrorErr == nil {
			return mirrorItems, nil
		}
		return nil, optsErr
	}
	upstreamItems, upstreamErr := s.readReferrerAttestations(upstreamCtx, source.upstreamRepo, target, opts, query)
	if upstreamErr == nil {
		return upstreamItems, nil
	}
	if mirrorErr == nil {
		slog.DebugContext(ctx, "source registry referrer fallback failed after empty mirror response", "subject", target.Digest, "error", upstreamErr)
		return mirrorItems, nil
	}
	return nil, upstreamErr
}

func (s *Service) readInlineAttestations(
	ctx context.Context,
	index v1.ImageIndex,
	source remoteSource,
	upstreamOptions func(context.Context) ([]remote.Option, error),
	targets []subject,
	query Query,
) ([]types.ImageAttestation, error) {
	indexManifest, indexManifestErr := index.IndexManifest()
	if indexManifestErr != nil {
		return nil, fmt.Errorf("read image index manifest for inline attestations: %w", indexManifestErr)
	}

	subjectByDigest := make(map[string]subject, len(targets))
	for _, target := range targets {
		subjectByDigest[target.Digest] = target
	}

	readDescriptor := func(readCtx context.Context, repo name.Repository, opts []remote.Option, descriptor v1.Descriptor, targetPlatform string) ([]types.ImageAttestation, error) {
		attestationImage, imageErr := remote.Image(repo.Digest(descriptor.Digest.String()), opts...)
		if imageErr != nil {
			return nil, fmt.Errorf("read inline attestation image %s: %w", descriptor.Digest.String(), imageErr)
		}
		return readAttestationImage(readCtx, attestationImage, descriptor, targetPlatform, query)
	}

	var attestations []types.ImageAttestation
	for _, descriptor := range indexManifest.Manifests {
		referenceDigest := strings.TrimSpace(descriptor.Annotations[mobyBuildkitAttestation.DockerAnnotationReferenceDigest])
		target, ok := subjectByDigest[referenceDigest]
		if (descriptor.Annotations[mobyBuildkitAttestation.DockerAnnotationReferenceType] != mobyBuildkitAttestation.DockerAnnotationReferenceTypeDefault &&
			descriptor.ArtifactType != dockerAttestationManifestArtifactType) || (referenceDigest != "" && !ok) {
			continue
		}

		targetPlatform := kit.Ternary(referenceDigest == "", targets[0].Platform, target.Platform)
		if !source.usedMirror {
			items, readErr := readDescriptor(ctx, source.repo, source.options, descriptor, targetPlatform)
			if readErr != nil {
				return nil, readErr
			}
			attestations = append(attestations, items...)
			continue
		}

		mirrorCtx, cancel := context.WithTimeout(registry.AllowPlainHTTP(ctx, true), mirrorAttemptTimeout(ctx, 2))
		items, readErr := readDescriptor(mirrorCtx, source.repo, append(slices.Clone(source.options), remote.WithContext(mirrorCtx)), descriptor, targetPlatform)
		cancel()
		if errors.Is(readErr, errAttestationLayerTooLarge) {
			return nil, readErr
		}
		if readErr != nil && ctx.Err() == nil {
			if opts, optsErr := upstreamOptions(ctx); optsErr == nil {
				items, readErr = readDescriptor(ctx, source.upstreamRepo, opts, descriptor, targetPlatform)
			}
		}
		if readErr != nil {
			return nil, readErr
		}
		attestations = append(attestations, items...)
	}
	return attestations, nil
}

func (s *Service) remoteOptionsForImageRef(ctx context.Context, resolution reference) ([]remote.Option, error) {
	imageRef := resolution.ImageRef
	options := []remote.Option{remote.WithContext(ctx)}
	if resolution.External {
		safeTransport, err := safeRegistryTransport()
		if err != nil {
			return nil, fmt.Errorf("configure safe registry transport: %w", err)
		}
		options = append(options, remote.WithTransport(safeTransport))
	}

	encodedAuth, err := s.registryAuth(ctx, imageRef)
	if err != nil {
		slog.DebugContext(ctx, "registry auth lookup failed for attestation request", "image", imageRef, "error", err)
	} else if strings.TrimSpace(encodedAuth) != "" {
		dockerAuth, decodeErr := registry.DecodeAuthHeader(encodedAuth)
		if decodeErr != nil {
			slog.DebugContext(ctx, "registry auth decode failed for attestation request", "image", imageRef, "error", decodeErr)
		} else {
			options = append(options, remote.WithAuth(authn.FromConfig(authn.AuthConfig{
				Username:      dockerAuth.Username,
				Password:      dockerAuth.Password,
				Auth:          dockerAuth.Auth,
				IdentityToken: dockerAuth.IdentityToken,
				RegistryToken: dockerAuth.RegistryToken,
			})))
		}
	}

	puller, err := remote.NewPuller(options...)
	if err != nil {
		return nil, fmt.Errorf("configure registry client: %w", err)
	}
	return append(options, remote.Reuse(puller)), nil
}

func classifyRegistryError(ctx context.Context, err error) error {
	if errors.Is(err, errAttestationLayerTooLarge) {
		return errAttestationLayerTooLarge
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	slog.WarnContext(ctx, "attestation registry request failed", "error", err)
	transportErr, isTransport := errors.AsType[*transport.Error](err)
	switch {
	case errors.Is(err, registry.ErrPlainHTTPPassword):
		return common.Classify(common.ErrBadRequest, registry.ErrPlainHTTPPassword)
	case errors.Is(err, common.ErrUnsafeRemoteURL):
		return common.Classify(common.ErrBadRequest, errors.New("registry address is not allowed"))
	case errors.Is(err, context.DeadlineExceeded):
		return common.Classify(common.ErrTimeout, errors.New("registry request timed out"))
	case isTransport && (transportErr.StatusCode == http.StatusUnauthorized || transportErr.StatusCode == http.StatusForbidden):
		return common.Classify(common.ErrBadRequest, errors.New("registry denied access with the configured credentials"))
	case isTransport && transportErr.StatusCode == http.StatusNotFound:
		return common.Classify(common.ErrNotFound, errors.New("image not found in the registry"))
	default:
		return common.Classify(common.ErrUnavailable, errors.New("registry unavailable"))
	}
}

func subjects(descriptor *remote.Descriptor, platform ocispec.Platform, hasPlatform bool) (v1.ImageIndex, []subject, error) {
	root := subject{
		Descriptor: descriptor.Descriptor,
		Digest:     descriptor.Digest.String(),
		Platform:   kit.Ternary(hasPlatform, platforms.Format(platform), ""),
	}
	if !descriptor.MediaType.IsIndex() {
		return nil, []subject{root}, nil
	}

	index, err := descriptor.ImageIndex()
	if err != nil {
		return nil, nil, fmt.Errorf("read image index %s: %w", descriptor.Digest.String(), err)
	}

	indexManifest, err := index.IndexManifest()
	if err != nil {
		return nil, nil, fmt.Errorf("read image index manifest %s: %w", descriptor.Digest.String(), err)
	}

	candidates := make([]subject, 0, len(indexManifest.Manifests)+1)
	if !hasPlatform {
		candidates = append(candidates, root)
	}
	for _, child := range indexManifest.Manifests {
		childPlatform := ocispec.Platform{
			Architecture: kit.FromPtr(child.Platform).Architecture,
			OS:           kit.FromPtr(child.Platform).OS,
			OSVersion:    kit.FromPtr(child.Platform).OSVersion,
			OSFeatures:   kit.FromPtr(child.Platform).OSFeatures,
			Variant:      kit.FromPtr(child.Platform).Variant,
		}
		if child.Annotations[mobyBuildkitAttestation.DockerAnnotationReferenceType] == mobyBuildkitAttestation.DockerAnnotationReferenceTypeDefault ||
			child.ArtifactType == dockerAttestationManifestArtifactType ||
			(hasPlatform && (child.Platform == nil || !platforms.Only(platform).Match(childPlatform))) {
			continue
		}
		candidates = append(candidates, subject{
			Descriptor: child,
			Digest:     child.Digest.String(),
			Platform: cmp.Or(
				kit.Ternary(childPlatform.OS != "" && childPlatform.Architecture != "", platforms.Format(childPlatform), ""),
				kit.Ternary(hasPlatform, platforms.Format(platform), ""),
			),
		})
	}

	seen := make(map[string]struct{}, len(candidates))
	return index, slices.DeleteFunc(candidates, func(candidate subject) bool {
		key := candidate.Digest + "|" + candidate.Platform
		_, duplicate := seen[key]
		seen[key] = struct{}{}
		return candidate.Digest == "" || duplicate
	}), nil
}

func (s *Service) readReferrerAttestations(
	ctx context.Context,
	repository name.Repository,
	target subject,
	remoteOptions []remote.Option,
	query Query,
) ([]types.ImageAttestation, error) {
	referrers, err := remote.Referrers(repository.Digest(target.Digest), remoteOptions...)
	if err != nil {
		if transportErr, ok := errors.AsType[*transport.Error](err); ok &&
			(transportErr.StatusCode == http.StatusNotFound || transportErr.StatusCode == http.StatusMethodNotAllowed) {
			return nil, nil
		}
		return nil, classifyRegistryError(ctx, fmt.Errorf("query image referrers for %s: %w", target.Digest, err))
	}

	manifest, err := referrers.IndexManifest()
	if err != nil {
		return nil, fmt.Errorf("read image referrers for %s: %w", target.Digest, err)
	}

	attestations := make([]types.ImageAttestation, 0, len(manifest.Manifests))
	for _, referrer := range manifest.Manifests {
		referrerDescriptor, getErr := remote.Get(repository.Digest(referrer.Digest.String()), remoteOptions...)
		if getErr != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, classifyRegistryError(ctx, ctxErr)
			}
			slog.WarnContext(ctx, "skipping unreadable image referrer", "subject", target.Digest, "referrer", referrer.Digest.String(), "error", getErr)
			continue
		}

		referrerImage, getErr := referrerDescriptor.Image()
		if getErr != nil {
			continue
		}

		items, getErr := readAttestationImage(ctx, referrerImage, v1.Descriptor{ //exhaustruct:enforce
			MediaType:    cmp.Or(referrer.MediaType, referrerDescriptor.MediaType),
			Size:         referrer.Size,
			Digest:       referrer.Digest,
			Data:         referrer.Data,
			URLs:         referrer.URLs,
			Annotations:  referrer.Annotations,
			Platform:     referrer.Platform,
			ArtifactType: cmp.Or(referrer.ArtifactType, referrerDescriptor.ArtifactType),
		}, target.Platform, query)
		if getErr != nil {
			if errors.Is(getErr, errAttestationLayerTooLarge) {
				return nil, errAttestationLayerTooLarge
			}
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, classifyRegistryError(ctx, ctxErr)
			}
			slog.WarnContext(ctx, "skipping unreadable image referrer", "subject", target.Digest, "referrer", referrer.Digest.String(), "error", getErr)
			continue
		}
		attestations = append(attestations, items...)
	}
	return attestations, nil
}

func readAttestationImage(ctx context.Context, attestationImage v1.Image, artifactDescriptor v1.Descriptor, platform string, query Query) ([]types.ImageAttestation, error) {
	manifest, err := attestationImage.Manifest()
	if err != nil {
		return nil, fmt.Errorf("read attestation manifest %s: %w", artifactDescriptor.Digest.String(), err)
	}

	attestations := make([]types.ImageAttestation, 0, len(manifest.Layers))
	for _, layerDescriptor := range manifest.Layers {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		annotationPredicate := strings.TrimSpace(layerDescriptor.Annotations[inTotoPredicateTypeAnnotation])
		if layerDescriptor.MediaType != inTotoLayerMediaType ||
			(query.PredicateType != "" && annotationPredicate != "" && annotationPredicate != query.PredicateType) {
			continue
		}

		layer, layerErr := attestationImage.LayerByDigest(layerDescriptor.Digest)
		if layerErr != nil {
			return nil, fmt.Errorf("read attestation layer %s: %w", layerDescriptor.Digest.String(), layerErr)
		}

		rawStatement, layerErr := readAttestationLayerBytes(ctx, layer, layerDescriptor.Digest.String(), layerDescriptor.Size)
		if layerErr != nil {
			return nil, layerErr
		}

		var statement attestationStatementEnvelope
		if unmarshalErr := json.Unmarshal(rawStatement, &statement); unmarshalErr != nil {
			return nil, fmt.Errorf("parse attestation statement %s: %w", layerDescriptor.Digest.String(), unmarshalErr)
		}
		if query.PredicateType != "" && cmp.Or(statement.PredicateType, annotationPredicate) != query.PredicateType {
			continue
		}

		attestations = append(attestations, types.ImageAttestation{
			Digest:        layerDescriptor.Digest.String(),
			MediaType:     string(layerDescriptor.MediaType),
			ArtifactType:  cmp.Or(artifactDescriptor.ArtifactType, manifest.ArtifactType),
			PredicateType: cmp.Or(statement.PredicateType, annotationPredicate),
			StatementType: statement.Type,
			Subject:       statement.Subject,
			Platform:      platform,
			Size:          cmp.Or(layerDescriptor.Size, int64(len(rawStatement))),
			Statement:     kit.Ternary(query.IncludeStatement, rawStatement, nil),
		})
	}
	return attestations, nil
}

func readAttestationLayerBytes(ctx context.Context, layer v1.Layer, digest string, size int64) ([]byte, error) {
	if size > maxAttestationLayerBytes {
		return nil, fmt.Errorf("read attestation layer %s: %w", digest, errAttestationLayerTooLarge)
	}
	reader, err := layer.Compressed()
	if err != nil {
		return nil, classifyRegistryError(ctx, fmt.Errorf("open attestation layer %s: %w", digest, err))
	}
	rawStatement, readErr := io.ReadAll(io.LimitReader(reader, maxAttestationLayerBytes+1))
	closeErr := reader.Close()
	switch {
	case readErr != nil:
		return nil, classifyRegistryError(ctx, fmt.Errorf("read attestation layer %s: %w", digest, readErr))
	case closeErr != nil:
		return nil, classifyRegistryError(ctx, fmt.Errorf("close attestation layer %s: %w", digest, closeErr))
	case len(rawStatement) > maxAttestationLayerBytes:
		return nil, fmt.Errorf("read attestation layer %s: %w", digest, errAttestationLayerTooLarge)
	case size > 0 && int64(len(rawStatement)) != size:
		return nil, common.Classify(common.ErrBadRequest, fmt.Errorf("attestation layer %s is %d bytes, descriptor declares %d", digest, len(rawStatement), size))
	}

	statement, err := func() ([]byte, error) {
		switch {
		case len(rawStatement) >= 2 && rawStatement[0] == 0x1f && rawStatement[1] == 0x8b:
			gzipReader, gzipErr := gzip.NewReader(bytes.NewReader(rawStatement))
			if gzipErr != nil {
				return nil, gzipErr
			}
			defer func() { _ = gzipReader.Close() }()
			decompressed, gzipErr := io.ReadAll(io.LimitReader(gzipReader, maxAttestationLayerBytes+1))
			if gzipErr == nil && len(decompressed) > maxAttestationLayerBytes {
				return nil, errAttestationLayerTooLarge
			}
			return decompressed, gzipErr
		case len(rawStatement) >= 4 && rawStatement[0] == 0x28 && rawStatement[1] == 0xb5 && rawStatement[2] == 0x2f && rawStatement[3] == 0xfd:
			decoder, decoderErr := zstdDecoder()
			if decoderErr != nil {
				return nil, decoderErr
			}
			decompressed, decodeErr := decoder.DecodeAll(rawStatement, nil)
			if errors.Is(decodeErr, zstd.ErrDecoderSizeExceeded) {
				return nil, errAttestationLayerTooLarge
			}
			return decompressed, decodeErr
		default:
			return rawStatement, nil
		}
	}()
	if err != nil {
		return nil, common.Classify(common.ErrBadRequest, fmt.Errorf("decompress attestation layer %s: %w", digest, err))
	}
	return statement, nil
}
