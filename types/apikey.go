package types

import (
	"time"
)

type (
	ApiKeyPermissionGrant struct {
		EnvironmentID *string `json:"environmentId,omitempty" doc:"Environment ID to scope the grant to; omit for a global grant"`
		Permission    string  `json:"permission" minLength:"1" doc:"Permission string" example:"containers:list"`
	}

	ApiKey struct {
		CreatedAt   time.Time               `json:"createdAt" readOnly:"true" doc:"Creation timestamp"`
		Description *string                 `json:"description,omitempty" nullable:"true" maxLength:"1000" doc:"Description of the API key" unorm:"nfc" trim:"true"`
		UserID      *string                 `json:"userId,omitempty" readOnly:"true" doc:"ID of the user who owns the API key"`
		ExpiresAt   *time.Time              `json:"expiresAt,omitempty" nullable:"true" doc:"Expiration date of the API key"`
		LastUsedAt  *time.Time              `json:"lastUsedAt,omitempty" readOnly:"true" doc:"Last time the API key was used"`
		UpdatedAt   *time.Time              `json:"updatedAt,omitempty" readOnly:"true" doc:"Last update timestamp"`
		ID          string                  `json:"id" readOnly:"true" doc:"Unique identifier of the API key"`
		Name        string                  `json:"name" required:"false" minLength:"1" maxLength:"255" doc:"Name of the API key" example:"My API Key" unorm:"nfc" trim:"true"`
		KeyPrefix   string                  `json:"keyPrefix" readOnly:"true" doc:"Prefix of the API key for identification"`
		Kind        string                  `json:"kind" readOnly:"true" enum:",scoped,personal" doc:"Key kind: 'scoped' keys use their own grants, 'personal' keys inherit the owner's role permissions"`
		Permissions []ApiKeyPermissionGrant `json:"permissions" required:"false" doc:"Permission grants held by this key. Cannot exceed the caller's or owner's own permissions. Ignored for personal keys."`
		IsStatic    bool                    `json:"isStatic" readOnly:"true" doc:"Whether the API key is environment-managed and protected from deletion"`
		IsBootstrap bool                    `json:"isBootstrap" readOnly:"true" doc:"Whether the API key is currently referenced by an environment as its pairing key (locked from manual edit / delete)"`
	}

	ApiKeyCreatedDto struct {
		Key string `json:"key" readOnly:"true" doc:"The full API key secret (only shown once)"`
		ApiKey
	}
)
