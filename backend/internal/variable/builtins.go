package variable

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"

	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
)

type localIPSnapshot struct {
	expires  time.Time
	endpoint string
	hostname string
	address  string
}

func (s *VariableService) agentIP(ctx context.Context, envID string) string {
	if envID != environmentInternal.LocalEnvironmentID {
		if tunnel, ok := s.tunnels.Active(envID).Get(); ok {
			if ip, err := netip.ParseAddr(tunnel.MetadataSnapshot().RemoteAddr); err == nil && ip.Unmap().IsGlobalUnicast() {
				return ip.Unmap().String()
			}
		}
		return ""
	}

	endpoint, err := s.dockerService.DockerHost()
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	hostname := s.dockerService.Hostname(ctx)
	if endpoint != s.localIP.endpoint || (hostname != "" && hostname != s.localIP.hostname) || time.Now().After(s.localIP.expires) {
		s.localIP = localIPSnapshot{}
	}
	if hostname == "" {
		return s.localIP.address
	}
	ip, err := s.lookupLocalIP(ctx, hostname)
	if err != nil {
		return s.localIP.address
	}
	s.localIP = localIPSnapshot{ //exhaustruct:enforce
		expires:  time.Now().Add(5 * time.Minute),
		endpoint: endpoint,
		hostname: hostname,
		address:  ip,
	}
	return ip
}

func (s *VariableService) lookupLocalIP(ctx context.Context, hostname string) (string, error) {
	hosts := dockerHostnames(hostname)
	if len(hosts) == 0 {
		return "", nil
	}
	networks, err := s.dockerService.ListNetworks(ctx)
	if err != nil {
		return "", err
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
	var failed error
	for _, host := range hosts {
		ips, lookupErr := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if lookupErr != nil {
			if dnsErr, ok := errors.AsType[*net.DNSError](lookupErr); !ok || !dnsErr.IsNotFound {
				failed = lookupErr
			}
			continue
		}
		var ipv6 string
		for _, addr := range ips {
			ip := addr.Unmap()
			if !ip.IsGlobalUnicast() || slices.ContainsFunc(bridges, func(prefix netip.Prefix) bool { return prefix.Contains(ip) }) {
				continue
			}
			if ip.Is4() {
				return ip.String(), nil
			}
			if ipv6 == "" {
				ipv6 = ip.String()
			}
		}
		if ipv6 != "" {
			return ipv6, nil
		}
	}
	return "", failed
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
