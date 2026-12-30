package passkey

import (
	"context"
	"encoding/json/v2"
	"errors"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	authInternal "getarcane.dev/arcane/v3/internal/auth"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/middleware"
	sessionInternal "getarcane.dev/arcane/v3/internal/session"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/arcane/v3/pkg/cookie"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/types/v3"
)

type (
	PasskeyHandler struct {
		passkeyService *PasskeyService
		authService    *authInternal.AuthService
		userService    *userInternal.UserService
	}

	passkeyCredentialBody struct {
		CeremonyID string         `json:"ceremonyId,omitempty"`
		Credential map[string]any `json:"credential"`
		Name       string         `json:"name,omitempty"`
	}

	mfaBeginBody struct {
		TransactionID string `json:"transactionId"`
	}

	mfaFinishBody struct {
		Credential    map[string]any `json:"credential"`
		TransactionID string         `json:"transactionId"`
	}

	mobilePasskeyFinishBody struct {
		CeremonyID    string         `json:"ceremonyId"`
		Credential    map[string]any `json:"credential"`
		CodeChallenge string         `json:"codeChallenge" minLength:"43" maxLength:"43"`
	}

	mobilePasskeyExchangeBody struct {
		TransactionID string `json:"transactionId"`
		CodeVerifier  string `json:"codeVerifier" minLength:"43" maxLength:"43"`
	}

	stepUpFinishBody struct {
		Credential    map[string]any `json:"credential"`
		TransactionID string         `json:"transactionId"`
	}

	recoveryBody struct {
		TransactionID string `json:"transactionId"`
		Code          string `json:"code"`
	}

	totpEnrollmentFinishBody struct {
		CeremonyID string `json:"ceremonyId"`
		Code       string `json:"code"`
	}

	totpReauthBody struct {
		Code string `json:"code"`
	}

	renamePasskeyBody struct {
		Name string `json:"name" minLength:"1" maxLength:"128"`
	}

	passwordReauthBody struct {
		Password string `json:"password" writeOnly:"true" minLength:"1"`
	}

	PasskeyLoginFinishInput struct {
		UserAgent string `header:"User-Agent"`
		Body      passkeyCredentialBody
	}

	PasskeyLoginFinishOutput struct {
		SetCookie []string `header:"Set-Cookie" doc:"Session cookie"`
		Body      types.ApiResponse[types.AuthenticationResponse]
	}

	MobilePasskeyFinishInput struct {
		Body mobilePasskeyFinishBody
	}

	MobilePasskeyExchangeInput struct {
		UserAgent string `header:"User-Agent"`
		Body      mobilePasskeyExchangeBody
	}

	MobilePasskeyExchangeOutput struct {
		Body types.ApiResponse[types.AuthenticationResponse]
	}

	PasskeyMFAStartInput struct {
		Body mfaBeginBody
	}

	PasskeyMFAFinishInput struct {
		Body mfaFinishBody
	}

	PasskeyMFAFinishOutput struct {
		SetCookie []string `header:"Set-Cookie" doc:"Session cookie"`
		Body      types.ApiResponse[types.AuthenticationResponse]
	}

	PasskeyRecoveryInput struct {
		Body recoveryBody
	}

	PasskeyRecoveryOutput struct {
		SetCookie []string `header:"Set-Cookie" doc:"Session cookie"`
		Body      types.ApiResponse[types.AuthenticationResponse]
	}

	passkeyBeginResponse struct {
		ExpiresAt     time.Time `json:"expiresAt"`
		Options       any       `json:"options"`
		CeremonyID    string    `json:"ceremonyId"`
		TransactionID string    `json:"transactionId,omitempty"`
	}

	BeginPasskeyRegistrationInput struct {
		StepUpToken string `header:"X-Step-Up-Token"`
	}

	FinishPasskeyRegistrationInput struct {
		UserAgent string `header:"User-Agent"`
		Body      passkeyCredentialBody
	}

	RenamePasskeyInput struct {
		ID          string `path:"id"`
		StepUpToken string `header:"X-Step-Up-Token"`
		Body        renamePasskeyBody
	}

	DeletePasskeyInput struct {
		ID          string `path:"id"`
		StepUpToken string `header:"X-Step-Up-Token"`
	}

	BeginStepUpInput struct{}

	FinishStepUpInput struct {
		Body stepUpFinishBody
	}

	PasswordStepUpInput struct {
		Body passwordReauthBody
	}

	MFASettingsInput struct {
		StepUpToken string `header:"X-Step-Up-Token"`
	}

	TOTPEnrollmentFinishInput struct {
		Body totpEnrollmentFinishBody
	}

	TOTPStepUpInput struct {
		Body totpReauthBody
	}

	MFARecoveryActionInput struct {
		StepUpToken string `header:"X-Step-Up-Token"`
		Action      string `query:"action" required:"true" enum:"regenerate" doc:"Recovery code action"`
	}
)

