package middleware

import (
	"context"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/authz"
)

type (
	ContextKey string
)

const (
	HeaderAgentToken                            = "X-Arcane-Agent-Token" // #nosec G101: header name, not a credential
	HeaderApiKey                                = "X-Api-Key"            // #nosec G101: header name, not a credential
	HeaderActivityBatchID                       = "X-Arcane-Batch-Id"
	HeaderUpdateInitiatorID                     = "X-Arcane-Update-Initiator-Id"
	HeaderUpdateInitiatorName                   = "X-Arcane-Update-Initiator-Name"
	HeaderUpdateInitiatorDisplayName            = "X-Arcane-Update-Initiator-Display-Name"
	HeaderForwardedPermissions                  = "X-Arcane-Forwarded-Permissions"
	HeaderIconCatalog                           = "X-Arcane-Icon-Catalog"
	ContextKeyEnvironmentTokenHash   ContextKey = "environmentTokenHash"
	ContextKeyApiKeyID               ContextKey = "apiKeyID"
	ContextKeyPluginOperation        ContextKey = "pluginOperation"
	ContextKeyUserID                 ContextKey = "userID"
	ContextKeyCurrentSessionID       ContextKey = "currentSessionID"
	ContextKeyCurrentSessionSource   ContextKey = "currentSessionSource"
	ContextKeyIsServiceAccount       ContextKey = "isServiceAccount"
	ContextKeyUserPermissions        ContextKey = "userPermissions"
	ContextKeyRemoteAddr             ContextKey = "remoteAddr"
	ContextKeyCurrentUser            ContextKey = "currentUser"
	ContextKeyAuthMethod             ContextKey = "authMethod"
	ContextKeyForwardPermissions     ContextKey = "forwardPermissions"
)

func GetUserIDFromContext(ctx context.Context) (string, bool) {
	userID, ok := ctx.Value(ContextKeyUserID).(string)
	return userID, ok
}

func GetCurrentSessionIDFromContext(ctx context.Context) (string, bool) {
	sessionID, ok := ctx.Value(ContextKeyCurrentSessionID).(string)
	return sessionID, ok
}

func GetCurrentSessionSourceFromContext(ctx context.Context) (string, bool) {
	source, ok := ctx.Value(ContextKeyCurrentSessionSource).(string)
	return source, ok
}

func IsServiceAccountFromContext(ctx context.Context) bool {
	isServiceAccount, _ := ctx.Value(ContextKeyIsServiceAccount).(bool)
	return isServiceAccount
}

// Returns nil, false on unauthenticated paths.
func PermissionsFromContext(ctx context.Context) (*authz.PermissionSet, bool) {
	ps, ok := ctx.Value(ContextKeyUserPermissions).(*authz.PermissionSet)
	return ps, ok
}

func GetRemoteAddrFromContext(ctx context.Context) string {
	remoteAddr, _ := ctx.Value(ContextKeyRemoteAddr).(string)
	return remoteAddr
}

func NewActivityBatchID() func(ctx huma.Context, next func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		if batchID := strings.TrimSpace(ctx.Header(HeaderActivityBatchID)); batchID != "" {
			ctx = huma.WithContext(ctx, activity.WithActivityBatchID(ctx.Context(), batchID))
		}
		next(ctx)
	}
}
