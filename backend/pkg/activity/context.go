package activity

import (
	"context"
	"regexp"
	"strings"
	"time"

	"getarcane.dev/types/v3"
)

type (
	appLifecycleContextKey struct{}

	activityBatchIDContextKey struct{}
	proxyInitiatorContextKey  struct{}

	proxyInitiator struct {
		proxyUserID string
		actor       types.Actor
	}

	activityRuntimeContext struct {
		valueCtx     context.Context
		lifecycleCtx context.Context
	}
)

var activityBatchIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// WithProxyInitiator records the manager user behind a request the agent authenticated as proxyUserID.
func WithProxyInitiator(ctx context.Context, proxyUserID string, initiator types.Actor) context.Context {
	if strings.TrimSpace(initiator.ID) == "" || strings.TrimSpace(initiator.Username) == "" {
		return ctx
	}
	return context.WithValue(ctx, proxyInitiatorContextKey{}, proxyInitiator{proxyUserID: proxyUserID, actor: initiator})
}

// RecordedActor attributes work recorded as the agent's proxy identity to the manager user who initiated it.
func RecordedActor(ctx context.Context, actor types.Actor) types.Actor {
	initiator, ok := ctx.Value(proxyInitiatorContextKey{}).(proxyInitiator)
	if !ok || actor.ID != initiator.proxyUserID {
		return actor
	}
	return initiator.actor
}

func WithActivityBatchID(ctx context.Context, batchID string) context.Context {
	if ctx == nil {
		ctx = context.Background() //nolint:forbidigo // Fallback preserves the existing nil-context contract when no parent is available.
	}
	if !activityBatchIDPattern.MatchString(batchID) {
		return ctx
	}
	return context.WithValue(ctx, activityBatchIDContextKey{}, batchID)
}

func ActivityBatchIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	batchID, _ := ctx.Value(activityBatchIDContextKey{}).(string)
	return batchID
}

func WithAppLifecycleContext(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background() //nolint:forbidigo // Fallback preserves the existing nil-context contract when no parent is available.
	}
	return context.WithValue(ctx, appLifecycleContextKey{}, true)
}

func IsAppLifecycleContext(ctx context.Context) bool {
	isLifecycle, _ := ctx.Value(appLifecycleContextKey{}).(bool)
	return isLifecycle
}

func ActivityRuntimeContext(requestCtx, appCtx context.Context) context.Context {
	if appCtx != nil {
		if requestCtx == nil || requestCtx == appCtx {
			return appCtx
		}
		return activityRuntimeContext{
			valueCtx:     requestCtx,
			lifecycleCtx: appCtx,
		}
	}
	if IsAppLifecycleContext(requestCtx) {
		return requestCtx
	}
	if requestCtx != nil {
		return context.WithoutCancel(requestCtx)
	}
	return context.Background() //nolint:forbidigo // Fallback preserves the existing nil-context contract when no parent is available.
}

func (c activityRuntimeContext) Deadline() (time.Time, bool) {
	return c.lifecycleCtx.Deadline()
}

func (c activityRuntimeContext) Done() <-chan struct{} {
	return c.lifecycleCtx.Done()
}

func (c activityRuntimeContext) Err() error {
	return c.lifecycleCtx.Err()
}

func (c activityRuntimeContext) Value(key any) any {
	if _, ok := key.(appLifecycleContextKey); ok {
		if value := c.lifecycleCtx.Value(key); value != nil {
			return value
		}
	}
	if c.valueCtx != nil {
		if value := c.valueCtx.Value(key); value != nil {
			return value
		}
	}
	return c.lifecycleCtx.Value(key)
}