func (h *PasskeyHandler) getLoginAvailability(ctx context.Context, _ *struct{}) (*handlerutil.Out[types.PasskeyLoginAvailability], error) {
	available, err := h.passkeyService.LoginAvailable(ctx)
	if err != nil {
		return nil, passkeyHTTPError(err)
	}
	return &handlerutil.Out[types.PasskeyLoginAvailability]{
		Body: types.ApiResponse[types.PasskeyLoginAvailability]{
			Success: true,
			Data: types.PasskeyLoginAvailability{
				Available: available,
			},
		},
	}, nil
}

func (h *PasskeyHandler) BeginPasskeyLogin(ctx context.Context, _ *struct{}) (*handlerutil.Out[passkeyBeginResponse], error) {
	challenge, err := h.passkeyService.BeginPasskeyLogin(ctx)
	if err != nil {
		return nil, passkeyHTTPError(err)
	}
	return &handlerutil.Out[passkeyBeginResponse]{Body: types.ApiResponse[passkeyBeginResponse]{Success: true, Data: passkeyBeginResponseFromChallenge(challenge)}}, nil
}

func (h *PasskeyHandler) FinishPasskeyLogin(ctx context.Context, input *PasskeyLoginFinishInput) (*PasskeyLoginFinishOutput, error) {
	payload, err := marshalCredential(input.Body.Credential)
	if err != nil {
		return nil, huma.Error400BadRequest("invalid passkey response")
	}
	userModel, err := h.passkeyService.FinishPasskeyLogin(ctx, input.Body.CeremonyID, payload)
	if err != nil {
		return nil, passkeyHTTPError(err)
	}
	meta := types.SessionMeta{UserAgent: input.UserAgent, IPAddress: middleware.GetRemoteAddrFromContext(ctx)}
	tokenPair, err := h.authService.CompleteLogin(ctx, userModel, meta, sessionInternal.UserSessionSourcePasskey, "")
	if err != nil {
		return nil, huma.Error500InternalServerError("authentication failed")
	}
	response, err := h.authenticationResponse(ctx, userModel, tokenPair)
	if err != nil {
		return nil, err
	}
	return &PasskeyLoginFinishOutput{
		SetCookie: tokenPair.CookieHeaders(cookie.SecureCookieFromContext(ctx)),
		Body:      types.ApiResponse[types.AuthenticationResponse]{Success: true, Data: *response},
	}, nil
}

func (h *PasskeyHandler) FinishMobilePasskeyLogin(ctx context.Context, input *MobilePasskeyFinishInput) (*handlerutil.Out[types.MobilePasskeyCompletion], error) {
	payload, err := marshalCredential(input.Body.Credential)
	if err != nil {
		return nil, huma.Error400BadRequest("invalid passkey response")
	}
	completion, err := h.passkeyService.FinishMobilePasskeyLogin(ctx, input.Body.CeremonyID, payload, input.Body.CodeChallenge)
	if err != nil {
		return nil, passkeyHTTPError(err)
	}
	return &handlerutil.Out[types.MobilePasskeyCompletion]{Body: types.ApiResponse[types.MobilePasskeyCompletion]{Success: true, Data: *completion}}, nil
}

