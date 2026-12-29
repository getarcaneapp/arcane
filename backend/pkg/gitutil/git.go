package git

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/config"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/client"
	formatConfig "github.com/go-git/go-git/v6/plumbing/format/config"
	"github.com/go-git/go-git/v6/plumbing/transport"
	"github.com/go-git/go-git/v6/plumbing/transport/http"
	gitSSH "github.com/go-git/go-git/v6/plumbing/transport/ssh"
	gitKnownHosts "github.com/go-git/go-git/v6/plumbing/transport/ssh/knownhosts"
	"github.com/gofrs/flock"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/arcane/v3/pkg/logging"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/arcane/v3/pkg/workspace"
	"getarcane.dev/types/v3"
)

type (
	Client struct {
		workDir string
	}

	AuthConfig struct {
		AuthType               string
		Username               string
		Token                  string
		SSHKey                 string
		SSHKeyPassphrase       string
		CredentialHost         string
		SSHHostKeyVerification string // strict, accept_new, skip
	}

	BranchInfo struct {
		Name      string
		IsDefault bool
	}

	SyncFileInfo struct {
		RelativePath string
		Content      []byte
		Size         int64
		IsBinary     bool
		Executable   bool
	}

	DirectoryWalkOptions struct {
		Exclude       []string
		MaxFiles      int
		MaxTotalSize  int64
		MaxBinarySize int64
	}

	DirectoryWalkResult struct {
		Files           []SyncFileInfo
		TotalFiles      int
		TotalSize       int64
		SkippedBinaries int
	}

	sshAuth struct {
		client *Client
		signer ssh.Signer
		mode   string
	}

	preparedClone struct {
		url     string
		tmpDir  string
		options []client.Option
	}
)

const (
	binarySniffBytes     = 512
	minShortCommitHexLen = 4
	CloneScratchPrefix   = "gitops-"
	errUnsupportedURL    = "repository URL must use http(s)://, ssh://, git://, or git@host:path"

	SSHHostKeyVerificationStrict    = "strict"
	SSHHostKeyVerificationAcceptNew = "accept_new"
	SSHHostKeyVerificationSkip      = "skip" // Skip host key verification (insecure)
	defaultKnownHostsDataDir        = "/app/data"
	defaultKnownHostsPath           = "/app/data/.ssh/known_hosts"
)

var scpLikeURLPattern = regexp.MustCompile(`^[^@/]+@[^:/]+:`)

func normalizeURL(raw string) (string, error) {
	url := strings.TrimSpace(raw)
	if url == "" {
		return "", errors.New("repository URL is empty")
	}

	if scheme, _, found := strings.Cut(url, "://"); found {
		switch strings.ToLower(scheme) {
		case "http", "https", "ssh", "git":
			return url, nil
		default:
			return "", errors.New(errUnsupportedURL)
		}
	}

	if scpLikeURLPattern.MatchString(url) {
		return url, nil
	}

	if strings.HasPrefix(url, "/") || strings.HasPrefix(url, ".") || strings.HasPrefix(url, "~") {
		return "", errors.New(errUnsupportedURL)
	}

	return "https://" + url, nil
}

func NewClient(workDir string) *Client {
	return &Client{
		workDir: workDir,
	}
}

func (auth AuthConfig) ValidateTarget(rawURL string) error {
	if auth.CredentialHost == "" {
		return nil
	}
	normalized, err := normalizeURL(rawURL)
	if err != nil {
		return err
	}
	u, err := transport.ParseURL(normalized)
	if err != nil || !strings.EqualFold(u.Host, auth.CredentialHost) {
		return errors.New("repository host and port must match the saved credential")
	}
	switch auth.AuthType {
	case "http":
		if u.Scheme == "https" && u.User == nil {
			return nil
		}
	case "ssh":
		if _, hasPassword := u.User.Password(); u.Scheme == "ssh" && !hasPassword {
			return nil
		}
	}
	return errors.New("repository URL must match the credential protocol and contain no inline credentials")
}

func (auth AuthConfig) SSHSigner() (ssh.Signer, error) {
	if auth.SSHKeyPassphrase != "" {
		return ssh.ParsePrivateKeyWithPassphrase([]byte(auth.SSHKey), []byte(auth.SSHKeyPassphrase))
	}
	return ssh.ParsePrivateKey([]byte(auth.SSHKey))
}

