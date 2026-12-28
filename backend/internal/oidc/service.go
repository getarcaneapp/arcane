package oidc

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"
	"golang.org/x/oauth2"

	kit "kit.getarcane.app"
	"kit.getarcane.app/cache"

	authInternal "getarcane.dev/arcane/v3/internal/auth"
	"getarcane.dev/arcane/v3/internal/config"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/logging"
	arcaneoidc "getarcane.dev/arcane/v3/pkg/oidc"
	"getarcane.dev/types/v3"
)

type (
	OidcService struct {
		authService        *authInternal.AuthService
		userService        *userInternal.UserService
		settingsService    *settingsInternal.SettingsService
		config             *config.Config
		httpClient         *http.Client
		insecureHttpClient *http.Client
		pictureClient      *http.Client
		providerCache      *cache.Cache[oidcProviderKey, *oidc.Provider]
		keySetManager      *arcaneoidc.KeySetManager
	}

	oidcProviderKey struct {
		issuer  string
		skipTLS bool
	}

	OidcState struct {
		CreatedAt    time.Time `json:"created_at"`
		State        string    `json:"state"`
		Nonce        string    `json:"nonce"`
		CodeVerifier string    `json:"code_verifier"`
	}

	OidcServiceParams struct {
		fx.In

		AuthService     *authInternal.AuthService
		UserService     *userInternal.UserService
		SettingsService *settingsInternal.SettingsService
		Config          *config.Config
		HTTPClient      *http.Client
		KeySetManager   *arcaneoidc.KeySetManager
	}

	CallbackRequest struct {
		Code              string
		State             string
		StoredState       string
		Origin            string
		MobileRedirectURI string
	}
)

func NewOidcService(p OidcServiceParams) (*OidcService, error) {
	baseClient := cmp.Or(p.HTTPClient, http.DefaultClient)
	pictureClient, err := httpx.NewSafeOutboundHTTPClient(baseClient, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to configure OIDC profile picture client: %w", err)
	}

	return &OidcService{
		authService:     p.AuthService,
		userService:     p.UserService,
		settingsService: p.SettingsService,
		config:          p.Config,
		httpClient: &http.Client{
			Transport:     otelhttp.NewTransport(baseClient.Transport),
			CheckRedirect: baseClient.CheckRedirect,
			Jar:           baseClient.Jar,
		},
		insecureHttpClient: &http.Client{
			Transport:     otelhttp.NewTransport(newInsecureTransport(baseClient.Transport)),
			CheckRedirect: baseClient.CheckRedirect,
			Jar:           baseClient.Jar,
		},
		pictureClient: pictureClient,
		keySetManager: p.KeySetManager,
		providerCache: &cache.Cache[oidcProviderKey, *oidc.Provider]{
			Capacity: 4,
			TTL:      time.Hour,
		},
	}, nil
}

func (s *OidcService) effectiveConfig(ctx context.Context) (*settingsInternal.OidcConfig, error) {
	oidcConfig, err := s.authService.GetOidcConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get OIDC config: %w", err)
	}
	if oidcConfig.IssuerURL == "" {
		return nil, errors.New("issuer URL must be configured")
	}
	return oidcConfig, nil
}