func (h *PasskeyHandler) ExchangeMobilePasskeyLogin(ctx context.Context, input *MobilePasskeyExchangeInput) (*MobilePasskeyExchangeOutput, error) {
	userModel, err := h.passkeyService.ExchangeMobilePasskeyLogin(ctx, input.Body.TransactionID, input.Body.CodeVerifier)
	if err != nil {
		return nil, passkeyHTTPError(err)
	}
	meta := types.SessionMeta{UserAgent: input.UserAgent, IPAddress: middleware.GetRemoteAddrFromContext(ctx)}
	tokenPair, err := h.authService.CompleteLogin(ctx, userModel, meta, sessionInternal.UserSessionSourcePasskey, "")
	if err != nil {
		return nil, huma.Error500InternalServerError("authentication failed")
	}
	response, err := h.authenticationResponse(ctx, userModel, tokenPair)
	if err != nil {
		return nil, err
	}
	return &MobilePasskeyExchangeOutput{
		Body: types.ApiResponse[types.AuthenticationResponse]{Success: true, Data: *response},
	}, nil
}

func (h *PasskeyHandler) BeginMFA(ctx context.Context, input *PasskeyMFAStartInput) (*handlerutil.Out[types.MFAChallenge], error) {
	challenge, err := h.passkeyService.BeginMFAForTransaction(ctx, input.Body.TransactionID)
	if err != nil {
		return nil, passkeyHTTPError(err)
	}
	return &handlerutil.Out[types.MFAChallenge]{Body: types.ApiResponse[types.MFAChallenge]{Success: true, Data: *challenge}}, nil
}

func (h *PasskeyHandler) FinishMFA(ctx context.Context, input *PasskeyMFAFinishInput) (*PasskeyMFAFinishOutput, error) {
	payload, err := marshalCredential(input.Body.Credential)
	if err != nil {
		return nil, huma.Error400BadRequest("invalid passkey response")
	}
	completion, err := h.passkeyService.FinishMFA(ctx, input.Body.TransactionID, payload)
	if err != nil {
		return nil, passkeyHTTPError(err)
	}
	tokenPair, err := h.authService.CompleteLogin(ctx, completion.User, completion.Meta, completion.Source, completion.Meta.MFAMethod)
	if err != nil {
		return nil, huma.Error500InternalServerError("authentication failed")
	}
	response, err := h.authenticationResponse(ctx, completion.User, tokenPair)
	if err != nil {
		return nil, err
	}
	return &PasskeyMFAFinishOutput{
		SetCookie: tokenPair.CookieHeaders(cookie.SecureCookieFromContext(ctx)),
		Body:      types.ApiResponse[types.AuthenticationResponse]{Success: true, Data: *response},
	}, nil
}

func (h *PasskeyHandler) UseRecoveryCode(ctx context.Context, input *PasskeyRecoveryInput) (*PasskeyRecoveryOutput, error) {
	completion, err := h.passkeyService.FinishRecoveryCode(ctx, input.Body.TransactionID, input.Body.Code)
	if err != nil {
		return nil, passkeyHTTPError(err)
	}
	return h.completeMFACode(ctx, completion)
}

func (h *PasskeyHandler) UseTOTP(ctx context.Context, input *PasskeyRecoveryInput) (*PasskeyRecoveryOutput, error) {
	completion, err := h.passkeyService.FinishTOTP(ctx, input.Body.TransactionID, input.Body.Code)
	if err != nil {
		return nil, passkeyHTTPError(err)
	}
	return h.completeMFACode(ctx, completion)
}

func (h *PasskeyHandler) completeMFACode(ctx context.Context, completion *AuthenticationCompletion) (*PasskeyRecoveryOutput, error) {
	tokenPair, err := h.authService.CompleteLogin(ctx, completion.User, completion.Meta, completion.Source, completion.Meta.MFAMethod)
	if err != nil {
		return nil, huma.Error500InternalServerError("authentication failed")
	}
	response, err := h.authenticationResponse(ctx, completion.User, tokenPair)
	if err != nil {
		return nil, err
	}
	return &PasskeyRecoveryOutput{
		SetCookie: tokenPair.CookieHeaders(cookie.SecureCookieFromContext(ctx)),
		Body:      types.ApiResponse[types.AuthenticationResponse]{Success: true, Data: *response},
	}, nil
}

