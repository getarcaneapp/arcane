package alerts

import (
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"
)

func TestAdvanceRecoversBelowLowThreshold(t *testing.T) {
	at := time.Unix(1700000000, 0)
	state := &metricState{}

	_, changed := advance(state, 4, 3, time.Minute, at)
	require.False(t, changed)
	next, changed := advance(state, 4, 3, time.Minute, at.Add(time.Minute))
	require.True(t, changed)
	require.Equal(t, transitionFired, next)

	// Inside the margin it keeps firing; a 3% threshold could never recover with the full 5-point margin.
	_, changed = advance(state, 2, 3, time.Minute, at.Add(2*time.Minute))
	require.False(t, changed)
	next, changed = advance(state, 1, 3, time.Minute, at.Add(3*time.Minute))
	require.True(t, changed)
	require.Equal(t, transitionResolved, next)
}
