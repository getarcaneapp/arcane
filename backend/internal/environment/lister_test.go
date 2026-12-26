package environment

import (
	"cmp"
	"testing"

	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

func TestLister_ListEnvironmentsPaginated_FiltersByAccessibleEnvIDs(t *testing.T) {
	tunnels := agent.NewTunnelRegistry()
	ctx := t.Context()
	db := setupEnvironmentServiceTestDB(t)
	lister := NewLister(ListerParams{DB: db, Tunnels: tunnels, Config: &config.Config{LocalDockerEnabled: true}})

	createTestEnvironment(t, db, "0", "http://localhost:3552", nil)
	createNamedTestEnvironment(t, db, "env-a", "Env A", "agent://a", new("token-a"))
	createNamedTestEnvironment(t, db, "env-b", "Env B", "agent://b", new("token-b"))

	newParams := func(typeFilter string) pagination.QueryParams {
		filters := map[string]string{}
		filters["type"] = cmp.Or(typeFilter, filters["type"])
		return pagination.QueryParams{
			Start: 0, Limit: 20,
			Filters: filters,
		}
	}

	all, _, err := lister.ListEnvironmentsPaginated(ctx, newParams(""), nil)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"0", "env-a", "env-b"}, environmentIDs(all))

	scoped, _, err := lister.ListEnvironmentsPaginated(ctx, newParams(""), []string{"env-a"})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"env-a"}, environmentIDs(scoped))

	scopedTyped, _, err := lister.ListEnvironmentsPaginated(ctx, newParams("agent"), []string{"env-a"})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"env-a"}, environmentIDs(scopedTyped))

	// An empty (non-nil) allow-list yields no environments on either path.
	none, _, err := lister.ListEnvironmentsPaginated(ctx, newParams(""), []string{})
	require.NoError(t, err)
	require.Empty(t, none)

	noneTyped, _, err := lister.ListEnvironmentsPaginated(ctx, newParams("agent"), []string{})
	require.NoError(t, err)
	require.Empty(t, noneTyped)
}

func environmentIDs(environments []types.Environment) []string {
	ids := make([]string, 0, len(environments))
	for _, env := range environments {
		ids = append(ids, env.ID)
	}
	return ids
}
