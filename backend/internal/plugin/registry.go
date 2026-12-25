package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"
	"golang.org/x/sync/errgroup"

	"kit.getarcane.app/semver"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
	"getarcane.dev/types/v3/plugin"
)

type (
	registryChange struct {
		URL     string `json:"url" minLength:"1"`
		Action  string `json:"action" enum:"add,enable,disable,remove"`
		Enabled bool   `json:"enabled,omitempty"`
	}
	registryEntry struct {
		PackageURL string `json:"packageUrl"`
		SHA256     string `json:"sha256"`
		manifest
	}
	registry struct {
		Name        string          `json:"name"`
		Description string          `json:"description,omitzero"`
		Version     string          `json:"version"`
		Plugins     []registryEntry `json:"plugins"`
	}
)

const maxRegistry = 2 << 20

func (s *Service) fetch(ctx context.Context, rawURL string, limit int64, timeout time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	target, err := httpx.ValidateSafeRemoteURL(ctx, rawURL, nil)
	if err != nil {
		return nil, err
	}
	if target.Scheme != "https" {
		return nil, errors.New("plugin registries and packages require HTTPS")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.Request.URL.Scheme != "https" || resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("expected an HTTPS response, got %s over %s", resp.Status, resp.Request.URL.Scheme)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("download exceeds %d MiB", limit>>20)
	}
	return data, nil
}

// indexURL points a GitHub repository at the index attached to its latest release.
func indexURL(location string) string {
	target, err := url.Parse(location)
	if err != nil || !slices.Contains([]string{"github.com", "www.github.com"}, strings.ToLower(target.Host)) {
		return location
	}
	owner, name, _ := strings.Cut(strings.Trim(target.Path, "/"), "/")
	name = strings.TrimSuffix(name, ".git")
	if owner == "" || name == "" || strings.Contains(name, "/") {
		return location
	}
	return "https://github.com/" + url.PathEscape(owner) + "/" + url.PathEscape(name) + "/releases/latest/download/index.json"
}

func (s *Service) readRegistry(ctx context.Context, location string) (registry, error) {
	index := indexURL(location)
	data, err := s.fetch(ctx, index, maxRegistry, 15*time.Second)
	if err != nil && index != location {
		return registry{}, fmt.Errorf("cannot read index.json from the latest GitHub release: %w", err)
	}
	if err != nil {
		return registry{}, err
	}
	var parsed registry
	if parseErr := json.Unmarshal(data, &parsed, json.RejectUnknownMembers(true)); parseErr != nil {
		return registry{}, fmt.Errorf("read plugin registry: %w", parseErr)
	}
	if strings.TrimSpace(parsed.Name) == "" || parsed.Plugins == nil {
		return registry{}, errors.New("registry requires a name and a plugins list")
	}
	seen := make(map[string]bool, len(parsed.Plugins))
	for _, entry := range parsed.Plugins {
		if validationErr := entry.validate(); validationErr != nil {
			return registry{}, fmt.Errorf("invalid registry plugin %s: %w", entry.ID, validationErr)
		}
		checksum, decodeErr := hex.DecodeString(entry.SHA256)
		if seen[entry.ID] || entry.PackageURL == "" || decodeErr != nil || len(checksum) != sha256.Size {
			return registry{}, fmt.Errorf("duplicate or invalid registry entry %q", entry.ID)
		}
		seen[entry.ID] = true
	}
	return parsed, nil
}

func (s *Service) changeRegistry(ctx context.Context, change registryChange) error {
	s.installMu.Lock()
	defer s.installMu.Unlock()
	_, doc, configErr := readConfig[yaml.Node]()
	if configErr != nil {
		return configErr
	}
	sources := doc.registries()
	location := strings.TrimSpace(change.URL)
	idx := slices.IndexFunc(sources, func(r types.PluginRegistry) bool { return r.URL == location })
	if change.Action == "add" {
		if idx >= 0 {
			return common.Classify(common.ErrConflict, errors.New("registry already exists"))
		}
		data, err := s.readRegistry(ctx, location)
		if err != nil {
			return common.Classify(common.ErrValidation, err)
		}
		//exhaustruct:enforce
		sources = append(sources, types.PluginRegistry{
			Name:           data.Name,
			URL:            location,
			Description:    data.Description,
			Enabled:        change.Enabled,
			LastFetchError: "",
		})
	} else {
		if idx < 0 {
			return common.Classify(common.ErrNotFound, errors.New("registry not found"))
		}
		switch change.Action {
		case "remove":
			sources = slices.Delete(sources, idx, idx+1)
		case "enable", "disable":
			//exhaustruct:enforce
			sources[idx] = types.PluginRegistry{
				Name:           sources[idx].Name,
				URL:            sources[idx].URL,
				Description:    sources[idx].Description,
				Enabled:        change.Action == "enable",
				LastFetchError: sources[idx].LastFetchError,
			}
		default:
			return common.Classify(common.ErrValidation, errors.New("invalid registry action"))
		}
	}
	if err := updateConfig(func(doc *document[yaml.Node]) {
		doc.Registries = sources
	}); err != nil {
		return fmt.Errorf("save registries: %w", err)
	}
	s.mu.Lock()
	s.registries = sources
	s.mu.Unlock()
	return nil
}

