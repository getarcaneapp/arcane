package backup

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/internal/project/children/backup/children/policies"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
)

func RegisterRoutes(api huma.API, h *Handler) {
	var policiesService *policies.Service
	if h.service != nil {
		policiesService = h.service.policies
	}
	policies.RegisterRoutes(api, policies.NewHandler(policiesService, h.appCtx))

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "get-project-backup-options",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/projects/{projectId}/backup-options",
		Summary:     "Get project backup options",
		Description: "List the project's volumes, opt-in bind mounts and whether the project is running",
		Tags:        []string{"Project Backup"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermProjectsBackup, h.Options)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "list-project-backups",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/projects/{projectId}/backups",
		Summary:     "List project backups",
		Description: "List the project's backups, newest first",
		Tags:        []string{"Project Backup"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermProjectsRead, h.List)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID:   "create-project-backup",
		DefaultStatus: http.StatusAccepted,
		Method:        http.MethodPost,
		Path:          "/agents/{id}/projects/{projectId}/backups",
		Summary:       "Create project backup",
		Description:   "Back up the project's files and the data of its selected volumes as one snapshot; progress is reported through the returned activity",
		Tags:          []string{"Project Backup"},
		Security:      handlerutil.DefaultOperationSecurity(),
	}, authz.PermProjectsBackup, h.Create)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "discover-project-backups",
		Method:      http.MethodPost,
		Path:        "/backups/projects/discover",
		Summary:     "Discover project backups in local storage or on an S3 destination",
		Description: "Record the project backups this instance stored on the destination whose rows are missing, as after a system restore; nothing is deleted",
		Tags:        []string{"Project Backup"},
	}, authz.PermSystemBackupsUpdate, h.Discover)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "get-project-backup",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/projects/{projectId}/backups/{backupId}",
		Summary:     "Get project backup",
		Tags:        []string{"Project Backup"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermProjectsRead, h.Get)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "delete-project-backup",
		Method:      http.MethodDelete,
		Path:        "/agents/{id}/projects/{projectId}/backups/{backupId}",
		Summary:     "Delete project backup",
		Description: "Forget the backup's snapshots and delete it",
		Tags:        []string{"Project Backup"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermProjectsBackup, h.Delete)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID:   "restore-project-backup",
		DefaultStatus: http.StatusAccepted,
		Method:        http.MethodPost,
		Path:          "/agents/{id}/projects/{projectId}/backups/{backupId}/restore",
		Summary:       "Restore project backup",
		Description: "Put the project's files and the data of the selected volumes back to the backup's point in time, after a local safety backup that a " +
			"failed restore is rolled back to. Stopping a running project and starting it again requires projects:down and projects:deploy; " +
			"redeploying a stopped one requires projects:deploy. Progress is reported through the returned activity",
		Tags:     []string{"Project Backup"},
		Security: handlerutil.DefaultOperationSecurity(),
	}, authz.PermProjectsRestore, h.Restore)
}
