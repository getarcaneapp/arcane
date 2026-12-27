package cmdutil

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"

	"github.com/spf13/cobra"

	"kit.getarcane.app/acfs"

	"getarcane.dev/cli/v3/internal/output"
)

func FileError(path string, err error) error {
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		return fmt.Errorf("%s: %w", path, pathErr.Err)
	}
	return err
}

func ReadInput(cmd *cobra.Command, path, label string) ([]byte, error) {
	if path == "-" {
		data, err := output.ReadWithContext(cmd.Context(), cmd.InOrStdin(), io.ReadAll)
		if err != nil {
			return nil, fmt.Errorf("failed to read %s from stdin: %w", label, err)
		}
		return data, nil
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", label, err)
	}
	data, err := acfs.Host{Special: true}.ReadFile(cmd.Context(), absPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", label, FileError(path, err))
	}
	return data, nil
}
