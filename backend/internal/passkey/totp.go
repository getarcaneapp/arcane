package passkey

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"strings"
	"time"
	"uuid"

	"github.com/authelia/otp/totp"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	kit "kit.getarcane.app"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/common"
	sessionInternal "getarcane.dev/arcane/v3/internal/session"
	userInternal "getarcane.dev/arcane/v3/internal/user"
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
	user, err := s.loadUserModel(ctx, userID)
	if err != nil {
		return nil, err
	}
	// Enrolling turns MFA on, so an account with a password must confirm it even for its first factor.
	authorize := kit.Ternary(strings.TrimSpace(user.PasswordHash) != "", s.VerifyStepUpToken, s.authorizeEnrollment)
	if authorizeErr := authorize(ctx, userID, sessionID, stepUpToken); authorizeErr != nil {
		return nil, authorizeErr
	}
	enrolled, err := totpEnrolledInDB(s.db.WithContext(ctx), userID)
	if err != nil {
		return nil, err
	}
	if enrolled {
		return nil, ErrTOTPAlreadyEnrolled
	}

	key, err := totp.Generate(totp.GenerateOpts{Issuer: "Arcane", AccountName: user.Username})
	if err != nil {
		return nil, fmt.Errorf("failed to generate authenticator secret: %w", err)
	}
	qrCode, err := key.Image(totpQRCodeSize, totpQRCodeSize)
	if err != nil {
		return nil, fmt.Errorf("failed to create authenticator QR code: %w", err)
	}
	var qrCodePNG bytes.Buffer
	if encodeErr := png.Encode(&qrCodePNG, qrCode); encodeErr != nil {
		return nil, fmt.Errorf("failed to encode authenticator QR code: %w", encodeErr)
	}
	encryptedSecret, err := crypto.Encrypt(key.Secret())
	if err != nil {
		return nil, fmt.Errorf("failed to encrypt authenticator secret: %w", err)
	}

	ceremony := &PasskeyCeremony{
		ID:          uuid.New().String(),
		Purpose:     passkeyCeremonyPurposeTOTP,
		UserID:      &userID,
		SessionID:   &sessionID,
		RPID:        s.rpID,
		SessionData: encryptedSecret,
		ExpiresAt:   time.Now().Add(passkeyCeremonyTTL),
	}
	if createCeremonyErr := s.db.WithContext(ctx).Create(ceremony).Error; createCeremonyErr != nil {
		return nil, fmt.Errorf("failed to store authenticator enrollment: %w", createCeremonyErr)
	}
	return &types.TOTPEnrollment{
		CeremonyID: ceremony.ID,
		Secret:     key.Secret(),
		QRCode:     qrCodePNG.Bytes(),
		ExpiresAt:  ceremony.ExpiresAt,
	}, nil
}

func (s *PasskeyService) FinishTOTPEnrollment(ctx context.Context, userID, sessionID, ceremonyID, code string) ([]string, error) {
	if err := s.ensureActiveSession(ctx, userID, sessionID); err != nil {
		return nil, err
	}
	var ceremony PasskeyCeremony
	if err := s.db.WithContext(ctx).
		Where("id = ? AND purpose = ? AND user_id = ? AND session_id = ? AND consumed_at IS NULL AND expires_at > ?", ceremonyID, passkeyCeremonyPurposeTOTP, userID, sessionID, time.Now()).
		First(&ceremony).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrPasskeyCeremony
		}
		return nil, fmt.Errorf("failed to load authenticator enrollment: %w", err)
	}
	step, err := validateTOTPCode(ceremony.SessionData, code)
	if err != nil {
		return nil, err
	}
	codes, rows, err := generateRecoveryCodeRows(userID)
	if err != nil {
		return nil, err
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user userInternal.User
		if lockErr := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", userID).First(&user).Error; lockErr != nil {
			return fmt.Errorf("failed to lock user for authenticator enrollment: %w", lockErr)
		}
		// Consume under the user lock, so an MFA reset or another new factor in between cancels this enrollment.
		consumed := tx.Where("id = ? AND expires_at > ?", ceremony.ID, time.Now()).Delete(&PasskeyCeremony{})
		if consumed.Error != nil {
			return fmt.Errorf("failed to consume authenticator enrollment: %w", consumed.Error)
		}
		if consumed.RowsAffected != 1 {
			return ErrPasskeyCeremony
		}
		if discardErr := discardPendingEnrollments(tx, userID); discardErr != nil {
			return discardErr
		}
		created := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&TOTPCredential{
			UserID:       userID,
			Secret:       ceremony.SessionData,
			LastUsedStep: step,
		})
		if created.Error != nil {
			return fmt.Errorf("failed to store authenticator: %w", created.Error)
		}
		if created.RowsAffected != 1 {
			return ErrTOTPAlreadyEnrolled
		}
		if user.PasskeyMFAEnabled {
			codes = []string{}
			return nil
		}
		return enableMFAInTx(tx, userID, rows)
	})
	if err != nil {
		return nil, err
	}
	s.invalidateUser(userID)
	return codes, nil
}