func (c *Client) clientOptions(ctx context.Context, auth AuthConfig, rawURL string) ([]client.Option, error) {
	if err := auth.ValidateTarget(rawURL); err != nil {
		return nil, err
	}
	opts := []client.Option{
		client.WithLoader(transport.MapLoader{}), // No local file transport.
		client.WithDialer(func(dialCtx context.Context, network, address string) (net.Conn, error) {
			conn, err := (&net.Dialer{}).DialContext(dialCtx, network, address)
			if err != nil {
				return nil, err
			}
			// go-git cancels dialCtx after the SSH handshake, before the transfer.
			context.AfterFunc(ctx, func() { _ = conn.Close() })
			return conn, nil
		}),
		client.WithProxyEnvironment(), // go-git v6 ignores ALL_PROXY/NO_PROXY for SSH without this.
	}
	switch auth.AuthType {
	case "http":
		if auth.Token != "" {
			opts = append(opts, client.WithHTTPAuth(&http.BasicAuth{Username: auth.Username, Password: auth.Token}))
		}
	case "ssh":
		if auth.SSHKey == "" {
			return nil, errors.New("ssh key required for ssh authentication")
		}
		signer, err := auth.SSHSigner()
		if err != nil {
			return nil, fmt.Errorf("failed to create ssh auth: %w", err)
		}
		opts = append(opts, client.WithSSHAuth(sshAuth{client: c, signer: signer, mode: auth.SSHHostKeyVerification}))
	case "", "none":
	default:
		return nil, fmt.Errorf("unsupported authentication type %q", auth.AuthType)
	}
	return opts, nil
}

func (a sshAuth) ClientConfig(ctx context.Context, req *transport.Request) (*ssh.ClientConfig, error) {
	callback, err := a.client.getSSHHostKeyCallback(ctx, a.mode)
	if err != nil {
		return nil, fmt.Errorf("failed to configure SSH host key verification: %w", err)
	}
	// An empty list makes go-git consult the system known_hosts instead of Arcane's.
	algorithms := ssh.SupportedAlgorithms().HostKeys
	if a.mode != SSHHostKeyVerificationSkip {
		paths, pathErr := getKnownHostsPaths(a.client.workDir, os.Getenv, os.Stat, os.UserHomeDir)
		if pathErr != nil {
			return nil, fmt.Errorf("failed to configure SSH host key verification: %w", pathErr)
		}
		db, dbErr := gitKnownHosts.NewDB(paths...)
		if dbErr != nil {
			return nil, fmt.Errorf("failed to read known_hosts: %w", dbErr)
		}
		host := net.JoinHostPort(req.URL.Hostname(), cmp.Or(req.URL.Port(), strconv.Itoa(gitSSH.DefaultPort)))
		if saved := db.HostKeyAlgorithms(host); len(saved) > 0 {
			algorithms = saved
		}
	}
	return &ssh.ClientConfig{
		User:              cmp.Or(req.URL.User.Username(), gitSSH.DefaultUsername),
		Auth:              []ssh.AuthMethod{ssh.PublicKeys(a.signer)},
		HostKeyCallback:   callback,
		HostKeyAlgorithms: algorithms,
	}, nil
}

