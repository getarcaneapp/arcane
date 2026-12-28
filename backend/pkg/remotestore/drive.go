package remotestore

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/endpoints"

	"getarcane.dev/types/v3"
)

type (
	googleDriveStore struct {
		client *http.Client
		ids    map[string][]string
		root   string
		mu     sync.Mutex
	}

	googleDriveSecret struct {
		ClientSecret string `json:"clientSecret"`
		RefreshToken string `json:"refreshToken"`
		Account      string `json:"account"`
	}

	googleDriveFile struct {
		ID       string   `json:"id,omitempty"`
		Name     string   `json:"name,omitempty"`
		MimeType string   `json:"mimeType,omitempty"`
		Parents  []string `json:"parents,omitempty"`
		Size     int64    `json:"size,omitempty,string"`
	}

	googleDriveError struct {
		Error struct {
			Message string `json:"message"`
			Errors  []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
		} `json:"error"`
	}
)

const (
	googleDriveFiles       = "https://www.googleapis.com/drive/v3/files"
	googleDriveUploads     = "https://www.googleapis.com/upload/drive/v3/files"
	googleDriveAccount     = "https://www.googleapis.com/drive/v3/about?fields=user(permissionId)"
	googleDriveScope       = "https://www.googleapis.com/auth/drive.file"
	googleDriveFolder      = "application/vnd.google-apps.folder"
	googleDriveAttempts    = 5
	googleDriveChunk       = 8 << 20
	googleDriveWait        = 20 * time.Second
	googleDrivePollSeconds = 5
)

var (
	googleDriveRateLimits = []string{"rateLimitExceeded", "userRateLimitExceeded"}
	googleDriveQuoter     = strings.NewReplacer(`\`, `\\`, `'`, `\'`)
)

func AuthorizeGoogleDrive(ctx context.Context, request types.RemoteDestinationAuthorizationRequest) (types.RemoteDestinationAuthorization, error) {
	client := oauth2.Config{
		ClientID:     strings.TrimSpace(request.AccessKeyID),
		ClientSecret: strings.TrimSpace(request.SecretAccessKey),
		Endpoint:     endpoints.Google,
		Scopes:       []string{googleDriveScope},
	}
	waitCtx, cancel := context.WithTimeout(ctx, googleDriveWait)
	defer cancel()
	if request.DeviceCode == "" {
		device, err := client.DeviceAuth(waitCtx)
		if err != nil {
			return types.RemoteDestinationAuthorization{}, fmt.Errorf("failed to start the Google Drive sign-in: %w", err)
		}
		return types.RemoteDestinationAuthorization{
			DeviceCode:      device.DeviceCode,
			UserCode:        device.UserCode,
			VerificationURL: device.VerificationURI,
		}, nil
	}
	token, err := client.DeviceAccessToken(waitCtx, &oauth2.DeviceAuthResponse{DeviceCode: request.DeviceCode, Interval: googleDrivePollSeconds})
	if errors.Is(err, context.DeadlineExceeded) {
		return types.RemoteDestinationAuthorization{DeviceCode: request.DeviceCode}, nil
	}
	if err != nil {
		return types.RemoteDestinationAuthorization{}, fmt.Errorf("failed to finish the Google Drive sign-in: %w", err)
	}
	account, err := googleDriveAccountID(ctx, client.Client(ctx, token))
	if err != nil {
		return types.RemoteDestinationAuthorization{}, err
	}
	secret, err := json.Marshal(googleDriveSecret{ClientSecret: client.ClientSecret, RefreshToken: token.RefreshToken, Account: account})
	if err != nil {
		return types.RemoteDestinationAuthorization{}, fmt.Errorf("failed to encode the Google Drive access: %w", err)
	}
	return types.RemoteDestinationAuthorization{SecretAccessKey: string(secret)}, nil
}

func googleDriveAccountID(ctx context.Context, client *http.Client) (string, error) {
	store := googleDriveStore{client: client}
	response, err := store.send(ctx, http.MethodGet, googleDriveAccount, nil, nil)
	if err != nil {
		return "", fmt.Errorf("read the Google Drive account; check that the Google Drive API is enabled: %w", err)
	}
	var about struct {
		User struct {
			PermissionID string `json:"permissionId"`
		} `json:"user"`
	}
	if err = errors.Join(json.UnmarshalRead(response.Body, &about), response.Body.Close()); err != nil {
		return "", fmt.Errorf("read the Google Drive account: %w", err)
	}
	return about.User.PermissionID, nil
}

func parseGoogleDriveSecret(value string) (googleDriveSecret, error) {
	var secret googleDriveSecret
	if err := json.Unmarshal([]byte(value), &secret); err != nil || secret.ClientSecret == "" || secret.RefreshToken == "" || secret.Account == "" {
		return googleDriveSecret{}, errors.New("connect Google Drive before saving the destination")
	}
	return secret, nil
}

func openGoogleDrive(ctx context.Context, options Options) (*googleDriveStore, error) {
	secret, err := parseGoogleDriveSecret(options.Secret)
	if err != nil {
		return nil, err
	}
	client := oauth2.Config{ClientID: options.User, ClientSecret: secret.ClientSecret, Endpoint: endpoints.Google}
	tokens := client.TokenSource(ctx, &oauth2.Token{RefreshToken: secret.RefreshToken})
	if _, err = tokens.Token(); err != nil {
		if refused, ok := errors.AsType[*oauth2.RetrieveError](err); ok && refused.ErrorCode == "invalid_grant" {
			return nil, errors.New("access to Google Drive expired or was removed; edit the destination and connect Google Drive again")
		}
		return nil, fmt.Errorf("sign in to Google Drive: %w", err)
	}
	return &googleDriveStore{
		client: oauth2.NewClient(ctx, tokens),
		ids:    map[string][]string{".": {"root"}},
		root:   path.Join(".", strings.Trim(options.Root, "/")),
	}, nil
}

func (s *googleDriveStore) send(ctx context.Context, method, address string, header http.Header, body []byte) (*http.Response, error) {
	for attempt := 1; ; attempt++ {
		request, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		request.Header = header
		response, err := s.client.Do(request)
		if err != nil {
			return nil, fmt.Errorf("reach Google Drive: %w", err)
		}
		if response.StatusCode < http.StatusMultipleChoices || response.StatusCode == http.StatusPermanentRedirect {
			return response, nil
		}
		retry, failure := googleDriveFailure(response)
		if !retry || attempt == googleDriveAttempts {
			return nil, failure
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second<<(attempt-1) + rand.N(time.Second)):
		}
	}
}

