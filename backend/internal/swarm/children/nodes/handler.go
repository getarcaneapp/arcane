package nodes

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/containerd/errdefs"
	"github.com/danielgtaylor/huma/v2"

	mobySwarm "github.com/moby/moby/api/types/swarm"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/database"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
)

type (
	Handler struct {
		service            *Service
		audit              func(ctx context.Context, environmentID, action, resourceType, resourceID, resourceName string, metadata map[string]any)
		mapError           func(err error, fallback string) error
		environmentService *environmentInternal.EnvironmentService
		mtls               *agent.MTLS
	}

	HandlerParams struct {
		Service            *Service
		Audit              func(ctx context.Context, environmentID, action, resourceType, resourceID, resourceName string, metadata map[string]any)
		MapError           func(err error, fallback string) error
		EnvironmentService *environmentInternal.EnvironmentService
		MTLS               *agent.MTLS
	}

	ListSwarmNodesInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		Search        string `query:"search" doc:"Search query"`
		Sort          string `query:"sort" doc:"Column to sort by"`
		Order         string `query:"order" default:"asc" doc:"Sort direction (asc or desc)"`
		Start         int    `query:"start" default:"0" doc:"Start index for pagination"`
		Limit         int    `query:"limit" default:"20" doc:"Number of items per page"`
	}

	GetSwarmNodeInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		NodeID        string `path:"nodeId" doc:"Node ID"`
	}

	GetSwarmNodeAgentDeploymentInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		NodeID        string `path:"nodeId" doc:"Node ID"`
	}

	SwarmNodeAgentDeployment struct {
		types.DeploymentSnippet

		EnvironmentID string                `json:"environmentId"`
		Agent         types.NodeAgentStatus `json:"agent"`
	}

	ReconcileSwarmNodeAgentsInput struct {
		Body          types.NodeAgentReconcileRequest
		EnvironmentID string `path:"id" doc:"Environment ID"`
	}

	PutSwarmNodeAgentBindingInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		NodeID        string `path:"nodeId" doc:"Node ID"`
		Body          types.NodeAgentBindingRequest
	}

	DeleteSwarmNodeAgentBindingInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		NodeID        string `path:"nodeId" doc:"Node ID"`
	}

	DeleteSwarmNodeAgentDeploymentInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		NodeID        string `path:"nodeId" doc:"Node ID"`
	}

	GetSwarmNodeIdentityInput struct{}

	UpdateSwarmNodeInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		NodeID        string `path:"nodeId" doc:"Node ID"`
		types.Update[types.SwarmNode]
	}

	DeleteSwarmNodeInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		NodeID        string `path:"nodeId" doc:"Node ID"`
		Force         bool   `query:"force" default:"false" doc:"Force node removal"`
	}

	SwarmNodeActionInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		NodeID        string `path:"nodeId" doc:"Node ID"`
		Action        string `query:"action" required:"true" enum:"promote,demote" doc:"Node role action"`
	}

	ListSwarmNodeTasksInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		NodeID        string `path:"nodeId" doc:"Node ID"`
		Search        string `query:"search" doc:"Search query"`
		Sort          string `query:"sort" doc:"Column to sort by"`
		Order         string `query:"order" default:"asc" doc:"Sort direction (asc or desc)"`
		Start         int    `query:"start" default:"0" doc:"Start index for pagination"`
		Limit         int    `query:"limit" default:"20" doc:"Number of items per page"`
	}

	JoinSwarmEnvironmentsInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		Body          types.SwarmJoinEnvironmentsRequest
	}
)

func NewHandler(p HandlerParams) *Handler {
	return &Handler{
		service:            p.Service,
		audit:              p.Audit,
		mapError:           p.MapError,
		environmentService: p.EnvironmentService,
		mtls:               p.MTLS,
	}
}

func (h *Handler) ListNodes(ctx context.Context, input *ListSwarmNodesInput) (*handlerutil.Page[types.SwarmNode], error) {
	params := handlerutil.PaginationParams(input.Start, input.Limit, input.Sort, input.Order, input.Search)
	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := handlerutil.AggregatePaginated(ctx, h.service.buildNodePaginationConfig(), params)
		if err != nil {
			return nil, huma.Error500InternalServerError("Failed to list swarm nodes: " + err.Error())
		}
		return &handlerutil.Page[types.SwarmNode]{Body: body}, nil
	}
	items, paginationResp, err := h.service.ListNodesPaginated(ctx, input.EnvironmentID, params)
	if err != nil {
		return nil, h.mapError(err, "Failed to list swarm nodes: "+err.Error())
	}

	return &handlerutil.Page[types.SwarmNode]{Body: types.Paginated[types.SwarmNode]{Success: true, Data: items, Pagination: handlerutil.PaginationResponse(paginationResp)}}, nil
}