func (h *PasskeyHandler) ListMyPasskeys(ctx context.Context, _ *struct{}) (*handlerutil.Out[[]types.PasskeySummary], error) {
	userModel, _, err := handlerutil.RequireInteractiveSession(ctx, "passkey management requires an interactive session")
	if err != nil {
		return nil, err
	}
	rows, err := h.passkeyService.ListPasskeys(ctx, userModel.ID)
	if err != nil {
		return nil, passkeyHTTPError(err)
	}
	return &handlerutil.Out[[]types.PasskeySummary]{Body: types.ApiResponse[[]types.PasskeySummary]{Success: true, Data: rows}}, nil
}

func (h *PasskeyHandler) GetCapabilities(ctx context.Context, _ *struct{}) (*handlerutil.Out[types.PasskeyCapabilities], error) {
	userModel, _, err := handlerutil.RequireInteractiveSession(ctx, "passkey management requires an interactive session")
	if err != nil {
		return nil, err
	}
	capabilities, err := h.passkeyService.GetCapabilities(ctx, userModel.ID, h.authService.IsOidcEnabled())
	if err != nil {
		return nil, passkeyHTTPError(err)
	}
	return &handlerutil.Out[types.PasskeyCapabilities]{Body: types.ApiResponse[types.PasskeyCapabilities]{Success: true, Data: *capabilities}}, nil
}

func (h *PasskeyHandler) BeginRegistration(ctx context.Context, input *BeginPasskeyRegistrationInput) (*handlerutil.Out[passkeyBeginResponse], error) {
	userModel, sessionID, err := handlerutil.RequireInteractiveSession(ctx, "passkey management requires an interactive session")
	if err != nil {
		return nil, err
	}
	challenge, err := h.passkeyService.BeginRegistration(ctx, userModel.ID, sessionID, input.StepUpToken)
	if err != nil {
		return nil, passkeyHTTPError(err)
	}
	return &handlerutil.Out[passkeyBeginResponse]{Body: types.ApiResponse[passkeyBeginResponse]{Success: true, Data: passkeyBeginResponseFromChallenge(challenge)}}, nil
}

func (h *PasskeyHandler) FinishRegistration(ctx context.Context, input *FinishPasskeyRegistrationInput) (*handlerutil.Out[types.PasskeySummary], error) {
	userModel, sessionID, err := handlerutil.RequireInteractiveSession(ctx, "passkey management requires an interactive session")
	if err != nil {
		return nil, err
	}
	payload, err := marshalCredential(input.Body.Credential)
	if err != nil {
		return nil, huma.Error400BadRequest("invalid passkey response")
	}
	row, err := h.passkeyService.FinishRegistration(ctx, FinishRegistrationRequest{
		UserID:     userModel.ID,
		SessionID:  sessionID,
		CeremonyID: input.Body.CeremonyID,
		Payload:    payload,
		Name:       input.Body.Name,
	})
	if err != nil {
		return nil, passkeyHTTPError(err)
	}
	return &handlerutil.Out[types.PasskeySummary]{Body: types.ApiResponse[types.PasskeySummary]{Success: true, Data: *row}}, nil
}

func (h *PasskeyHandler) RenamePasskey(ctx context.Context, input *RenamePasskeyInput) (*handlerutil.Out[types.PasskeySummary], error) {
	userModel, sessionID, err := handlerutil.RequireInteractiveSession(ctx, "passkey management requires an interactive session")
	if err != nil {
		return nil, err
	}
	row, err := h.passkeyService.RenamePasskey(ctx, RenamePasskeyRequest{
		UserID:      userModel.ID,
		PasskeyID:   input.ID,
		Name:        input.Body.Name,
		SessionID:   sessionID,
		StepUpToken: input.StepUpToken,
	})
	if err != nil {
		return nil, passkeyHTTPError(err)
	}
	return &handlerutil.Out[types.PasskeySummary]{Body: types.ApiResponse[types.PasskeySummary]{Success: true, Data: *row}}, nil
}

func (h *PasskeyHandler) DeletePasskey(ctx context.Context, input *DeletePasskeyInput) (*handlerutil.Out[types.MessageResponse], error) {
	userModel, sessionID, err := handlerutil.RequireInteractiveSession(ctx, "passkey management requires an interactive session")
	if err != nil {
		return nil, err
	}
	if deletePasskeyErr := h.passkeyService.DeletePasskey(ctx, DeletePasskeyRequest{
		UserID:              userModel.ID,
		PasskeyID:           input.ID,
		SessionID:           sessionID,
		StepUpToken:         input.StepUpToken,
		OidcFallbackAllowed: h.authService.IsOidcEnabled(),
	}); deletePasskeyErr != nil {
		return nil, passkeyHTTPError(deletePasskeyErr)
	}
	return handlerutil.MessageOutput("Passkey deleted", ""), nil
}

