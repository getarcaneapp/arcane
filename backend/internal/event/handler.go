package event

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/labstack/echo/v5"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
)

type (
	EventHandler struct {
		eventService       *EventService
		resolveEnvironment func(context.Context, string) (string, error)
	}

	ListEventsInput struct {
		Search        string `query:"search" doc:"Search query"`
		Sort          string `query:"sort" doc:"Column to sort by"`
		Order         string `query:"order" default:"asc" doc:"Sort direction"`
		Severity      string `query:"severity" doc:"Filter by severity"`
		Type          string `query:"type" doc:"Filter by event type (exact type or category prefix, comma-separated)"`
		EnvironmentID string `query:"environmentId" doc:"Filter by environment ID (comma-separated)"`
		Start         int    `query:"start" default:"0" doc:"Start index"`
		Limit         int    `query:"limit" default:"20" doc:"Limit"`
		IncludeTotal  bool   `query:"includeTotal" doc:"Return exact totalItems and totalPages; otherwise they are -1 and hasNextPage reports whether more rows exist"`
	}

	GetEventStatsInput struct {
		EnvironmentID string `query:"environmentId" doc:"Filter by environment ID (comma-separated)"`
	}

	DeleteEventsInput struct {
		EnvironmentID string `query:"environmentId" doc:"Only delete events of these environment IDs (comma-separated); empty deletes every event"`
	}

	GetEventsByEnvironmentInput struct {
		EnvironmentID string `path:"environmentId" doc:"Environment ID"`
		Search        string `query:"search" doc:"Search query"`
		Sort          string `query:"sort" doc:"Column to sort by"`
		Order         string `query:"order" default:"asc" doc:"Sort direction"`
		Severity      string `query:"severity" doc:"Filter by severity"`
		Type          string `query:"type" doc:"Filter by event type (exact type or category prefix, comma-separated)"`
		Start         int    `query:"start" default:"0" doc:"Start index"`
		Limit         int    `query:"limit" default:"20" doc:"Limit"`
		IncludeTotal  bool   `query:"includeTotal" doc:"Return exact totalItems and totalPages; otherwise they are -1 and hasNextPage reports whether more rows exist"`
	}

	ListRecentEnvironmentEventsInput struct {
		EnvironmentID string   `path:"id" doc:"Environment ID"`
		Type          []string `query:"type,explode" doc:"Event type filter (exact type or category prefix, comma-separated); repeat to get the most recent events for each filter"`
		Limit         int      `query:"limit" default:"20" doc:"Maximum number of events per type filter"`
	}

	WaitForEnvironmentChangesInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		Epoch         string `query:"epoch" doc:"Epoch from the previous response; a different epoch returns immediately"`
		Since         uint64 `query:"since" doc:"Highest kind revision already seen; waits until a newer revision exists"`
		Wait          uint64 `query:"wait" doc:"Maximum seconds to wait for a newer revision; capped at the server limit"`
	}

	DeleteEventInput struct {
		EventID string `path:"eventId" doc:"Event ID"`
	}
)

func (h *EventHandler) ListEvents(ctx context.Context, input *ListEventsInput) (*handlerutil.Page[types.Event], error) {
	params := handlerutil.PaginationParams(input.Start, input.Limit, input.Sort, input.Order, input.Search)
	params.SkipCount = !input.IncludeTotal

	if input.Severity != "" {
		params.Filters["severity"] = input.Severity
	}
	if input.Type != "" {
		params.Filters["type"] = input.Type
	}
	params.Filters["environmentId"] = input.EnvironmentID

	events, paginationResp, err := h.eventService.ListEventsPaginated(ctx, params)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to list events: " + err.Error())
	}

	return &handlerutil.Page[types.Event]{
		Body: types.Paginated[types.Event]{
			Success:    true,
			Data:       events,
			Pagination: handlerutil.PaginationResponse(paginationResp),
		},
	}, nil
}

func (h *EventHandler) GetEventStats(ctx context.Context, input *GetEventStatsInput) (*handlerutil.Out[types.EventSeverityCounts], error) {
	counts, err := h.eventService.GetEventSeverityCounts(ctx, input.EnvironmentID)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to load event statistics: " + err.Error())
	}

	return &handlerutil.Out[types.EventSeverityCounts]{
		Body: types.ApiResponse[types.EventSeverityCounts]{
			Success: true,
			Data:    counts,
		},
	}, nil
}

