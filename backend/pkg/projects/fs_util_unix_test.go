//go:build unix

package projects

import (
	"os"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func TestDiscoverProjectDirectories_UnreadableRootErrorIsActionable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root; permission bits are not enforced")
	}

	root := t.TempDir()
	require.NoError(t, os.Chmod(root, 0o000))
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })

	_, err := DiscoverProjectDirectories(t.Context(), DiscoverOptions{Root: root})
	require.Error(t, err)
	// The bare "permission denied" must be wrapped with the runtime identity
	// and remediation hints (#3489).
	assert.Contains(t, err.Error(), "not readable by the runtime user")
	assert.Contains(t, err.Error(), "PUID")
}
