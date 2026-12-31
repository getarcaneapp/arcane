package passkey

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"image/png"
	"strings"
	"time"
	"uuid"

	"github.com/authelia/otp"
	"github.com/authelia/otp/totp"

	kit "kit.getarcane.app"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	sessionInternal "getarcane.dev/arcane/v3/internal/session"
	"getarcane.dev/types/v3"
)

const (
	totpMaxFailedAttempts = 5
	totpThrottleWindow    = time.Minute
	totpQRCodeSize        = 256
)

var (
	ErrTOTPAlreadyEnrolled = errors.New("an authenticator app is already set up")
	ErrTOTPNotEnrolled     = errors.New("no authenticator app is set up")
	ErrTOTPCode            = errors.New("invalid authenticator code")
	ErrTOTPThrottled       = errors.New("too many authenticator code attempts")
)

func (s *PasskeyService) BeginTOTPEnrollment(ctx context.Context, userID, sessionID, stepUpToken string) (*types.TOTPEnrollment, error) {
	if err := s.sweepCeremonies(ctx); err != nil {
		return nil, err
	}

	var key *otp.Key
	var ceremony *database.PasskeyCeremony
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		user, err := foundUser(tx.GetUserForUpdate(ctx, userID))
		if err != nil {
			return err
		}
		if authorizeErr := s.authorizeTOTPEnrollment(ctx, tx, user, sessionID, stepUpToken); authorizeErr != nil {
			return authorizeErr
		}
		enrolled, err := tx.HasTOTP(ctx, userID)
		if err != nil {
			return fmt.Errorf("failed to check authenticator: %w", err)
		}
		if enrolled {
			return ErrTOTPAlreadyEnrolled
		}

		key, err = totp.Generate(totp.GenerateOpts{Issuer: "Arcane", AccountName: user.Username})
		if err != nil {
			return fmt.Errorf("failed to generate authenticator secret: %w", err)
		}
		encryptedSecret, err := crypto.Encrypt(key.Secret())
		if err != nil {
			return fmt.Errorf("failed to encrypt authenticator secret: %w", err)
		}
		now := time.Now().UTC()
		ceremony = &database.PasskeyCeremony{
			ID:          uuid.New().String(),
			Purpose:     passkeyCeremonyPurposeTOTP,
			UserID:      &userID,
			SessionID:   &sessionID,
			RpID:        s.rpID,
			SessionData: encryptedSecret,
			ExpiresAt:   now.Add(passkeyCeremonyTTL),
			CreatedAt:   now,
			UpdatedAt:   &now,
		}
		if createErr := tx.CreatePasskeyCeremony(ctx, database.CreatePasskeyCeremonyParams(*ceremony)); createErr != nil {
			return fmt.Errorf("failed to store authenticator enrollment: %w", createErr)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	qrCode, err := key.Image(totpQRCodeSize, totpQRCodeSize)
	if err != nil {
		return nil, fmt.Errorf("failed to create authenticator QR code: %w", err)
	}
	var qrCodePNG bytes.Buffer
	if encodeErr := png.Encode(&qrCodePNG, qrCode); encodeErr != nil {
		return nil, fmt.Errorf("failed to encode authenticator QR code: %w", encodeErr)
	}
	return &types.TOTPEnrollment{
		CeremonyID: ceremony.ID,
		Secret:     key.Secret(),
		QRCode:     qrCodePNG.Bytes(),
		ExpiresAt:  ceremony.ExpiresAt,
	}, nil
}

// Enrolling turns MFA on, so an account with a password must confirm it even for its first factor.
func (s *PasskeyService) authorizeTOTPEnrollment(ctx context.Context, tx *database.Queries, user *database.User, sessionID, stepUpToken string) error {
	if strings.TrimSpace(user.PasswordHash) != "" {
		return verifyStepUpToken(ctx, tx, user.ID, sessionID, stepUpToken)
	}
	factors, err := s.loadFactors(ctx, tx, user.ID)
	if err != nil {
		return err
	}
	return authorizeEnrollment(ctx, tx, user, int(factors.Passkeys), sessionID, stepUpToken)
}

func (s *PasskeyService) FinishTOTPEnrollment(ctx context.Context, userID, sessionID, ceremonyID, code string) ([]string, error) {
	ceremony, err := usableCeremony(s.db.GetEnrollment(ctx, database.GetEnrollmentParams{ //exhaustruct:enforce
		ID:        ceremonyID,
		Purpose:   passkeyCeremonyPurposeTOTP,
		UserID:    &userID,
		SessionID: &sessionID,
	}))
	if err != nil {
		return nil, err
	}
	step, err := validateTOTPCode(ceremony.SessionData, code)
	if err != nil {
		return nil, err
	}
	codes, rows, err := generateRecoveryCodeRows(userID)
	if err != nil {
		return nil, err
	}
	err = s.db.InTx(ctx, func(tx *database.Queries) error {
		user, lockErr := tx.GetUserForUpdate(ctx, userID)
		if lockErr != nil {
			return fmt.Errorf("failed to lock user for authenticator enrollment: %w", lockErr)
		}
		if sessionErr := ensureActiveSession(ctx, tx, userID, sessionID); sessionErr != nil {
			return sessionErr
		}
		// Consume under the user lock, so an MFA reset or another new factor in between cancels this enrollment.
		if discardErr := discardEnrollments(ctx, tx, ceremony); discardErr != nil {
			return discardErr
		}
		now := time.Now().UTC()
		created, createErr := tx.CreateTOTP(ctx, database.CreateTOTPParams{ //exhaustruct:enforce
			UserID:         userID,
			Secret:         ceremony.SessionData,
			LastUsedStep:   step,
			FailedAttempts: 0,
			CreatedAt:      now,
			UpdatedAt:      now,
		})
		if createErr != nil {
			return fmt.Errorf("failed to store authenticator: %w", createErr)
		}
		if created != 1 {
			return ErrTOTPAlreadyEnrolled
		}
		if user.PasskeyMfaEnabled {
			codes = []string{}
			return nil
		}
		return enableMFAInTx(ctx, tx, userID, rows)
	})
	if err != nil {
		return nil, err
	}
	s.invalidateUser(userID)
	return codes, nil
}

func (s *PasskeyService) FinishTOTP(ctx context.Context, transactionID, code string) (*AuthenticationCompletion, error) {
	transaction, err := loadPendingTransaction(ctx, s.db.Queries, transactionID, authTransactionKindMFA)
	if err != nil {
		return nil, err
	}
	user, err := foundUser(s.db.GetUser(ctx, transaction.UserID))
	if err != nil {
		return nil, err
	}
	if user.Disabled {
		return nil, common.ErrUserDisabled
	}
	if transaction.SecretHash != nil && *transaction.SecretHash != kit.SHA256Hex(user.PasswordHash) {
		return nil, ErrPasskeyTransaction
	}
	if verifyErr := s.verifyTOTP(ctx, transaction.UserID, code); verifyErr != nil {
		return nil, verifyErr
	}
	if completeTransactionErr := completeTransaction(ctx, s.db.Queries, transaction, transaction.SecretHash); completeTransactionErr != nil {
		return nil, completeTransactionErr
	}

	now := time.Now()
	return &AuthenticationCompletion{
		User:   user,
		Meta:   transactionSessionMeta(transaction, sessionInternal.TOTPMFAMethod, &now),
		Source: transaction.Source,
	}, nil
}

func (s *PasskeyService) CreateTOTPStepUpGrant(ctx context.Context, userID, sessionID, code string) (*types.StepUpGrant, error) {
	if err := ensureActiveSession(ctx, s.db.Queries, userID, sessionID); err != nil {
		return nil, err
	}
	if err := s.verifyTOTP(ctx, userID, code); err != nil {
		return nil, err
	}
	return s.createStepUpGrant(ctx, userID, sessionID)
}

func (s *PasskeyService) RemoveTOTP(ctx context.Context, userID, sessionID, stepUpToken string) error {
	return s.db.InTx(ctx, func(tx *database.Queries) error {
		if _, err := tx.GetUserIDForUpdate(ctx, userID); err != nil {
			return fmt.Errorf("failed to lock user for authenticator removal: %w", err)
		}
		if err := verifyStepUpToken(ctx, tx, userID, sessionID, stepUpToken); err != nil {
			return err
		}
		removed, err := tx.DeleteTOTP(ctx, userID)
		if err != nil {
			return fmt.Errorf("failed to remove authenticator: %w", err)
		}
		if removed != 1 {
			return ErrTOTPNotEnrolled
		}
		factors, err := s.loadFactors(ctx, tx, userID)
		if err != nil {
			return err
		}
		return kit.Ternary[error](factors.Passkeys == 0, ErrPasskeyMFAEnabled, nil)
	})
}

func (s *PasskeyService) verifyTOTP(ctx context.Context, userID, code string) error {
	// Count the attempt before checking the code, so parallel guesses cannot pass the limit.
	now := time.Now().UTC()
	secret, err := s.db.CountTOTPAttempt(ctx, database.CountTOTPAttemptParams{ //exhaustruct:enforce
		Now:             now,
		UserID:          userID,
		MaxAttempts:     totpMaxFailedAttempts,
		ThrottledBefore: now.Add(-totpThrottleWindow),
	})
	if errors.Is(err, sql.ErrNoRows) {
		enrolled, enrolledErr := s.db.HasTOTP(ctx, userID)
		if enrolledErr != nil {
			return fmt.Errorf("failed to check authenticator: %w", enrolledErr)
		}
		return kit.Ternary(enrolled, ErrTOTPThrottled, ErrTOTPNotEnrolled)
	}
	if err != nil {
		return fmt.Errorf("failed to record authenticator attempt: %w", err)
	}

	step, err := validateTOTPCode(secret, code)
	if err != nil {
		return err
	}
	accepted, err := s.db.AcceptTOTPCode(ctx, database.AcceptTOTPCodeParams{ //exhaustruct:enforce
		Step:   step,
		Now:    now,
		UserID: userID,
		Secret: secret,
	})
	if err != nil {
		return fmt.Errorf("failed to accept authenticator code: %w", err)
	}
	return kit.Ternary[error](accepted != 1, ErrTOTPCode, nil)
}

func validateTOTPCode(encryptedSecret, code string) (uint64, error) {
	secret, err := crypto.Decrypt(encryptedSecret)
	if err != nil {
		return 0, fmt.Errorf("failed to decrypt authenticator secret: %w", err)
	}
	valid, step := totp.ValidateStep(strings.Join(strings.Fields(code), ""), secret)
	if !valid {
		return 0, ErrTOTPCode
	}
	return step, nil
}
