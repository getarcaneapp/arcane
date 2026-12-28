package git

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/config"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/go-git/go-git/v6/plumbing/format/index"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/go-git/go-git/v6/plumbing/storer"
	"github.com/go-git/go-git/v6/plumbing/transport"
	"github.com/go-git/go-git/v6/utils/convert"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"
)

type (
	WriteCheckout struct {
		repo         *git.Repository
		RepoPath     string
		Branch       string
		HeadCommit   string
		url          string
		BranchExists bool
	}

	CommitFile struct {
		Path       string
		Content    []byte
		Executable bool
	}

	CollectOptions struct {
		SkipDir      func(name string) bool
		SkipFile     func(name string) bool
		MaxFiles     int
		MaxTotalSize int64
	}

	fileCollector struct {
		opts      CollectOptions
		seen      map[string]struct{}
		root      string
		files     []CommitFile
		totalSize int64
	}

	commitSigner struct {
		key *openpgp.Entity
	}

	CommitRequest struct {
		SignKey     *openpgp.Entity
		Message     string
		AuthorName  string
		AuthorEmail string
		Files       []CommitFile
		Remove      []string
	}

	CommitIdentity struct {
		SignKey *openpgp.Entity
		Name    string
		Email   string
	}

	HistoryEntry struct {
		Hash    string
		Author  string
		Email   string
		Message string
		Date    time.Time
		Files   []string
	}

	FileDiff struct {
		Path  string
		Patch string
	}
)

var (
	ErrPushRejected        = errors.New("push rejected: remote branch was updated by another writer")
	ErrInvalidCommit       = errors.New("invalid commit hash")
	ErrSelectionUnreadable = errors.New("selection is unreadable")
	ErrSelectionLimits     = errors.New("selection exceeds limits")
	ErrSelectionInvalid    = errors.New("selection is invalid")
)

func CollectFiles(ctx context.Context, root string, selection []string, opts CollectOptions) ([]CommitFile, error) {
	c := &fileCollector{root: root, opts: opts, seen: make(map[string]struct{})}
	for _, selected := range selection {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		logical := "/" + selected
		entry, err := acfs.Root{Path: root}.Stat(ctx, logical, acfs.StatOptions{})
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil, fmt.Errorf("selected path %s does not exist: %w", selected, ErrSelectionUnreadable)
			}
			return nil, fmt.Errorf("cannot inspect %s: %v: %w", selected, err.Error(), ErrSelectionUnreadable)
		}
		if entry.IsSymlink {
			return nil, fmt.Errorf("%s is a symbolic link: %w", selected, ErrSelectionInvalid)
		}
		if !entry.IsDirectory {
			if addErr := c.add(ctx, entry); addErr != nil {
				return nil, addErr
			}
			continue
		}
		_, err = acfs.Root{Path: root}.Walk(ctx, logical, acfs.WalkOptions{}, func(child acfs.Entry) error { return c.visit(ctx, child) })
		if err != nil && !errors.Is(err, ErrSelectionUnreadable) && !errors.Is(err, ErrSelectionLimits) && !errors.Is(err, ErrSelectionInvalid) {
			return nil, fmt.Errorf("cannot walk %s: %v: %w", selected, err.Error(), ErrSelectionUnreadable)
		}
		if err != nil {
			return nil, err
		}
	}
	if len(c.files) == 0 {
		return nil, fmt.Errorf("the selection contains no files: %w", ErrSelectionInvalid)
	}
	slices.SortFunc(c.files, func(a, b CommitFile) int { return strings.Compare(a.Path, b.Path) })
	return c.files, nil
}

func (c *fileCollector) visit(ctx context.Context, child acfs.Entry) error {
	if child.IsDirectory && (child.Name == ".git" || (c.opts.SkipDir != nil && c.opts.SkipDir(child.Name))) {
		return fs.SkipDir
	}
	if child.IsDirectory || child.IsSymlink || (c.opts.SkipFile != nil && c.opts.SkipFile(child.Name)) {
		return nil
	}
	return c.add(ctx, child)
}

