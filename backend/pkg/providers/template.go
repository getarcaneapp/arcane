package providers

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"text/template"

	"getarcane.dev/types/v3"
)

func render(name, text string, data map[string]any) (string, error) {
	tmpl, err := template.New(name).Option("missingkey=error").Parse(text)
	if err != nil {
		return "", fmt.Errorf("invalid %s template: %w", name, err)
	}
	var out strings.Builder
	if execErr := tmpl.Execute(&out, data); execErr != nil {
		return "", fmt.Errorf("failed to render %s: %w", name, execErr)
	}
	return out.String(), nil
}

func renderMap(name string, values map[string]string, data map[string]any) (map[string]string, error) {
	rendered := make(map[string]string, len(values))
	for key, text := range values {
		value, err := render(name+"."+key, text, data)
		if err != nil {
			return nil, err
		}
		rendered[key] = value
	}
	return rendered, nil
}

func renderValue(name string, value any, data map[string]any) (any, error) {
	switch typed := value.(type) {
	case string:
		return render(name, typed, data)
	case map[string]any:
		rendered := make(map[string]any, len(typed))
		for key, item := range typed {
			renderedItem, err := renderValue(name+"."+key, item, data)
			if err != nil {
				return nil, err
			}
			rendered[key] = renderedItem
		}
		return rendered, nil
	case []any:
		rendered := make([]any, 0, len(typed))
		for i, item := range typed {
			renderedItem, err := renderValue(fmt.Sprintf("%s[%d]", name, i), item, data)
			if err != nil {
				return nil, err
			}
			rendered = append(rendered, renderedItem)
		}
		return rendered, nil
	default:
		return value, nil
	}
}

func matchesWhen(when, inputs map[string]string) bool {
	for key, expected := range when {
		if inputs[key] != expected {
			return false
		}
	}
	return true
}

func resolveFields(section string, fields []types.ProviderField, values, conditions map[string]string) (map[string]string, error) {
	if conditions == nil {
		// Evaluate input conditions against all supplied values and defaults, regardless of order.
		conditions = make(map[string]string, len(fields))
		for _, field := range fields {
			conditions[field.Key] = cmp.Or(values[field.Key], field.Default)
		}
	}
	resolved := make(map[string]string, len(fields))
	for _, field := range fields {
		if !matchesWhen(field.When, conditions) {
			resolved[field.Key] = ""
			continue
		}
		value := cmp.Or(values[field.Key], field.Default)
		if field.Required && strings.TrimSpace(value) == "" {
			return nil, fmt.Errorf("%s %q is required", section, cmp.Or(field.Label, field.Key))
		}
		if len(field.Options) > 0 && value != "" && !slices.ContainsFunc(field.Options, func(opt types.ProviderFieldOption) bool {
			return opt.Value == value
		}) {
			return nil, fmt.Errorf("%s %q has invalid option %q", section, cmp.Or(field.Label, field.Key), value)
		}
		resolved[field.Key] = value
	}
	return resolved, nil
}

func templateData(inputs, credentials map[string]string, path string, login map[string]string) map[string]any {
	return map[string]any{
		"inputs":      inputs,
		"credentials": credentials,
		"path":        path,
		"login":       login,
	}
}

func ValidateValues(req Request) error {
	if req.Definition.PathRequired && strings.TrimSpace(req.Path) == "" {
		return &types.FieldError{Field: "path", Err: errors.New("path is required")}
	}
	inputs, err := resolveFields("input", req.Definition.Inputs, req.Inputs, nil)
	if err != nil {
		return err
	}
	credentials, err := resolveFields("credential", req.Definition.Credentials, req.Credentials, inputs)
	if err != nil {
		return err
	}
	for key := range req.Inputs {
		if _, known := inputs[key]; !known {
			return &types.FieldError{Field: "inputs", Err: fmt.Errorf("unknown input %q", key)}
		}
	}
	for key := range req.Credentials {
		if _, known := credentials[key]; !known {
			return &types.FieldError{Field: "credentials", Err: fmt.Errorf("unknown credential %q", key)}
		}
	}
	return nil
}
