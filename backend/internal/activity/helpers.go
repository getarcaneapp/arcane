package activity

import (
	"cmp"
	"context"

	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/types/v3"
)

// Job summaries live in their target environment's environment_id column.
func hiddenActivityType(ctx context.Context, environmentID, permission string) *string {
	permissions, present := middleware.PermissionsFromContext(ctx)
	if !present || permissions.Allows(permission, environmentID) {
		return nil
	}
	return new(string(types.ActivityTypeJobRun))
}

func canReadJobActivity(ctx context.Context, item types.Activity, permission string) bool {
	if item.Type != types.ActivityTypeJobRun {
		return true
	}
	metadataEnvironmentID, _ := item.Metadata["environmentId"].(string)
	environmentID := cmp.Or(item.EnvironmentID, metadataEnvironmentID)
	if environmentID == "" {
		return false
	}
	permissions, _ := middleware.PermissionsFromContext(ctx)
	return permissions.Allows(permission, environmentID)
}

func (h *ActivityHandler) canReadActivityStreamEvent(ctx context.Context, event types.ActivityStreamEvent) bool {
	if event.Activity != nil {
		return canReadJobActivity(ctx, *event.Activity, authz.PermActivitiesList)
	}
	if event.ActivityID == "" {
		return true
	}
	if event.ActivityType != "" && event.ActivityType != types.ActivityTypeJobRun {
		return true
	}
	// Message events carry no activity metadata. Check the owning row before output.
	model, err := h.activityService.db.GetEnvironmentActivity(ctx, database.GetEnvironmentActivityParams{ID: event.ActivityID, EnvironmentID: "0"})
	if err != nil {
		return false
	}
	return canReadJobActivity(ctx, types.Activity{Type: types.ActivityType(model.Type), EnvironmentID: model.EnvironmentID, Metadata: model.Metadata}, authz.PermActivitiesList)
}