func (c *fileCollector) add(ctx context.Context, entry acfs.Entry) error {
	relative := strings.TrimPrefix(entry.Path, "/")
	if _, ok := c.seen[relative]; ok {
		return nil
	}
	if c.opts.MaxFiles > 0 && len(c.files) >= c.opts.MaxFiles {
		return fmt.Errorf("file count limit exceeded (max %d files): %w", c.opts.MaxFiles, ErrSelectionLimits)
	}
	content, err := acfs.Root{Path: c.root}.ReadFile(ctx, entry.Path)
	if err != nil {
		return fmt.Errorf("cannot read %s: %v: %w", relative, err.Error(), ErrSelectionUnreadable)
	}
	c.totalSize += int64(len(content))
	if c.opts.MaxTotalSize > 0 && c.totalSize > c.opts.MaxTotalSize {
		return fmt.Errorf("total size limit exceeded (max %d bytes): %w", c.opts.MaxTotalSize, ErrSelectionLimits)
	}
	c.seen[relative] = struct{}{}
	c.files = append(c.files, CommitFile{Path: relative, Content: content, Executable: os.FileMode(entry.UnixMode)&0o111 != 0})
	return nil
}

func ExecutableFiles(repoPath string) (map[string]bool, error) {
	repo, err := git.PlainOpen(repoPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open repository: %w", err)
	}
	defer func() { _ = repo.Close() }()
	idx, err := repo.Storer.Index()
	if err != nil {
		return nil, fmt.Errorf("failed to read index: %w", err)
	}
	executable := make(map[string]bool)
	for _, entry := range idx.Entries {
		if entry.Mode == filemode.Executable {
			executable[entry.Name] = true
		}
	}
	return executable, nil
}

func ParseSigningKey(armored, passphrase string) (*openpgp.Entity, error) {
	entities, err := openpgp.ReadArmoredKeyRing(strings.NewReader(armored))
	if err != nil {
		return nil, fmt.Errorf("signing key is not an armored OpenPGP key: %w", err)
	}
	for _, entity := range entities {
		if entity.PrivateKey == nil {
			continue
		}
		if entity.PrivateKey.Encrypted {
			if passphrase == "" {
				return nil, errors.New("signing key is protected by a passphrase")
			}
			if decryptErr := entity.PrivateKey.Decrypt([]byte(passphrase)); decryptErr != nil {
				return nil, fmt.Errorf("signing key passphrase is incorrect: %w", decryptErr)
			}
		}
		for _, subkey := range entity.Subkeys {
			if subkey.PrivateKey == nil || !subkey.PrivateKey.Encrypted {
				continue
			}
			if decryptErr2 := subkey.PrivateKey.Decrypt([]byte(passphrase)); decryptErr2 != nil {
				return nil, fmt.Errorf("signing key passphrase is incorrect: %w", decryptErr2)
			}
		}
		return entity, nil
	}
	return nil, errors.New("signing key does not contain a private key")
}

func (c *Client) CheckoutForWrite(ctx context.Context, url, branch string, auth AuthConfig, depth int) (*WriteCheckout, error) {
	if strings.TrimSpace(branch) == "" {
		return nil, errors.New("branch is required")
	}
	normalized, err := normalizeURL(url)
	if err != nil {
		return nil, err
	}

	repoPath, err := c.Clone(ctx, normalized, branch, auth, depth)
	if err == nil {
		repo, openErr := git.PlainOpen(repoPath)
		if openErr != nil {
			_ = acfs.Host{}.RemoveAll(context.WithoutCancel(ctx), repoPath)
			return nil, fmt.Errorf("failed to open checkout: %w", openErr)
		}
		head, headErr := repo.Head()
		if headErr != nil {
			_ = repo.Close()
			_ = acfs.Host{}.RemoveAll(context.WithoutCancel(ctx), repoPath)
			return nil, fmt.Errorf("failed to resolve checkout head: %w", headErr)
		}
		worktree, resetErr := repo.Worktree()
		if resetErr == nil {
			resetErr = worktree.Reset(&git.ResetOptions{Mode: git.MixedReset})
		}
		if resetErr != nil {
			_ = repo.Close()
			_ = acfs.Host{}.RemoveAll(context.WithoutCancel(ctx), repoPath)
			return nil, fmt.Errorf("failed to restore committed file modes: %w", resetErr)
		}
		return &WriteCheckout{RepoPath: repoPath, Branch: branch, HeadCommit: head.Hash().String(), BranchExists: true, url: normalized, repo: repo}, nil
	}

	switch {
	case errors.Is(err, transport.ErrEmptyRemoteRepository):
		return c.initEmptyCheckout(ctx, normalized, branch)
	case errors.Is(err, git.ErrRemoteRefNotFound):
		return c.checkoutNewBranch(ctx, normalized, branch, auth)
	default:
		return nil, err
	}
}

