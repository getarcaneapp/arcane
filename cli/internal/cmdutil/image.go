package cmdutil

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"kit.getarcane.app/acfs"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/output"
)

type SaveImageOptions struct {
	Path           string
	File           string
	DefaultName    string
	FailureMessage string
}

func SaveImage(cmd *cobra.Command, c *client.Client, opts SaveImageOptions) error {
	resp, err := c.Request(cmd.Context(), http.MethodGet, opts.Path, nil)
	if err != nil {
		return fmt.Errorf("%s: %w", opts.FailureMessage, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if statusErr := EnsureSuccessStatus(resp); statusErr != nil {
		return fmt.Errorf("%s: %w", opts.FailureMessage, statusErr)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("%s: %w", opts.FailureMessage, err)
	}

	if opts.File == "-" {
		if _, writeErr := output.Stdout().Write(data); writeErr != nil {
			return fmt.Errorf("%s: %w", opts.FailureMessage, writeErr)
		}
		return nil
	}
	file := opts.File
	if file == "" {
		file = filepath.Base(opts.DefaultName + "." + strings.TrimPrefix(http.DetectContentType(data), "image/"))
	}
	target, err := filepath.Abs(file)
	if err != nil {
		return fmt.Errorf("failed to save %s: %w", file, err)
	}
	err = acfs.Host{}.Write(cmd.Context(), target, data, acfs.WriteOptions{Mode: 0o644, Exclusive: opts.File == ""})
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s already exists; pass a file name to choose where to save it", file)
	}
	if err != nil {
		return fmt.Errorf("failed to save %s: %w", file, err)
	}
	if JSONOutputEnabled(cmd) {
		return PrintJSON(struct {
			Path  string `json:"path"`
			Bytes int    `json:"bytes"`
		}{Path: file, Bytes: len(data)})
	}
	output.Success("Saved %s (%s)", file, output.Bytes(int64(len(data))))
	return nil
}
