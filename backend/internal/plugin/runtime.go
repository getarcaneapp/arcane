package plugin

import (
	"context"
	"encoding/json/v2"
	"errors"
	"time"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/types/v3"
	"getarcane.dev/types/v3/plugin"
)

func (s *Service) call(ctx context.Context, p installed, method string, params map[string]any) (map[string]any, error) {
	if p.worker == nil || (method == "$api" && p.html == "") {
		return nil, errUnavailable
	}
	ctx = restrict(ctx, p.info.Permissions)
	if method == "$api" {
		raw, err := json.Marshal(params)
		if err != nil {
			return nil, common.Classify(common.ErrValidation, err)
		}
		var input plugin.Request
		if decodeErr := json.Unmarshal(raw, &input); decodeErr != nil {
			return nil, common.Classify(common.ErrValidation, decodeErr)
		}
		return s.request(ctx, "", input, ""), nil
	}
	call := plugin.Context{Method: method, Params: params, Config: p.config}
	if title := p.info.Activities[method]; title != "" {
		return s.startActivity(ctx, p, call, title)
	}
	return s.execute(ctx, p, call, "")
}

func (s *Service) startActivity(ctx context.Context, p installed, call plugin.Context, title string) (map[string]any, error) {
	actor, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	service := s.deps.Activities
	ctx = activity.ActivityRuntimeContext(ctx, s.deps.Context)
	id, work := activity.StartHandlerActivity(ctx, service, activity.HandlerOptions{
		User:          actor,
		Type:          types.ActivityTypeResourceAction,
		EnvironmentID: types.LocalDockerEnvironmentID,
		Queue:         true,
		ResourceType:  "plugin",
		ResourceID:    p.info.ID,
		ResourceName:  p.info.Name + " · " + title,
		Step:          call.Method,
		Message:       title,
	})
	if id == "" {
		return nil, common.Classify(common.ErrUnavailable, errors.New("could not start plugin activity"))
	}
	go func() {
		runErr := service.AwaitActivitySlotBounded(work, id, types.LocalDockerEnvironmentID)
		if runErr == nil {
			runCtx, cancel := context.WithTimeout(work, 30*time.Minute)
			defer cancel()
			_, runErr = s.execute(runCtx, p, call, id)
			if runCtx.Err() != nil {
				runErr = runCtx.Err()
			}
		}
		activity.CompleteHandlerActivity(work, service, id, title, runErr)
	}()
	return map[string]any{"activityId": id}, nil
}