func (c *Client) DiscardCheckout(ctx context.Context, checkout *WriteCheckout) {
	_ = checkout.repo.Close()
	c.Discard(ctx, checkout.RepoPath)
}

// Contains reports whether commit is part of the checked-out branch's history.
func (w *WriteCheckout) Contains(ctx context.Context, commit string) (bool, error) {
	if commit == "" || w.HeadCommit == "" {
		return false, nil
	}
	if commit == w.HeadCommit {
		return true, nil
	}
	target, ok := plumbing.FromHex(commit)
	if !ok {
		return false, ErrInvalidCommit
	}
	_, err := w.repo.CommitObject(target)
	if errors.Is(err, plumbing.ErrObjectNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to read commit %s: %w", commit, err)
	}
	iter, err := w.repo.Log(&git.LogOptions{})
	if err != nil {
		return false, fmt.Errorf("failed to read checkout head: %w", err)
	}
	defer iter.Close()

	// Walked by hand so a long history stops when ctx does.
	found := false
	err = iter.ForEach(func(c *object.Commit) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if c.Hash == target {
			found = true
			return storer.ErrStop
		}
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("failed to walk checkout history: %w", err)
	}
	return found, nil
}

func (c *Client) initEmptyCheckout(ctx context.Context, url, branch string) (*WriteCheckout, error) {
	workDir, err := filepath.Abs(cmp.Or(c.workDir, os.TempDir()))
	if err != nil {
		return nil, fmt.Errorf("failed to resolve work dir: %w", err)
	}
	if mkdirErr := (acfs.Host{}).MkdirAll(ctx, workDir, 0o755); mkdirErr != nil {
		return nil, fmt.Errorf("failed to create work dir: %w", mkdirErr)
	}
	repoPath, err := acfs.Host{}.MkdirTemp(ctx, workDir, CloneScratchPrefix+"*")
	if err != nil {
		return nil, fmt.Errorf("failed to create temp dir: %w", err)
	}
	repo, err := git.PlainInit(repoPath, false)
	if err != nil {
		_ = acfs.Host{}.RemoveAll(context.WithoutCancel(ctx), repoPath)
		return nil, fmt.Errorf("failed to initialize checkout: %w", err)
	}
	if _, createRemoteErr := repo.CreateRemote(&config.RemoteConfig{Name: "origin", URLs: []string{url}}); createRemoteErr != nil {
		_ = repo.Close()
		_ = acfs.Host{}.RemoveAll(context.WithoutCancel(ctx), repoPath)
		return nil, fmt.Errorf("failed to configure remote: %w", createRemoteErr)
	}
	if setReferenceErr := repo.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, plumbing.NewBranchReferenceName(branch))); setReferenceErr != nil {
		_ = repo.Close()
		_ = acfs.Host{}.RemoveAll(context.WithoutCancel(ctx), repoPath)
		return nil, fmt.Errorf("failed to select branch: %w", setReferenceErr)
	}
	return &WriteCheckout{RepoPath: repoPath, Branch: branch, url: url, repo: repo}, nil
}

