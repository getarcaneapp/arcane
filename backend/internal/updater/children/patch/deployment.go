package patch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/containerd/errdefs"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyClient "github.com/moby/moby/client"

	"kit.getarcane.app/docker/compat"
	"kit.getarcane.app/updater/refs"

	"getarcane.dev/arcane/v3/internal/common"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	"getarcane.dev/types/v3"
)

func (s *Service) decide(ctx context.Context, action string, row types.PatchDeployment, group *workload, restart restartFunc) ([]types.UpdaterResourceResult, error) {
	if row.Status == "pending" && action == "reject" {
		return nil, s.save(ctx, transition(row, "rejected", "", ""))
	}
	if group == nil || group.policy != "approval" && group.policy != "automatic" {
		return nil, common.Classify(common.ErrConflict, errors.New("workload is not running or is excluded from updates"))
	}
	// Approving a failed row is the manual retry.
	if action == "approve" && (row.Status == "pending" || row.Status == "failed") {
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
	// A failed row keeps its rollback ref only when the workload was left on the patched image.
	if action != "rollback" || (row.Status != "deployed" && row.Status != "failed") || row.RollbackRef == "" || group.imageID != row.PatchedImageID ||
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
	return results, s.save(context.WithoutCancel(ctx), transition(row, "rolled_back", row.RollbackRef, ""))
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

func transition(row types.PatchDeployment, status, rollbackRef, failure string) types.PatchDeployment {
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
		Error:           failure,
	}
}

// A later pull can move the previous tag even if that update never deploys.
func (s *Service) rollbackRef(ctx context.Context, row types.PatchDeployment) (string, error) {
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
		prepared[row.Workload] = transition(row, "deployed", backup, "")
		for _, id := range groups[row.Workload].ids {
			plan.Containers[id] = row.Workload
		}
		plan.Targets[row.PreviousRef] = row.PatchedRef
		plan.Pins[row.PatchedRef] = row.PatchedImageID
	}
	ids := slices.Collect(maps.Keys(plan.Containers))
	before := s.states(ctx, ids)
	results, err := restart(ctx, plan)
	byWorkload := make(map[string][]types.UpdaterResourceResult)
	for _, result := range results {
		name := plan.Containers[result.ResourceID]
		byWorkload[name] = append(byWorkload[name], result)
	}
	failures := make(map[string]error)
	for name := range prepared {
		if checkErr := checkDeployment(byWorkload[name]); checkErr != nil {
			failures[name] = checkErr
		}
	}
	// A failed result alone does not say whether anything was restarted, so read the state back.
	var current map[string]*workload
	var after map[string]*mobyContainer.State
	if len(failures) > 0 {
		stateCtx := context.WithoutCancel(ctx)
		var stateErr error
		if current, stateErr = s.workloads(stateCtx); stateErr != nil {
			slog.WarnContext(ctx, "failed to read workloads after patch deployment", "error", stateErr)
		}
		after = s.states(stateCtx, ids)
	}
	for name, row := range prepared {
		if checkErr := failures[name]; checkErr != nil {
			group := current[name]
			patched := group != nil && (group.policy == "approval" || group.policy == "automatic") && group.imageID == row.PatchedImageID &&
				refs.NormalizeImageUpdateRef(group.ref) == refs.NormalizeImageUpdateRef(row.PatchedRef)
			switch {
			// Compose can report a project error after the patched service is already running and healthy.
			case patched && healthy(s.states(context.WithoutCancel(ctx), group.ids), group.ids):
				slog.WarnContext(ctx, "patch deployed despite restart error", "workload", name, "error", checkErr)
			// Left on the patched image but not healthy: keep the rollback ref so the row can be rolled back.
			case patched:
				row = transition(row, "failed", row.RollbackRef, checkErr.Error())
			// A restart that began is terminal for scheduled runs; only a manual retry or a newer patch redeploys.
			case restartBegan(before, after, groups[name].ids):
				row = transition(row, "failed", "", checkErr.Error())
			// Nothing was restarted, so the row stays pending and the next run tries again.
			default:
				continue
			}
		}
		if saveErr := s.save(context.WithoutCancel(ctx), row); saveErr != nil {
			return results, saveErr
		}
	}
	return results, err
}

// states maps each container to its state, nil when it is gone; unreadable containers are left out.
func (s *Service) states(ctx context.Context, ids []string) map[string]*mobyContainer.State {
	states := make(map[string]*mobyContainer.State, len(ids))
	for _, id := range ids {
		// The compat inspect decodes network addresses the typed client rejects, as the restart itself does.
		result, err := s.client.Call(ctx, dockerInternal.TimeoutContainer, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerInspectResult, error) {
			return compat.ContainerInspectWithCompatibility(ctx, dockerClient, id, mobyClient.ContainerInspectOptions{})
		})
		switch {
		case errdefs.IsNotFound(err):
			states[id] = nil
		case err == nil && result.Container.State != nil:
			states[id] = result.Container.State
		}
	}
	return states
}

func restartBegan(before, after map[string]*mobyContainer.State, ids []string) bool {
	return slices.ContainsFunc(ids, func(id string) bool {
		// A container that was already gone or unreadable before the restart was not touched by it.
		was := before[id]
		now, seen := after[id]
		return was != nil && seen && (now == nil || was.StartedAt != now.StartedAt)
	})
}

func healthy(states map[string]*mobyContainer.State, ids []string) bool {
	return !slices.ContainsFunc(ids, func(id string) bool {
		state := states[id]
		return state == nil || (state.Health != nil && state.Health.Status != mobyContainer.NoHealthcheck && state.Health.Status != mobyContainer.Healthy)
	})
}
