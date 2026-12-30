package auth

import (
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/config"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var totpCodePattern = regexp.MustCompile(`^\d{6}$`)

func Command() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"arcane:scope": cmdutil.ScopeGlobal},
		Use:         "auth",
		Aliases:     []string{"authentication"},
		Short:       "Sign in and manage your account",
	}
	cmd.AddCommand(newFederatedCmd(), newLoginCmd(), newLogoutCmd(), newMeCmd(), newPasswordCmd(), newRefreshCmd(), newOidcStatusCmd(), newAPIKeysCmd())
	cmd.AddCommand(newProfileCmd(), newAvatarCmd(), newBackdropCmd(), newPasskeysCmd(), newMFACmd())
	return cmd
}

func newLoginCmd() *cobra.Command {
	var opts struct {
		username     string
		passwordFile string
		recoveryFile string
	}
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Sign in with your browser, or with a username and password",
		Long: "Sign in to Arcane. Without --username, you sign in with your identity provider in a browser.\n\n" +
			"With --username, Arcane asks for your password. If your account uses MFA, it also asks for a code from your authenticator app or one of your recovery codes. Passkeys need a browser. " +
			"You can pipe the password on the first line of stdin and the code on the second.\n\n" +
			"With --json, the tokens are printed and not saved.",
		Example: `  arcane-cli auth login
  arcane-cli auth login --username alex
  arcane-cli auth login --username alex --password-file ./password.txt`,
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.username == "" && (opts.passwordFile != "" || opts.recoveryFile != "") {
				return errors.New("--password-file and --recovery-file need --username")
			}
			c, err := cmdutil.UnauthClientFromCommand(cmd)
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("username") {
				session, loginErr := passwordLogin(cmd, c, opts.username, opts.passwordFile, opts.recoveryFile)
				if loginErr != nil {
					return loginErr
				}
				return saveSession(cmd, session)
			}

			reqBody, err := json.Marshal(types.OidcDeviceAuthRequest{})
			if err != nil {
				return fmt.Errorf("failed to marshal request: %w", err)
			}

			resp, err := c.Request(cmd.Context(), http.MethodPost, clitypes.OIDCDeviceCode(), reqBody)
			if err != nil {
				return fmt.Errorf("device authorization failed: %w", err)
			}
			defer func() { _ = resp.Body.Close() }()

			bodyBytes, err := io.ReadAll(resp.Body)
			if err != nil {
				return fmt.Errorf("failed to read response: %w", err)
			}

			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				return fmt.Errorf("device authorization failed: %w", &client.StatusError{StatusCode: resp.StatusCode, Body: string(bodyBytes)})
			}

			var deviceAuth types.OidcDeviceAuthResponse
			if unmarshalErr := json.Unmarshal(bodyBytes, &deviceAuth); unmarshalErr != nil {
				return fmt.Errorf("failed to parse response: %w", unmarshalErr)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Device Login\nVerification URL: %s\n", deviceAuth.VerificationUri)
				if deviceAuth.VerificationUriComplete != "" {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Verification URL (complete): %s\n", deviceAuth.VerificationUriComplete)
				}
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "User code: %s\nComplete authorization in your browser to finish login.\n", deviceAuth.UserCode)
			} else {
				output.Header("Sign in with your browser")
				output.KeyValue("Open", deviceAuth.VerificationUri)
				output.KeyValue("Or open directly", deviceAuth.VerificationUriComplete)
				output.KeyValue("Code", deviceAuth.UserCode)
				output.Info("Waiting for you to finish in the browser. Press Ctrl+C to stop.")
			}

			tokenResult, tokenErr := pollDeviceToken(cmd, c, deviceAuth)
			if tokenErr != nil {
				return tokenErr
			}

			return saveSession(cmd, tokenResult)
		},
	}
	cmd.Flags().StringVarP(&opts.username, "username", "u", "", "Sign in with this username and a password")
	cmd.Flags().StringVar(&opts.passwordFile, "password-file", "", passwordFileUsage)
	cmd.Flags().StringVar(&opts.recoveryFile, "recovery-file", "", "Read an MFA recovery code from this file (default: hidden prompt, or the next line of stdin)")
	return cmd
}