func (c *Client) checkoutNewBranch(ctx context.Context, url, branch string, auth AuthConfig) (*WriteCheckout, error) {
	repoPath, err := c.Clone(ctx, url, "", auth, 0)
	if err != nil {
		return nil, err
	}
	repo, err := git.PlainOpen(repoPath)
	if err != nil {
		_ = acfs.Host{}.RemoveAll(context.WithoutCancel(ctx), repoPath)
		return nil, fmt.Errorf("failed to open checkout: %w", err)
	}
	worktree, err := repo.Worktree()
	if err != nil {
		_ = repo.Close()
		_ = acfs.Host{}.RemoveAll(context.WithoutCancel(ctx), repoPath)
		return nil, fmt.Errorf("failed to open worktree: %w", err)
	}
	if checkoutErr := worktree.Checkout(&git.CheckoutOptions{Branch: plumbing.NewBranchReferenceName(branch), Create: true}); checkoutErr != nil {
		_ = repo.Close()
		_ = acfs.Host{}.RemoveAll(context.WithoutCancel(ctx), repoPath)
		return nil, fmt.Errorf("failed to create branch %s: %w", branch, checkoutErr)
	}
	if resetErr := worktree.Reset(&git.ResetOptions{Mode: git.MixedReset}); resetErr != nil {
		_ = repo.Close()
		_ = acfs.Host{}.RemoveAll(context.WithoutCancel(ctx), repoPath)
		return nil, fmt.Errorf("failed to restore committed file modes: %w", resetErr)
	}
	head, err := repo.Head()
	if err != nil {
		_ = repo.Close()
		_ = acfs.Host{}.RemoveAll(context.WithoutCancel(ctx), repoPath)
		return nil, fmt.Errorf("failed to resolve checkout head: %w", err)
	}
	return &WriteCheckout{RepoPath: repoPath, Branch: branch, HeadCommit: head.Hash().String(), url: url, repo: repo}, nil
}

func (s commitSigner) Sign(_ context.Context, message io.Reader) ([]byte, error) {
	var signature bytes.Buffer
	if err := openpgp.ArmoredDetachSign(&signature, s.key, message, nil); err != nil {
		return nil, err
	}
	return signature.Bytes(), nil
}

func (c *Client) CommitAndPush(ctx context.Context, checkout *WriteCheckout, req CommitRequest, auth AuthConfig) (string, bool, error) {
	if checkout == nil || checkout.repo == nil {
		return "", false, errors.New("checkout is not prepared for writing")
	}
	worktree, err := checkout.repo.Worktree()
	if err != nil {
		return "", false, fmt.Errorf("failed to open worktree: %w", err)
	}
	if stageCommitFilesErr := stageCommitFiles(ctx, checkout, req); stageCommitFilesErr != nil {
		return "", false, stageCommitFilesErr
	}

	signature := &object.Signature{Name: req.AuthorName, Email: req.AuthorEmail, When: time.Now()}
	var signer git.Signer
	if req.SignKey != nil {
		signer = commitSigner{key: req.SignKey}
	}
	hash, err := worktree.Commit(req.Message, &git.CommitOptions{Author: signature, Committer: signature, Signer: signer})
	if err != nil {
		if errors.Is(err, git.ErrEmptyCommit) {
			if !checkout.BranchExists && checkout.HeadCommit != "" {
				if pushBranchErr := c.pushBranch(ctx, checkout, checkout.HeadCommit, auth); pushBranchErr != nil {
					return "", false, pushBranchErr
				}
				checkout.BranchExists = true
			}
			return checkout.HeadCommit, false, nil
		}
		return "", false, fmt.Errorf("failed to commit: %w", err)
	}
	if pushBranchErr := c.pushBranch(ctx, checkout, hash.String(), auth); pushBranchErr != nil {
		return "", false, pushBranchErr
	}
	checkout.HeadCommit = hash.String()
	checkout.BranchExists = true
	return hash.String(), true, nil
}

