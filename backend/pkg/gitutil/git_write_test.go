package git

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-git/go-billy/v6/memfs"
	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/backend"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/go-git/go-git/v6/plumbing/transport"
	"github.com/go-git/go-git/v6/storage/memory"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

var pushAuth = AuthConfig{AuthType: "http", Username: "test", Token: "test"}

func newRemote(t *testing.T, opts ...memory.StorageOption) (string, *git.Repository) {
	t.Helper()
	t.Setenv("HOME", t.TempDir()) // Ignore local commit signing preferences.
	repo, err := git.Init(memory.NewStorage(opts...), git.WithDefaultBranch("refs/heads/main"), git.WithWorkTree(memfs.New()))
	require.NoError(t, err)
	server := httptest.NewServer(backend.New(transport.MapLoader{"repo.git": repo.Storer}))
	t.Cleanup(server.Close)
	return server.URL + "/repo.git", repo
}

func pushCommit(t *testing.T, url, branch, message string, files map[string]string) string {
	t.Helper()
	writer := NewClient(t.TempDir())
	checkout, err := writer.CheckoutForWrite(t.Context(), url, branch, pushAuth, 1)
	require.NoError(t, err)
	defer writer.DiscardCheckout(t.Context(), checkout)

	request := CommitRequest{Message: message, AuthorName: "Other", AuthorEmail: "other@localhost"}
	for path, content := range files {
		request.Files = append(request.Files, CommitFile{Path: path, Content: []byte(content)})
	}
	head, _, err := writer.CommitAndPush(t.Context(), checkout, request, pushAuth)
	require.NoError(t, err)
	return head
}

func TestWriteCommitAndPush_CreatesBranchInEmptyRepository(t *testing.T) {
	ctx := t.Context()
	url, _ := newRemote(t)
	gitClient := NewClient(t.TempDir())

	checkout, err := gitClient.CheckoutForWrite(ctx, url, "main", pushAuth, 1)
	require.NoError(t, err)
	defer gitClient.DiscardCheckout(ctx, checkout)
	require.False(t, checkout.BranchExists)

	request := CommitRequest{
		Files:       []CommitFile{{Path: "backups/app/compose.yaml", Content: []byte("services: {}\n")}},
		Message:     "first backup",
		AuthorName:  "Arcane",
		AuthorEmail: "arcane@localhost",
	}
	head, committed, err := gitClient.CommitAndPush(ctx, checkout, request, pushAuth)
	require.NoError(t, err)
	require.True(t, committed)
	require.NotEmpty(t, head)

	remoteHead, exists, err := gitClient.RemoteBranchHead(ctx, url, "main", pushAuth)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, head, remoteHead)

	second, committed, err := gitClient.CommitAndPush(ctx, checkout, request, pushAuth)
	require.NoError(t, err)
	assert.False(t, committed)
	assert.Equal(t, head, second)
}

func TestCheckoutForWrite_CreatesMissingBranchFromDefault(t *testing.T) {
	ctx := t.Context()
	url, _ := newRemote(t)
	gitClient := NewClient(t.TempDir())

	pushCommit(t, url, "main", "seed", map[string]string{"unrelated/keep.txt": "keep\n"})

	checkout, err := gitClient.CheckoutForWrite(ctx, url, "feature", pushAuth, 1)
	require.NoError(t, err)
	defer gitClient.DiscardCheckout(ctx, checkout)
	require.FileExists(t, filepath.Join(checkout.RepoPath, "unrelated", "keep.txt"))

	head, committed, err := gitClient.CommitAndPush(ctx, checkout, CommitRequest{
		Files:       []CommitFile{{Path: "backups/app/compose.yaml", Content: []byte("services: {}\n")}},
		Message:     "backup on new branch",
		AuthorName:  "Arcane",
		AuthorEmail: "arcane@localhost",
	}, pushAuth)
	require.NoError(t, err)
	require.True(t, committed)

	remoteHead, exists, err := gitClient.RemoteBranchHead(ctx, url, "feature", pushAuth)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, head, remoteHead)

	verify := NewClient(t.TempDir())
	repoPath, err := verify.Clone(ctx, url, "feature", pushAuth, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(repoPath) })
	assert.FileExists(t, filepath.Join(repoPath, "unrelated", "keep.txt"))
	assert.FileExists(t, filepath.Join(repoPath, "backups", "app", "compose.yaml"))
}

