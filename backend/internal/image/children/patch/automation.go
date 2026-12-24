package patch

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/containerd/errdefs"

	mobyClient "github.com/moby/moby/client"

	"kit.getarcane.app/updater/refs"

	"getarcane.dev/arcane/v3/internal/common"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	vulnerabilityInternal "getarcane.dev/arcane/v3/internal/vulnerability"
	"getarcane.dev/types/v3"
)

// A recorded output is tracked only while its tag still exists locally.
func (s *Service) automationTargets(ctx context.Context, envID string, scanned []Target) ([]Target, error) {
	cfg := s.settingsService.GetSettingsConfig()
	refresh, deploy := cfg.ImageAutoPatchRefresh.IsTrue(), cfg.ImageAutoPatchDeploy.IsTrue()
	if !refresh && !deploy {
		return scanned, nil
	}
	images, err := s.dockerService.ListImages(ctx)
	if err != nil {
		return nil, err
	}
	local := make(map[string]string)
	for _, image := range images {
		for _, tag := range image.RepoTags {
			if !refs.IsImmutableReference(tag) {
				local[refs.NormalizeImageUpdateRef(tag)] = image.ID
			}
		}
	}
	var history []ImagePatchRecord
	latest := s.db.Model(&ImagePatchRecord{}).
		Select("*, ROW_NUMBER() OVER (PARTITION BY patched_ref ORDER BY created_at DESC, id DESC) AS position").
		Where("environment_id = ? AND status = ?", envID, types.PatchStatusCompleted)
	if err = s.db.WithContext(ctx).Table("(?) AS history", latest).Where("position = 1").Order("created_at DESC, id DESC").Find(&history).Error; err != nil {
		return nil, fmt.Errorf("load patch sources: %w", err)
	}
	return planTargets(scanned, history, local, cfg.ImageAutoPatchSources.Value, refresh, deploy), nil
}

func planTargets(scanned []Target, history []ImagePatchRecord, local map[string]string, sources string, refresh, deploy bool) []Target {
	allowed := make(map[string]bool)
	for source := range strings.SplitSeq(sources, ",") {
		allowed[refs.NormalizeImageUpdateRef(strings.TrimSpace(source))] = true
	}
	eligible := func(key string) bool { return key != "" && (strings.TrimSpace(sources) == "" || allowed[key]) }
	pending := make(map[string]string)
	for _, target := range scanned {
		source := refs.NormalizeImageUpdateRef(target.ImageName)
		if local[source] == target.ImageID {
			pending[source] = target.ImageID
		}
	}
	tracked := make(map[string]bool)
	var targets []Target
	for _, record := range history {
		source, output := refs.NormalizeImageUpdateRef(record.OriginalRef), refs.NormalizeImageUpdateRef(record.PatchedRef)
		if !eligible(source) || local[output] == "" || source == output || refs.IsDigestPinnedReference(record.OriginalRef) {
			continue
		}
		tracked[source] = true
		if record.PatchedImageID != "" && local[output] != record.PatchedImageID {
			continue
		}
		canDeploy := deploy && record.PatchedImageID != "" && local[source] == record.OriginalImageID
		if refresh || pending[source] != "" || canDeploy {
			targets = append(targets, Target{
				ImageID:   pending[source],
				ImageName: record.OriginalRef,
				Previous:  new(record.ToDto()),
				Refresh:   refresh,
				Deploy:    deploy,
			})
		}
	}
	for _, target := range scanned {
		source := refs.NormalizeImageUpdateRef(target.ImageName)
		if !tracked[source] && pending[source] == target.ImageID {
			targets = append(targets, Target{
				ImageID:   target.ImageID,
				ImageName: target.ImageName,
				Refresh:   refresh && eligible(source),
				Deploy:    deploy && eligible(source),
			})
		}
	}
	return targets
}

