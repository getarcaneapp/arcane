package di

import (
	"context"

	"go.uber.org/fx"

	apikeyInternal "getarcane.dev/arcane/v3/internal/apikey"
	apnsInternal "getarcane.dev/arcane/v3/internal/apns"
	appimagesInternal "getarcane.dev/arcane/v3/internal/appimages"
	authInternal "getarcane.dev/arcane/v3/internal/auth"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	enrollmentInternal "getarcane.dev/arcane/v3/internal/enrollment"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	federatedInternal "getarcane.dev/arcane/v3/internal/federated"
	groupInternal "getarcane.dev/arcane/v3/internal/group"
	ldapInternal "getarcane.dev/arcane/v3/internal/ldap"
	notificationInternal "getarcane.dev/arcane/v3/internal/notification"
	oidcInternal "getarcane.dev/arcane/v3/internal/oidc"
	passkeyInternal "getarcane.dev/arcane/v3/internal/passkey"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	"getarcane.dev/arcane/v3/internal/scheduler"
	scimInternal "getarcane.dev/arcane/v3/internal/scim"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	templateInternal "getarcane.dev/arcane/v3/internal/template"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	webhookInternal "getarcane.dev/arcane/v3/internal/webhook"
	"getarcane.dev/arcane/v3/pkg/oidc"
)

var (
	managerServiceOptions = fx.Options(
		fx.Provide(
			federatedInternal.NewFederatedCredentialService,
			groupInternal.NewGroupService,
			appimagesInternal.NewApplicationImagesService,
			providePasskeyService,
			enrollmentInternal.NewEnrollmentService,
			enrollmentInternal.NewManagerService,
			oidcInternal.NewOidcService,
			scimInternal.NewScimService,
			provideJWKSetManager,
		),
		fx.Provide(
			roleInternal.New,
			groupInternal.New,
			ldapInternal.New,
			scimInternal.New,
			apikeyInternal.New,
			templateInternal.New,
			environmentInternal.New,
			enrollmentInternal.New,
			webhookInternal.New,
			apnsInternal.New,
			notificationInternal.New,
			func(
				service *authInternal.AuthService,
				userService *userInternal.UserService,
				settingsService *settingsInternal.SettingsService,
				passkeyService *passkeyInternal.PasskeyService,
			) *authInternal.Module {
				return authInternal.New(service, userService, settingsService, passkeyService.BeginMFAAuthentication)
			},
			func(service *userInternal.UserService, tokens *authInternal.TokenCache, settingsService *settingsInternal.SettingsService) *userInternal.Module {
				return userInternal.New(service, tokens.InvalidateUser, settingsService)
			},
		),
	)

	managerJobOptions = fx.Options(
		fx.Provide(
			scheduler.NewExpiredSessionsCleanupJob,
			scheduler.NewApnsOutboxJob,
			scheduler.NewLdapSyncJob,
			fx.Annotate(provideProviderRefreshJob, fx.ResultTags(`name:"provider-refresh"`)),
		),
	)
)

func providePasskeyService(db *database.DB, cfg *config.Config, users *userInternal.UserService, tokens *authInternal.TokenCache) *passkeyInternal.PasskeyService {
	return passkeyInternal.NewPasskeyService(db, cfg, func(userID string) {
		users.InvalidateUser(userID)
		tokens.InvalidateUser(userID)
	})
}

func provideJWKSetManager(ctx context.Context, lc fx.Lifecycle) *oidc.KeySetManager {
	manager := oidc.NewKeySetManager(ctx)
	lc.Append(fx.Hook{OnStop: manager.Shutdown})
	return manager
}