func (c *Client) getSSHHostKeyCallback(ctx context.Context, mode string) (ssh.HostKeyCallback, error) {
	if !slices.Contains([]string{"", SSHHostKeyVerificationStrict, SSHHostKeyVerificationAcceptNew, SSHHostKeyVerificationSkip}, mode) {
		return nil, fmt.Errorf("unsupported SSH host key verification %q", mode)
	}
	if mode == SSHHostKeyVerificationSkip {
		return ssh.InsecureIgnoreHostKey(), nil //nolint:gosec // User explicitly chose to skip verification
	}

	knownHostsPaths, pathErr := getKnownHostsPaths(
		c.workDir,
		os.Getenv,
		os.Stat,
		os.UserHomeDir,
	)
	if pathErr != nil {
		return nil, pathErr
	}
	if mode == SSHHostKeyVerificationStrict {
		return knownhosts.New(knownHostsPaths...)
	}

	knownHostsPath, absErr := filepath.Abs(knownHostsPaths[0])
	if absErr != nil {
		return nil, fmt.Errorf("failed to resolve known_hosts path: %w", absErr)
	}
	if mkdirErr := (acfs.Host{}).MkdirAll(ctx, filepath.Dir(knownHostsPath), 0o700); mkdirErr != nil {
		return nil, fmt.Errorf("failed to create known_hosts directory: %w", mkdirErr)
	}

	if _, statErr := (acfs.Host{}).Stat(ctx, knownHostsPath, acfs.StatOptions{FollowFinal: true}); errors.Is(statErr, fs.ErrNotExist) {
		file, openFileErr := acfs.Host{}.OpenFile(ctx, knownHostsPath, acfs.OpenOptions{
			Mode:   0o600,
			Write:  true,
			Create: true,
		})
		if openFileErr != nil {
			return nil, fmt.Errorf("failed to create known_hosts file: %w", openFileErr)
		}
		if closeErr := file.Close(); closeErr != nil {
			slog.WarnContext(ctx, "Failed to close known_hosts file", "path", knownHostsPath, "error", closeErr)
		}
	}

	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		// Re-read known_hosts each call for concurrent edits; unreadable trust fails closed.
		existingCallback, err := knownhosts.New(knownHostsPaths...)
		if err != nil {
			return fmt.Errorf("failed to read known_hosts: %w", err)
		}

		existingCallbackErr := existingCallback(hostname, remote, key)
		if existingCallbackErr == nil {
			return nil
		}
		if keyErr, ok := errors.AsType[*knownhosts.KeyError](existingCallbackErr); ok && len(keyErr.Want) > 0 {
			return fmt.Errorf("host key mismatch for %s (possible MITM attack): %w", hostname, existingCallbackErr)
		}

		// Unknown host: save it, logging persistence failures after the file closes and the lock releases.
		var saveErr error
		defer func() {
			if saveErr != nil {
				slog.WarnContext(ctx, "Failed to save host key", "hostname", hostname, "error", saveErr)
			}
		}()

		fileLock := flock.New(knownHostsPath)
		if lockErr := fileLock.Lock(); lockErr != nil {
			saveErr = fmt.Errorf("failed to acquire lock on known_hosts file: %w", lockErr)
			return nil
		}
		defer func() {
			if unlockErr := fileLock.Unlock(); unlockErr != nil && saveErr == nil {
				saveErr = fmt.Errorf("failed to release lock on known_hosts file: %w", unlockErr)
			}
		}()

		file, openErr := acfs.Host{}.OpenFile(ctx, knownHostsPath, acfs.OpenOptions{
			Mode:   0o600,
			Write:  true,
			Create: true,
			Append: true,
		})
		if openErr != nil {
			saveErr = fmt.Errorf("failed to open known_hosts file: %w", openErr)
			return nil
		}
		defer func() {
			if closeErr := file.Close(); closeErr != nil && saveErr == nil {
				saveErr = fmt.Errorf("failed to close known_hosts file: %w", closeErr)
			}
		}()
		line := knownhosts.Line([]string{hostname}, key)
		if _, writeErr := file.WriteString(line + "\n"); writeErr != nil {
			saveErr = fmt.Errorf("failed to write to known_hosts file: %w", writeErr)
		}
		return nil
	}, nil
}

func getKnownHostsPaths(
	workDir string,
	getenv func(string) string,
	stat func(string) (os.FileInfo, error),
	userHomeDir func() (string, error),
) ([]string, error) {
	if localPath := getenv("SSH_KNOWN_HOSTS"); localPath != "" {
		return []string{localPath}, nil
	}

	// Prefer Arcane's writable data directory, present in published images and PUID/PGID setups.
	if info, err := stat(defaultKnownHostsDataDir); err == nil && info.IsDir() {
		return []string{defaultKnownHostsPath}, nil
	}

	var homePath string
	homeExists := false
	homeDir, err := userHomeDir()
	if err == nil && homeDir != "" {
		homePath = filepath.Join(homeDir, ".ssh", "known_hosts")
		_, statErr := stat(homePath)
		switch {
		case statErr == nil:
			homeExists = true
		case errors.Is(statErr, fs.ErrNotExist):
		case workDir != "" && errors.Is(statErr, fs.ErrPermission):
			// Inaccessible home trust falls back to native storage.
		default:
			return nil, fmt.Errorf("failed to check existing known_hosts file %s: %w", homePath, statErr)
		}
	}

	if workDir == "" {
		if homePath != "" {
			return []string{homePath}, nil
		}
		// Last resort for environments without a resolvable home directory.
		return []string{filepath.Join(os.TempDir(), ".ssh", "known_hosts")}, nil
	}

	// Native storage keeps saved keys while honoring every readable trust file.
	workPath := filepath.Join(workDir, ".ssh", "known_hosts")
	_, workErr := stat(workPath)
	if workErr != nil && !errors.Is(workErr, fs.ErrNotExist) {
		return nil, fmt.Errorf("failed to check git known_hosts file %s: %w", workPath, workErr)
	}
	switch {
	case workErr == nil && homeExists:
		return []string{workPath, homePath}, nil
	case homeExists:
		return []string{homePath}, nil
	default:
		return []string{workPath}, nil
	}
}