func (s *Service) tag(ctx context.Context, source, target string) error {
	_, err := s.dockerService.Call(ctx, dockerInternal.TimeoutImage, func(ctx context.Context, client *mobyClient.Client) (mobyClient.ImageTagResult, error) {
		return client.ImageTag(ctx, mobyClient.ImageTagOptions{Source: source, Target: target})
	})
	if err != nil {
		return fmt.Errorf("tag %s as %s: %w", source, target, err)
	}
	return nil
}

func (s *Service) removeStage(ctx context.Context, ref string) {
	if common.HasDotSegment(ref) {
		return
	}
	_, err := s.dockerService.Call(ctx, dockerInternal.TimeoutImage, func(ctx context.Context, client *mobyClient.Client) (mobyClient.ImageRemoveResult, error) {
		return client.ImageRemove(ctx, ref, mobyClient.ImageRemoveOptions{PruneChildren: false})
	})
	if err != nil && !errdefs.IsNotFound(err) {
		slog.WarnContext(ctx, "failed to remove staged patch tag", "ref", ref, "error", err)
	}
}

func (s *Service) promote(ctx context.Context, record *ImagePatchRecord, output, activityID string) error {
	inspect := func(ref string) (mobyClient.ImageInspectResult, error) {
		if common.HasDotSegment(ref) {
			return mobyClient.ImageInspectResult{}, common.ErrDotSegmentReference
		}
		return s.dockerService.Call(ctx, dockerInternal.TimeoutImage, func(ctx context.Context, client *mobyClient.Client) (mobyClient.ImageInspectResult, error) {
			return client.ImageInspect(ctx, ref)
		})
	}
	candidate, err := inspect(output)
	if err != nil {
		return fmt.Errorf("inspect staged patch: %w", err)
	}
	scan, err := s.vulnerabilityService.ScanImageAndWait(ctx, record.EnvironmentID, candidate.ID, scheduledPatchUser)
	if err != nil {
		return fmt.Errorf("verify staged patch: %w", err)
	}
	if scan.Status != types.VulnerabilityScanStatusCompleted || scan.Summary == nil || scan.ImageID != candidate.ID {
		return errors.New("incomplete verification scan of staged patch")
	}
	if gate := vulnerabilityInternal.NewUpdateGate(ctx, s.settingsService); gate.Enabled {
		if gateErr := gate.Evaluate(*scan.Summary); gateErr != nil {
			return gateErr
		}
	}
	previous, err := inspect(record.PatchedRef)
	if err != nil && !errdefs.IsNotFound(err) {
		return fmt.Errorf("inspect previous patch: %w", err)
	}
	if err == nil && previous.ID != candidate.ID {
		backup := fmt.Sprintf("arcane-rollback:%x", sha256.Sum256([]byte(record.PatchedRef)))
		s.appendPatchActivity(ctx, activityID, 97, "Saving previous image as "+backup)
		if tagErr := s.tag(ctx, previous.ID, backup); tagErr != nil {
			return tagErr
		}
	}
	if err = s.db.WithContext(ctx).Model(record).UpdateColumn("patched_image_id", candidate.ID).Error; err != nil {
		return fmt.Errorf("record verified image: %w", err)
	}
	if tagErr := s.tag(ctx, candidate.ID, record.PatchedRef); tagErr != nil {
		return tagErr
	}
	// Clean releases share one scan with their source. Do not hide it under the staging tag.
	scanRef := record.PatchedRef
	if candidate.ID == record.OriginalImageID {
		scanRef = record.OriginalRef
	}
	if renameErr := s.db.WithContext(ctx).Model(&vulnerabilityInternal.VulnerabilityScanRecord{}).
		Where("id = ? AND image_name LIKE ?", candidate.ID, "%:arcane-stage-%").UpdateColumn("image_name", scanRef).Error; renameErr != nil {
		slog.WarnContext(ctx, "failed to update patch verification scan name", "patchId", record.ID, "error", renameErr)
	}
	return nil
}
