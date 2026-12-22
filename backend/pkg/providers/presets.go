package providers

import (
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"getarcane.dev/types/v3"
)

func LoadPresets(fsys fs.FS, dir string) ([]types.ProviderPreset, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, fmt.Errorf("failed to read provider presets: %w", err)
	}

	presets := make([]types.ProviderPreset, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") {
			continue
		}
		source, readErr := fs.ReadFile(fsys, path.Join(dir, entry.Name()))
		if readErr != nil {
			return nil, fmt.Errorf("failed to read provider preset %s: %w", entry.Name(), readErr)
		}
		definition, parseErr := ParseDefinition(source)
		if parseErr != nil {
			return nil, fmt.Errorf("invalid provider preset %s: %w", entry.Name(), parseErr)
		}
		presets = append(presets, types.ProviderPreset{ //exhaustruct:enforce
			Definition: definition,
			Source:     string(source),
		})
	}
	slices.SortFunc(presets, func(a, b types.ProviderPreset) int {
		return strings.Compare(strings.ToLower(a.Definition.Name), strings.ToLower(b.Definition.Name))
	})
	return presets, nil
}