func newInsecureTransport(base http.RoundTripper) *http.Transport {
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

// requestedScopes returns the configured scopes (defaulting to email and profile), always including openid.
func requestedScopes(cfg *settingsInternal.OidcConfig) []string {
	scopes := strings.Fields(cfg.Scopes)
	if len(scopes) == 0 {
		scopes = []string{"email", "profile"}
	}
	if !slices.Contains(scopes, oidc.ScopeOpenID) {
		scopes = append([]string{oidc.ScopeOpenID}, scopes...)
	}
	return scopes
}

func (s *OidcService) buildOAuth2Config(cfg *settingsInternal.OidcConfig, provider *oidc.Provider, origin, mobileRedirectURI string) (oauth2.Config, error) {
	endpoint := oauth2.Endpoint{AuthURL: cfg.AuthorizationEndpoint, TokenURL: cfg.TokenEndpoint}
	if provider != nil {
		endpoint = provider.Endpoint()
	}
	if endpoint.AuthURL == "" || endpoint.TokenURL == "" {
		return oauth2.Config{}, errors.New("authorization and token endpoints must be configured")
	}

	redirectURL := cmp.Or(mobileRedirectURI, (cmp.Or(origin, strings.TrimSuffix(s.config.GetAppURL(), "/")) + "/auth/oidc/callback"))

	return oauth2.Config{
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		Endpoint:     endpoint,
		RedirectURL:  redirectURL,
		Scopes:       requestedScopes(cfg),
	}, nil
}

func configAttributes(cfg *settingsInternal.OidcConfig) []attribute.KeyValue {
	return []attribute.KeyValue{
		attribute.String("arcane.oidc.issuer", cfg.IssuerURL),
		attribute.Bool("arcane.oidc.skip_tls_verify", cfg.SkipTlsVerify),
		attribute.Bool("arcane.oidc.manual_endpoints", (cfg.AuthorizationEndpoint != "" || cfg.TokenEndpoint != "" || cfg.UserinfoEndpoint != "")),
	}
}

func (s *OidcService) ValidateMobileRedirectURI(ctx context.Context, uri string) error {
	if uri == "" {
		return errors.New("mobile redirect URI is empty")
	}
	if slices.Contains(kit.TrimNonEmpty(strings.Split(s.settingsService.GetStringSetting(ctx, "oidcMobileRedirectUris"), ",")), uri) {
		return nil
	}
	return fmt.Errorf("mobile redirect URI %q is not in the configured allowlist", uri)
}

func (s *OidcService) GenerateAuthURL(ctx context.Context, origin, mobileRedirectURI string) (string, string, error) {
	oidcConfig, err := s.effectiveConfig(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "GenerateAuthURL: failed to get OIDC config", "error", err)
		return "", "", err
	}

	var provider *oidc.Provider
	if oidcConfig.AuthorizationEndpoint == "" && oidcConfig.TokenEndpoint == "" && oidcConfig.UserinfoEndpoint == "" {
		var discoverProviderErr error
		provider, discoverProviderErr = s.getOrDiscoverProvider(ctx, oidcConfig)
		if discoverProviderErr != nil {
			slog.ErrorContext(ctx, "GenerateAuthURL: provider discovery failed", "issuer", oidcConfig.IssuerURL, "error", discoverProviderErr)
			return "", "", fmt.Errorf("failed to discover provider: %w", discoverProviderErr)
		}
	}

	state := kit.RandomString(32)
	nonce := kit.RandomString(32)
	codeVerifier := kit.RandomString(128)

	oauth2Config, err := s.buildOAuth2Config(oidcConfig, provider, origin, mobileRedirectURI)
	if err != nil {
		slog.ErrorContext(ctx, "GenerateAuthURL: invalid OIDC endpoints", "error", err)
		return "", "", err
	}

	authURL := oauth2Config.AuthCodeURL(state,
		oauth2.SetAuthURLParam("nonce", nonce),
		oauth2.S256ChallengeOption(codeVerifier),
	)

	stateJSON, err := json.Marshal(OidcState{
		State:        state,
		Nonce:        nonce,
		CodeVerifier: codeVerifier,
		CreatedAt:    time.Now(),
	})
	if err != nil {
		slog.ErrorContext(ctx, "GenerateAuthURL: failed to marshal state", "error", err)
		return "", "", fmt.Errorf("failed to encode state: %w", err)
	}
	key, err := s.settingsService.EnsureBrowserSessionSigningKey(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "GenerateAuthURL: failed to load state signing key", "error", err)
		return "", "", fmt.Errorf("failed to sign state: %w", err)
	}
	payload := base64.RawURLEncoding.EncodeToString(stateJSON)

	slog.DebugContext(ctx, "GenerateAuthURL: generated authorization URL", "issuer", oidcConfig.IssuerURL, "scopes", oauth2Config.Scopes)
	return authURL, payload + "." + base64.RawURLEncoding.EncodeToString(oidcStateMAC(key, payload)), nil
}