// URLHasPassword reports whether the URL, in the form the client connects with, embeds a password.
func URLHasPassword(rawURL string) bool {
	normalized, err := normalizeURL(rawURL)
	if err != nil {
		// Unsupported schemes can still carry a password.
		normalized = rawURL
	}
	endpoint, err := transport.ParseURL(normalized)
	if err != nil {
		return false
	}
	password, _ := endpoint.User.Password()
	return password != ""
}

func RepositoryAttribute(rawURL string) attribute.KeyValue {
	endpoint, err := transport.ParseURL(rawURL)
	if err != nil {
		return attribute.String("arcane.git.repository", "")
	}
	endpoint.User, endpoint.RawQuery, endpoint.Fragment = nil, "", ""
	if i := strings.IndexAny(endpoint.Path, "?#"); i >= 0 {
		endpoint.Path = endpoint.Path[:i]
	}
	return attribute.String("arcane.git.repository", endpoint.String())
}

func (c *Client) prepareClone(ctx context.Context, rawURL string, auth AuthConfig, span trace.Span) (preparedClone, error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return preparedClone{}, ctxErr
	}

	url, err := normalizeURL(rawURL)
	if err != nil {
		return preparedClone{}, err
	}
	span.SetAttributes(RepositoryAttribute(url))
	options, err := c.clientOptions(ctx, auth, url)
	if err != nil {
		return preparedClone{}, err
	}

	workDir, err := filepath.Abs(cmp.Or(c.workDir, os.TempDir()))
	if err != nil {
		return preparedClone{}, fmt.Errorf("failed to resolve work dir: %w", err)
	}
	if err = (acfs.Host{}).MkdirAll(ctx, workDir, 0o755); err != nil {
		return preparedClone{}, fmt.Errorf("failed to create work dir: %w", err)
	}
	tmpDir, err := acfs.Host{}.MkdirTemp(ctx, workDir, CloneScratchPrefix+"*")
	if err != nil {
		return preparedClone{}, fmt.Errorf("failed to create temp dir: %w", err)
	}

	return preparedClone{
		url:     url,
		tmpDir:  tmpDir,
		options: options,
	}, nil
}

func (c *Client) Clone(ctx context.Context, url, branch string, auth AuthConfig, depth int) (repoPath string, err error) {
	ctx, span := otel.Tracer(logging.InstrumentationName).Start(ctx, "gitrepo.clone", trace.WithAttributes(
		attribute.String("arcane.git.branch", branch),
		attribute.Int("arcane.git.depth", depth),
	))
	defer func() { logging.EndSpan(span, err) }()

	ctx, cancel := timeouts.WithDefault(ctx, timeouts.DefaultGitOperation)
	defer cancel()

	prepared, err := c.prepareClone(ctx, url, auth, span)
	if err != nil {
		return "", err
	}

	clone := func(depth int) (*git.Repository, error) {
		return git.PlainCloneContext(ctx, prepared.tmpDir, &git.CloneOptions{
			URL:           prepared.url,
			ClientOptions: prepared.options,
			Depth:         depth,
			ReferenceName: kit.Ternary(branch != "", plumbing.NewBranchReferenceName(branch), plumbing.HEAD),
			SingleBranch:  branch != "",
			Tags:          kit.Ternary(depth == 1, git.TagFollowing, git.AllTags),
		})
	}
	repo, err := clone(depth)
	if depth > 0 && errors.Is(err, transport.ErrShallowNotSupported) {
		repo, err = clone(0)
	}
	if err != nil {
		_ = acfs.Host{}.RemoveAll(context.WithoutCancel(ctx), prepared.tmpDir)
		return "", fmt.Errorf("failed to clone repository: %w", err)
	}
	defer func() { _ = repo.Close() }()
	if head, headErr := repo.Head(); headErr == nil {
		span.SetAttributes(attribute.String("arcane.git.commit", head.Hash().String()))
	}

	return prepared.tmpDir, nil
}