func passwordLogin(cmd *cobra.Command, c *client.Client, username, passwordFile, recoveryFile string) (types.AuthenticationResponse, error) {
	password, err := cmdutil.ReadSecret(cmd, passwordFile, "Password", "password-file")
	if err != nil {
		return types.AuthenticationResponse{}, err
	}
	login, err := c.DoJSON[types.ApiResponse[types.AuthenticationResponse]](cmd.Context(), http.MethodPost, clitypes.AuthLogin(), types.AuthLogin{
		Username: username,
		Password: password,
	})
	if err != nil {
		return types.AuthenticationResponse{}, fmt.Errorf("sign-in failed: %w", err)
	}
	if login.Data.Status == types.AuthenticationStatusMFARequired {
		challenge := kit.FromPtr(login.Data.MFA)
		acceptsTOTP := recoveryFile == "" && slices.Contains(challenge.Methods, "totp")
		output.Warning("This account uses MFA. Enter %sone of your recovery codes. Each recovery code works once.", kit.Ternary(acceptsTOTP, "the code from your authenticator app or ", ""))
		code, codeErr := cmdutil.ReadSecret(cmd, recoveryFile, kit.Ternary(acceptsTOTP, "Authenticator or recovery code", "Recovery code"), "recovery-file")
		if codeErr != nil {
			return types.AuthenticationResponse{}, codeErr
		}
		isTOTP := acceptsTOTP && totpCodePattern.MatchString(strings.Join(strings.Fields(code), ""))
		login, err = c.DoJSON[types.ApiResponse[types.AuthenticationResponse]](cmd.Context(), http.MethodPost, kit.Ternary(isTOTP, clitypes.AuthMFATOTP(), clitypes.AuthMFARecovery()), map[string]string{
			"transactionId": challenge.TransactionID,
			"code":          code,
		})
		if err != nil {
			return types.AuthenticationResponse{}, fmt.Errorf("sign-in failed: %w", err)
		}
	}
	if login.Data.Token == "" {
		return types.AuthenticationResponse{}, errors.New("sign-in failed: the server did not return a session")
	}
	return login.Data, nil
}

func saveSession(cmd *cobra.Command, session types.AuthenticationResponse) error {
	if cmdutil.JSONOutputEnabled(cmd) {
		return cmdutil.PrintJSON(session)
	}
	cfg, err := config.Load(cmd.Context())
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}
	cfg.JWTToken = session.Token
	cfg.RefreshToken = session.RefreshToken
	cfg.APIKey = ""
	if saveErr := config.SaveTokens(cmd.Context(), cfg); saveErr != nil {
		return fmt.Errorf("failed to save token: %w", saveErr)
	}

	output.Success("Signed in")
	path, _ := config.AuthPath()
	output.KeyValue("Session Saved To", path)
	if session.User != nil && session.User.RequiresPasswordChange {
		output.Warning("You must change your password before you can do anything else. Run `arcane-cli auth password`.")
	}
	return nil
}

