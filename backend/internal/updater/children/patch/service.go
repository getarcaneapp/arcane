package patch

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"uuid"

	mobyContainer "github.com/moby/moby/api/types/container"

	"kit.getarcane.app/docker"
	"kit.getarcane.app/updater/labels"
	"kit.getarcane.app/updater/refs"

	"getarcane.dev/arcane/v3/internal/common"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	imageInternal "getarcane.dev/arcane/v3/internal/image"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/imageref"
	"getarcane.dev/types/v3"
)

type (
	ServiceParams struct {
		KV              *kvInternal.KVService
		SettingsService *settingsInternal.SettingsService
		DockerService   *dockerInternal.DockerClientService
		ImageService    *imageInternal.ImageService
	}

	Service struct {
		store    *kvInternal.KVService
		settings *settingsInternal.SettingsService
		client   *dockerInternal.DockerClientService
		images   *imageInternal.ImageService
		mu       sync.Mutex
	}

	Request struct {
		ID      string
		Action  string
		Patches []types.PatchRecord
	}

	restartFunc func(context.Context, Plan) ([]types.UpdaterResourceResult, error)

	Plan struct {
		Containers map[string]string
		Targets    map[string]string
		Pins       map[string]string
	}

	workload struct {
		ref     string
		imageID string
		policy  string
		ids     []string
	}
)

const prefix = "patch-deployment:"

func New(p ServiceParams) *Service {
	return &Service{
		store:    p.KV,
		settings: p.SettingsService,
		client:   p.DockerService,
		images:   p.ImageService,
	}
}

func (s *Service) List(ctx context.Context) ([]types.PatchDeployment, error) {
	entries, err := s.store.ListByPrefix(ctx, prefix)
	if err != nil {
		return nil, err
	}
	rows := make([]types.PatchDeployment, 0, len(entries))
	for _, entry := range entries {
		var row types.PatchDeployment
		if decodeErr := json.Unmarshal([]byte(entry.Value), &row); decodeErr != nil {
			return nil, fmt.Errorf("read deployment %s: %w", entry.Key, decodeErr)
		}
		rows = append(rows, row)
	}
	slices.SortFunc(rows, func(a, b types.PatchDeployment) int { return strings.Compare(b.ID, a.ID) })
	return rows, nil
}

func (s *Service) save(ctx context.Context, row types.PatchDeployment) error {
	data, err := json.Marshal(row)
	if err != nil {
		return err
	}
	return s.store.Set(ctx, prefix+row.Workload, string(data))
}

// A Compose service is a single approval, including all its replicas.
func (s *Service) workloads(ctx context.Context) (map[string]*workload, error) {
	cfg := s.settings.GetSettingsConfig()
	policies := map[string]string{}
	if err := json.Unmarshal([]byte(cmp.Or(cfg.ImageAutoPatchProjects.Value, "{}")), &policies); err != nil {
		return nil, common.Classify(common.ErrValidation, fmt.Errorf("invalid project patch policies: %w", err))
	}
	defaultMode := "automatic"
	if cfg.ImageAutoPatchApproval.IsTrue() {
		defaultMode = "approval"
	}
	containers, err := s.client.ListContainers(ctx, true)
	if err != nil {
		return nil, err
	}
	client, err := s.client.GetClient(ctx)
	if err != nil {
		return nil, err
	}
	selection := s.settings.AutoUpdatePolicy(ctx)
	groups := make(map[string]*workload)
	for _, item := range containers {
		if item.State != mobyContainer.StateRunning || labels.IsSwarmTask(item.Labels) {
			continue
		}
		project, service := docker.ComposeProjectLabel(item.Labels), docker.ComposeServiceLabel(item.Labels)
		name := docker.ContainerNameFromNames(item.Names)
		mode := defaultMode
		if project != "" || service != "" {
			if project == "" || service == "" {
				continue
			}
			name = project + "/" + service
			mode = cmp.Or(policies[project], defaultMode)
		}
		ref := imageref.ConfiguredImage(ctx, client, item)
		group := groups[name]
		if group == nil {
			group = &workload{ref: ref, imageID: item.ImageID, policy: mode}
			groups[name] = group
		}
		if group.ref != ref || group.imageID != item.ImageID || refs.IsImmutableReference(ref) || labels.IsUpdateDisabled(item.Labels) || !selection.Allows(item.Labels, item.Names) {
			group.policy = "disabled"
		}
		group.ids = append(group.ids, item.ID)
	}
	return groups, nil
}