func (c *Client) CloneRef(ctx context.Context, url, ref string, auth AuthConfig) (repoPath string, err error) {
	ref = strings.TrimSpace(ref)
	ctx, span := otel.Tracer(logging.InstrumentationName).Start(ctx, "gitrepo.clone_ref", trace.WithAttributes(
		attribute.String("arcane.git.ref", ref),
	))
	defer func() { logging.EndSpan(span, err) }()

	ctx, cancel := timeouts.WithDefault(ctx, timeouts.DefaultGitOperation)
	defer cancel()

	prepared, err := c.prepareClone(ctx, url, auth, span)
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_ = acfs.Host{}.RemoveAll(context.WithoutCancel(ctx), prepared.tmpDir)
		}
	}()

	var (
		repo        *git.Repository
		checkoutRef string
	)
	switch {
	case ref == "" || ref == string(plumbing.HEAD) || plumbing.IsHash(ref):
		repo, err = git.PlainCloneContext(ctx, prepared.tmpDir, &git.CloneOptions{
			URL:           prepared.url,
			ClientOptions: prepared.options,
		})
		if plumbing.IsHash(ref) {
			checkoutRef = strings.ToLower(ref)
		}
	case strings.HasPrefix(ref, "refs/"):
		repo, err = cloneSingleRef(ctx, prepared, plumbing.ReferenceName(ref))
	default:
		repo, err = cloneSingleRef(ctx, prepared, plumbing.NewBranchReferenceName(ref))
		if errors.Is(err, git.ErrRemoteRefNotFound) {
			repo, err = cloneSingleRef(ctx, prepared, plumbing.NewTagReferenceName(ref))
		}
		if errors.Is(err, git.ErrRemoteRefNotFound) {
			if IsHexPrefix(ref) {
				if err = (acfs.Host{}).RemoveAll(ctx, prepared.tmpDir); err == nil {
					repo, err = git.PlainCloneContext(ctx, prepared.tmpDir, &git.CloneOptions{
						URL:           prepared.url,
						ClientOptions: prepared.options,
					})
					checkoutRef = strings.ToLower(ref)
				}
			} else {
				err = fmt.Errorf("remote ref %q not found: %w", ref, plumbing.ErrReferenceNotFound)
			}
		}
	}
	if err != nil {
		return "", fmt.Errorf("failed to clone repository: %w", err)
	}
	defer func() { _ = repo.Close() }()
	if checkoutRef != "" {
		if err = checkoutRevision(ctx, repo, prepared.options, checkoutRef); err != nil {
			return "", fmt.Errorf("failed to clone repository: %w", err)
		}
	}
	if head, headErr := repo.Head(); headErr == nil {
		span.SetAttributes(attribute.String("arcane.git.commit", head.Hash().String()))
	}

	return prepared.tmpDir, nil
}

func cloneSingleRef(ctx context.Context, prepared preparedClone, refName plumbing.ReferenceName) (*git.Repository, error) {
	if !refName.IsSafe() {
		return nil, fmt.Errorf("invalid reference name %q", refName)
	}
	if err := (acfs.Host{}).RemoveAll(ctx, prepared.tmpDir); err != nil {
		return nil, fmt.Errorf("failed to reset temp dir: %w", err)
	}
	if refName.IsBranch() || refName.IsTag() {
		return git.PlainCloneContext(ctx, prepared.tmpDir, &git.CloneOptions{
			URL:           prepared.url,
			ClientOptions: prepared.options,
			ReferenceName: refName,
			SingleBranch:  true,
			Tags:          kit.Ternary(refName.IsTag(), git.NoTags, git.AllTags),
		})
	}

	repo, err := git.PlainInit(prepared.tmpDir, false)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize repository: %w", err)
	}
	if _, createErr := repo.CreateRemote(&config.RemoteConfig{
		Name: git.DefaultRemoteName,
		URLs: []string{prepared.url},
	}); createErr != nil {
		_ = repo.Close()
		return nil, fmt.Errorf("failed to configure remote: %w", createErr)
	}
	refSpec := config.RefSpec(fmt.Sprintf("+%s:%s", refName, refName))
	if fetchErr := repo.FetchContext(ctx, &git.FetchOptions{
		RemoteName:    git.DefaultRemoteName,
		ClientOptions: prepared.options,
		RefSpecs:      []config.RefSpec{refSpec},
	}); fetchErr != nil && !errors.Is(fetchErr, git.NoErrAlreadyUpToDate) {
		_ = repo.Close()
		return nil, fetchErr
	}
	if checkoutErr := checkoutRevision(ctx, repo, prepared.options, string(refName)); checkoutErr != nil {
		_ = repo.Close()
		return nil, checkoutErr
	}
	return repo, nil
}

