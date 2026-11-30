package recovery

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker/compat"
	"kit.getarcane.app/updater"
	"kit.getarcane.app/updater/refs"

	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	"getarcane.dev/arcane/v3/internal/scheduler/jobcontext"
	"getarcane.dev/arcane/v3/pkg/imageref"
	"getarcane.dev/types/v3"
)

type (
	Service struct {
		dockerService  *dockerInternal.DockerClientService
		images         remoteDigester
		pendingUpdates func(ctx context.Context) ([]updater.ImageUpdateRecord, error)
		activityID     func(ctx context.Context) string
		acquireUpdate  func(ctx context.Context, ids []string) (context.Context, func(), error)
		applyPending   func(ctx context.Context, options types.UpdaterOptions) (*types.UpdaterResult, error)
	}

	remoteDigester interface {
		RemoteDigest(ctx context.Context, imageRef string, credentials []types.ContainerRegistryCredential) (string, error)
	}

	frozenPendingKey struct{}
	frozenSingleKey  struct{}
	frozenUpdatePlan struct {
		Records []updater.ImageUpdateRecord
		Targets []types.FrozenUpdateTarget
	}

	frozenSingle struct {
		Target  *types.FrozenUpdateTarget
		Persist func() error
	}

	ServiceParams struct {
		DockerService  *dockerInternal.DockerClientService
		Images         remoteDigester
		PendingUpdates func(ctx context.Context) ([]updater.ImageUpdateRecord, error)
		ActivityID     func(ctx context.Context) string
		AcquireUpdate  func(ctx context.Context, ids []string) (context.Context, func(), error)
		ApplyPending   func(ctx context.Context, options types.UpdaterOptions) (*types.UpdaterResult, error)
	}
)

var errNoFrozenPlan = errors.New("interrupted update has no frozen target plan")

func NewService(p ServiceParams) *Service {
	return &Service{
		dockerService:  p.DockerService,
		images:         p.Images,
		pendingUpdates: p.PendingUpdates,
		activityID:     p.ActivityID,
		acquireUpdate:  p.AcquireUpdate,
		applyPending:   p.ApplyPending,
	}
}

func (s *Service) FrozenRecords(ctx context.Context) ([]updater.ImageUpdateRecord, bool) {
	plan, ok := ctx.Value(frozenPendingKey{}).(*frozenUpdatePlan)
	if !ok {
		return nil, false
	}
	return slices.Clone(plan.Records), true
}

func (s *Service) WithSingleTarget(ctx context.Context, target *types.FrozenUpdateTarget, persist func() error) context.Context {
	return context.WithValue(ctx, frozenSingleKey{}, &frozenSingle{Target: target, Persist: persist})
}

func (s *Service) VerifyResult(ctx context.Context, resourceID string) error {
	plan, ok := ctx.Value(frozenPendingKey{}).(*frozenUpdatePlan)
	if !ok {
		return nil
	}
	index := slices.IndexFunc(plan.Targets, func(target types.FrozenUpdateTarget) bool { return target.ContainerID == resourceID })
	if index < 0 {
		return nil
	}
	confirmed, _, err := s.ConfirmTarget(ctx, plan.Targets[index])
	if err != nil {
		return err
	}
	if !confirmed {
		return errors.New("updater result does not confirm the frozen desired image")
	}
	return nil
}

