//go:build !unix

package snapshots

import (
	"os"
	"testing"
)

func requireSameOwner(t *testing.T, original, staged os.FileInfo) {
	t.Helper()
}