func checkoutRevision(ctx context.Context, repo *git.Repository, options []client.Option, rev string) error {
	hash, err := repo.ResolveRevision(plumbing.Revision(rev))
	if errors.Is(err, plumbing.ErrReferenceNotFound) && plumbing.IsHash(rev) {
		// Retry exact hash fetch for commits not reachable from advertised branches or tags.
		refSpec := config.RefSpec(fmt.Sprintf("+%s:refs/remotes/%s/%s", rev, git.DefaultRemoteName, rev))
		fetchErr := repo.FetchContext(ctx, &git.FetchOptions{
			RemoteName:    git.DefaultRemoteName,
			ClientOptions: options,
			RefSpecs:      []config.RefSpec{refSpec},
		})
		if fetchErr != nil && !errors.Is(fetchErr, git.NoErrAlreadyUpToDate) {
			return fmt.Errorf("failed to fetch ref %q: %w", rev, fetchErr)
		}
		hash, err = repo.ResolveRevision(plumbing.Revision(rev))
	}
	if err != nil {
		return fmt.Errorf("failed to resolve ref %q: %w", rev, err)
	}
	worktree, err := repo.Worktree()
	if err != nil {
		return fmt.Errorf("failed to open repository worktree: %w", err)
	}
	if err = worktree.Checkout(&git.CheckoutOptions{Hash: *hash, Force: true}); err != nil {
		return fmt.Errorf("failed to checkout ref %q: %w", rev, err)
	}
	return nil
}

