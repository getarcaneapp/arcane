package upgrade

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"
	"kit.getarcane.app/semver"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/arcane/v3/pkg/workspace"
	"getarcane.dev/types/v3"
)

type (
	downloadProgress struct {
		feed    *progressFeed
		total   int64
		read    int64
		percent int
	}
)

const (
	releaseDownloadURL   = "https://github.com/getarcaneapp/arcane/releases/download/"
	maxReleaseChecksums  = 1 << 20
	binaryVersionTimeout = 30 * time.Second
)

var releasePlatforms = []string{
	"darwin/amd64", "darwin/arm64",
	"linux/386", "linux/amd64", "linux/arm", "linux/arm64", "linux/riscv64",
}

func (d *downloadProgress) Write(p []byte) (int, error) {
	d.read += int64(len(p))
	if percent := int(d.read * pullPercentCeiling / max(d.total, d.read, 1)); percent > d.percent {
		d.percent = percent
		d.feed.emit(types.UpgradeProgressEventProgress, percent, "")
	}
	return len(p), nil
}

func standaloneExecutable() (string, error) {
	if !semver.IsStable(strings.TrimSpace(config.Version)) {
		return "", common.Classify(common.ErrConflict, fmt.Errorf("this Arcane build (%s) is not a release version, so it cannot update itself", config.Version))
	}
	if platform := runtime.GOOS + "/" + runtime.GOARCH; !slices.Contains(releasePlatforms, platform) {
		return "", common.Classify(common.ErrConflict, fmt.Errorf("no Arcane release binary is published for %s", platform))
	}
	executable, err := os.Executable()
	if err == nil {
		executable, err = filepath.EvalSymlinks(executable)
	}
	if err != nil {
		return "", fmt.Errorf("locate the Arcane binary: %w", err)
	}
	for _, target := range []string{executable, filepath.Dir(executable)} {
		if writableErr := workspace.CheckWritable(target); writableErr != nil {
			return "", common.Classify(common.ErrConflict, fmt.Errorf("the user running Arcane cannot write to %s, so Arcane cannot replace its binary: %w", target, writableErr))
		}
	}
	return executable, nil
}

func (s *Service) prepareStandaloneUpgrade(ctx context.Context, user types.Actor, targetVersion string) (*preparedUpgrade, error) {
	executable, err := standaloneExecutable()
	if err != nil {
		return nil, err
	}
	info := s.versionService.GetAppVersionInfo(ctx, false)
	toVersion := cmp.Or(strings.TrimSpace(targetVersion), info.NewestVersion)
	if toVersion == "" {
		return nil, errors.New("the newest Arcane release could not be resolved")
	}
	toVersion = kit.EnsurePrefix(toVersion, "v")
	if !semver.IsStable(toVersion) {
		return nil, common.Classify(common.ErrValidation, fmt.Errorf("%s is not a release version, so it has no binary to install", toVersion))
	}
	if semver.Compare(toVersion, info.CurrentVersion) < 0 {
		return nil, common.Classify(common.ErrConflict, fmt.Errorf("release %s is older than the running %s; refusing to downgrade", toVersion, info.CurrentVersion))
	}

	metadata := database.JSON{
		"action":      "system_upgrade_binary",
		"method":      "binary",
		"executable":  executable,
		"fromVersion": info.CurrentVersion,
		"toVersion":   toVersion,
	}
	if logUserEventErr := s.eventService.LogUserEvent(ctx, eventInternal.EventTypeSystemUpgrade, user.ID, user.Username, metadata); logUserEventErr != nil {
		slog.WarnContext(ctx, "Failed to log upgrade event", "error", logUserEventErr)
	}
	s.progress.start(info.CurrentVersion, toVersion)
	return &preparedUpgrade{
		metadata:    metadata,
		executable:  executable,
		fromVersion: info.CurrentVersion,
		toVersion:   toVersion,
	}, nil
}