func oidcStateMAC(key []byte, payload string) []byte {
	mac := hmac.New(sha256.New, key)
	// Domain-separate from other uses of the browser session key.
	mac.Write([]byte("arcane.oidc_state." + payload))
	return mac.Sum(nil)
}

func (s *OidcService) decodeOidcState(ctx context.Context, stored string) (OidcState, error) {
	key, err := s.settingsService.EnsureBrowserSessionSigningKey(ctx)
	if err != nil {
		return OidcState{}, fmt.Errorf("failed to load state signing key: %w", err)
	}
	payload, sig, _ := strings.Cut(stored, ".")
	gotMAC, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(gotMAC, oidcStateMAC(key, payload)) {
		return OidcState{}, errors.New("state signature is invalid")
	}
	stateJSON, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return OidcState{}, fmt.Errorf("failed to decode state: %w", err)
	}
	var stateData OidcState
	if err = json.Unmarshal(stateJSON, &stateData); err != nil {
		return OidcState{}, fmt.Errorf("failed to decode state: %w", err)
	}
	if stateData.Nonce == "" {
		return OidcState{}, errors.New("state is missing nonce")
	}
	return stateData, nil
}

func (s *OidcService) getOrDiscoverProvider(ctx context.Context, cfg *settingsInternal.OidcConfig) (*oidc.Provider, error) {
	key := oidcProviderKey{issuer: cfg.IssuerURL, skipTLS: cfg.SkipTlsVerify}
	provider, found, err := s.providerCache.GetOrLoad(key, func(providerKey oidcProviderKey) (*oidc.Provider, bool, error) {
		discovered, discoverErr := s.discoverProvider(ctx, providerKey)
		if discoverErr != nil {
			slog.ErrorContext(ctx, "getOrDiscoverProvider: discovery failed", "issuer", providerKey.issuer, "skipTls", providerKey.skipTLS, "error", discoverErr)
			return nil, false, fmt.Errorf("failed to discover provider at %s: %w", providerKey.issuer, discoverErr)
		}
		return discovered, true, nil
	})
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errors.New("OIDC provider cache loader returned no provider")
	}
	return provider, nil
}

func (s *OidcService) discoverProvider(ctx context.Context, key oidcProviderKey) (_ *oidc.Provider, err error) {
	discoveryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	discoveryCtx, span := otel.Tracer(logging.InstrumentationName).Start(discoveryCtx, "oidc.discover_provider", trace.WithAttributes(
		attribute.String("arcane.oidc.issuer", key.issuer),
		attribute.Bool("arcane.oidc.skip_tls_verify", key.skipTLS),
	))
	defer func() { logging.EndSpan(span, err) }()
	providerCtx := oidc.ClientContext(discoveryCtx, kit.Ternary(key.skipTLS, s.insecureHttpClient, s.httpClient))

	provider, err := oidc.NewProvider(providerCtx, key.issuer)
	if err == nil {
		slog.DebugContext(ctx, "getOrDiscoverProvider: provider cached", "issuer", key.issuer, "skipTls", key.skipTLS)
		return provider, nil
	}

	altIssuer := strings.TrimRight(key.issuer, "/")
	if altIssuer == key.issuer {
		altIssuer = key.issuer + "/"
	}
	slog.WarnContext(ctx, "getOrDiscoverProvider: retrying discovery with alternate issuer", "configured", key.issuer, "alternate", altIssuer)
	provider, altErr := oidc.NewProvider(providerCtx, altIssuer)
	if altErr != nil {
		slog.ErrorContext(ctx, "getOrDiscoverProvider: discovery failed with alternate issuer", "issuer", altIssuer, "error", altErr)
		return nil, err
	}
	span.SetAttributes(attribute.String("arcane.oidc.effective_issuer", altIssuer))
	slog.DebugContext(ctx, "getOrDiscoverProvider: provider cached", "issuer", key.issuer, "effectiveIssuer", altIssuer, "skipTls", key.skipTLS)
	return provider, nil
}