func IsHexPrefix(ref string) bool {
	if len(ref) < minShortCommitHexLen || len(ref) >= formatConfig.SHA256HexSize {
		return false
	}
	for i := range len(ref) {
		c := ref[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

func (c *Client) GetCurrentCommit(ctx context.Context, repoPath string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	repo, err := git.PlainOpen(repoPath)
	if err != nil {
		return "", fmt.Errorf("failed to open repository: %w", err)
	}

	defer func() { _ = repo.Close() }()
	ref, err := repo.Head()
	if err != nil {
		return "", fmt.Errorf("failed to get HEAD: %w", err)
	}

	return ref.Hash().String(), nil
}

func (c *Client) ListBranches(ctx context.Context, url string, auth AuthConfig) ([]BranchInfo, error) {
	refs, err := c.listRemoteReferences(ctx, url, auth)
	if err != nil {
		return nil, err
	}

	// HEAD is a symbolic reference to the default branch.
	var defaultBranch string
	if i := slices.IndexFunc(refs, func(ref *plumbing.Reference) bool { return ref.Name().String() == "HEAD" }); i >= 0 && refs[i].Target().IsBranch() {
		defaultBranch = refs[i].Target().Short()
	}

	var branches []BranchInfo
	seen := make(map[string]bool)
	for _, ref := range refs {
		branchName := ref.Name().Short()
		if !ref.Name().IsBranch() || seen[branchName] {
			continue
		}
		seen[branchName] = true
		branches = append(branches, BranchInfo{Name: branchName, IsDefault: branchName == defaultBranch})
	}

	slices.SortFunc(branches, func(a, b BranchInfo) int {
		if a.IsDefault != b.IsDefault {
			return kit.Ternary(a.IsDefault, -1, 1)
		}
		return strings.Compare(a.Name, b.Name)
	})
	return branches, nil
}

func (c *Client) ProbeRemote(ctx context.Context, url string, auth AuthConfig) error {
	_, err := c.listRemoteReferences(ctx, url, auth)
	return err
}

func (c *Client) RemoteRefHead(ctx context.Context, url, ref string, auth AuthConfig) (sha string, found bool, err error) {
	ref = strings.TrimSpace(ref)
	if plumbing.IsHash(ref) {
		return strings.ToLower(ref), true, nil
	}
	refs, err := c.listRemoteReferences(ctx, url, auth)
	if err != nil {
		return "", false, kit.Ternary(errors.Is(err, transport.ErrEmptyRemoteRepository), nil, err)
	}
	byName := make(map[plumbing.ReferenceName]*plumbing.Reference, len(refs))
	for _, remoteRef := range refs {
		byName[remoteRef.Name()] = remoteRef
	}
	var candidates []plumbing.ReferenceName
	switch {
	case ref == "" || ref == string(plumbing.HEAD):
		candidates = []plumbing.ReferenceName{plumbing.HEAD}
	case strings.HasPrefix(ref, "refs/"):
		candidates = []plumbing.ReferenceName{plumbing.ReferenceName(ref)}
	default:
		candidates = []plumbing.ReferenceName{plumbing.NewBranchReferenceName(ref), plumbing.NewTagReferenceName(ref)}
	}
	for _, name := range candidates {
		if peeled, ok := byName[name+"^{}"]; ok {
			return peeled.Hash().String(), true, nil
		}
		resolved, ok := byName[name]
		if ok && resolved.Type() == plumbing.SymbolicReference {
			resolved, ok = byName[resolved.Target()]
		}
		if ok {
			return resolved.Hash().String(), true, nil
		}
	}
	return "", false, nil
}

func (c *Client) listRemoteReferences(ctx context.Context, url string, auth AuthConfig) (refs []*plumbing.Reference, err error) {
	ctx, span := otel.Tracer(logging.InstrumentationName).Start(ctx, "gitrepo.list_remote")
	defer func() { logging.EndSpan(span, err) }()

	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	url, err = normalizeURL(url)
	if err != nil {
		return nil, err
	}
	span.SetAttributes(RepositoryAttribute(url))
	listCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	options, err := c.clientOptions(listCtx, auth, url)
	if err != nil {
		return nil, err
	}

	rem := git.NewRemote(nil, &config.RemoteConfig{Name: "origin", URLs: []string{url}})
	refs, err = rem.ListContext(listCtx, &git.ListOptions{ClientOptions: options, PeelingOption: git.AppendPeeled})
	if err != nil {
		return nil, fmt.Errorf("failed to list remote references: %w", err)
	}
	span.SetAttributes(attribute.Int("arcane.result.count", len(refs)))
	return refs, nil
}

func ValidatePath(repoPath, requestedPath string) error {
	cleanRepoPath := filepath.Clean(repoPath)
	cleanRequestedPath := filepath.Clean(filepath.Join(repoPath, requestedPath))

	rel, err := filepath.Rel(cleanRepoPath, cleanRequestedPath)
	if err != nil {
		return fmt.Errorf("invalid path: %w", err)
	}
	if !filepath.IsLocal(rel) {
		return errors.New("path traversal attempt detected")
	}

	return nil
}

func (c *Client) BrowseTree(ctx context.Context, repoPath, targetPath string) ([]types.FileTreeNode, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	logicalPath := path.Join("/", filepath.ToSlash(targetPath))
	entry, err := acfs.Root{Path: repoPath}.Stat(ctx, logicalPath, acfs.StatOptions{FollowFinal: true})
	if err != nil {
		return nil, fmt.Errorf("path not found: %w", err)
	}
	if !entry.IsDirectory {
		return nil, errors.New("path is not a directory")
	}

	entries, err := acfs.Root{Path: repoPath}.List(ctx, logicalPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read directory: %w", err)
	}

	var nodes []types.FileTreeNode
	for _, child := range entries {
		if errErr := ctx.Err(); errErr != nil {
			return nil, errErr
		}
		if child.Name == ".git" {
			continue
		}

		nodeType := kit.Ternary(child.IsDirectory, types.FileTreeNodeTypeDirectory, types.FileTreeNodeTypeFile)

		nodes = append(nodes, types.FileTreeNode{
			Name: child.Name,
			Path: filepath.Join(targetPath, child.Name),
			Type: nodeType,
			Size: child.Size,
		})
	}

	return nodes, nil
}

func (c *Client) Discard(ctx context.Context, repoPath string) {
	if err := (acfs.Host{}).RemoveAll(context.WithoutCancel(ctx), repoPath); err != nil {
		slog.WarnContext(ctx, "Failed to cleanup repository", "path", repoPath, "error", err)
	}
}

func (c *Client) PurgeScratchDirs(ctx context.Context, maxAge time.Duration) (int, error) {
	root, err := filepath.Abs(cmp.Or(c.workDir, os.TempDir()))
	if err != nil {
		return 0, fmt.Errorf("failed to resolve git work dir: %w", err)
	}

	entries, err := acfs.Host{}.List(ctx, root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
		return 0, fmt.Errorf("failed to read git work dir %s: %w", root, err)
	}

	removed := 0
	for _, entry := range entries {
		if errErr := ctx.Err(); errErr != nil {
			return removed, errErr
		}
		if !entry.IsDirectory || !strings.HasPrefix(entry.Name, CloneScratchPrefix) {
			continue
		}
		if maxAge > 0 && time.Since(entry.ModTime) < maxAge {
			continue
		}
		if rmErr := (acfs.Host{}).RemoveAll(ctx, entry.Path); rmErr != nil {
			slog.WarnContext(ctx, "Failed to remove git clone scratch dir", "path", entry.Path, "error", rmErr)
			continue
		}
		removed++
	}
	return removed, nil
}

func (c *Client) TestConnection(ctx context.Context, url, branch string, auth AuthConfig) error {
	tmpDir, err := c.Clone(ctx, url, branch, auth, 1)
	if err != nil {
		return err
	}
	c.Discard(ctx, tmpDir)
	return nil
}

func (c *Client) FileExists(ctx context.Context, repoPath, filePath string) bool {
	if err := ctx.Err(); err != nil {
		return false
	}
	exists, err := acfs.Root{Path: repoPath}.Exists(ctx, path.Join("/", filepath.ToSlash(filePath)))
	return err == nil && exists
}

func (c *Client) ReadFile(ctx context.Context, repoPath, filePath string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	content, err := acfs.Root{Path: repoPath}.ReadFile(ctx, path.Join("/", filepath.ToSlash(filePath)))
	if err != nil {
		return "", fmt.Errorf("failed to read file: %w", err)
	}
	return string(content), nil
}

func (c *Client) WalkDirectory(ctx context.Context, repoPath, composePath string, opts DirectoryWalkOptions) (*DirectoryWalkResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if err := ValidatePath(repoPath, composePath); err != nil {
		return nil, fmt.Errorf("invalid compose path: %w", err)
	}

	syncDir := filepath.Dir(filepath.Join(repoPath, composePath))

	result := &DirectoryWalkResult{
		Files: make([]SyncFileInfo, 0),
	}
	_, err := acfs.Root{Path: syncDir}.Walk(
		ctx,
		"/",
		acfs.WalkOptions{},
		func(entry acfs.Entry) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if entry.IsSymlink {
				return nil
			}
			if entry.IsDirectory {
				if entry.Name == ".git" {
					return fs.SkipDir
				}
				return nil
			}

			relativePath := strings.TrimPrefix(entry.Path, "/")
			if slices.Contains(opts.Exclude, relativePath) {
				return nil
			}
			if opts.MaxFiles > 0 && result.TotalFiles >= opts.MaxFiles {
				return fmt.Errorf("file count limit exceeded (max %d files)", opts.MaxFiles)
			}

			if opts.MaxBinarySize > 0 && entry.Size > opts.MaxBinarySize {
				reader, _, openErr := acfs.Root{Path: syncDir}.OpenRead(ctx, entry.Path, binarySniffBytes)
				if openErr != nil {
					return fmt.Errorf("failed to inspect file %s: %w", relativePath, openErr)
				}
				buf := make([]byte, binarySniffBytes)
				n, readErr := reader.Read(buf)
				closeErr := reader.Close()
				if readErr != nil && !errors.Is(readErr, io.EOF) {
					return fmt.Errorf("failed to inspect file %s: %w", relativePath, errors.Join(readErr, closeErr))
				}
				if closeErr != nil {
					return fmt.Errorf("failed to close file %s after inspection: %w", relativePath, closeErr)
				}
				if slices.Contains(buf[:n], 0) {
					result.SkippedBinaries++
					return nil
				}
			}

			content, readErr := acfs.Root{Path: syncDir}.ReadFile(ctx, entry.Path)
			if readErr != nil {
				return fmt.Errorf("failed to read file %s: %w", relativePath, readErr)
			}

			fileSize := int64(len(content))
			isBinary := !workspace.IsTextContent(content)
			if isBinary && opts.MaxBinarySize > 0 && fileSize > opts.MaxBinarySize {
				result.SkippedBinaries++
				return nil
			}
			if opts.MaxTotalSize > 0 && result.TotalSize+fileSize > opts.MaxTotalSize {
				return fmt.Errorf("total size limit exceeded (max %d bytes)", opts.MaxTotalSize)
			}

			result.Files = append(result.Files, SyncFileInfo{
				RelativePath: relativePath,
				Content:      content,
				Size:         fileSize,
				IsBinary:     isBinary,
				Executable:   os.FileMode(entry.UnixMode)&0o111 != 0,
			})
			result.TotalFiles++
			result.TotalSize += fileSize
			return nil
		},
	)
	switch {
	case err != nil:
		return nil, err
	case len(result.Files) == 0:
		return nil, errors.New("no files found in sync directory (directory may be empty or all files were skipped)")
	}

	return result, nil
}