func (h *Handler) GetNode(ctx context.Context, input *GetSwarmNodeInput) (*handlerutil.Out[types.SwarmNode], error) {
	node, err := h.service.GetNode(ctx, input.EnvironmentID, input.NodeID)
	if err != nil {
		if errdefs.IsNotFound(err) {
			return nil, huma.Error404NotFound("Swarm node not found: " + err.Error())
		}
		return nil, h.mapError(err, "Swarm node not found: "+err.Error())
	}

	return &handlerutil.Out[types.SwarmNode]{Body: types.ApiResponse[types.SwarmNode]{Success: true, Data: *node}}, nil
}

func (h *Handler) GetNodeAgentDeployment(ctx context.Context, input *GetSwarmNodeAgentDeploymentInput) (*handlerutil.Out[SwarmNodeAgentDeployment], error) {
	if err := middleware.RequirePermissions(ctx, "", []string{authz.PermEnvironmentsPair}); err != nil {
		return nil, err
	}

	node, err := h.service.GetNode(ctx, input.EnvironmentID, input.NodeID)
	if err != nil {
		if errdefs.IsNotFound(err) {
			return nil, huma.Error404NotFound("Swarm node not found: " + err.Error())
		}
		return nil, h.mapError(err, "Swarm node not found: "+err.Error())
	}

	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	env, _, err := h.environmentService.EnsureSwarmNodeAgentEnvironment(ctx, environmentInternal.SwarmNodeAgentEnvironmentParams{
		ParentEnvironmentID: input.EnvironmentID,
		NodeID:              node.ID,
		Hostname:            node.Hostname,
		UserID:              user.ID,
		Username:            user.Username,
	})
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}

	snippets, err := h.environmentService.MintDeploymentSnippets(ctx, env.ID, h.mtls)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}

	updatedNode, err := h.service.GetNode(ctx, input.EnvironmentID, input.NodeID)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}

	return &handlerutil.Out[SwarmNodeAgentDeployment]{
		Body: types.ApiResponse[SwarmNodeAgentDeployment]{
			Success: true,
			Data: SwarmNodeAgentDeployment{
				DeploymentSnippet: types.DeploymentSnippet{
					DockerRun:       snippets.DockerRun,
					DockerCompose:   snippets.DockerCompose,
					InstallCommand:  snippets.InstallCommand,
					EnrollmentToken: snippets.EnrollmentToken,
				},
				EnvironmentID: env.ID,
				Agent:         updatedNode.Agent,
			},
		},
	}, nil
}

func (h *Handler) ReconcileNodeAgents(ctx context.Context, input *ReconcileSwarmNodeAgentsInput) (*handlerutil.Out[types.NodeAgentReconcileResponse], error) {
	result, err := h.service.ReconcileNodeAgents(ctx, input.EnvironmentID)
	if err != nil {
		return nil, h.mapError(err, "Failed to reconcile swarm node agents")
	}
	return &handlerutil.Out[types.NodeAgentReconcileResponse]{Body: types.ApiResponse[types.NodeAgentReconcileResponse]{Success: true, Data: *result}}, nil
}

func (h *Handler) PutNodeAgentBinding(ctx context.Context, input *PutSwarmNodeAgentBindingInput) (*handlerutil.Out[types.SwarmNode], error) {
	if _, err := h.service.BindNodeAgent(ctx, input.EnvironmentID, input.NodeID, input.Body); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	if input.Body.ReplaceDeployment {
		user, err := handlerutil.RequireUser(ctx)
		if err != nil {
			return nil, err
		}
		if deleteSwarmNodeAgentDeploymentErr := h.environmentService.DeleteSwarmNodeAgentDeployment(
			ctx,
			input.EnvironmentID,
			input.NodeID,
			&user.ID,
			&user.Username,
		); deleteSwarmNodeAgentDeploymentErr != nil {
			return nil, huma.Error500InternalServerError(deleteSwarmNodeAgentDeploymentErr.Error())
		}
	}

	node, err := h.service.GetNode(ctx, input.EnvironmentID, input.NodeID)
	if err != nil {
		return nil, h.mapError(err, "Failed to refresh swarm node binding")
	}
	return &handlerutil.Out[types.SwarmNode]{Body: types.ApiResponse[types.SwarmNode]{Success: true, Data: *node}}, nil
}