func stageCommitFiles(ctx context.Context, checkout *WriteCheckout, req CommitRequest) error {
	cfg, configErr := checkout.repo.Config()
	if configErr != nil {
		return fmt.Errorf("failed to read repository config: %w", configErr)
	}
	idx, indexErr := checkout.repo.Storer.Index()
	if indexErr != nil {
		return fmt.Errorf("failed to read index: %w", indexErr)
	}
	for _, file := range req.Files {
		if err := ValidatePath(checkout.RepoPath, file.Path); err != nil {
			return err
		}
		logical := path.Join("/", filepath.ToSlash(file.Path))
		if err := (acfs.Root{Path: checkout.RepoPath}).MkdirAll(ctx, path.Dir(logical), 0o755); err != nil {
			return fmt.Errorf("failed to create directory for %s: %w", file.Path, err)
		}
		mode := kit.Ternary(file.Executable, 0o755, os.FileMode(0o644))
		if _, err := (acfs.Root{Path: checkout.RepoPath}).WriteFrom(ctx, logical, bytes.NewReader(file.Content), acfs.WriteFromOptions{Size: int64(len(file.Content)), Mode: mode}); err != nil {
			return fmt.Errorf("failed to write %s: %w", file.Path, err)
		}
		blob := checkout.repo.Storer.NewEncodedObject()
		blob.SetType(plumbing.BlobObject)
		blobWriter, err := blob.Writer()
		if err != nil {
			return fmt.Errorf("failed to stage %s: %w", file.Path, err)
		}
		var content io.Writer = blobWriter
		if cfg.Core.AutoCRLF == "true" || cfg.Core.AutoCRLF == "input" {
			stat, statErr := convert.GetStat(bytes.NewReader(file.Content))
			if statErr != nil {
				return fmt.Errorf("failed to stage %s: %w", file.Path, statErr)
			}
			if !stat.IsBinary() {
				content = convert.NewLFWriter(blobWriter)
			}
		}
		if _, writeErr := content.Write(file.Content); writeErr != nil {
			return fmt.Errorf("failed to stage %s: %w", file.Path, writeErr)
		}
		if closeErr := blobWriter.Close(); closeErr != nil {
			return fmt.Errorf("failed to stage %s: %w", file.Path, closeErr)
		}
		hash, err := checkout.repo.Storer.SetEncodedObject(blob)
		if err != nil {
			return fmt.Errorf("failed to stage %s: %w", file.Path, err)
		}
		entry, err := idx.Entry(file.Path)
		if errors.Is(err, index.ErrEntryNotFound) {
			entry, err = idx.Add(file.Path)
		}
		if err != nil {
			return fmt.Errorf("failed to stage %s: %w", file.Path, err)
		}
		entry.Hash = hash
		entry.Size = uint32(len(file.Content))
		entry.Mode = kit.Ternary(file.Executable, filemode.Executable, filemode.Regular)
	}
	for _, removed := range req.Remove {
		if err := ValidatePath(checkout.RepoPath, removed); err != nil {
			return err
		}
		logical := path.Join("/", filepath.ToSlash(removed))
		if _, err := (acfs.Root{Path: checkout.RepoPath}).Stat(ctx, logical, acfs.StatOptions{}); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return fmt.Errorf("failed to inspect %s: %w", removed, err)
		}
		if _, err := idx.Remove(removed); err != nil {
			return fmt.Errorf("failed to remove %s: %w", removed, err)
		}
		if err := (acfs.Root{Path: checkout.RepoPath}).Remove(ctx, logical); err != nil {
			return fmt.Errorf("failed to remove %s: %w", removed, err)
		}
	}
	if setIndexErr := checkout.repo.Storer.SetIndex(idx); setIndexErr != nil {
		return fmt.Errorf("failed to write index: %w", setIndexErr)
	}
	return nil
}

func (c *Client) pushBranch(ctx context.Context, checkout *WriteCheckout, commit string, auth AuthConfig) error {
	options, err := c.clientOptions(ctx, auth, checkout.url)
	if err != nil {
		return err
	}
	refName := plumbing.NewBranchReferenceName(checkout.Branch)
	var lease *git.ForceWithLease
	if checkout.BranchExists {
		lease = &git.ForceWithLease{Hash: plumbing.NewHash(checkout.HeadCommit)}
	}
	pushOptions := &git.PushOptions{
		RemoteName:     "origin",
		RefSpecs:       []config.RefSpec{config.RefSpec(refName.String() + ":" + refName.String())},
		ClientOptions:  options,
		ForceWithLease: lease,
	}
	if pushContextErr := checkout.repo.PushContext(ctx, pushOptions); pushContextErr != nil && !errors.Is(pushContextErr, git.NoErrAlreadyUpToDate) {
		if isPushRejected(pushContextErr) {
			return fmt.Errorf("%s: %w", pushContextErr.Error(), ErrPushRejected)
		}
		return fmt.Errorf("failed to push: %w", pushContextErr)
	}

	remoteHead, exists, err := c.RemoteBranchHead(ctx, checkout.url, checkout.Branch, auth)
	if err != nil {
		return fmt.Errorf("failed to verify pushed commit: %w", err)
	}
	if !exists || remoteHead != commit {
		return fmt.Errorf("remote branch does not point at the pushed commit: %w", ErrPushRejected)
	}
	return nil
}

