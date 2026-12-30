package types

import "time"

type (
	PasskeySummary struct {
		CreatedAt               time.Time  `json:"createdAt"`
		UpdatedAt               *time.Time `json:"updatedAt,omitempty"`
		LastUsedAt              *time.Time `json:"lastUsedAt,omitempty"`
		ID                      string     `json:"id"`
		Name                    string     `json:"name"`
		RPID                    string     `json:"rpId"`
		AAGUID                  string     `json:"aaguid,omitempty"`
		AuthenticatorAttachment string     `json:"authenticatorAttachment,omitempty"`
		Transports              []string   `json:"transports,omitempty"`
		BackupEligible          bool       `json:"backupEligible"`
		BackupState             bool       `json:"backupState"`
		CloneWarning            bool       `json:"cloneWarning"`
	}

	PasskeyCapabilities struct {
		PasskeyCount               int  `json:"passkeyCount"`
		PasskeyMFAEnabled          bool `json:"passkeyMfaEnabled"`
		HasLocalPassword           bool `json:"hasLocalPassword"`
		HasOIDCFallback            bool `json:"hasOidcFallback"`
		CanEnrollWithActiveSession bool `json:"canEnrollWithActiveSession"`
		CanDeleteLastPasskey       bool `json:"canDeleteLastPasskey"`
		RequiresStepUp             bool `json:"requiresStepUp"`
	}

	MFAStatus struct {
		Enabled                bool `json:"enabled"`
		TOTPEnabled            bool `json:"totpEnabled"`
		PasskeyCount           int  `json:"passkeyCount"`
		RecoveryCodesRemaining int  `json:"recoveryCodesRemaining"`
	}

	TOTPEnrollment struct {
		ExpiresAt  time.Time `json:"expiresAt"`
		CeremonyID string    `json:"ceremonyId"`
		Secret     string    `json:"secret" doc:"Secret to type into an authenticator app"`
		QRCode     []byte    `json:"qrCode" doc:"PNG image of the QR code for the secret"`
	}

	StepUpGrant struct {
		ExpiresAt time.Time `json:"expiresAt"`
		Token     string    `json:"token"`
	}

	RecoveryCodesResponse struct {
		Codes []string `json:"codes" doc:"Recovery codes; shown only once"`
	}
)