func (s *Service) FreezePending(ctx context.Context, run types.SchedulerRun, excluded map[string]bool, deferred func(updater.ImageUpdateRecord, mobyContainer.Summary) bool) (context.Context, error) {
	if _, ok := ctx.Value(frozenPendingKey{}).(*frozenUpdatePlan); ok {
		return ctx, nil
	}
	existing, found, err := frozenPlan(run)
	if err != nil {
		return context.WithValue(ctx, frozenPendingKey{}, &existing), err
	}
	if found {
		unsettled, unsettledErr := s.Unsettled(run)
		if unsettledErr != nil || unsettled > 0 {
			return context.WithValue(ctx, frozenPendingKey{}, &existing), unsettledErr
		}
	}
	records, err := s.pendingUpdates(ctx)
	if err != nil {
		return ctx, err
	}
	records = slices.DeleteFunc(records, func(record updater.ImageUpdateRecord) bool {
		return !record.HasUpdate || excluded[refs.NormalizeImageUpdateRef(record.ImageRef())] || excluded[record.ContainerID]
	})
	failures := map[string]error{}
	digests := map[string]string{}
	selected := make([]updater.ImageUpdateRecord, 0, len(records))
	var targets []types.FrozenUpdateTarget
	type candidateTarget struct {
		record    updater.ImageUpdateRecord
		candidate mobyContainer.Summary
	}
	var pairs []candidateTarget
	if len(records) > 0 {
		listed, listErr := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerListResult, error) {
			return dockerClient.ContainerList(ctx, mobyClient.ContainerListOptions{All: false})
		})
		if listErr != nil {
			return ctx, listErr
		}
		candidateRefs := make(map[string]string, len(listed.Items))
		for _, candidate := range listed.Items {
			configured, _ := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (string, error) {
				return imageref.ConfiguredImage(ctx, dockerClient, candidate), nil
			})
			candidateRefs[candidate.ID] = refs.NormalizeImageUpdateRef(configured)
		}
		pairIndex := map[string]int{}
		for _, record := range records {
			for _, candidate := range listed.Items {
				if isExcludedCandidate(excluded, candidate) || (record.ContainerID != "" && record.ContainerID != candidate.ID) {
					continue
				}
				if record.ContainerID == "" && candidateRefs[candidate.ID] != refs.NormalizeImageUpdateRef(record.ImageRef()) {
					continue
				}
				if deferred(record, candidate) {
					continue
				}
				if idx, exists := pairIndex[candidate.ID]; exists {
					if record.CheckTime.After(pairs[idx].record.CheckTime) {
						pairs[idx] = candidateTarget{record: record, candidate: candidate}
					}
					continue
				}
				pairIndex[candidate.ID] = len(pairs)
				pairs = append(pairs, candidateTarget{record: record, candidate: candidate})
			}
		}
	}
	s.reconcileFrozenDigests(ctx, func() []updater.ImageUpdateRecord {
		eligible := make([]updater.ImageUpdateRecord, 0, len(pairs))
		for _, pair := range pairs {
			eligible = append(eligible, pair.record)
		}
		return eligible
	}(), digests)
	for _, pair := range pairs {
		target, frozenRecord, freezeRecordTargetErr := s.freezeRecordTarget(ctx, pair.record, pair.candidate.ID, digests)
		if freezeRecordTargetErr != nil {
			failures[pair.candidate.ID] = freezeRecordTargetErr
			continue
		}
		selected = append(selected, frozenRecord)
		targets = append(targets, *target)
	}
	plan := frozenUpdatePlan{Records: selected, Targets: targets}
	raw, err := json.Marshal(plan)
	if err != nil {
		return ctx, err
	}
	activityID := s.activityID(ctx)
	// Failures are recorded before the plan, since a delivery that finds the plan never plans again.
	for containerID, freezeErr := range failures {
		if failedProgressErr := jobcontext.Progress(ctx, types.TargetOutcome{
			ID:           containerID,
			ResourceType: "container",
			Status:       types.RunStatusFailed,
			Message:      "Update could not be planned: " + freezeErr.Error(),
			ActivityID:   activityID,
		}); failedProgressErr != nil {
			return ctx, failedProgressErr
		}
	}
	if progressErr := jobcontext.Progress(ctx, types.TargetOutcome{
		ID:           "auto-update",
		ResourceType: "update-batch",
		Status:       types.RunStatusRunning,
		RecoveryData: raw,
		ActivityID:   activityID,
	}); progressErr != nil {
		return ctx, progressErr
	}
	for _, target := range plan.Targets {
		if queuedProgressErr := jobcontext.Progress(ctx, types.TargetOutcome{
			ID:           target.ContainerID,
			ResourceType: "container",
			Status:       types.RunStatusQueued,
		}); queuedProgressErr != nil {
			return ctx, queuedProgressErr
		}
	}
	return context.WithValue(ctx, frozenPendingKey{}, &plan), nil
}

