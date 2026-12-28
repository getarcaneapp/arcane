package types

import (
	"time"
)

type (
	ProviderFieldOption struct {
		Value string `json:"value" yaml:"value" doc:"Option value"`
		Label string `json:"label" yaml:"label" doc:"Form label"`
	}

	ProviderField struct {
		When        map[string]string     `json:"when,omitempty" yaml:"when" doc:"Only show and require this field when these inputs match"`
		Key         string                `json:"key" yaml:"key" doc:"Template key for the field"`
		Label       string                `json:"label" yaml:"label" doc:"Form label"`
		Description string                `json:"description,omitempty" yaml:"description" doc:"Help text shown under the field"`
		Placeholder string                `json:"placeholder,omitempty" yaml:"placeholder" doc:"Input placeholder"`
		Default     string                `json:"default,omitempty" yaml:"default" doc:"Value used when the field is left empty"`
		Options     []ProviderFieldOption `json:"options,omitempty" yaml:"options" doc:"Allowed option values for a select input"`
		Required    bool                  `json:"required,omitempty" yaml:"required" doc:"Whether the field must have a value"`
		Multiline   bool                  `json:"multiline,omitempty" yaml:"multiline" doc:"Render the field as a textarea"`
	}

	ProviderHTTPStep struct {
		Query   map[string]string `json:"query,omitempty" yaml:"query" doc:"Templated query parameters; empty values are omitted"`
		Headers map[string]string `json:"headers,omitempty" yaml:"headers" doc:"Templated request headers"`
		JSON    map[string]any    `json:"json,omitempty" yaml:"json" doc:"Templated JSON body"`
		Form    map[string]string `json:"form,omitempty" yaml:"form" doc:"Templated form-encoded body"`
		Capture map[string]string `json:"capture,omitempty" yaml:"capture" doc:"Login only: dotted response paths captured into .login; expiresIn is the token lifetime in seconds"`
		When    map[string]string `json:"when,omitempty" yaml:"when" doc:"Login only: run the step when these inputs match"`
		Method  string            `json:"method" yaml:"method" doc:"HTTP method"`
		Path    string            `json:"path" yaml:"path" doc:"Templated path appended to inputs.baseUrl"`
	}

	ProviderListMapping struct {
		Key   string `json:"key" yaml:"key" doc:"Dotted path of the key inside each list item"`
		Value string `json:"value" yaml:"value" doc:"Dotted path of the value inside each list item"`
	}

	ProviderExtract struct {
		List   *ProviderListMapping `json:"list,omitempty" yaml:"list" doc:"Map an array of objects to key/value pairs"`
		From   string               `json:"from" yaml:"from" doc:"Dotted path with * wildcards; . is the document root"`
		Object bool                 `json:"object,omitempty" yaml:"object" doc:"Take the scalar members of an object as key/value pairs"`
	}

	ProviderDefinition struct {
		ID           string            `json:"id" yaml:"id" doc:"Definition identifier"`
		Name         string            `json:"name" yaml:"name" doc:"Display name"`
		Description  string            `json:"description,omitempty" yaml:"description" doc:"Short description"`
		Icon         string            `json:"icon,omitempty" yaml:"icon" doc:"Icon URL or catalog slug, used when iconLight and iconDark are not set"`
		IconLight    string            `json:"iconLight,omitempty" yaml:"iconLight" doc:"Light icon URL or catalog slug, used in dark theme"`
		IconDark     string            `json:"iconDark,omitempty" yaml:"iconDark" doc:"Dark icon URL or catalog slug, used in light theme"`
		Kind         string            `json:"kind" yaml:"kind" enum:"http,container" doc:"Engine that runs the definition"`
		Inputs       []ProviderField   `json:"inputs" yaml:"inputs" doc:"Non-secret fields, in form order"`
		Credentials  []ProviderField   `json:"credentials" yaml:"credentials" doc:"Secret fields, in form order"`
		Login        *ProviderHTTPStep `json:"login,omitempty" yaml:"login" doc:"Optional login request (http kind)"`
		Fetch        *ProviderHTTPStep `json:"fetch,omitempty" yaml:"fetch" doc:"Fetch request (http kind)"`
		Image        string            `json:"image,omitempty" yaml:"image" doc:"Templated image reference (container kind)"`
		Env          map[string]string `json:"env,omitempty" yaml:"env" doc:"Templated container environment (container kind)"`
		Args         []string          `json:"args,omitempty" yaml:"args" doc:"Templated container command (container kind)"`
		Format       string            `json:"format,omitempty" yaml:"format" doc:"Templated stdout format: json (default) or dotenv (container kind)"`
		Extract      []ProviderExtract `json:"extract,omitempty" yaml:"extract" doc:"Extraction rules applied in order; later rules override earlier keys"`
		Version      int               `json:"version" yaml:"version" doc:"Definition schema version"`
		PathRequired bool              `json:"pathRequired,omitempty" yaml:"pathRequired" doc:"Whether the provider path must be set"`
	}

	ProviderPreset struct {
		Source     string             `json:"source" doc:"Preset YAML, usable as a starting point for a custom definition"`
		Definition ProviderDefinition `json:"definition" doc:"Parsed preset definition"`
	}

	Provider struct {
		CreatedAt            time.Time          `json:"createdAt" readOnly:"true"`
		UpdatedAt            *time.Time         `json:"updatedAt,omitempty" readOnly:"true"`
		LastFetchedAt        *time.Time         `json:"lastFetchedAt,omitempty" readOnly:"true" doc:"Last successful fetch"`
		ID                   string             `json:"id" readOnly:"true"`
		Name                 string             `json:"name"`
		Kind                 string             `json:"kind" enum:"http,container" readOnly:"true"`
		PresetID             string             `json:"presetId,omitempty"`
		Inputs               map[string]string  `json:"inputs"`
		CredentialKeys       []string           `json:"credentialKeys" readOnly:"true" doc:"Credential keys that have a stored value"`
		Path                 string             `json:"path,omitempty"`
		KeyPrefix            string             `json:"keyPrefix,omitempty"`
		RefreshInterval      string             `json:"refreshInterval,omitempty" doc:"Cron schedule of this provider; empty uses the default schedule"`
		LastError            string             `json:"lastError,omitempty" readOnly:"true"`
		EnvironmentIDs       []string           `json:"environmentIds"`
		LastKeys             []string           `json:"lastKeys" readOnly:"true" doc:"Key names yielded by the last successful fetch"`
		Definition           ProviderDefinition `json:"definition" readOnly:"true"`
		LastKeyCount         int                `json:"lastKeyCount" readOnly:"true"`
		LastSkippedKeyCount  int                `json:"lastSkippedKeyCount" readOnly:"true" doc:"Keys skipped by the last fetch because they are not valid variable names"`
		AllEnvironments      bool               `json:"allEnvironments"`
		InjectIntoContainers bool               `json:"injectIntoContainers"`
		Enabled              bool               `json:"enabled"`
	}

	ProviderInput struct {
		Name                 string            `json:"name" required:"false" maxLength:"255" doc:"Unique provider name"`
		PresetID             string            `json:"presetId" required:"false" doc:"Preset to use when definition is empty"`
		Definition           string            `json:"definition" required:"false" doc:"Custom definition YAML; overrides presetId"`
		Inputs               map[string]string `json:"inputs" required:"false" doc:"Values for the definition's inputs"`
		Credentials          map[string]string `json:"credentials" required:"false" doc:"Values for the definition's credentials; on update, omitted keys are kept and an empty value clears the key"`
		Path                 string            `json:"path" required:"false" doc:"Optional path passed to the definition as .path"`
		KeyPrefix            string            `json:"keyPrefix" required:"false" doc:"Prefix prepended to every yielded key"`
		RefreshInterval      string            `json:"refreshInterval" required:"false" doc:"Cron schedule of this provider; empty uses the default schedule"`
		EnvironmentIDs       []string          `json:"environmentIds" required:"false"`
		AllEnvironments      bool              `json:"allEnvironments" required:"false"`
		InjectIntoContainers bool              `json:"injectIntoContainers" required:"false"`
		Enabled              bool              `json:"enabled" required:"false" doc:"Defaults to true on create"`
	}

	ProviderTestInput struct {
		ID string `json:"id" required:"false" doc:"Saved provider to test; submitted fields override its stored values"`
		ProviderInput
	}

	ProviderTestResult struct {
		Error           string   `json:"error,omitempty"`
		Keys            []string `json:"keys" doc:"Key names the provider yields, after the key prefix"`
		KeyCount        int      `json:"keyCount"`
		SkippedKeyCount int      `json:"skippedKeyCount"`
		Success         bool     `json:"success"`
	}

	ProviderValidateInput struct {
		Definition string `json:"definition" minLength:"1" doc:"Definition YAML"`
	}

	ProviderMutationResponse struct {
		Provider    *Provider               `json:"provider,omitempty"`
		SyncResults []EnvironmentSyncStatus `json:"syncResults,omitempty"`
	}
)