func isPushRejected(err error) bool {
	if errors.Is(err, git.ErrNonFastForwardUpdate) || errors.Is(err, git.ErrForceNeeded) {
		return true
	}
	message := err.Error()
	return strings.Contains(message, "non-fast-forward") || strings.Contains(message, "command error") || strings.Contains(message, "failed to update ref")
}

func (c *Client) RemoteBranchHead(ctx context.Context, url, branch string, auth AuthConfig) (string, bool, error) {
	refs, err := c.listRemoteReferences(ctx, url, auth)
	if err != nil {
		return "", false, kit.Ternary(errors.Is(err, transport.ErrEmptyRemoteRepository), nil, err)
	}
	refName := plumbing.NewBranchReferenceName(branch)
	for _, ref := range refs {
		if ref.Name() == refName {
			return ref.Hash().String(), true, nil
		}
	}
	return "", false, nil
}

func (c *Client) DirectoryHistory(ctx context.Context, repoPath, directory string, limit int) ([]HistoryEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	repo, err := git.PlainOpen(repoPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open repository: %w", err)
	}
	defer func() { _ = repo.Close() }()
	head, err := repo.Head()
	if err != nil {
		if errors.Is(err, plumbing.ErrReferenceNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to resolve head: %w", err)
	}
	prefix := directoryPrefix(directory)
	iter, err := repo.Log(&git.LogOptions{From: head.Hash()})
	if err != nil {
		return nil, fmt.Errorf("failed to read history: %w", err)
	}
	defer iter.Close()

	entries := make([]HistoryEntry, 0, max(limit, 0))
	var commit *object.Commit
	var directoryHash plumbing.Hash
	for {
		if errErr := ctx.Err(); errErr != nil {
			return nil, errErr
		}
		older, nextErr := iter.Next()
		if nextErr != nil && !errors.Is(nextErr, io.EOF) {
			return nil, fmt.Errorf("failed to iterate history: %w", nextErr)
		}
		var olderHash plumbing.Hash
		if nextErr == nil {
			var hashErr error
			olderHash, hashErr = directoryTreeHash(older, prefix)
			if hashErr != nil {
				return nil, hashErr
			}
		}
		if commit != nil && directoryHash != olderHash {
			changes, changesErr := commitChanges(ctx, commit, object.DefaultDiffTreeOptions)
			if changesErr != nil {
				return nil, changesErr
			}
			var files []string
			for _, change := range changes {
				if _, relative, ok := changePathInDirectory(change, prefix); ok {
					files = append(files, relative)
				}
			}
			entries = append(entries, historyEntry(commit, files))
			if limit > 0 && len(entries) >= limit {
				break
			}
		}
		if nextErr != nil {
			break
		}
		commit, directoryHash = older, olderHash
	}
	return entries, nil
}

func directoryTreeHash(commit *object.Commit, prefix string) (plumbing.Hash, error) {
	tree, err := commit.Tree()
	if err != nil {
		return plumbing.ZeroHash, fmt.Errorf("failed to load commit tree: %w", err)
	}
	if prefix == "" {
		return tree.Hash, nil
	}
	entry, err := tree.FindEntry(strings.TrimSuffix(prefix, "/"))
	if errors.Is(err, object.ErrEntryNotFound) || errors.Is(err, object.ErrDirectoryNotFound) {
		return plumbing.ZeroHash, nil
	}
	if err != nil {
		return plumbing.ZeroHash, fmt.Errorf("failed to find directory in commit tree: %w", err)
	}
	return kit.Ternary(entry.Mode == filemode.Dir, entry.Hash, plumbing.ZeroHash), nil
}

func (c *Client) CommitDiff(ctx context.Context, repoPath, commitHash, directory string) (HistoryEntry, []FileDiff, error) {
	if err := ctx.Err(); err != nil {
		return HistoryEntry{}, nil, err
	}
	if len(commitHash) < 7 || len(commitHash) > 64 || strings.ContainsFunc(commitHash, func(r rune) bool { return !strings.ContainsRune("0123456789abcdefABCDEF", r) }) {
		return HistoryEntry{}, nil, ErrInvalidCommit
	}
	repo, err := git.PlainOpen(repoPath)
	if err != nil {
		return HistoryEntry{}, nil, fmt.Errorf("failed to open repository: %w", err)
	}
	defer func() { _ = repo.Close() }()
	hash, err := repo.ResolveRevision(plumbing.Revision(commitHash))
	if err != nil {
		return HistoryEntry{}, nil, fmt.Errorf("commit not found: %w", err)
	}
	commit, err := repo.CommitObject(*hash)
	if err != nil {
		return HistoryEntry{}, nil, fmt.Errorf("commit not found: %w", err)
	}
	prefix := directoryPrefix(directory)
	// Files are listed rename-aware; each file's patch comes from the plain diff.
	listed, err := commitChanges(ctx, commit, object.DefaultDiffTreeOptions)
	if err != nil {
		return HistoryEntry{}, nil, err
	}
	plain, err := commitChanges(ctx, commit, nil)
	if err != nil {
		return HistoryEntry{}, nil, err
	}

	var files []string
	var diffs []FileDiff
	for _, change := range listed {
		name, relative, ok := changePathInDirectory(change, prefix)
		if !ok {
			continue
		}
		files = append(files, relative)
		single := ""
		if idx := slices.IndexFunc(plain, func(c *object.Change) bool { return c.From.Name == name || c.To.Name == name }); idx >= 0 {
			patch, patchErr := plain[idx].Patch()
			if patchErr != nil {
				return HistoryEntry{}, nil, fmt.Errorf("failed to build patch for %s: %w", name, patchErr)
			}
			single = patch.String()
		}
		diffs = append(diffs, FileDiff{Path: relative, Patch: single})
	}
	return historyEntry(commit, files), diffs, nil
}

func directoryPrefix(directory string) string {
	cleaned := strings.Trim(path.Clean(filepath.ToSlash(directory)), "/")
	return kit.Ternary(cleaned == "" || cleaned == ".", "", cleaned+"/")
}

func historyEntry(commit *object.Commit, files []string) HistoryEntry {
	slices.Sort(files)
	return HistoryEntry{
		Hash:    commit.Hash.String(),
		Author:  commit.Author.Name,
		Email:   commit.Author.Email,
		Message: strings.TrimSpace(commit.Message),
		Date:    commit.Author.When,
		Files:   files,
	}
}

func commitChanges(ctx context.Context, commit *object.Commit, opts *object.DiffTreeOptions) (object.Changes, error) {
	var parentTree *object.Tree
	if commit.NumParents() > 0 {
		parent, err := commit.Parent(0)
		if err != nil {
			return nil, fmt.Errorf("failed to load parent commit: %w", err)
		}
		parentTree, err = parent.Tree()
		if err != nil {
			return nil, fmt.Errorf("failed to load parent tree: %w", err)
		}
	}
	tree, err := commit.Tree()
	if err != nil {
		return nil, fmt.Errorf("failed to load commit tree: %w", err)
	}
	changes, err := object.DiffTreeWithOptions(ctx, parentTree, tree, opts)
	if err != nil {
		return nil, fmt.Errorf("failed to diff commit: %w", err)
	}
	return changes, nil
}

func changePathInDirectory(change *object.Change, prefix string) (string, string, bool) {
	for _, name := range []string{change.To.Name, change.From.Name} {
		if name == "" {
			continue
		}
		if relative, ok := strings.CutPrefix(name, prefix); ok {
			return name, relative, true
		}
	}
	return "", "", false
}