func isExcludedCandidate(excluded map[string]bool, candidate mobyContainer.Summary) bool {
	if excluded[candidate.ID] {
		return true
	}
	return slices.ContainsFunc(candidate.Names, func(name string) bool {
		return excluded[strings.TrimPrefix(name, "/")]
	})
}

// reconcileFrozenDigests ensures eligible non-tag targets sharing a normalized image
// reference freeze the same desired digest even when older image records remain pending.
func (s *Service) reconcileFrozenDigests(ctx context.Context, records []updater.ImageUpdateRecord, digests map[string]string) {
	type digestCandidate struct {
		rawRef     string
		digest     string
		conflicted bool
		newest     updater.ImageUpdateRecord
	}
	candidates := map[string]*digestCandidate{}
	for _, record := range records {
		if record.IsTagUpdate() {
			continue
		}
		pinned := kit.FromPtr(record.LatestDigest)
		if pinned == "" {
			continue
		}
		normRef := refs.NormalizeImageUpdateRef(record.NewImageRef())
		entry, exists := candidates[normRef]
		if !exists {
			candidates[normRef] = &digestCandidate{
				rawRef:     record.NewImageRef(),
				digest:     pinned,
				conflicted: false,
				newest:     record,
			}
			continue
		}
		if entry.digest != pinned {
			entry.conflicted = true
		}
		if record.CheckTime.After(entry.newest.CheckTime) {
			entry.newest = record
			entry.digest = pinned
		}
	}
	for normRef, entry := range candidates {
		if !entry.conflicted {
			digests[normRef] = entry.digest
			continue
		}
		if s.images != nil {
			if resolved, err := s.images.RemoteDigest(ctx, entry.rawRef, nil); err == nil && resolved != "" {
				digests[normRef] = resolved
				continue
			}
		}
		digests[normRef] = kit.FromPtr(entry.newest.LatestDigest)
	}
}

func (s *Service) freezeRecordTarget(
	ctx context.Context,
	record updater.ImageUpdateRecord,
	containerID string,
	digests map[string]string,
) (*types.FrozenUpdateTarget, updater.ImageUpdateRecord, error) {
	frozen, err := s.FreezeContainer(ctx, containerID)
	if err != nil {
		return nil, record, err
	}
	normNewRef := refs.NormalizeImageUpdateRef(record.NewImageRef())
	digest, err := func() (string, error) {
		if resolved, ok := digests[normNewRef]; ok {
			return resolved, nil
		}
		if pinned := kit.Ternary(record.IsTagUpdate(), "", kit.FromPtr(record.LatestDigest)); pinned != "" {
			return pinned, nil
		}
		return s.images.RemoteDigest(ctx, record.NewImageRef(), nil)
	}()
	if err != nil {
		return nil, record, err
	}
	if digest == "" {
		return nil, record, errors.New("registry returned no desired digest")
	}
	digests[normNewRef] = digest
	return &types.FrozenUpdateTarget{ //exhaustruct:enforce
			ContainerID:          frozen.ContainerID,
			ContainerName:        frozen.ContainerName,
			ComposeProject:       frozen.ComposeProject,
			ComposeService:       frozen.ComposeService,
			ComposeNumber:        frozen.ComposeNumber,
			BaselineImageID:      frozen.BaselineImageID,
			BaselineStartedAt:    frozen.BaselineStartedAt,
			BaselineRestartCount: frozen.BaselineRestartCount,
			BaselineRunning:      frozen.BaselineRunning,
			DesiredImageRef:      record.NewImageRef(),
			DesiredDigest:        digest,
		},
		updater.ImageUpdateRecord{ //exhaustruct:enforce
			ContainerID:    containerID,
			ID:             record.ID,
			Repository:     record.Repository,
			Tag:            record.Tag,
			HasUpdate:      record.HasUpdate,
			UpdateType:     record.UpdateType,
			CurrentVersion: record.CurrentVersion,
			LatestVersion:  record.LatestVersion,
			CurrentDigest:  record.CurrentDigest,
			LatestDigest:   cmp.Or(record.LatestDigest, &digest),
			CheckTime:      record.CheckTime,
			LastError:      record.LastError,
		}, nil
}

