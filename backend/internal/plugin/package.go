package plugin

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"kit.getarcane.app/fs/atomic"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/types/v3"
	"getarcane.dev/types/v3/plugin"
)

type (
	bundle struct {
		files      plugin.Files
		fullDigest string
		manifest
	}
	receipt struct {
		Files  map[string]string `json:"files"`
		Digest string            `json:"digest"`
	}
)

const receiptFile = "bin/.arcane.json"

func (m manifest) validate() error {
	if !plugin.ValidID.MatchString(m.ID) || m.APIVersion != 1 || m.Version == "" || m.Name == "" || m.Backend != "native" || len(m.Targets) == 0 {
		return errors.New("invalid plugin manifest")
	}
	seen := make(map[string]bool, len(m.Permissions))
	for _, permission := range m.Permissions {
		if permission != "*" && !authz.IsKnownPermission(permission) {
			return fmt.Errorf("unknown permission %q", permission)
		}
		if seen[permission] {
			return fmt.Errorf("duplicate plugin permission %q", permission)
		}
		seen[permission] = true
	}
	if len(m.PublicRoutes) > 0 && !m.HTTP {
		return errors.New("public routes require an HTTP handler")
	}
	for _, route := range m.PublicRoutes {
		if !strings.HasPrefix(route, "/") || (route != "/" && path.Clean(route) != strings.TrimSuffix(route, "/")) {
			return fmt.Errorf("invalid public route %q", route)
		}
	}
	// These IDs would share paths with Arcane's own plugin endpoints.
	if m.HTTP && slices.Contains([]string{"store", "signin"}, m.ID) {
		return fmt.Errorf("plugin ID %q cannot serve HTTP", m.ID)
	}
	return m.validateHooks()
}

func (s *Service) localBundle(id string) (bundle, error) {
	root, err := os.OpenRoot(filepath.Join(directory, id))
	if err != nil {
		return bundle{}, err
	}
	defer func() { _ = root.Close() }()
	b, err := readBundle(root.FS(), id)
	if s.manager || !errors.Is(err, fs.ErrNotExist) || !slices.Contains(b.Targets, currentPlatform) {
		return b, err
	}
	return b.readTrimmed(root.FS())
}

func (b bundle) readTrimmed(source fs.FS) (bundle, error) {
	data, err := plugin.ReadAsset(source, receiptFile, 64<<10)
	if err != nil {
		return bundle{}, fmt.Errorf("read plugin receipt: %w", err)
	}
	var saved receipt
	if parseErr := json.Unmarshal(data, &saved); parseErr != nil {
		return bundle{}, fmt.Errorf("parse plugin receipt: %w", parseErr)
	}
	targets := []string{currentPlatform}
	_, missing := fs.Stat(source, "bin/"+currentPlatform)
	if errors.Is(missing, fs.ErrNotExist) {
		targets = nil
	}
	//exhaustruct:enforce
	local := plugin.Package{Targets: targets, Manifest: b.Manifest}
	files, err := local.Read(source, source, b.files["plugin.yaml"])
	if err != nil {
		return bundle{}, err
	}
	for name, content := range files {
		sum := sha256.Sum256(content)
		if saved.Files[name] != hex.EncodeToString(sum[:]) {
			return bundle{}, errDifferentPackage
		}
	}
	if saved.Digest == "" {
		return bundle{}, errDifferentPackage
	}
	//exhaustruct:enforce
	return bundle{
		files:      files,
		fullDigest: saved.Digest,
		manifest:   b.manifest,
	}, missing
}

