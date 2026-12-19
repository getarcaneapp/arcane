package scim

import (
	"testing"

	"github.com/stretchr/testify/require"

	"getarcane.dev/types/v3"
)

func TestPathlessPatchPrefersExplicitDisplayName(t *testing.T) {
	res := types.ScimUser{Schemas: []string{types.ScimSchemaUser}, UserName: "alice", DisplayName: "Before"}
	require.NoError(t, applyPatch(&res, types.ScimPatchRequest{
		Schemas: []string{types.ScimSchemaPatchOp},
		Operations: []types.ScimPatchOperation{{
			Op:    "replace",
			Value: []byte(`{"displayName":"Ace","name":{"formatted":"Alice"}}`),
		}},
	}))
	user, err := fromResource(res)
	require.NoError(t, err)
	require.Equal(t, "Ace", *user.DisplayName)
}
