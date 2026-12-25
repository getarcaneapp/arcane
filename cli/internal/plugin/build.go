package plugin

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"

	"kit.getarcane.app/fs/atomic"

	"getarcane.dev/types/v3/plugin"
)

type (
	BuildOptions struct {
		Dir     string
		Archive string
		Targets []string
		Index   bool
	}

	registryEntry struct {
		PackageURL string `json:"packageUrl"`
		SHA256     string `json:"sha256"`
		plugin.Package
	}

	registryIndex struct {
		Name    string          `json:"name"`
		Version string          `json:"version"`
		Plugins []registryEntry `json:"plugins"`
	}
)

// Build runs the author's local executable to obtain metadata, then packages each target.
func Build(ctx context.Context, opts BuildOptions) (string, error) {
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
	src, err := filepath.Abs(opts.Dir)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(src)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	args := []string{"build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w"}
	if _, statErr := root.Stat("go.mod"); errors.Is(statErr, os.ErrNotExist) {
		overlay, overlayErr := writeModule(work, src)
		if overlayErr != nil {
			return "", overlayErr
		}
		args = append(args, "-overlay", overlay)
	}
	host, targets := runtime.GOOS+"-"+runtime.GOARCH, opts.Targets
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
		path := filepath.Join(work, "bin", platform)
		cmd := exec.CommandContext(ctx, "go", append(slices.Clip(args), "-o", path, ".")...)
		cmd.Dir = src
		cmd.Env = append(os.Environ(), "GOOS="+system, "GOARCH="+arch, "CGO_ENABLED=0", "GOWORK=off", "GOTMPDIR="+work, "PWD="+src)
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
	path := cmp.Or(opts.Archive, spec.ID+".zip")
	if writeErr := atomic.WriteFile(path, archive, 0o644); writeErr != nil || !opts.Index {
		return path, writeErr
	}
	sum := sha256.Sum256(archive)
	packageURL := &url.URL{Path: filepath.Base(path)}
	//exhaustruct:enforce
	entry := registryEntry{
		PackageURL: packageURL.String(),
		SHA256:     hex.EncodeToString(sum[:]),
		Package:    pkg,
	}
	//exhaustruct:enforce
	registry := registryIndex{
		Name:    spec.Name,
		Version: "1",
		Plugins: []registryEntry{entry},
	}
	index, err := json.Marshal(registry, json.Deterministic(true), jsontext.WithIndent("  "))
	if err != nil {
		return "", err
	}
	return path, atomic.WriteFile(filepath.Join(filepath.Dir(path), "index.json"), index, 0o644)
}

// writeModule gives a source directory without go.mod a temporary one through a build overlay.
func writeModule(work, src string) (string, error) {
	sdk := filepath.Join(work, "sdk")
	if err := os.CopyFS(sdk, plugin.Source); err != nil {
		return "", err
	}
	const path = "getarcane.dev/types/v3/plugin"
	module := filepath.Join(work, "plugin.mod")
	overlay := filepath.Join(work, "overlay.json")
	replace, err := json.Marshal(map[string]map[string]string{"Replace": {filepath.Join(src, "go.mod"): module}})
	if err != nil {
		return "", err
	}
	for name, data := range map[string]string{
		filepath.Join(sdk, "go.mod"): "module " + path + "\n\ngo 1.27\n",
		module: "module arcane.local/plugin\n\ngo 1.27\n\nrequire " + path + " v0.0.0\n\nreplace " + path + " => " +
			strconv.Quote(filepath.ToSlash(sdk)) + "\n",
		overlay: string(replace),
	} {
		if writeErr := os.WriteFile(name, []byte(data), 0o600); writeErr != nil {
			return "", writeErr
		}
	}
	return overlay, nil
}
