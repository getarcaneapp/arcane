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

	// Only query qualified names: the bare hostname can resolve to the manager container itself.
	domains := searchDomains()
	if len(domains) == 0 {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	host, _, _ := strings.Cut(s.dockerService.Hostname(ctx), ".")
	if host == "" {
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
	for _, domain := range domains {
		ips, lookupErr := net.DefaultResolver.LookupNetIP(ctx, "ip", host+"."+domain+".")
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

func searchDomains() []string {
	data, err := os.ReadFile("/etc/resolv.conf")
	if err != nil {
		return nil
	}
	var domains []string
	for line := range strings.Lines(string(data)) {
		fields := strings.Fields(line)
		if len(fields) < 2 || (fields[0] != "search" && fields[0] != "domain") {
			continue
		}
		domains = nil
		for _, field := range fields[1:] {
			if strings.HasPrefix(field, "#") || strings.HasPrefix(field, ";") {
				break
			}
			if domain := strings.TrimSuffix(field, "."); domain != "" {
				domains = append(domains, domain)
			}
		}
	}
	return domains
}
