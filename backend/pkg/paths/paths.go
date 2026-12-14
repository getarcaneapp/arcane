package paths

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/shirou/gopsutil/v4/disk"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"
	kitfs "kit.getarcane.app/fs"
)

func FreeSpaceBudget(ctx context.Context, dir string) (budget, reserve int64, err error) {
	usage, err := disk.UsageWithContext(ctx, dir)
	if err != nil {
		return 0, 0, err
	}
	// Keep at least 1 GiB or 5% of the filesystem free.
	reserve = max(1<<30, int64(usage.Total/20))
	return int64(usage.Free) - reserve, reserve, nil
}

func ResolveConfiguredContainerDirectory(ctx context.Context, configuredPath, defaultPath string) string {
	directory := cmp.Or(strings.TrimSpace(configuredPath), defaultPath)

	// Handle mapping format: "container_path:host_path"
	if parts := strings.SplitN(directory, ":", 2); len(parts) == 2 {
		if !IsWindowsDrivePath(directory) && strings.HasPrefix(parts[0], "/") {
			directory = parts[0]
		}
	}

	return resolveProjectsDirectoryPath(ctx, directory)
}

func GetProjectsDirectory(ctx context.Context, projectsDir string) (string, error) {
	projectsDirectory := ResolveConfiguredContainerDirectory(ctx, projectsDir, "/app/data/projects")

	if _, statErr := (acfs.Host{}).Stat(ctx, projectsDirectory, acfs.StatOptions{FollowFinal: true}); errors.Is(statErr, fs.ErrNotExist) {
		if mkdirAllErr := (acfs.Host{}).MkdirAll(ctx, projectsDirectory, kitfs.DirPerm); mkdirAllErr != nil {
			return "", mkdirAllErr
		}
		slog.InfoContext(ctx, "Created projects directory", "path", projectsDirectory)
	}

	return projectsDirectory, nil
}

func GetTemplatesDirectory(ctx context.Context, templatesDir string) (string, error) {
	resolved := ResolveConfiguredContainerDirectory(ctx, templatesDir, "/app/data/templates")
	if _, statErr := (acfs.Host{}).Stat(ctx, resolved, acfs.StatOptions{FollowFinal: true}); errors.Is(statErr, fs.ErrNotExist) {
		if mkdirAllErr := (acfs.Host{}).MkdirAll(ctx, resolved, kitfs.DirPerm); mkdirAllErr != nil {
			return "", mkdirAllErr
		}
		slog.InfoContext(ctx, "Created templates directory", "path", resolved)
	}
	return resolved, nil
}

func resolveProjectsDirectoryPath(ctx context.Context, projectsDirectory string) string {
	if filepath.IsAbs(projectsDirectory) {
		return filepath.Clean(projectsDirectory)
	}

	if backendRoot, ok := findBackendModuleRoot(ctx).Get(); ok {
		return filepath.Clean(filepath.Join(backendRoot, projectsDirectory))
	}

	absDir, err := filepath.Abs(projectsDirectory)
	if err == nil {
		return filepath.Clean(absDir)
	}

	return filepath.Clean(projectsDirectory)
}

func findBackendModuleRoot(ctx context.Context) kit.Option[string] {
	cwd, err := os.Getwd()
	if err != nil {
		return kit.None[string]()
	}

	candidates := []string{
		cwd,
		filepath.Join(cwd, "backend"),
	}

	for _, candidate := range candidates {
		if isBackendModuleRoot(ctx, candidate) {
			return kit.Some(candidate)
		}
	}

	return kit.None[string]()
}

func isBackendModuleRoot(ctx context.Context, root string) bool {
	for _, name := range []string{"go.mod", "internal", "pkg"} {
		if _, err := (acfs.Host{}).Stat(ctx, filepath.Join(root, name), acfs.StatOptions{FollowFinal: true}); err != nil {
			return false
		}
	}
	return true
}

func IsSafeSubdirectory(baseDir, subdir string) bool {
	absBase, err1 := filepath.Abs(baseDir)
	absSubdir, err2 := filepath.Abs(subdir)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(absBase, absSubdir)
	return err == nil && filepath.IsLocal(rel)
}

// ResolveRelative joins a relative filesystem path to baseDir without enforcing containment.
func ResolveRelative[P ~string](baseDir string, candidate P) P {
	if filepath.IsAbs(string(candidate)) {
		return candidate
	}
	return P(filepath.Join(baseDir, string(candidate)))
}

func ResolvePathWithinDir(baseDir, candidate string) (string, error) {
	resolvedBase, err := filepath.Abs(filepath.Clean(baseDir))
	if err != nil {
		return "", fmt.Errorf("failed to resolve base directory %q: %w", baseDir, err)
	}

	resolvedPath, err := filepath.Abs(ResolveRelative(resolvedBase, candidate))
	if err != nil {
		return "", fmt.Errorf("failed to resolve path %q: %w", candidate, err)
	}
	if !IsSafeSubdirectory(resolvedBase, resolvedPath) {
		return "", fmt.Errorf("path %q escapes directory %q", candidate, baseDir)
	}

	return resolvedPath, nil
}

func JoinHostRelativePath(base, rel string) string {
	rel = strings.ReplaceAll(rel, "\\", "/")
	if rel == "" || rel == "." {
		return base
	}

	useBackslash := IsWindowsDrivePath(base) && strings.Contains(base, "\\")
	normalized := strings.ReplaceAll(base, "\\", "/")

	drive := ""
	if IsWindowsDrivePath(normalized) {
		drive, normalized = normalized[:2], normalized[2:]
	}

	joined := drive + path.Join(normalized, rel)
	if useBackslash {
		joined = strings.ReplaceAll(joined, "/", "\\")
	}
	return joined
}

func IsWindowsDrivePath(candidate string) bool {
	if len(candidate) < 3 {
		return false
	}
	return ((candidate[0] >= 'a' && candidate[0] <= 'z') || (candidate[0] >= 'A' && candidate[0] <= 'Z')) &&
		candidate[1] == ':' &&
		(candidate[2] == '/' || candidate[2] == '\\')
}