func (h *PasskeyHandler) BeginStepUp(ctx context.Context, _ *BeginStepUpInput) (*handlerutil.Out[passkeyBeginResponse], error) {
	userModel, sessionID, err := handlerutil.RequireInteractiveSession(ctx, "passkey management requires an interactive session")
	if err != nil {
		return nil, err
	}
	challenge, err := h.passkeyService.BeginStepUp(ctx, userModel.ID, sessionID, types.SessionMeta{IPAddress: middleware.GetRemoteAddrFromContext(ctx)})
	if err != nil {
		return nil, passkeyHTTPError(err)
	}
	return &handlerutil.Out[passkeyBeginResponse]{Body: types.ApiResponse[passkeyBeginResponse]{Success: true, Data: passkeyBeginResponseFromChallenge(challenge)}}, nil
}

func (h *PasskeyHandler) FinishStepUp(ctx context.Context, input *FinishStepUpInput) (*handlerutil.Out[types.StepUpGrant], error) {
	_, sessionID, err := handlerutil.RequireInteractiveSession(ctx, "passkey management requires an interactive session")
	if err != nil {
		return nil, err
	}
	payload, err := marshalCredential(input.Body.Credential)
	if err != nil {
		return nil, huma.Error400BadRequest("invalid passkey response")
	}
	grant, err := h.passkeyService.FinishStepUp(ctx, input.Body.TransactionID, sessionID, payload)
	if err != nil {
		return nil, passkeyHTTPError(err)
	}
	return &handlerutil.Out[types.StepUpGrant]{Body: types.ApiResponse[types.StepUpGrant]{Success: true, Data: *grant}}, nil
}

func (h *PasskeyHandler) PasswordStepUp(ctx context.Context, input *PasswordStepUpInput) (*handlerutil.Out[types.StepUpGrant], error) {
	actor, sessionID, err := handlerutil.RequireInteractiveSession(ctx, "passkey management requires an interactive session")
	if err != nil {
		return nil, err
	}
	userModel, exists := userInternal.CurrentUserFromContext(ctx)
	if !exists || userModel == nil {
		return nil, huma.Error401Unauthorized("Not authenticated")
	}
	if strings.TrimSpace(userModel.PasswordHash) == "" {
		return nil, huma.Error400BadRequest("this account has no local password")
	}
	if validatePasswordErr := h.userService.ValidatePassword(ctx, userModel.PasswordHash, input.Body.Password); validatePasswordErr != nil {
		return nil, huma.Error401Unauthorized("password is incorrect")
	}
	grant, err := h.passkeyService.CreatePasswordStepUpGrant(ctx, actor.ID, sessionID)
	if err != nil {
		return nil, passkeyHTTPError(err)
	}
	return &handlerutil.Out[types.StepUpGrant]{Body: types.ApiResponse[types.StepUpGrant]{Success: true, Data: *grant}}, nil
}

func (h *PasskeyHandler) GetMFAStatus(ctx context.Context, _ *struct{}) (*handlerutil.Out[types.MFAStatus], error) {
	userModel, _, err := handlerutil.RequireInteractiveSession(ctx, "MFA management requires an interactive session")
	if err != nil {
		return nil, err
	}
	status, err := h.passkeyService.GetMFAStatus(ctx, userModel.ID)
	if err != nil {
		return nil, passkeyHTTPError(err)
	}
	return &handlerutil.Out[types.MFAStatus]{Body: types.ApiResponse[types.MFAStatus]{Success: true, Data: *status}}, nil
}

func (h *PasskeyHandler) EnableMFA(ctx context.Context, input *MFASettingsInput) (*handlerutil.Out[types.RecoveryCodesResponse], error) {
	userModel, sessionID, err := handlerutil.RequireInteractiveSession(ctx, "MFA management requires an interactive session")
	if err != nil {
		return nil, err
	}
	codes, err := h.passkeyService.EnableMFA(ctx, userModel.ID, sessionID, input.StepUpToken)
	if err != nil {
		return nil, passkeyHTTPError(err)
	}
	return &handlerutil.Out[types.RecoveryCodesResponse]{Body: types.ApiResponse[types.RecoveryCodesResponse]{Success: true, Data: types.RecoveryCodesResponse{Codes: codes}}}, nil
}

