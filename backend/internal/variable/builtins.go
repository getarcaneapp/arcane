package variable

import (
	"context"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"

	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
)

func (s *VariableService) agentIP(ctx context.Context, envID string) string {
	if envID != environmentInternal.LocalEnvironmentID {
		if tunnel, ok := s.tunnels.Active(envID).Get(); ok {
			if ip, err := netip.ParseAddr(tunnel.MetadataSnapshot().RemoteAddr); err == nil && !ip.Unmap().IsUnspecified() {
				return ip.Unmap().String()
			}
		}
		return ""
	}

	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	hosts := dockerHostnames(s.dockerService.Hostname(ctx))
	if len(hosts) == 0 {
		return ""
	}
	networks, err := s.dockerService.ListNetworks(ctx)
	if err != nil {
		return ""
	}
	var bridges []netip.Prefix
	for _, network := range networks {
		if network.Driver != "bridge" {
			continue
		}
		for _, config := range network.IPAM.Config {
			bridges = append(bridges, config.Subnet)
		}
	}
	for _, host := range hosts {
		ips, lookupErr := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if lookupErr != nil {
			continue
		}
		for _, addr := range ips {
			ip := addr.Unmap()
			if ip.IsGlobalUnicast() && !slices.ContainsFunc(bridges, func(prefix netip.Prefix) bool { return prefix.Contains(ip) }) {
				return ip.String()
			}
		}
	}
	return ""
}

func dockerHostnames(host string) []string {
	if host == "" || host == "." {
		return nil
	}
	// Never replace Docker's own domain with the manager's search domain.
	if strings.Contains(host, ".") {
		return []string{strings.TrimSuffix(host, ".") + "."}
	}
	data, err := os.ReadFile("/etc/resolv.conf")
	if err != nil {
		return nil
	}
	var hosts []string
	for line := range strings.Lines(string(data)) {
		fields := strings.Fields(line)
		if len(fields) < 2 || (fields[0] != "search" && fields[0] != "domain") {
			continue
		}
		hosts = nil
		for _, field := range fields[1:] {
			if strings.HasPrefix(field, "#") || strings.HasPrefix(field, ";") {
				break
			}
			if domain := strings.TrimSuffix(field, "."); domain != "" {
				hosts = append(hosts, host+"."+domain+".")
			}
		}
	}
	return hosts
}
