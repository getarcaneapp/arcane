package remotestore

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type sftpStore struct {
	ctx     context.Context
	config  *ssh.ClientConfig
	client  *sftp.Client
	closed  chan struct{}
	address string
	root    string
	hostKey string
	mu      sync.Mutex
}

const (
	sftpReadBuffer    = 1 << 20
	sftpPartialSuffix = ".partial"
)

var errHostKeyChanged = errors.New("the SFTP server's host key does not match the saved one; if the server's key was replaced, clear the host key on the destination and save it again")

func openSFTP(ctx context.Context, options Options) (*sftpStore, error) {
	if options.HostKey == "" && !options.TrustHostKey {
		return nil, errors.New("the SFTP server's host key is not saved; edit the destination and save it again")
	}
	auth := []ssh.AuthMethod{
		ssh.Password(options.Secret),
		ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
			answers := make([]string, len(questions))
			for i := range answers {
				answers[i] = options.Secret
			}
			return answers, nil
		}),
	}
	if strings.Contains(options.Secret, "PRIVATE KEY-----") {
		signer, err := ssh.ParsePrivateKey([]byte(options.Secret))
		if err != nil {
			return nil, fmt.Errorf("read the SFTP private key: %w", err)
		}
		auth = []ssh.AuthMethod{ssh.PublicKeys(signer)}
	}
	address := options.Endpoint
	if _, _, err := net.SplitHostPort(address); err != nil {
		address = net.JoinHostPort(strings.Trim(address, "[]"), "22")
	}
	store := &sftpStore{ctx: ctx, address: address, root: options.Root, hostKey: options.HostKey}
	algorithms := ssh.SupportedAlgorithms().HostKeys
	if options.HostKey != "" {
		key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(options.HostKey))
		if err != nil {
			return nil, fmt.Errorf("read the SFTP host key: %w", err)
		}
		preferred := []string{key.Type()}
		if key.Type() == ssh.KeyAlgoRSA {
			preferred = []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
		}
		algorithms = append(preferred, algorithms...)
	}
	store.config = &ssh.ClientConfig{
		User:              options.User,
		Auth:              auth,
		HostKeyCallback:   store.verifyHostKey,
		HostKeyAlgorithms: algorithms,
	}
	if _, err := store.connect(ctx); err != nil {
		return nil, err
	}
	return store, nil
}

func (s *sftpStore) verifyHostKey(_ string, _ net.Addr, key ssh.PublicKey) error {
	if s.hostKey == "" {
		s.hostKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
		return nil
	}
	saved, _, _, _, err := ssh.ParseAuthorizedKey([]byte(s.hostKey))
	if err != nil {
		return err
	}
	if !bytes.Equal(saved.Marshal(), key.Marshal()) {
		return errHostKeyChanged
	}
	return nil
}

func (s *sftpStore) connect(ctx context.Context) (*sftp.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client != nil {
		select {
		case <-s.closed:
		default:
			return s.client, nil
		}
	}
	connection, err := (&net.Dialer{Timeout: connectTimeout}).DialContext(ctx, "tcp", s.address)
	if err != nil {
		return nil, fmt.Errorf("connect to the SFTP server: %w", err)
	}
	release := context.AfterFunc(s.ctx, func() { _ = connection.Close() })
	_ = connection.SetDeadline(time.Now().Add(connectTimeout))
	session, channels, requests, err := ssh.NewClientConn(connection, s.address, s.config)
	if err != nil {
		release()
		_ = connection.Close()
		if errors.Is(err, errHostKeyChanged) {
			return nil, errHostKeyChanged
		}
		return nil, fmt.Errorf("sign in to the SFTP server; check the username and the password or private key: %w", err)
	}
	client, err := sftp.NewClient(ssh.NewClient(session, channels, requests), sftp.UseConcurrentWrites(true))
	if err != nil {
		release()
		_ = session.Close()
		return nil, fmt.Errorf("start SFTP on the server: %w", err)
	}
	_ = connection.SetDeadline(time.Time{})
	closed := make(chan struct{})
	go func() {
		_ = client.Wait()
		release()
		_ = session.Close()
		close(closed)
	}()
	s.client, s.closed = client, closed
	return client, nil
}

func (s *sftpStore) List(ctx context.Context, directory string) ([]Entry, error) {
	client, err := s.connect(ctx)
	if err != nil {
		return nil, err
	}
	files, err := client.ReadDirContext(ctx, path.Join(s.root, directory))
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(files))
	for _, file := range files {
		entries = append(entries, Entry{Name: file.Name(), Size: file.Size(), IsDirectory: file.IsDir()})
	}
	return entries, nil
}

func (s *sftpStore) Exists(ctx context.Context, name string) (bool, error) {
	client, err := s.connect(ctx)
	if err != nil {
		return false, err
	}
	_, err = client.Stat(path.Join(s.root, name))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (s *sftpStore) Read(ctx context.Context, name, byteRange string) (io.ReadCloser, error) {
	client, err := s.connect(ctx)
	if err != nil {
		return nil, err
	}
	file, err := client.Open(path.Join(s.root, name))
	if err != nil {
		return nil, err
	}
	if byteRange == "" {
		return file, nil
	}
	var first, last int64
	if _, err = fmt.Sscanf(byteRange, "bytes=%d-%d", &first, &last); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("read the byte range %q: %w", byteRange, err)
	}
	return struct {
		io.Reader
		io.Closer
	}{
		Reader: bufio.NewReaderSize(io.NewSectionReader(file, first, last-first+1), sftpReadBuffer),
		Closer: file,
	}, nil
}

func (s *sftpStore) Write(ctx context.Context, name string, content io.Reader) error {
	client, err := s.connect(ctx)
	if err != nil {
		return err
	}
	target := path.Join(s.root, name)
	if err = client.MkdirAll(path.Dir(target)); err != nil {
		return fmt.Errorf("create the folder %s: %w", path.Dir(target), err)
	}
	file, err := client.Create(target + sftpPartialSuffix)
	if err != nil {
		return fmt.Errorf("create %s: %w", target, err)
	}
	_, copyErr := file.ReadFrom(content)
	if err = errors.Join(copyErr, file.Close()); err == nil {
		rename := client.PosixRename
		if _, atomic := client.HasExtension("posix-rename@openssh.com"); !atomic {
			rename = client.Rename
		}
		err = rename(target+sftpPartialSuffix, target)
	}
	if err != nil {
		_ = client.Remove(target + sftpPartialSuffix)
		return fmt.Errorf("write %s: %w", target, err)
	}
	return nil
}

func (s *sftpStore) Remove(ctx context.Context, name string) error {
	client, err := s.connect(ctx)
	if err != nil {
		return err
	}
	return client.Remove(path.Join(s.root, name))
}

func (s *sftpStore) HostKey() string {
	return s.hostKey
}

func (s *sftpStore) Close() error {
	return s.client.Close()
}
