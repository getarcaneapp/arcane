package gitrepo

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
)

type (
	Module struct {
		service *GitRepositoryService
	}
)

func New(service *GitRepositoryService) *Module {
	return &Module{service: service}
}

func (m *Module) Service() *GitRepositoryService {
	if m == nil {
		return nil
	}
	return m.service
}

func (m *Module) RegisterRoutes(api huma.API) {
	if m == nil {
		RegisterGitRepositories(api, nil)
		return
	}
	RegisterGitRepositories(api, m.service)
}

func RegisterGitRepositories(api huma.API, repoService *GitRepositoryService) {
	h := &GitRepositoryHandler{repoService: repoService}
	const credentials = "/gitops/credentials"
	handlerutil.RegisterSecured(
		api,
		handlerutil.Operation("listGitCredentials", "GET", credentials, "List Git credentials", "List saved credentials without secrets", "Git Repositories"),
		authz.PermGitReposRead,
		h.ListCredentials,
	)
	handlerutil.RegisterSecured(
		api,
		handlerutil.Operation("getGitCredentialPublicKey", "GET", credentials+"/{id}/public-key", "Get SSH public key", "Export a saved SSH credential's public key in OpenSSH format", "Git Repositories"),
		authz.PermGitReposRead,
		h.CredentialPublicKey,
	)
	handlerutil.RegisterSecured(
		api,
		handlerutil.Operation("createGitCredential", "POST", credentials, "Create Git credential", "Save a host-bound Git credential", "Git Repositories"),
		authz.PermGitReposCreate,
		h.CreateCredential,
	)
	handlerutil.RegisterSecured(
		api,
		handlerutil.Operation("updateGitCredential", "PATCH", credentials+"/{id}", "Update Git credential", "Rotate a saved credential for all linked repositories", "Git Repositories"),
		authz.PermGitReposUpdate,
		h.UpdateCredential,
	)
	handlerutil.RegisterSecured(
		api,
		handlerutil.Operation("deleteGitCredential", "DELETE", credentials+"/{id}", "Delete Git credential", "Delete an unused credential", "Git Repositories"),
		authz.PermGitReposDelete,
		h.DeleteCredential,
	)

	handlerutil.RegisterSecured(
		api,
		handlerutil.Operation(
			"listGitRepositories",
			"GET",
			"/gitops/repositories",
			"List git repositories",
			"Get a paginated list of git repositories",
			"Git Repositories",
		),
		authz.PermGitReposList,
		h.ListRepositories,
	)
	handlerutil.RegisterSecured(
		api,
		handlerutil.Operation(
			"createGitRepository",
			"POST",
			"/gitops/repositories",
			"Create a git repository",
			"Create a new git repository configuration",
			"Git Repositories",
		),
		authz.PermGitReposCreate,
		h.CreateRepository,
	)
	handlerutil.RegisterSecured(
		api,
		handlerutil.Operation(
			"getGitRepository",
			"GET",
			"/gitops/repositories/{id}",
			"Get a git repository",
			"Get a git repository by ID",
			"Git Repositories",
		),
		authz.PermGitReposRead,
		h.GetRepository,
	)
	handlerutil.RegisterSecured(
		api,
		handlerutil.Operation(
			"updateGitRepository",
			"PATCH",
			"/gitops/repositories/{id}",
			"Update a git repository",
			"Update an existing git repository configuration",
			"Git Repositories",
		),
		authz.PermGitReposUpdate,
		h.UpdateRepository,
	)
	handlerutil.RegisterSecured(
		api,
		handlerutil.Operation(
			"deleteGitRepository",
			"DELETE",
			"/gitops/repositories/{id}",
			"Delete a git repository",
			"Delete a git repository configuration by ID",
			"Git Repositories",
		),
		authz.PermGitReposDelete,
		h.DeleteRepository,
	)
	middleware.RegisterWithActionPermissions(
		api,
		huma.Operation{
			OperationID: "gitRepositoryAction",
			Method:      http.MethodPost,
			Path:        "/gitops/repositories/{id}",
			Summary:     "Test a git repository",
			Description: "Test connectivity and authentication to a git repository",
			Tags:        []string{"Git Repositories"},
			Security:    handlerutil.DefaultOperationSecurity(),
		},
		"action",
		map[string]string{
			"test": authz.PermGitReposTest,
		},
		h.TestRepository,
	)
	handlerutil.RegisterSecured(
		api,
		handlerutil.Operation(
			"listGitRepositoryBranches",
			"GET",
			"/gitops/repositories/{id}/branches",
			"List repository branches",
			"Get all branches from a git repository with default branch detection",
			"Git Repositories",
		),
		authz.PermGitReposRead,
		h.ListBranches,
	)
	handlerutil.RegisterSecured(
		api,
		handlerutil.Operation(
			"browseGitRepositoryFiles",
			"GET",
			"/gitops/repositories/{id}/files",
			"Browse repository files",
			"Browse files and directories in a git repository",
			"Git Repositories",
		),
		authz.PermGitReposRead,
		h.BrowseFiles,
	)
	handlerutil.RegisterSecured(
		api,
		handlerutil.Operation(
			"syncGitRepositories",
			"POST",
			"/git/repositories/sync",
			"Sync git repositories",
			"Sync git repositories from a manager to this agent instance",
			"Git Repositories",
		),
		authz.PermGitReposSync,
		h.SyncRepositories,
	)
}