func (h *PasskeyHandler) DisableMFA(ctx context.Context, input *MFASettingsInput) (*handlerutil.Out[types.MessageResponse], error) {
	userModel, sessionID, err := handlerutil.RequireInteractiveSession(ctx, "MFA management requires an interactive session")
	if err != nil {
		return nil, err
	}
	if disableMFAErr := h.passkeyService.DisableMFA(ctx, userModel.ID, sessionID, input.StepUpToken); disableMFAErr != nil {
		return nil, passkeyHTTPError(disableMFAErr)
	}
	return handlerutil.MessageOutput("MFA disabled", ""), nil
}

func (h *PasskeyHandler) RegenerateRecoveryCodes(ctx context.Context, input *MFARecoveryActionInput) (*handlerutil.Out[types.RecoveryCodesResponse], error) {
	userModel, sessionID, err := handlerutil.RequireInteractiveSession(ctx, "MFA management requires an interactive session")
	if err != nil {
		return nil, err
	}
	codes, err := h.passkeyService.RegenerateRecoveryCodes(ctx, userModel.ID, sessionID, input.StepUpToken)
	if err != nil {
		return nil, passkeyHTTPError(err)
	}
	return &handlerutil.Out[types.RecoveryCodesResponse]{Body: types.ApiResponse[types.RecoveryCodesResponse]{Success: true, Data: types.RecoveryCodesResponse{Codes: codes}}}, nil
}

func (h *PasskeyHandler) BeginTOTPEnrollment(ctx context.Context, input *MFASettingsInput) (*handlerutil.Out[types.TOTPEnrollment], error) {
	userModel, sessionID, err := handlerutil.RequireInteractiveSession(ctx, "MFA management requires an interactive session")
	if err != nil {
		return nil, err
	}
	enrollment, err := h.passkeyService.BeginTOTPEnrollment(ctx, userModel.ID, sessionID, input.StepUpToken)
	if err != nil {
		return nil, passkeyHTTPError(err)
	}
	return &handlerutil.Out[types.TOTPEnrollment]{Body: types.ApiResponse[types.TOTPEnrollment]{Success: true, Data: *enrollment}}, nil
}

func (h *PasskeyHandler) FinishTOTPEnrollment(ctx context.Context, input *TOTPEnrollmentFinishInput) (*handlerutil.Out[types.RecoveryCodesResponse], error) {
	userModel, sessionID, err := handlerutil.RequireInteractiveSession(ctx, "MFA management requires an interactive session")
	if err != nil {
		return nil, err
	}
	codes, err := h.passkeyService.FinishTOTPEnrollment(ctx, userModel.ID, sessionID, input.Body.CeremonyID, input.Body.Code)
	if err != nil {
		return nil, passkeyHTTPError(err)
	}
	return &handlerutil.Out[types.RecoveryCodesResponse]{Body: types.ApiResponse[types.RecoveryCodesResponse]{Success: true, Data: types.RecoveryCodesResponse{Codes: codes}}}, nil
}

func (h *PasskeyHandler) RemoveTOTP(ctx context.Context, input *MFASettingsInput) (*handlerutil.Out[types.MessageResponse], error) {
	userModel, sessionID, err := handlerutil.RequireInteractiveSession(ctx, "MFA management requires an interactive session")
	if err != nil {
		return nil, err
	}
	if removeErr := h.passkeyService.RemoveTOTP(ctx, userModel.ID, sessionID, input.StepUpToken); removeErr != nil {
		return nil, passkeyHTTPError(removeErr)
	}
	return handlerutil.MessageOutput("Authenticator app removed", ""), nil
}

