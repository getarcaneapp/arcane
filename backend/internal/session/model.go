package session

import (
	"time"

	"getarcane.dev/arcane/v3/internal/database"
	userInternal "getarcane.dev/arcane/v3/internal/user"
)

type (
	UserSession struct {
		database.BaseModel

		LastUsedAt            time.Time          `json:"lastUsedAt" gorm:"column:last_used_at;not null"`
		ExpiresAt             time.Time          `json:"expiresAt" gorm:"column:expires_at;not null;index"`
		User                  *userInternal.User `json:"user,omitempty" gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE"`
		UserAgent             *string            `json:"userAgent,omitempty" gorm:"column:user_agent"`
		IPAddress             *string            `json:"ipAddress,omitempty" gorm:"column:ip_address"`
		FederatedCredentialID *string            `json:"federatedCredentialId,omitempty" gorm:"column:federated_credential_id;index"`
		RevokedAt             *time.Time         `json:"revokedAt,omitempty" gorm:"column:revoked_at"`
		MFAMethod             *string            `json:"mfaMethod,omitempty" gorm:"column:mfa_method"`
		MFAVerifiedAt         *time.Time         `json:"mfaVerifiedAt,omitempty" gorm:"column:mfa_verified_at"`

		UserID           string `json:"userId" gorm:"column:user_id;not null;index"`
		RefreshTokenHash string `json:"-" gorm:"column:refresh_token_hash;not null;uniqueIndex"`
		Source           string `json:"source,omitempty" gorm:"column:source"`
	}
)

const (
	UserSessionSourceLocal     = "local"
	UserSessionSourceOidc      = "oidc"
	UserSessionSourceFederated = "federated"
	UserSessionSourcePasskey   = "passkey"
	PasskeyMFAMethod           = "passkey"
	TOTPMFAMethod              = "totp"
	RecoveryCodeMFAMethod      = "recovery_code"
)

func (UserSession) TableName() string {
	return "user_sessions"
}
