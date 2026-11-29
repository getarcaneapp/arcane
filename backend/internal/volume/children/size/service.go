// Package size caches volume disk usage so reads never wait on a measurement.
package size

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/containerd/errdefs"
	mobyClient "github.com/moby/moby/client"

	acfstypes "kit.getarcane.app/acfs/types"
	"kit.getarcane.app/docker"

	"getarcane.dev/arcane/v3/internal/common"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	"getarcane.dev/types/v3"
)

type (
	Dependencies struct {
		Ctx           context.Context
		Docker        *dockerInternal.DockerClientService
		AcquireHelper func(ctx context.Context, volumeName string) (string, func(), error)
		RequireACFS   func(ctx context.Context, volumeName, containerID string) (bool, error)
		StreamACFS    func(ctx context.Context, containerID, command string, args []string, decode func(io.Reader) (bool, error)) (string, error, error)
	}

	// Service keeps the last measured size of every volume until a newer measurement replaces it.
	Service struct {
		deps      Dependencies
		entries   map[string]types.VolumeSize
		measuring map[string]struct{}
		running   *scanRun
		scannedAt time.Time
		mu        sync.Mutex
	}

	scanRun struct {
		done  chan struct{}
		usage map[string]types.VolumeSize
		err   error
	}

	inodeKey struct {
		device uint64
		inode  uint64
	}
)

const (
	cacheTTL = 15 * time.Minute
	// scanRetryDelay retries a failed daemon scan sooner than a full TTL.
	scanRetryDelay = time.Minute
	measureTimeout = 30 * time.Minute
)

var errVolumeNotReported = common.Classify(common.ErrNotFound, errors.New("the daemon did not report this volume"))

func NewService(deps Dependencies) *Service {
	return &Service{
		deps:      deps,
		entries:   make(map[string]types.VolumeSize),
		measuring: make(map[string]struct{}),
	}
}

// List returns cached sizes immediately and starts a daemon scan in the background once the TTL has passed.
func (s *Service) List(ctx context.Context) []types.VolumeSize {
	s.mu.Lock()
	var run *scanRun
	claimed := false
	if time.Since(s.scannedAt) >= cacheTTL {
		run, claimed = s.claimScanLocked()
	}
	s.mu.Unlock()
	if claimed {
		listed := s.volumeNames(ctx)
		go s.scan(run, listed)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	sizes := make([]types.VolumeSize, 0, len(s.entries))
	for _, name := range slices.Sorted(maps.Keys(s.entries)) {
		sizes = append(sizes, s.viewLocked(name))
	}
	return sizes
}

// Refresh starts measuring one volume in the background and returns its cached size.
func (s *Service) Refresh(ctx context.Context, name string) (types.VolumeSize, error) {
	inspected, err := s.deps.Docker.Call(ctx, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.VolumeInspectResult, error) {
		return dockerClient.VolumeInspect(ctx, name, mobyClient.VolumeInspectOptions{})
	})
	if err == nil && inspected.Volume.Name != name {
		err = fmt.Errorf("volume %s: %w", name, errdefs.ErrNotFound)
	}
	if err != nil {
		return types.VolumeSize{}, common.ClassifyDockerError(fmt.Errorf("failed to inspect volume: %w", err))
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, known := s.entries[name]; !known {
		s.entries[name] = newEntry(name)
	}
	if _, busy := s.measuring[name]; !busy {
		s.measuring[name] = struct{}{}
		go s.measure(name)
	}
	return s.viewLocked(name), nil
}

// Forget drops cached sizes of removed volumes.
func (s *Service) Forget(names ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, name := range names {
		delete(s.entries, name)
	}
}

// Rename moves a cached size to the volume's new name; renaming copies the data unchanged.
func (s *Service) Rename(oldName, newName string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry, known := s.entries[oldName]; known {
		delete(s.entries, oldName)
		entry.Name = newName
		s.entries[newName] = entry
	}
}

func newEntry(name string) types.VolumeSize {
	return types.VolumeSize{Name: name, Size: -1}
}

func (s *Service) viewLocked(name string) types.VolumeSize {
	entry := s.entries[name]
	_, measuring := s.measuring[name]
	entry.Refreshing = s.running != nil || measuring
	return entry
}

func (s *Service) claimScanLocked() (*scanRun, bool) {
	if s.running != nil {
		return s.running, false
	}
	s.running = &scanRun{done: make(chan struct{})}
	return s.running, true
}

func (s *Service) volumeNames(ctx context.Context) map[string]struct{} {
	listed, err := s.deps.Docker.Call(ctx, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.VolumeListResult, error) {
		return dockerClient.VolumeList(ctx, mobyClient.VolumeListOptions{})
	})
	if err != nil {
		slog.WarnContext(ctx, "could not list volumes before size scan", "error", err)
		return nil
	}
	names := make(map[string]struct{}, len(listed.Items))
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, item := range listed.Items {
		names[item.Name] = struct{}{}
		if _, known := s.entries[item.Name]; !known {
			s.entries[item.Name] = newEntry(item.Name)
		}
	}
	return names
}

