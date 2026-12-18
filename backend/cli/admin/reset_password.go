package admin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/ofkm/cli"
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
	passwordPolicySettingKeys = []string{
		"authPasswordMinLength",
		"authPasswordRequireUppercase",
		"authPasswordRequireLowercase",
		"authPasswordRequireNumber",
		"authPasswordRequireSymbol",
	}

	AdminCmd = &cli.Command{
		Name:     "admin",
		Synopsis: "Manage Arcane administration",
		Commands: cli.Commands{resetMFACmd, resetPasswordCmd},
	}

	resetPasswordCmd = &cli.Command{
		Name:     "reset-password",
		Synopsis: "Reset the password for a global administrator",
		Help:     "Reset the password for a global administrator. This command must be explicitly enabled with ARCANE_ALLOW_CLI_PASSWORD_RESET=true.",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "username", Default: defaultAdminUsername, Usage: "Username of the global administrator"},
		},
		Before: noArgs,
		Run:    runResetPasswordCommand,
	}
)

func noArgs(cmd *cli.Context) error {
	if len(cmd.Args) > 0 {
		return fmt.Errorf("unknown command %q for %q", cmd.Args[0], strings.Join(append([]string{cmd.CLI.Name}, cmd.CommandPath...), " "))
	}
	return nil
}

func runResetPasswordCommand(cmd *cli.Context) error {
	if err := schema.CheckLegacyEnv(cmd.Ctx); err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if enabledErr := ensurePasswordResetEnabled(cfg); enabledErr != nil {
		return enabledErr
	}

	username := strings.TrimSpace(cmd.Flag[string]("username"))
	if username == "" {
		return errors.New("username cannot be empty")
	}

	db, err := database.Initialize(cmd.Ctx, cfg.DatabaseURL, database.MigrationOptions{
		AllowDowngrade: cfg.AllowDowngrade,
	})
	if err != nil {
		return fmt.Errorf("failed to initialize database: %w", err)
	}
	defer func() {
		if closeErr := db.Close(); closeErr != nil {
			slog.WarnContext(cmd.Ctx, "Failed to close database after password reset", "error", closeErr)
		}
	}()

	policy := passwordPolicyFromDB(cmd.Ctx, db)

	password, err := readNewPassword(os.Stdout, policy)
	if err != nil {
		return err
	}

	if resetPasswordErr := resetPassword(cmd.Ctx, db, username, password, policy); resetPasswordErr != nil {
		return resetPasswordErr
	}

	if _, fprintfErr := fmt.Fprintf(os.Stdout, "Password reset successfully for global administrator %q\n", username); fprintfErr != nil {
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
	var stored []settingsInternal.SettingVariable
	if err := db.WithContext(ctx).Find(&stored, "key IN ?", passwordPolicySettingKeys).Error; err != nil {
		slog.WarnContext(ctx, "Failed to read password policy settings; using defaults", "error", err)
		return cfg.PasswordPolicy()
	}
	for _, setting := range stored {
		if err := cfg.UpdateField(setting.Key, strings.TrimSpace(setting.Value), true); err != nil {
			slog.WarnContext(ctx, "Ignoring password policy setting", "key", setting.Key, "error", err)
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

	roleService := roleInternal.NewRoleService(db)
	userService := userInternal.NewUserService(userInternal.UserServiceParams{
		DB:                   db,
		RoleService:          roleService,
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