func (s *Service) FreezeContainer(ctx context.Context, id string) (*types.FrozenUpdateTarget, error) {
	result, err := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerInspectResult, error) {
		return compat.ContainerInspectWithCompatibility(ctx, dockerClient, id, mobyClient.ContainerInspectOptions{})
	})
	if err != nil {
		return nil, err
	}
	return &types.FrozenUpdateTarget{
		ContainerID:          result.Container.ID,
		ContainerName:        strings.TrimPrefix(result.Container.Name, "/"),
		ComposeProject:       kit.FromPtr(result.Container.Config).Labels["com.docker.compose.project"],
		ComposeService:       kit.FromPtr(result.Container.Config).Labels["com.docker.compose.service"],
		ComposeNumber:        kit.FromPtr(result.Container.Config).Labels["com.docker.compose.container-number"],
		BaselineImageID:      result.Container.Image,
		BaselineStartedAt:    kit.FromPtr(result.Container.State).StartedAt,
		BaselineRestartCount: result.Container.RestartCount,
		BaselineRunning:      kit.FromPtr(result.Container.State).Running,
	}, nil
}

func (s *Service) ResumeTarget(ctx context.Context, target types.FrozenUpdateTarget) (types.FrozenUpdateTarget, bool, error) {
	current, err := s.FreezeContainer(ctx, target.ContainerID)
	if err != nil {
		return target, false, err
	}
	if !target.BaselineRunning || current.BaselineRunning {
		return target, false, nil
	}
	if _, startErr := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerStartResult, error) {
		return dockerClient.ContainerStart(ctx, target.ContainerID, mobyClient.ContainerStartOptions{})
	}); startErr != nil {
		return target, false, startErr
	}
	started, err := s.FreezeContainer(ctx, target.ContainerID)
	if err != nil {
		return target, false, err
	}
	return types.FrozenUpdateTarget{ //exhaustruct:enforce
		ContainerID:          target.ContainerID,
		ContainerName:        target.ContainerName,
		ComposeProject:       target.ComposeProject,
		ComposeService:       target.ComposeService,
		ComposeNumber:        target.ComposeNumber,
		BaselineImageID:      target.BaselineImageID,
		BaselineStartedAt:    started.BaselineStartedAt,
		BaselineRestartCount: started.BaselineRestartCount,
		BaselineRunning:      target.BaselineRunning,
		DesiredImageRef:      target.DesiredImageRef,
		DesiredDigest:        target.DesiredDigest,
	}, true, nil
}

