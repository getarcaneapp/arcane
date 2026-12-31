package admin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/config/schema"
	"getarcane.dev/arcane/v3/internal/database"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	sessionInternal "getarcane.dev/arcane/v3/internal/session"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/arcane/v3/pkg/validation"
)

const (
	defaultAdminUsername = "arcane"
)

var (
	resetPasswordUsername string

	passwordPolicySettingKeys = []string{
		"authPasswordMinLength",
		"authPasswordRequireUppercase",
		"authPasswordRequireLowercase",
		"authPasswordRequireNumber",
		"authPasswordRequireSymbol",
	}

	AdminCmd = &cobra.Command{
		Use:   "admin",
		Short: "Manage Arcane administration",
	}

	resetPasswordCmd = &cobra.Command{
		Use:          "reset-password",
		Short:        "Reset the password for a global administrator",
		Long:         "Reset the password for a global administrator. This command must be explicitly enabled with ARCANE_ALLOW_CLI_PASSWORD_RESET=true.",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE:         runResetPasswordCommand,
	}
)

func init() {
	resetPasswordCmd.Flags().StringVar(&resetPasswordUsername, "username", defaultAdminUsername, "Username of the global administrator")
	AdminCmd.AddCommand(resetPasswordCmd)
}

func runResetPasswordCommand(cmd *cobra.Command, _ []string) error {
	if err := schema.CheckLegacyEnv(cmd.Context()); err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if enabledErr := ensurePasswordResetEnabled(cfg); enabledErr != nil {
		return enabledErr
	}

	username := strings.TrimSpace(resetPasswordUsername)
	if username == "" {
		return errors.New("username cannot be empty")
	}

	db, err := database.Initialize(cmd.Context(), cfg.DatabaseURL, database.MigrationOptions{
		AllowDowngrade: cfg.AllowDowngrade,
	})
	if err != nil {
		return fmt.Errorf("failed to initialize database: %w", err)
	}
	defer func() {
		if closeErr := db.Close(); closeErr != nil {
			slog.WarnContext(cmd.Context(), "Failed to close database after password reset", "error", closeErr)
		}
	}()

	policy := passwordPolicyFromDB(cmd.Context(), db)

	password, err := readNewPassword(cmd.OutOrStdout(), policy)
	if err != nil {
		return err
	}

	if resetPasswordErr := resetPassword(cmd.Context(), db, username, password, policy); resetPasswordErr != nil {
		return resetPasswordErr
	}

	if _, fprintfErr := fmt.Fprintf(cmd.OutOrStdout(), "Password reset successfully for global administrator %q\n", username); fprintfErr != nil {
		return fmt.Errorf("failed to write password reset result: %w", fprintfErr)
	}
	return nil
}

func ensurePasswordResetEnabled(cfg *config.Config) error {
	if cfg == nil {
		return errors.New("password reset config is nil")
	}
	if !cfg.AllowCLIPasswordReset {
		return errors.New("CLI password reset is disabled; set ARCANE_ALLOW_CLI_PASSWORD_RESET=true to enable it")
	}
	return nil
}

func readNewPassword(out io.Writer, policy validation.PasswordPolicy) (string, error) {
	password, err := readPassword(out, "New password: ")
	if err != nil {
		return "", fmt.Errorf("failed to read new password: %w", err)
	}

	confirmation, err := readPassword(out, "Confirm new password: ")
	if err != nil {
		return "", fmt.Errorf("failed to read password confirmation: %w", err)
	}

	if validatePasswordPairErr := validatePasswordPair(password, confirmation, policy); validatePasswordPairErr != nil {
		return "", validatePasswordPairErr
	}
	return password, nil
}

func readPassword(out io.Writer, prompt string) (string, error) {
	if _, err := fmt.Fprint(out, prompt); err != nil {
		return "", err
	}
	password, err := term.ReadPassword(int(os.Stdin.Fd()))
	if _, printErr := fmt.Fprintln(out); err == nil {
		err = printErr
	}
	if err != nil {
		return "", err
	}
	return string(password), nil
}

func validatePasswordPair(password, confirmation string, policy validation.PasswordPolicy) error {
	if err := policy.Validate(password); err != nil {
		return err
	}
	if password != confirmation {
		return errors.New("passwords do not match")
	}
	return nil
}

func passwordPolicyFromDB(ctx context.Context, db *database.DB) validation.PasswordPolicy {
	cfg := settingsInternal.DefaultSettingsConfig()
	stored, err := db.ListSettings(ctx)
	if err != nil {
		slog.WarnContext(ctx, "Failed to read password policy settings; using defaults", "error", err)
		return cfg.PasswordPolicy()
	}
	for _, setting := range stored {
		if !slices.Contains(passwordPolicySettingKeys, setting.Key) {
			continue
		}
		if updateErr := cfg.UpdateField(setting.Key, strings.TrimSpace(setting.Value), true); updateErr != nil {
			slog.WarnContext(ctx, "Ignoring password policy setting", "key", setting.Key, "error", updateErr)
		}
	}
	return cfg.PasswordPolicy()
}

func resetPassword(ctx context.Context, db *database.DB, username, password string, policy validation.PasswordPolicy) error {
	if db == nil {
		return errors.New("database is nil")
	}

	username = strings.TrimSpace(username)
	if username == "" {
		return errors.New("username cannot be empty")
	}
	if err := policy.Validate(password); err != nil {
		return err
	}

	env, err := settingsInternal.LoadEnv()
	if err != nil {
		return fmt.Errorf("failed to load settings: %w", err)
	}
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     db,
		Config: &config.Config{},
		Env:    env,
	})
	if err != nil {
		return fmt.Errorf("failed to load settings: %w", err)
	}
	defer func() { _ = settingsService.Stop(context.WithoutCancel(ctx)) }()
	roleService := roleInternal.NewRoleService(db)
	userService := userInternal.NewUserService(userInternal.UserServiceParams{
		DB:                   db,
		RoleService:          roleService,
		SettingsService:      settingsService,
		RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
	})
	target, err := userService.GetUserByUsername(ctx, username)
	if err != nil {
		if errors.Is(err, common.ErrUserNotFound) {
			return fmt.Errorf("global administrator %q not found", username)
		}
		return fmt.Errorf("failed to find user: %w", err)
	}

	permissions, err := roleService.ResolvePermissions(ctx, target.ID)
	if err != nil {
		return fmt.Errorf("failed to resolve user permissions: %w", err)
	}
	if permissions == nil || !permissions.IsGlobalAdmin() {
		return fmt.Errorf("user %q does not have effective global administrator permissions", username)
	}

	if _, setPasswordAndRevokeSessionsExceptErr := userService.SetPasswordAndRevokeSessionsExcept(ctx, target, password, "", nil); setPasswordAndRevokeSessionsExceptErr != nil {
		return fmt.Errorf("failed to reset password: %w", setPasswordAndRevokeSessionsExceptErr)
	}

	return nil
}