func (s *OidcService) HandleCallback(ctx context.Context, req CallbackRequest) (_ *types.OidcUserInfo, _ *types.OidcTokenResponse, err error) {
	ctx, span := otel.Tracer(logging.InstrumentationName).Start(ctx, "oidc.callback")
	defer func() { logging.EndSpan(span, err) }()
	slog.DebugContext(ctx, "HandleCallback: processing callback", "codePresent", req.Code != "", "statePresent", req.State != "")

	stateData, err := s.decodeOidcState(ctx, req.StoredState)
	if err != nil {
		slog.ErrorContext(ctx, "HandleCallback: failed to decode stored state", "error", err)
		return nil, nil, fmt.Errorf("invalid state parameter: %w", err)
	}
	if req.State != stateData.State {
		slog.ErrorContext(ctx, "HandleCallback: state mismatch", "receivedLen", len(req.State), "expectedLen", len(stateData.State))
		return nil, nil, errors.New("state parameter mismatch")
	}
	if time.Since(stateData.CreatedAt) > 10*time.Minute {
		slog.ErrorContext(ctx, "HandleCallback: state expired", "age", time.Since(stateData.CreatedAt))
		return nil, nil, errors.New("authentication state has expired")
	}

	cfg, err := s.effectiveConfig(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "HandleCallback: failed to get OIDC config", "error", err)
		return nil, nil, err
	}
	span.SetAttributes(configAttributes(cfg)...)

	var provider *oidc.Provider
	if cfg.AuthorizationEndpoint == "" && cfg.TokenEndpoint == "" && cfg.UserinfoEndpoint == "" {
		provider, err = s.getOrDiscoverProvider(ctx, cfg)
		if err != nil {
			return nil, nil, err
		}
	}

	oauth2Config, err := s.buildOAuth2Config(cfg, provider, req.Origin, req.MobileRedirectURI)
	if err != nil {
		return nil, nil, err
	}
	token, err := oauth2Config.Exchange(oidc.ClientContext(ctx, kit.Ternary(cfg.SkipTlsVerify, s.insecureHttpClient, s.httpClient)), req.Code, oauth2.VerifierOption(stateData.CodeVerifier))
	if err != nil {
		slog.ErrorContext(ctx, "HandleCallback: token exchange failed", "tokenEndpoint", oauth2Config.Endpoint.TokenURL, "error", err)
		return nil, nil, fmt.Errorf("failed to exchange authorization code: %w", err)
	}
	slog.DebugContext(ctx, "HandleCallback: token exchange successful", "hasAccessToken", token.AccessToken != "", "hasRefreshToken", token.RefreshToken != "")

	idToken, rawIDToken, err := s.verifyIDToken(ctx, provider, cfg, token, stateData.Nonce)
	if err != nil {
		return nil, nil, err
	}

	return s.buildUserInfo(ctx, provider, cfg, token, idToken, rawIDToken)
}

