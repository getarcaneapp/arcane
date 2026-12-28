package remotestore

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync/atomic"

	"golang.org/x/sync/errgroup"

	kit "kit.getarcane.app"
)

type (
	repositoryServer struct {
		store    Store
		failure  atomic.Pointer[error]
		password string
	}

	repositoryFile struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	}
)

const (
	repositoryUser        = "arcane"
	repositoryData        = "data"
	repositoryListingType = "application/vnd.x.restic.rest.v2"
	repositoryListers     = 8
)

func Serve(ctx context.Context, store Store, address string) (string, func() error, error) {
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", net.JoinHostPort(address, "0"))
	if err != nil {
		return "", nil, fmt.Errorf("open the backup destination to Rustic: %w", err)
	}
	repository := &repositoryServer{store: store, password: rand.Text()}
	server := &http.Server{Handler: repository, ReadHeaderTimeout: connectTimeout}
	go func() {
		if serveErr := server.Serve(listener); !errors.Is(serveErr, http.ErrServerClosed) {
			slog.WarnContext(ctx, "the backup destination server stopped", "error", serveErr)
		}
	}()
	location := url.URL{
		Scheme: "http",
		User:   url.UserPassword(repositoryUser, repository.password),
		Host:   listener.Addr().String(),
		Path:   "/",
	}
	return location.String(), func() error {
		_ = server.Close()
		return kit.FromPtr(repository.failure.Load())
	}, nil
}

func (s *repositoryServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	user, password, _ := r.BasicAuth()
	if user != repositoryUser || subtle.ConstantTimeCompare([]byte(password), []byte(s.password)) != 1 {
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		return
	}
	name := strings.Trim(r.URL.Path, "/")
	if id, isData := strings.CutPrefix(name, repositoryData+"/"); isData && len(id) > 2 {
		name = path.Join(repositoryData, id[:2], id)
	}
	err := s.serve(w, r, name)
	switch {
	case err == nil:
	case r.Method != http.MethodPost && errors.Is(err, fs.ErrNotExist):
		http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
	default:
		slog.WarnContext(r.Context(), "backup destination request failed", "method", r.Method, "file", name, "error", err)
		s.failure.Store(&err)
		panic(http.ErrAbortHandler)
	}
}

func (s *repositoryServer) serve(w http.ResponseWriter, r *http.Request, name string) error {
	switch {
	case r.Method == http.MethodPost && name == "":
		return nil
	case r.Method == http.MethodPost:
		return s.store.Write(r.Context(), name, r.Body)
	case r.Method == http.MethodDelete:
		return s.store.Remove(r.Context(), name)
	case r.Method == http.MethodHead:
		exists, err := s.store.Exists(r.Context(), name)
		if err == nil && !exists {
			return fs.ErrNotExist
		}
		return err
	case strings.HasSuffix(r.URL.Path, "/"):
		files, err := s.list(r.Context(), name)
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", repositoryListingType)
		return json.MarshalWrite(w, files)
	}
	byteRange := r.Header.Get("Range")
	content, err := s.store.Read(r.Context(), name, byteRange)
	if err != nil {
		return err
	}
	defer func() { _ = content.Close() }()
	if byteRange != "" {
		w.WriteHeader(http.StatusPartialContent)
	}
	_, err = io.Copy(w, content)
	return err
}

func (s *repositoryServer) list(ctx context.Context, directory string) ([]repositoryFile, error) {
	entries, err := s.store.List(ctx, directory)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	nested := make([][]Entry, len(entries))
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(repositoryListers)
	for index, entry := range entries {
		if !entry.IsDirectory {
			nested[index] = []Entry{entry}
			continue
		}
		group.Go(func() error {
			var listErr error
			nested[index], listErr = s.store.List(groupCtx, path.Join(directory, entry.Name))
			return listErr
		})
	}
	if waitErr := group.Wait(); waitErr != nil {
		return nil, waitErr
	}
	var files []repositoryFile
	for _, entry := range slices.Concat(nested...) {
		files = append(files, repositoryFile{Name: entry.Name, Size: entry.Size})
	}
	return files, nil
}
