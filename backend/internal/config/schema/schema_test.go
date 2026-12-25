package schema

import (
	"testing"

	"github.com/go-openapi/testify/v2/require"
)

func TestGenerate_EnvNamesAreUnique(t *testing.T) {
	doc, err := GenerateWithSourceRoot(t.Context(), "")
	require.NoError(t, err)

	seen := map[string]string{}
	for _, entry := range doc.EnvConfig {
		if previous, exists := seen[entry.Env]; exists && previous != entry.SourceSymbol {
			t.Errorf("%s is declared by %s and %s", entry.Env, previous, entry.SourceSymbol)
		}
		seen[entry.Env] = entry.SourceSymbol
	}
	for _, entry := range doc.Settings {
		if previous, exists := seen[entry.Env]; exists {
			t.Errorf("%s is declared by %s and %s", entry.Env, previous, entry.SourceSymbol)
		}
		seen[entry.Env] = entry.SourceSymbol
	}
}
