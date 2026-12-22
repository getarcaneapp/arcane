package role

import (
	"context"
	"errors"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/conditional"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/types/v3"
)

type (
	RoleHandler struct {
		roleService *RoleService
	}

	ListRolesInput struct {
		Search string `query:"search" doc:"Search by role name or description"`
		Sort   string `query:"sort" doc:"Column to sort by"`
		Order  string `query:"order" default:"asc" doc:"Sort direction (asc or desc)"`
		Start  int    `query:"start" default:"0" doc:"Start index for pagination"`
		Limit  int    `query:"limit" default:"20" doc:"Items per page"`
	}

	GetRoleInput struct {
		ID string `path:"id" doc:"Role ID"`
	}

	CreateRoleInput struct {
		types.Create[types.Role]
	}

	UpdateRoleInput struct {
		ID string `path:"id" doc:"Role ID"`
		types.Update[types.Role]
	}

	DeleteRoleInput struct {
		ID string `path:"id" doc:"Role ID"`
	}

	ListUserRoleAssignmentsInput struct {
		UserID string `path:"userId" doc:"User ID"`
	}

	SetUserRoleAssignmentsInput struct {
		UserID string `path:"userId" doc:"User ID"`
		Body   types.SetUserRoleAssignments
	}

	GetPermissionsManifestInput struct {
		conditional.Params
	}

	GetPermissionsManifestOutput struct {
		ETag         string `header:"ETag"`
		CacheControl string `header:"Cache-Control"`
		Body         types.ApiResponse[types.PermissionsManifest]
	}
)

func (h *RoleHandler) ListRoles(ctx context.Context, input *ListRolesInput) (*handlerutil.Page[types.Role], error) {
	params := handlerutil.PaginationParams(input.Start, input.Limit, input.Sort, input.Order, input.Search)
	roles, paginationResp, err := h.roleService.ListRoles(ctx, params)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to list roles: " + err.Error())
	}
	ids := make([]string, len(roles))
	for i := range roles {
		ids[i] = roles[i].ID
	}
	counts := h.roleService.AssignedUserCounts(ctx, ids...)
	dtos := make([]types.Role, len(roles))
	for i := range roles {
		dtos[i] = toRoleDTO(&roles[i], counts[roles[i].ID])
	}
	return &handlerutil.Page[types.Role]{
		Body: types.Paginated[types.Role]{
			Success:    true,
			Data:       dtos,
			Pagination: handlerutil.PaginationResponse(paginationResp),
		},
	}, nil
}

func (h *RoleHandler) GetRole(ctx context.Context, input *GetRoleInput) (*handlerutil.Out[types.Role], error) {
	role, err := h.roleService.GetRole(ctx, input.ID)
	if err != nil {
		if errors.Is(err, common.ErrRoleNotFound) {
			return nil, huma.Error404NotFound("role not found")
		}
		return nil, huma.Error500InternalServerError("failed to get role: " + err.Error())
	}
	return h.roleOutput(ctx, role), nil
}

func (h *RoleHandler) CreateRole(ctx context.Context, input *CreateRoleInput) (*handlerutil.Out[types.Role], error) {
	callerPS, _ := middleware.PermissionsFromContext(ctx)
	if err := h.roleService.ValidatePermissionsAgainstCaller(callerPS, input.Body.Permissions); err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), apiErr.Message)
	}
	role, err := h.roleService.CreateRole(ctx, input.Body.Name, input.Body.Description, input.Body.Permissions)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), apiErr.Message)
	}
	return h.roleOutput(ctx, role), nil
}

func (h *RoleHandler) UpdateRole(ctx context.Context, input *UpdateRoleInput) (*handlerutil.Out[types.Role], error) {
	submitted, err := input.SubmittedFields()
	if err != nil {
		return nil, huma.Error400BadRequest("invalid request body")
	}
	current, err := h.roleService.GetRole(ctx, input.ID)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), apiErr.Message)
	}
	permissions := kit.Ternary(submitted["permissions"], input.Body.Permissions, []string(current.Permissions))
	callerPS, _ := middleware.PermissionsFromContext(ctx)
	if validateErr := h.roleService.ValidatePermissionsAgainstCaller(callerPS, permissions); validateErr != nil {
		apiErr := common.ToAPIError(validateErr)
		return nil, huma.NewError(apiErr.HTTPStatus(), apiErr.Message)
	}
	role, err := h.roleService.UpdateRole(
		ctx,
		input.ID,
		kit.Ternary(submitted["name"], input.Body.Name, current.Name),
		kit.Ternary(submitted["description"], input.Body.Description, current.Description),
		permissions,
	)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), apiErr.Message)
	}
	return h.roleOutput(ctx, role), nil
}

