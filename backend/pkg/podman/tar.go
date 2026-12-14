package podman

import (
	"archive/tar"
	"bytes"
	"fmt"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/types/v3"
)

func ValidateQuadletFiles(files []types.QuadletFile) ([]types.QuadletFile, error) {
	validated := make([]types.QuadletFile, 0, len(files))
	seen := make(map[string]struct{}, len(files))

	for _, file := range files {
		name, err := kit.ValidateFileName(file.Name)
		if err != nil {
			return nil, common.Classify(common.ErrBadRequest, fmt.Errorf("invalid file name %q: %w", file.Name, err))
		}
		if _, ok := seen[name]; ok {
			return nil, common.Classify(common.ErrBadRequest, fmt.Errorf("duplicate file name %q", name))
		}
		seen[name] = struct{}{}
		validated = append(validated, types.QuadletFile{Name: name, Content: file.Content}) //exhaustruct:enforce
	}
	return validated, nil
}

func buildTar(files []types.QuadletFile) (*bytes.Buffer, error) {
	validated, err := ValidateQuadletFiles(files)
	if err != nil {
		return nil, err
	}
	buf := &bytes.Buffer{}
	writer := tar.NewWriter(buf)
	for _, file := range validated {
		if headerErr := writer.WriteHeader(&tar.Header{
			Name:     file.Name,
			Mode:     0o644,
			Size:     int64(len(file.Content)),
			Typeflag: tar.TypeReg,
		}); headerErr != nil {
			return nil, fmt.Errorf("write tar header for %s: %w", file.Name, headerErr)
		}
		if _, writeErr := writer.Write([]byte(file.Content)); writeErr != nil {
			return nil, fmt.Errorf("write tar entry for %s: %w", file.Name, writeErr)
		}
	}

	if closeErr := writer.Close(); closeErr != nil {
		return nil, fmt.Errorf("close tar: %w", closeErr)
	}
	return buf, nil
}