func (s *Service) PreparePull(ctx context.Context, imageRef string) (string, error) {
	if single, ok := ctx.Value(frozenSingleKey{}).(*frozenSingle); ok {
		if single.Target.DesiredImageRef == "" {
			digest, err := s.images.RemoteDigest(ctx, imageRef, nil)
			if err != nil {
				return "", err
			}
			*single.Target = types.FrozenUpdateTarget{ //exhaustruct:enforce
				ContainerID:          single.Target.ContainerID,
				ContainerName:        single.Target.ContainerName,
				ComposeProject:       single.Target.ComposeProject,
				ComposeService:       single.Target.ComposeService,
				ComposeNumber:        single.Target.ComposeNumber,
				BaselineImageID:      single.Target.BaselineImageID,
				BaselineStartedAt:    single.Target.BaselineStartedAt,
				BaselineRestartCount: single.Target.BaselineRestartCount,
				BaselineRunning:      single.Target.BaselineRunning,
				DesiredImageRef:      imageRef,
				DesiredDigest:        digest,
			}
			if persistErr := single.Persist(); persistErr != nil {
				return "", persistErr
			}
		}
		if refs.NormalizeImageUpdateRef(single.Target.DesiredImageRef) != refs.NormalizeImageUpdateRef(imageRef) {
			return "", errors.New("selected image changed after the update was accepted")
		}
		return immutableImage(*single.Target)
	}
	plan, ok := ctx.Value(frozenPendingKey{}).(*frozenUpdatePlan)
	if !ok {
		return imageRef, nil
	}
	immutable := ""
	for _, target := range plan.Targets {
		if refs.NormalizeImageUpdateRef(target.DesiredImageRef) != refs.NormalizeImageUpdateRef(imageRef) {
			continue
		}
		selected, err := immutableImage(target)
		if err != nil {
			return "", err
		}
		if immutable != "" && immutable != selected {
			return "", errors.New("conflicting frozen digests for one image reference")
		}
		immutable = selected
		if progressErr := jobcontext.Progress(ctx, types.TargetOutcome{
			ID:           target.ContainerID,
			ResourceType: "container",
			Status:       types.RunStatusRunning,
		}); progressErr != nil {
			return "", progressErr
		}
	}
	if immutable == "" {
		return "", errors.New("updater attempted to pull an image outside its frozen plan")
	}
	return immutable, nil
}

func (s *Service) ConfirmTarget(ctx context.Context, target types.FrozenUpdateTarget) (bool, bool, error) {
	listed, err := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerListResult, error) {
		return dockerClient.ContainerList(ctx, mobyClient.ContainerListOptions{All: true})
	})
	if err != nil {
		return false, false, err
	}
	desiredID := func() string {
		immutable, imageErr := immutableImage(target)
		if imageErr != nil {
			return ""
		}
		inspected, imageInspectErr := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageInspectResult, error) {
			return dockerClient.ImageInspect(ctx, immutable)
		})
		if imageInspectErr != nil {
			return ""
		}
		return inspected.ID
	}()
	for _, candidate := range listed.Items {
		if !slices.ContainsFunc(candidate.Names, func(name string) bool { return strings.TrimPrefix(name, "/") == target.ContainerName }) {
			continue
		}
		result, inspectErr := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerInspectResult, error) {
			return compat.ContainerInspectWithCompatibility(ctx, dockerClient, candidate.ID, mobyClient.ContainerInspectOptions{})
		})
		if inspectErr != nil {
			return false, false, inspectErr
		}
		if result.Container.Config == nil {
			return false, false, nil
		}
		if result.Container.Config.Labels["com.docker.compose.project"] != target.ComposeProject ||
			result.Container.Config.Labels["com.docker.compose.service"] != target.ComposeService ||
			result.Container.Config.Labels["com.docker.compose.container-number"] != target.ComposeNumber {
			return false, false, nil
		}
		if desiredID != "" && result.Container.Image == desiredID {
			switch {
			case !target.BaselineRunning || kit.FromPtr(result.Container.State).Running:
				return true, false, nil
			case result.Container.ID != target.ContainerID && kit.FromPtr(result.Container.State).Status == mobyContainer.StateCreated:
				if _, startErr := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerStartResult, error) {
					return dockerClient.ContainerStart(ctx, result.Container.ID, mobyClient.ContainerStartOptions{})
				}); startErr != nil {
					return false, false, startErr
				}
				return true, false, nil
			}
		}
		unchanged := result.Container.ID == target.ContainerID &&
			result.Container.Image == target.BaselineImageID &&
			result.Container.RestartCount == target.BaselineRestartCount &&
			result.Container.State != nil &&
			result.Container.State.StartedAt == target.BaselineStartedAt
		return false, unchanged, nil
	}
	return false, false, nil
}