func (h *Handler) DeleteNodeAgentBinding(ctx context.Context, input *DeleteSwarmNodeAgentBindingInput) (*handlerutil.Out[types.MessageResponse], error) {
	envs, listErr := h.environmentService.ListSwarmNodeAgentEnvironments(ctx, input.EnvironmentID)
	if listErr != nil {
		return nil, huma.Error500InternalServerError(listErr.Error())
	}

	nodeID := input.NodeID
	if !slices.ContainsFunc(envs, func(env database.Environment) bool {
		return !env.Hidden && kit.FromPtr(env.SwarmNodeID) == nodeID
	}) {
		node, inspectErr := h.service.inspectNode(ctx, input.EnvironmentID, nodeID)
		remoteErr, _ := errors.AsType[*agent.StatusError](inspectErr)
		switch {
		case inspectErr == nil:
			nodeID = node.ID
		case !errdefs.IsNotFound(inspectErr) && (remoteErr == nil || remoteErr.StatusCode != http.StatusNotFound):
			return nil, h.mapError(inspectErr, "Failed to detach swarm node agent")
		}
	}

	if err := h.environmentService.DetachSwarmNodeEnvironment(ctx, input.EnvironmentID, nodeID); err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	return handlerutil.MessageOutput("Swarm node agent detached", ""), nil
}

func (h *Handler) DeleteNodeAgentDeployment(ctx context.Context, input *DeleteSwarmNodeAgentDeploymentInput) (*handlerutil.Out[types.MessageResponse], error) {
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	if deleteSwarmNodeAgentDeploymentErr := h.environmentService.DeleteSwarmNodeAgentDeployment(
		ctx,
		input.EnvironmentID,
		input.NodeID,
		&user.ID,
		&user.Username,
	); deleteSwarmNodeAgentDeploymentErr != nil {
		return nil, huma.Error500InternalServerError(deleteSwarmNodeAgentDeploymentErr.Error())
	}
	return handlerutil.MessageOutput("Dedicated swarm node agent registration removed", ""), nil
}

func (h *Handler) GetNodeIdentity(ctx context.Context, _ *GetSwarmNodeIdentityInput) (*handlerutil.Out[SwarmNodeIdentity], error) {
	identity, err := h.service.GetLocalNodeIdentity(ctx)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}

	return &handlerutil.Out[SwarmNodeIdentity]{
		Body: types.ApiResponse[SwarmNodeIdentity]{
			Success: true,
			Data:    *identity,
		},
	}, nil
}

func (h *Handler) UpdateNode(ctx context.Context, input *UpdateSwarmNodeInput) (*handlerutil.Out[types.MessageResponse], error) {
	submitted, err := input.SubmittedFields()
	if err != nil {
		return nil, huma.Error400BadRequest("invalid request body")
	}

	if updateErr := h.service.UpdateNode(ctx, input.NodeID, input.Body, submitted); updateErr != nil {
		return nil, h.mapError(updateErr, "Swarm node not found: "+updateErr.Error())
	}

	h.audit(ctx, input.EnvironmentID, "node.update", "swarm_node", input.NodeID, "", map[string]any{"nodeId": input.NodeID})

	return handlerutil.MessageOutput("Swarm node updated successfully", ""), nil
}

func (h *Handler) DeleteNode(ctx context.Context, input *DeleteSwarmNodeInput) (*handlerutil.Out[types.MessageResponse], error) {
	if err := h.service.RemoveNode(ctx, input.NodeID, input.Force); err != nil {
		return nil, h.mapError(err, "Swarm node not found: "+err.Error())
	}

	h.audit(ctx, input.EnvironmentID, "node.delete", "swarm_node", input.NodeID, "", map[string]any{"nodeId": input.NodeID, "force": input.Force})

	return handlerutil.MessageOutput("Swarm node removed successfully", ""), nil
}