func (s *Service) replaceExecutable(ctx context.Context, prepared *preparedUpgrade) (string, error) {
	if semver.Compare(prepared.toVersion, prepared.fromVersion) == 0 {
		s.progress.emit(types.UpgradeProgressEventLog, 0, fmt.Sprintf("Arcane %s is %s", prepared.toVersion, upgraderUnchangedMessage))
		s.progress.finish("")
		return "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, timeouts.GetDuration(s.settingsService.GetSettingsConfig().DockerImagePullTimeout.AsInt(), timeouts.DefaultDockerImagePull))
	defer cancel()

	version := strings.TrimPrefix(prepared.toVersion, "v")
	asset := fmt.Sprintf("%s_%s_%s", kit.Ternary(s.agentEnabled, "arcane-agent", "arcane"), runtime.GOOS, kit.Ternary(runtime.GOARCH == "arm", "armv7", runtime.GOARCH))
	slog.InfoContext(ctx, "Downloading Arcane release", "version", prepared.toVersion, "asset", asset)
	s.progress.emit(types.UpgradeProgressEventLog, 0, fmt.Sprintf("Downloading %s %s", asset, prepared.toVersion))

	checksums, err := openReleaseAsset(ctx, prepared.toVersion, "arcane_"+version+"_checksums.txt")
	if err != nil {
		return "", err
	}
	defer func() { _ = checksums.Body.Close() }()
	list, err := io.ReadAll(io.LimitReader(checksums.Body, maxReleaseChecksums))
	if err != nil {
		return "", fmt.Errorf("download release checksums: %w", err)
	}
	expected := ""
	for line := range strings.Lines(string(list)) {
		if sum, name, _ := strings.Cut(strings.TrimSpace(line), "  "); name == asset {
			expected = sum
		}
	}
	if expected == "" {
		return "", fmt.Errorf("release %s does not list a checksum for %s", prepared.toVersion, asset)
	}

	download := prepared.executable + ".download"
	if removeErr := (acfs.Host{}).Remove(ctx, download); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
		return "", fmt.Errorf("remove the previous download: %w", removeErr)
	}
	defer func() { _ = acfs.Host{}.Remove(context.WithoutCancel(ctx), download) }()
	if downloadErr := s.downloadRelease(ctx, prepared.toVersion, asset, expected, download); downloadErr != nil {
		return "", downloadErr
	}
	s.progress.emit(types.UpgradeProgressEventLog, pullPercentCeiling, "Checksum verified")

	versionCtx, versionCancel := context.WithTimeout(ctx, binaryVersionTimeout)
	defer versionCancel()
	output, err := exec.CommandContext(versionCtx, download, "--version").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("the downloaded binary does not run on this host: %w: %s", err, strings.TrimSpace(string(output)))
	}
	if !slices.Contains(strings.Fields(string(output)), version) {
		return "", fmt.Errorf("the downloaded binary is not version %s: %s", version, strings.TrimSpace(string(output)))
	}
	previous := prepared.executable + ".old"
	if removeErr := (acfs.Host{}).Remove(ctx, previous); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
		return "", fmt.Errorf("remove the older Arcane binary: %w", removeErr)
	}
	if linkErr := os.Link(prepared.executable, previous); linkErr != nil {
		return "", fmt.Errorf("keep the previous Arcane binary: %w", linkErr)
	}
	if renameErr := (acfs.Host{}).Rename(ctx, download, prepared.executable); renameErr != nil {
		return "", fmt.Errorf("replace the Arcane binary: %w", renameErr)
	}

	slog.InfoContext(ctx, "Arcane binary replaced; restarting", "version", prepared.toVersion, "executable", prepared.executable, "previous", previous)
	s.progress.emit(types.UpgradeProgressEventStage, pullPercentCeiling, string(UpgradeStageUpgrading))
	s.progress.emit(types.UpgradeProgressEventLog, pullPercentCeiling, fmt.Sprintf("Installed %s; restarting", prepared.toVersion))
	s.cancelApp(common.ErrRestartRequested)
	return prepared.executable, nil
}

func (s *Service) downloadRelease(ctx context.Context, version, asset, expected, target string) error {
	resp, err := openReleaseAsset(ctx, version, asset)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	file, err := acfs.Host{}.OpenFile(ctx, target, acfs.OpenOptions{
		Mode:      0o755,
		Write:     true,
		Create:    true,
		Exclusive: true,
	})
	if err != nil {
		return fmt.Errorf("create the new Arcane binary: %w", err)
	}
	hash := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(file, hash, &downloadProgress{feed: s.progress, total: resp.ContentLength}), resp.Body)
	if writeErr := errors.Join(copyErr, file.Chmod(0o755), file.Sync(), file.Close()); writeErr != nil {
		return fmt.Errorf("download %s: %w", asset, writeErr)
	}
	if actual := hex.EncodeToString(hash.Sum(nil)); !strings.EqualFold(actual, expected) {
		return fmt.Errorf("the checksum of %s does not match release %s", asset, version)
	}
	return nil
}

func openReleaseAsset(ctx context.Context, version, name string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releaseDownloadURL+version+"/"+name, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", name, err)
	}
	resp, err := httpx.NewHTTPClient(httpx.ClientConfig{}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", name, err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("download %s from release %s: %s", name, version, resp.Status)
	}
	return resp, nil
}
