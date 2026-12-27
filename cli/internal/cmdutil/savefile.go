package cmdutil

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"kit.getarcane.app/acfs"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/output"
)

type (
	SaveSpec struct {
		Path           string
		OutputFile     string
		DefaultName    string
		FailureMessage string
		Label          string
		Timeout        time.Duration
	}
)

var imageExtensions = map[string]string{
	"image/svg+xml":            ".svg",
	"image/png":                ".png",
	"image/jpeg":               ".jpg",
	"image/webp":               ".webp",
	"image/x-icon":             ".ico",
	"image/vnd.microsoft.icon": ".ico",
}

func SaveDownload(cmd *cobra.Command, c *client.Client, spec SaveSpec) error {
	if spec.Timeout > 0 {
		c.SetTimeout(spec.Timeout)
	}
	resp, err := c.Request(cmd.Context(), http.MethodGet, spec.Path, nil)
	if err != nil {
		return fmt.Errorf("%s: %w", spec.FailureMessage, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if statusErr := EnsureSuccessStatus(resp); statusErr != nil {
		return fmt.Errorf("%s: %w", spec.FailureMessage, statusErr)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("%s: %w", spec.FailureMessage, err)
	}
	if spec.OutputFile == "-" {
		_, writeErr := output.Stdout().Write(data)
		return writeErr
	}
	name := spec.DefaultName
	if contentType, _, typeErr := mime.ParseMediaType(resp.Header.Get("Content-Type")); typeErr == nil && filepath.Ext(name) == "" {
		name += imageExtensions[contentType]
	}
	path, err := WriteOutputFile(cmd.Context(), cmp.Or(spec.OutputFile, name), data, spec.OutputFile == "")
	if err != nil {
		return err
	}
	if JSONOutputEnabled(cmd) {
		return PrintJSON(struct {
			Path  string `json:"path"`
			Bytes int    `json:"bytes"`
		}{Path: path, Bytes: len(data)})
	}
	output.Success("%s saved to %s (%s)", spec.Label, path, output.Bytes(int64(len(data))))
	return nil
}

func WriteOutputFile(ctx context.Context, name string, data []byte, keepExisting bool) (string, error) {
	path, err := filepath.Abs(name)
	if err != nil {
		return "", fmt.Errorf("failed to write %s: %w", name, err)
	}
	writeErr := acfs.Host{}.Write(ctx, path, data, acfs.WriteOptions{Mode: 0o600, Exclusive: keepExisting})
	if errors.Is(writeErr, acfs.ErrAlreadyExists) {
		return "", fmt.Errorf("%s already exists; name an output file to choose another place or to replace it", path)
	}
	if writeErr != nil {
		return "", fmt.Errorf("failed to write %s: %w", name, writeErr)
	}
	return path, nil
}
