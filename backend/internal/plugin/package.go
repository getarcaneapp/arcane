package plugin

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"go.yaml.in/yaml/v4"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/types/v3"
	"getarcane.dev/types/v3/plugin"
)

type bundle struct {
	files plugin.Files
	manifest
}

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
	return m.validateHooks()
}

func localBundle(id string) (bundle, error) {
	root, err := os.OpenRoot(filepath.Join(directory, id))
	if err != nil {
		return bundle{}, err
	}
	defer func() { _ = root.Close() }()
	return readBundle(root.FS(), id)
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
		return bundle{}, err
	}
	return bundle{manifest: m, files: files}, nil
}

// digest covers file contents, because Arcane versions can compress the same package differently.
func (b bundle) digest() string {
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
	if writeErr := b.write(false); writeErr != nil {
		return bundle{}, writeErr
	}
	s.mu.Lock()
	s.plugins[b.ID] = installed{info: info, digest: b.digest()}
	s.mu.Unlock()
	return b, nil
}

func (b bundle) write(replace bool) error {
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
		Distribute:            item.info.Distributed,
		Enabled:               item.info.Enabled,
	}, b.digest(), ""), nil
}
