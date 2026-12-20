package scim

import (
	"testing"

	"github.com/stretchr/testify/require"

	"getarcane.dev/types/v3"
)

func TestPatchAddPrimaryEmail(t *testing.T) {
	res := types.ScimUser{
		Schemas:  []string{types.ScimSchemaUser},
		UserName: "alice",
		Emails:   []types.ScimEmail{{Value: "old@example.com", Primary: true}},
	}
	require.NoError(t, applyPatch(&res, types.ScimPatchRequest{
		Schemas: []string{types.ScimSchemaPatchOp},
		Operations: []types.ScimPatchOperation{{
			Op:    "add",
			Path:  "emails",
			Value: []byte(`[{"value":"new@example.com","primary":true}]`),
		}},
	}))
	user, err := fromResource(res, "")
	require.NoError(t, err)
	require.Equal(t, "new@example.com", *user.Email)
	require.False(t, res.Emails[0].Primary)
}

func TestPathlessPatchPrefersExplicitDisplayName(t *testing.T) {
	res := types.ScimUser{Schemas: []string{types.ScimSchemaUser}, UserName: "alice", DisplayName: "Before"}
	require.NoError(t, applyPatch(&res, types.ScimPatchRequest{
		Schemas: []string{types.ScimSchemaPatchOp},
		Operations: []types.ScimPatchOperation{{
			Op:    "replace",
			Value: []byte(`{"displayName":"Ace","name":{"formatted":"Alice"}}`),
		}},
	}))
	user, err := fromResource(res, "")
	require.NoError(t, err)
	require.Equal(t, "Ace", *user.DisplayName)
}

func TestPatchRemoveDisplayName(t *testing.T) {
	res := types.ScimUser{
		Schemas:     []string{types.ScimSchemaUser},
		UserName:    "alice",
		DisplayName: "Alice",
		Name:        &types.ScimName{Formatted: "Alice"},
	}
	require.NoError(t, applyPatch(&res, types.ScimPatchRequest{
		Schemas:    []string{types.ScimSchemaPatchOp},
		Operations: []types.ScimPatchOperation{{Op: "remove", Path: "displayName"}},
	}))
	user, err := fromResource(res, "")
	require.NoError(t, err)
	require.Nil(t, user.DisplayName)
}
