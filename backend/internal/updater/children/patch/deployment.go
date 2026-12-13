package patch

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/containerd/errdefs"

	"kit.getarcane.app/updater/refs"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/types/v3"
)

func (s *Service) decide(ctx context.Context, action string, row types.PatchDeployment, group *workload, restart restartFunc) ([]types.UpdaterResourceResult, error) {
	if row.Status == "pending" && action == "reject" {
		return nil, s.save(ctx, transition(row, "rejected", ""))
	}
	if group == nil || group.policy != "approval" && group.policy != "automatic" {
		return nil, common.Classify(common.ErrConflict, errors.New("workload is not running or is excluded from updates"))
	}
	if action == "approve" && row.Status == "pending" {
		if err := s.settings.RequireFeature(ctx, types.FeatureVulnerabilityManagement); err != nil {
			return nil, err
		}
		if !s.settings.GetBoolSetting(ctx, "imageAutoPatchDeploy") || group.imageID != row.PreviousImageID || group.ref != row.PreviousRef {
			return nil, common.Classify(common.ErrConflict, errors.New("deployment is disabled or the workload changed since this patch was proposed"))
		}
		if err := s.images.CheckPatchDeployment(ctx, row.PatchedRef, row.PatchedImageID); err != nil {
			return nil, err
		}
		return s.apply(ctx, []types.PatchDeployment{row}, map[string]*workload{row.Workload: group}, restart)
	}
	if action != "rollback" || row.Status != "deployed" || row.RollbackRef == "" || group.imageID != row.PatchedImageID ||
		refs.NormalizeImageUpdateRef(group.ref) != refs.NormalizeImageUpdateRef(row.PatchedRef) {
		return nil, common.Classify(common.ErrConflict, errors.New("patch action no longer applies to this workload"))
	}
	containers := make(map[string]string, len(group.ids))
	for _, id := range group.ids {
		containers[id] = row.Workload
	}
	results, err := restart(ctx, Plan{
		Containers: containers,
		Targets:    map[string]string{group.ref: row.RollbackRef},
		Pins:       map[string]string{row.RollbackRef: row.PreviousImageID},
	})
	if err != nil {
		return nil, err
	}
	if checkErr := checkDeployment(results); checkErr != nil {
		return nil, checkErr
	}
	return results, s.save(context.WithoutCancel(ctx), transition(row, "rolled_back", row.RollbackRef))
}

func checkDeployment(results []types.UpdaterResourceResult) error {
	if len(results) == 0 {
		return common.Classify(common.ErrConflict, errors.New("no matching workload was updated"))
	}
	for _, result := range results {
		if result.Status != types.UpdaterStatusUpdated && result.Status != types.UpdaterStatusRestarted {
			return common.Classify(common.ErrConflict, fmt.Errorf("%s: %s %s", result.ResourceName, result.Status, result.Error))
		}
	}
	return nil
}

func transition(row types.PatchDeployment, status, rollbackRef string) types.PatchDeployment {
	return types.PatchDeployment{ //exhaustruct:enforce
		ID:              row.ID,
		PatchID:         row.PatchID,
		Workload:        row.Workload,
		SourceRef:       row.SourceRef,
		PreviousRef:     row.PreviousRef,
		PreviousImageID: row.PreviousImageID,
		PatchedRef:      row.PatchedRef,
		PatchedImageID:  row.PatchedImageID,
		Status:          status,
		RollbackRef:     rollbackRef,
	}
}

// A mutable tag may already have moved. Preserve the actual running image in the same repository.
func (s *Service) rollbackRef(ctx context.Context, row types.PatchDeployment) (string, error) {
	id, err := s.images.LocalImageID(ctx, row.PreviousRef)
	if err != nil && !errdefs.IsNotFound(err) {
		return "", err
	}
	if id == row.PreviousImageID {
		return row.PreviousRef, nil
	}
	ref, err := refs.NormalizeReference(row.PreviousRef)
	if err != nil {
		return "", err
	}
	tag := types.ImageTagRequest{Repository: ref.RegistryHost + "/" + ref.Repository, Tag: "arcane-rollback-" + strings.TrimPrefix(row.PreviousImageID, "sha256:")}
	if tagErr := s.images.TagImage(ctx, row.PreviousImageID, tag, types.SystemUser); tagErr != nil {
		return "", tagErr
	}
	return tag.Repository + ":" + tag.Tag, nil
}

func (s *Service) apply(ctx context.Context, rows []types.PatchDeployment, groups map[string]*workload, restart restartFunc) ([]types.UpdaterResourceResult, error) {
	plan := Plan{Containers: map[string]string{}, Targets: map[string]string{}, Pins: map[string]string{}}
	prepared := make(map[string]types.PatchDeployment)
	for _, row := range rows {
		backup, err := s.rollbackRef(ctx, row)
		if err != nil {
			return nil, fmt.Errorf("retain previous image for %s: %w", row.Workload, err)
		}
		prepared[row.Workload] = transition(row, "deployed", backup)
		for _, id := range groups[row.Workload].ids {
			plan.Containers[id] = row.Workload
		}
		plan.Targets[row.PreviousRef] = row.PatchedRef
		plan.Pins[row.PatchedRef] = row.PatchedImageID
	}
	results, err := restart(ctx, plan)
	if err != nil {
		return nil, err
	}
	byWorkload := make(map[string][]types.UpdaterResourceResult)
	for _, result := range results {
		name := plan.Containers[result.ResourceID]
		byWorkload[name] = append(byWorkload[name], result)
	}
	for name, row := range prepared {
		if checkDeployment(byWorkload[name]) != nil {
			continue
		}
		if saveErr := s.save(context.WithoutCancel(ctx), row); saveErr != nil {
			return results, saveErr
		}
	}
	return results, nil
}
