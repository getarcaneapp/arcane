package passkey

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	sessionInternal "getarcane.dev/arcane/v3/internal/session"
	"getarcane.dev/arcane/v3/resources"
	"getarcane.dev/types/v3"
)

type (
	// The matching SessionData remains in passkey_ceremonies.
	PasskeyChallenge struct {
		ExpiresAt     time.Time
		Options       any
		CeremonyID    string
		TransactionID string
	}

	AuthenticationCompletion struct {
		User   *database.User
		Meta   types.SessionMeta
		Source string
	}

	PasskeyService struct {
		initErr        error
		db             *database.DB
		webAuthn       *webauthn.WebAuthn
		invalidateUser func(string)
		rpID           string
	}

	webAuthnUser struct {
		model              database.User
		credentialModelIDs map[string]string
		credentials        []webauthn.Credential
	}

	FinishRegistrationRequest struct {
		UserID     string
		SessionID  string
		CeremonyID string
		Name       string
		Payload    []byte
	}

	RenamePasskeyRequest struct {
		UserID      string
		PasskeyID   string
		Name        string
		SessionID   string
		StepUpToken string
	}

	DeletePasskeyRequest struct {
		UserID              string
		PasskeyID           string
		SessionID           string
		StepUpToken         string
		OidcFallbackAllowed bool
	}
)

const (
	passkeyCeremonyPurposeLogin        = "login"
	passkeyCeremonyPurposeMFA          = "mfa"
	passkeyCeremonyPurposeRegistration = "registration"
	passkeyCeremonyPurposeStepUp       = "step_up"
	passkeyCeremonyPurposeTOTP         = "totp"
	authTransactionKindMFA             = "mfa"
	authTransactionKindStepUp          = "step_up"
	authTransactionKindMobilePasskey   = "mobile_passkey"
	authTransactionPending             = "pending"
	authTransactionCompleted           = "completed"
	passkeyCeremonyTTL                 = 5 * time.Minute
	passkeyStepUpTTL                   = 5 * time.Minute
	maxPasskeyPayloadBytes             = 256 * 1024
	maxPasskeyNameRunes                = 128
	recoveryCodeCount                  = 10
)

var (
	ErrPasskeyServiceUnavailable = errors.New("passkey service is unavailable")
	ErrPasskeyCeremony           = errors.New("invalid or expired passkey ceremony")
	ErrPasskeyTransaction        = errors.New("invalid or expired authentication transaction")
	ErrPasskeyResponse           = errors.New("invalid passkey response")
	ErrPasskeyNotFound           = errors.New("passkey not found")
	ErrPasskeyExists             = errors.New("passkey already registered")
	ErrPasskeyStepUpRequired     = errors.New("fresh step-up authentication is required")
	ErrPasskeyMFAEnabled         = errors.New("MFA must be disabled first")
	ErrPasskeyMFAAlreadyEnabled  = errors.New("MFA is already enabled")
	ErrPasskeyMFANotEnabled      = errors.New("MFA is not enabled")
	ErrPasskeyNoCredential       = errors.New("no passkeys are registered")
	ErrPasskeyLastCredential     = errors.New("cannot remove the last usable authentication method")
	ErrPasskeyRecoveryCode       = errors.New("invalid recovery code")
	ErrPasskeyName               = errors.New("invalid passkey name")
	authenticatorNamesOnce       sync.Once
	authenticatorNames           map[string]string
)

func NewPasskeyService(db *database.DB, cfg *config.Config, invalidateUser func(string)) *PasskeyService {
	parsedURL, err := url.Parse(strings.TrimSpace(cfg.GetAppURL()))
	if err != nil || parsedURL.Scheme == "" || parsedURL.Host == "" {
		initErr := errors.New("invalid ARCANE_APP_URL for WebAuthn")
		if err != nil {
			initErr = fmt.Errorf("invalid ARCANE_APP_URL for WebAuthn: %w", err)
		}
		return &PasskeyService{db: db, invalidateUser: invalidateUser, initErr: initErr}
	}

	origin := parsedURL.Scheme + "://" + parsedURL.Host
	rpID := parsedURL.Hostname()
	if rpID == "" {
		return &PasskeyService{
			db:             db,
			invalidateUser: invalidateUser,
			initErr:        errors.New("ARCANE_APP_URL has no WebAuthn relying-party host"),
		}
	}

	wa, initErr := webauthn.New(&webauthn.Config{
		RPID:          rpID,
		RPDisplayName: "Arcane",
		RPOrigins:     []string{origin},
		RPTopOrigins:  []string{origin},
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			RequireResidentKey: protocol.ResidentKeyRequired(),
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			UserVerification:   protocol.VerificationRequired,
		},
		AttestationPreference: protocol.PreferNoAttestation,
		Timeouts: webauthn.TimeoutsConfig{
			Login:        webauthn.TimeoutConfig{Enforce: true, Timeout: passkeyCeremonyTTL, TimeoutUVD: passkeyCeremonyTTL},
			Registration: webauthn.TimeoutConfig{Enforce: true, Timeout: passkeyCeremonyTTL, TimeoutUVD: passkeyCeremonyTTL},
		},
	})

	return &PasskeyService{
		db:             db,
		rpID:           rpID,
		webAuthn:       wa,
		invalidateUser: invalidateUser,
		initErr:        initErr,
	}
}

func (u *webAuthnUser) WebAuthnID() []byte {
	return []byte(u.model.ID)
}

func (u *webAuthnUser) WebAuthnName() string {
	return u.model.Username
}

func (u *webAuthnUser) WebAuthnDisplayName() string {
	if displayName := kit.FromPtr(u.model.DisplayName); strings.TrimSpace(displayName) != "" {
		return displayName
	}
	return u.model.Username
}

func (u *webAuthnUser) WebAuthnCredentials() []webauthn.Credential {
	return u.credentials
}

func (s *PasskeyService) loadWebAuthnUser(ctx context.Context, db *database.Queries, user database.User) (*webAuthnUser, error) {
	rows, err := db.ListPasskeys(ctx, database.ListPasskeysParams{UserID: user.ID, RpID: s.rpID}) //exhaustruct:enforce
	if err != nil {
		return nil, fmt.Errorf("failed to load passkeys: %w", err)
	}

	credentials := make([]webauthn.Credential, len(rows))
	credentialModelIDs := make(map[string]string, len(rows))
	for i := range rows {
		credentials[i] = credentialFromModel(rows[i])
		credentialModelIDs[string(rows[i].CredentialID)] = rows[i].ID
	}

	return &webAuthnUser{model: user, credentials: credentials, credentialModelIDs: credentialModelIDs}, nil
}