func (h *PasskeyHandler) TOTPStepUp(ctx context.Context, input *TOTPStepUpInput) (*handlerutil.Out[types.StepUpGrant], error) {
	userModel, sessionID, err := handlerutil.RequireInteractiveSession(ctx, "MFA management requires an interactive session")
	if err != nil {
		return nil, err
	}
	grant, err := h.passkeyService.CreateTOTPStepUpGrant(ctx, userModel.ID, sessionID, input.Body.Code)
	if err != nil {
		return nil, passkeyHTTPError(err)
	}
	return &handlerutil.Out[types.StepUpGrant]{Body: types.ApiResponse[types.StepUpGrant]{Success: true, Data: *grant}}, nil
}

func (h *PasskeyHandler) authenticationResponse(ctx context.Context, userModel *userInternal.User, tokenPair *authInternal.TokenPair) (*types.AuthenticationResponse, error) {
	if userModel == nil || tokenPair == nil {
		return nil, huma.Error500InternalServerError("authentication failed")
	}
	userDTO, err := h.userService.ToUserResponseDto(ctx, *userModel)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to map user")
	}
	expiresAt := tokenPair.ExpiresAt
	return &types.AuthenticationResponse{
		Success:      true,
		Status:       types.AuthenticationStatusAuthenticated,
		Token:        tokenPair.AccessToken,
		RefreshToken: tokenPair.RefreshToken,
		ExpiresAt:    &expiresAt,
		User:         &userDTO,
	}, nil
}

func passkeyBeginResponseFromChallenge(challenge *PasskeyChallenge) passkeyBeginResponse {
	return passkeyBeginResponse{
		CeremonyID:    challenge.CeremonyID,
		TransactionID: challenge.TransactionID,
		Options:       challenge.Options,
		ExpiresAt:     challenge.ExpiresAt,
	}
}

func marshalCredential(credential map[string]any) ([]byte, error) {
	if len(credential) == 0 {
		return nil, errors.New("credential is required")
	}
	return json.Marshal(credential)
}

func passkeyHTTPError(err error) error {
	switch {
	case errors.Is(err, ErrPasskeyNotFound):
		return huma.Error404NotFound("passkey not found")
	case errors.Is(err, ErrPasskeyExists):
		return huma.Error409Conflict("passkey is already registered")
	case errors.Is(err, ErrPasskeyMFAEnabled):
		return huma.Error409Conflict("turn off MFA before you remove your last passkey or authenticator app")
	case errors.Is(err, ErrPasskeyLastCredential):
		return huma.Error409Conflict("another usable authentication method is required")
	case errors.Is(err, ErrPasskeyStepUpRequired):
		return huma.Error401Unauthorized("fresh step-up authentication is required")
	case errors.Is(err, ErrPasskeyNoCredential):
		return huma.Error409Conflict("no passkeys are registered")
	case errors.Is(err, ErrPasskeyServiceUnavailable):
		return huma.Error409Conflict("passkeys need a host name: set ARCANE_APP_URL to a URL with a domain name, not an IP address")
	case errors.Is(err, ErrPasskeyRecoveryCode):
		return huma.Error401Unauthorized("invalid recovery code")
	case errors.Is(err, ErrTOTPCode):
		// Not a 401: the web client refreshes the session and resends those, which would use up two attempts.
		return huma.Error400BadRequest("invalid authenticator code")
	case errors.Is(err, ErrTOTPThrottled):
		return huma.Error429TooManyRequests("too many authenticator code attempts; wait a minute and try again")
	case errors.Is(err, ErrTOTPAlreadyEnrolled):
		return huma.Error409Conflict("an authenticator app is already set up")
	case errors.Is(err, ErrTOTPNotEnrolled):
		return huma.Error409Conflict("no authenticator app is set up")
	case errors.Is(err, ErrPasskeyName):
		return huma.Error400BadRequest("invalid passkey name")
	case errors.Is(err, ErrPasskeyMFAAlreadyEnabled):
		return huma.Error409Conflict("MFA is already enabled")
	case errors.Is(err, ErrPasskeyMFANotEnabled):
		return huma.Error409Conflict("MFA is not enabled")
	case errors.Is(err, ErrPasskeyCeremony), errors.Is(err, ErrPasskeyTransaction), errors.Is(err, ErrPasskeyResponse):
		return huma.Error400BadRequest("invalid or expired authentication attempt")
	case errors.Is(err, common.ErrUserDisabled):
		return handlerutil.APIError(err)
	default:
		return huma.Error500InternalServerError("authentication failed")
	}
}
