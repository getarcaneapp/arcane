package auth

import (
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ofkm/cli"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/config"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func Command() *cli.Command {
	cmd := &cli.Command{
		Name:     "auth",
		Aliases:  []string{"authentication"},
		Synopsis: "Authentication operations",
		Commands: cli.Commands{
			newFederatedCmd(),
			newLoginCmd(),
			newLogoutCmd(),
			newMeCmd(),
			newPasswordCmd(),
			newRefreshCmd(),
			newOidcStatusCmd(),
			newAPIKeysCmd(),
		},
	}
	cmdutil.SetScope(cmdutil.ScopeGlobal, cmd)
	return cmd
}

func newLoginCmd() *cli.Command {
	return &cli.Command{
		Name:     "login",
		Synopsis: "Login to Arcane using OIDC device authorization",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.UnauthClientFromCommand(cmd)
			if err != nil {
				return err
			}

			reqBody, err := json.Marshal(types.OidcDeviceAuthRequest{})
			if err != nil {
				return fmt.Errorf("failed to marshal request: %w", err)
			}

			resp, err := c.Request(cmd.Ctx, http.MethodPost, clitypes.OIDCDeviceCode(), reqBody)
			if err != nil {
				return fmt.Errorf("device authorization failed: %w", err)
			}
			defer func() { _ = resp.Body.Close() }()

			bodyBytes, err := io.ReadAll(resp.Body)
			if err != nil {
				return fmt.Errorf("failed to read response: %w", err)
			}

			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				return fmt.Errorf("device authorization failed (status %d): %s", resp.StatusCode, strings.TrimSpace(string(bodyBytes)))
			}

			var deviceAuth types.OidcDeviceAuthResponse
			if unmarshalErr := json.Unmarshal(bodyBytes, &deviceAuth); unmarshalErr != nil {
				return fmt.Errorf("failed to parse response: %w", unmarshalErr)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				_, _ = fmt.Fprintf(output.Stderr(), "Device Login\nVerification URL: %s\n", deviceAuth.VerificationUri)
				if deviceAuth.VerificationUriComplete != "" {
					_, _ = fmt.Fprintf(output.Stderr(), "Verification URL (complete): %s\n", deviceAuth.VerificationUriComplete)
				}
				_, _ = fmt.Fprintf(output.Stderr(), "User code: %s\nComplete authorization in your browser to finish login.\n", deviceAuth.UserCode)
			} else {
				output.Header("Device Login")
				output.KeyValue("Verification URL", deviceAuth.VerificationUri)
				if deviceAuth.VerificationUriComplete != "" {
					output.KeyValue("Verification URL (complete)", deviceAuth.VerificationUriComplete)
				}
				output.KeyValue("User code", deviceAuth.UserCode)
				output.Info("Complete authorization in your browser to finish login.")
			}

			tokenResult, tokenErr := pollDeviceToken(cmd, c, deviceAuth)
			if tokenErr != nil {
				return tokenErr
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(tokenResult)
			}

			cfg, loadErr := config.Load(cmd.Ctx)
			if loadErr != nil {
				return fmt.Errorf("failed to load config: %w", loadErr)
			}
			cfg.JWTToken = tokenResult.Token
			cfg.RefreshToken = tokenResult.RefreshToken
			cfg.APIKey = ""
			if saveErr := config.SaveTokens(cmd.Ctx, cfg); saveErr != nil {
				return fmt.Errorf("failed to save token: %w", saveErr)
			}

			output.Success("Login successful")
			path, _ := config.AuthPath()
			output.KeyValue("Session saved to", path)
			return nil
		},
	}
}

func newLogoutCmd() *cli.Command {
	return &cli.Command{
		Name:     "logout",
		Synopsis: "Logout from Arcane",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			result, err := c.PostJSON[types.MessageResponse](cmd.Ctx, clitypes.AuthLogout(), nil)
			if err != nil {
				return fmt.Errorf("logout failed: %w", err)
			}

			cfg, err := config.Load(cmd.Ctx)
			if err != nil {
				return fmt.Errorf("failed to load config: %w", err)
			}
			if saveErr := config.ClearTokens(cmd.Ctx, cfg); saveErr != nil {
				return fmt.Errorf("failed to clear token: %w", saveErr)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(result.Data)
			}

			output.Success("Logout successful")
			path, _ := config.ConfigPath()
			output.KeyValue("JWT token cleared from config", path)
			return nil
		},
	}
}

