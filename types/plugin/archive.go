package plugin

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"regexp"
	"slices"
	"strings"
)

type (
	Files   map[string][]byte
	Package struct {
		Targets  []string `yaml:"targets" json:"targets"`
		Manifest `yaml:",inline"`
	}
)

const MaxArchive = 32 << 20

var ValidID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func ReadAsset(root fs.FS, name string, limit int64) ([]byte, error) {
	if !fs.ValidPath(name) {
		return nil, errors.New("invalid plugin path")
	}
	stat, err := fs.Stat(root, name)
	if err != nil {
		return nil, err
	}
	if !stat.Mode().IsRegular() || stat.Size() > limit {
		return nil, fmt.Errorf("invalid or oversized plugin file %q", name)
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("plugin file %q exceeds limit", name)
	}
	return data, err
}

func (a Package) Read(source, binaries fs.FS, data []byte) (Files, error) {
	if len(data) > 64<<10 {
		return nil, errors.New("plugin manifest exceeds 64 KiB")
	}
	files := Files{"plugin.yaml": data}
	if a.Frontend.Entry != "" {
		if a.Frontend.Entry == "plugin.yaml" || strings.HasPrefix(a.Frontend.Entry, "bin/") {
			return nil, errors.New("invalid frontend entry")
		}
		html, err := ReadAsset(source, a.Frontend.Entry, 2<<20)
		if err != nil {
			return nil, err
		}
		if len(html) == 0 {
			return nil, errors.New("empty frontend entry")
		}
		files[a.Frontend.Entry] = html
	}
	if len(a.Targets) > 8 {
		return nil, errors.New("expected at most eight platform targets")
	}
	for _, target := range a.Targets {
		if !ValidID.MatchString(target) {
			return nil, errors.New("invalid platform target")
		}
		path := "bin/" + target
		code, err := ReadAsset(binaries, path, 32<<20)
		if err != nil {
			return nil, err
		}
		if len(code) == 0 {
			return nil, errors.New("empty plugin executable")
		}
		files[path] = code
	}
	return files, nil
}

func (files Files) Archive() ([]byte, error) {
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		entry, createErr := writer.Create(name)
		if createErr != nil {
			return nil, createErr
		}
		if _, writeErr := entry.Write(files[name]); writeErr != nil {
			return nil, writeErr
		}
	}
	if closeErr := writer.Close(); closeErr != nil {
		return nil, closeErr
	}
	if buf.Len() > MaxArchive {
		return nil, errors.New("compressed plugin exceeds 32 MiB")
	}
	return buf.Bytes(), nil
}
