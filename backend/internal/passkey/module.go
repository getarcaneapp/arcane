package passkey

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	authInternal "getarcane.dev/arcane/v3/internal/auth"
	userInternal "getarcane.dev/arcane/v3/internal/user"
)

func RegisterPasskeys(api huma.API, passkeyService *PasskeyService, authService *authInternal.AuthService, userService *userInternal.UserService) {
	h := &PasskeyHandler{
		passkeyService: passkeyService,
		authService:    authService,
		userService:    userService,
	}
	public := []map[string][]string{}
	interactive := []map[string][]string{{"BearerAuth": {}}}

	huma.Register(api, huma.Operation{
		OperationID: "get-passkey-login-availability",
		Method:      http.MethodGet,
		Path:        "/auth/passkey/login/availability",
		Summary:     "Get passkey login availability",
		Tags:        []string{"Auth", "Passkeys"},
		Security:    public,
		Middlewares: huma.Middlewares{func(ctx huma.Context, next func(huma.Context)) {
			ctx.SetHeader("Cache-Control", "no-store")
			next(ctx)
		}},
	}, h.getLoginAvailability)

	huma.Register(api, huma.Operation{
		OperationID: "begin-passkey-login",
		Method:      http.MethodPost,
		Path:        "/auth/passkey/login/begin",
		Summary:     "Begin passkey login",
		Description: "Begin a discoverable WebAuthn passkey login ceremony",
		Tags:        []string{"Auth", "Passkeys"},
		Security:    public,
	}, h.BeginPasskeyLogin)
	huma.Register(api, huma.Operation{
		OperationID: "finish-passkey-login",
		Method:      http.MethodPost,
		Path:        "/auth/passkey/login/finish",
		Summary:     "Finish passkey login",
		Description: "Validate a discoverable WebAuthn assertion and create a session",
		Tags:        []string{"Auth", "Passkeys"},
		Security:    public,
	}, h.FinishPasskeyLogin)
	huma.Register(api, huma.Operation{
		OperationID: "finish-mobile-passkey-login",
		Method:      http.MethodPost,
		Path:        "/auth/passkey/mobile/finish",
		Summary:     "Finish mobile passkey login",
		Description: "Validate a browser assertion and create a one-time mobile exchange",
		Tags:        []string{"Auth", "Passkeys"},
		Security:    public,
	}, h.FinishMobilePasskeyLogin)
	huma.Register(api, huma.Operation{
		OperationID: "exchange-mobile-passkey-login",
		Method:      http.MethodPost,
		Path:        "/auth/passkey/mobile/exchange",
		Summary:     "Exchange mobile passkey login",
		Description: "Consume a verifier-bound mobile passkey transaction and create a session",
		Tags:        []string{"Auth", "Passkeys"},
		Security:    public,
	}, h.ExchangeMobilePasskeyLogin)

	huma.Register(api, huma.Operation{
		OperationID: "begin-passkey-mfa",
		Method:      http.MethodPost,
		Path:        "/auth/mfa/passkey/begin",
		Summary:     "Begin passkey MFA",
		Description: "Begin a WebAuthn assertion for a pending MFA transaction",
		Tags:        []string{"Auth", "MFA"},
		Security:    public,
	}, h.BeginMFA)
	huma.Register(api, huma.Operation{
		OperationID: "finish-passkey-mfa",
		Method:      http.MethodPost,
		Path:        "/auth/mfa/passkey/finish",
		Summary:     "Finish passkey MFA",
		Description: "Validate a WebAuthn MFA assertion and create the authenticated session",
		Tags:        []string{"Auth", "MFA"},
		Security:    public,
	}, h.FinishMFA)
	huma.Register(api, huma.Operation{
		OperationID: "finish-totp-mfa",
		Method:      http.MethodPost,
		Path:        "/auth/mfa/totp",
		Summary:     "Use an authenticator app code",
		Description: "Validate an authenticator app code for a pending MFA transaction and create the authenticated session",
		Tags:        []string{"Auth", "MFA"},
		Security:    public,
	}, h.UseTOTP)
	huma.Register(api, huma.Operation{
		OperationID: "use-passkey-recovery-code",
		Method:      http.MethodPost,
		Path:        "/auth/mfa/recovery",
		Summary:     "Use an MFA recovery code",
		Description: "Consume one recovery code for a pending MFA transaction",
		Tags:        []string{"Auth", "MFA"},
		Security:    public,
	}, h.UseRecoveryCode)

	huma.Register(api, huma.Operation{
		OperationID: "list-my-passkeys",
		Method:      http.MethodGet,
		Path:        "/auth/me/passkeys",
		Summary:     "List my passkeys",
		Tags:        []string{"Auth", "Passkeys"},
		Security:    interactive,
	}, h.ListMyPasskeys)
	huma.Register(api, huma.Operation{
		OperationID: "get-passkey-capabilities",
		Method:      http.MethodGet,
		Path:        "/auth/me/passkeys/capabilities",
		Summary:     "Get passkey capabilities",
		Tags:        []string{"Auth", "Passkeys"},
		Security:    interactive,
	}, h.GetCapabilities)
	huma.Register(api, huma.Operation{
		OperationID: "begin-passkey-registration",
		Method:      http.MethodPost,
		Path:        "/auth/me/passkeys/register/begin",
		Summary:     "Begin passkey registration",
		Tags:        []string{"Auth", "Passkeys"},
		Security:    interactive,
	}, h.BeginRegistration)
	huma.Register(api, huma.Operation{
		OperationID: "finish-passkey-registration",
		Method:      http.MethodPost,
		Path:        "/auth/me/passkeys/register/finish",
		Summary:     "Finish passkey registration",
		Tags:        []string{"Auth", "Passkeys"},
		Security:    interactive,
	}, h.FinishRegistration)
	huma.Register(api, huma.Operation{
		OperationID: "rename-my-passkey",
		Method:      http.MethodPatch,
		Path:        "/auth/me/passkeys/{id}",
		Summary:     "Rename my passkey",
		Tags:        []string{"Auth", "Passkeys"},
		Security:    interactive,
	}, h.RenamePasskey)
	huma.Register(api, huma.Operation{
		OperationID: "delete-my-passkey",
		Method:      http.MethodDelete,
		Path:        "/auth/me/passkeys/{id}",
		Summary:     "Delete my passkey",
		Tags:        []string{"Auth", "Passkeys"},
		Security:    interactive,
	}, h.DeletePasskey)
	huma.Register(api, huma.Operation{
		OperationID: "begin-passkey-step-up",
		Method:      http.MethodPost,
		Path:        "/auth/me/passkeys/reauth/begin",
		Summary:     "Begin passkey step-up",
		Tags:        []string{"Auth", "Passkeys"},
		Security:    interactive,
	}, h.BeginStepUp)
	huma.Register(api, huma.Operation{
		OperationID: "finish-passkey-step-up",
		Method:      http.MethodPost,
		Path:        "/auth/me/passkeys/reauth/finish",
		Summary:     "Finish passkey step-up",
		Tags:        []string{"Auth", "Passkeys"},
		Security:    interactive,
	}, h.FinishStepUp)
	huma.Register(api, huma.Operation{
		OperationID: "password-step-up",
		Method:      http.MethodPost,
		Path:        "/auth/me/passkeys/reauth/password",
		Summary:     "Reauthenticate with password",
		Tags:        []string{"Auth", "Passkeys"},
		Security:    interactive,
	}, h.PasswordStepUp)

	huma.Register(api, huma.Operation{
		OperationID: "get-passkey-mfa-status",
		Method:      http.MethodGet,
		Path:        "/auth/me/mfa",
		Summary:     "Get MFA status",
		Tags:        []string{"Auth", "MFA"},
		Security:    interactive,
	}, h.GetMFAStatus)
	huma.Register(api, huma.Operation{
		OperationID: "enable-passkey-mfa",
		Method:      http.MethodPost,
		Path:        "/auth/me/mfa/enable",
		Summary:     "Enable MFA",
		Tags:        []string{"Auth", "MFA"},
		Security:    interactive,
	}, h.EnableMFA)
	huma.Register(api, huma.Operation{
		OperationID: "disable-passkey-mfa",
		Method:      http.MethodPost,
		Path:        "/auth/me/mfa/disable",
		Summary:     "Disable MFA",
		Tags:        []string{"Auth", "MFA"},
		Security:    interactive,
	}, h.DisableMFA)
	huma.Register(api, huma.Operation{
		OperationID: "regenerate-passkey-recovery-codes",
		Method:      http.MethodPost,
		Path:        "/auth/me/mfa/recovery",
		Summary:     "Regenerate MFA recovery codes",
		Tags:        []string{"Auth", "MFA"},
		Security:    interactive,
	}, h.RegenerateRecoveryCodes)
	huma.Register(api, huma.Operation{
		OperationID: "begin-totp-enrollment",
		Method:      http.MethodPost,
		Path:        "/auth/me/mfa/totp/begin",
		Summary:     "Begin authenticator app setup",
		Tags:        []string{"Auth", "MFA"},
		Security:    interactive,
	}, h.BeginTOTPEnrollment)
	huma.Register(api, huma.Operation{
		OperationID: "finish-totp-enrollment",
		Method:      http.MethodPost,
		Path:        "/auth/me/mfa/totp/finish",
		Summary:     "Finish authenticator app setup",
		Description: "Save the authenticator app and turn on MFA; returns recovery codes when MFA was off",
		Tags:        []string{"Auth", "MFA"},
		Security:    interactive,
	}, h.FinishTOTPEnrollment)
	huma.Register(api, huma.Operation{
		OperationID: "remove-totp",
		Method:      http.MethodDelete,
		Path:        "/auth/me/mfa/totp",
		Summary:     "Remove the authenticator app",
		Tags:        []string{"Auth", "MFA"},
		Security:    interactive,
	}, h.RemoveTOTP)
	huma.Register(api, huma.Operation{
		OperationID: "totp-step-up",
		Method:      http.MethodPost,
		Path:        "/auth/me/mfa/totp/reauth",
		Summary:     "Reauthenticate with an authenticator app code",
		Tags:        []string{"Auth", "MFA"},
		Security:    interactive,
	}, h.TOTPStepUp)
}
