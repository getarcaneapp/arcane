package host

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/go-openapi/testify/v2/require"
)

// Bond members and VLANs repeat traffic the bond or parent link already counts (#5254).
func TestStackedInterfaces(t *testing.T) {
	netDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(netDir, "bonding"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(netDir, "vlan"), 0o755))
	bond := "Bonding Mode: IEEE 802.3ad\n\nSlave Interface: eth0\nMII Status: up\n\nSlave Interface: eth1\nMII Status: up\n"
	require.NoError(t, os.WriteFile(filepath.Join(netDir, "bonding", "bond0"), []byte(bond), 0o600))
	vlans := "VLAN Dev name\t | VLAN ID\nName-Type: VLAN_NAME_TYPE_RAW_PLUS_VID_NO_PAD\nbond0.100      | 100  | bond0\n"
	require.NoError(t, os.WriteFile(filepath.Join(netDir, "vlan", "config"), []byte(vlans), 0o600))

	require.Equal(t, map[string]bool{"eth0": true, "eth1": true, "bond0.100": true}, stackedInterfaces(netDir))
	require.Empty(t, stackedInterfaces(t.TempDir()))
}