func credentialFromModel(row database.Passkey) webauthn.Credential {
	transports := make([]protocol.AuthenticatorTransport, len(row.Transports))
	for i, transport := range row.Transports {
		transports[i] = protocol.AuthenticatorTransport(transport)
	}

	flags := webauthn.NewCredentialFlags(0)
	flags.UserPresent = true
	flags.UserVerified = true
	flags.BackupEligible = row.BackupEligible
	flags.BackupState = row.BackupState

	return webauthn.Credential{
		ID:                append([]byte(nil), row.CredentialID...),
		PublicKey:         append([]byte(nil), row.PublicKey...),
		AttestationType:   kit.FromPtr(row.AttestationType),
		AttestationFormat: kit.FromPtr(row.AttestationFormat),
		Transport:         transports,
		Flags:             flags,
		Authenticator: webauthn.Authenticator{
			AAGUID:       append([]byte(nil), row.Aaguid...),
			SignCount:    row.SignCount,
			CloneWarning: row.CloneWarning,
			Attachment:   protocol.AuthenticatorAttachment(kit.FromPtr(row.AuthenticatorAttachment)),
		},
		Attestation: webauthn.CredentialAttestation{
			ClientDataJSON:     append([]byte(nil), row.AttestationClientDataJson...),
			ClientDataHash:     append([]byte(nil), row.AttestationClientDataHash...),
			AuthenticatorData:  append([]byte(nil), row.AttestationAuthenticatorData...),
			PublicKeyAlgorithm: kit.FromPtr(row.AttestationPublicKeyAlgorithm),
			Object:             append([]byte(nil), row.AttestationObject...),
		},
	}
}

func (s *PasskeyService) LoginAvailable(ctx context.Context) (bool, error) {
	if s.initErr != nil {
		return false, nil
	}

	available, err := s.db.PasskeyLoginAvailable(ctx, s.rpID)
	if err != nil {
		return false, fmt.Errorf("failed to check passkey login availability: %w", err)
	}
	return available, nil
}

func (s *PasskeyService) BeginPasskeyLogin(ctx context.Context) (*PasskeyChallenge, error) {
	if s.initErr != nil {
		return nil, ErrPasskeyServiceUnavailable
	}
	if err := s.sweepCeremonies(ctx); err != nil {
		return nil, err
	}

	assertion, localSession, err := s.webAuthn.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, fmt.Errorf("failed to begin passkey login: %w", err)
	}

	ceremony, err := s.createCeremony(ctx, s.db.Queries, passkeyCeremonyPurposeLogin, nil, nil, nil, localSession)
	if err != nil {
		return nil, err
	}

	return &PasskeyChallenge{
		CeremonyID: ceremony.ID,
		Options:    assertion.Response,
		ExpiresAt:  ceremony.ExpiresAt,
	}, nil
}

func (s *PasskeyService) BeginMFAAuthentication(ctx context.Context, user *database.User, meta types.SessionMeta, source string) (*types.MFAChallenge, error) {
	if err := s.sweepCeremonies(ctx); err != nil {
		return nil, err
	}
	checkedPassword := kit.Ternary(source == sessionInternal.UserSessionSourceLocal, new(kit.SHA256Hex(user.PasswordHash)), nil)
	transaction := newAuthTransaction(user.ID, authTransactionKindMFA, source, meta, nil, checkedPassword)
	var challenge *types.MFAChallenge
	err := s.db.InTx(ctx, func(tx *database.Queries) (err error) {
		if _, lockErr := tx.GetUserIDForUpdate(ctx, user.ID); lockErr != nil {
			return fmt.Errorf("failed to lock user for MFA: %w", lockErr)
		}
		if createErr := tx.CreateAuthTransaction(ctx, database.CreateAuthTransactionParams(*transaction)); createErr != nil {
			return fmt.Errorf("failed to create MFA transaction: %w", createErr)
		}
		challenge, err = s.beginMFAInTx(ctx, tx, transaction)
		return err
	})
	if err != nil {
		return nil, err
	}
	return challenge, nil
}

func (s *PasskeyService) BeginMFAForTransaction(ctx context.Context, transactionID string) (*types.MFAChallenge, error) {
	if s.initErr != nil {
		return nil, ErrPasskeyServiceUnavailable
	}
	if err := s.sweepCeremonies(ctx); err != nil {
		return nil, err
	}
	transaction, err := loadPendingTransaction(ctx, s.db.Queries, transactionID, authTransactionKindMFA)
	if err != nil {
		return nil, err
	}
	var challenge *types.MFAChallenge
	err = s.db.InTx(ctx, func(tx *database.Queries) (err error) {
		if _, lockErr := tx.GetUserIDForUpdate(ctx, transaction.UserID); lockErr != nil {
			return fmt.Errorf("failed to lock user for MFA: %w", lockErr)
		}
		// A transaction has one active assertion at a time. Replacing an older
		// pending ceremony prevents a client from accumulating reusable challenges.
		if deleteErr := tx.DeleteTransactionCeremonies(ctx, &transaction.ID); deleteErr != nil {
			return fmt.Errorf("failed to replace MFA ceremony: %w", deleteErr)
		}
		challenge, err = s.beginMFAInTx(ctx, tx, transaction)
		return err
	})
	if err != nil {
		return nil, err
	}
	return challenge, nil
}

func (s *PasskeyService) beginMFAInTx(ctx context.Context, tx *database.Queries, transaction *database.AuthTransaction) (*types.MFAChallenge, error) {
	adapter, err := s.loadWebAuthnUser(ctx, tx, database.User{ID: transaction.UserID})
	if err != nil {
		return nil, err
	}
	totpEnrolled, err := tx.HasTOTP(ctx, transaction.UserID)
	if err != nil {
		return nil, fmt.Errorf("failed to check authenticator: %w", err)
	}
	if s.initErr != nil || len(adapter.credentials) == 0 {
		if !totpEnrolled {
			return nil, ErrPasskeyNoCredential
		}
		return &types.MFAChallenge{
			TransactionID: transaction.ID,
			Method:        sessionInternal.TOTPMFAMethod,
			Methods:       []string{sessionInternal.TOTPMFAMethod},
			ExpiresAt:     transaction.ExpiresAt,
		}, nil
	}

	assertion, webSession, err := s.webAuthn.BeginLogin(adapter, webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, fmt.Errorf("failed to begin MFA passkey ceremony: %w", err)
	}

	ceremony, err := s.createCeremony(ctx, tx, passkeyCeremonyPurposeMFA, &transaction.UserID, nil, &transaction.ID, webSession)
	if err != nil {
		return nil, err
	}

	return &types.MFAChallenge{
		TransactionID: transaction.ID,
		Method:        sessionInternal.PasskeyMFAMethod,
		Methods: kit.Ternary(totpEnrolled,
			[]string{sessionInternal.PasskeyMFAMethod, sessionInternal.TOTPMFAMethod},
			[]string{sessionInternal.PasskeyMFAMethod}),
		Options:   assertion.Response,
		ExpiresAt: ceremony.ExpiresAt,
	}, nil
}

