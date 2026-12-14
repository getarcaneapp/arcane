package quadlets

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/pkg/podman"
	"getarcane.dev/types/v3"
)

func (s *Service) Preview(ctx context.Context, req types.QuadletInstallRequest) (types.QuadletPreview, error) {
	rt, err := s.runtime(ctx)
	if err != nil {
		return types.QuadletPreview{}, err
	}
	name, err := quadletFileName(req.Name)
	if err != nil {
		return types.QuadletPreview{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var generator string
	for _, candidate := range []string{"/usr/libexec/podman/quadlet", "/usr/lib/podman/quadlet", "/usr/lib/systemd/system-generators/podman-system-generator"} {
		version, versionErr := exec.CommandContext(ctx, candidate, "-version").Output()
		if versionErr == nil && strings.TrimSpace(string(version)) == rt.Version {
			generator = candidate
			break
		}
	}
	if generator == "" {
		return types.QuadletPreview{}, common.Classify(common.ErrUnavailable, fmt.Errorf("no matching Quadlet generator for Podman %s on this agent; only editor checks are available", rt.Version))
	}
	dir, err := os.MkdirTemp("", "arcane-quadlet-")
	if err != nil {
		return types.QuadletPreview{}, fmt.Errorf("create preview directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return types.QuadletPreview{}, fmt.Errorf("open preview directory: %w", err)
	}
	defer func() { _ = root.Close() }()
	files, err := podman.ValidateQuadletFiles(append([]types.QuadletFile{{Name: name, Content: req.Content}}, req.ExtraFiles...))
	if err != nil {
		return types.QuadletPreview{}, err
	}
	for _, file := range files {
		if writeErr := root.WriteFile(file.Name, []byte(file.Content), 0o600); writeErr != nil {
			return types.QuadletPreview{}, fmt.Errorf("write preview file: %w", writeErr)
		}
	}
	args := []string{"-dryrun", "-no-kmsg-log"}
	if rt.Rootless {
		args = append(args, "-user")
	}
	var diagnostics bytes.Buffer
	cmd := exec.CommandContext(ctx, generator, args...)
	cmd.Dir = dir
	cmd.Env = []string{"QUADLET_UNIT_DIRS=" + dir, "HOME=" + dir, "PATH=/usr/bin:/bin"}
	cmd.Stderr = &diagnostics
	output, runErr := cmd.Output()
	if ctx.Err() != nil {
		return types.QuadletPreview{}, ctx.Err()
	}
	if _, exited := errors.AsType[*exec.ExitError](runErr); runErr != nil && !exited {
		return types.QuadletPreview{}, fmt.Errorf("run Quadlet generator: %w", runErr)
	}
	return types.QuadletPreview{ //exhaustruct:enforce
		Generated:   strings.ReplaceAll(string(output), dir+"/", "./"),
		Diagnostics: strings.ReplaceAll(diagnostics.String(), dir+"/", "./"),
		Valid:       runErr == nil && len(output) > 0,
	}, nil
}

func (s *Service) Journal(ctx context.Context, name string) (string, error) {
	rt, err := s.runtime(ctx)
	if err != nil {
		return "", err
	}
	entry, err := find(ctx, rt.Client, name)
	if err != nil {
		return "", err
	}
	unit := describe(entry).UnitName
	if unit == "" || strings.ContainsAny(unit, "*?[]") || !rt.Systemd.Availability(ctx).Available {
		return "", common.Classify(common.ErrUnavailable, errors.New("no local systemd unit available for this Quadlet"))
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	args := []string{"--no-pager", "--quiet", "--lines=100", "--output=short-iso", "--unit=" + unit}
	if rt.Rootless {
		args = append(args, "--user")
	}
	out, runErr := exec.CommandContext(ctx, "journalctl", args...).Output()
	if runErr != nil {
		return "", common.Classify(common.ErrUnavailable, fmt.Errorf("read systemd journal for %s: %w", unit, runErr))
	}
	return string(out), nil
}
