package session

import (
	"cmp"
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"uuid"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/types/v3"
)

type (
	SessionService struct {
		db *database.DB
	}
)

func NewSessionService(db *database.DB) *SessionService {
	return &SessionService{db: db}
}

func (s *SessionService) CreateSession(ctx context.Context, tx *database.Queries, userID string, expiresAt time.Time, meta types.SessionMeta) (*database.UserSession, string, error) {
	refreshJTI := uuid.New().String()
	refreshHash := kit.SHA256Hex(refreshJTI)

	now := time.Now()
	source := cmp.Or(strings.TrimSpace(meta.Source), UserSessionSourceLocal)
	session := &database.UserSession{
		ID:               uuid.New().String(),
		UserID:           userID,
		RefreshTokenHash: refreshHash,
		UserAgent:        kit.NonZeroPtr(strings.TrimSpace(meta.UserAgent)),
		IpAddress:        kit.NonZeroPtr(strings.TrimSpace(meta.IPAddress)),
		CreatedAt:        now,
		UpdatedAt:        new(now.UTC()),
		LastUsedAt:       now,
		ExpiresAt:        expiresAt,
		Source:           &source,
		MfaMethod:        kit.NonZeroPtr(strings.TrimSpace(meta.MFAMethod)),
		MfaVerifiedAt:    meta.MFAVerifiedAt,
	}
	if err := tx.CreateSession(ctx, database.CreateSessionParams(*session)); err != nil {
		return nil, "", fmt.Errorf("failed to create user session: %w", err)
	}
	return session, refreshJTI, nil
}

func (s *SessionService) CreateFederatedSession(ctx context.Context, tx *database.Queries, userID string, expiresAt time.Time, credentialID string) (*database.UserSession, error) {
	refreshHash := kit.SHA256Hex(uuid.New().String())
	now := time.Now()

	session := &database.UserSession{
		ID:                    uuid.New().String(),
		UserID:                userID,
		RefreshTokenHash:      refreshHash,
		CreatedAt:             now,
		UpdatedAt:             new(now.UTC()),
		LastUsedAt:            now,
		ExpiresAt:             expiresAt,
		Source:                new(UserSessionSourceFederated),
		FederatedCredentialID: kit.NonZeroPtr(strings.TrimSpace(credentialID)),
	}
	if err := tx.CreateSession(ctx, database.CreateSessionParams(*session)); err != nil {
		return nil, fmt.Errorf("failed to create federated user session: %w", err)
	}
	return session, nil
}

func (s *SessionService) GetSessionByID(ctx context.Context, sessionID string) (*database.UserSession, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, common.ErrInvalidToken
	}

	session, err := s.db.GetSession(ctx, sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, common.ErrInvalidToken
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get user session: %w", err)
	}
	return &session, nil
}

func (s *SessionService) RotateRefreshToken(ctx context.Context, sessionID, refreshJTI string, meta types.SessionMeta) (*database.UserSession, string, error) {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(refreshJTI) == "" {
		return nil, "", common.ErrInvalidToken
	}

	newRefreshJTI := uuid.New().String()
	newHash := kit.SHA256Hex(newRefreshJTI)

	now := time.Now()
	var rotated database.UserSession

	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		session, err := tx.GetSession(ctx, sessionID)
		if errors.Is(err, sql.ErrNoRows) {
			return common.ErrInvalidToken
		}
		if err != nil {
			return fmt.Errorf("failed to get user session for rotation: %w", err)
		}
		if validateErr := ValidateActive(&session); validateErr != nil {
			return validateErr
		}
		if subtle.ConstantTimeCompare([]byte(session.RefreshTokenHash), []byte(kit.SHA256Hex(refreshJTI))) != 1 {
			return common.ErrInvalidToken
		}

		updated, err := tx.RotateSession(ctx, database.RotateSessionParams{ //exhaustruct:enforce
			RefreshTokenHash:        newHash,
			LastUsedAt:              now,
			UpdatedAt:               &now,
			UserAgent:               kit.NonZeroPtr(strings.TrimSpace(meta.UserAgent)),
			IpAddress:               kit.NonZeroPtr(strings.TrimSpace(meta.IPAddress)),
			ID:                      session.ID,
			CheckedRefreshTokenHash: session.RefreshTokenHash,
		})
		if err != nil {
			return fmt.Errorf("failed to rotate refresh token: %w", err)
		}
		if updated != 1 {
			return common.ErrInvalidToken
		}
		rotated = session
		return nil
	})
	if err != nil {
		return nil, "", err
	}

	rotated.RefreshTokenHash = newHash
	rotated.LastUsedAt = now
	rotated.UpdatedAt = &now
	rotated.UserAgent = kit.NonZeroPtr(strings.TrimSpace(meta.UserAgent))
	rotated.IpAddress = kit.NonZeroPtr(strings.TrimSpace(meta.IPAddress))

	return &rotated, newRefreshJTI, nil
}

func (s *SessionService) RevokeSession(ctx context.Context, sessionID string) error {
	if strings.TrimSpace(sessionID) == "" {
		return nil
	}

	if err := s.db.RevokeSession(ctx, database.RevokeSessionParams{ //exhaustruct:enforce
		Now: new(time.Now()),
		ID:  sessionID,
	}); err != nil {
		return fmt.Errorf("failed to revoke user session: %w", err)
	}
	return nil
}

func (s *SessionService) DeleteExpiredSessions(ctx context.Context, revokedRetention time.Duration) (int64, error) {
	now := time.Now()
	deleted, err := s.db.DeleteExpiredSessions(ctx, database.DeleteExpiredSessionsParams{ //exhaustruct:enforce
		Now:           now,
		RevokedBefore: new(now.Add(-revokedRetention)),
	})
	if err != nil {
		return 0, fmt.Errorf("failed to delete expired user sessions: %w", err)
	}
	return deleted, nil
}

func RevokeAllUserSessionsExceptInDB(ctx context.Context, db *database.Queries, userID, exceptSessionID string) error {
	if strings.TrimSpace(userID) == "" {
		return common.ErrInvalidToken
	}

	if err := db.RevokeUserSessions(ctx, database.RevokeUserSessionsParams{ //exhaustruct:enforce
		Now:      new(time.Now()),
		UserID:   userID,
		ExceptID: exceptSessionID,
	}); err != nil {
		return fmt.Errorf("failed to revoke user sessions: %w", err)
	}
	return nil
}

func ValidateActive(userSession *database.UserSession) error {
	if userSession == nil {
		return common.ErrInvalidToken
	}
	if userSession.RevokedAt != nil {
		return common.Classify(common.ErrSessionRevoked, errors.New("Session has been revoked")) //nolint:staticcheck // Preserve the existing error message.
	}
	return kit.Ternary[error](time.Now().After(userSession.ExpiresAt), common.ErrExpiredToken, nil)
}