func googleDriveFailure(response *http.Response) (retry bool, err error) {
	defer func() { _ = response.Body.Close() }()
	var details googleDriveError
	_ = json.UnmarshalRead(io.LimitReader(response.Body, 1<<20), &details)
	if response.StatusCode == http.StatusNotFound {
		return false, fmt.Errorf("not in Google Drive: %s: %w", details.Error.Message, fs.ErrNotExist)
	}
	limited := slices.ContainsFunc(details.Error.Errors, func(item struct {
		Reason string `json:"reason"`
	},
	) bool {
		return slices.Contains(googleDriveRateLimits, item.Reason)
	})
	return limited || response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= http.StatusInternalServerError,
		fmt.Errorf("answer from Google Drive: %s: %s", response.Status, details.Error.Message)
}

func (s *googleDriveStore) query(ctx context.Context, parents []string, filter string) ([]googleDriveFile, error) {
	var files []googleDriveFile
	for page := ""; ; {
		parameters := url.Values{
			"q":        {"('" + strings.Join(parents, "' in parents or '") + "' in parents) and trashed = false" + filter},
			"fields":   {"nextPageToken,incompleteSearch,files(id,name,mimeType,size)"},
			"orderBy":  {"createdTime"},
			"pageSize": {"1000"},
		}
		if page != "" {
			parameters.Set("pageToken", page)
		}
		response, err := s.send(ctx, http.MethodGet, googleDriveFiles+"?"+parameters.Encode(), nil, nil)
		if err != nil {
			return nil, err
		}
		var result struct {
			NextPageToken    string            `json:"nextPageToken"`
			Files            []googleDriveFile `json:"files"`
			IncompleteSearch bool              `json:"incompleteSearch"`
		}
		if err = errors.Join(json.UnmarshalRead(response.Body, &result), response.Body.Close()); err != nil {
			return nil, fmt.Errorf("read the Google Drive listing: %w", err)
		}
		if result.IncompleteSearch {
			return nil, errors.New("the Google Drive listing is incomplete")
		}
		files = append(files, result.Files...)
		if page = result.NextPageToken; page == "" {
			return files, nil
		}
	}
}

func (s *googleDriveStore) find(ctx context.Context, target string) ([]string, error) {
	if ids, known := s.ids[target]; known {
		return ids, nil
	}
	parents, err := s.find(ctx, path.Dir(target))
	if err != nil {
		return nil, err
	}
	files, err := s.query(ctx, parents, " and name = '"+googleDriveQuoter.Replace(path.Base(target))+"'")
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("%s is not in Google Drive: %w", target, fs.ErrNotExist)
	}
	ids := make([]string, 0, len(files))
	for _, file := range files {
		ids = append(ids, file.ID)
	}
	s.ids[target] = ids
	return ids, nil
}

func (s *googleDriveStore) lookup(ctx context.Context, name string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.find(ctx, path.Join(s.root, name))
}