func (s *OidcService) verifyIDToken(ctx context.Context, provider *oidc.Provider, cfg *settingsInternal.OidcConfig, token *oauth2.Token, nonce string) (*oidc.IDToken, string, error) {
	rawIDToken, _ := token.Extra("id_token").(string)
	if rawIDToken == "" {
		slog.WarnContext(ctx, "HandleCallback: no ID token in response (non-compliant OIDC response)")
		return nil, "", nil
	}

	issuer, jwksURL := cfg.IssuerURL, cfg.JwksURI
	if provider != nil {
		var meta struct {
			Issuer  string `json:"issuer"`
			JWKSURL string `json:"jwks_uri"`
		}
		if err := provider.Claims(&meta); err != nil {
			return nil, "", fmt.Errorf("failed to read provider metadata: %w", err)
		}
		issuer, jwksURL = meta.Issuer, meta.JWKSURL
	}
	if jwksURL == "" {
		return nil, "", errors.New("jwks URI must be configured when using manual OIDC endpoints")
	}

	client := kit.Ternary(cfg.SkipTlsVerify, s.insecureHttpClient, s.httpClient)
	keySet, err := s.keySetManager.KeySet(context.WithoutCancel(ctx), client, jwksURL)
	if err != nil {
		return nil, "", fmt.Errorf("failed to configure provider JWK set: %w", err)
	}
	verifier := oidc.NewVerifier(issuer, keySet, &oidc.Config{
		ClientID:             cfg.ClientID,
		SupportedSigningAlgs: arcaneoidc.SupportedSigningAlgs(),
	})
	idToken, err := verifier.Verify(oidc.ClientContext(ctx, client), rawIDToken)
	if err != nil {
		slog.ErrorContext(ctx, "HandleCallback: ID token verification failed", "error", err)
		return nil, "", fmt.Errorf("failed to verify ID token: %w", err)
	}

	// Device flow sends no nonce; browser callbacks never reach here with an empty one (decodeOidcState rejects it).
	if nonce != "" {
		var claims struct {
			Nonce string `json:"nonce"`
		}
		if claimsErr := idToken.Claims(&claims); claimsErr != nil {
			slog.ErrorContext(ctx, "HandleCallback: failed to extract nonce from ID token", "error", claimsErr)
			return nil, "", fmt.Errorf("failed to verify nonce: %w", claimsErr)
		}
		if claims.Nonce != nonce {
			slog.ErrorContext(ctx, "HandleCallback: nonce mismatch", "expected", nonce, "got", claims.Nonce)
			return nil, "", errors.New("nonce verification failed")
		}
	}

	slog.DebugContext(ctx, "HandleCallback: ID token verified successfully", "subject", idToken.Subject, "issuer", idToken.Issuer)
	return idToken, rawIDToken, nil
}

