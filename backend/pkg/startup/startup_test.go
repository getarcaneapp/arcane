package startup

import (
	"context"
	"errors"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
)

type (
	mockSettingsPruner struct {
		pruneErr    error
		pruneCalled bool
	}
)

func (m *mockSettingsPruner) PruneUnknownSettings(ctx context.Context) error {
	m.pruneCalled = true
	return m.pruneErr
}

func TestCleanupUnknownSettings(t *testing.T) {
	ctx := t.Context()

	t.Run("calls prune method", func(t *testing.T) {
		pruner := &mockSettingsPruner{}

		CleanupUnknownSettings(ctx, pruner)

		assert.True(t, pruner.pruneCalled)
	})

	t.Run("handles error gracefully", func(t *testing.T) {
		pruner := &mockSettingsPruner{
			pruneErr: errors.New("prune failed"),
		}

		CleanupUnknownSettings(ctx, pruner)

		assert.True(t, pruner.pruneCalled)
	})
}

func TestInitializeNonAgentFeatures(t *testing.T) {
	ctx := t.Context()

	t.Run("skips in agent mode", func(t *testing.T) {
		createAdminCalled := false
		reconcileDefaultAdminAPIKeyCalled := false
		createAdminFunc := func(ctx context.Context) error {
			createAdminCalled = true
			return nil
		}
		reconcileDefaultAdminAPIKeyFunc := func(ctx context.Context) error {
			reconcileDefaultAdminAPIKeyCalled = true
			return nil
		}

		InitializeNonAgentFeatures(ctx, true, nil, createAdminFunc, reconcileDefaultAdminAPIKeyFunc, nil)

		assert.False(t, createAdminCalled)
		assert.False(t, reconcileDefaultAdminAPIKeyCalled)
	})

	t.Run("calls all functions in non-agent mode", func(t *testing.T) {
		createAdminCalled := false
		reconcileDefaultAdminAPIKeyCalled := false
		autoLoginInitCalled := false

		createAdminFunc := func(ctx context.Context) error {
			createAdminCalled = true
			return nil
		}
		reconcileDefaultAdminAPIKeyFunc := func(ctx context.Context) error {
			reconcileDefaultAdminAPIKeyCalled = true
			return nil
		}
		autoLoginInitFunc := func(ctx context.Context) error {
			autoLoginInitCalled = true
			return nil
		}

		InitializeNonAgentFeatures(ctx, false, nil, createAdminFunc, reconcileDefaultAdminAPIKeyFunc, autoLoginInitFunc)

		assert.True(t, createAdminCalled)
		assert.True(t, reconcileDefaultAdminAPIKeyCalled)
		assert.True(t, autoLoginInitCalled)
	})
}
