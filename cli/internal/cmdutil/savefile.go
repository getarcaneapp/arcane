package cmdutil

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"uuid"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	SaveSpec struct {
		Path           string
		OutputFile     string
		DefaultName    string
		FailureMessage string
		Label          string
		Timeout        time.Duration
		Mode           os.FileMode
		AbsolutePath   bool
		ServerName     bool
	}

	SavedFile struct {
		Path  string `json:"path"`
		Bytes int64  `json:"bytes"`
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

func CheckOutputFile(cmd *cobra.Command, outputFile, defaultName string) error {
	if outputFile == "-" {
		if JSONOutputEnabled(cmd) {
			return errors.New("- writes the file itself to stdout; pass a file name with --json, or drop --json")
		}
		if output.IsTerminal(output.Stdout()) {
			return errors.New("the file would be printed to the terminal; redirect the output or pass a file name")
		}
		return nil
	}
	name := cmp.Or(outputFile, defaultName)
	info, err := os.Lstat(name)
	if err == nil && outputFile == "" {
		return existingFileError(name)
	}
	if err == nil && info.Mode()&fs.ModeSymlink != 0 {
		info, err = os.Stat(name)
	}
	if err == nil && info.IsDir() {
		return fmt.Errorf("output path %s is a directory", name)
	}
	if _, folderErr := os.Stat(filepath.Dir(name)); errors.Is(folderErr, fs.ErrNotExist) {
		return fmt.Errorf("the folder %s does not exist", filepath.Dir(name))
	}
	return nil
}

func existingFileError(name string) error {
	return fmt.Errorf("%s already exists; name an output file to choose another place or to replace it", name)
}

func SaveDownload(cmd *cobra.Command, c *client.Client, spec SaveSpec) error {
	spec.DefaultName = filepath.Base(spec.DefaultName)
	if spec.OutputFile != "-" {
		if err := CheckOutputFile(cmd, spec.OutputFile, spec.DefaultName); err != nil {
			return err
		}
	}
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
	if _, params, parseErr := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); spec.ServerName && parseErr == nil && params["filename"] != "" {
		spec.DefaultName = filepath.Base(params["filename"])
	}
	if contentType, _, typeErr := mime.ParseMediaType(resp.Header.Get("Content-Type")); typeErr == nil && filepath.Ext(spec.DefaultName) == "" {
		spec.DefaultName += imageExtensions[contentType]
	}
	saved, err := SaveBody(cmd, spec, resp.Body, resp.ContentLength)
	if err != nil {
		return fmt.Errorf("%s: %w", spec.FailureMessage, err)
	}
	return PrintSaved(cmd, saved)
}

func SaveUploadSession(cmd *cobra.Command, c *client.Client, session types.UploadSession, spec SaveSpec) (saved SavedFile, err error) {
	defer func() {
		if err != nil {
			AbortUploadSession(cmd.Context(), c, session.Kind, session.ID)
		}
	}()
	resp, err := c.Request(cmd.Context(), http.MethodGet, clitypes.UploadSessionDownload(c.EnvID(), session.Kind, session.ID), nil)
	if err != nil {
		return SavedFile{}, fmt.Errorf("%s: %w", spec.FailureMessage, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if statusErr := EnsureSuccessStatus(resp); statusErr != nil {
		return SavedFile{}, fmt.Errorf("%s: %w", spec.FailureMessage, statusErr)
	}
	saved, err = SaveBody(cmd, spec, resp.Body, session.Size)
	if err != nil {
		return SavedFile{}, fmt.Errorf("%s: %w", spec.FailureMessage, err)
	}
	return saved, nil
}

func SaveBody(cmd *cobra.Command, spec SaveSpec, body io.Reader, size int64) (SavedFile, error) {
	if spec.OutputFile == "-" && output.IsTerminal(output.Stdout()) {
		data, err := io.ReadAll(body)
		if err != nil {
			return SavedFile{}, err
		}
		if !strings.HasPrefix(http.DetectContentType(data), "text/") {
			return SavedFile{}, errors.New("the file would be printed to the terminal; redirect the output or pass a file name")
		}
		return SavedFile{}, output.PrintText(string(data))
	}
	if spec.OutputFile == "-" {
		_, err := copyBody(cmd.Context(), output.Stdout(), body, output.TransferOptions{Total: size})
		return SavedFile{}, err
	}

	name := cmp.Or(spec.OutputFile, filepath.Base(spec.DefaultName))
	absolute, err := filepath.Abs(name)
	if err != nil {
		return SavedFile{}, err
	}
	target := absolute
	options := acfs.OpenOptions{
		Mode:      cmp.Or(spec.Mode, 0o600),
		Write:     true,
		Create:    true,
		Exclusive: true,
	}
	partial := target
	var existing os.FileInfo
	if spec.OutputFile != "" {
		if resolved, resolveErr := filepath.EvalSymlinks(target); resolveErr == nil {
			target = resolved
		}
		existing, _ = os.Stat(name)
		partial = filepath.Join(filepath.Dir(target), "."+filepath.Base(target)+"."+uuid.New().String()+".part")
	}
	special := existing != nil && !existing.Mode().IsRegular()
	switch {
	case special:
		partial, options = target, acfs.OpenOptions{Write: true}
	case existing != nil:
		options.Mode = 0o600
	}
	file, err := acfs.Host{Special: special}.OpenFile(cmd.Context(), partial, options)
	if errors.Is(err, acfs.ErrAlreadyExists) {
		return SavedFile{}, existingFileError(name)
	}
	if err != nil {
		return SavedFile{}, fmt.Errorf("failed to create %s: %w", name, err)
	}
	written, err := copyBody(cmd.Context(), file, body, output.TransferOptions{
		Total:        size,
		Label:        cmp.Or(spec.Label, "Downloading "+filepath.Base(name)),
		ShowProgress: !JSONOutputEnabled(cmd),
	})
	if err == nil && existing != nil && !special {
		err = file.Chmod(existing.Mode().Perm())
	}
	err = errors.Join(err, file.Close())
	if err == nil && partial != target {
		err = acfs.Host{}.Rename(cmd.Context(), partial, target)
	}
	if err != nil && !special {
		err = errors.Join(err, acfs.Host{}.Remove(context.WithoutCancel(cmd.Context()), partial))
	}
	if err != nil || special {
		return SavedFile{}, err
	}
	return SavedFile{Path: kit.Ternary(spec.AbsolutePath, absolute, name), Bytes: written}, nil
}

func copyBody(ctx context.Context, dst io.Writer, body io.Reader, opts output.TransferOptions) (int64, error) {
	written, err := output.Copy(ctx, dst, body, opts)
	if err == nil && opts.Total >= 0 && written != opts.Total {
		err = fmt.Errorf("received %d of %d bytes", written, opts.Total)
	}
	return written, err
}

func PrintSaved(cmd *cobra.Command, saved SavedFile) error {
	if saved.Path == "" {
		return nil
	}
	if JSONOutputEnabled(cmd) {
		return PrintJSON(saved)
	}
	output.Success("Saved %s (%s)", saved.Path, output.Bytes(saved.Bytes))
	return nil
}
