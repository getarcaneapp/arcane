// Package size caches volume disk usage so reads never wait on a measurement.
package size

import (
	"bytes"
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

	mobyClient "github.com/moby/moby/client"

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
	}

	// Service keeps the last measured size of every volume until a newer measurement replaces it.
	Service struct {
		deps      Dependencies
		entries   map[string]types.VolumeSize
		measuring map[string]struct{}
		scannedAt time.Time
		mu        sync.Mutex
		scanning  bool
	}

	walkRecord struct {
		Entry *struct {
			Size        int64  `json:"size"`
			Device      uint64 `json:"device"`
			Inode       uint64 `json:"inode"`
			IsDirectory bool   `json:"isDirectory"`
		} `json:"entry"`
		End       bool `json:"end"`
		Truncated bool `json:"truncated"`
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
	if s.claimScan() {
		names, err := s.volumeNames(ctx)
		if err != nil {
			slog.WarnContext(ctx, "could not list volumes before size scan", "error", err)
		}
		s.mu.Lock()
		for _, name := range names {
			if _, known := s.entries[name]; !known {
				s.entries[name] = newEntry(name)
			}
		}
		s.mu.Unlock()
		go s.scan()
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
func (s *Service) Refresh(name string) types.VolumeSize {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, known := s.entries[name]; !known {
		s.entries[name] = newEntry(name)
	}
	if _, busy := s.measuring[name]; !busy {
		s.measuring[name] = struct{}{}
		go s.measure(name)
	}
	return s.viewLocked(name)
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
	entry.Refreshing = s.scanning || measuring
	return entry
}

func (s *Service) claimScan() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scanning || time.Since(s.scannedAt) < cacheTTL {
		return false
	}
	s.scanning = true
	return true
}

func (s *Service) volumeNames(ctx context.Context) ([]string, error) {
	listed, err := s.deps.Docker.Call(ctx, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.VolumeListResult, error) {
		return dockerClient.VolumeList(ctx, mobyClient.VolumeListOptions{})
	})
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(listed.Items))
	for _, item := range listed.Items {
		names = append(names, item.Name)
	}
	return names, nil
}

// scan measures every volume through the daemon, detached from any request deadline.
func (s *Service) scan() {
	ctx, cancel := context.WithTimeout(s.deps.Ctx, measureTimeout)
	defer cancel()
	startedAt := time.Now()
	usage, err := s.daemonUsage(ctx)
	checkedAt := time.Now()
	slog.InfoContext(ctx, "volume size scan finished", "volumeCount", len(usage), "duration", checkedAt.Sub(startedAt), "error", err)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.scanning = false
	s.scannedAt = checkedAt
	if err != nil {
		s.scannedAt = checkedAt.Add(scanRetryDelay - cacheTTL)
		for name, entry := range s.entries {
			entry.Error = err.Error()
			s.entries[name] = entry
		}
		return
	}
	for name := range s.entries {
		if _, found := usage[name]; !found {
			delete(s.entries, name)
		}
	}
	for name, measured := range usage {
		// Keep a single-volume measurement that finished after this scan began.
		if current := s.entries[name].CheckedAt; current != nil && current.After(startedAt) {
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
		var usage map[string]types.VolumeSize
		if usage, err = s.daemonUsage(ctx); err == nil {
			measured, found := usage[name]
			size = measured.Size
			if !found {
				err = errVolumeNotReported
			}
		}
	}
	checkedAt := time.Now()
	slog.InfoContext(ctx, "volume size measured", "volume", name, "size", size, "duration", checkedAt.Sub(startedAt), "error", err)

	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.measuring, name)
	entry, known := s.entries[name]
	if !known {
		entry = newEntry(name)
	}
	if err != nil {
		entry.Error = err.Error()
	} else {
		entry = types.VolumeSize{CheckedAt: &checkedAt, Name: name, Size: size, RefCount: entry.RefCount}
	}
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
	dockerClient, err := s.deps.Docker.GetClient(ctx)
	if err != nil {
		return 0, err
	}

	pipeReader, pipeWriter := io.Pipe()
	var stderr bytes.Buffer
	done := make(chan error, 1)
	go func() {
		exitCode, execErr := docker.ExecInContainer(ctx, dockerClient, docker.ExecRequest{
			Stdout:      pipeWriter,
			Stderr:      &stderr,
			ContainerID: containerID,
			Options: mobyClient.ExecCreateOptions{
				AttachStdout: true,
				AttachStderr: true,
				Cmd:          []string{"acfs", "walk", "--root", "/volume", "--path", "/"},
			},
		})
		if execErr == nil && exitCode != 0 {
			execErr = fmt.Errorf("acfs walk exited with code %d: %s", exitCode, strings.TrimSpace(stderr.String()))
		}
		_ = pipeWriter.CloseWithError(execErr)
		done <- execErr
	}()

	size, parseErr := sumWalk(pipeReader)
	// Closing the reader unblocks the exec stream when parsing stops early.
	_ = pipeReader.CloseWithError(parseErr)
	if execErr := <-done; execErr != nil && parseErr == nil {
		return 0, execErr
	}
	return size, parseErr
}

// sumWalk totals apparent file sizes like the daemon, counting hard links once.
func sumWalk(r io.Reader) (int64, error) {
	decoder := jsontext.NewDecoder(r)
	seen := make(map[inodeKey]struct{})
	var total int64
	for {
		var record walkRecord
		if err := json.UnmarshalDecode(decoder, &record); err != nil {
			if errors.Is(err, io.EOF) {
				return 0, errors.New("acfs walk ended without a summary")
			}
			return 0, fmt.Errorf("parse acfs walk output: %w", err)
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
