package types

import "getarcane.dev/types/v3/plugin"

type (
	PluginStore struct {
		Registries []PluginRegistry `json:"registries"`
		Plugins    []PluginInfo     `json:"plugins"`
	}

	PluginRegistry struct {
		Name           string `json:"name" yaml:"name,omitempty"`
		URL            string `json:"url" yaml:"url"`
		Description    string `json:"description" yaml:"description,omitempty"`
		LastFetchError string `json:"lastFetchError,omitempty" yaml:"-"`
		Enabled        bool   `json:"enabled" yaml:"enabled"`
	}

	PluginInfo struct {
		// Nil when the plugin has no background access.
		BackgroundPermissions *[]string                     `json:"backgroundPermissions,omitzero"`
		UnsupportedPlatform   string                        `json:"unsupportedPlatform,omitempty"`
		RegistryURL           string                        `json:"registryUrl,omitempty"`
		Activities            map[string]string             `json:"activities,omitempty"`
		Hooks                 map[string]string             `json:"hooks,omitempty"`
		HookOptions           map[string]plugin.HookOptions `json:"hookOptions,omitempty"`
		Form                  *plugin.Form                  `json:"form,omitempty"`
		SHA256                string                        `json:"sha256,omitempty"`
		RoleNames             []string                      `json:"roleNames"`
		PublicRoutes          []string                      `json:"publicRoutes"`
		ApprovedRoutes        []string                      `json:"approvedRoutes"`
		BackgroundChoices     []string                      `json:"backgroundChoices"`
		ID                    string                        `json:"id"`
		Name                  string                        `json:"name"`
		Version               string                        `json:"version,omitempty"`
		Description           string                        `json:"description,omitempty"`
		Author                string                        `json:"author,omitempty"`
		Title                 string                        `json:"title,omitempty"`
		Icon                  string                        `json:"icon,omitempty"`
		Permissions           []string                      `json:"permissions"`
		Enabled               bool                          `json:"enabled"`
		Available             bool                          `json:"available"`
		Worker                bool                          `json:"worker,omitempty"`
		HTTP                  bool                          `json:"http,omitzero"`
		Frontend              bool                          `json:"frontend"`
		Distributed           bool                          `json:"distributed"`
	}
)
