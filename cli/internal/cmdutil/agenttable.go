package cmdutil

import (
	"slices"

	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/types/v3"
)

func PrintAgentTable[T interface{ Environment() types.EnvironmentRef }](title string, headers []string, items []T, row func(T) []string) error {
	if len(items) == 0 {
		return nil
	}
	merged := slices.ContainsFunc(items, func(item T) bool { return item.Environment().Name != "" })
	if merged {
		headers = slices.Concat([]string{"AGENT"}, headers)
	}
	rows := make([][]string, len(items))
	for i, item := range items {
		rows[i] = row(item)
		if merged {
			rows[i] = slices.Concat([]string{item.Environment().Name}, rows[i])
		}
	}
	output.Header("%s", title)
	return output.Table(headers, rows)
}