func (s *Service) ReconcilePending(ctx context.Context, run types.SchedulerRun) (types.SchedulerOutcome, error) {
	targetIDs, err := s.TargetRefs(run)
	if err != nil {
		return types.SchedulerOutcome{Status: types.RunStatusWaiting}, err
	}
	ctx, release, err := s.acquireUpdate(ctx, targetIDs)
	if err != nil {
		return types.SchedulerOutcome{Status: types.RunStatusWaiting}, err
	}
	defer release()
	ctx, remaining, unresolved, err := s.ResumePlan(ctx, run)
	if errors.Is(err, errNoFrozenPlan) {
		return types.SchedulerOutcome{
			Status:  types.RunStatusFailed,
			Message: "Interrupted update has no frozen target plan",
			Targets: run.Outcome.Targets,
		}, nil
	}
	if err != nil {
		return types.SchedulerOutcome{Status: types.RunStatusWaiting}, err
	}
	if remaining > 0 {
		result, applyPendingErr := s.applyPending(ctx, types.UpdaterOptions{})
		if applyPendingErr != nil || result == nil || result.Failed > 0 {
			return types.SchedulerOutcome{Status: types.RunStatusFailed, Message: "Frozen update recovery could not confirm completion"}, applyPendingErr
		}
	}
	// Containers that could not be planned were never updated, so recovery reports them as finalize does.
	unplanned := s.Unplanned(run)
	switch {
	case unresolved:
		return types.SchedulerOutcome{
			Status:  types.RunStatusFailed,
			Message: "Some update effects could not be confirmed",
			Targets: unplanned,
		}, nil
	case len(unplanned) > 0:
		return types.SchedulerOutcome{
			Status:  types.RunStatusPartial,
			Message: "Some updates failed",
			Targets: unplanned,
		}, nil
	}
	return types.SchedulerOutcome{
		Status:  types.RunStatusSucceeded,
		Message: "Frozen update targets confirmed",
		Targets: unplanned,
	}, nil
}

func (s *Service) ResumePlan(ctx context.Context, run types.SchedulerRun) (context.Context, int, bool, error) {
	plan, found, err := frozenPlan(run)
	if err != nil {
		return ctx, 0, false, err
	}
	if !found {
		return ctx, 0, false, errNoFrozenPlan
	}
	var (
		targets    []types.FrozenUpdateTarget
		records    []updater.ImageUpdateRecord
		unresolved bool
	)
	for position, target := range plan.Targets {
		if slices.ContainsFunc(run.Outcome.Targets, func(outcome types.TargetOutcome) bool {
			return outcome.ID == target.ContainerID && (outcome.Status == types.RunStatusSucceeded || outcome.Status == types.RunStatusSkipped)
		}) {
			continue
		}
		confirmed, unchanged, confirmErr := s.ConfirmTarget(ctx, target)
		if confirmErr != nil {
			return ctx, 0, false, confirmErr
		}
		if !confirmed && unchanged {
			resumed, started, resumeErr := s.ResumeTarget(ctx, target)
			if resumeErr != nil {
				return ctx, 0, false, resumeErr
			}
			plan.Targets[position] = resumed
			if started {
				raw, marshalErr := json.Marshal(plan)
				if marshalErr != nil {
					return ctx, 0, false, marshalErr
				}
				if progressErr := jobcontext.Progress(ctx, types.TargetOutcome{
					ID:           "auto-update",
					ResourceType: "update-batch",
					Status:       types.RunStatusRunning,
					RecoveryData: raw,
					ActivityID:   s.activityID(ctx),
				}); progressErr != nil {
					return ctx, 0, false, progressErr
				}
			}
			targets = append(targets, resumed)
			if index := slices.IndexFunc(plan.Records, func(record updater.ImageUpdateRecord) bool { return record.ContainerID == target.ContainerID }); index >= 0 {
				records = append(records, plan.Records[index])
			}
			continue
		}
		unresolved = unresolved || !confirmed
		if progressErr := jobcontext.Progress(ctx, types.TargetOutcome{
			ID:           target.ContainerID,
			ResourceType: "container",
			Status:       kit.Ternary(confirmed, types.RunStatusSucceeded, types.RunStatusNeedsAttention),
			Message: kit.Ternary(
				confirmed,
				"Frozen desired image confirmed",
				"Update effect could not be confirmed: recreate "+target.ContainerName+" from "+target.DesiredImageRef+" (previous image "+target.BaselineImageID+")",
			),
		}); progressErr != nil {
			return ctx, 0, false, progressErr
		}
	}
	return context.WithValue(ctx, frozenPendingKey{}, &frozenUpdatePlan{Records: records, Targets: targets}), len(records), unresolved, nil
}

