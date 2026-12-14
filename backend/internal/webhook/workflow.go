package webhook

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/italypaleale/francis/actor"
	"github.com/italypaleale/francis/builtin/workflow"

	"getarcane.dev/arcane/v3/internal/scheduler/flow"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/types/v3"
)

type webhookRun struct {
	ID            string `json:"id"`
	EnvironmentID string `json:"environmentId"`
}

func (s *WebhookService) RegisterWorkflows(engine *flow.Engine) error {
	s.engine = engine
	wf, err := engine.Define(flow.Definition{
		Name:        "webhook-targets",
		Version:     1,
		Fingerprint: "17999e424d55e905fb02d01199629540a9a23e6895d7b03de00d64e6c734606f",
		Concurrency: 4,
		Timeout:     time.Hour,
		Activity:    activity.StartRequest{Type: types.ActivityTypeJobRun, ResourceType: new("webhook"), Step: "Resolving webhook targets", LatestMessage: "Webhook accepted"},
		Labels:      map[string]string{"discover": "Resolving webhook targets", "execute": "Running webhook actions", "finish": "Recording outcomes"},
		Steps: []workflow.StepSpec{
			workflow.Step("discover", engine.Handler(s.discoverTargets)),
			workflow.ForEach(
				"execute",
				engine.Handler(s.runTarget),
				workflow.WithItemsFrom("discover"),
				workflow.WithMaxParallel(4),
				workflow.WithFailurePolicy(workflow.TolerateFailures),
				workflow.WithMaxAttempts(3),
				workflow.WithRetryBackoff(10*time.Second, time.Minute),
			),
			workflow.Step("finish", engine.Handler(s.finishTargets), workflow.WithInputFrom("discover")),
		},
	})
	s.fanout = wf
	return err
}

func (s *WebhookService) activeWebhook(ctx context.Context, t flow.Task) (*Webhook, error) {
	var run webhookRun
	if err := t.Payload(&run); err != nil {
		return nil, err
	}
	wh, err := s.GetWebhookByID(ctx, run.ID, run.EnvironmentID)
	if err != nil {
		return nil, err
	}
	if !wh.Enabled || wh.Targets.TargetMode == "" {
		return nil, ErrWebhookDisabled
	}
	wh.ActionType, err = resolveWebhookActionType(wh.TargetType, wh.ActionType)
	return wh, err
}

func (s *WebhookService) discoverTargets(ctx context.Context, t flow.Task) (any, error) {
	wh, err := s.activeWebhook(ctx, t)
	if err != nil {
		return nil, err
	}
	cfg := wh.targetConfig()
	if cfg.TargetMode == targetSelected {
		return cfg.ResourceIDs, nil
	}
	targets, err := s.listTargets(ctx, wh, nil)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(targets))
	for _, target := range targets {
		ids = append(ids, target.ID)
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

func (s *WebhookService) runTarget(ctx context.Context, t flow.Task) (any, error) {
	var id string
	if err := t.DecodeItem(&id); err != nil {
		return nil, err
	}
	wh, err := s.activeWebhook(ctx, t)
	if err != nil {
		return nil, err
	}
	cfg := wh.targetConfig()
	if cfg.TargetMode == targetSelected && !slices.Contains(cfg.ResourceIDs, id) {
		return nil, ErrWebhookForbidden
	}
	target := remoteWebhookTarget{ID: id}
	if wh.TargetType == WebhookTargetTypeGitOps {
		targets, loadErr := s.listTargets(ctx, wh, []string{id})
		if loadErr != nil {
			return nil, loadErr
		}
		if len(targets) != 1 {
			return nil, ErrWebhookMissingTarget
		}
		target = targets[0]
	}
	// Pre-migration tokens have no owner and grant only their original, fixed target.
	if wh.UserID == "" {
		if wh.TargetID != id || wh.Targets.TargetMode != targetSelected {
			return nil, ErrWebhookForbidden
		}
	} else {
		ps, resolveErr := s.roles.ResolveExecutionPermissions(ctx, wh.UserID, wh.APIKeyID)
		if resolveErr != nil {
			return nil, resolveErr
		}
		if authErr := wh.authorizeTarget(ps, target); authErr != nil {
			return nil, authErr
		}
	}
	if cfg.Branch != "" && cfg.Branch != target.Branch || cfg.SkipDisabled && (!target.AutoSync || target.Repository != nil && !target.Repository.Enabled) {
		return types.RunStatusSkipped, nil
	}
	wh.TargetID = id
	status, err := s.executeWebhookAction(ctx, wh, t.Attempt())
	// A remote action may still be running after the proxy gives up, so a retry could run it twice.
	if err != nil && wh.EnvironmentID != "" && wh.EnvironmentID != types.LocalDockerEnvironmentID {
		return nil, fmt.Errorf("%w: %w", actor.ErrJobPermanentFailure, err)
	}
	return status, err
}

func (s *WebhookService) finishTargets(ctx context.Context, t flow.Task) (any, error) {
	var ids []string
	if err := t.DecodeOutput("discover", &ids); err != nil {
		return nil, err
	}
	results, err := flow.Results[types.RunStatus](t, "execute")
	if err != nil {
		return nil, err
	}
	targets := make([]types.TargetOutcome, 0, len(ids))
	messages := make([]activity.AppendMessageRequest, 0, len(ids))
	failed, done := 0, 0
	for i, result := range results {
		status := result.Value
		if result.Err != "" {
			status = types.RunStatusFailed
			failed++
		} else if status == types.RunStatusSucceeded {
			done++
		}
		targets = append(targets, types.TargetOutcome{ID: ids[i], Status: status, Message: result.Err})
		level := types.ActivityMessageLevelInfo
		message := ids[i] + ": " + string(status)
		if result.Err != "" {
			level = types.ActivityMessageLevelError
			message += ": " + result.Err
		}
		messages = append(messages, activity.AppendMessageRequest{Level: level, Message: message})
	}
	if len(messages) > 0 {
		if _, appendErr := s.activityService.AppendMessages(ctx, t.ActivityID(), messages); appendErr != nil {
			slog.WarnContext(ctx, "Failed to record webhook target results", "activityId", t.ActivityID(), "error", appendErr)
		}
	}
	status := types.RunStatusSucceeded
	switch {
	case failed > 0 && done == 0:
		status = types.RunStatusFailed
	case failed > 0:
		status = types.RunStatusPartial
	case done == 0:
		status = types.RunStatusSkipped
	}
	return types.SchedulerOutcome{Status: status, Message: fmt.Sprintf("%d succeeded, %d failed, %d skipped", done, failed, len(ids)-done-failed), Targets: targets}, nil
}