func (s *OidcService) buildUserInfo(
	ctx context.Context, provider *oidc.Provider, cfg *settingsInternal.OidcConfig, token *oauth2.Token, idToken *oidc.IDToken, rawIDToken string,
) (*types.OidcUserInfo, *types.OidcTokenResponse, error) {
	var claims map[string]any
	if idToken != nil {
		if claimsErr := idToken.Claims(&claims); claimsErr != nil {
			slog.WarnContext(ctx, "HandleCallback: failed to extract claims from ID token", "error", claimsErr)
		}
	}

	// Userinfo claims fill gaps; ID token claims win on conflict.
	var userInfoClaims map[string]any
	var userInfoErr error
	client := kit.Ternary(cfg.SkipTlsVerify, s.insecureHttpClient, s.httpClient)
	switch {
	case provider != nil:
		userInfo, fetchErr := provider.UserInfo(oidc.ClientContext(ctx, client), oauth2.StaticTokenSource(token))
		if fetchErr != nil {
			userInfoErr = fmt.Errorf("failed to fetch userinfo: %w", fetchErr)
		} else if decodeErr := userInfo.Claims(&userInfoClaims); decodeErr != nil {
			userInfoErr = fmt.Errorf("failed to decode userinfo claims: %w", decodeErr)
		}
	case cfg.UserinfoEndpoint != "" && token.AccessToken == "":
		userInfoErr = errors.New("failed to fetch userinfo: missing access token for userinfo request")
	case cfg.UserinfoEndpoint != "":
		request, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, cfg.UserinfoEndpoint, http.NoBody)
		if requestErr != nil {
			userInfoErr = fmt.Errorf("failed to fetch userinfo: %w", requestErr)
			break
		}
		request.Header.Set("Authorization", cmp.Or(token.TokenType, "Bearer")+" "+token.AccessToken)
		request.Header.Set("Accept", "application/json")
		resp, doErr := client.Do(request)
		if doErr != nil {
			userInfoErr = fmt.Errorf("failed to fetch userinfo: %w", doErr)
			break
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			userInfoErr = fmt.Errorf("failed to fetch userinfo: userinfo endpoint returned status %d", resp.StatusCode)
		} else if decodeErr := json.UnmarshalRead(resp.Body, &userInfoClaims); decodeErr != nil {
			userInfoErr = fmt.Errorf("failed to fetch userinfo: %w", decodeErr)
		}
	case claims == nil:
		userInfoErr = errors.New("userinfo endpoint not configured")
	}
	if userInfoErr == nil && idToken != nil && userInfoClaims != nil && kit.As(userInfoClaims["sub"], "") != idToken.Subject {
		slog.WarnContext(ctx, "HandleCallback: discarding userinfo claims for a different subject", "subject", idToken.Subject)
		userInfoErr = errors.New("userinfo subject does not match ID token subject")
	}
	if userInfoErr != nil {
		slog.DebugContext(ctx, "HandleCallback: userinfo request failed", "error", userInfoErr)
		if claims == nil {
			slog.ErrorContext(ctx, "HandleCallback: failed to fetch claims", "error", userInfoErr)
			return nil, nil, fmt.Errorf("failed to fetch user claims: %w", userInfoErr)
		}
		userInfoClaims = nil
	}
	if merged := maps.Clone(userInfoClaims); merged != nil {
		maps.Copy(merged, claims)
		// email_verified must come from the same source as the selected email.
		_, idTokenHasEmail := claims["email"]
		delete(merged, "email_verified")
		if verified, ok := kit.Ternary(idTokenHasEmail, claims, userInfoClaims)["email_verified"]; ok {
			merged["email_verified"] = verified
		}
		claims = merged
	}

	subject := arcaneoidc.GetStringClaim(claims, "sub")
	if subject == "" {
		slog.ErrorContext(ctx, "HandleCallback: missing required 'sub' claim")
		return nil, nil, errors.New("missing required 'sub' claim in user info")
	}

	userInfoDto := types.OidcUserInfo{
		Subject:           subject,
		Name:              arcaneoidc.GetStringClaim(claims, "name"),
		Email:             arcaneoidc.GetStringClaim(claims, "email"),
		EmailVerified:     kit.As(claims["email_verified"], false),
		PreferredUsername: arcaneoidc.GetStringClaim(claims, "preferred_username"),
		GivenName:         arcaneoidc.GetStringClaim(claims, "given_name"),
		FamilyName:        arcaneoidc.GetStringClaim(claims, "family_name"),
		Admin:             arcaneoidc.GetBoolClaim(claims, "admin"),
		Roles:             arcaneoidc.GetStringSliceClaim(claims, "roles"),
		Groups:            arcaneoidc.GetStringSliceClaim(claims, "groups"),
		Extra:             claims,
	}

	tokenResp := &types.OidcTokenResponse{
		AccessToken:  token.AccessToken,
		TokenType:    cmp.Or(token.TokenType, "Bearer"),
		RefreshToken: token.RefreshToken,
		IDToken:      rawIDToken,
		ExpiresIn:    kit.Ternary(token.Expiry.IsZero(), 0, max(int(time.Until(token.Expiry).Seconds()), 0)),
	}

	trace.SpanFromContext(ctx).SetAttributes(attribute.Int("arcane.oidc.groups", len(userInfoDto.Groups)), attribute.Int("arcane.oidc.roles", len(userInfoDto.Roles)))
	slog.InfoContext(ctx, "HandleCallback: authentication successful", "subject", userInfoDto.Subject, "email", userInfoDto.Email)
	return &userInfoDto, tokenResp, nil
}

func (s *OidcService) SyncAvatar(ctx context.Context, userID string, claims map[string]any) {
	cfg := s.settingsService.GetSettingsConfig()
	claim, _ := arcaneoidc.GetByPath(claims, cfg.OidcPictureClaim.Value).Get()
	picture := kit.As(claim, "")
	if picture == "" {
		return
	}
	client := s.pictureClient
	if target, err := url.Parse(picture); err == nil && slices.ContainsFunc([]string{cfg.OidcIssuerUrl.Value, cfg.OidcUserinfoEndpoint.Value}, func(endpoint string) bool {
		provider, parseErr := url.Parse(endpoint)
		port := kit.Ternary(target.Scheme == "https", "443", "80")
		return parseErr == nil && provider.Scheme == target.Scheme && strings.EqualFold(provider.Hostname(), target.Hostname()) &&
			cmp.Or(provider.Port(), port) == cmp.Or(target.Port(), port)
	}) {
		client = &http.Client{
			Transport:     kit.Ternary(cfg.OidcSkipTlsVerify.IsTrue(), s.insecureHttpClient, s.httpClient).Transport,
			CheckRedirect: httpx.SameOriginRedirect,
		}
	}
	s.authService.RunInBackground(ctx, "sync_oidc_avatar", func(ctx context.Context) error {
		if err := s.userService.SyncAvatar(ctx, client, userID, picture); err != nil {
			slog.WarnContext(ctx, "Failed to save OIDC profile picture", "userId", userID, "error", err)
		}
		return nil
	})
}

