package updater

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	mobyContainer "github.com/moby/moby/api/types/container"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/updater/labels"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/scheduler/runs"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/types/v3"
)

type (
	updateLeases struct {
		leases map[types.SchedulerAdmissionKey]*runs.Lease
		retain map[types.SchedulerAdmissionKey]<-chan struct{}
		keys   []types.SchedulerAdmissionKey
		mu     sync.Mutex
	}
)

func updateAdmissionKeys(containers []mobyContainer.Summary) func(targetIDs []string) []types.SchedulerAdmissionKey {
	identity := func(summary mobyContainer.Summary) string {
		if project := strings.ToLower(strings.TrimSpace(docker.ComposeProjectLabel(summary.Labels))); project != "" {
			return "project:" + project
		}
		ownNames := slices.DeleteFunc(slices.Clone(summary.Names), func(name string) bool {
			return strings.Contains(strings.TrimPrefix(name, "/"), "/")
		})
		return "container:" + cmp.Or(docker.ContainerNameFromNames(ownNames), summary.ID)
	}
	lookup := func(ref string) (mobyContainer.Summary, bool) {
		if index := slices.IndexFunc(containers, func(summary mobyContainer.Summary) bool {
			return slices.ContainsFunc(summary.Names, func(name string) bool {
				return strings.TrimPrefix(name, "/") == ref
			})
		}); index >= 0 {
			return containers[index], true
		}
		index := slices.IndexFunc(containers, func(summary mobyContainer.Summary) bool {
			return ref != "" && strings.HasPrefix(summary.ID, ref)
		})
		if index < 0 {
			return mobyContainer.Summary{}, false
		}
		return containers[index], true
	}

	parent := map[string]string{}
	var root func(id string) string
	root = func(id string) string {
		next, ok := parent[id]
		if !ok || next == id {
			parent[id] = id
			return id
		}
		parent[id] = root(next)
		return parent[id]
	}
	union := func(a, b string) {
		parent[root(a)] = root(b)
	}
	for _, summary := range containers {
		self := identity(summary)
		root(self)
		if strings.HasPrefix(self, "container:") {
			union(self, "id:"+summary.ID)
		}
		networkMode := mobyContainer.NetworkMode(summary.HostConfig.NetworkMode)
		peers := kit.TrimNonEmpty(strings.Split(summary.Labels[labels.LabelDependsOn], ","))
		if networkMode.IsContainer() {
			peers = append(peers, networkMode.ConnectedContainer())
		}
		for _, name := range summary.Names {
			if linker, _, linked := strings.Cut(strings.TrimPrefix(name, "/"), "/"); linked {
				peers = append(peers, linker)
			}
		}
		for _, ref := range peers {
			if peer, found := lookup(ref); found {
				union(self, identity(peer))
			}
		}
	}

	return func(targetIDs []string) []types.SchedulerAdmissionKey {
		targetRoots := map[string]bool{}
		for _, id := range kit.TrimNonEmpty(targetIDs) {
			if project, isProject := strings.CutPrefix(id, "compose:"); isProject {
				targetRoots[root("project:"+strings.ToLower(strings.TrimSpace(project)))] = true
				continue
			}
			if summary, found := lookup(id); found {
				targetRoots[root(identity(summary))] = true
				continue
			}
			targetRoots[root("id:"+id)] = true
			targetRoots[root("container:"+strings.TrimPrefix(id, "/"))] = true
		}
		identities := slices.Sorted(maps.Keys(parent))
		keys := make([]types.SchedulerAdmissionKey, 0, len(identities))
		for _, id := range identities {
			if targetRoots[root(id)] {
				keys = append(keys, types.SchedulerAdmissionKey{Scope: "updater", ID: id})
			}
		}
		return keys
	}
}

// selfUpdateTriggered reports whether a self-update retained this run's leases for its upgrader.
func selfUpdateTriggered(ctx context.Context) bool {
	leases, ok := ctx.Value(updateAdmissionKey{}).(*updateLeases)
	if !ok {
		return false
	}
	leases.mu.Lock()
	defer leases.mu.Unlock()
	return len(leases.retain) > 0
}

func (s *UpdaterService) acquireUpdate(ctx context.Context, containerIDs []string, wait bool) (context.Context, func(), error) {
	if len(kit.TrimNonEmpty(containerIDs)) == 0 {
		return s.admitUpdate(ctx, nil, wait)
	}
	containers, _, _, _, err := s.deps.Docker.GetAllContainers(ctx)
	if err != nil {
		return ctx, nil, fmt.Errorf("list containers: %w", err)
	}
	return s.admitUpdate(ctx, updateAdmissionKeys(containers)(containerIDs), wait)
}

func (s *UpdaterService) admitUpdate(ctx context.Context, keys []types.SchedulerAdmissionKey, wait bool) (context.Context, func(), error) {
	owner, nested := ctx.Value(updateAdmissionKey{}).(*updateLeases)
	if !nested {
		owner = &updateLeases{
			leases: map[types.SchedulerAdmissionKey]*runs.Lease{},
			retain: map[types.SchedulerAdmissionKey]<-chan struct{}{},
		}
	}
	owner.mu.Lock()
	defer owner.mu.Unlock()
	keys = slices.DeleteFunc(slices.Clone(keys), func(key types.SchedulerAdmissionKey) bool {
		return owner.leases[key] != nil
	})
	waitCtx, cancel := context.WithTimeout(ctx, timeouts.DefaultActivitySlotWait)
	defer cancel()
	acquired := make([]*runs.Lease, 0, len(keys))
	for _, key := range keys {
		lease, acquireErr := func() (*runs.Lease, error) {
			if wait {
				return s.admission.Acquire(waitCtx, key)
			}
			lease, admitted, tryErr := s.admission.TryAcquire(ctx, key)
			if tryErr == nil && !admitted {
				return nil, errUpdateBusy
			}
			return lease, tryErr
		}()
		if acquireErr != nil {
			for _, lease := range slices.Backward(acquired) {
				lease.Release(ctx)
			}
			if ctx.Err() == nil && errors.Is(acquireErr, context.DeadlineExceeded) {
				return ctx, nil, common.Classify(common.ErrTimeout, errors.New("timed out waiting for a conflicting container update to finish"))
			}
			return ctx, nil, acquireErr
		}
		acquired = append(acquired, lease)
	}
	for index, key := range keys {
		owner.leases[key] = acquired[index]
	}
	owner.keys = append(owner.keys, keys...)
	if nested {
		return ctx, func() {}, nil
	}
	return context.WithValue(context.WithValue(ctx, updateAdmissionKey{}, owner), approvedImagesKey{}, &approvedImages{refs: map[string]string{}}), func() {
		owner.mu.Lock()
		ordered := slices.Clone(owner.keys)
		leases := maps.Clone(owner.leases)
		retain := maps.Clone(owner.retain)
		owner.mu.Unlock()
		for _, key := range slices.Backward(ordered) {
			lease := leases[key]
			done, retained := retain[key]
			if !retained {
				lease.Release(ctx)
				continue
			}
			go func() {
				<-done
				lease.Release(ctx)
			}()
		}
	}, nil
}
