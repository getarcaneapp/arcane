package activity

import (
	"context"
	"testing"

	"github.com/go-openapi/testify/v2/require"
)

type (
	activityContextTestKey string
)

func TestActivityRuntimeContextPreservesRequestValuesWithAppCancellation(t *testing.T) {
	requestCtx, cancelRequest := context.WithCancel(context.WithValue(t.Context(), activityContextTestKey("request-id"), "req-123"))
	appCtx, cancelApp := context.WithCancel(WithAppLifecycleContext(t.Context()))
	defer cancelApp()

	ctx := ActivityRuntimeContext(requestCtx, appCtx)

	require.Equal(t, "req-123", ctx.Value(activityContextTestKey("request-id")))
	require.True(t, IsAppLifecycleContext(ctx))

	cancelRequest()
	require.NoError(t, ctx.Err())

	cancelApp()
	require.ErrorIs(t, ctx.Err(), context.Canceled)
}