func (s *googleDriveStore) ensureFolder(ctx context.Context, target string) (string, error) {
	ids, err := s.find(ctx, target)
	if err == nil {
		return ids[0], nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	parent, err := s.ensureFolder(ctx, path.Dir(target))
	if err != nil {
		return "", err
	}
	metadata, err := json.Marshal(googleDriveFile{Name: path.Base(target), MimeType: googleDriveFolder, Parents: []string{parent}})
	if err != nil {
		return "", err
	}
	response, err := s.send(ctx, http.MethodPost, googleDriveFiles+"?fields=id", http.Header{"Content-Type": {"application/json"}}, metadata)
	if err != nil {
		return "", fmt.Errorf("create the folder %s: %w", target, err)
	}
	var created googleDriveFile
	if err = errors.Join(json.UnmarshalRead(response.Body, &created), response.Body.Close()); err != nil {
		return "", fmt.Errorf("create the folder %s: %w", target, err)
	}
	s.ids[target] = []string{created.ID}
	return created.ID, nil
}

func (s *googleDriveStore) uploadTarget(ctx context.Context, target string) (parent, existing string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if parent, err = s.ensureFolder(ctx, path.Dir(target)); err != nil {
		return "", "", err
	}
	ids, err := s.find(ctx, target)
	if errors.Is(err, fs.ErrNotExist) {
		return parent, "", nil
	}
	if err != nil {
		return "", "", err
	}
	return parent, ids[0], nil
}

func (s *googleDriveStore) List(ctx context.Context, directory string) ([]Entry, error) {
	parents, err := s.lookup(ctx, directory)
	if err != nil {
		return nil, err
	}
	files, err := s.query(ctx, parents, "")
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(files))
	found := make(map[string][]string, len(files))
	for _, file := range files {
		target := path.Join(s.root, directory, file.Name)
		if len(found[target]) == 0 {
			entries = append(entries, Entry{Name: file.Name, Size: file.Size, IsDirectory: file.MimeType == googleDriveFolder})
		}
		found[target] = append(found[target], file.ID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.Copy(s.ids, found)
	return entries, nil
}

func (s *googleDriveStore) Exists(ctx context.Context, name string) (bool, error) {
	_, err := s.lookup(ctx, name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (s *googleDriveStore) Read(ctx context.Context, name, byteRange string) (io.ReadCloser, error) {
	ids, err := s.lookup(ctx, name)
	if err != nil {
		return nil, err
	}
	header := http.Header{}
	if byteRange != "" {
		header.Set("Range", byteRange)
	}
	response, err := s.send(ctx, http.MethodGet, googleDriveFiles+"/"+ids[0]+"?alt=media", header, nil)
	if err != nil {
		return nil, err
	}
	return response.Body, nil
}

func (s *googleDriveStore) Write(ctx context.Context, name string, content io.Reader) error {
	target := path.Join(s.root, name)
	parent, existing, err := s.uploadTarget(ctx, target)
	if err != nil {
		return err
	}
	method, address, file := http.MethodPatch, googleDriveUploads+"/"+existing, googleDriveFile{}
	if existing == "" {
		method, address, file = http.MethodPost, googleDriveUploads, googleDriveFile{Name: path.Base(target), Parents: []string{parent}}
	}
	metadata, err := json.Marshal(file)
	if err != nil {
		return err
	}
	session, err := s.send(ctx, method, address+"?uploadType=resumable&fields=id", http.Header{"Content-Type": {"application/json"}}, metadata)
	if err != nil {
		return fmt.Errorf("start the upload of %s: %w", target, err)
	}
	_ = session.Body.Close()
	id, err := s.upload(ctx, session.Header.Get("Location"), content)
	if err != nil {
		return fmt.Errorf("upload %s: %w", target, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ids[target] = []string{id}
	return nil
}

func (s *googleDriveStore) upload(ctx context.Context, session string, content io.Reader) (string, error) {
	reader := bufio.NewReader(content)
	for offset := 0; ; {
		chunk, err := io.ReadAll(io.LimitReader(reader, googleDriveChunk))
		if err != nil {
			return "", err
		}
		_, err = reader.Peek(1)
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		end := offset + len(chunk)
		contentRange := fmt.Sprintf("bytes %d-%d/*", offset, end-1)
		switch {
		case end == 0:
			contentRange = "bytes */0"
		case err != nil:
			contentRange = fmt.Sprintf("bytes %d-%d/%d", offset, end-1, end)
		}
		response, sendErr := s.send(ctx, http.MethodPut, session, http.Header{"Content-Range": {contentRange}}, chunk)
		if sendErr != nil {
			return "", sendErr
		}
		if response.StatusCode == http.StatusPermanentRedirect {
			_ = response.Body.Close()
			if err != nil || response.Header.Get("Range") != fmt.Sprintf("bytes=0-%d", end-1) {
				return "", errors.New("part of the file did not reach Google Drive")
			}
			offset = end
			continue
		}
		var uploaded googleDriveFile
		decodeErr := errors.Join(json.UnmarshalRead(response.Body, &uploaded), response.Body.Close())
		return uploaded.ID, decodeErr
	}
}

func (s *googleDriveStore) Remove(ctx context.Context, name string) error {
	ids, err := s.lookup(ctx, name)
	if err != nil {
		return err
	}
	for _, id := range ids {
		response, sendErr := s.send(ctx, http.MethodDelete, googleDriveFiles+"/"+id, nil, nil)
		if sendErr != nil {
			return sendErr
		}
		_ = response.Body.Close()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.ids, path.Join(s.root, name))
	return nil
}

func (s *googleDriveStore) HostKey() string {
	return ""
}

func (s *googleDriveStore) Close() error {
	s.client.CloseIdleConnections()
	return nil
}
