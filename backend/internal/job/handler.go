package job

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/danielgtaylor/huma/v2"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/internal/scheduler/runs"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
)

type (
	GetJobSchedulesInput struct {
		ID string `path:"id" doc:"Environment ID"`
	}

	GetJobSchedulesOutput struct {
		Body types.JobScheduleConfig
	}

	UpdateJobSchedulesInput struct {
		ID string `path:"id" doc:"Environment ID"`
		types.Update[types.JobScheduleConfig]
	}

	ListJobsInput struct {
		ID string `path:"id" doc:"Environment ID"`
	}

	GetJobsOutput struct {
		Body types.JobListResponse
	}

	JobActionInput struct {
		Body      *types.JobSubmitRunInput `required:"false"`
		ID        string                   `path:"id" doc:"Environment ID"`
		JobID     string                   `path:"jobId" minLength:"1" doc:"Job ID"`
		Action    string                   `query:"action" required:"true" enum:"run,restart" doc:"Job action"`
		RequestID string                   `header:"Idempotency-Key"`
	}

	JobRunActionInput struct {
		ID     string `path:"id"`
		JobID  string `path:"jobId" minLength:"1"`
		RunID  string `path:"runId" format:"uuid"`
		Action string `query:"action" required:"true" enum:"retry,cancel,ack" doc:"Job run action"`
	}

	RunJobOutput struct {
		Body types.JobRunResponse
	}

	JobSchedulesHandler struct {
		jobService      *JobService
		proxyRemoteJSON handlerutil.RemoteJSONProxy
	}
)

func (h *JobSchedulesHandler) ListJobs(ctx context.Context, input *ListJobsInput) (*GetJobsOutput, error) {
	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := h.jobService.AggregateJobs(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("Failed to list jobs: " + err.Error())
		}
		return &GetJobsOutput{Body: body}, nil
	}
	jobs, err := func() (*types.JobListResponse, error) {
		if input.ID != "0" {
			return h.jobService.ListRemoteJobs(ctx, input.ID)
		}
		return h.jobService.ListJobs(ctx)
	}()
	if err != nil {
		return nil, jobHTTPError(err)
	}
	return &GetJobsOutput{Body: *jobs}, nil
}

func (h *JobSchedulesHandler) RunJobAction(ctx context.Context, input *JobActionInput) (*RunJobOutput, error) {
	if input.Action == "restart" {
		return h.restartWorker(ctx, input)
	}
	return h.runJob(ctx, input)
}

func (h *JobSchedulesHandler) runJob(ctx context.Context, input *JobActionInput) (*RunJobOutput, error) {
	if kit.FromPtr(input.Body).RunID != "" && input.RequestID != "" && input.RequestID != kit.FromPtr(input.Body).RunID {
		return nil, huma.Error400BadRequest("Conflicting run IDs")
	}
	userID, _ := middleware.GetUserIDFromContext(ctx)
	keyID, _ := ctx.Value(middleware.ContextKeyApiKeyID).(string)
	run, err := h.jobService.Submit(ctx, types.SchedulerRequest{
		RunID:            cmp.Or(kit.FromPtr(input.Body).RunID, input.RequestID),
		JobID:            input.JobID,
		EnvironmentID:    input.ID,
		Trigger:          kit.Ternary(h.jobService.cfg.AgentEnabled && userID == "agent", "remote", "manual"),
		RequestedWithKey: keyID,
		RequestedBy:      kit.Ternary(h.jobService.cfg.AgentEnabled && userID == "agent", "", userID),
	})
	if err != nil {
		return nil, jobHTTPError(err)
	}
	return &RunJobOutput{
		Body: types.JobRunResponse{
			Success: true,
			Message: "Job accepted",
			RunID:   run.ID,
			Status:  run.Status,
		},
	}, nil
}

func (h *JobSchedulesHandler) Get(ctx context.Context, input *GetJobSchedulesInput) (*GetJobSchedulesOutput, error) {
	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := h.jobService.AggregateJobSchedules(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("Failed to get job schedules: " + err.Error())
		}
		return &GetJobSchedulesOutput{Body: body}, nil
	}
	if input.ID != "0" {
		cfg, err := h.proxyRemoteJSON.JSON[types.JobScheduleConfig](ctx, input.ID, http.MethodGet, "/api/agents/0/jobs/schedules", nil)
		if err != nil {
			return nil, err
		}
		return &GetJobSchedulesOutput{Body: *cfg}, nil
	}

	cfg := h.jobService.GetJobSchedules(ctx)
	return &GetJobSchedulesOutput{Body: cfg}, nil
}

func (h *JobSchedulesHandler) Update(ctx context.Context, input *UpdateJobSchedulesInput) (*handlerutil.Out[types.JobScheduleConfig], error) {
	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := httpx.CollectEnvironmentData(ctx, nil, func([]types.EnvironmentData[types.JobScheduleConfig]) types.JobScheduleConfig {
			return types.JobScheduleConfig{}
		})
		if err != nil {
			return nil, huma.Error500InternalServerError("Failed to update job schedules: " + err.Error())
		}
		return &handlerutil.Out[types.JobScheduleConfig]{Body: body}, nil
	}
	if input.ID != "0" {
		apiResp, err := h.proxyRemoteJSON.JSON[types.ApiResponse[types.JobScheduleConfig]](ctx, input.ID, http.MethodPatch, "/api/agents/0/jobs/schedules", input.RawBody)
		if err != nil {
			return nil, err
		}

		return &handlerutil.Out[types.JobScheduleConfig]{Body: *apiResp}, nil
	}

	submitted, err := input.SubmittedFields()
	if err != nil {
		return nil, huma.Error400BadRequest("invalid job schedule update body")
	}
	cfg, err := h.jobService.UpdateJobSchedules(ctx, input.Body, submitted)
	if errors.Is(err, common.ErrValidation) {
		return nil, handlerutil.APIError(err)
	}
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &handlerutil.Out[types.JobScheduleConfig]{
		Body: types.ApiResponse[types.JobScheduleConfig]{
			Success: true,
			Data:    cfg,
		},
	}, nil
}

