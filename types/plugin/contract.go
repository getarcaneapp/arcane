// Package plugin provides the Go SDK for Arcane plugins.
package plugin

type (
	Field struct {
		Min   *float64 `json:"min,omitempty" yaml:"min,omitempty"`
		Key   string   `json:"key" yaml:"key"`
		Label string   `json:"label" yaml:"label"`
		Type  string   `json:"type" enum:"number,text" yaml:"type"`
	}

	Form struct {
		Results map[string]string `json:"results,omitzero" yaml:"results,omitempty"`
		Method  string            `json:"method" yaml:"method"`
		Submit  string            `json:"submit" yaml:"submit"`
		Fields  []Field           `json:"fields,omitzero" yaml:"fields,omitempty"`
	}

	Navigation struct {
		Title string `yaml:"title,omitempty" json:"title,omitzero"`
		Icon  string `yaml:"icon,omitempty" json:"icon,omitzero"`
	}

	Frontend struct {
		Form       *Form      `yaml:"form,omitempty" json:"form,omitempty"`
		Entry      string     `yaml:"entry,omitempty" json:"entry,omitzero"`
		Navigation Navigation `yaml:"navigation,omitempty" json:"navigation,omitzero"`
	}

	Role struct {
		Name        string   `yaml:"name" json:"name,omitzero"`
		Permissions []string `yaml:"permissions,omitempty" json:"permissions,omitzero"`
	}

	RBAC struct {
		Permissions []string `yaml:"permissions,omitempty" json:"permissions,omitzero"`
		Roles       []Role   `yaml:"roles,omitempty" json:"roles,omitzero"`
	}

	Progress struct {
		Message string `json:"message"`
		Percent int    `json:"percent"`
	}
	Request struct {
		Progress  *Progress         `json:"progress,omitempty"`
		Path      map[string]string `json:"path"`
		Query     map[string]string `json:"query"`
		Body      any               `json:"body"`
		Operation string            `json:"operation"`
	}
)

// APISocket streams Arcane responses. It is relative to the directory a plugin starts in.
const APISocket = "api.sock"
