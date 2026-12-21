package scim

import (
	"testing"

	"github.com/go-openapi/testify/v2/require"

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
	user, err := fromResource(res, userDefaults{})
	require.NoError(t, err)
	require.Equal(t, "new@example.com", *user.Email)
	require.False(t, res.Emails[0].Primary)

	require.NoError(t, applyPatch(&res, types.ScimPatchRequest{
		Schemas: []string{types.ScimSchemaPatchOp},
		Operations: []types.ScimPatchOperation{
			{Op: "add", Path: "emails", Value: []byte(`[{"value":"home@example.com","type":"home"}]`)},
			{Op: "replace", Path: `emails[type eq "home"].primary`, Value: []byte(`true`)},
		},
	}))
	user, err = fromResource(res, userDefaults{})
	require.NoError(t, err)
	require.Equal(t, "home@example.com", *user.Email)
	require.Equal(t, "home", user.ScimEmailType)
	require.False(t, res.Emails[1].Primary)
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
	user, err := fromResource(res, userDefaults{})
	require.NoError(t, err)
	require.Equal(t, "Ace", *user.DisplayName)
}

func TestGroupPatchMembers(t *testing.T) {
	res := types.ScimGroup{
		Schemas:     []string{types.ScimSchemaGroup},
		DisplayName: "admins",
		Members:     []types.ScimGroupMember{{Value: "u1"}, {Value: "u2"}},
	}
	require.NoError(t, applyGroupPatch(&res, types.ScimPatchRequest{
		Schemas: []string{types.ScimSchemaPatchOp},
		Operations: []types.ScimPatchOperation{
			{Op: "Add", Path: "members", Value: []byte(`[{"value":"u3"}]`)},
			{Op: "remove", Path: `members[value eq "u1"]`},
			{Op: "Remove", Path: "members", Value: []byte(`[{"value":"u2"}]`)},
			{Op: "replace", Value: []byte(`{"displayName":"owners"}`)},
		},
	}))
	require.Equal(t, "owners", res.DisplayName)
	require.Equal(t, []types.ScimGroupMember{{Value: "u3"}}, res.Members)
	require.Error(t, applyGroupPatch(&res, types.ScimPatchRequest{
		Schemas:    []string{types.ScimSchemaPatchOp},
		Operations: []types.ScimPatchOperation{{Op: "replace", Path: "members.display", Value: []byte(`"x"`)}},
	}))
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
	user, err := fromResource(res, userDefaults{})
	require.NoError(t, err)
	require.Nil(t, user.DisplayName)
}