func TestWriteCommitAndPush_PushesNewBranchWhenFilesMatchDefault(t *testing.T) {
	ctx := t.Context()
	url, _ := newRemote(t)
	gitClient := NewClient(t.TempDir())

	seedHead := pushCommit(t, url, "main", "seed", map[string]string{"backups/app/compose.yaml": "services: {}\n"})

	checkout, err := gitClient.CheckoutForWrite(ctx, url, "backup-copy", pushAuth, 1)
	require.NoError(t, err)
	defer gitClient.DiscardCheckout(ctx, checkout)
	require.False(t, checkout.BranchExists)
	require.Equal(t, seedHead, checkout.HeadCommit)

	head, committed, err := gitClient.CommitAndPush(ctx, checkout, CommitRequest{
		Files:       []CommitFile{{Path: "backups/app/compose.yaml", Content: []byte("services: {}\n")}},
		Message:     "backup with identical files",
		AuthorName:  "Arcane",
		AuthorEmail: "arcane@localhost",
	}, pushAuth)
	require.NoError(t, err)
	assert.False(t, committed)
	assert.Equal(t, seedHead, head)
	assert.True(t, checkout.BranchExists)

	remoteHead, exists, err := gitClient.RemoteBranchHead(ctx, url, "backup-copy", pushAuth)
	require.NoError(t, err)
	require.True(t, exists)
	assert.Equal(t, seedHead, remoteHead)
}

func TestWriteCommitAndPush_RejectsWhenRemoteAdvanced(t *testing.T) {
	ctx := t.Context()
	url, _ := newRemote(t)
	gitClient := NewClient(t.TempDir())

	pushCommit(t, url, "main", "seed", map[string]string{"backups/app/compose.yaml": "services: {}\n"})

	checkout, err := gitClient.CheckoutForWrite(ctx, url, "main", pushAuth, 1)
	require.NoError(t, err)
	defer gitClient.DiscardCheckout(ctx, checkout)

	pushCommit(t, url, "main", "other writer", map[string]string{"other/notes.txt": "notes\n"})

	_, _, err = gitClient.CommitAndPush(ctx, checkout, CommitRequest{
		Files:       []CommitFile{{Path: "backups/app/compose.yaml", Content: []byte("services: {app: {}}\n")}},
		Message:     "stale backup",
		AuthorName:  "Arcane",
		AuthorEmail: "arcane@localhost",
	}, pushAuth)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrPushRejected)
}

func TestDirectoryHistoryAndCommitDiff(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := t.Context()
	repoPath := t.TempDir()
	repo, err := git.PlainInit(repoPath, false)
	require.NoError(t, err)
	defer func() { _ = repo.Close() }()
	worktree, err := repo.Worktree()
	require.NoError(t, err)

	commit := func(message string, files map[string]string) string {
		for name, content := range files {
			target := filepath.Join(repoPath, filepath.FromSlash(name))
			require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o755))
			require.NoError(t, os.WriteFile(target, []byte(content), 0o644))
			_, addErr := worktree.Add(name)
			require.NoError(t, addErr)
		}
		signature := &object.Signature{Name: "Arcane", Email: "arcane@localhost", When: time.Now()}
		hash, commitErr := worktree.Commit(message, &git.CommitOptions{Author: signature, Committer: signature})
		require.NoError(t, commitErr)
		return hash.String()
	}

	commit("backup one", map[string]string{"backups/app/compose.yaml": "services: {}\n"})
	commit("unrelated", map[string]string{"docs/readme.md": "docs\n"})
	changed := commit("backup two", map[string]string{"backups/app/compose.yaml": "services: {app: {}}\n"})

	gitClient := NewClient(t.TempDir())
	entries, err := gitClient.DirectoryHistory(ctx, repoPath, "backups/app", 10)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, changed, entries[0].Hash)
	assert.Equal(t, []string{"compose.yaml"}, entries[0].Files)
	assert.Equal(t, "backup two", entries[0].Message)
	assert.Equal(t, "backup one", entries[1].Message)

	entry, diffs, err := gitClient.CommitDiff(ctx, repoPath, changed, "backups/app")
	require.NoError(t, err)
	assert.Equal(t, changed, entry.Hash)
	require.Len(t, diffs, 1)
	assert.Equal(t, "compose.yaml", diffs[0].Path)
	assert.Contains(t, diffs[0].Patch, "services: {app: {}}")
}

func TestDirectoryHistory_LimitsAndMissingHead(t *testing.T) {
	ctx := t.Context()
	repoPath := t.TempDir()
	repo, err := git.PlainInit(repoPath, false)
	require.NoError(t, err)
	require.NoError(t, repo.Close())

	gitClient := NewClient(t.TempDir())
	entries, err := gitClient.DirectoryHistory(ctx, repoPath, "backups/app", 10)
	require.NoError(t, err)
	assert.Empty(t, entries)

	_, _, err = gitClient.CommitDiff(ctx, repoPath, "0000000000000000000000000000000000000000", "backups/app")
	require.Error(t, err)
	assert.NotErrorIs(t, err, context.Canceled)
}
