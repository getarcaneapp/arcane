package imageref

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"github.com/cenkalti/backoff/v7"

	mobyClient "github.com/moby/moby/client"

	"kit.getarcane.app/docker"
	"kit.getarcane.app/updater/refs"

	"getarcane.dev/arcane/v3/pkg/registry"
)

func Pull(ctx context.Context, dockerClient *mobyClient.Client, image string, options mobyClient.ImagePullOptions, progress io.Writer) (pullErr, streamErr error) {
	_, _ = backoff.Retry(ctx, func() (struct{}, error) {
		var reader mobyClient.ImagePullResponse
		reader, pullErr = dockerClient.ImagePull(ctx, image, options)
		streamErr = nil
		if pullErr == nil {
			streamErr = docker.RenderJSONMessageStream(reader, progress)
			_ = reader.Close()
		}
		attemptErr := errors.Join(pullErr, streamErr)
		if attemptErr == nil || !registry.IsRateLimitErrorString(attemptErr.Error()) {
			return struct{}{}, backoff.Permanent(attemptErr)
		}
		slog.WarnContext(ctx, "Docker ImagePull rate limited by registry", "image", image, "error", attemptErr.Error())
		return struct{}{}, registry.RateLimitRetryError(attemptErr)
	}, backoff.WithBackOff(registry.RateLimitBackOff()), backoff.WithMaxTries(5))
	// A wait cut short by ctx must surface the cancellation, not the stale rate-limit error.
	if attemptErr := errors.Join(pullErr, streamErr); ctx.Err() != nil && attemptErr != nil && registry.IsRateLimitErrorString(attemptErr.Error()) {
		return context.Cause(ctx), nil
	}
	return pullErr, streamErr
}

// PullAsTag runs pull for the immutable pulled reference, tags it as selected,
// and verifies the tag resolves to the pulled image. Both must name the same
// repository. The digest name is kept on purpose: removing it deletes the image
// on the containerd image store.
func PullAsTag(ctx context.Context, dockerClient *mobyClient.Client, pulled, selected string, pull func(context.Context) error) error {
	pulledRef, err := refs.NormalizeReference(pulled)
	if err != nil {
		return err
	}
	selectedRef, err := refs.NormalizeReference(selected)
	if err != nil {
		return err
	}
	if pulledRef.RegistryHost != selectedRef.RegistryHost || pulledRef.Repository != selectedRef.Repository {
		return fmt.Errorf("pulled image %s does not belong to repository of %s", pulled, selected)
	}

	if pullErr := pull(ctx); pullErr != nil {
		return pullErr
	}
	if _, tagErr := dockerClient.ImageTag(ctx, mobyClient.ImageTagOptions{Source: pulled, Target: selected}); tagErr != nil {
		return tagErr
	}
	pulledInspect, err := dockerClient.ImageInspect(ctx, pulled)
	if err != nil {
		return fmt.Errorf("inspect pulled image: %w", err)
	}
	selectedInspect, err := dockerClient.ImageInspect(ctx, selected)
	if err != nil {
		return fmt.Errorf("inspect tagged image: %w", err)
	}
	if pulledInspect.ID != selectedInspect.ID {
		return fmt.Errorf("%s resolves to %s after tagging, expected %s", selected, selectedInspect.ID, pulledInspect.ID)
	}
	return nil
}