func (s *PasskeyService) BeginStepUp(ctx context.Context, userID, sessionID string, meta types.SessionMeta) (*PasskeyChallenge, error) {
	if s.initErr != nil {
		return nil, ErrPasskeyServiceUnavailable
	}
	if err := s.sweepCeremonies(ctx); err != nil {
		return nil, err
	}

	var challenge *PasskeyChallenge
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		if _, err := tx.GetUserIDForUpdate(ctx, userID); err != nil {
			return fmt.Errorf("failed to lock user for step-up: %w", err)
		}
		if err := ensureActiveSession(ctx, tx, userID, sessionID); err != nil {
			return err
		}
		adapter, err := s.loadWebAuthnUser(ctx, tx, database.User{ID: userID})
		if err != nil {
			return err
		}
		if len(adapter.credentials) == 0 {
			return ErrPasskeyNoCredential
		}
		assertion, localSession, err := s.webAuthn.BeginLogin(adapter, webauthn.WithUserVerification(protocol.VerificationRequired))
		if err != nil {
			return fmt.Errorf("failed to begin step-up passkey ceremony: %w", err)
		}
		transaction := newAuthTransaction(userID, authTransactionKindStepUp, sessionInternal.UserSessionSourceLocal, meta, &sessionID, nil)
		if createErr := tx.CreateAuthTransaction(ctx, database.CreateAuthTransactionParams(*transaction)); createErr != nil {
			return fmt.Errorf("failed to create step-up transaction: %w", createErr)
		}
		ceremony, err := s.createCeremony(ctx, tx, passkeyCeremonyPurposeStepUp, &userID, &sessionID, &transaction.ID, localSession)
		if err != nil {
			return err
		}
		challenge = &PasskeyChallenge{
			CeremonyID:    ceremony.ID,
			TransactionID: transaction.ID,
			Options:       assertion.Response,
			ExpiresAt:     ceremony.ExpiresAt,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return challenge, nil
}

func (s *PasskeyService) BeginRegistration(ctx context.Context, userID, sessionID, stepUpToken string) (*PasskeyChallenge, error) {
	if s.initErr != nil {
		return nil, ErrPasskeyServiceUnavailable
	}
	if err := s.sweepCeremonies(ctx); err != nil {
		return nil, err
	}

	var challenge *PasskeyChallenge
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		user, err := foundUser(tx.GetUserForUpdate(ctx, userID))
		if err != nil {
			return err
		}
		adapter, err := s.loadWebAuthnUser(ctx, tx, *user)
		if err != nil {
			return err
		}
		if authorizeErr := authorizeEnrollment(ctx, tx, user, len(adapter.credentials), sessionID, stepUpToken); authorizeErr != nil {
			return authorizeErr
		}
		creation, localSession, err := s.webAuthn.BeginRegistration(
			adapter,
			webauthn.WithCredentialParameters(webauthn.CredentialParametersPQCRecommendedL3()),
			webauthn.WithExclusions(webauthn.Credentials(adapter.credentials).CredentialDescriptors()),
			webauthn.WithExtensions(webauthn.WithExtensionCredProps()),
			webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
		)
		if err != nil {
			return fmt.Errorf("failed to begin passkey registration: %w", err)
		}
		ceremony, err := s.createCeremony(ctx, tx, passkeyCeremonyPurposeRegistration, &userID, &sessionID, nil, localSession)
		if err != nil {
			return err
		}
		challenge = &PasskeyChallenge{CeremonyID: ceremony.ID, Options: creation.Response, ExpiresAt: ceremony.ExpiresAt}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return challenge, nil
}

func (s *PasskeyService) FinishRegistration(ctx context.Context, req FinishRegistrationRequest) (*types.PasskeySummary, error) {
	if s.initErr != nil {
		return nil, ErrPasskeyServiceUnavailable
	}
	if len(req.Payload) == 0 || len(req.Payload) > maxPasskeyPayloadBytes {
		return nil, ErrPasskeyResponse
	}

	ceremony, err := usableCeremony(s.db.ConsumePasskeyCeremony(ctx, database.ConsumePasskeyCeremonyParams{ //exhaustruct:enforce
		Now:     new(time.Now().UTC()),
		ID:      req.CeremonyID,
		Purpose: passkeyCeremonyPurposeRegistration,
	}))
	if err != nil {
		return nil, err
	}
	if kit.PointerToOption(ceremony.UserID) != kit.Some(req.UserID) || kit.PointerToOption(ceremony.SessionID) != kit.Some(req.SessionID) {
		return nil, ErrPasskeyCeremony
	}

	var localSession webauthn.SessionData
	if unmarshalErr := json.Unmarshal([]byte(ceremony.SessionData), &localSession); unmarshalErr != nil {
		return nil, ErrPasskeyCeremony
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(req.Payload)
	if err != nil {
		return nil, ErrPasskeyResponse
	}
	credential, err := s.webAuthn.CreateCredential(&webAuthnUser{model: database.User{ID: req.UserID}}, localSession, parsed)
	if err != nil {
		return nil, ErrPasskeyResponse
	}

	if strings.TrimSpace(req.Name) == "" {
		req.Name = defaultPasskeyName(credential.Authenticator.AAGUID)
	}
	req.Name, err = normalizePasskeyName(req.Name)
	if err != nil {
		return nil, err
	}

	var row *database.Passkey
	err = s.db.InTx(ctx, func(tx *database.Queries) error {
		if _, lockErr := tx.GetUserIDForUpdate(ctx, req.UserID); lockErr != nil {
			return fmt.Errorf("failed to lock user for passkey registration: %w", lockErr)
		}
		if sessionErr := ensureActiveSession(ctx, tx, req.UserID, req.SessionID); sessionErr != nil {
			return sessionErr
		}
		if discardErr := discardEnrollments(ctx, tx, ceremony); discardErr != nil {
			return discardErr
		}
		var persistErr error
		row, persistErr = s.persistCredential(ctx, tx, req.UserID, credential, req.Name)
		return persistErr
	})
	if err != nil {
		return nil, err
	}
	summary := passkeySummary(*row)
	return &summary, nil
}

func (s *PasskeyService) FinishPasskeyLogin(ctx context.Context, ceremonyID string, payload []byte) (*database.User, error) {
	if s.initErr != nil {
		return nil, ErrPasskeyServiceUnavailable
	}
	if len(payload) == 0 || len(payload) > maxPasskeyPayloadBytes {
		return nil, ErrPasskeyResponse
	}

	ceremony, err := usableCeremony(s.db.ConsumePasskeyCeremony(ctx, database.ConsumePasskeyCeremonyParams{ //exhaustruct:enforce
		Now:     new(time.Now().UTC()),
		ID:      ceremonyID,
		Purpose: passkeyCeremonyPurposeLogin,
	}))
	if err != nil {
		return nil, err
	}
	var localSession webauthn.SessionData
	if unmarshalErr := json.Unmarshal([]byte(ceremony.SessionData), &localSession); unmarshalErr != nil {
		return nil, ErrPasskeyCeremony
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(payload)
	if err != nil {
		slog.WarnContext(ctx, "passkey login validation failed", "stage", "parse", "error", err)
		return nil, ErrPasskeyResponse
	}
	normalizePasskeyAssertionExtensions(localSession.Extensions, parsed)

	var resolved *webAuthnUser
	user, credential, err := s.webAuthn.ValidatePasskeyLogin(func(_, userHandle []byte) (webauthn.User, error) {
		found, lookupErr := foundUser(s.db.GetUser(ctx, string(userHandle)))
		if lookupErr != nil {
			return nil, lookupErr
		}
		adapter, lookupErr := s.loadWebAuthnUser(ctx, s.db.Queries, *found)
		if lookupErr != nil {
			return nil, lookupErr
		}
		resolved = adapter
		return adapter, nil
	}, localSession, parsed)
	if err != nil || user == nil || credential == nil || resolved == nil {
		slog.WarnContext(ctx, "passkey login validation failed", "stage", "assertion", "error", err)
		return nil, ErrPasskeyResponse
	}
	if resolved.model.Disabled {
		return nil, common.ErrUserDisabled
	}
	if resolved.model.IsServiceAccount {
		return nil, ErrPasskeyResponse
	}

	if updateCredentialAfterAssertionErr := s.updateCredentialAfterAssertion(ctx, resolved, credential); updateCredentialAfterAssertionErr != nil {
		return nil, updateCredentialAfterAssertionErr
	}
	return &resolved.model, nil
}

func (s *PasskeyService) FinishMobilePasskeyLogin(ctx context.Context, ceremonyID string, payload []byte, codeChallenge string) (*types.MobilePasskeyCompletion, error) {
	codeChallenge, err := normalizeMobilePasskeyCodeChallenge(codeChallenge)
	if err != nil {
		return nil, err
	}
	user, err := s.FinishPasskeyLogin(ctx, ceremonyID, payload)
	if err != nil {
		return nil, err
	}

	transaction := newAuthTransaction(user.ID, authTransactionKindMobilePasskey, sessionInternal.UserSessionSourcePasskey, types.SessionMeta{}, nil, &codeChallenge)
	if createMobileTransactionErr := s.db.CreateAuthTransaction(ctx, database.CreateAuthTransactionParams(*transaction)); createMobileTransactionErr != nil {
		return nil, fmt.Errorf("failed to create mobile passkey transaction: %w", createMobileTransactionErr)
	}
	return &types.MobilePasskeyCompletion{TransactionID: transaction.ID, ExpiresAt: transaction.ExpiresAt}, nil
}

func (s *PasskeyService) ExchangeMobilePasskeyLogin(ctx context.Context, transactionID, codeVerifier string) (*database.User, error) {
	if s.initErr != nil {
		return nil, ErrPasskeyServiceUnavailable
	}
	codeChallenge, err := mobilePasskeyCodeChallenge(codeVerifier)
	if err != nil {
		return nil, err
	}

	transaction, err := loadPendingTransaction(ctx, s.db.Queries, transactionID, authTransactionKindMobilePasskey)
	if err != nil {
		return nil, err
	}
	if kit.FromPtr(transaction.SecretHash) != codeChallenge {
		return nil, ErrPasskeyTransaction
	}
	if completeErr := completeTransaction(ctx, s.db.Queries, transaction, transaction.SecretHash); completeErr != nil {
		return nil, completeErr
	}
	localUser, err := foundUser(s.db.GetUser(ctx, transaction.UserID))
	if err != nil {
		return nil, err
	}
	if localUser.IsServiceAccount {
		return nil, ErrPasskeyResponse
	}
	return localUser, nil
}

func (s *PasskeyService) FinishMFA(ctx context.Context, transactionID string, payload []byte) (*AuthenticationCompletion, error) {
	transaction, err := loadPendingTransaction(ctx, s.db.Queries, transactionID, authTransactionKindMFA)
	if err != nil {
		return nil, err
	}
	user, err := s.finishKnownUserAssertion(ctx, transaction, payload)
	if err != nil {
		return nil, err
	}
	if transaction.SecretHash != nil && *transaction.SecretHash != kit.SHA256Hex(user.PasswordHash) {
		return nil, ErrPasskeyTransaction
	}
	if completeTransactionErr := completeTransaction(ctx, s.db.Queries, transaction, transaction.SecretHash); completeTransactionErr != nil {
		return nil, completeTransactionErr
	}

	now := time.Now()
	return &AuthenticationCompletion{
		User:   user,
		Meta:   transactionSessionMeta(transaction, sessionInternal.PasskeyMFAMethod, &now),
		Source: transaction.Source,
	}, nil
}

func (s *PasskeyService) FinishRecoveryCode(ctx context.Context, transactionID, code string) (*AuthenticationCompletion, error) {
	normalized := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
	if normalized == "" {
		return nil, ErrPasskeyRecoveryCode
	}

	var transaction *database.AuthTransaction
	var owner *database.User
	err := s.db.InTx(ctx, func(tx *database.Queries) (err error) {
		if transaction, err = loadPendingTransaction(ctx, tx, transactionID, authTransactionKindMFA); err != nil {
			return err
		}
		if completeErr := completeTransaction(ctx, tx, transaction, transaction.SecretHash); completeErr != nil {
			return completeErr
		}
		now := time.Now().UTC()
		consumed, err := tx.ConsumeRecoveryCode(ctx, database.ConsumeRecoveryCodeParams{ //exhaustruct:enforce
			Now:      &now,
			UserID:   transaction.UserID,
			CodeHash: kit.SHA256Hex(normalized),
		})
		if err != nil {
			return fmt.Errorf("failed to consume recovery code: %w", err)
		}
		if consumed != 1 {
			return ErrPasskeyRecoveryCode
		}
		if owner, err = foundUser(tx.GetUser(ctx, transaction.UserID)); err != nil {
			return err
		}
		if owner.Disabled {
			return common.ErrUserDisabled
		}
		if transaction.SecretHash != nil && *transaction.SecretHash != kit.SHA256Hex(owner.PasswordHash) {
			return ErrPasskeyTransaction
		}
		if !time.Now().Before(transaction.ExpiresAt) {
			return ErrPasskeyTransaction
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	now := time.Now()
	return &AuthenticationCompletion{
		User:   owner,
		Meta:   transactionSessionMeta(transaction, sessionInternal.RecoveryCodeMFAMethod, &now),
		Source: transaction.Source,
	}, nil
}

func (s *PasskeyService) FinishStepUp(ctx context.Context, transactionID, sessionID string, payload []byte) (*types.StepUpGrant, error) {
	transaction, err := loadPendingTransaction(ctx, s.db.Queries, transactionID, authTransactionKindStepUp)
	if err != nil {
		return nil, err
	}
	if kit.PointerToOption(transaction.SessionID) != kit.Some(sessionID) {
		return nil, ErrPasskeyTransaction
	}
	if ensureActiveSessionErr := ensureActiveSession(ctx, s.db.Queries, transaction.UserID, sessionID); ensureActiveSessionErr != nil {
		return nil, ensureActiveSessionErr
	}
	if _, finishKnownUserAssertionErr := s.finishKnownUserAssertion(ctx, transaction, payload); finishKnownUserAssertionErr != nil {
		return nil, finishKnownUserAssertionErr
	}
	token := kit.RandomString(43)
	if completeErr := completeTransaction(ctx, s.db.Queries, transaction, new(kit.SHA256Hex(token))); completeErr != nil {
		return nil, completeErr
	}
	return &types.StepUpGrant{Token: token, ExpiresAt: transaction.ExpiresAt}, nil
}

func (s *PasskeyService) CreatePasswordStepUpGrant(ctx context.Context, userID, sessionID string) (*types.StepUpGrant, error) {
	if err := ensureActiveSession(ctx, s.db.Queries, userID, sessionID); err != nil {
		return nil, err
	}
	return s.createStepUpGrant(ctx, userID, sessionID)
}

func (s *PasskeyService) createStepUpGrant(ctx context.Context, userID, sessionID string) (*types.StepUpGrant, error) {
	token := kit.RandomString(43)
	now := time.Now().UTC()
	expiresAt := now.Add(passkeyStepUpTTL)
	if err := s.db.CreateAuthTransaction(ctx, database.CreateAuthTransactionParams{ //exhaustruct:enforce
		ID:          uuid.New().String(),
		Kind:        authTransactionKindStepUp,
		UserID:      userID,
		SessionID:   &sessionID,
		Source:      sessionInternal.UserSessionSourceLocal,
		UserAgent:   nil,
		IpAddress:   nil,
		SecretHash:  new(kit.SHA256Hex(token)),
		Status:      authTransactionCompleted,
		ExpiresAt:   expiresAt,
		CompletedAt: &now,
		CreatedAt:   now,
		UpdatedAt:   &now,
	}); err != nil {
		return nil, fmt.Errorf("failed to store step-up grant: %w", err)
	}
	return &types.StepUpGrant{Token: token, ExpiresAt: expiresAt}, nil
}

func verifyStepUpToken(ctx context.Context, db *database.Queries, userID, sessionID, token string) error {
	grant, err := db.GetStepUpGrant(ctx, database.GetStepUpGrantParams{ //exhaustruct:enforce
		UserID:     userID,
		SessionID:  &sessionID,
		Kind:       authTransactionKindStepUp,
		Status:     authTransactionCompleted,
		SecretHash: new(kit.SHA256Hex(strings.TrimSpace(token))),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return ErrPasskeyStepUpRequired
	}
	if err != nil {
		return fmt.Errorf("failed to verify step-up grant: %w", err)
	}
	if !time.Now().Before(grant.ExpiresAt) || sessionInternal.ValidateActive(&grant.UserSession) != nil {
		return ErrPasskeyStepUpRequired
	}
	return nil
}

func (s *PasskeyService) ListPasskeys(ctx context.Context, userID string) ([]types.PasskeySummary, error) {
	rows, err := s.db.ListPasskeys(ctx, database.ListPasskeysParams{UserID: userID, RpID: s.rpID}) //exhaustruct:enforce
	if err != nil {
		return nil, fmt.Errorf("failed to list passkeys: %w", err)
	}
	result := make([]types.PasskeySummary, len(rows))
	for i := range rows {
		result[i] = passkeySummary(rows[i])
	}
	return result, nil
}

func (s *PasskeyService) GetCapabilities(ctx context.Context, userID string, oidcEnabled bool) (*types.PasskeyCapabilities, error) {
	factors, err := s.loadFactors(ctx, s.db.Queries, userID)
	if err != nil {
		return nil, err
	}
	hasPassword := strings.TrimSpace(factors.PasswordHash) != ""
	hasOIDC := oidcEnabled && strings.TrimSpace(kit.FromPtr(factors.OidcSubjectID)) != ""
	return &types.PasskeyCapabilities{
		PasskeyMFAEnabled:          factors.PasskeyMfaEnabled,
		PasskeyCount:               int(factors.Passkeys),
		HasLocalPassword:           hasPassword,
		HasOIDCFallback:            hasOIDC,
		CanEnrollWithActiveSession: factors.Passkeys == 0 && !factors.PasskeyMfaEnabled,
		CanDeleteLastPasskey:       factors.Passkeys == 1 && (!factors.PasskeyMfaEnabled || factors.TotpEnrolled) && (hasPassword || hasOIDC),
		RequiresStepUp:             factors.Passkeys > 0 || factors.PasskeyMfaEnabled,
	}, nil
}

func (s *PasskeyService) RenamePasskey(ctx context.Context, req RenamePasskeyRequest) (*types.PasskeySummary, error) {
	if s.initErr != nil {
		return nil, ErrPasskeyServiceUnavailable
	}
	if err := verifyStepUpToken(ctx, s.db.Queries, req.UserID, req.SessionID, req.StepUpToken); err != nil {
		return nil, err
	}
	name, err := normalizePasskeyName(req.Name)
	if err != nil {
		return nil, err
	}
	row, err := s.db.RenamePasskey(ctx, database.RenamePasskeyParams{ //exhaustruct:enforce
		Name:      name,
		UpdatedAt: new(time.Now().UTC()),
		ID:        req.PasskeyID,
		UserID:    req.UserID,
		RpID:      s.rpID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrPasskeyNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to rename passkey: %w", err)
	}
	summary := passkeySummary(row)
	return &summary, nil
}

func (s *PasskeyService) DeletePasskey(ctx context.Context, req DeletePasskeyRequest) error {
	if s.initErr != nil {
		return ErrPasskeyServiceUnavailable
	}
	return s.db.InTx(ctx, func(tx *database.Queries) error {
		if _, err := tx.GetUserIDForUpdate(ctx, req.UserID); err != nil {
			return fmt.Errorf("failed to lock user for passkey deletion: %w", err)
		}
		if err := verifyStepUpToken(ctx, tx, req.UserID, req.SessionID, req.StepUpToken); err != nil {
			return err
		}
		factors, err := s.loadFactors(ctx, tx, req.UserID)
		if err != nil {
			return err
		}
		if factors.Passkeys <= 1 {
			if factors.PasskeyMfaEnabled && !factors.TotpEnrolled {
				return ErrPasskeyMFAEnabled
			}
			hasPassword := strings.TrimSpace(factors.PasswordHash) != ""
			hasOIDC := req.OidcFallbackAllowed && strings.TrimSpace(kit.FromPtr(factors.OidcSubjectID)) != ""
			if !hasPassword && !hasOIDC {
				return ErrPasskeyLastCredential
			}
		}
		deleted, err := tx.DeletePasskey(ctx, database.DeletePasskeyParams{ID: req.PasskeyID, UserID: req.UserID, RpID: s.rpID}) //exhaustruct:enforce
		if err != nil {
			return fmt.Errorf("failed to delete passkey: %w", err)
		}
		return kit.Ternary[error](deleted != 1, ErrPasskeyNotFound, nil)
	})
}

func (s *PasskeyService) GetMFAStatus(ctx context.Context, userID string) (*types.MFAStatus, error) {
	factors, err := s.loadFactors(ctx, s.db.Queries, userID)
	if err != nil {
		return nil, err
	}
	return &types.MFAStatus{
		Enabled:                factors.PasskeyMfaEnabled,
		TOTPEnabled:            factors.TotpEnrolled,
		PasskeyCount:           int(factors.Passkeys),
		RecoveryCodesRemaining: int(factors.RecoveryCodes),
	}, nil
}

func (s *PasskeyService) EnableMFA(ctx context.Context, userID, sessionID, stepUpToken string) ([]string, error) {
	codes, rows, err := generateRecoveryCodeRows(userID)
	if err != nil {
		return nil, err
	}
	err = s.db.InTx(ctx, func(tx *database.Queries) error {
		if _, lockErr := tx.GetUserIDForUpdate(ctx, userID); lockErr != nil {
			return fmt.Errorf("failed to lock user for MFA enable: %w", lockErr)
		}
		if verifyErr := verifyStepUpToken(ctx, tx, userID, sessionID, stepUpToken); verifyErr != nil {
			return verifyErr
		}
		factors, loadErr := s.loadFactors(ctx, tx, userID)
		if loadErr != nil {
			return loadErr
		}
		if factors.Passkeys == 0 {
			return ErrPasskeyNoCredential
		}
		if factors.PasskeyMfaEnabled {
			return ErrPasskeyMFAAlreadyEnabled
		}
		return enableMFAInTx(ctx, tx, userID, rows)
	})
	if err != nil {
		return nil, err
	}
	s.invalidateUser(userID)
	return codes, nil
}

func enableMFAInTx(ctx context.Context, tx *database.Queries, userID string, recoveryCodes []database.CreateRecoveryCodeParams) error {
	if err := tx.SetUserMFA(ctx, database.SetUserMFAParams{PasskeyMfaEnabled: true, UpdatedAt: new(time.Now().UTC()), ID: userID}); err != nil { //exhaustruct:enforce
		return fmt.Errorf("failed to enable MFA: %w", err)
	}
	return replaceRecoveryCodes(ctx, tx, userID, recoveryCodes)
}

func replaceRecoveryCodes(ctx context.Context, tx *database.Queries, userID string, recoveryCodes []database.CreateRecoveryCodeParams) error {
	if err := tx.DeleteRecoveryCodes(ctx, userID); err != nil {
		return fmt.Errorf("failed to replace recovery codes: %w", err)
	}
	if err := tx.InsertRows(ctx, (*database.Queries).CreateRecoveryCode, recoveryCodes); err != nil {
		return fmt.Errorf("failed to create recovery codes: %w", err)
	}
	return nil
}

func disableMFAInTx(ctx context.Context, tx *database.Queries, userID string) error {
	if err := tx.SetUserMFA(ctx, database.SetUserMFAParams{PasskeyMfaEnabled: false, UpdatedAt: new(time.Now().UTC()), ID: userID}); err != nil { //exhaustruct:enforce
		return fmt.Errorf("failed to disable MFA: %w", err)
	}
	if err := tx.DeleteRecoveryCodes(ctx, userID); err != nil {
		return fmt.Errorf("failed to delete recovery codes: %w", err)
	}
	if _, err := tx.DeleteTOTP(ctx, userID); err != nil {
		return fmt.Errorf("failed to delete authenticator: %w", err)
	}
	return nil
}

func (s *PasskeyService) DisableMFA(ctx context.Context, userID, sessionID, stepUpToken string) error {
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		user, err := tx.GetUserForUpdate(ctx, userID)
		if err != nil {
			return fmt.Errorf("failed to lock user for MFA disable: %w", err)
		}
		if verifyErr := verifyStepUpToken(ctx, tx, userID, sessionID, stepUpToken); verifyErr != nil {
			return verifyErr
		}
		if !user.PasskeyMfaEnabled {
			return ErrPasskeyMFANotEnabled
		}
		if disableErr := disableMFAInTx(ctx, tx, userID); disableErr != nil {
			return disableErr
		}
		if revokeErr := sessionInternal.RevokeAllUserSessionsExceptInDB(ctx, tx, userID, sessionID); revokeErr != nil {
			return fmt.Errorf("failed to revoke sessions after MFA disable: %w", revokeErr)
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.invalidateUser(userID)
	return nil
}

func (s *PasskeyService) RegenerateRecoveryCodes(ctx context.Context, userID, sessionID, stepUpToken string) ([]string, error) {
	codes, rows, err := generateRecoveryCodeRows(userID)
	if err != nil {
		return nil, err
	}
	err = s.db.InTx(ctx, func(tx *database.Queries) error {
		user, lockErr := tx.GetUserForUpdate(ctx, userID)
		if lockErr != nil {
			return fmt.Errorf("failed to load user for recovery code regeneration: %w", lockErr)
		}
		if verifyErr := verifyStepUpToken(ctx, tx, userID, sessionID, stepUpToken); verifyErr != nil {
			return verifyErr
		}
		if !user.PasskeyMfaEnabled {
			return ErrPasskeyMFANotEnabled
		}
		return replaceRecoveryCodes(ctx, tx, userID, rows)
	})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

func (s *PasskeyService) ResetMFAForUser(ctx context.Context, userID string) error {
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		if _, err := foundUser(tx.GetUserForUpdate(ctx, userID)); err != nil {
			return err
		}
		if err := tx.DeleteUserAuthTransactions(ctx, userID); err != nil {
			return fmt.Errorf("failed to delete authentication transactions: %w", err)
		}
		if err := tx.DeleteUserCeremonies(ctx, &userID); err != nil {
			return fmt.Errorf("failed to delete passkey ceremonies: %w", err)
		}
		if err := disableMFAInTx(ctx, tx, userID); err != nil {
			return err
		}
		if err := sessionInternal.RevokeAllUserSessionsExceptInDB(ctx, tx, userID, ""); err != nil {
			return fmt.Errorf("failed to revoke sessions after MFA reset: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.invalidateUser(userID)
	return nil
}

func (s *PasskeyService) createCeremony(
	ctx context.Context, db *database.Queries, purpose string, userID, sessionID, transactionID *string, localSession *webauthn.SessionData,
) (*database.PasskeyCeremony, error) {
	if localSession == nil {
		return nil, ErrPasskeyCeremony
	}
	serialized, err := json.Marshal(localSession)
	if err != nil {
		return nil, fmt.Errorf("failed to serialize WebAuthn session: %w", err)
	}
	now := time.Now().UTC()
	ceremony := &database.PasskeyCeremony{
		ID:                uuid.New().String(),
		Purpose:           purpose,
		UserID:            userID,
		SessionID:         sessionID,
		AuthTransactionID: transactionID,
		RpID:              s.rpID,
		SessionData:       string(serialized),
		ExpiresAt:         cmp.Or(localSession.Expires, now.Add(passkeyCeremonyTTL)).UTC(),
		CreatedAt:         now,
		UpdatedAt:         &now,
	}
	err = db.CreatePasskeyCeremony(ctx, database.CreatePasskeyCeremonyParams(*ceremony))
	if database.IsForeignKeyError(s.db.DB, err) {
		return nil, ErrPasskeyTransaction
	}
	if err != nil {
		return nil, fmt.Errorf("failed to store passkey ceremony: %w", err)
	}
	return ceremony, nil
}

func (s *PasskeyService) sweepCeremonies(ctx context.Context) error {
	now := time.Now().UTC()
	if err := s.db.DeleteExpiredCeremonies(ctx, now); err != nil {
		return fmt.Errorf("failed to sweep passkey ceremonies: %w", err)
	}
	if err := s.db.DeleteExpiredAuthTransactions(ctx, now.Add(-24*time.Hour)); err != nil {
		return fmt.Errorf("failed to sweep authentication transactions: %w", err)
	}
	return nil
}

func usableCeremony(ceremony database.PasskeyCeremony, err error) (*database.PasskeyCeremony, error) {
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("failed to load passkey ceremony: %w", err)
	}
	if err != nil || !time.Now().Before(ceremony.ExpiresAt) {
		return nil, ErrPasskeyCeremony
	}
	return &ceremony, nil
}

func loadPendingTransaction(ctx context.Context, db *database.Queries, transactionID, kind string) (*database.AuthTransaction, error) {
	transaction, err := db.GetAuthTransaction(ctx, database.GetAuthTransactionParams{ID: transactionID, Kind: kind, Status: authTransactionPending}) //exhaustruct:enforce
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("failed to load authentication transaction: %w", err)
	}
	if err != nil || !time.Now().Before(transaction.ExpiresAt) {
		return nil, ErrPasskeyTransaction
	}
	return &transaction, nil
}

func (s *PasskeyService) finishKnownUserAssertion(ctx context.Context, transaction *database.AuthTransaction, payload []byte) (*database.User, error) {
	if len(payload) == 0 || len(payload) > maxPasskeyPayloadBytes {
		return nil, ErrPasskeyResponse
	}
	ceremony, err := usableCeremony(s.db.ConsumeTransactionCeremony(ctx, database.ConsumeTransactionCeremonyParams{ //exhaustruct:enforce
		Now:               new(time.Now().UTC()),
		AuthTransactionID: &transaction.ID,
	}))
	if err != nil {
		return nil, err
	}
	if kit.PointerToOption(ceremony.UserID) != kit.Some(transaction.UserID) {
		return nil, ErrPasskeyCeremony
	}
	var localSession webauthn.SessionData
	if unmarshalErr := json.Unmarshal([]byte(ceremony.SessionData), &localSession); unmarshalErr != nil {
		return nil, ErrPasskeyCeremony
	}
	user, err := foundUser(s.db.GetUser(ctx, transaction.UserID))
	if err != nil {
		return nil, err
	}
	adapter, err := s.loadWebAuthnUser(ctx, s.db.Queries, *user)
	if err != nil {
		return nil, err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(payload)
	if err != nil {
		return nil, ErrPasskeyResponse
	}
	normalizePasskeyAssertionExtensions(localSession.Extensions, parsed)
	credential, err := s.webAuthn.ValidateLogin(adapter, localSession, parsed)
	if err != nil || credential == nil {
		return nil, ErrPasskeyResponse
	}
	if user.Disabled {
		return nil, common.ErrUserDisabled
	}
	if updateCredentialAfterAssertionErr := s.updateCredentialAfterAssertion(ctx, adapter, credential); updateCredentialAfterAssertionErr != nil {
		return nil, updateCredentialAfterAssertionErr
	}
	return user, nil
}

func completeTransaction(ctx context.Context, db *database.Queries, transaction *database.AuthTransaction, secretHash *string) error {
	now := time.Now().UTC()
	if !now.Before(transaction.ExpiresAt) {
		return ErrPasskeyTransaction
	}
	completed, err := db.CompleteAuthTransaction(ctx, database.CompleteAuthTransactionParams{ //exhaustruct:enforce
		Completed:  authTransactionCompleted,
		SecretHash: secretHash,
		Now:        &now,
		ID:         transaction.ID,
		Pending:    authTransactionPending,
	})
	if err != nil {
		return fmt.Errorf("failed to complete authentication transaction: %w", err)
	}
	return kit.Ternary[error](completed != 1, ErrPasskeyTransaction, nil)
}

// authorizeEnrollment lets an account without any factor add its first one with just an active session.
func authorizeEnrollment(ctx context.Context, tx *database.Queries, user *database.User, passkeys int, sessionID, stepUpToken string) error {
	if passkeys == 0 && !user.PasskeyMfaEnabled {
		return ensureActiveSession(ctx, tx, user.ID, sessionID)
	}
	return verifyStepUpToken(ctx, tx, user.ID, sessionID, stepUpToken)
}

// discardEnrollments stops an enrollment that began without step-up from finishing after another factor exists.
func discardEnrollments(ctx context.Context, tx *database.Queries, enrollment *database.PasskeyCeremony) error {
	discarded, err := tx.DeleteEnrollments(ctx, database.DeleteEnrollmentsParams{ //exhaustruct:enforce
		UserID:       enrollment.UserID,
		Registration: passkeyCeremonyPurposeRegistration,
		Totp:         passkeyCeremonyPurposeTOTP,
	})
	if err != nil {
		return fmt.Errorf("failed to discard pending enrollments: %w", err)
	}
	if !slices.Contains(discarded, enrollment.ID) || !time.Now().Before(enrollment.ExpiresAt) {
		return ErrPasskeyCeremony
	}
	return nil
}

func foundUser(user database.User, err error) (*database.User, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrPasskeyTransaction
	}
	if err != nil {
		return nil, fmt.Errorf("failed to load user: %w", err)
	}
	return &user, nil
}

func ensureActiveSession(ctx context.Context, db *database.Queries, userID, sessionID string) error {
	localSession, err := db.GetSession(ctx, sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrPasskeyStepUpRequired
	}
	if err != nil {
		return fmt.Errorf("failed to validate active session: %w", err)
	}
	if localSession.UserID != userID || sessionInternal.ValidateActive(&localSession) != nil {
		return ErrPasskeyStepUpRequired
	}
	return nil
}

func (s *PasskeyService) loadFactors(ctx context.Context, db *database.Queries, userID string) (database.GetMFAFactorsRow, error) {
	factors, err := db.GetMFAFactors(ctx, database.GetMFAFactorsParams{RpID: s.rpID, UserID: userID}) //exhaustruct:enforce
	if errors.Is(err, sql.ErrNoRows) {
		return factors, ErrPasskeyTransaction
	}
	if err != nil {
		return factors, fmt.Errorf("failed to load sign-in factors: %w", err)
	}
	return factors, nil
}

func (s *PasskeyService) persistCredential(ctx context.Context, tx *database.Queries, userID string, credential *webauthn.Credential, name string) (*database.Passkey, error) {
	if credential == nil || len(credential.ID) == 0 || len(credential.PublicKey) == 0 {
		return nil, ErrPasskeyResponse
	}
	transports := make(database.StringSlice, len(credential.Transport))
	for i, transport := range credential.Transport {
		transports[i] = string(transport)
	}
	now := time.Now()
	row := &database.Passkey{
		ID:                            uuid.New().String(),
		UserID:                        userID,
		RpID:                          s.rpID,
		CredentialID:                  append([]byte(nil), credential.ID...),
		PublicKey:                     append([]byte(nil), credential.PublicKey...),
		AttestationType:               &credential.AttestationType,
		AttestationFormat:             &credential.AttestationFormat,
		Transports:                    transports,
		Aaguid:                        append([]byte(nil), credential.Authenticator.AAGUID...),
		SignCount:                     credential.Authenticator.SignCount,
		BackupEligible:                credential.Flags.BackupEligible,
		BackupState:                   credential.Flags.BackupState,
		CloneWarning:                  credential.Authenticator.CloneWarning,
		AuthenticatorAttachment:       new(string(credential.Authenticator.Attachment)),
		AttestationClientDataJson:     append([]byte(nil), credential.Attestation.ClientDataJSON...),
		AttestationClientDataHash:     append([]byte(nil), credential.Attestation.ClientDataHash...),
		AttestationAuthenticatorData:  append([]byte(nil), credential.Attestation.AuthenticatorData...),
		AttestationPublicKeyAlgorithm: &credential.Attestation.PublicKeyAlgorithm,
		AttestationObject:             append([]byte(nil), credential.Attestation.Object...),
		Name:                          name,
		CreatedAt:                     now,
		UpdatedAt:                     new(now.UTC()),
	}
	err := tx.CreatePasskey(ctx, database.CreatePasskeyParams(*row))
	if database.IsDuplicateKeyError(s.db.DB, err) {
		return nil, ErrPasskeyExists
	}
	if err != nil {
		return nil, fmt.Errorf("failed to store passkey: %w", err)
	}
	return row, nil
}

func (s *PasskeyService) updateCredentialAfterAssertion(ctx context.Context, adapter *webAuthnUser, credential *webauthn.Credential) error {
	if adapter == nil || credential == nil || len(credential.ID) == 0 {
		return ErrPasskeyResponse
	}
	credentialModelID, ok := adapter.credentialModelIDs[string(credential.ID)]
	if !ok || credentialModelID == "" {
		return ErrPasskeyResponse
	}
	now := time.Now().UTC()
	if credential.Authenticator.CloneWarning {
		slog.WarnContext(ctx, "passkey assertion rejected: signature counter regressed", "passkeyId", credentialModelID, "userId", adapter.model.ID)
		if err := s.db.SetPasskeyCloned(ctx, database.SetPasskeyClonedParams{UpdatedAt: &now, ID: credentialModelID}); err != nil { //exhaustruct:enforce
			slog.WarnContext(ctx, "failed to flag cloned passkey", "passkeyId", credentialModelID, "error", err)
		}
		return ErrPasskeyResponse
	}
	updated, err := s.db.SetPasskeyUsed(ctx, database.SetPasskeyUsedParams{ //exhaustruct:enforce
		SignCount:      credential.Authenticator.SignCount,
		BackupEligible: credential.Flags.BackupEligible,
		BackupState:    credential.Flags.BackupState,
		Now:            &now,
		ID:             credentialModelID,
	})
	if err != nil {
		return fmt.Errorf("failed to update passkey counter: %w", err)
	}
	return kit.Ternary[error](updated != 1, ErrPasskeyResponse, nil)
}

func newAuthTransaction(userID, kind, source string, meta types.SessionMeta, sessionID, secretHash *string) *database.AuthTransaction {
	now := time.Now().UTC()
	return &database.AuthTransaction{
		ID:         uuid.New().String(),
		Kind:       kind,
		UserID:     userID,
		SessionID:  sessionID,
		Source:     cmp.Or(strings.TrimSpace(source), sessionInternal.UserSessionSourceLocal),
		UserAgent:  kit.NonZeroPtr(strings.TrimSpace(meta.UserAgent)),
		IpAddress:  kit.NonZeroPtr(strings.TrimSpace(meta.IPAddress)),
		SecretHash: secretHash,
		Status:     authTransactionPending,
		ExpiresAt:  now.Add(passkeyStepUpTTL),
		CreatedAt:  now,
		UpdatedAt:  &now,
	}
}

func transactionSessionMeta(transaction *database.AuthTransaction, method string, verifiedAt *time.Time) types.SessionMeta {
	return types.SessionMeta{
		Source:        transaction.Source,
		UserAgent:     kit.FromPtr(transaction.UserAgent),
		IPAddress:     kit.FromPtr(transaction.IpAddress),
		MFAMethod:     method,
		MFAVerifiedAt: verifiedAt,
	}
}

func passkeySummary(row database.Passkey) types.PasskeySummary {
	transports := append([]string(nil), row.Transports...)
	return types.PasskeySummary{
		ID:                      row.ID,
		Name:                    row.Name,
		RPID:                    row.RpID,
		AAGUID:                  formatAAGUID(row.Aaguid),
		Transports:              transports,
		BackupEligible:          row.BackupEligible,
		BackupState:             row.BackupState,
		CloneWarning:            row.CloneWarning,
		AuthenticatorAttachment: kit.FromPtr(row.AuthenticatorAttachment),
		CreatedAt:               row.CreatedAt,
		UpdatedAt:               row.UpdatedAt,
		LastUsedAt:              row.LastUsedAt,
	}
}

func normalizePasskeyName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", ErrPasskeyName
	}
	if utf8.RuneCountInString(name) > maxPasskeyNameRunes {
		return "", fmt.Errorf("passkey name is too long: %w", ErrPasskeyName)
	}
	return name, nil
}

func defaultPasskeyName(aaguid []byte) string {
	formatted := formatAAGUID(aaguid)
	if formatted != "" {
		authenticatorNamesOnce.Do(loadAuthenticatorNames)
		if name := strings.TrimSpace(authenticatorNames[formatted]); name != "" {
			return name + " Passkey"
		}
	}
	return "New Passkey"
}

func formatAAGUID(aaguid []byte) string {
	if len(aaguid) == 0 {
		return ""
	}
	if len(aaguid) == 16 {
		return uuid.UUID(aaguid).String()
	}
	return hex.EncodeToString(aaguid)
}

func loadAuthenticatorNames() {
	// This community catalog is display-only and must never influence
	// authentication decisions. Source: pocket-id/passkey-aaguids.
	authenticatorNames = map[string]string{}
	data, err := resources.FS.ReadFile("aaguids.json")
	if err != nil {
		return
	}
	if unmarshalErr := json.Unmarshal(data, &authenticatorNames); unmarshalErr != nil {
		authenticatorNames = map[string]string{}
	}
}

func generateRecoveryCodeRows(userID string) ([]string, []database.CreateRecoveryCodeParams, error) {
	codes := make([]string, recoveryCodeCount)
	rows := make([]database.CreateRecoveryCodeParams, recoveryCodeCount)
	now := time.Now().UTC()
	for i := range codes {
		raw := make([]byte, 16)
		if _, err := rand.Read(raw); err != nil {
			return nil, nil, fmt.Errorf("failed to generate recovery code: %w", err)
		}
		encoded := strings.TrimRight(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw), "=")
		codes[i] = groupRecoveryCode(encoded)
		hash := kit.SHA256Hex(strings.ToUpper(strings.ReplaceAll(codes[i], "-", "")))
		rows[i] = database.CreateRecoveryCodeParams{
			ID:        uuid.New().String(),
			UserID:    userID,
			CodeHash:  hash,
			CreatedAt: now,
			UpdatedAt: &now,
		}
	}
	return codes, rows, nil
}

func groupRecoveryCode(code string) string {
	var groups []string
	for len(code) > 4 {
		groups = append(groups, code[:4])
		code = code[4:]
	}
	if code != "" {
		groups = append(groups, code)
	}
	return strings.Join(groups, "-")
}

func normalizeMobilePasskeyCodeChallenge(codeChallenge string) (string, error) {
	codeChallenge = strings.TrimSpace(codeChallenge)
	decoded, err := base64.RawURLEncoding.DecodeString(codeChallenge)
	if err != nil || len(decoded) != sha256.Size || base64.RawURLEncoding.EncodeToString(decoded) != codeChallenge {
		return "", ErrPasskeyResponse
	}
	return codeChallenge, nil
}

func mobilePasskeyCodeChallenge(codeVerifier string) (string, error) {
	codeVerifier = strings.TrimSpace(codeVerifier)
	decoded, err := base64.RawURLEncoding.DecodeString(codeVerifier)
	if err != nil || len(decoded) != 32 || base64.RawURLEncoding.EncodeToString(decoded) != codeVerifier {
		return "", ErrPasskeyTransaction
	}
	sum := sha256.Sum256([]byte(codeVerifier))
	return base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

func normalizePasskeyAssertionExtensions(sessionExtensions protocol.SessionExtensions, assertion *protocol.ParsedCredentialAssertionData) {
	if assertion == nil {
		return
	}
	if kit.PointerToOption(assertion.ClientExtensionResults.AppID) != kit.Some(false) {
		return
	}
	if sessionExtensions.AppID != "" || slices.Contains(sessionExtensions.Requested, protocol.ExtensionAppID) {
		return
	}
	assertion.ClientExtensionResults.AppID = nil
}