func newLogoutCmd() *cobra.Command {
	var opts struct {
		others bool
		force  bool
	}
	cmd := &cobra.Command{
		Use:   "logout",
		Short: "Sign out of Arcane",
		Long: "Sign out of Arcane on this computer. An API key in your config stays and keeps working.\n\n" +
			"With --others, stay signed in here and sign out everywhere else. Every other browser, phone and command line signed in as you must sign in again. API keys keep working.",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			if opts.others {
				cfg, loadErr := config.Load(cmd.Context())
				if loadErr != nil {
					return fmt.Errorf("failed to load config: %w", loadErr)
				}
				return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
					Force: opts.force,
					Prompt: kit.Ternary(cfg.APIKey == "",
						"Sign out all your other sessions? Every other browser, phone and command line signed in as you must sign in again. API keys keep working.",
						"Sign out all sessions of the API key's owner? Every browser, phone and command line signed in as that user must sign in again. API keys keep working."),
					Path:           clitypes.AuthSessions(),
					FailureMessage: "failed to sign out the other sessions",
					SuccessMessage: "All other sessions are signed out",
				})
			}

			cfg, err := config.Load(cmd.Context())
			if err != nil {
				return fmt.Errorf("failed to load config: %w", err)
			}
			result, err := c.PostJSON[types.MessageResponse](cmd.Context(), clitypes.AuthLogout(), types.AuthLogout{RefreshToken: cfg.RefreshToken})
			if err != nil {
				return fmt.Errorf("logout failed: %w", err)
			}
			if saveErr := config.ClearTokens(cmd.Context(), cfg); saveErr != nil {
				return fmt.Errorf("failed to clear token: %w", saveErr)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(result.Data)
			}

			output.Success("Signed out")
			if strings.TrimSpace(os.Getenv("ARCANE_TOKEN")) != "" {
				output.Warning("ARCANE_TOKEN is still set, but its session has ended. Commands fail until you remove it with `unset ARCANE_TOKEN`.")
			}
			if cfg.APIKey != "" {
				output.Warning("The API key in your config still works. Remove it with `arcane-cli config set api-key \"\"`.")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&opts.others, "others", false, "Sign out every other session and keep this one")
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt of --others")
	return cmd
}

func newMeCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "me",
		Short:        "Show the signed-in user and their roles",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.User]{
				Method:         http.MethodGet,
				Path:           clitypes.AuthMe(),
				FailureMessage: "failed to get user info",
				Render: func(data types.User) error {
					output.Header("Current User")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Username", data.Username)
					output.KeyValue("Display Name", data.DisplayName)
					output.KeyValue("Email", data.Email)
					output.KeyValue("Global Admin", data.IsGlobalAdmin)
					groups := make([]string, len(data.Groups))
					for i, group := range data.Groups {
						groups[i] = group.Name
					}
					output.KeyValue("Groups", groups)
					output.KeyValue("Created", data.CreatedAt)
					output.KeyValue("Last Login", data.LastLogin)
					rows := make([][]string, len(data.RoleAssignments))
					for i, assignment := range data.RoleAssignments {
						rows[i] = []string{cmp.Or(assignment.RoleName, assignment.RoleID), cmp.Or(kit.FromPtr(assignment.EnvironmentID), "global"), assignment.Source}
					}
					if tableErr := cmdutil.PrintTable(cmd, []string{"ROLE", "AGENT", "SOURCE"}, rows, cmdutil.TableSummary{Resource: "role assignments"}); tableErr != nil {
						return tableErr
					}
					output.Info("Use --json to list every permission")
					return nil
				},
			})
		},
	}
}

