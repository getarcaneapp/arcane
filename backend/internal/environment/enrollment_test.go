package environment

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	"getarcane.dev/types/v3"
)

func newEnrollmentTestService(t *testing.T) (*EnvironmentService, *database.DB) {
	t.Helper()
	db := setupEnvironmentServiceTestDB(t)
	return &EnvironmentService{
		db:           db,
		eventService: eventInternal.NewEventService(db, &config.Config{}, nil),
		config:       &config.Config{},
	}, db
}

func TestEnrollmentTokens_CreateListDelete(t *testing.T) {
	ctx := t.Context()
	svc, db := newEnrollmentTestService(t)

	created, err := svc.mintEnrollmentToken(ctx, mintEnrollmentTokenParams{Name: "  Lab hosts  ", MaxUses: new(5)})
	require.NoError(t, err)
	assert.Equal(t, "Lab hosts", created.Name)
	assert.Equal(t, 5, kit.FromPtr(created.MaxUses))
	assert.True(t, strings.HasPrefix(created.Token, types.EnrollmentTokenPrefix))
	assert.Len(t, created.Token, len(types.EnrollmentTokenPrefix)+2*enrollmentSecretLength)

	stored, err := db.GetEnrollmentToken(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, kit.SHA256Hex(created.Token), stored.TokenHash)
	assert.NotContains(t, stored.TokenEncrypted, created.Token, "the token is stored encrypted")

	revealed, err := svc.RevealEnrollmentToken(ctx, RevealEnrollmentTokenParams{ID: created.ID})
	require.NoError(t, err)
	assert.Equal(t, created.Token, revealed.Token)

	tokens, err := svc.ListEnrollmentTokens(ctx)
	require.NoError(t, err)
	require.Len(t, tokens, 1)
	assert.Equal(t, created.ID, tokens[0].ID)
	assert.Equal(t, "Lab hosts", tokens[0].Name)
	assert.Equal(t, 5, kit.FromPtr(tokens[0].MaxUses))
	assert.Zero(t, tokens[0].UseCount)
	assert.Nil(t, tokens[0].EnvironmentID)
	assert.Nil(t, tokens[0].LastUsedAt)

	require.NoError(t, svc.DeleteEnrollmentToken(ctx, created.ID, types.Actor{}))
	tokens, err = svc.ListEnrollmentTokens(ctx)
	require.NoError(t, err)
	assert.Empty(t, tokens)
	require.ErrorIs(t, svc.DeleteEnrollmentToken(ctx, created.ID, types.Actor{}), errEnrollmentTokenNotFound)
	_, err = svc.RevealEnrollmentToken(ctx, RevealEnrollmentTokenParams{ID: created.ID})
	require.ErrorIs(t, err, errEnrollmentTokenNotFound)
	_, err = svc.ResolveEnrollmentToken(ctx, created.Token)
	require.ErrorIs(t, err, common.ErrUnauthorized)
}

func TestEnrollmentTokens_MaxUsesEnforced(t *testing.T) {
	ctx := t.Context()
	svc, _ := newEnrollmentTestService(t)

	created, err := svc.mintEnrollmentToken(ctx, mintEnrollmentTokenParams{Name: "twice", MaxUses: new(2)})
	require.NoError(t, err)

	_, err = svc.ResolveEnrollmentToken(ctx, "arc_etkn_unknown")
	require.ErrorIs(t, err, common.ErrUnauthorized)

	for range 2 {
		token, resolveErr := svc.ResolveEnrollmentToken(ctx, created.Token)
		require.NoError(t, resolveErr)
		require.NoError(t, svc.ConsumeEnrollmentToken(ctx, token.ID))
	}
	require.ErrorIs(t, svc.ConsumeEnrollmentToken(ctx, created.ID), common.ErrUnauthorized)
	exhausted, err := svc.ResolveEnrollmentToken(ctx, created.Token)
	require.NoError(t, err, "an exhausted token still resolves so enrolled agents can restart")
	assert.Equal(t, 2, exhausted.UseCount)

	require.NoError(t, svc.RefundEnrollmentToken(ctx, created.ID))
	token, err := svc.ResolveEnrollmentToken(ctx, created.Token)
	require.NoError(t, err)
	assert.Equal(t, 1, token.UseCount, "a refund gives one use back")
	assert.NotNil(t, token.LastUsedAt)
}

func TestEnrollmentTokens_ConcurrentConsumeNeverExceedsMaxUses(t *testing.T) {
	ctx := t.Context()
	svc, _ := newEnrollmentTestService(t)

	created, err := svc.mintEnrollmentToken(ctx, mintEnrollmentTokenParams{Name: "limited", MaxUses: new(3)})
	require.NoError(t, err)

	var consumed atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if svc.ConsumeEnrollmentToken(ctx, created.ID) == nil {
				consumed.Add(1)
			}
		})
	}
	wg.Wait()

	assert.Equal(t, int32(3), consumed.Load())
	tokens, err := svc.ListEnrollmentTokens(ctx)
	require.NoError(t, err)
	assert.Equal(t, 3, tokens[0].UseCount)
}

func TestEnrollmentTokens_BoundTokenReplacesPreviousBoundTokens(t *testing.T) {
	ctx := t.Context()
	svc, db := newEnrollmentTestService(t)
	_, err := db.CreateEnvironment(ctx, database.CreateEnvironmentParams{ID: "env-1", Name: "Production"})
	require.NoError(t, err)

	unbound, err := svc.mintEnrollmentToken(ctx, mintEnrollmentTokenParams{Name: "fleet"})
	require.NoError(t, err)
	first, err := svc.mintEnrollmentToken(ctx, mintEnrollmentTokenParams{
		EnvironmentID: new("env-1"),
		MaxUses:       new(1),
		Name:          "Production",
	})
	require.NoError(t, err)
	second, err := svc.mintEnrollmentToken(ctx, mintEnrollmentTokenParams{
		EnvironmentID: new("env-1"),
		MaxUses:       new(1),
		Name:          "Production",
	})
	require.NoError(t, err)

	_, err = svc.ResolveEnrollmentToken(ctx, first.Token)
	require.ErrorIs(t, err, common.ErrUnauthorized, "minting a new bound token deletes the previous one")
	bound, err := svc.ResolveEnrollmentToken(ctx, second.Token)
	require.NoError(t, err)
	assert.Equal(t, "env-1", kit.FromPtr(bound.EnvironmentID))

	tokens, err := svc.ListEnrollmentTokens(ctx)
	require.NoError(t, err)
	require.Len(t, tokens, 2)
	byID := map[string]types.EnrollmentToken{
		tokens[0].ID: tokens[0],
		tokens[1].ID: tokens[1],
	}
	assert.Nil(t, byID[unbound.ID].EnvironmentName)
	assert.Equal(t, "Production", kit.FromPtr(byID[second.ID].EnvironmentName))
	assert.Equal(t, "env-1", kit.FromPtr(byID[second.ID].EnvironmentID))
}