func postForm(ctx context.Context, client *http.Client, endpoint string, values url.Values) (map[string]any, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(values.Encode()))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = resp.Body.Close() }()

	var body map[string]any
	decodeErr := json.UnmarshalRead(resp.Body, &body)
	return body, resp.StatusCode, decodeErr
}

func (s *OidcService) InitiateDeviceAuth(ctx context.Context) (_ *types.OidcDeviceAuthResponse, err error) {
	ctx, span := otel.Tracer(logging.InstrumentationName).Start(ctx, "oidc.device_authorize")
	defer func() { logging.EndSpan(span, err) }()

	cfg, err := s.effectiveConfig(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "InitiateDeviceAuth: failed to get OIDC config", "error", err)
		return nil, err
	}
	span.SetAttributes(configAttributes(cfg)...)

	deviceEndpoint := cfg.DeviceAuthorizationEndpoint
	if deviceEndpoint == "" {
		provider, discoverErr := s.getOrDiscoverProvider(ctx, cfg)
		if discoverErr != nil {
			return nil, fmt.Errorf("failed to discover provider: %w", discoverErr)
		}
		var claims struct {
			DeviceAuthorizationEndpoint string `json:"device_authorization_endpoint"`
		}
		if claimsErr := provider.Claims(&claims); claimsErr != nil {
			return nil, fmt.Errorf("failed to get device authorization endpoint from provider: %w", claimsErr)
		}
		if claims.DeviceAuthorizationEndpoint == "" {
			return nil, errors.New("device authorization endpoint not found in provider configuration")
		}
		deviceEndpoint = claims.DeviceAuthorizationEndpoint
	}

	values := url.Values{}
	values.Set("client_id", cfg.ClientID)
	values.Set("scope", strings.Join(requestedScopes(cfg), " "))
	if cfg.ClientSecret != "" {
		values.Set("client_secret", cfg.ClientSecret)
	}

	respData, status, err := postForm(ctx, kit.Ternary(cfg.SkipTlsVerify, s.insecureHttpClient, s.httpClient), deviceEndpoint, values)
	switch {
	case status == 0:
		slog.ErrorContext(ctx, "InitiateDeviceAuth: request failed", "error", err)
		return nil, fmt.Errorf("device authorization request failed: %w", err)
	case status < 200 || status >= 300:
		if errMsg, ok := respData["error"].(string); ok && err == nil {
			return nil, fmt.Errorf("device authorization failed: %s", errMsg)
		}
		return nil, fmt.Errorf("device authorization endpoint returned status %d", status)
	case err != nil:
		return nil, fmt.Errorf("failed to decode device authorization response: %w", err)
	}

	deviceCode, _ := respData["device_code"].(string)
	if deviceCode == "" {
		return nil, errors.New("invalid device_code in response")
	}
	userCode, _ := respData["user_code"].(string)
	if userCode == "" {
		return nil, errors.New("invalid user_code in response")
	}
	verificationUri, _ := respData["verification_uri"].(string)
	if verificationUri == "" {
		return nil, errors.New("invalid verification_uri in response")
	}
	expiresIn, ok := respData["expires_in"].(float64)
	if !ok {
		return nil, errors.New("invalid expires_in in response")
	}

	response := &types.OidcDeviceAuthResponse{
		DeviceCode:              deviceCode,
		UserCode:                userCode,
		VerificationUri:         verificationUri,
		VerificationUriComplete: kit.As(respData["verification_uri_complete"], ""),
		ExpiresIn:               int(expiresIn),
		Interval:                int(kit.As(respData["interval"], float64(5))),
	}

	slog.DebugContext(ctx, "InitiateDeviceAuth: device authorization initiated", "userCode", response.UserCode, "expiresIn", response.ExpiresIn)
	return response, nil
}