func newPasswordCmd() *cobra.Command {
	var opts struct {
		currentPassword string
		newPassword     string
	}
	cmd := &cobra.Command{
		Use:          "password",
		Short:        "Change password",
		Long:         "Change your password. This signs out your other sessions.\n\nArcane asks for both passwords. You can also pipe them on stdin, one per line, with the current password first.",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			currentPassword := opts.currentPassword
			newPassword := opts.newPassword

			if currentPassword == "" {
				var err error
				if currentPassword, err = output.Secret(cmd.Context(), cmd.InOrStdin(), cmd.ErrOrStderr(), "Current password", "current"); err != nil {
					return fmt.Errorf("failed to read current password: %w", err)
				}
			}

			if newPassword == "" {
				var err error
				if newPassword, err = cmdutil.ReadNewPassword(cmd, "", "new"); err != nil {
					return err
				}
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.AuthPassword(),
				Body:           types.PasswordChange{CurrentPassword: currentPassword, NewPassword: newPassword},
				FailureMessage: "password change failed",
				Render: func(types.MessageResponse) error {
					output.Success("Password changed. Your other sessions are signed out.")
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.currentPassword, "current", "", "Current password (visible in your shell history; leave it out to be asked)")
	cmd.Flags().StringVar(&opts.newPassword, "new", "", "New password (visible in your shell history; leave it out to be asked)")
	return cmd
}

func newRefreshCmd() *cobra.Command {
	var opts struct {
		refreshToken string
	}
	cmd := &cobra.Command{
		Use:          "refresh",
		Short:        "Refresh the saved session",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			refreshToken := opts.refreshToken

			cfg, err := config.Load(cmd.Context())
			if err != nil {
				return fmt.Errorf("failed to load config: %w", err)
			}

			refreshToken = cmp.Or(refreshToken, cfg.RefreshToken)
			if refreshToken == "" {
				if refreshToken, err = output.Secret(cmd.Context(), cmd.InOrStdin(), cmd.ErrOrStderr(), "Refresh token", "refresh-token"); err != nil {
					return fmt.Errorf("failed to read refresh token: %w", err)
				}
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.TokenRefreshResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.AuthRefresh(),
				Body:           types.AuthRefresh{RefreshToken: refreshToken},
				FailureMessage: "token refresh failed",
				Render: func(data types.TokenRefreshResponse) error {
					cfg.JWTToken = data.Token
					cfg.APIKey = ""
					cfg.RefreshToken = cmp.Or(data.RefreshToken, cfg.RefreshToken)
					if saveErr := config.SaveTokens(cmd.Context(), cfg); saveErr != nil {
						return fmt.Errorf("failed to save token: %w", saveErr)
					}
					output.Success("Session refreshed")
					path, _ := config.AuthPath()
					output.KeyValue("Session Saved To", path)
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.refreshToken, "refresh-token", "", "Refresh token")
	return cmd
}

func newOidcStatusCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "oidc",
		Aliases:      []string{"oidc-status"},
		Short:        "Show OIDC configuration status",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			result, err := c.DoJSON[types.OidcStatusInfo](cmd.Context(), http.MethodGet, clitypes.OIDCStatus(), nil)
			if err != nil {
				return fmt.Errorf("failed to get OIDC status: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(result)
			}

			output.Header("OIDC Status")
			output.KeyValue("Provider", cmp.Or(result.ProviderName, "Not set"))
			output.KeyValue("Merge Accounts", result.MergeAccounts)
			return nil
		},
	}
	cmd.AddCommand(newOidcConfigCmd())
	return cmd
}

func newOidcConfigCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "config",
		Short:        "Show the OIDC client settings to register with your identity provider",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			result, err := c.DoJSON[types.OidcConfigResponse](cmd.Context(), http.MethodGet, clitypes.OIDCConfig(), nil)
			if err != nil {
				return fmt.Errorf("failed to get the OIDC configuration: %w", err)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(result)
			}
			output.Header("OIDC client")
			output.KeyValue("Issuer URL", cmp.Or(result.IssuerUrl, "Not set"))
			output.KeyValue("Client ID", cmp.Or(result.ClientID, "Not set"))
			output.KeyValue("Redirect URL", result.RedirectUri)
			output.KeyValue("Scopes", result.Scopes)
			output.KeyValue("Authorization Endpoint", result.AuthorizationEndpoint)
			output.KeyValue("Token Endpoint", result.TokenEndpoint)
			output.KeyValue("User Info Endpoint", result.UserinfoEndpoint)
			output.KeyValue("Device Endpoint", result.DeviceAuthorizationEndpoint)
			return nil
		},
	}
}

