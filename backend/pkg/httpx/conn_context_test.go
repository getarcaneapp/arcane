package httpx

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"
)

func newConnContextForTest(t *testing.T) context.Context {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	conn, err := net.Dial("tcp", listener.Addr().String())
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	return WithConn(t.Context(), conn)
}

// HTTP/2 multiplexes the dashboard and activity streams onto one connection, so
// the first to finish must not restore the default timeout out from under the
// other.
func TestAcquireDeadPeerTimeoutHoldsUntilLastRelease(t *testing.T) {
	ctx := newConnContextForTest(t)
	state, _ := ctx.Value(connContextKey{}).(*connState)
	require.NotNil(t, state)

	releaseFirst, err := AcquireDeadPeerTimeout(ctx, 45*time.Second)
	require.NoError(t, err)
	releaseSecond, err := AcquireDeadPeerTimeout(ctx, 45*time.Second)
	require.NoError(t, err)
	require.Equal(t, 2, state.holders)

	releaseFirst()
	require.Equal(t, 1, state.holders, "connection must stay bounded while a stream is still running")

	releaseSecond()
	require.Equal(t, 0, state.holders)

	// Releasing twice must not drop the count below zero and re-arm the socket
	// for the next acquirer.
	releaseSecond()
	require.Equal(t, 0, state.holders)
}