// Remote history combines agent runs with the manager's delivery records.
func (h *JobSchedulesHandler) ListRuns(ctx context.Context, input *types.JobListRunsInput) (*types.JobListRunsOutput, error) {
	result, err := h.jobService.ListRuns(ctx, input.ID, input.JobID, input.Page, input.Limit)
	if err != nil {
		return nil, jobHTTPError(err)
	}
	return &types.JobListRunsOutput{Body: result}, nil
}

func (h *JobSchedulesHandler) GetRun(ctx context.Context, input *types.JobRunInput) (*types.JobRunOutput, error) {
	result, err := h.jobService.GetRun(ctx, input.ID, input.JobID, input.RunID)
	if err != nil {
		return nil, jobHTTPError(err)
	}
	return &types.JobRunOutput{Body: result}, nil
}

func (h *JobSchedulesHandler) RunJobRunAction(ctx context.Context, input *JobRunActionInput) (*types.JobRunOutput, error) {
	run := map[string]func(context.Context, string, string, string) (types.SchedulerRun, error){
		"retry":  h.jobService.RetryRun,
		"cancel": h.jobService.CancelRun,
		"ack":    h.acknowledgeRun,
	}[input.Action]
	result, err := run(ctx, input.ID, input.JobID, input.RunID)
	if err != nil {
		return nil, jobHTTPError(err)
	}
	return &types.JobRunOutput{Body: result}, nil
}

func (h *JobSchedulesHandler) acknowledgeRun(ctx context.Context, environmentID, jobID, runID string) (types.SchedulerRun, error) {
	result, err := h.jobService.GetRun(ctx, environmentID, jobID, runID)
	if err != nil {
		return types.SchedulerRun{}, err
	}
	err = h.jobService.runs.UpdateRun(ctx, result, func(current *types.SchedulerRun) error {
		if !current.Status.Terminal() {
			return errors.New("run is not terminal")
		}
		*current = types.SchedulerRun{ //exhaustruct:enforce
			ActivityEnvironmentID:   current.ActivityEnvironmentID,
			ActivityID:              current.ActivityID,
			RequestedWithKey:        current.RequestedWithKey,
			ID:                      current.ID,
			JobID:                   current.JobID,
			EnvironmentID:           current.EnvironmentID,
			Trigger:                 current.Trigger,
			RequestedBy:             current.RequestedBy,
			Status:                  current.Status,
			CreatedAt:               current.CreatedAt,
			UpdatedAt:               time.Now().UTC(),
			StartedAt:               current.StartedAt,
			FinishedAt:              current.FinishedAt,
			NextAttempt:             current.NextAttempt,
			AttemptCount:            current.AttemptCount,
			Owner:                   current.Owner,
			Outcome:                 current.Outcome,
			Attempts:                current.Attempts,
			RemoteDeliveryAttempted: current.RemoteDeliveryAttempted,
			RemoteOutcome:           current.RemoteOutcome,
			RemoteRetryRequested:    current.RemoteRetryRequested,
			RemoteRetryAttempted:    current.RemoteRetryAttempted,
			RemoteAttemptCount:      current.RemoteAttemptCount,
			RemoteAccepted:          current.RemoteAccepted,
			RemoteSettled:           true,
			LastConfirmedAt:         current.LastConfirmedAt,
		}
		result = *current
		return nil
	})
	return result, err
}

func (h *JobSchedulesHandler) restartWorker(ctx context.Context, input *JobActionInput) (*RunJobOutput, error) {
	if input.ID != "0" {
		result, err := h.proxyRemoteJSON.JSON[types.JobRunResponse](ctx, input.ID, http.MethodPost, "/api/agents/0/jobs/"+url.PathEscape(input.JobID)+"?action=restart", nil)
		if err != nil {
			return nil, err
		}
		return &RunJobOutput{Body: *result}, nil
	}
	workers, ok := h.jobService.scheduler.(types.WorkerController)
	if !ok {
		return nil, huma.Error503ServiceUnavailable("Scheduler unavailable")
	}
	if err := workers.RestartWatcher(ctx, input.JobID); err != nil {
		return nil, jobHTTPError(err)
	}
	return &RunJobOutput{
		Body: types.JobRunResponse{
			Success: true,
			Message: "Worker restart requested",
		},
	}, nil
}

func jobHTTPError(err error) error {
	if _, ok := errors.AsType[huma.StatusError](err); ok {
		return err
	}
	if errors.Is(err, runs.ErrRunNotFound) {
		return huma.Error404NotFound("Job run not found")
	}
	if errors.Is(err, runs.ErrJobNotFound) {
		return huma.Error404NotFound("Job not found")
	}
	if errors.Is(err, runs.ErrRunConflict) {
		return huma.Error409Conflict("Job run state changed")
	}
	return huma.Error400BadRequest(err.Error())
}
