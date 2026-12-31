package template

import (
	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/types/v3"
)

type ComposeTemplate struct {
	database.ComposeTemplate

	Registry *database.TemplateRegistry
}

func (t *ComposeTemplate) toDTO() types.Template {
	var registry *types.TemplateRegistry
	if t.Registry != nil {
		registry = &types.TemplateRegistry{ //exhaustruct:enforce
			LastFetchError: nil,
			Name:           t.Registry.Name,
			Description:    kit.FromPtr(t.Registry.Description),
			URL:            t.Registry.URL,
			ID:             t.Registry.ID,
			Enabled:        t.Registry.Enabled,
		}
	}

	return types.Template{ //exhaustruct:enforce
		EnvContent: t.EnvContent,
		RegistryID: t.RegistryID,
		Registry:   registry,
		Metadata: &types.TemplateMeta{ //exhaustruct:enforce
			Version:          t.MetaVersion,
			Author:           t.MetaAuthor,
			RemoteURL:        t.MetaRemoteURL,
			EnvURL:           t.MetaEnvURL,
			DocumentationURL: t.MetaDocumentationURL,
			IconURL:          t.MetaIconURL,
			UpdatedAt:        nil,
			Tags:             t.MetaTags,
		},
		ID:          t.ID,
		Name:        t.Name,
		Description: kit.FromPtr(t.Description),
		Content:     kit.FromPtr(t.Content),
		IsCustom:    t.IsCustom,
		IsRemote:    t.IsRemote,
	}
}
