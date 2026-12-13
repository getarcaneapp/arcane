package iconcatalog

import (
	"testing"

	"github.com/go-openapi/testify/v2/require"
)

func TestResolve_SingleVariantFallsBackWithinLevel(t *testing.T) {
	resolved := Resolve(CatalogSelfhst, IconSet{Light: "postgres"})
	require.Equal(t, "https://cdn.jsdelivr.net/gh/selfhst/icons@main/svg/postgres-light.svg", resolved.IconLightURL)
	require.Equal(t, "https://cdn.jsdelivr.net/gh/selfhst/icons@main/svg/postgres-dark.svg", resolved.IconDarkURL)
}
