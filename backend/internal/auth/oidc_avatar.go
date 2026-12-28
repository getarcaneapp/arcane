package auth

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/arcane/v3/pkg/httpx"
)

type (
	oidcAvatarClients struct {
		sameOrigin         *http.Client
		insecureSameOrigin *http.Client
		safeOutbound       *http.Client
		safeOutboundErr    error
	}
)

const (
	defaultAvatarMaxUploadSizeMb = 2
	oidcAvatarFetchTimeout       = 15 * time.Second
	maxOidcAvatarRedirects       = 5
)

var allowedOidcAvatarMimeTypes = []string{"image/png", "image/jpeg", "image/webp"}

func (s *AuthService) syncOidcAvatar(ctx context.Context, localUser *userInternal.User, pictureURL string) {
	pictureURL = strings.TrimSpace(pictureURL)
	if localUser == nil || pictureURL == "" {
		return
	}

	data, mimeType, fetchErr := s.fetchOidcAvatar(ctx, pictureURL)
	if fetchErr != nil {
		slog.WarnContext(ctx, "Failed to fetch OIDC profile picture", "userId", localUser.ID, "error", fetchErr)
		return
	}

	stored, storedType, readErr := s.userService.GetAvatar(ctx, localUser.ID)
	if readErr == nil && storedType == mimeType && bytes.Equal(stored, data) {
		return
	}

	if uploadErr := s.userService.UploadAvatar(ctx, localUser.ID, data, mimeType); uploadErr != nil {
		slog.WarnContext(ctx, "Failed to save OIDC profile picture", "userId", localUser.ID, "error", uploadErr)
		return
	}

	localUser.HasAvatar = true
	if s.tokens != nil {
		s.tokens.InvalidateUser(localUser.ID)
	}
}

func (s *AuthService) fetchOidcAvatar(ctx context.Context, rawURL string) ([]byte, string, error) {
	parsed, parseErr := httpx.ValidateOutboundHTTPURL(rawURL)
	if parseErr != nil {
		return nil, "", fmt.Errorf("invalid OIDC picture URL: %w", parseErr)
	}

	var issuerURL, userinfoEndpoint string
	var skipTLSVerify bool
	maxSizeMb := defaultAvatarMaxUploadSizeMb
	if s.settingsService != nil {
		appSettings := s.settingsService.GetSettingsConfig()
		issuerURL = appSettings.OidcIssuerUrl.Value
		userinfoEndpoint = appSettings.OidcUserinfoEndpoint.Value
		skipTLSVerify = appSettings.OidcSkipTlsVerify.IsTrue()
		if configuredMb := appSettings.AvatarMaxUploadSizeMb.AsInt(); configuredMb > 0 {
			maxSizeMb = configuredMb
		}
	}
	maxBytes := int64(maxSizeMb) * 1024 * 1024

	client, clientErr := s.oidcAvatarHTTPClient(parsed, issuerURL, userinfoEndpoint, skipTLSVerify)
	if clientErr != nil {
		return nil, "", clientErr
	}

	requestCtx, cancel := context.WithTimeout(ctx, oidcAvatarFetchTimeout)
	defer cancel()

	req, reqErr := http.NewRequestWithContext(requestCtx, http.MethodGet, parsed.String(), http.NoBody)
	if reqErr != nil {
		return nil, "", fmt.Errorf("failed to create profile picture request: %w", reqErr)
	}
	req.Header.Set("Accept", "image/png, image/jpeg, image/webp, image/*;q=0.8")

	res, doErr := client.Do(req)
	if doErr != nil {
		return nil, "", fmt.Errorf("failed to download profile picture: %w", doErr)
	}
	defer func() {
		_ = res.Body.Close()
	}()

	if res.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("failed to download profile picture: unexpected status %d", res.StatusCode)
	}

	data, readErr := io.ReadAll(io.LimitReader(res.Body, maxBytes+1))
	if readErr != nil {
		return nil, "", fmt.Errorf("failed to read profile picture: %w", readErr)
	}
	if len(data) == 0 {
		return nil, "", errors.New("profile picture response was empty")
	}
	if int64(len(data)) > maxBytes {
		return nil, "", fmt.Errorf("profile picture must not exceed %d MB", maxSizeMb)
	}

	mimeType := http.DetectContentType(data)
	if !slices.Contains(allowedOidcAvatarMimeTypes, mimeType) {
		return nil, "", fmt.Errorf("unsupported profile picture format %s", mimeType)
	}

	data, mimeType = normalizeAvatarImage(data, mimeType)
	return data, mimeType, nil
}