// scan measures every volume through the daemon, detached from any request deadline.
func (s *Service) scan(run *scanRun, listed map[string]struct{}) {
	ctx, cancel := context.WithTimeout(s.deps.Ctx, measureTimeout)
	defer cancel()
	s.mu.Lock()
	startEntries := maps.Clone(s.entries)
	s.mu.Unlock()
	startedAt := time.Now()
	usage, err := s.daemonUsage(ctx)
	checkedAt := time.Now()
	slog.InfoContext(ctx, "volume size scan finished", "volumeCount", len(usage), "duration", checkedAt.Sub(startedAt), "error", err)

	s.mu.Lock()
	defer s.mu.Unlock()
	defer close(run.done)
	run.usage, run.err = usage, err
	s.running = nil
	s.scannedAt = checkedAt
	if err != nil {
		s.scannedAt = checkedAt.Add(scanRetryDelay - cacheTTL)
		for name, entry := range s.entries {
			if entry.CheckedAt != nil && entry.CheckedAt.After(startedAt) {
				continue
			}
			entry.Error = err.Error()
			s.entries[name] = entry
		}
		return
	}
	for name, entry := range s.entries {
		_, reported := usage[name]
		_, exists := listed[name]
		_, wasKnown := startEntries[name]
		if entry.CheckedAt != nil && entry.CheckedAt.After(startedAt) {
			continue
		}
		if listed != nil && wasKnown && !reported && !exists {
			delete(s.entries, name)
			continue
		}
		if entry.Error != errVolumeNotReported.Error() {
			entry.Error = ""
			s.entries[name] = entry
		}
	}
	for name, measured := range usage {
		current, known := s.entries[name]
		if _, wasKnown := startEntries[name]; wasKnown && !known {
			continue
		}
		// Keep a single-volume measurement that finished after this scan began.
		if current.CheckedAt != nil && current.CheckedAt.After(startedAt) {
			continue
		}
		measured.CheckedAt = &checkedAt
		s.entries[name] = measured
	}
}

// measure walks one volume in a helper container, falling back to the daemon scan.
func (s *Service) measure(name string) {
	ctx, cancel := context.WithTimeout(s.deps.Ctx, measureTimeout)
	defer cancel()
	startedAt := time.Now()
	size, err := s.walk(ctx, name)
	if err != nil {
		slog.WarnContext(ctx, "volume walk failed; measuring with daemon disk usage", "volume", name, "error", err)
		s.measureByScan(ctx, name)
		return
	}
	checkedAt := time.Now()
	slog.InfoContext(ctx, "volume size measured", "volume", name, "size", size, "duration", checkedAt.Sub(startedAt))

	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.measuring, name)
	s.entries[name] = types.VolumeSize{CheckedAt: &checkedAt, Name: name, Size: size, RefCount: s.entries[name].RefCount}
}

func (s *Service) measureByScan(ctx context.Context, name string) {
	s.mu.Lock()
	run, claimed := s.claimScanLocked()
	s.mu.Unlock()
	if claimed {
		s.scan(run, s.volumeNames(ctx))
	}
	<-run.done

	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.measuring, name)
	if _, found := run.usage[name]; found || run.err != nil {
		return
	}
	entry, known := s.entries[name]
	if !known {
		entry = newEntry(name)
	}
	entry.Error = errVolumeNotReported.Error()
	s.entries[name] = entry
}

func (s *Service) daemonUsage(ctx context.Context) (map[string]types.VolumeSize, error) {
	dockerClient, err := s.deps.Docker.GetClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to Docker: %w", err)
	}
	volumes, err := docker.FetchVolumeUsageData(ctx, dockerClient)
	if err != nil {
		return nil, err
	}
	usage := make(map[string]types.VolumeSize, len(volumes))
	for _, volume := range volumes {
		measured := newEntry(volume.Name)
		if volume.UsageData != nil {
			measured.Size = volume.UsageData.Size
			measured.RefCount = volume.UsageData.RefCount
		}
		usage[volume.Name] = measured
	}
	return usage, nil
}

func (s *Service) walk(ctx context.Context, name string) (int64, error) {
	containerID, release, err := s.deps.AcquireHelper(ctx, name)
	if err != nil {
		return 0, err
	}
	defer release()
	if _, err = s.deps.RequireACFS(ctx, name, containerID); err != nil {
		return 0, err
	}
	var size int64
	stderr, execErr, parseErr := s.deps.StreamACFS(ctx, containerID, "walk", []string{"--root", "/volume", "--path", "/"}, func(r io.Reader) (bool, error) {
		total, sumErr := sumWalk(r)
		size = total
		return false, sumErr
	})
	if execErr != nil {
		return 0, fmt.Errorf("%w: %s", execErr, strings.TrimSpace(stderr))
	}
	return size, parseErr
}

// sumWalk totals apparent file sizes like the daemon, counting hard links once.
func sumWalk(r io.Reader) (int64, error) {
	decoder := jsontext.NewDecoder(r)
	seen := make(map[inodeKey]struct{})
	var total int64
	for {
		var record acfstypes.WalkRecord
		if err := json.UnmarshalDecode(decoder, &record); err != nil {
			if errors.Is(err, io.EOF) {
				return 0, errors.New("acfs walk ended without a summary")
			}
			return 0, fmt.Errorf("parse acfs walk output: %w", err)
		}
		if record.Version != acfstypes.ProtocolVersion {
			return 0, fmt.Errorf("unsupported acfs protocol %d", record.Version)
		}
		if record.End {
			if record.Truncated {
				return 0, errors.New("acfs walk was truncated")
			}
			return total, nil
		}
		entry := record.Entry
		if entry == nil || entry.IsDirectory || entry.Size == 0 {
			continue
		}
		if entry.Inode != 0 {
			key := inodeKey{device: entry.Device, inode: entry.Inode}
			if _, linked := seen[key]; linked {
				continue
			}
			seen[key] = struct{}{}
		}
		total += entry.Size
	}
}