func (s *Service) Store(ctx context.Context) types.PluginStore {
	s.mu.RLock()
	sources := slices.Clone(s.registries)
	s.mu.RUnlock()
	// Only missing or invalid packages lack a version. A stopped worker can be retried.
	plugins := slices.DeleteFunc(s.List(), func(item types.PluginInfo) bool { return item.Version == "" })
	listings := make([][]registryEntry, len(sources))
	var group errgroup.Group
	group.SetLimit(4)
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	for i, source := range sources {
		if !source.Enabled {
			continue
		}
		group.Go(func() error {
			data, err := s.readRegistry(ctx, source.URL)
			if err != nil {
				sources[i].LastFetchError = err.Error()
				return nil
			}
			//exhaustruct:enforce
			sources[i] = types.PluginRegistry{
				Name:           data.Name,
				URL:            source.URL,
				Description:    data.Description,
				Enabled:        source.Enabled,
				LastFetchError: "",
			}
			listings[i] = data.Plugins
			return nil
		})
	}
	_ = group.Wait()
	// Local packages and earlier registries take precedence.
	seen := map[string]bool{}
	for i, entries := range listings {
		for _, entry := range entries {
			current := s.lookup(entry.ID).info
			update := semver.Compare(entry.Version, current.Version) > 0 && slices.Contains(entry.Targets, currentPlatform)
			if seen[entry.ID] || (current.ID != "" && (current.Version == "" || !update)) {
				continue
			}
			seen[entry.ID] = true
			listing := entry.info(pluginSettings{
				BackgroundPermissions: current.BackgroundPermissions,
				PublicRoutes:          current.ApprovedRoutes,
				Distribute:            current.Distributed,
				Enabled:               current.Enabled,
			}, entry.SHA256, sources[i].URL)
			index := slices.IndexFunc(plugins, func(item types.PluginInfo) bool { return item.ID == entry.ID })
			if index < 0 {
				plugins = append(plugins, listing)
			} else {
				plugins[index] = listing
			}
		}
	}
	//exhaustruct:enforce
	return types.PluginStore{Plugins: plugins, Registries: sources}
}

// Resolve the reviewed release again using only an enabled source.
func (s *Service) download(ctx context.Context, id string, opts installOptions) (bundle, error) {
	source := slices.IndexFunc(s.registries, func(r types.PluginRegistry) bool { return r.Enabled && r.URL == opts.RegistryURL })
	if source < 0 {
		return bundle{}, common.Classify(common.ErrConflict, errors.New("registry changed, refresh the store"))
	}
	location := s.registries[source].URL
	dataIndex, err := s.readRegistry(ctx, location)
	if err != nil {
		return bundle{}, common.Classify(common.ErrUnavailable, err)
	}
	entries := dataIndex.Plugins
	index := slices.IndexFunc(entries, func(entry registryEntry) bool {
		return entry.ID == id && entry.Version == opts.Version && entry.SHA256 == opts.SHA256 && slices.Equal(entry.Permissions, opts.Permissions)
	})
	if index < 0 {
		return bundle{}, common.Classify(common.ErrConflict, errors.New("registry release changed, refresh the store and review it again"))
	}
	entry := entries[index]
	base, err := url.Parse(indexURL(location))
	if err != nil {
		return bundle{}, err
	}
	target, err := base.Parse(entry.PackageURL)
	if err != nil {
		return bundle{}, common.Classify(common.ErrValidation, err)
	}
	data, err := s.fetch(ctx, target.String(), plugin.MaxArchive, 5*time.Minute)
	if err != nil {
		return bundle{}, common.Classify(common.ErrUnavailable, err)
	}
	sum := sha256.Sum256(data)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), entry.SHA256) {
		return bundle{}, common.Classify(common.ErrValidation, errors.New("plugin download failed SHA-256 verification"))
	}
	return s.stage(data, id, &entry.manifest)
}
