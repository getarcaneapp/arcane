package image

import (
	"context"
	"errors"
	"fmt"

	"github.com/containerd/errdefs"

	"kit.getarcane.app/updater/refs"

	"getarcane.dev/arcane/v3/internal/image/children/patch"
	imageupdateInternal "getarcane.dev/arcane/v3/internal/imageupdate"
	vulnerabilityInternal "getarcane.dev/arcane/v3/internal/vulnerability"
	"getarcane.dev/types/v3"
)

func (s *ImageService) patchScheduledImage(ctx context.Context, target patch.Target, recordID string) (patchSlot, error) {
	var scan *types.VulnerabilityScanResult
	if target.Refresh && target.Previous != nil && s.settingsService.GetBoolSetting(ctx, "imageAutoPatchRefresh") {
		id, err := s.refreshPatchSource(ctx, target.ImageName)
		if err != nil {
			return patchSlot{}, fmt.Errorf("refresh %s: %w", target.ImageName, err)
		}
		if id != target.Previous.OriginalImageID {
			scan, err = s.vulnerabilityService.ScanImageAndWait(ctx, types.LocalDockerEnvironmentID, id, types.SystemUser)
			if err != nil {
				return patchSlot{}, fmt.Errorf("scan upstream image: %w", err)
			}
			if scan.Status != types.VulnerabilityScanStatusCompleted || scan.ImageID != id {
				return patchSlot{}, errors.New("upstream image scan did not complete")
			}
			target = patch.Target{
				ImageID:   id,
				ImageName: target.ImageName,
				Previous:  target.Previous,
				Refresh:   true,
				Deploy:    target.Deploy,
			}
		}
	}
	if target.ImageID == "" {
		if target.Deploy && target.Previous != nil && target.Previous.PatchedImageID != "" {
			if err := s.RequireLocalImage(ctx, target.ImageName, target.Previous.OriginalImageID); err != nil {
				return patchSlot{}, err
			}
			if gateErr := s.CheckPatchDeployment(ctx, target.Previous.PatchedRef, target.Previous.PatchedImageID); gateErr != nil {
				return patchSlot{}, gateErr
			}
			return patchSlot{Unchanged: true, Deployment: target.Previous}, nil
		}
		return patchSlot{Unchanged: true}, nil
	}
	record, err := s.patch.PatchTarget(ctx, target, recordID, scan)
	if err != nil {
		return patchSlot{}, err
	}
	if target.Deploy {
		return patchSlot{Deployment: record}, nil
	}
	return patchSlot{}, nil
}

// A saved patch may predate the current gate or have lost its tag while awaiting approval.
func (s *ImageService) CheckPatchDeployment(ctx context.Context, ref, imageID string) error {
	if err := s.RequireLocalImage(ctx, ref, imageID); err != nil {
		return err
	}
	return vulnerabilityInternal.NewUpdateGate(ctx, s.settingsService).Check(ctx, s.vulnerabilityService, imageID, types.SystemUser)
}

func (s *ImageService) refreshPatchSource(ctx context.Context, source string) (string, error) {
	pullRef := source
	id, err := s.LocalImageID(ctx, source)
	if err != nil && !errdefs.IsNotFound(err) {
		return "", err
	}
	if err == nil {
		result, checkErr := s.imageUpdateService.CheckImageUpdate(ctx, source)
		if checkErr != nil {
			return "", checkErr
		}
		// Container tag policies must not change the tracked upstream tag.
		if result.ImageUpdate != nil {
			result = result.ImageUpdate
		}
		if result.Error != "" {
			return "", errors.New(result.Error)
		}
		if result.UpdateType != imageupdateInternal.UpdateTypeDigest {
			return "", errors.New("upstream is not a registry image")
		}
		if !result.HasUpdate {
			return id, nil
		}
		ref, parseErr := refs.NormalizeReference(source)
		if parseErr != nil {
			return "", parseErr
		}
		if result.LatestDigest == "" {
			return "", errors.New("registry returned no upstream digest")
		}
		pullRef = ref.RegistryHost + "/" + ref.Repository + "@" + result.LatestDigest
	}
	if pullErr := s.Pull(ctx, PullRequest{Ref: pullRef, Tag: source, User: types.SystemUser}); pullErr != nil {
		return "", fmt.Errorf("pull upstream image: %w", pullErr)
	}
	return s.LocalImageID(ctx, source)
}