func (s *Service) Run(ctx context.Context, req Request, restart restartFunc) ([]types.UpdaterResourceResult, error) {
	if !s.mu.TryLock() {
		return nil, common.Classify(common.ErrConflict, errors.New("another patch deployment is in progress"))
	}
	defer s.mu.Unlock()
	rows, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	groups, err := s.workloads(ctx)
	if err != nil {
		return nil, err
	}
	if req.Action != "" {
		for _, row := range rows {
			if row.ID == req.ID {
				results, decisionErr := s.decide(ctx, req.Action, row, groups[row.Workload], restart)
				if decisionErr == nil && req.Action == "approve" {
					return results, checkDeployment(results)
				}
				return results, decisionErr
			}
		}
		return nil, common.Classify(common.ErrNotFound, errors.New("patch deployment no longer exists"))
	}
	return s.schedule(ctx, req.Patches, rows, groups, restart)
}

func (s *Service) schedule(ctx context.Context, patches []types.PatchRecord, rows []types.PatchDeployment, groups map[string]*workload, restart restartFunc) ([]types.UpdaterResourceResult, error) {
	previous := make(map[string]types.PatchDeployment)
	for _, row := range rows {
		previous[row.Workload] = row
	}
	byRef := make(map[string]types.PatchRecord)
	for _, record := range patches {
		source := refs.NormalizeImageUpdateRef(record.OriginalRef)
		if other, found := byRef[source]; found && other.PatchedRef != record.PatchedRef {
			byRef[source] = types.PatchRecord{} // ambiguous: only refresh existing consumers of each output
		} else {
			byRef[source] = record
		}
		byRef[refs.NormalizeImageUpdateRef(record.PatchedRef)] = record
	}
	var ready []types.PatchDeployment
	for name, group := range groups {
		if group.policy != "approval" && group.policy != "automatic" {
			continue
		}
		last := previous[name]
		ref := refs.NormalizeImageUpdateRef(group.ref)
		if last.Status == "rolled_back" && group.imageID == last.PreviousImageID && ref == refs.NormalizeImageUpdateRef(last.RollbackRef) {
			ref = refs.NormalizeImageUpdateRef(last.PatchedRef)
		}
		record := byRef[ref]
		if record.PatchedImageID == "" || (record.PatchedImageID == group.imageID && refs.NormalizeImageUpdateRef(group.ref) == refs.NormalizeImageUpdateRef(record.PatchedRef)) {
			continue
		}
		if last.PatchID == record.ID && (last.Status == "rolled_back" || last.Status == "rejected" || last.Status == "failed") {
			continue
		}
		row := types.PatchDeployment{ //exhaustruct:enforce
			ID:              uuid.NewV7().String(),
			PatchID:         record.ID,
			Workload:        name,
			SourceRef:       record.OriginalRef,
			PreviousRef:     group.ref,
			PreviousImageID: group.imageID,
			PatchedRef:      record.PatchedRef,
			PatchedImageID:  record.PatchedImageID,
			Status:          "pending",
			RollbackRef:     "",
			Error:           "",
		}
		if last.Status == "pending" && last.PatchID == record.ID && last.PreviousImageID == group.imageID && last.PreviousRef == group.ref {
			row = last
		} else {
			if err := s.save(ctx, row); err != nil {
				return nil, err
			}
			previous[name] = row
			s.release(ctx, last.RollbackRef, previous, groups)
		}
		if group.policy == "automatic" {
			ready = append(ready, row)
		}
	}
	if len(ready) == 0 {
		return nil, nil
	}
	return s.apply(ctx, ready, groups, restart)
}

// release untags a rollback ref whose row was replaced, unless a stored row or a running workload still uses it.
func (s *Service) release(ctx context.Context, ref string, rows map[string]types.PatchDeployment, groups map[string]*workload) {
	if ref == "" {
		return
	}
	for _, row := range rows {
		if row.RollbackRef == ref {
			return
		}
	}
	for _, group := range groups {
		if refs.NormalizeImageUpdateRef(group.ref) == refs.NormalizeImageUpdateRef(ref) {
			return
		}
	}
	if err := s.images.RemoveImage(ctx, ref, imageInternal.RemoveOptions{}, types.SystemUser); err != nil {
		slog.WarnContext(ctx, "failed to remove superseded patch rollback tag", "ref", ref, "error", err)
	}
}
