package kv

import (
	"testing"

	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/arcane/v3/internal/database"
	databaseTesting "getarcane.dev/arcane/v3/internal/database/testing"
)

func TestKVService_ListByPrefix_EscapesLikeWildcards(t *testing.T) {
	ctx := t.Context()
	svc := NewKVService(databaseTesting.New(t))

	entries := map[string]string{
		`project_rename_journal:real`:       "journal",
		`projectXrenameYjournalZ:false`:     "false-positive",
		`registry%pulls:real`:               "registry",
		`registryXpulls:false`:              "registry-false-positive",
		`path\prefix:real`:                  "path",
		`pathXprefix:false`:                 "path-false-positive",
		`project_rename_journal:real:other`: "journal-other",
	}
	for key, value := range entries {
		require.NoError(t, svc.Set(ctx, key, value))
	}

	journalEntries, err := svc.ListByPrefix(ctx, "project_rename_journal:")
	require.NoError(t, err)
	require.ElementsMatch(t, []string{
		`project_rename_journal:real`,
		`project_rename_journal:real:other`,
	}, kvEntryKeysForPrefixTest(journalEntries))

	registryEntries, err := svc.ListByPrefix(ctx, "registry%pulls:")
	require.NoError(t, err)
	require.ElementsMatch(t, []string{`registry%pulls:real`}, kvEntryKeysForPrefixTest(registryEntries))

	pathEntries, err := svc.ListByPrefix(ctx, `path\prefix:`)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{`path\prefix:real`}, kvEntryKeysForPrefixTest(pathEntries))
}

func kvEntryKeysForPrefixTest(entries []database.KVEntry) []string {
	keys := make([]string, 0, len(entries))
	for _, entry := range entries {
		keys = append(keys, entry.Key)
	}
	return keys
}
