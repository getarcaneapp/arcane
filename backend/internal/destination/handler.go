package destination

import (
	"context"
	"errors"
	"log/slog"

	"github.com/danielgtaylor/huma/v2"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/remotestore"
	"getarcane.dev/types/v3"
)

type (
	remoteDestinationHandler struct {
		service                *RemoteDestinationService
		syncRemoteDestinations func(context.Context)
	}

	listRemoteDestinationsInput struct {
		Search string `query:"search" doc:"Search query"`
		Sort   string `query:"sort" doc:"Column to sort by"`
		Order  string `query:"order" default:"asc" doc:"Sort direction"`
		Start  int    `query:"start" default:"0" doc:"Start index"`
		Limit  int    `query:"limit" default:"20" doc:"Limit"`
	}

	listAllRemoteDestinationsOutput struct {
		Body []types.RemoteDestination
	}

	s3DestinationIDInput struct {
		ID string `path:"id" doc:"Remote destination ID"`
	}

	deleteRemoteDestinationInput struct {
		ID        string `path:"id" doc:"Remote destination ID"`
		LocalOnly bool   `query:"localOnly" doc:"Drop backup records for the destination, here and on remote environments, without contacting the storage"`
	}

	createRemoteDestinationInput struct {
		types.Create[types.RemoteDestination]
	}

	updateRemoteDestinationInput struct {
		ID string `path:"id" doc:"Remote destination ID"`
		types.Update[types.RemoteDestination]
	}

	remoteDestinationOutput struct {
		Body types.RemoteDestination
	}

	remoteDestinationActionInput struct {
		Body   *types.RemoteDestination `json:"body,omitempty"`
		ID     string                   `path:"id" doc:"Remote destination ID"`
		Action string                   `query:"action" required:"true" enum:"test" doc:"Remote destination action"`
	}

	testRemoteDestinationConfigurationInput struct {
		Body types.RemoteDestination
	}

	authorizeRemoteDestinationInput struct {
		Body types.RemoteDestinationAuthorizationRequest
	}

	authorizeRemoteDestinationOutput struct {
		Body types.RemoteDestinationAuthorization
	}

	syncRemoteDestinationsInput struct {
		Body types.RemoteDestinationSyncRequest
	}

	remoteDestinationUsageOutput struct {
		Body types.RemoteDestinationUsage
	}
)

const (
	remoteDestinationPath = "/backups/s3"
	remoteDestinationTag  = "S3 Destinations"
	connectionTestSuccess = "Connection test succeeded"
)

func (h *remoteDestinationHandler) inUse(ctx context.Context, input *s3DestinationIDInput) (*remoteDestinationUsageOutput, error) {
	inUse, err := h.service.DestinationInUse(ctx, input.ID)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	return &remoteDestinationUsageOutput{Body: types.RemoteDestinationUsage{InUse: inUse}}, nil
}

func (h *remoteDestinationHandler) list(ctx context.Context, input *listRemoteDestinationsInput) (*handlerutil.Page[types.RemoteDestination], error) {
	params := handlerutil.PaginationParams(input.Start, input.Limit, input.Sort, input.Order, input.Search)
	destinations, paginationResponse, err := h.service.ListRemoteDestinations(ctx, params)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	return &handlerutil.Page[types.RemoteDestination]{
		Body: types.Paginated[types.RemoteDestination]{
			Success:    true,
			Data:       destinations,
			Pagination: handlerutil.PaginationResponse(paginationResponse),
		},
	}, nil
}

func (h *remoteDestinationHandler) listAll(ctx context.Context, _ *struct{}) (*listAllRemoteDestinationsOutput, error) {
	destinations, err := h.service.ListAllRemoteDestinations(ctx)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	return &listAllRemoteDestinationsOutput{Body: destinations}, nil
}

func (h *remoteDestinationHandler) get(ctx context.Context, input *s3DestinationIDInput) (*handlerutil.Out[types.RemoteDestination], error) {
	destination, err := h.service.GetRemoteDestination(ctx, input.ID)
	if errors.Is(err, ErrRemoteDestinationNotFound) {
		return nil, huma.Error404NotFound(err.Error())
	}
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	return &handlerutil.Out[types.RemoteDestination]{Body: types.ApiResponse[types.RemoteDestination]{Success: true, Data: *destination}}, nil
}