func newMeCmd() *cli.Command {
	return &cli.Command{
		Name:     "me",
		Synopsis: "Get current user information",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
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
					return cmdutil.PrintJSON(data)
				},
			})
		},
	}
}

func newPasswordCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "password",
		Synopsis: "Change password",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "current", Usage: "Current password"},
			cli.Flag[string]{Name: "new", Usage: "New password"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				currentPassword string
				newPassword     string
			}{
				currentPassword: cmd.Flag[string]("current"),
				newPassword:     cmd.Flag[string]("new"),
			}

			currentPassword := opts.currentPassword
			newPassword := opts.newPassword

			if currentPassword == "" {
				var err error
				if currentPassword, err = output.Secret(cmd.Ctx, os.Stdin, output.Stderr(), "Current password", "current"); err != nil {
					return fmt.Errorf("failed to read current password: %w", err)
				}
			}

			if newPassword == "" {
				var err error
				if newPassword, err = output.Secret(cmd.Ctx, os.Stdin, output.Stderr(), "New password", "new"); err != nil {
					return fmt.Errorf("failed to read new password: %w", err)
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
					output.Success("Password changed successfully")
					return nil
				},
			})
		},
	}
	return cmd
}

func newRefreshCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "refresh",
		Synopsis: "Refresh authentication token",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "refresh-token", Usage: "Refresh token"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				refreshToken string
			}{
				refreshToken: cmd.Flag[string]("refresh-token"),
			}

			refreshToken := opts.refreshToken

			cfg, err := config.Load(cmd.Ctx)
			if err != nil {
				return fmt.Errorf("failed to load config: %w", err)
			}

			refreshToken = cmp.Or(refreshToken, cfg.RefreshToken)
			if refreshToken == "" {
				if refreshToken, err = output.Secret(cmd.Ctx, os.Stdin, output.Stderr(), "Refresh token", "refresh-token"); err != nil {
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
					if saveErr := config.SaveTokens(cmd.Ctx, cfg); saveErr != nil {
						return fmt.Errorf("failed to save token: %w", saveErr)
					}
					output.Success("Token refreshed successfully")
					path, _ := config.AuthPath()
					output.KeyValue("Session saved to", path)
					return nil
				},
			})
		},
	}
	return cmd
}

func newOidcStatusCmd() *cli.Command {
	return &cli.Command{
		Name:     "oidc",
		Aliases:  []string{"oidc-status"},
		Synopsis: "Show OIDC configuration status",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			result, err := c.DoJSON[types.OidcStatusInfo](cmd.Ctx, http.MethodGet, clitypes.OIDCStatus(), nil)
			if err != nil {
				return fmt.Errorf("failed to get OIDC status: %w", err)
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(result)
			}

			output.Header("OIDC Status")
			output.KeyValue("Merge Accounts", strconv.FormatBool(result.MergeAccounts))
			return nil
		},
	}
}

func pollDeviceToken(cmd *cli.Context, c *client.Client, deviceAuth types.OidcDeviceAuthResponse) (types.AuthenticationResponse, error) {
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
		case <-cmd.Ctx.Done():
			return types.AuthenticationResponse{}, cmd.Ctx.Err()
		}

		tokenResp, postErr := c.Request(cmd.Ctx, http.MethodPost, clitypes.OIDCDeviceToken(), tokenReqBody)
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
			case <-cmd.Ctx.Done():
				return types.AuthenticationResponse{}, cmd.Ctx.Err()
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
				return types.AuthenticationResponse{}, errors.New("this account has MFA enabled, which browser-based CLI login cannot complete; create a personal API key in " +
					"Arcane (Account -> API keys) and run: arcane config set api-key <key>")
			default:
				return types.AuthenticationResponse{}, fmt.Errorf("device token exchange failed (status %d): %s", tokenResp.StatusCode, strings.TrimSpace(string(tokenBody)))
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