func (h *EventHandler) GetEventsByEnvironment(ctx context.Context, input *GetEventsByEnvironmentInput) (*handlerutil.Page[types.Event], error) {
	if input.EnvironmentID == "" {
		return nil, huma.Error400BadRequest("Environment ID is required")
	}

	params := handlerutil.PaginationParams(input.Start, input.Limit, input.Sort, input.Order, input.Search)
	params.SkipCount = !input.IncludeTotal

	if input.Severity != "" {
		params.Filters["severity"] = input.Severity
	}
	if input.Type != "" {
		params.Filters["type"] = input.Type
	}

	events, paginationResp, err := paginateEvents(h.eventService.db.WithContext(ctx).Model(&Event{}).Where("environment_id = ?", input.EnvironmentID), params)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to list events: " + err.Error())
	}

	return &handlerutil.Page[types.Event]{
		Body: types.Paginated[types.Event]{
			Success:    true,
			Data:       events,
			Pagination: handlerutil.PaginationResponse(paginationResp),
		},
	}, nil
}

func (h *EventHandler) ListRecentEnvironmentEvents(ctx context.Context, input *ListRecentEnvironmentEventsInput) (*handlerutil.Out[[]types.Event], error) {
	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := h.eventService.AggregateRecentEnvironmentEvents(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("Failed to list events: " + err.Error())
		}
		return &handlerutil.Out[[]types.Event]{Body: body}, nil
	}
	events, err := h.eventService.ListRecentEnvironmentEvents(ctx, input.EnvironmentID, input.Type, input.Limit)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to list events: " + err.Error())
	}
	return &handlerutil.Out[[]types.Event]{Body: types.ApiResponse[[]types.Event]{Success: true, Data: events}}, nil
}

func (h *EventHandler) DeleteEvent(ctx context.Context, input *DeleteEventInput) (*handlerutil.Out[types.MessageResponse], error) {
	if input.EventID == "" {
		return nil, huma.Error400BadRequest("Event ID is required")
	}

	if err := h.eventService.DeleteEvent(ctx, input.EventID); err != nil {
		return nil, huma.NewError(common.ToAPIError(err).HTTPStatus(), "Failed to delete event: "+err.Error())
	}

	return handlerutil.MessageOutput("Event deleted successfully", ""), nil
}

func (h *EventHandler) DeleteEvents(ctx context.Context, input *DeleteEventsInput) (*handlerutil.Out[types.MessageResponse], error) {
	if err := h.eventService.DeleteEvents(ctx, input.EnvironmentID); err != nil {
		return nil, huma.Error500InternalServerError("Failed to delete events: " + err.Error())
	}

	return handlerutil.MessageOutput("Events deleted successfully", ""), nil
}

func (h *EventHandler) WaitForEnvironmentChanges(ctx context.Context, input *WaitForEnvironmentChangesInput) (*handlerutil.Out[types.EnvironmentChanges], error) {
	return &handlerutil.Out[types.EnvironmentChanges]{
		Body: types.ApiResponse[types.EnvironmentChanges]{
			Success: true,
			Data:    h.eventService.WaitForChanges(ctx, input.EnvironmentID, input.Epoch, input.Since, input.Wait),
		},
	}, nil
}

func (h *EventHandler) IngestAgentEvent(c *echo.Context) error {
	environmentID, err := h.resolveEnvironment(c.Request().Context(), c.Request().Header.Get(middleware.HeaderAgentToken))
	if err != nil || environmentID == "" || environmentID == "0" {
		return c.JSON(http.StatusUnauthorized, types.ApiResponse[types.MessageResponse]{
			Success: false,
			Data:    types.MessageResponse{Message: "invalid agent token"},
		})
	}

	var input CreateEventRequest
	if unmarshalReadErr := json.UnmarshalRead(http.MaxBytesReader(c.Response(), c.Request().Body, 1<<20), &input); unmarshalReadErr != nil {
		return c.JSON(http.StatusBadRequest, types.ApiResponse[types.MessageResponse]{
			Success: false,
			Data:    types.MessageResponse{Message: "invalid event payload"},
		})
	}
	if strings.TrimSpace(string(input.Type)) == "" || strings.TrimSpace(input.Title) == "" {
		return c.JSON(http.StatusBadRequest, types.ApiResponse[types.MessageResponse]{
			Success: false,
			Data:    types.MessageResponse{Message: "event type and title are required"},
		})
	}

	if _, ingestAgentEventErr := h.eventService.IngestAgentEvent(c.Request().Context(), environmentID, input); ingestAgentEventErr != nil {
		return c.JSON(http.StatusInternalServerError, types.ApiResponse[types.MessageResponse]{
			Success: false,
			Data:    types.MessageResponse{Message: "Failed to create event: " + ingestAgentEventErr.Error()},
		})
	}

	return c.JSON(http.StatusAccepted, types.ApiResponse[types.MessageResponse]{
		Success: true,
		Data:    types.MessageResponse{Message: "event ingested"},
	})
}
