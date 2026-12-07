package host

import (
	"runtime"
	"strings"
)

var virtualInterfacePrefixes = []string{"lo", "veth", "docker", "br-", "virbr", "cni", "flannel", "cali", "podman", "vxlan", "tun", "tap"}

func applyCPUAffinityLimit(cpuCount int) int {
	if n := runtime.NumCPU(); n > 0 && (cpuCount == 0 || n < cpuCount) {
		return n
	}
	return cpuCount
}

// isVirtualInterface skips loopback and container plumbing, whose traffic the physical interfaces already count.
func isVirtualInterface(name string) bool {
	for _, prefix := range virtualInterfacePrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}