func pollDeviceToken(cmd *cobra.Command, c *client.Client, deviceAuth types.OidcDeviceAuthResponse) (types.AuthenticationResponse, error) {
	pollInterval := time.Duration(deviceAuth.Interval) * time.Second
	if pollInterval <= 0 {
		pollInterval = 5 * time.Second
	}
	expiresAt := time.Now().Add(time.Duration(deviceAuth.ExpiresIn) * time.Second)

	tokenReqBody, err := json.Marshal(types.OidcDeviceTokenRequest{DeviceCode: deviceAuth.DeviceCode})
	if err != nil {
		return types.AuthenticationResponse{}, fmt.Errorf("failed to marshal token request: %w", err)
	}

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		if time.Now().After(expiresAt) {
			return types.AuthenticationResponse{}, errors.New("device authorization expired; run login again")
		}

		select {
		case <-ticker.C:
		case <-cmd.Context().Done():
			return types.AuthenticationResponse{}, cmd.Context().Err()
		}

		tokenResp, postErr := c.Request(cmd.Context(), http.MethodPost, clitypes.OIDCDeviceToken(), tokenReqBody)
		if postErr != nil {
			return types.AuthenticationResponse{}, fmt.Errorf("device token exchange failed: %w", postErr)
		}

		tokenBody, postErr := io.ReadAll(tokenResp.Body)
		_ = tokenResp.Body.Close()
		if postErr != nil {
			return types.AuthenticationResponse{}, fmt.Errorf("failed to read token response: %w", postErr)
		}

		// Rate limited, not rejected: wait as told, then keep polling the same device code.
		if tokenResp.StatusCode == http.StatusTooManyRequests {
			wait := pollInterval
			if secs, atoiErr := strconv.Atoi(tokenResp.Header.Get("Retry-After")); atoiErr == nil && secs > 0 {
				wait = time.Duration(secs) * time.Second
			}
			select {
			case <-time.After(min(wait, time.Until(expiresAt))):
			case <-cmd.Context().Done():
				return types.AuthenticationResponse{}, cmd.Context().Err()
			}
			// Drop ticks that piled up during the wait so the next two polls stay a full interval apart.
			ticker.Reset(pollInterval)
			continue
		}

		if tokenResp.StatusCode < 200 || tokenResp.StatusCode >= 300 {
			trimmed := strings.TrimSpace(string(tokenBody))

			var detail struct {
				Detail string `json:"detail"`
				Error  string `json:"error"`
			}
			if json.Unmarshal([]byte(trimmed), &detail) == nil {
				trimmed = cmp.Or(detail.Detail, detail.Error, trimmed)
			}

			lower := strings.ToLower(trimmed)
			switch {
			case strings.Contains(lower, "authorization_pending"):
				continue
			case strings.Contains(lower, "slow_down"):
				pollInterval += 5 * time.Second
				ticker.Reset(pollInterval)
				continue
			case strings.Contains(lower, "expired_token"):
				return types.AuthenticationResponse{}, errors.New("device authorization expired; run login again")
			case strings.Contains(lower, "access_denied"):
				return types.AuthenticationResponse{}, errors.New("device authorization denied")
			case strings.Contains(lower, "mfa_required"):
				return types.AuthenticationResponse{}, errors.New("this account uses MFA, which the browser sign-in for the CLI cannot complete; " +
					"run `arcane-cli auth login --username <name>` and enter your password and an authenticator or recovery code")
			default:
				return types.AuthenticationResponse{}, fmt.Errorf("device token exchange failed: %w", &client.StatusError{StatusCode: tokenResp.StatusCode, Body: string(tokenBody)})
			}
		}

		var tokenResult types.AuthenticationResponse
		if decodeTokenResponseErr := json.Unmarshal(tokenBody, &tokenResult); decodeTokenResponseErr != nil {
			return types.AuthenticationResponse{}, fmt.Errorf("failed to parse token response: %w", decodeTokenResponseErr)
		}
		if !tokenResult.Success || tokenResult.Token == "" {
			return types.AuthenticationResponse{}, errors.New("device token exchange failed: unexpected response from server")
		}

		return tokenResult, nil
	}
}