func (s *Service) Started(run types.SchedulerRun) bool {
	plan, found, err := frozenPlan(run)
	if err != nil || !found {
		return false
	}
	return slices.ContainsFunc(plan.Targets, func(planned types.FrozenUpdateTarget) bool {
		return slices.ContainsFunc(run.Outcome.Targets, func(target types.TargetOutcome) bool {
			return target.ID == planned.ContainerID && target.Status != types.RunStatusQueued
		})
	})
}

func (s *Service) TargetRefs(run types.SchedulerRun) ([]string, error) {
	plan, _, err := frozenPlan(run)
	if err != nil {
		return nil, fmt.Errorf("decode frozen update plan: %w", err)
	}
	ids := make([]string, 0, len(plan.Targets)*3)
	for _, target := range plan.Targets {
		ids = append(ids, target.ContainerID, target.ContainerName)
		if target.ComposeProject != "" {
			ids = append(ids, "compose:"+target.ComposeProject)
		}
	}
	return ids, nil
}

func (s *Service) Unsettled(run types.SchedulerRun) (int, error) {
	plan, found, err := frozenPlan(run)
	if err != nil || !found {
		return 0, cmp.Or(err, errNoFrozenPlan)
	}
	unsettled := 0
	for _, target := range plan.Targets {
		if !slices.ContainsFunc(run.Outcome.Targets, func(outcome types.TargetOutcome) bool {
			return outcome.ID == target.ContainerID && (outcome.Status == types.RunStatusSucceeded || outcome.Status == types.RunStatusSkipped)
		}) {
			unsettled++
		}
	}
	return unsettled, nil
}

func (s *Service) Unplanned(run types.SchedulerRun) []types.TargetOutcome {
	plan, found, err := frozenPlan(run)
	if err != nil || !found {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(run.Outcome.Targets), func(target types.TargetOutcome) bool {
		return (target.ResourceType != "container" && target.ResourceType != "image") || target.Status != types.RunStatusFailed ||
			slices.ContainsFunc(plan.Targets, func(planned types.FrozenUpdateTarget) bool { return planned.ContainerID == target.ID })
	})
}

func frozenPlan(run types.SchedulerRun) (frozenUpdatePlan, bool, error) {
	var plan frozenUpdatePlan
	for _, target := range run.Outcome.Targets {
		if target.ID == "auto-update" && len(target.RecoveryData) > 0 {
			err := json.Unmarshal(target.RecoveryData, &plan)
			return plan, err == nil, err
		}
	}
	return plan, false, nil
}

func immutableImage(target types.FrozenUpdateTarget) (string, error) {
	reference, err := refs.NormalizeReference(target.DesiredImageRef)
	if err != nil {
		return "", err
	}
	if target.DesiredDigest == "" {
		return "", errors.New("desired update digest is unavailable")
	}
	return reference.RegistryHost + "/" + reference.Repository + "@" + target.DesiredDigest, nil
}
