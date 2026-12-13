package browser

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"

	backupInternal "getarcane.dev/arcane/v3/internal/backup"
	"getarcane.dev/arcane/v3/internal/common"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	"getarcane.dev/arcane/v3/pkg/backupbrowser"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

type (
	Dependencies struct {
		Docker          *dockerInternal.DockerClientService
		Engine          *backupInternal.Engine
		Run             func(ctx context.Context, backupID string) (*types.VolumeBackup, error)
		Repository      func(ctx context.Context, dockerClient *mobyClient.Client, entry *types.VolumeBackup) (backupInternal.Repository, string, error)
		Password        func(ctx context.Context, dockerClient *mobyClient.Client, repositories ...backupInternal.Repository) (string, error)
		SanitizePath    func(input string) (string, error)
		ArchiveFilename func(backupID string) (string, error)
		TempContainer   func(ctx context.Context, target string, readOnly bool) (string, func(), error)
		Exec            func(ctx context.Context, containerID, execUser string, cmd []string) (string, string, error)
	}

	Service struct {
		deps Dependencies
	}
)

func NewService(deps Dependencies) *Service {
	return &Service{deps: deps}
}

func (s *Service) ListBackupFiles(ctx context.Context, backupID string) ([]string, error) {
	entry, err := s.deps.Run(ctx, backupID)
	if err != nil {
		return nil, err
	}
	if entry.Format == types.VolumeBackupFormatArchive {
		return s.listArchiveBackupFiles(ctx, backupID)
	}
	dockerClient, err := s.deps.Docker.GetClient(ctx)
	if err != nil {
		return nil, err
	}
	repository, snapshotID, err := s.deps.Repository(ctx, dockerClient, entry)
	if err != nil {
		return nil, err
	}
	password, err := s.deps.Password(ctx, dockerClient, repository)
	if err != nil {
		return nil, err
	}
	return s.deps.Engine.ListSnapshotFiles(ctx, dockerClient, repository, password, snapshotID, "", true)
}

func (s *Service) BrowseBackupFiles(ctx context.Context, backupID, requestedPath string, params pagination.QueryParams) ([]types.BackupFileEntry, pagination.Response, error) {
	listPath, recursive, err := backupbrowser.ListScope(requestedPath, params)
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("%w: %w", common.ErrInvalidBackupSelection, err)
	}
	entry, err := s.deps.Run(ctx, backupID)
	if err != nil {
		return nil, pagination.Response{}, err
	}
	entries, err := s.backupFileEntries(ctx, entry, listPath, recursive)
	if err != nil {
		return nil, pagination.Response{}, err
	}
	items, page := backupbrowser.Browse(entries, params)
	return items, page, nil
}

func (s *Service) backupFileEntries(ctx context.Context, entry *types.VolumeBackup, browsePath string, recursive bool) ([]types.BackupFileEntry, error) {
	if entry.Format == types.VolumeBackupFormatArchive {
		paths, err := s.ArchivePaths(ctx, entry.ID)
		if err != nil {
			return nil, err
		}
		return backupbrowser.BuildEntries(paths, browsePath, recursive), nil
	}
	dockerClient, err := s.deps.Docker.GetClient(ctx)
	if err != nil {
		return nil, err
	}
	repository, snapshotID, err := s.deps.Repository(ctx, dockerClient, entry)
	if err != nil {
		return nil, err
	}
	password, err := s.deps.Password(ctx, dockerClient, repository)
	if err != nil {
		return nil, err
	}
	listed, err := s.deps.Engine.ListSnapshotFiles(ctx, dockerClient, repository, password, snapshotID, browsePath+"/", recursive)
	if err != nil {
		return nil, err
	}
	return backupbrowser.BuildEntries(listed, browsePath, recursive), nil
}

func (s *Service) BackupHasPath(ctx context.Context, backupID, filePath string) (bool, error) {
	cleaned, err := s.deps.SanitizePath(filePath)
	if err != nil {
		return false, err
	}
	entry, err := s.deps.Run(ctx, backupID)
	if err != nil {
		return false, err
	}
	if entry.Format == types.VolumeBackupFormatArchive {
		files, archiveErr := s.listArchiveBackupFiles(ctx, backupID)
		if archiveErr != nil {
			return false, archiveErr
		}
		return slices.ContainsFunc(files, func(candidate string) bool {
			return strings.TrimPrefix(candidate, "/") == cleaned
		}), nil
	}
	list := func(folder string, recursive bool) ([]types.BackupFileEntry, error) {
		return s.backupFileEntries(ctx, entry, folder, recursive)
	}
	entries, err := backupbrowser.ParentEntries(types.BackupRestoreSelection{Paths: []string{cleaned}}, list)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(entries, func(candidate types.BackupFileEntry) bool {
		return candidate.Path == cleaned
	}), nil
}

func (s *Service) listArchiveBackupFiles(ctx context.Context, backupID string) ([]string, error) {
	paths, err := s.ArchivePaths(ctx, backupID)
	if err != nil {
		return nil, err
	}
	files := make([]string, 0, len(paths))
	for _, candidate := range paths {
		if !strings.HasSuffix(candidate, "/") {
			files = append(files, candidate)
		}
	}
	return files, nil
}

func (s *Service) ArchivePaths(ctx context.Context, backupID string) ([]string, error) {
	filename, err := s.deps.ArchiveFilename(backupID)
	if err != nil {
		return nil, err
	}
	containerID, cleanup, err := s.deps.TempContainer(ctx, "/volume", true)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	stdout, _, err := s.deps.Exec(ctx, containerID, "", []string{"tar", "-tzf", path.Join("/volume", filename)})
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	files := make([]string, 0, len(lines))
	for _, line := range lines {
		if clean := strings.TrimPrefix(strings.TrimSpace(line), "./"); clean != "" {
			files = append(files, clean)
		}
	}
	return kit.Unique(files), nil
}
