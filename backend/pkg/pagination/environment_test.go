package pagination

import (
	"cmp"
	"testing"

	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/types/v3"
)

type (
	environmentRow struct {
		types.EnvironmentTag

		Name string
	}
)

func environmentRowConfig() Config[environmentRow] {
	return Config[environmentRow]{SortBindings: []SortBinding[environmentRow]{
		{Key: "name", Fn: func(a, b environmentRow) int { return cmp.Compare(a.Name, b.Name) }},
	}}
}

func environmentRowPages() []EnvironmentPage[environmentRow] {
	return []EnvironmentPage[environmentRow]{
		{Environment: types.EnvironmentRef{ID: "b", Name: "Beta"}, Items: []environmentRow{{Name: "x"}, {Name: "a"}}, TotalAvailable: 5},
		{Environment: types.EnvironmentRef{ID: "a", Name: "Alpha"}, Items: []environmentRow{{Name: "x"}, {Name: "c"}}, TotalAvailable: 3},
	}
}

func environmentRowLabels(rows []environmentRow) []string {
	labels := make([]string, 0, len(rows))
	for _, row := range rows {
		labels = append(labels, row.EnvironmentID+"/"+row.Name)
	}
	return labels
}

func TestMergeEnvironmentPagesBreaksTiesByEnvironment(t *testing.T) {
	rows, response := MergeEnvironmentPages(environmentRowConfig(), environmentRowPages(), QueryParams{SortParams: SortParams{Sort: "name", Order: SortAsc}})

	require.Equal(t, []string{"b/a", "a/c", "a/x", "b/x"}, environmentRowLabels(rows))
	require.Equal(t, "Alpha", rows[1].EnvironmentName)
	require.Equal(t, int64(4), response.TotalItems)
	require.Equal(t, int64(8), response.GrandTotalItems)
}