func (h *RoleHandler) DeleteRole(ctx context.Context, input *DeleteRoleInput) (*handlerutil.Out[types.MessageResponse], error) {
	if err := h.roleService.DeleteRole(ctx, input.ID); err != nil {
		switch {
		case errors.Is(err, common.ErrRoleNotFound):
			return nil, huma.Error404NotFound("role not found")
		case errors.Is(err, common.ErrRoleBuiltIn):
			return nil, huma.Error403Forbidden("built-in roles cannot be deleted")
		case errors.Is(err, common.ErrNoGlobalAdminRemains), errors.Is(err, common.ErrRoleUsedByFederatedCredential):
			return nil, huma.Error409Conflict(err.Error())
		}
		return nil, huma.Error500InternalServerError("failed to delete role: " + err.Error())
	}
	return handlerutil.MessageOutput("role deleted", ""), nil
}

func (h *RoleHandler) GetPermissionsManifest(_ context.Context, input *GetPermissionsManifestInput) (*GetPermissionsManifestOutput, error) {
	manifest, etag := h.roleService.PermissionsManifest()
	if notModified := input.PreconditionFailed(etag, time.Time{}); notModified != nil {
		return nil, notModified
	}
	return &GetPermissionsManifestOutput{
		ETag:         `"` + etag + `"`,
		CacheControl: "private, no-cache",
		Body:         types.ApiResponse[types.PermissionsManifest]{Success: true, Data: manifest},
	}, nil
}

func (h *RoleHandler) ListUserRoleAssignments(ctx context.Context, input *ListUserRoleAssignmentsInput) (*handlerutil.Out[[]types.RoleAssignment], error) {
	rows, err := h.roleService.ListUserAssignments(ctx, input.UserID)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to list assignments: " + err.Error())
	}
	dtos := make([]types.RoleAssignment, len(rows))
	for i := range rows {
		dtos[i] = toAssignmentDTO(&rows[i])
	}
	return &handlerutil.Out[[]types.RoleAssignment]{
		Body: types.ApiResponse[[]types.RoleAssignment]{Success: true, Data: dtos},
	}, nil
}

func (h *RoleHandler) SetUserRoleAssignments(ctx context.Context, input *SetUserRoleAssignmentsInput) (*handlerutil.Out[[]types.RoleAssignment], error) {
	desired := make([]UserRoleAssignment, len(input.Body.Assignments))
	for i, a := range input.Body.Assignments {
		desired[i] = UserRoleAssignment{
			RoleID:        a.RoleID,
			EnvironmentID: a.EnvironmentID,
			ResourceType:  a.ResourceType,
			ResourceID:    a.ResourceID,
		}
	}
	if err := h.roleService.ReplaceUserAssignments(ctx, input.UserID, RoleAssignmentSourceManual, desired); err != nil {
		switch {
		case errors.Is(err, common.ErrUserNotFound):
			return nil, huma.Error404NotFound(err.Error())
		case errors.Is(err, common.ErrInvalidRoleAssignment):
			return nil, huma.Error400BadRequest(err.Error())
		case errors.Is(err, common.ErrNoGlobalAdminRemains):
			return nil, huma.Error409Conflict(err.Error())
		}
		return nil, huma.Error500InternalServerError("failed to set assignments: " + err.Error())
	}
	rows, err := h.roleService.ListUserAssignments(ctx, input.UserID)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to read back assignments: " + err.Error())
	}
	dtos := make([]types.RoleAssignment, len(rows))
	for i := range rows {
		dtos[i] = toAssignmentDTO(&rows[i])
	}
	return &handlerutil.Out[[]types.RoleAssignment]{
		Body: types.ApiResponse[[]types.RoleAssignment]{Success: true, Data: dtos},
	}, nil
}

func (h *RoleHandler) roleOutput(ctx context.Context, r *Role) *handlerutil.Out[types.Role] {
	counts := h.roleService.AssignedUserCounts(ctx, r.ID)
	return handlerutil.OK(toRoleDTO(r, counts[r.ID]))
}

func toRoleDTO(r *Role, assignedUserCount int) types.Role {
	//exhaustruct:enforce
	return types.Role{
		ID:                r.ID,
		Name:              r.Name,
		Description:       r.Description,
		Permissions:       []string(r.Permissions),
		BuiltIn:           r.BuiltIn,
		CreatedAt:         r.CreatedAt,
		UpdatedAt:         r.UpdatedAt,
		AssignedUserCount: assignedUserCount,
	}
}

func toAssignmentDTO(r *UserRoleAssignment) types.RoleAssignment {
	return types.RoleAssignment{
		ID:            r.ID,
		UserID:        r.UserID,
		RoleID:        r.RoleID,
		EnvironmentID: r.EnvironmentID,
		ResourceType:  r.ResourceType,
		ResourceID:    r.ResourceID,
		Source:        r.Source,
		CreatedAt:     r.CreatedAt,
	}
}
