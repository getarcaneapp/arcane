package plugin

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"kit.getarcane.app/fs/atomic"

	"getarcane.dev/types/v3"
)

type (
	document[T any] struct {
		PendingRemovals map[string]pendingRemoval `yaml:"pendingRemovals,omitempty"`
		SignInProvider  string                    `yaml:"signInProvider,omitempty"`
		Plugins         map[string]T              `yaml:"plugins"`
		Registry        string                    `yaml:"registry,omitempty"`
		Registries      []types.PluginRegistry    `yaml:"registries,omitempty"`
	}

	pendingRemoval struct {
		Previous map[string]string `yaml:"previous,omitempty"`
		Digest   string            `yaml:"digest"`
		Agents   []string          `yaml:"agents"`
	}

	pluginSettings struct {
		BackgroundPermissions *[]string      `yaml:"backgroundPermissions,omitempty"`
		Config                map[string]any `yaml:"config,omitempty"`
		Permissions           []string       `yaml:"permissions,omitempty"`
		Distribute            bool           `yaml:"distribute,omitempty"`
		AllowRoles            bool           `yaml:"allowRoles,omitempty"`
		Enabled               bool           `yaml:"enabled"`
	}
)

func (p pendingRemoval) digestFor(agent string) string {
	if !slices.Contains(p.Agents, agent) {
		return ""
	}
	return cmp.Or(p.Previous[agent], p.Digest)
}

func readConfig[T any]() (string, document[T], error) {
	doc := document[T]{Plugins: make(map[string]T)}
	var name string
	for _, path := range []string{"data/plugins.yaml", "data/plugins.yml"} {
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", document[T]{}, fmt.Errorf("read plugin settings: %w", err)
		}
		if name != "" {
			return "", document[T]{}, errors.New("use only one of plugins.yaml and plugins.yml")
		}
		name = path
		var root yaml.Node
		if yaml.Unmarshal(data, &root) == nil && root.IsZero() {
			continue
		}
		if parseErr := yaml.Load(data, &doc, yaml.WithKnownFields()); parseErr != nil {
			return "", document[T]{}, fmt.Errorf("parse plugin settings: %w", parseErr)
		}
	}
	return cmp.Or(name, "data/plugins.yaml"), doc, nil
}

func (doc document[T]) registries() []types.PluginRegistry {
	sources := doc.Registries
	if doc.Registry != "" {
		sources = append([]types.PluginRegistry{{URL: doc.Registry, Enabled: true}}, sources...)
	}
	seen := make(map[string]bool, len(sources))
	registries := make([]types.PluginRegistry, 0, len(sources))
	for _, source := range sources {
		location := strings.TrimSpace(source.URL)
		if location == "" || seen[location] {
			continue
		}
		seen[location] = true
		//exhaustruct:enforce
		registries = append(registries, types.PluginRegistry{
			Name:           source.Name,
			URL:            location,
			Description:    source.Description,
			Enabled:        source.Enabled,
			LastFetchError: "",
		})
	}
	return registries
}

// Keep comments and custom configuration on unchanged plugin entries.
func updateConfig(change func(*document[yaml.Node])) error {
	path, doc, err := readConfig[yaml.Node]()
	if err != nil {
		return err
	}
	if doc.Plugins == nil {
		return errors.New("expected a plugin settings map")
	}
	change(&doc)
	data, err := yaml.Dump(doc)
	if err != nil {
		return err
	}
	return atomic.WriteFile(path, data, 0o600)
}
