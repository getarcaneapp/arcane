package template

import (
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/types/v3"
)

type (
	TemplateRegistry struct {
		database.BaseModel

		Name        string `json:"name" unorm:"nfc" trim:"true"`
		URL         string `json:"url"`
		Description string `json:"description" unorm:"nfc" trim:"true"`
		Enabled     bool   `json:"enabled"`
	}

	ComposeTemplate struct {
		database.BaseModel

		EnvContent *string                  `json:"envContent,omitempty" gorm:"type:text"`
		RegistryID *string                  `json:"registryId,omitempty"`
		Registry   *TemplateRegistry        `json:"registry,omitempty" gorm:"foreignKey:RegistryID;references:ID"`
		Metadata   *ComposeTemplateMetadata `json:"metadata,omitempty" gorm:"embedded;embeddedPrefix:meta_"`

		Name        string `json:"name" unorm:"nfc" trim:"true" minLength:"1"`
		Description string `json:"description" unorm:"nfc" trim:"true"`
		Content     string `json:"content" gorm:"type:text"`
		IsCustom    bool   `json:"isCustom"`
		IsRemote    bool   `json:"isRemote"`
	}

	ComposeTemplateMetadata struct {
		Version          *string  `json:"version,omitempty"`
		Author           *string  `json:"author,omitempty"`
		RemoteURL        *string  `json:"remoteUrl,omitempty"`
		EnvURL           *string  `json:"envUrl,omitempty"`
		DocumentationURL *string  `json:"documentationUrl,omitempty"`
		IconURL          *string  `json:"iconUrl,omitempty"`
		RegistryIconURL  *string  `json:"registryIconUrl,omitempty"`
		Tags             []string `json:"tags,omitempty" gorm:"serializer:json"`
	}
)

func (TemplateRegistry) TableName() string { return "template_registries" }

func (ComposeTemplate) TableName() string { return "compose_templates" }

func (t *ComposeTemplate) toDTO() types.Template {
	var registry *types.TemplateRegistry
	if t.Registry != nil {
		registry = &types.TemplateRegistry{ //exhaustruct:enforce
			LastFetchError: nil,
			Name:           t.Registry.Name,
			Description:    t.Registry.Description,
			URL:            t.Registry.URL,
			ID:             t.Registry.ID,
			Enabled:        t.Registry.Enabled,
		}
	}

	var metadata *types.TemplateMeta
	if t.Metadata != nil {
		metadata = &types.TemplateMeta{ //exhaustruct:enforce
			Version:          t.Metadata.Version,
			Author:           t.Metadata.Author,
			RemoteURL:        t.Metadata.RemoteURL,
			EnvURL:           t.Metadata.EnvURL,
			DocumentationURL: t.Metadata.DocumentationURL,
			IconURL:          t.Metadata.IconURL,
			UpdatedAt:        nil,
			Tags:             t.Metadata.Tags,
		}
	}

	return types.Template{ //exhaustruct:enforce
		EnvContent:  t.EnvContent,
		RegistryID:  t.RegistryID,
		Registry:    registry,
		Metadata:    metadata,
		ID:          t.ID,
		Name:        t.Name,
		Description: t.Description,
		Content:     t.Content,
		IsCustom:    t.IsCustom,
		IsRemote:    t.IsRemote,
	}
}
