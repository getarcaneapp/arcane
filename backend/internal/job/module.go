package job

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
)

type (
	Module struct {
		service      *JobService
		environments environmentInternal.RemoteProxy
	}
)

func New(service *JobService, environments environmentInternal.RemoteProxy) *Module {
	return &Module{service: service, environments: environments}
}

func (m *Module) Service() *JobService {
	if m == nil {
		return nil
	}
	return m.service
}

func (m *Module) RegisterRoutes(api huma.API) {
	if m == nil {
		RegisterJobSchedules(api, nil, nil)
		return
	}
	RegisterJobSchedules(api, m.service, m.environments.ProxyJSONRequest)
}

func RegisterJobSchedules(api huma.API, jobSvc *JobService, proxyRemoteJSON handlerutil.RemoteJSONProxy) {
	h := &JobSchedulesHandler{
		jobService:      jobSvc,
		proxyRemoteJSON: proxyRemoteJSON,
	}

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "get-job-schedules",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/jobs/schedules",
		Summary:     "Get job schedules",
		Description: "Get configured cron schedules for background jobs",
		Tags:        []string{"JobSchedules"},
		Security:    handlerutil.DefaultOperationSecurity(),
		Metadata:    map[string]any{authz.MetaEnvironmentAggregate: true},
	}, authz.PermJobsRead, h.Get)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "update-job-schedules",
		Method:      http.MethodPatch,
		Path:        "/agents/{id}/jobs/schedules",
		Summary:     "Update job schedules",
		Description: "Update background job cron schedules and reschedule running jobs; a comma-separated environment list requires jobs:update in every one",
		Tags:        []string{"JobSchedules"},
		Security:    handlerutil.DefaultOperationSecurity(),
		Metadata:    map[string]any{authz.MetaEnvironmentAggregate: true},
	}, authz.PermJobsUpdate, h.Update)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "list-jobs",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/jobs",
		Summary:     "List all background jobs",
		Description: "Get status, schedule, and metadata for all background jobs",
		Tags:        []string{"JobSchedules"},
		Security:    handlerutil.DefaultOperationSecurity(),
		Metadata:    map[string]any{authz.MetaEnvironmentAggregate: true},
	}, authz.PermJobsList, h.ListJobs)

	middleware.RegisterWithActionPermissions(api, huma.Operation{
		OperationID:   "job-action",
		DefaultStatus: http.StatusAccepted,
		Method:        http.MethodPost,
		Path:          "/agents/{id}/jobs/{jobId}",
		Summary:       "Run a job action",
		Description:   "Trigger a background job to run immediately or restart a continuous job worker",
		Tags:          []string{"JobSchedules"},
		Security:      handlerutil.DefaultOperationSecurity(),
	}, "action", map[string]string{
		"run":     authz.PermJobsRun,
		"restart": authz.PermJobsRestart,
	}, h.RunJobAction)

	basePath := "/agents/{id}/jobs/{jobId}"
	middleware.RegisterWithPermission(
		api,
		huma.Operation{
			OperationID: "list-job-runs",
			Method:      http.MethodGet,
			Path:        basePath + "/runs",
			Summary:     "List job runs",
			Security:    handlerutil.DefaultOperationSecurity(),
		},
		authz.PermJobsList,
		h.ListRuns,
	)
	middleware.RegisterWithPermission(
		api,
		huma.Operation{
			OperationID: "get-job-run",
			Method:      http.MethodGet,
			Path:        basePath + "/runs/{runId}",
			Summary:     "Get job run",
			Security:    handlerutil.DefaultOperationSecurity(),
		},
		authz.PermJobsRead,
		h.GetRun,
	)
	middleware.RegisterWithActionPermissions(
		api,
		huma.Operation{
			OperationID: "job-run-action",
			Method:      http.MethodPost,
			Path:        basePath + "/runs/{runId}",
			Summary:     "Retry, cancel, or acknowledge a job run",
			Security:    handlerutil.DefaultOperationSecurity(),
		},
		"action",
		map[string]string{
			"retry":  authz.PermJobsRetry,
			"cancel": authz.PermJobsCancel,
			"ack":    authz.PermJobsAck,
		},
		h.RunJobRunAction,
	)
}
