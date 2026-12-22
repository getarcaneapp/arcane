package types

import (
	"encoding/json/jsontext"
	"time"
)

type (
	ScimConfig struct {
		Token   *ApiKey `json:"token,omitempty" doc:"Current SCIM bearer token metadata; absent when no token exists"`
		BaseURL string  `json:"baseUrl" doc:"SCIM 2.0 base URL for the identity provider"`
	}

	ScimName struct {
		Formatted  string `json:"formatted,omitempty"`
		GivenName  string `json:"givenName,omitempty"`
		FamilyName string `json:"familyName,omitempty"`
	}

	ScimEmail struct {
		Value   string `json:"value"`
		Type    string `json:"type,omitempty"`
		Primary bool   `json:"primary,omitzero"`
	}

	ScimMeta struct {
		Created      time.Time `json:"created"`
		LastModified time.Time `json:"lastModified"`
		ResourceType string    `json:"resourceType"`
		Location     string    `json:"location"`
	}

	ScimUser struct {
		Name        *ScimName   `json:"name,omitempty"`
		Active      *bool       `json:"active,omitempty"`
		Meta        *ScimMeta   `json:"meta,omitempty"`
		ID          string      `json:"id,omitempty"`
		ExternalID  string      `json:"externalId,omitempty"`
		UserName    string      `json:"userName"`
		DisplayName string      `json:"displayName,omitempty"`
		Schemas     []string    `json:"schemas"`
		Emails      []ScimEmail `json:"emails,omitempty"`
	}

	ScimGroupMember struct {
		Value string `json:"value"`
	}

	ScimGroup struct {
		Meta        *ScimMeta         `json:"meta,omitempty"`
		ID          string            `json:"id,omitempty"`
		ExternalID  string            `json:"externalId,omitempty"`
		DisplayName string            `json:"displayName"`
		Schemas     []string          `json:"schemas"`
		Members     []ScimGroupMember `json:"members"`
	}

	ScimListResponse[T any] struct {
		Schemas      []string `json:"schemas"`
		Resources    []T      `json:"Resources"`
		TotalResults int      `json:"totalResults"`
		StartIndex   int      `json:"startIndex"`
		ItemsPerPage int      `json:"itemsPerPage"`
	}

	ScimPatchOperation struct {
		Op    string         `json:"op"`
		Path  string         `json:"path,omitempty"`
		Value jsontext.Value `json:"value,omitempty"`
	}

	ScimPatchRequest struct {
		Schemas    []string             `json:"schemas"`
		Operations []ScimPatchOperation `json:"Operations"`
	}

	ScimSearchRequest struct {
		StartIndex         *int     `json:"startIndex,omitempty"`
		Count              *int     `json:"count,omitempty"`
		Filter             string   `json:"filter,omitempty"`
		SortBy             string   `json:"sortBy,omitempty"`
		Schemas            []string `json:"schemas"`
		Attributes         []string `json:"attributes,omitempty"`
		ExcludedAttributes []string `json:"excludedAttributes,omitempty"`
	}
)

const (
	ScimSchemaUser                  = "urn:ietf:params:scim:schemas:core:2.0:User"
	ScimSchemaGroup                 = "urn:ietf:params:scim:schemas:core:2.0:Group"
	ScimSchemaListResponse          = "urn:ietf:params:scim:api:messages:2.0:ListResponse"
	ScimSchemaPatchOp               = "urn:ietf:params:scim:api:messages:2.0:PatchOp"
	ScimSchemaSearchRequest         = "urn:ietf:params:scim:api:messages:2.0:SearchRequest"
	ScimSchemaError                 = "urn:ietf:params:scim:api:messages:2.0:Error"
	ScimSchemaServiceProviderConfig = "urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig"
	ScimSchemaResourceType          = "urn:ietf:params:scim:schemas:core:2.0:ResourceType"
	ScimSchemaSchema                = "urn:ietf:params:scim:schemas:core:2.0:Schema"
)