func (s *AuthService) oidcAvatarHTTPClient(parsed *url.URL, issuerURL, userinfoEndpoint string, skipTLSVerify bool) (*http.Client, error) {
	s.avatarClientsOnce.Do(func() {
		base := cmp.Or(s.httpClient, http.DefaultClient)
		safeOutbound, safeErr := httpx.NewSafeOutboundHTTPClient(base, nil)
		s.avatarClients = &oidcAvatarClients{
			sameOrigin: &http.Client{
				Transport:     otelhttp.NewTransport(base.Transport),
				CheckRedirect: sameOriginAvatarRedirect,
				Jar:           base.Jar,
			},
			insecureSameOrigin: &http.Client{
				Transport:     otelhttp.NewTransport(newInsecureAvatarTransport(base.Transport)),
				CheckRedirect: sameOriginAvatarRedirect,
				Jar:           base.Jar,
			},
			safeOutbound:    safeOutbound,
			safeOutboundErr: safeErr,
		}
	})

	if isTrustedOidcAvatarOrigin(parsed, issuerURL, userinfoEndpoint) {
		return kit.Ternary(skipTLSVerify, s.avatarClients.insecureSameOrigin, s.avatarClients.sameOrigin), nil
	}
	if s.avatarClients.safeOutboundErr != nil {
		return nil, fmt.Errorf("failed to configure profile picture client: %w", s.avatarClients.safeOutboundErr)
	}
	return s.avatarClients.safeOutbound, nil
}

func isTrustedOidcAvatarOrigin(pictureURL *url.URL, issuerURL, userinfoEndpoint string) bool {
	for _, candidate := range []string{issuerURL, userinfoEndpoint} {
		if strings.TrimSpace(candidate) == "" {
			continue
		}
		candidateURL, err := httpx.ValidateOutboundHTTPURL(candidate)
		if err == nil && sameOriginURL(pictureURL, candidateURL) {
			return true
		}
	}
	return false
}

func sameOriginURL(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) &&
		strings.EqualFold(a.Hostname(), b.Hostname()) &&
		normalizedURLPort(a) == normalizedURLPort(b)
}

func normalizedURLPort(u *url.URL) string {
	return cmp.Or(u.Port(), kit.Ternary(strings.EqualFold(u.Scheme, "https"), "443", "80"))
}

func sameOriginAvatarRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxOidcAvatarRedirects {
		return fmt.Errorf("stopped after %d redirects", maxOidcAvatarRedirects)
	}
	if _, err := httpx.ValidateOutboundHTTPURL(req.URL.String()); err != nil {
		return common.Classify(common.ErrUnsafeRemoteURL, err)
	}
	if !sameOriginURL(req.URL, via[0].URL) {
		return common.Classify(common.ErrUnsafeRemoteURL, fmt.Errorf("redirect to a different origin is not allowed: %s", req.URL.Host))
	}
	return nil
}

func newInsecureAvatarTransport(base http.RoundTripper) *http.Transport {
	source, ok := base.(*http.Transport)
	if !ok {
		source, ok = http.DefaultTransport.(*http.Transport)
	}
	if !ok {
		source = &http.Transport{}
	}
	transport := source.Clone()
	if transport.TLSClientConfig == nil {
		transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	transport.TLSClientConfig.InsecureSkipVerify = true
	if transport.Protocols == nil {
		transport.Protocols = new(http.Protocols)
		transport.Protocols.SetHTTP1(true)
	}
	transport.Protocols.SetHTTP2(true)
	return transport
}