func (h *Handler) RunNodeAction(ctx context.Context, input *SwarmNodeActionInput) (*handlerutil.Out[types.MessageResponse], error) {
	action := map[string]struct {
		Role           mobySwarm.NodeRole
		SuccessMessage string
	}{
		"promote": {
			Role:           mobySwarm.NodeRoleManager,
			SuccessMessage: "Swarm node promoted successfully",
		},
		"demote": {
			Role:           mobySwarm.NodeRoleWorker,
			SuccessMessage: "Swarm node demoted successfully",
		},
	}[input.Action]
	if err := h.service.UpdateNode(ctx, input.NodeID, types.SwarmNode{Role: string(action.Role)}, map[string]bool{"role": true}); err != nil {
		return nil, h.mapError(err, "Swarm node not found: "+err.Error())
	}

	h.audit(ctx, input.EnvironmentID, "node."+input.Action, "swarm_node", input.NodeID, "", map[string]any{"nodeId": input.NodeID})

	return handlerutil.MessageOutput(action.SuccessMessage, ""), nil
}

func (h *Handler) ListNodeTasks(ctx context.Context, input *ListSwarmNodeTasksInput) (*handlerutil.Page[types.SwarmTaskSummary], error) {
	params := handlerutil.PaginationParams(input.Start, input.Limit, input.Sort, input.Order, input.Search)
	items, paginationResp, err := h.service.ListNodeTasksPaginated(ctx, input.NodeID, params)
	if err != nil {
		return nil, h.mapError(err, "Failed to list swarm tasks: "+err.Error())
	}

	return &handlerutil.Page[types.SwarmTaskSummary]{Body: types.Paginated[types.SwarmTaskSummary]{Success: true, Data: items, Pagination: handlerutil.PaginationResponse(paginationResp)}}, nil
}

func (h *Handler) GetJoinCandidates(ctx context.Context, input *types.EnvironmentInput) (*handlerutil.Out[[]types.SwarmJoinCandidate], error) {
	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := httpx.CollectEnvironmentData(ctx, nil, func([]types.EnvironmentData[[]types.SwarmJoinCandidate]) []types.SwarmJoinCandidate {
			return nil
		})
		if err != nil {
			return nil, huma.Error500InternalServerError("Failed to list Easy Join candidates: " + err.Error())
		}
		return &handlerutil.Out[[]types.SwarmJoinCandidate]{Body: body}, nil
	}
	if err := requireEasyJoinManagerPermissions(ctx, input.EnvironmentID); err != nil {
		return nil, err
	}
	candidates, err := h.service.GetJoinCandidates(ctx, input.EnvironmentID)
	if err != nil {
		return nil, h.mapError(err, "Failed to list Easy Join candidates")
	}
	permissions, _ := middleware.PermissionsFromContext(ctx)
	candidates = slices.DeleteFunc(candidates, func(candidate types.SwarmJoinCandidate) bool {
		return !permissions.Allows(authz.PermSwarmJoin, candidate.EnvironmentID)
	})

	return &handlerutil.Out[[]types.SwarmJoinCandidate]{Body: types.ApiResponse[[]types.SwarmJoinCandidate]{Success: true, Data: candidates}}, nil
}

func (h *Handler) JoinEnvironments(ctx context.Context, input *JoinSwarmEnvironmentsInput) (*handlerutil.Out[types.SwarmJoinEnvironmentsResponse], error) {
	if err := requireEasyJoinManagerPermissions(ctx, input.EnvironmentID); err != nil {
		return nil, err
	}

	permissions, _ := middleware.PermissionsFromContext(ctx)
	for _, target := range input.Body.Targets {
		if target.EnvironmentID == input.EnvironmentID {
			return nil, huma.Error400BadRequest("selected swarm manager cannot also be a join target")
		}
		if target.Role != types.SwarmJoinEnvironmentRoleWorker && target.Role != types.SwarmJoinEnvironmentRoleManager {
			return nil, huma.Error400BadRequest("join target role must be worker or manager")
		}
		if permissions == nil || !permissions.Allows(authz.PermSwarmJoin, target.EnvironmentID) {
			return nil, huma.Error403Forbidden("swarm:join permission is required for every target agent")
		}
	}

	result, err := h.service.JoinEnvironments(ctx, input.EnvironmentID, input.Body)
	if err != nil {
		return nil, h.mapError(err, "Failed to join agents to the swarm")
	}
	return &handlerutil.Out[types.SwarmJoinEnvironmentsResponse]{Body: types.ApiResponse[types.SwarmJoinEnvironmentsResponse]{Success: true, Data: *result}}, nil
}

func requireEasyJoinManagerPermissions(ctx context.Context, environmentID string) error {
	permissions, _ := middleware.PermissionsFromContext(ctx)
	if permissions == nil || !permissions.Allows(authz.PermSwarmJoin, environmentID) {
		return huma.Error403Forbidden("swarm:join permission is required on the manager agent")
	}
	return nil
}