func (s *PasskeyService) FinishTOTP(ctx context.Context, transactionID, code string) (*AuthenticationCompletion, error) {
	transaction, err := s.loadPendingTransaction(ctx, transactionID, authTransactionKindMFA)
	if err != nil {
		return nil, err
	}
	user, err := s.loadUserModel(ctx, transaction.UserID)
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
	if completeTransactionErr := s.completeTransaction(ctx, transaction.ID); completeTransactionErr != nil {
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
	if err := s.ensureActiveSession(ctx, userID, sessionID); err != nil {
		return nil, err
	}
	if err := s.verifyTOTP(ctx, userID, code); err != nil {
		return nil, err
	}
	return s.createStepUpGrant(ctx, userID, sessionID)
}

func (s *PasskeyService) RemoveTOTP(ctx context.Context, userID, sessionID, stepUpToken string) error {
	if err := s.VerifyStepUpToken(ctx, userID, sessionID, stepUpToken); err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user userInternal.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", userID).First(&user).Error; err != nil {
			return fmt.Errorf("failed to lock user for authenticator removal: %w", err)
		}
		removed := tx.Where("user_id = ?", userID).Delete(&TOTPCredential{})
		if removed.Error != nil {
			return fmt.Errorf("failed to remove authenticator: %w", removed.Error)
		}
		if removed.RowsAffected != 1 {
			return ErrTOTPNotEnrolled
		}
		var passkeys int64
		if err := tx.Model(&Passkey{}).Where("user_id = ? AND rp_id = ?", userID, s.rpID).Count(&passkeys).Error; err != nil {
			return fmt.Errorf("failed to count passkeys: %w", err)
		}
		if passkeys == 0 {
			return ErrPasskeyMFAEnabled
		}
		return nil
	})
}

func (s *PasskeyService) verifyTOTP(ctx context.Context, userID, code string) error {
	var credential TOTPCredential
	if err := s.db.WithContext(ctx).Where("user_id = ?", userID).First(&credential).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrTOTPNotEnrolled
		}
		return fmt.Errorf("failed to load authenticator: %w", err)
	}

	// Count the attempt before checking the code, so parallel guesses cannot pass the limit.
	now := time.Now()
	reserved := s.db.WithContext(ctx).Model(&TOTPCredential{}).
		Where("user_id = ? AND (failed_attempts < ? OR updated_at < ?)", userID, totpMaxFailedAttempts, now.Add(-totpThrottleWindow)).
		Updates(map[string]any{"failed_attempts": gorm.Expr("failed_attempts + 1"), "updated_at": now})
	if reserved.Error != nil {
		return fmt.Errorf("failed to record authenticator attempt: %w", reserved.Error)
	}
	if reserved.RowsAffected != 1 {
		return ErrTOTPThrottled
	}

	step, err := validateTOTPCode(credential.Secret, code)
	if err != nil {
		return err
	}
	accepted := s.db.WithContext(ctx).Model(&TOTPCredential{}).
		Where("user_id = ? AND secret = ? AND last_used_step < ?", userID, credential.Secret, step).
		Updates(map[string]any{"last_used_step": step, "failed_attempts": 0, "updated_at": now})
	if accepted.Error != nil {
		return fmt.Errorf("failed to accept authenticator code: %w", accepted.Error)
	}
	if accepted.RowsAffected != 1 {
		return ErrTOTPCode
	}
	return nil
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

func totpEnrolledInDB(db *gorm.DB, userID string) (bool, error) {
	var count int64
	if err := db.Model(&TOTPCredential{}).Where("user_id = ?", userID).Count(&count).Error; err != nil {
		return false, fmt.Errorf("failed to check authenticator: %w", err)
	}
	return count > 0, nil
}
