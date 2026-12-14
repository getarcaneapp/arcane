package quadlets

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"time"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/pkg/podman"
	"getarcane.dev/arcane/v3/pkg/selfcontainer"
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
	defer func() {
		if cleanupErr := os.RemoveAll(dir); cleanupErr != nil {
			slog.ErrorContext(ctx, "Failed to remove Quadlet preview directory", "path", dir, "error", cleanupErr)
		}
	}()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return types.QuadletPreview{}, fmt.Errorf("open preview directory: %w", err)
	}
	defer func() {
		if closeErr := root.Close(); closeErr != nil {
			slog.WarnContext(ctx, "Failed to close Quadlet preview directory", "path", dir, "error", closeErr)
		}
	}()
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

// A mounted bus can manage units without providing any access to their journal.
func journalArgs(ctx context.Context, rt Runtime, detail types.QuadletDetail) []string {
	if !rt.Local || detail.Template || detail.UnitName == "" || strings.ContainsAny(detail.UnitName, "*?[]") {
		return nil
	}
	args := []string{"--no-pager", "--quiet"}
	if selfcontainer.RunningInContainer() {
		args = append(args, "--directory=/run/arcane-journal")
	}
	if rt.Rootless {
		args = append(args, "--user")
	} else {
		args = append(args, "--system")
	}
	// An unreadable journal can exit successfully with no output. Probe the scope, not a possibly new unit.
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cursor, err := exec.CommandContext(ctx, "journalctl", append(args, "--lines=1", "--output=json", "--output-fields=__CURSOR")...).Output()
	if err != nil || len(cursor) == 0 {
		return nil
	}
	return append(args, "--lines=100", "--output=short-iso", "--unit="+detail.UnitName)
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
	detail := describe(entry)
	args := journalArgs(ctx, rt, detail)
	if args == nil {
		return "", common.Classify(common.ErrUnavailable, errors.New("host journal unavailable: check journalctl, the journal mount and read permissions on this agent"))
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, runErr := exec.CommandContext(ctx, "journalctl", args...).Output()
	if runErr != nil {
		return "", common.Classify(common.ErrUnavailable, fmt.Errorf("read systemd journal for %s: %w", detail.UnitName, runErr))
	}
	return string(out), nil
}