func (h *remoteDestinationHandler) create(ctx context.Context, input *createRemoteDestinationInput) (*remoteDestinationOutput, error) {
	if err := h.service.TestRemoteDestinationConfiguration(ctx, &input.Body); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	destination, err := h.service.CreateRemoteDestination(ctx, input.Body)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	h.triggerRemoteSync(ctx, "remote destination creation")
	return &remoteDestinationOutput{Body: *destination}, nil
}

func (h *remoteDestinationHandler) update(ctx context.Context, input *updateRemoteDestinationInput) (*remoteDestinationOutput, error) {
	submitted, err := input.SubmittedFields()
	if err != nil {
		return nil, huma.Error400BadRequest("invalid remote destination update body")
	}
	merged, err := h.service.MergeRemoteDestination(ctx, input.ID, input.Body, submitted)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), apiErr.Message)
	}
	if testErr := h.service.TestRemoteDestination(ctx, input.ID, &merged); testErr != nil {
		return nil, huma.Error400BadRequest(testErr.Error())
	}
	destination, err := h.service.UpdateRemoteDestination(ctx, input.ID, merged)
	if errors.Is(err, ErrRemoteDestinationNotFound) {
		return nil, huma.Error404NotFound(err.Error())
	}
	if errors.Is(err, errRemoteDestinationChanged) {
		return nil, huma.Error409Conflict(err.Error())
	}
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	h.triggerRemoteSync(ctx, "remote destination update")
	return &remoteDestinationOutput{Body: *destination}, nil
}

func (h *remoteDestinationHandler) delete(ctx context.Context, input *deleteRemoteDestinationInput) (*handlerutil.Out[types.MessageResponse], error) {
	remove := h.service.DeleteRemoteDestination
	if input.LocalOnly {
		remove = h.service.ForgetRemoteDestination
	}
	err := remove(ctx, input.ID)
	if errors.Is(err, ErrRemoteDestinationNotFound) {
		return nil, huma.Error404NotFound(err.Error())
	}
	if errors.Is(err, ErrRemoteDestinationInUse) {
		return nil, huma.Error409Conflict(err.Error())
	}
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	h.triggerRemoteSync(ctx, "remote destination deletion")
	return handlerutil.MessageOutput("Remote destination deleted successfully", ""), nil
}

func (h *remoteDestinationHandler) test(ctx context.Context, input *remoteDestinationActionInput) (*handlerutil.Out[types.RemoteDestinationTest], error) {
	if err := h.service.TestRemoteDestination(ctx, input.ID, input.Body); err != nil {
		if errors.Is(err, ErrRemoteDestinationNotFound) {
			return nil, huma.Error404NotFound(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}
	return handlerutil.OK(types.RemoteDestinationTest{Message: connectionTestSuccess, HostKey: kit.FromPtr(input.Body).HostKey}), nil
}

func (h *remoteDestinationHandler) triggerRemoteSync(ctx context.Context, reason string) {
	slog.DebugContext(ctx, "Queueing remote destination sync to remote environments", "reason", reason)
	h.syncRemoteDestinations(ctx)
}

func (h *remoteDestinationHandler) testConfiguration(ctx context.Context, input *testRemoteDestinationConfigurationInput) (*handlerutil.Out[types.RemoteDestinationTest], error) {
	if err := h.service.TestRemoteDestinationConfiguration(ctx, &input.Body); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	return handlerutil.OK(types.RemoteDestinationTest{Message: connectionTestSuccess, HostKey: input.Body.HostKey}), nil
}

func (h *remoteDestinationHandler) authorize(ctx context.Context, input *authorizeRemoteDestinationInput) (*authorizeRemoteDestinationOutput, error) {
	authorization, err := remotestore.AuthorizeGoogleDrive(ctx, input.Body)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	return &authorizeRemoteDestinationOutput{Body: authorization}, nil
}

func (h *remoteDestinationHandler) sync(ctx context.Context, input *syncRemoteDestinationsInput) (*handlerutil.Out[types.MessageResponse], error) {
	err := h.service.SyncRemoteDestinations(ctx, input.Body.Destinations)
	if errors.Is(err, ErrRemoteDestinationInUse) {
		return nil, huma.Error409Conflict(err.Error())
	}
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	return handlerutil.MessageOutput("Remote destinations synced successfully", ""), nil
}
