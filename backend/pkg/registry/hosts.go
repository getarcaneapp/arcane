package registry

import (
	"slices"
	"strings"

	"github.com/google/go-containerregistry/pkg/name"

	mobyRegistry "github.com/moby/moby/api/types/registry"

	kit "kit.getarcane.app"
	kitregistry "kit.getarcane.app/registry"
)

type (
	Endpoint struct {
		Host     string
		Mirror   bool
		Insecure bool
	}
)

const (
	GHCRRegistryHost      = "ghcr.io"
	ECRPublicRegistryHost = "public.ecr.aws"
)

func ArcaneRegistryHost(registry string) string {
	return kit.Ternary(strings.TrimSpace(registry) == DefaultRegistryDomain, DefaultRegistryDomain, GHCRRegistryHost)
}

func ArcaneImageRegistryHost(registry string) string {
	if strings.TrimSpace(registry) == ECRPublicRegistryHost {
		return ECRPublicRegistryHost
	}
	return ArcaneRegistryHost(registry)
}

// ResolveEndpoints returns the daemon's configured mirrors for registryHost in order, followed by the upstream host.
func ResolveEndpoints(cfg *mobyRegistry.ServiceConfig, registryHost string) []Endpoint {
	normalized := kitregistry.Normalize(registryHost)
	upstreamHost := kit.Ternary(normalized == DefaultRegistryDomain, DefaultRegistry, normalized)
	// shortcut: only IndexConfigs[host].Secure is checked; non-default InsecureRegistryCIDRs entries are not matched via DNS.
	isInsecure := func(host string) bool {
		if cfg == nil {
			return false
		}
		for _, key := range kitregistry.LookupKeys(host) {
			if idx := cfg.IndexConfigs[key]; idx != nil {
				return !idx.Secure
			}
		}
		return false
	}

	var rawMirrors []string
	if cfg != nil {
		for _, key := range kitregistry.LookupKeys(registryHost) {
			if idx := cfg.IndexConfigs[key]; idx != nil {
				rawMirrors = append(rawMirrors, idx.Mirrors...)
			}
		}
		if normalized == DefaultRegistryDomain {
			rawMirrors = append(rawMirrors, cfg.Mirrors...)
		}
	}

	endpoints := make([]Endpoint, 0, len(rawMirrors)+1)
	seen := make(map[string]bool, len(rawMirrors))
	for _, raw := range rawMirrors {
		host := kitregistry.Normalize(raw)
		if host == "" || host == normalized || seen[host] {
			continue
		}
		seen[host] = true
		endpoints = append(endpoints, Endpoint{ //exhaustruct:enforce
			Host:     host,
			Mirror:   true,
			Insecure: strings.HasPrefix(strings.ToLower(strings.TrimSpace(raw)), "http://") || isInsecure(host),
		})
	}
	return append(endpoints, Endpoint{ //exhaustruct:enforce
		Host:     upstreamHost,
		Mirror:   false,
		Insecure: isInsecure(upstreamHost),
	})
}

// WithReferenceRegistry rewrites parsed to target endpoint.Host, enabling name.Insecure when needed.
func WithReferenceRegistry(parsed name.Reference, endpoint Endpoint, opts ...name.Option) (name.Reference, error) {
	resolvedOpts := slices.Clone(opts)
	if endpoint.Insecure {
		resolvedOpts = append(resolvedOpts, name.Insecure)
	}
	repoPath := endpoint.Host + "/" + parsed.Context().RepositoryStr()
	if digestRef, ok := parsed.(name.Digest); ok {
		return name.NewDigest(repoPath+"@"+digestRef.DigestStr(), resolvedOpts...)
	}
	return name.NewTag(repoPath+":"+parsed.Identifier(), resolvedOpts...)
}