func (b bundle) trim(dir string) error {
	foreign := slices.DeleteFunc(slices.Clone(b.Targets), func(target string) bool { return target == currentPlatform })
	if len(foreign) == 0 || len(foreign) == len(b.Targets) {
		return nil
	}
	if b.fullDigest == "" {
		sums := make(map[string]string, len(b.files))
		for name, content := range b.files {
			sum := sha256.Sum256(content)
			sums[name] = hex.EncodeToString(sum[:])
		}
		//exhaustruct:enforce
		saved := receipt{Files: sums, Digest: b.digest()}
		data, err := json.Marshal(saved)
		if err != nil {
			return err
		}
		if writeErr := atomic.WriteFile(filepath.Join(dir, receiptFile), data, 0o600); writeErr != nil {
			return writeErr
		}
	}
	for _, target := range foreign {
		if err := os.Remove(filepath.Join(dir, "bin", target)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Only the manifest and its declared assets cross the manager-agent boundary.
func readBundle(source fs.FS, expectedID string) (bundle, error) {
	data, err := plugin.ReadAsset(source, "plugin.yaml", 64<<10)
	if err != nil {
		return bundle{}, fmt.Errorf("read plugin.yaml at the package root: %w", err)
	}
	var m manifest
	if parseErr := yaml.Load(data, &m, yaml.WithKnownFields()); parseErr != nil {
		return bundle{}, parseErr
	}
	if identityErr := m.validate(); identityErr != nil {
		return bundle{}, identityErr
	}
	if expectedID != "" && m.ID != expectedID {
		return bundle{}, errors.New("plugin ID mismatch")
	}
	files, err := plugin.Package(m).Read(source, source, data)
	if err != nil {
		return bundle{manifest: m, files: plugin.Files{"plugin.yaml": data}}, err
	}
	return bundle{manifest: m, files: files}, nil
}

// digest covers file contents, because Arcane versions can compress the same package differently.
func (b bundle) digest() string {
	if b.fullDigest != "" {
		return b.fullDigest
	}
	hash := sha256.New()
	for _, name := range slices.Sorted(maps.Keys(b.files)) {
		_, _ = fmt.Fprintf(hash, "%s\x00%d\x00", name, len(b.files[name]))
		_, _ = hash.Write(b.files[name])
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func readArchive(data []byte, expectedID string) (bundle, error) {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return bundle{}, err
	}
	return readBundle(reader, expectedID)
}

func (s *Service) stage(data []byte, expectedID string, listing *manifest) (bundle, error) {
	b, err := readArchive(data, expectedID)
	if err != nil {
		return bundle{}, common.Classify(common.ErrValidation, err)
	}
	if listing != nil {
		// Compare the package representation, which omits empty optional collections.
		want, encodeErr := yaml.Dump(*listing)
		if encodeErr != nil {
			return bundle{}, encodeErr
		}
		got, encodeErr := yaml.Dump(b.manifest)
		if encodeErr != nil {
			return bundle{}, encodeErr
		}
		if !bytes.Equal(got, want) {
			return bundle{}, common.Classify(common.ErrValidation, errors.New("package manifest differs from the registry listing"))
		}
	}
	info := b.info(pluginSettings{}, "", "")
	if info.UnsupportedPlatform != "" {
		return bundle{}, common.Classify(common.ErrValidation, errUnsupportedPlatform)
	}
	if s.lookup(b.ID).info.ID != "" {
		return b, nil
	}
	if writeErr := s.write(b, false); writeErr != nil {
		return bundle{}, writeErr
	}
	s.mu.Lock()
	s.plugins[b.ID] = installed{info: info, digest: b.digest()}
	s.mu.Unlock()
	return b, nil
}

func (s *Service) write(b bundle, replace bool) error {
	if dirErr := os.MkdirAll(directory, 0o750); dirErr != nil {
		return dirErr
	}
	target := filepath.Join(directory, b.ID)
	if _, err := os.Lstat(target); !replace && !errors.Is(err, fs.ErrNotExist) {
		return common.Classify(common.ErrConflict, errors.New("plugin directory already exists"))
	}
	stage, err := os.MkdirTemp(directory, ".import-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stage) }()
	for path, data := range b.files {
		local, localErr := filepath.Localize(path)
		if localErr != nil {
			return localErr
		}
		file := filepath.Join(stage, local)
		if dirErr := os.MkdirAll(filepath.Dir(file), 0o750); dirErr != nil {
			return dirErr
		}
		if writeErr := os.WriteFile(file, data, 0o600); writeErr != nil {
			return writeErr
		}
	}
	if !s.manager {
		if trimErr := b.trim(stage); trimErr != nil {
			return trimErr
		}
	}
	if !replace {
		return os.Rename(stage, target)
	}
	old := filepath.Join(directory, replacedPrefix+b.ID)
	if removeErr := os.RemoveAll(old); removeErr != nil {
		return removeErr
	}
	if moveErr := os.Rename(target, old); moveErr != nil && !errors.Is(moveErr, fs.ErrNotExist) {
		return moveErr
	}
	if moveErr := os.Rename(stage, target); moveErr != nil {
		return errors.Join(moveErr, os.Rename(old, target))
	}
	return nil
}

func restoreReplaced(id string) error {
	target := filepath.Join(directory, id)
	if err := os.RemoveAll(target); err != nil {
		return err
	}
	return os.Rename(filepath.Join(directory, replacedPrefix+id), target)
}

func (s *Service) Import(data []byte) (types.PluginInfo, error) {
	s.installMu.Lock()
	defer s.installMu.Unlock()
	b, err := s.stage(data, "", nil)
	if err != nil {
		return types.PluginInfo{}, err
	}
	item := s.lookup(b.ID)
	if item.info.Version != "" && item.digest == b.digest() {
		return item.info, nil
	}
	if item.info.Version == "" || item.info.Version == b.Version {
		return types.PluginInfo{}, common.Classify(common.ErrConflict, errors.New("plugin ID already in use"))
	}
	s.uploads[b.ID] = b
	return b.info(pluginSettings{
		BackgroundPermissions: item.info.BackgroundPermissions,
		PublicRoutes:          item.info.ApprovedRoutes,
		Distribute:            item.info.Distributed,
		Enabled:               item.info.Enabled,
	}, b.digest(), ""), nil
}
