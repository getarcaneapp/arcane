//go:build unix

package snapshots

import (
	"os"
	"syscall"
	"testing"

	"github.com/go-openapi/testify/v2/require"
)

func requireSameOwner(t *testing.T, original, staged os.FileInfo) {
	t.Helper()
	require.Equal(t, original.Sys().(*syscall.Stat_t).Uid, staged.Sys().(*syscall.Stat_t).Uid)
	require.Equal(t, original.Sys().(*syscall.Stat_t).Gid, staged.Sys().(*syscall.Stat_t).Gid)
}
