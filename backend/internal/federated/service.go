package federated

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/coreos/go-oidc/v3/oidc"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.uber.org/fx"
	"golang.org/x/sync/singleflight"

	kit "kit.getarcane.app"

	authInternal "getarcane.dev/arcane/v3/internal/auth"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/logging"
	arcaneoidc "getarcane.dev/arcane/v3/pkg/oidc"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

type (
	FederatedCredentialService struct {
		providerGroup   singleflight.Group
		exchanges       metric.Int64Counter
		db              *database.DB
		authService     *authInternal.AuthService
		tokens          *authInternal.TokenCache
		userService     *userInternal.UserService
		settingsService *settingsInternal.SettingsService
		eventService    *eventInternal.EventService
		roleService     *roleInternal.RoleService
		httpClient      *http.Client
		keySetManager   *arcaneoidc.KeySetManager
		keySets         map[string]oidc.KeySet
		providerMu      sync.RWMutex
	}

	FederatedCredentialServiceParams struct {
		fx.In

		DB              *database.DB
		AuthService     *authInternal.AuthService
		TokenCache      *authInternal.TokenCache
		UserService     *userInternal.UserService
		SettingsService *settingsInternal.SettingsService
		EventService    *eventInternal.EventService
		HTTPClient      *http.Client
		KeySetManager   *arcaneoidc.KeySetManager
		RoleService     *roleInternal.RoleService
	}

	CredentialUpdate struct {
		Submitted map[string]bool
		Request   types.FederatedCredential
	}
)

const (
	federatedCredentialLastUsedWriteWindow = 5 * time.Minute
	federatedBackgroundTimeout             = 30 * time.Second
	defaultFederatedSubjectClaim           = "sub"
)

var errInvalidGrant = common.Classify(common.ErrFederatedCredentialInvalidGrant, errors.New("invalid federated token grant"))

func NewFederatedCredentialService(p FederatedCredentialServiceParams) *FederatedCredentialService {
	client := httpx.NewHTTPClient(httpx.ClientConfig{
		Timeout:             15 * time.Second,
		MaxIdleConnsPerHost: 32,
	})
	if p.HTTPClient != nil {
		copied := *p.HTTPClient
		client = &copied
	}
	client.Transport = otelhttp.NewTransport(client.Transport)

	exchanges, err := otel.Meter(logging.InstrumentationName).Int64Counter("arcane.federated.token_exchanges",
		metric.WithDescription("Federated credential token exchanges by outcome"), metric.WithUnit("{exchange}"))
	if err != nil {
		otel.Handle(err)
	}

	return &FederatedCredentialService{
		db:              p.DB,
		authService:     p.AuthService,
		tokens:          p.TokenCache,
		userService:     p.UserService,
		settingsService: p.SettingsService,
		eventService:    p.EventService,
		httpClient:      client,
		keySetManager:   p.KeySetManager,
		roleService:     p.RoleService,
		keySets:         make(map[string]oidc.KeySet),
		exchanges:       exchanges,
	}
}

