package session

const (
	UserSessionSourceLocal     = "local"
	UserSessionSourceOidc      = "oidc"
	UserSessionSourceFederated = "federated"
	UserSessionSourcePasskey   = "passkey"
	PasskeyMFAMethod           = "passkey"
	TOTPMFAMethod              = "totp"
	RecoveryCodeMFAMethod      = "recovery_code"
)
