package plugin

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"go/build"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"

	"kit.getarcane.app/fs/atomic"

	"getarcane.dev/types/v3/plugin"
)

// Build runs the author's local executable to obtain metadata, then packages each target.
func Build(ctx context.Context, dir, dest string, targets []string) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	if dirErr := os.MkdirAll(cache, 0o700); dirErr != nil {
		return "", dirErr
	}
	work, err := os.MkdirTemp(cache, "arcane-plugin-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(work) }()
	src, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(src)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	cwd := src
	if _, statErr := root.Stat("go.mod"); errors.Is(statErr, os.ErrNotExist) {
		cwd = work
		if copyErr := os.CopyFS(work, plugin.Source); copyErr != nil {
			return "", copyErr
		}
		if writeErr := os.WriteFile(filepath.Join(work, "go.mod"), []byte("module getarcane.dev/types/v3/plugin\n\ngo 1.27\n"), 0o600); writeErr != nil {
			return "", writeErr
		}
	}
	host := runtime.GOOS + "-" + runtime.GOARCH
	if len(targets) == 0 {
		targets = []string{"darwin-amd64", "darwin-arm64", "linux-386", "linux-amd64", "linux-arm", "linux-arm64", "linux-riscv64", host}
	}
	slices.Sort(targets)
	targets = slices.Compact(targets)
	platforms := targets
	if !slices.Contains(platforms, host) {
		platforms = append(slices.Clip(platforms), host)
	}
	for _, platform := range platforms {
		system, arch, valid := strings.Cut(platform, "-")
		if !valid || !plugin.ValidID.MatchString(platform) {
			return "", fmt.Errorf("invalid target %q, use os-arch", platform)
		}
		entries := []string{"."}
		if cwd == work {
			// Go ignores build constraints on files named explicitly, so select them for the target first.
			target := build.Default
			target.GOOS, target.GOARCH, target.CgoEnabled = system, arch, false
			pkg, importErr := target.ImportDir(src, 0)
			if importErr != nil {
				return "", fmt.Errorf("read plugin source for %s: %w", platform, importErr)
			}
			entries = nil
			for _, name := range pkg.GoFiles {
				entries = append(entries, filepath.Join(src, name))
			}
		}
		path := filepath.Join(work, "bin", platform)
		cmd := exec.CommandContext(ctx, "go", append([]string{"build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w", "-o", path}, entries...)...)
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), "GOOS="+system, "GOARCH="+arch, "CGO_ENABLED=0", "GOWORK=off", "GOTMPDIR="+work)
		if platform == "linux-arm" {
			cmd.Env = append(cmd.Env, "GOARM=7")
		}
		if out, buildErr := cmd.CombinedOutput(); buildErr != nil {
			return "", fmt.Errorf("build plugin for %s: %w\n%s", platform, buildErr, out)
		}
	}
	manifestCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(manifestCtx, filepath.Join(work, "bin", host), "--manifest")
	cmd.Dir = src
	cmd.Stderr = os.Stderr
	output, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("describe plugin: %w", err)
	}
	var spec plugin.Manifest
	if parseErr := json.Unmarshal(output, &spec); parseErr != nil {
		return "", fmt.Errorf("expected plugin.Register metadata: %w", parseErr)
	}
	if !plugin.ValidID.MatchString(spec.ID) || spec.Name == "" || spec.Version == "" {
		return "", errors.New("expected a valid plugin ID, name and version")
	}
	//exhaustruct:enforce
	pkg := plugin.Package{Manifest: spec, Targets: targets}
	data, err := yaml.Dump(pkg)
	if err != nil {
		return "", err
	}
	files, err := pkg.Read(root.FS(), os.DirFS(work), data)
	if err != nil {
		return "", err
	}
	archive, err := files.Archive()
	if err != nil {
		return "", err
	}
	path := cmp.Or(dest, spec.ID+".zip")
	return path, atomic.WriteFile(path, archive, 0o644)
}