func (s *FederatedCredentialService) Create(ctx context.Context, callerPerms *authz.PermissionSet, req types.FederatedCredential) (*types.FederatedCredential, error) {
	normalized, err := normalizeFederatedCredential(req)
	if err != nil {
		return nil, err
	}

	var created database.GetFederatedCredentialRow
	err = s.db.InTx(ctx, func(tx *database.Queries) error {
		if lockErr := s.roleService.LockGlobalAdminGuard(ctx, tx); lockErr != nil {
			return lockErr
		}
		if grantErr := s.validateRoleGrant(ctx, tx, callerPerms, normalized.RoleID, normalized.EnvironmentID); grantErr != nil {
			return grantErr
		}
		id, createErr := createWithServiceUser(ctx, tx, "svc_federated_"+strings.ReplaceAll(uuid.New().String(), "-", ""), new("Federated: "+normalized.Name), normalized)
		if createErr != nil {
			return createErr
		}
		if created, createErr = tx.GetFederatedCredential(ctx, id); createErr != nil {
			return credentialLoadError(createErr)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.roleService.InvalidateUser(created.FederatedCredential.IdentityUserID)
	return new(toFederatedCredentialDTO(created)), nil
}

func (s *FederatedCredentialService) List(ctx context.Context, params pagination.QueryParams) ([]types.FederatedCredential, pagination.Response, error) {
	var search *string
	if term := strings.TrimSpace(params.Search); term != "" {
		search = new("%" + term + "%")
	}
	offset, limit := params.OffsetLimit()
	rows, err := s.db.ListFederatedCredentials(ctx, database.ListFederatedCredentialsParams{
		Search:    search,
		SortDesc:  kit.Ternary(params.Order == pagination.SortDesc, params.Sort, ""),
		SortAsc:   kit.Ternary(params.Order == pagination.SortDesc, "", params.Sort),
		PageSize:  kit.Ternary(limit < 0, math.MaxInt64, int64(limit)),
		PageStart: int64(offset),
	})
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("failed to paginate federated credentials: %w", err)
	}
	totalItems := kit.FromPtr(params.KnownTotal)
	if params.NeedsCount() {
		totalItems = int64(len(rows))
		if offset > 0 || len(rows) == limit {
			if totalItems, err = s.db.CountFederatedCredentials(ctx, search); err != nil {
				return nil, pagination.Response{}, fmt.Errorf("failed to paginate federated credentials: %w", err)
			}
		}
	}
	rows, response := pagination.Page(params.Params, rows, totalItems)

	result := make([]types.FederatedCredential, len(rows))
	for i := range rows {
		result[i] = toFederatedCredentialDTO(database.GetFederatedCredentialRow(rows[i]))
	}
	return result, response, nil
}

func (s *FederatedCredentialService) Get(ctx context.Context, id string) (*types.FederatedCredential, error) {
	credential, err := s.db.GetFederatedCredential(ctx, id)
	if err != nil {
		return nil, credentialLoadError(err)
	}
	return new(toFederatedCredentialDTO(credential)), nil
}

func (s *FederatedCredentialService) Update(ctx context.Context, callerPerms *authz.PermissionSet, id string, change CredentialUpdate) (*types.FederatedCredential, error) {
	var stored database.GetFederatedCredentialRow
	var roleChanged, revokeActiveSessions bool
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		if err := s.roleService.LockGlobalAdminGuard(ctx, tx); err != nil {
			return err
		}
		credential, err := tx.GetFederatedCredentialForUpdate(ctx, id)
		if err != nil {
			return credentialLoadError(err)
		}
		normalized, err := normalizeFederatedCredential(types.FederatedCredential{
			Name:            kit.Ternary(change.Submitted["name"], change.Request.Name, credential.Name),
			Description:     kit.Ternary(change.Submitted["description"], change.Request.Description, credential.Description),
			Enabled:         kit.Ternary(change.Submitted["enabled"], change.Request.Enabled, credential.Enabled),
			IssuerURL:       kit.Ternary(change.Submitted["issuerUrl"], change.Request.IssuerURL, credential.IssuerURL),
			Audiences:       kit.Ternary(change.Submitted["audiences"], change.Request.Audiences, []string(credential.Audiences)),
			SubjectClaim:    kit.Ternary(change.Submitted["subjectClaim"], change.Request.SubjectClaim, credential.SubjectClaim),
			SubjectMatch:    kit.Ternary(change.Submitted["subjectMatch"], change.Request.SubjectMatch, credential.SubjectMatch),
			MatchType:       kit.Ternary(change.Submitted["matchType"], change.Request.MatchType, credential.MatchType),
			RoleID:          kit.Ternary(change.Submitted["roleId"], change.Request.RoleID, credential.RoleID),
			EnvironmentID:   kit.Ternary(change.Submitted["environmentId"], change.Request.EnvironmentID, credential.EnvironmentID),
			TokenTTLSeconds: kit.Ternary(change.Submitted["tokenTtlSeconds"], change.Request.TokenTTLSeconds, credential.TokenTTLSeconds),
			ExpiresAt:       kit.Ternary(change.Submitted["expiresAt"], change.Request.ExpiresAt, credential.ExpiresAt),
		})
		if err != nil {
			return err
		}
		if grantErr := s.validateRoleGrant(ctx, tx, callerPerms, normalized.RoleID, normalized.EnvironmentID); grantErr != nil {
			return grantErr
		}

		now := time.Now().UTC()
		roleChanged = normalized.RoleID != credential.RoleID || kit.FromPtr(normalized.EnvironmentID) != kit.FromPtr(credential.EnvironmentID)
		if roleChanged {
			if clearErr := tx.DeleteUserAssignments(ctx, database.DeleteUserAssignmentsParams{ //exhaustruct:enforce
				UserID: credential.IdentityUserID,
				Source: roleInternal.RoleAssignmentSourceManual,
			}); clearErr != nil {
				return fmt.Errorf("failed to clear federated role assignment: %w", clearErr)
			}
			//exhaustruct:enforce
			if assignErr := tx.CreateUserAssignment(ctx, database.CreateUserAssignmentParams{
				ID:            uuid.New().String(),
				UserID:        credential.IdentityUserID,
				RoleID:        normalized.RoleID,
				EnvironmentID: normalized.EnvironmentID,
				Source:        roleInternal.RoleAssignmentSourceManual,
				CreatedAt:     now,
				UpdatedAt:     &now,
				ResourceType:  nil,
				ResourceID:    nil,
			}); assignErr != nil {
				return fmt.Errorf("failed to update federated role assignment: %w", assignErr)
			}
		}
		//exhaustruct:enforce
		if saveErr := tx.SaveFederatedCredential(ctx, database.SaveFederatedCredentialParams{
			ID:              credential.ID,
			Name:            normalized.Name,
			Description:     normalized.Description,
			Enabled:         normalized.Enabled,
			IssuerURL:       normalized.IssuerURL,
			Audiences:       normalized.Audiences,
			SubjectClaim:    normalized.SubjectClaim,
			SubjectMatch:    normalized.SubjectMatch,
			MatchType:       normalized.MatchType,
			RoleID:          normalized.RoleID,
			EnvironmentID:   normalized.EnvironmentID,
			IdentityUserID:  credential.IdentityUserID,
			TokenTTLSeconds: normalized.TokenTTLSeconds,
			LastUsedAt:      credential.LastUsedAt,
			ExpiresAt:       normalized.ExpiresAt,
			CreatedAt:       credential.CreatedAt,
			UpdatedAt:       &now,
		}); saveErr != nil {
			return fmt.Errorf("failed to update federated credential: %w", saveErr)
		}
		revokeActiveSessions = credential.Enabled && !normalized.Enabled
		if revokeActiveSessions {
			if revokeErr := tx.RevokeFederatedSessions(ctx, database.RevokeFederatedSessionsParams{ //exhaustruct:enforce
				Now:                   new(time.Now()),
				UserID:                credential.IdentityUserID,
				FederatedCredentialID: &credential.ID,
			}); revokeErr != nil {
				return fmt.Errorf("failed to revoke federated credential sessions: %w", revokeErr)
			}
		}
		if stored, err = tx.GetFederatedCredential(ctx, id); err != nil {
			return credentialLoadError(err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if roleChanged {
		s.roleService.InvalidateUser(stored.FederatedCredential.IdentityUserID)
	}
	if revokeActiveSessions || roleChanged {
		s.tokens.InvalidateUser(stored.FederatedCredential.IdentityUserID)
	}
	return new(toFederatedCredentialDTO(stored)), nil
}

func (s *FederatedCredentialService) Delete(ctx context.Context, id string) error {
	var credential database.FederatedCredential
	err := s.db.InTx(ctx, func(tx *database.Queries) (err error) {
		if credential, err = tx.GetFederatedCredentialForUpdate(ctx, id); err != nil {
			return credentialLoadError(err)
		}
		if err = tx.DeleteUser(ctx, credential.IdentityUserID); err != nil {
			return fmt.Errorf("failed to delete federated service user: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.userService.InvalidateUser(credential.IdentityUserID)
	s.roleService.InvalidateUser(credential.IdentityUserID)
	s.tokens.InvalidateUser(credential.IdentityUserID)
	return nil
}

func (s *FederatedCredentialService) ExchangeToken(ctx context.Context, req types.TokenExchangeRequest) (_ *types.FederatedTokenResponse, err error) {
	ctx, span := otel.Tracer(logging.InstrumentationName).Start(ctx, "federated.token_exchange")
	claims := arcaneoidc.ParseJWTClaims(req.SubjectToken)
	issuer := ""
	subject := ""
	var audiences []string
	if claims != nil {
		issuer = kit.ToString(arcaneoidc.GetByPath(claims, "iss").OrEmpty())
		subject = kit.ToString(arcaneoidc.GetByPath(claims, "sub").OrEmpty())
		audiences = kit.Unique(kit.TrimNonEmpty(kit.Collect(arcaneoidc.GetByPath(claims, "aud").OrEmpty(), func(item any) string { return kit.As(item, "") })))
	}

	logResult := "failure"
	logReason := ""
	var credentialID, credentialName, userID, username string
	defer func() {
		outcome := []attribute.KeyValue{attribute.String("arcane.federated.outcome", logResult), attribute.String("arcane.federated.reason", logReason)}
		s.exchanges.Add(context.WithoutCancel(ctx), 1, metric.WithAttributes(outcome...))
		span.SetAttributes(append(outcome, attribute.String("arcane.federated.issuer", issuer), attribute.String("arcane.federated.credential_id", credentialID))...)
		logging.EndSpan(span, err)

		slog.InfoContext(ctx, "Federated credential token exchange",
			"result", logResult,
			"reason", logReason,
			"issuer", issuer,
			"subject", subject,
			"audiences", audiences,
			"credentialId", credentialID,
		)
		severity := eventInternal.EventSeverityInfo
		title := "Federated credential token exchange"
		if logResult != "success" {
			severity = eventInternal.EventSeverityWarning
			title = "Federated credential token exchange rejected"
		}
		eventRequest := eventInternal.CreateEventRequest{
			Type:         eventInternal.EventTypeFederatedExchange,
			Severity:     severity,
			Title:        title,
			Description:  "Workload identity federation token exchange",
			ResourceType: new("federated_credential"),
			ResourceID:   kit.NonZeroPtr(strings.TrimSpace(credentialID)),
			ResourceName: kit.NonZeroPtr(strings.TrimSpace(credentialName)),
			UserID:       kit.NonZeroPtr(strings.TrimSpace(userID)),
			Username:     kit.NonZeroPtr(strings.TrimSpace(username)),
			Metadata: database.JSON{
				"action":       "federated_token_exchange",
				"result":       logResult,
				"reason":       logReason,
				"issuer":       issuer,
				"subject":      subject,
				"audiences":    audiences,
				"credentialId": credentialID,
			},
		}
		go func() {
			bgCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), federatedBackgroundTimeout)
			defer cancel()
			if _, eventErr := s.eventService.CreateEvent(bgCtx, eventRequest); eventErr != nil {
				slog.WarnContext(bgCtx, "failed to audit federated credential token exchange", "error", eventErr)
			}
		}()
	}()

	invalidRequest := req.GrantType != types.TokenExchangeGrantType || strings.TrimSpace(req.SubjectToken) == "" ||
		(req.SubjectTokenType != types.SubjectTokenTypeJWT && req.SubjectTokenType != types.SubjectTokenTypeIDToken) ||
		(req.RequestedTokenType != "" && req.RequestedTokenType != types.RequestedTokenTypeAccessJWT)
	if invalidRequest {
		logReason = "invalid_request"
		return nil, common.Classify(common.ErrFederatedCredentialInvalidRequest, errors.New("invalid federated token exchange request"))
	}
	if issuer == "" {
		logReason = "missing_issuer"
		return nil, errInvalidGrant
	}

	credentials, findErr := s.db.ListEnabledFederatedCredentials(ctx, strings.TrimSuffix(issuer, "/"))
	if findErr != nil {
		logReason = "credential_lookup_failed"
		return nil, fmt.Errorf("failed to list federated credentials for issuer: %w", findErr)
	}
	now := time.Now()
	credentials = slices.DeleteFunc(credentials, func(credential database.FederatedCredential) bool {
		return credential.ExpiresAt != nil && now.After(*credential.ExpiresAt)
	})
	slices.SortFunc(credentials, func(a, b database.FederatedCredential) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	if len(credentials) == 0 {
		logReason = "issuer_not_allowed"
		return nil, errInvalidGrant
	}

	verifiedToken, verifiedClaims, err := s.verifySubjectToken(ctx, issuer, req.SubjectToken)
	if err != nil {
		logReason = "token_verification_failed"
		return nil, common.Classify(common.ErrFederatedCredentialInvalidGrant, fmt.Errorf("invalid federated token grant: %w", err))
	}
	if subject == "" {
		subject = kit.ToString(arcaneoidc.GetByPath(verifiedClaims, defaultFederatedSubjectClaim).OrEmpty())
	}
	if len(audiences) == 0 {
		audiences = append([]string{}, verifiedToken.Audience...)
	}

	matchIndex := slices.IndexFunc(credentials, func(credential database.FederatedCredential) bool {
		return credentialMatchesToken(&credential, verifiedToken.Audience, verifiedClaims)
	})
	if matchIndex < 0 {
		logReason = "no_matching_credential"
		return nil, errInvalidGrant
	}
	credential := &credentials[matchIndex]
	credentialID, credentialName = credential.ID, credential.Name
	logReason = "token_replay_rejected"
	now = time.Now().UTC()
	if pruneErr := s.db.DeleteExpiredFederatedTokenReplays(ctx, now); pruneErr != nil {
		return nil, fmt.Errorf("failed to prune federated token replay records: %w", pruneErr)
	}
	tokenID := strings.TrimSpace(kit.ToString(arcaneoidc.GetByPath(verifiedClaims, "jti").OrEmpty()))
	tokenKind := "jti"
	if tokenID == "" {
		tokenID = req.SubjectToken
		tokenKind = "token"
	}
	//exhaustruct:enforce
	replayErr := s.db.CreateFederatedTokenReplay(ctx, database.CreateFederatedTokenReplayParams{
		ID:        uuid.New().String(),
		TokenHash: kit.SHA256Hex(issuer + "\x00" + tokenKind + "\x00" + tokenID),
		IssuerURL: issuer,
		ExpiresAt: verifiedToken.Expiry.UTC(),
		CreatedAt: now,
		UpdatedAt: &now,
	})
	if database.IsDuplicateKeyError(s.db.DB, replayErr) {
		return nil, errInvalidGrant
	}
	if replayErr != nil {
		return nil, fmt.Errorf("failed to record federated token replay guard: %w", replayErr)
	}
	if time.Now().After(verifiedToken.Expiry) {
		return nil, errInvalidGrant
	}

	identityUser, err := s.userService.GetUserByID(ctx, credential.IdentityUserID)
	if err != nil {
		logReason = "identity_user_missing"
		return nil, common.Classify(common.ErrFederatedCredentialInvalidGrant, fmt.Errorf("invalid federated token grant: %w", err))
	}
	if identityUser.Disabled {
		logReason = "identity_user_disabled"
		return nil, common.Classify(common.ErrFederatedCredentialInvalidGrant, errors.New("invalid federated token grant: identity user is disabled"))
	}
	userID, username = identityUser.ID, identityUser.Username

	tokenPair, err := s.authService.IssueFederatedToken(ctx, identityUser, credential.ID, credential.TokenTTLSeconds)
	if err != nil {
		logReason = "token_issue_failed"
		return nil, err
	}

	if time.Since(kit.FromPtr(credential.LastUsedAt)) > federatedCredentialLastUsedWriteWindow {
		go func() {
			bgCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), federatedBackgroundTimeout)
			defer cancel()
			usedAt := time.Now().UTC()
			if lastUsedErr := s.db.SetFederatedCredentialLastUsed(bgCtx, database.SetFederatedCredentialLastUsedParams{ //exhaustruct:enforce
				Now:        &usedAt,
				ID:         credential.ID,
				UsedBefore: new(usedAt.Add(-federatedCredentialLastUsedWriteWindow)),
			}); lastUsedErr != nil {
				slog.WarnContext(bgCtx, "failed to update federated credential last_used_at", "credentialId", credential.ID, "error", lastUsedErr)
			}
		}()
	}

	logResult = "success"
	logReason = "matched"
	return &types.FederatedTokenResponse{
		AccessToken:     tokenPair.AccessToken,
		TokenType:       "Bearer",
		ExpiresIn:       max(int(time.Until(tokenPair.ExpiresAt).Seconds()), 0),
		IssuedTokenType: types.IssuedTokenTypeAccessToken,
	}, nil
}

func (s *FederatedCredentialService) verifySubjectToken(ctx context.Context, issuer, rawToken string) (*oidc.IDToken, map[string]any, error) {
	s.providerMu.RLock()
	keySet := s.keySets[issuer]
	s.providerMu.RUnlock()
	if keySet == nil {
		value, err, _ := s.providerGroup.Do(issuer, func() (any, error) {
			providerCtx := oidc.ClientContext(context.WithoutCancel(ctx), s.httpClient)
			provider, err := oidc.NewProvider(providerCtx, issuer)
			if err != nil {
				return nil, fmt.Errorf("failed to discover federated issuer: %w", err)
			}

			var metadata struct {
				JWKSURL string `json:"jwks_uri"`
			}
			if claimsErr := provider.Claims(&metadata); claimsErr != nil {
				return nil, fmt.Errorf("failed to read federated issuer metadata: %w", claimsErr)
			}
			if metadata.JWKSURL == "" {
				return nil, errors.New("federated issuer metadata is missing jwks_uri")
			}

			discovered, err := s.keySetManager.KeySet(context.WithoutCancel(ctx), s.httpClient, metadata.JWKSURL)
			if err != nil {
				return nil, fmt.Errorf("failed to configure federated issuer JWK set: %w", err)
			}
			s.providerMu.Lock()
			s.keySets[issuer] = discovered
			s.providerMu.Unlock()
			return discovered, nil
		})
		if err != nil {
			return nil, nil, err
		}
		if keySet, _ = value.(oidc.KeySet); keySet == nil {
			return nil, nil, errors.New("federated issuer discovery returned invalid key set")
		}
	}

	verifier := oidc.NewVerifier(issuer, keySet, &oidc.Config{
		SkipClientIDCheck:    true,
		SupportedSigningAlgs: arcaneoidc.SupportedSigningAlgs(),
	})
	idToken, err := verifier.Verify(oidc.ClientContext(ctx, s.httpClient), rawToken)
	if err != nil {
		return nil, nil, err
	}

	claims := map[string]any{}
	if claimsErr := idToken.Claims(&claims); claimsErr != nil {
		return nil, nil, claimsErr
	}
	return idToken, claims, nil
}

func credentialMatchesToken(credential *database.FederatedCredential, tokenAudiences []string, claims map[string]any) bool {
	audienceMatched := slices.ContainsFunc(credential.Audiences, func(audience string) bool {
		audience = strings.TrimSpace(audience)
		return audience != "" && slices.Contains(tokenAudiences, audience)
	})
	if !audienceMatched {
		return false
	}

	subjectClaim := cmp.Or(strings.TrimSpace(credential.SubjectClaim), defaultFederatedSubjectClaim)
	subject := kit.ToString(arcaneoidc.GetByPath(claims, subjectClaim).OrEmpty())
	if subject == "" {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(credential.MatchType), types.FederatedMatchTypeGlob) {
		return subject == credential.SubjectMatch
	}

	var expression strings.Builder
	expression.WriteString("^")
	for _, character := range credential.SubjectMatch {
		switch character {
		case '*':
			expression.WriteString(".*")
		case '?':
			expression.WriteByte('.')
		default:
			expression.WriteString(regexp.QuoteMeta(string(character)))
		}
	}
	expression.WriteString("$")
	matched, err := regexp.MatchString(expression.String(), subject)
	return err == nil && matched
}
