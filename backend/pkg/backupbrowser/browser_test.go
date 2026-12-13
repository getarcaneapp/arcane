package backupbrowser

import (
	"errors"
	"testing"

	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

func TestBuildEntriesSynthesizesAndSortsDirectories(t *testing.T) {
	entries := BuildEntries([]string{"z.txt", "alpha/nested/file.txt", "Beta/", "a.txt"}, "", false)
	require.Equal(t, []types.BackupFileEntry{
		{Path: "alpha", Name: "alpha", IsDirectory: true},
		{Path: "Beta", Name: "Beta", IsDirectory: true},
		{Path: "a.txt", Name: "a.txt"},
		{Path: "z.txt", Name: "z.txt"},
	}, entries)
}

func TestBuildEntriesNestedBrowse(t *testing.T) {
	entries := BuildEntries([]string{"folder/nested/", "folder/file.txt"}, "folder", false)
	require.Equal(t, []types.BackupFileEntry{
		{Path: "folder/nested", Name: "nested", IsDirectory: true},
		{Path: "folder/file.txt", Name: "file.txt"},
	}, entries)
}

func TestBrowseWalkReachesEveryEntry(t *testing.T) {
	entries := BuildEntries([]string{"d/", "a.txt", "b.txt", "c.txt", "d/e.txt"}, "", true)
	var walked []types.BackupFileEntry
	start := 0
	for {
		items, page := Browse(entries, pagination.QueryParams{Start: start, Limit: 2})
		walked = append(walked, items...)
		start += len(items)
		if int64(start) >= page.TotalItems {
			break
		}
	}
	require.Equal(t, entries, walked)
}

func TestBrowseSearchOrderingAndPagination(t *testing.T) {
	entries := []types.BackupFileEntry{
		{Path: "zeta/file.txt", Name: "file.txt"},
		{Path: "Alpha", Name: "Alpha", IsDirectory: true},
		{Path: "alpha/Second.txt", Name: "Second.txt"},
		{Path: "alpha/first.txt", Name: "first.txt"},
	}
	params := pagination.QueryParams{
		Search: "ALPHA",
		Start:  1, Limit: 1,
	}
	items, page := Browse(entries, params)
	require.Equal(t, []types.BackupFileEntry{{Path: "alpha/first.txt", Name: "first.txt"}}, items)
	require.Equal(t, int64(3), page.TotalItems)
	require.Equal(t, int64(4), page.GrandTotalItems)
	require.Equal(t, 2, page.CurrentPage)
	require.Equal(t, 1, page.ItemsPerPage)

	items, page = Browse(entries, pagination.QueryParams{Start: 10, Limit: 2})
	require.Empty(t, items)
	require.Equal(t, int64(4), page.TotalItems)
}

func TestNormalizeSelection(t *testing.T) {
	eligible := BuildEntries([]string{"folder/a.txt", "folder/nested/b.txt", "other.txt"}, "", true)
	selected, err := NormalizeSelection(types.BackupRestoreSelection{Paths: []string{"folder/nested/b.txt", "folder", "folder/a.txt", "folder"}}, eligible)
	require.NoError(t, err)
	require.Equal(t, []types.BackupFileEntry{{Path: "folder", Name: "folder", IsDirectory: true}}, selected)

	_, err = NormalizeSelection(types.BackupRestoreSelection{Paths: []string{"../arcane.db"}}, eligible)
	require.ErrorContains(t, err, "restore root")
	_, err = NormalizeSelection(types.BackupRestoreSelection{Paths: []string{"missing"}}, eligible)
	require.ErrorContains(t, err, "does not exist")
	_, err = NormalizeSelection(types.BackupRestoreSelection{Paths: []string{"other.txt/"}}, eligible)
	require.ErrorContains(t, err, "not a folder")
	_, err = NormalizeSelection(types.BackupRestoreSelection{Paths: []string{"other.txt"}, SelectAll: true}, eligible)
	require.ErrorContains(t, err, "cannot be combined")
	_, err = NormalizeSelection(types.BackupRestoreSelection{}, eligible)
	require.ErrorContains(t, err, "paths are required")
}

func TestParentEntriesListsEachParentFolderOnce(t *testing.T) {
	tree := map[string][]string{
		"":       {"folder/", "locked/", "other.txt"},
		"folder": {"folder/a.txt", "folder/b.txt", "folder/nested/"},
	}
	var folders []string
	recursiveListings := 0
	list := func(folder string, recursive bool) ([]types.BackupFileEntry, error) {
		if recursive {
			recursiveListings++
			return BuildEntries([]string{"a/1.txt", "b/2.txt", "c/3.txt", "d/4.txt", "folder/a.txt"}, folder, true), nil
		}
		folders = append(folders, folder)
		files, ok := tree[folder]
		if !ok {
			return nil, errors.New("path not found")
		}
		return BuildEntries(files, folder, false), nil
	}

	selection := types.BackupRestoreSelection{Paths: []string{"folder/a.txt", "folder/nested/", "other.txt", "folder/b.txt"}}
	eligible, err := ParentEntries(selection, list)
	require.NoError(t, err)
	require.Equal(t, []string{"folder", ""}, folders)
	selected, err := NormalizeSelection(selection, eligible)
	require.NoError(t, err)
	require.Equal(t, []types.BackupFileEntry{
		{Path: "other.txt", Name: "other.txt"},
		{Path: "folder/a.txt", Name: "a.txt"},
		{Path: "folder/b.txt", Name: "b.txt"},
		{Path: "folder/nested", Name: "nested", IsDirectory: true},
	}, selected)

	for _, missing := range []string{"folder/missing.txt", "missing/deep/file.txt", "other.txt/file.txt"} {
		eligible, err = ParentEntries(types.BackupRestoreSelection{Paths: []string{missing}}, list)
		require.NoError(t, err)
		_, err = NormalizeSelection(types.BackupRestoreSelection{Paths: []string{missing}}, eligible)
		require.ErrorContains(t, err, "does not exist")
	}

	_, err = ParentEntries(types.BackupRestoreSelection{Paths: []string{"locked/file.txt"}}, list)
	require.ErrorContains(t, err, "path not found")
	require.Zero(t, recursiveListings)

	folders = nil
	wide := types.BackupRestoreSelection{Paths: []string{"a/1.txt", "b/2.txt", "c/3.txt", "d/4.txt", "folder/a.txt"}}
	eligible, err = ParentEntries(wide, list)
	require.NoError(t, err)
	require.Empty(t, folders)
	require.Equal(t, 1, recursiveListings)
	selected, err = NormalizeSelection(wide, eligible)
	require.NoError(t, err)
	require.Len(t, selected, 5)
	_, err = NormalizeSelection(types.BackupRestoreSelection{Paths: append(wide.Paths, "e/missing.txt")}, eligible)
	require.ErrorContains(t, err, "does not exist")

	eligible, err = ParentEntries(types.BackupRestoreSelection{SelectAll: true, Search: "folder"}, list)
	require.NoError(t, err)
	require.Empty(t, folders)
	require.Equal(t, 2, recursiveListings)
	require.Len(t, eligible, 10)
}

func TestNormalizeSearchSelectionCoversDescendants(t *testing.T) {
	eligible := BuildEntries([]string{"match/a.txt", "match/nested/b.txt", "other.txt"}, "", true)
	selected, err := NormalizeSelection(types.BackupRestoreSelection{SelectAll: true, Search: "match"}, eligible)
	require.NoError(t, err)
	require.Equal(t, []types.BackupFileEntry{{Path: "match", Name: "match", IsDirectory: true}}, selected)
}