func (s *OidcService) ExchangeDeviceToken(ctx context.Context, deviceCode string) (_ *types.OidcUserInfo, _ *types.OidcTokenResponse, err error) {
	ctx, span := otel.Tracer(logging.InstrumentationName).Start(ctx, "oidc.device_token")
	defer func() {
		// Pending and slow_down are normal polling outcomes, not failures.
		pending := err != nil && (err.Error() == "authorization_pending" || err.Error() == "slow_down")
		logging.EndSpan(span, kit.Ternary(pending, nil, err))
	}()

	cfg, err := s.effectiveConfig(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "ExchangeDeviceToken: failed to get OIDC config", "error", err)
		return nil, nil, err
	}
	span.SetAttributes(configAttributes(cfg)...)

	var provider *oidc.Provider
	if cfg.AuthorizationEndpoint == "" && cfg.TokenEndpoint == "" && cfg.UserinfoEndpoint == "" {
		if provider, err = s.getOrDiscoverProvider(ctx, cfg); err != nil {
			return nil, nil, err
		}
	}
	tokenEndpoint := cfg.TokenEndpoint
	if tokenEndpoint == "" {
		endpointProvider := provider
		if endpointProvider == nil {
			if endpointProvider, err = s.getOrDiscoverProvider(ctx, cfg); err != nil {
				return nil, nil, err
			}
		}
		tokenEndpoint = endpointProvider.Endpoint().TokenURL
	}

	values := url.Values{}
	values.Set("grant_type", "urn:ietf:params:oauth:grant-type:device_code")
	values.Set("device_code", deviceCode)
	values.Set("client_id", cfg.ClientID)
	if cfg.ClientSecret != "" {
		values.Set("client_secret", cfg.ClientSecret)
	}

	tokenResp, status, err := postForm(ctx, kit.Ternary(cfg.SkipTlsVerify, s.insecureHttpClient, s.httpClient), tokenEndpoint, values)
	if status == 0 {
		slog.ErrorContext(ctx, "ExchangeDeviceToken: token request failed", "error", err)
		return nil, nil, fmt.Errorf("token request failed: %w", err)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("failed to decode token response: %w", err)
	}
	if status < 200 || status >= 300 {
		errMsg, ok := tokenResp["error"].(string)
		switch {
		case !ok:
			return nil, nil, fmt.Errorf("token endpoint returned status %d", status)
		case errMsg == "authorization_pending", errMsg == "slow_down", errMsg == "expired_token", errMsg == "access_denied":
			return nil, nil, errors.New(errMsg)
		default:
			return nil, nil, fmt.Errorf("token exchange failed: %s", errMsg)
		}
	}

	accessToken, _ := tokenResp["access_token"].(string)
	if accessToken == "" {
		return nil, nil, errors.New("invalid access_token in response")
	}

	token := &oauth2.Token{
		AccessToken:  accessToken,
		TokenType:    kit.As(tokenResp["token_type"], "Bearer"),
		RefreshToken: kit.As(tokenResp["refresh_token"], ""),
	}
	if expiresIn, ok := tokenResp["expires_in"].(float64); ok {
		token.Expiry = time.Now().Add(time.Duration(expiresIn) * time.Second)
	}
	if idToken, ok := tokenResp["id_token"].(string); ok {
		token = token.WithExtra(map[string]any{"id_token": idToken})
	}

	idToken, rawIDToken, err := s.verifyIDToken(ctx, provider, cfg, token, "")
	if err != nil {
		return nil, nil, err
	}

	return s.buildUserInfo(ctx, provider, cfg, token, idToken, rawIDToken)
}
