package registry

import (
	"testing"

	"github.com/go-openapi/testify/v2/assert"
)

func TestSplitRegistryURL(t *testing.T) {
	tests := []struct{ in, host, namespace string }{
		{"ghcr.io", "ghcr.io", ""},
		{"https://ghcr.io/acme/", "ghcr.io", "acme"},
		{"http://localhost:5000/team/sub", "localhost:5000", "team/sub"},
		{"registry-1.docker.io", "docker.io", ""},
		{"https://index.docker.io/v1/", "docker.io", ""},
		{"https://index.docker.io/v1/acme", "docker.io", "acme"},
		{"docker.io/acme", "docker.io", "acme"},
		{"docker.io/v1team", "docker.io", "v1team"},
	}
	for _, tt := range tests {
		host, namespace := SplitRegistryURL(tt.in)
		assert.Equal(t, tt.host, host, tt.in)
		assert.Equal(t, tt.namespace, namespace, tt.in)
	}
}
