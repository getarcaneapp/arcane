package event

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"golang.org/x/sync/semaphore"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"

	mobyEvents "github.com/moby/moby/api/types/events"

	kit "kit.getarcane.app"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/docker/streams/agg"
	"kit.getarcane.app/docker/streams/bus"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/internal/event/children/correlation"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/types/v3"
)

type (
	EventService struct {
		Created        *concurrency.Signal[*database.Event]
		Changes        *concurrency.Signal[types.EnvironmentChanges]
		changeKinds    map[string]map[string]uint64
		correlation    *correlation.Service
		db             *database.DB
		cfg            *config.Config
		httpClient     *http.Client
		agentSyncs     *semaphore.Weighted
		daemonQueue    chan CreateEventRequest
		daemonDone     chan struct{}
		changeEpoch    string
		changeRevision uint64
		changesMu      sync.RWMutex
		daemonMu       sync.RWMutex
		daemonStart    sync.Once
		daemonStopped  bool
	}

	CreateEventRequest struct {
		ResourceType  *string       `json:"resourceType,omitempty"`
		ResourceID    *string       `json:"resourceId,omitempty"`
		ResourceName  *string       `json:"resourceName,omitempty"`
		UserID        *string       `json:"userId,omitempty"`
		Username      *string       `json:"username,omitempty"`
		EnvironmentID *string       `json:"environmentId,omitempty"`
		Metadata      database.JSON `json:"metadata,omitempty"`
		// Internal identity for replay-safe daemon delivery; never accepted from API payloads.
		deduplicationKey string
		Type             EventType     `json:"type"`
		Severity         EventSeverity `json:"severity,omitempty"`
		Title            string        `json:"title"`
		Description      string        `json:"description,omitempty"`
	}

	ResourceEvent struct {
		Metadata      database.JSON
		Type          EventType
		ResourceType  string
		ResourceID    string
		ResourceName  string
		UserID        string
		Username      string
		EnvironmentID string
	}

	eventDefinition struct {
		TitleFormat       string
		DescriptionFormat string
		Severity          EventSeverity
	}
)

const (
	maxConcurrentAgentSyncs = 16
	agentSyncQueueTimeout   = time.Minute
	agentSyncPublishTimeout = 10 * time.Second

	daemonEventQueueSize     = 1024
	DaemonEventBatchSize     = 64
	daemonEventFlushInterval = 250 * time.Millisecond

	changeKindAll             = "all"
	changeStreamFlushInterval = time.Second
	changeWaitCoalesce        = 250 * time.Millisecond
	changeWaitLimit           = timeouts.DefaultProxyRequest - 5*time.Second

	daemonEventChanBuffer = 256
	maxUnionTypes         = 16 // Bound query size for user-supplied type lists; larger groups use IN.
)

var (
	changeKindAliases = map[string]string{
		"activities":      "activity",
		"builds":          "build",
		"containers":      "container",
		"environments":    "environment",
		"events":          "event",
		"git":             "gitops",
		"image_updates":   "image_update",
		"images":          "image",
		"networks":        "network",
		"projects":        "project",
		"volumes":         "volume",
		"vulnerabilities": "vulnerability",
		"webhooks":        "webhook",
	}

	eventDefinitions = map[EventType]eventDefinition{
		EventTypeContainerStart:   {"Container started: %s", "Container '%s' has been started", EventSeveritySuccess},
		EventTypeContainerStop:    {"Container stopped: %s", "Container '%s' has been stopped", EventSeverityInfo},
		EventTypeContainerRestart: {"Container restarted: %s", "Container '%s' has been restarted", EventSeverityInfo},
		EventTypeContainerDelete:  {"Container deleted: %s", "Container '%s' has been deleted", EventSeverityWarning},
		EventTypeContainerCreate:  {"Container created: %s", "Container '%s' has been created", EventSeveritySuccess},
		EventTypeContainerScan:    {"Container scanned: %s", "Security scan completed for container '%s'", EventSeverityInfo},
		EventTypeContainerUpdate:  {"Container updated: %s", "Container '%s' has been updated", EventSeverityInfo},
		EventTypeContainerError:   {"Container error: %s", "An error occurred with container '%s'", EventSeverityError},

		EventTypeImagePull:   {"Image pulled: %s", "Image '%s' has been pulled", EventSeveritySuccess},
		EventTypeImageLoad:   {"Image loaded: %s", "Image '%s' has been loaded from archive", EventSeveritySuccess},
		EventTypeImageDelete: {"Image deleted: %s", "Image '%s' has been deleted", EventSeverityWarning},
		EventTypeImageScan:   {"Image scanned: %s", "Security scan completed for image '%s'", EventSeverityInfo},
		EventTypeImageError:  {"Image error: %s", "An error occurred with image '%s'", EventSeverityError},

		EventTypeProjectDeploy: {"Project deployed: %s", "Project '%s' has been deployed", EventSeveritySuccess},
		EventTypeProjectDelete: {"Project deleted: %s", "Project '%s' has been deleted", EventSeverityWarning},
		EventTypeProjectStart:  {"Project started: %s", "Project '%s' has been started", EventSeveritySuccess},
		EventTypeProjectStop:   {"Project stopped: %s", "Project '%s' has been stopped", EventSeverityInfo},
		EventTypeProjectCreate: {"Project created: %s", "Project '%s' has been created", EventSeveritySuccess},
		EventTypeProjectUpdate: {"Project updated: %s", "Project '%s' has been updated", EventSeverityInfo},
		EventTypeProjectError:  {"Project error: %s", "An error occurred with project '%s'", EventSeverityError},
		EventTypeProjectJobRun: {"Project job run: %s", "A job was run in project '%s'", EventSeveritySuccess},

		EventTypeVolumeCreate:             {"Volume created: %s", "Volume '%s' has been created", EventSeveritySuccess},
		EventTypeVolumeRename:             {"Volume renamed: %s", "Volume '%s' has been renamed", EventSeveritySuccess},
		EventTypeVolumeDelete:             {"Volume deleted: %s", "Volume '%s' has been deleted", EventSeverityWarning},
		EventTypeVolumeError:              {"Volume error: %s", "An error occurred with volume '%s'", EventSeverityError},
		EventTypeVolumeFileCreate:         {"Volume file created: %s", "A file or directory was created in volume '%s'", EventSeveritySuccess},
		EventTypeVolumeFileDelete:         {"Volume file deleted: %s", "A file or directory was deleted in volume '%s'", EventSeverityWarning},
		EventTypeVolumeFileUpload:         {"Volume file uploaded: %s", "A file was uploaded to volume '%s'", EventSeveritySuccess},
		EventTypeVolumeFileUpdate:         {"Volume workspace updated: %s", "Files in volume '%s' were updated", EventSeverityInfo},
		EventTypeVolumeWorkspaceUpdate:    {"Volume workspace updated: %s", "Workspace files in volume '%s' were updated", EventSeverityInfo},
		EventTypeVolumeBackupCreate:       {"Volume backup created: %s", "A backup was created for volume '%s'", EventSeveritySuccess},
		EventTypeVolumeBackupDelete:       {"Volume backup deleted: %s", "A backup was deleted for volume '%s'", EventSeverityWarning},
		EventTypeVolumeBackupRestore:      {"Volume backup restored: %s", "A backup was restored for volume '%s'", EventSeverityWarning},
		EventTypeVolumeBackupRestoreFiles: {"Volume backup files restored: %s", "Selected files were restored for volume '%s'", EventSeverityWarning},
		EventTypeVolumeBackupDownload:     {"Volume backup downloaded: %s", "A backup was downloaded for volume '%s'", EventSeverityInfo},

		EventTypeNetworkCreate:     {"Network created: %s", "Network '%s' has been created", EventSeveritySuccess},
		EventTypeNetworkDelete:     {"Network deleted: %s", "Network '%s' has been deleted", EventSeverityWarning},
		EventTypeNetworkConnect:    {"Network connected: %s", "A container has been connected to network '%s'", EventSeveritySuccess},
		EventTypeNetworkDisconnect: {"Network disconnected: %s", "A container has been disconnected from network '%s'", EventSeverityInfo},
		EventTypeNetworkError:      {"Network error: %s", "An error occurred with network '%s'", EventSeverityError},

		EventTypeSystemPrune:      {"System prune completed", "System resources have been pruned", EventSeverityInfo},
		EventTypeSystemAutoUpdate: {"System auto-update completed", "System auto-update process has completed", EventSeverityInfo},
		EventTypeSystemUpgrade:    {"System upgrade completed", "System upgrade process has completed", EventSeverityInfo},

		EventTypeUserLogin:         {"User logged in: %s", "User '%s' has logged in", EventSeverityInfo},
		EventTypeUserLogout:        {"User logged out: %s", "User '%s' has logged out", EventSeverityInfo},
		EventTypeFederatedExchange: {"Federated credential exchange: %s", "Federated credential exchange for '%s'", EventSeverityInfo},
	}

	swarmDaemonEventTypes = []mobyEvents.Type{
		mobyEvents.ServiceEventType,
		mobyEvents.NodeEventType,
		mobyEvents.SecretEventType,
		mobyEvents.ConfigEventType,
	}

	daemonEventTypes = map[mobyEvents.Type]map[mobyEvents.Action]EventType{
		mobyEvents.ContainerEventType: {
			mobyEvents.ActionCreate:                EventTypeContainerCreate,
			mobyEvents.ActionStart:                 EventTypeContainerStart,
			mobyEvents.ActionStop:                  EventTypeContainerStop,
			mobyEvents.ActionRestart:               EventTypeContainerRestart,
			mobyEvents.ActionDie:                   EventTypeContainerDie,
			mobyEvents.ActionOOM:                   EventTypeContainerOOM,
			mobyEvents.ActionKill:                  EventTypeContainerKill,
			mobyEvents.ActionDestroy:               EventTypeContainerDelete,
			mobyEvents.ActionPause:                 EventTypeContainerPause,
			mobyEvents.ActionUnPause:               EventTypeContainerUnpause,
			mobyEvents.ActionRename:                EventTypeContainerRename,
			mobyEvents.ActionUpdate:                EventTypeContainerUpdate,
			mobyEvents.ActionHealthStatusUnhealthy: EventTypeContainerUnhealthy,
		},
		mobyEvents.ImageEventType: {
			mobyEvents.ActionPull:   EventTypeImagePull,
			mobyEvents.ActionDelete: EventTypeImageDelete,
			mobyEvents.ActionTag:    EventTypeImageTag,
			mobyEvents.ActionUnTag:  EventTypeImageUntag,
			mobyEvents.ActionImport: EventTypeImageImport,
			mobyEvents.ActionLoad:   EventTypeImageLoad,
			mobyEvents.ActionPrune:  EventTypeImagePrune,
		},
		mobyEvents.VolumeEventType: {
			mobyEvents.ActionCreate:  EventTypeVolumeCreate,
			mobyEvents.ActionDestroy: EventTypeVolumeDelete,
			mobyEvents.ActionPrune:   EventTypeVolumePrune,
		},
		mobyEvents.NetworkEventType: {
			mobyEvents.ActionCreate:  EventTypeNetworkCreate,
			mobyEvents.ActionDestroy: EventTypeNetworkDelete,
			mobyEvents.ActionPrune:   EventTypeNetworkPrune,
		},
	}
)

func NewEventService(db *database.DB, cfg *config.Config, httpClient *http.Client) *EventService {
	if httpClient == nil {
		httpClient = &http.Client{
			Timeout: 15 * time.Second,
		}
	}
	return &EventService{
		Created:     concurrency.NewSignal[*database.Event](),
		Changes:     concurrency.NewSignal[types.EnvironmentChanges](),
		changeEpoch: uuid.New().String(),
		changeKinds: map[string]map[string]uint64{},
		correlation: correlation.NewService(time.Now),
		db:          db,
		cfg:         cfg,
		httpClient:  httpClient,
		agentSyncs:  semaphore.NewWeighted(maxConcurrentAgentSyncs),
		daemonQueue: make(chan CreateEventRequest, daemonEventQueueSize),
		daemonDone:  make(chan struct{}),
	}
}

func (s *EventService) CreateEvent(ctx context.Context, req CreateEventRequest) (*database.Event, error) {
	records, err := s.persistEvents(ctx, []CreateEventRequest{req})
	if err != nil {
		return nil, err
	}
	return records[0], nil
}

func (s *EventService) persistEvents(ctx context.Context, reqs []CreateEventRequest) ([]*database.Event, error) {
	if len(reqs) == 0 {
		return nil, nil
	}
	records := make([]*database.Event, len(reqs))
	inserted := make([]bool, len(reqs))
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		for index, req := range reqs {
			// A missing actor half mirrors the other; no actor at all is the system.
			actor := activity.RecordedActor(ctx, types.Actor{ID: strings.TrimSpace(kit.FromPtr(req.UserID)), Username: strings.TrimSpace(kit.FromPtr(req.Username))})
			userID, username := actor.ID, actor.Username
			records[index] = &database.Event{
				ID:               uuid.New().String(),
				Type:             string(req.Type),
				Severity:         string(cmp.Or(req.Severity, EventSeverityInfo)),
				Title:            req.Title,
				Description:      &req.Description,
				ResourceType:     req.ResourceType,
				ResourceID:       req.ResourceID,
				ResourceName:     req.ResourceName,
				UserID:           new(cmp.Or(userID, username, "system")),
				Username:         new(cmp.Or(username, userID, "System")),
				EnvironmentID:    req.EnvironmentID,
				Metadata:         req.Metadata,
				Timestamp:        time.Now(),
				CreatedAt:        time.Now(),
				UpdatedAt:        new(time.Now().UTC()),
				DeduplicationKey: kit.Ternary(req.deduplicationKey != "", &req.deduplicationKey, nil),
			}
			created, err := tx.CreateEvent(ctx, database.CreateEventParams(*records[index]))
			if err != nil {
				return fmt.Errorf("failed to create events: %w", err)
			}
			inserted[index] = created == 1
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	for index, req := range reqs {
		if !inserted[index] {
			continue
		}
		if kit.FromPtr(req.EnvironmentID) == "" || kit.FromPtr(req.EnvironmentID) == types.LocalDockerEnvironmentID {
			s.Created.Publish(records[index])
		}
		s.correlateCreatedEvent(req)
		s.PublishChange(kit.FromPtr(req.EnvironmentID), string(req.Type))
		s.forwardEventToManager(ctx, records[index])
	}
	return records, nil
}

func (s *EventService) IngestAgentEvent(ctx context.Context, environmentID string, req CreateEventRequest) (*database.Event, error) {
	environmentID = strings.TrimSpace(environmentID)
	if environmentID == "" || environmentID == "0" {
		return nil, errors.New("remote environment is required for agent event ingestion")
	}
	req.EnvironmentID = &environmentID
	return s.CreateEvent(ctx, req)
}

func (s *EventService) forwardEventToManager(ctx context.Context, eventModel *database.Event) {
	if !s.cfg.AgentEnabled {
		return
	}

	evt := &agent.TunnelEvent{
		Type:         eventModel.Type,
		Severity:     eventModel.Severity,
		Title:        eventModel.Title,
		Description:  kit.FromPtr(eventModel.Description),
		ResourceType: kit.FromPtr(eventModel.ResourceType),
		ResourceID:   kit.FromPtr(eventModel.ResourceID),
		ResourceName: kit.FromPtr(eventModel.ResourceName),
		UserID:       kit.FromPtr(eventModel.UserID),
		Username:     kit.FromPtr(eventModel.Username),
		MetadataJSON: func() []byte {
			if eventModel.Metadata == nil {
				return nil
			}
			metadataBytes, err := json.Marshal(map[string]any(eventModel.Metadata))
			if err != nil {
				slog.WarnContext(ctx, "Failed to marshal event metadata for agent sync", "type", eventModel.Type, "error", err)
			}
			return metadataBytes
		}(),
	}

	go func(parentCtx context.Context, outgoing *agent.TunnelEvent) {
		baseCtx := context.WithoutCancel(parentCtx)
		acquireCtx, cancelAcquire := context.WithTimeout(baseCtx, agentSyncQueueTimeout)
		acquireErr := s.agentSyncs.Acquire(acquireCtx, 1)
		cancelAcquire()
		if acquireErr != nil {
			slog.WarnContext(baseCtx, "Dropped event sync to manager; too many in flight", "type", outgoing.Type, "error", acquireErr)
			return
		}
		defer s.agentSyncs.Release(1)

		syncCtx, cancel := context.WithTimeout(baseCtx, agentSyncPublishTimeout)
		defer cancel()

		if err := agent.PublishEventToManager(syncCtx, outgoing); err != nil {
			if !errors.Is(err, agent.ErrNoActiveAgentTunnel) {
				slog.WarnContext(syncCtx, "Failed to sync event to manager over agent tunnel", "type", outgoing.Type, "error", err)
				return
			}
			if strings.TrimSpace(s.cfg.AgentToken) == "" || strings.TrimSpace(httpx.ManagerBaseURL(s.cfg.ManagerApiUrl)) == "" {
				return
			}
			if httpErr := s.forwardEventToManagerHTTP(syncCtx, eventModel); httpErr != nil {
				slog.WarnContext(syncCtx, "Failed to sync event to manager over API", "type", outgoing.Type, "error", httpErr)
				return
			}
		}
	}(ctx, evt)
}

func (s *EventService) forwardEventToManagerHTTP(ctx context.Context, eventModel *database.Event) error {
	baseURL, err := url.Parse(strings.TrimSpace(httpx.ManagerBaseURL(s.cfg.ManagerApiUrl)))
	if err != nil {
		return fmt.Errorf("manager API URL is invalid for manager event sync: failed to parse manager API URL: %w", err)
	}
	if baseURL.Scheme != "http" && baseURL.Scheme != "https" {
		return fmt.Errorf("manager API URL is invalid for manager event sync: unsupported scheme %q", baseURL.Scheme)
	}
	if baseURL.Host == "" {
		return errors.New("manager API URL is invalid for manager event sync: manager API URL host is required")
	}

	body, err := json.Marshal(CreateEventRequest{
		Type:          EventType(eventModel.Type),
		Severity:      EventSeverity(eventModel.Severity),
		Title:         eventModel.Title,
		Description:   kit.FromPtr(eventModel.Description),
		ResourceType:  eventModel.ResourceType,
		ResourceID:    eventModel.ResourceID,
		ResourceName:  eventModel.ResourceName,
		UserID:        eventModel.UserID,
		Username:      eventModel.Username,
		EnvironmentID: eventModel.EnvironmentID,
		Metadata:      eventModel.Metadata,
	})
	if err != nil {
		return fmt.Errorf("failed to marshal event payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, (&url.URL{
		Scheme: baseURL.Scheme,
		User:   baseURL.User,
		Host:   baseURL.Host,
		Path:   strings.TrimRight(baseURL.Path, "/") + "/api/events",
	}).String(), bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("failed to create manager event request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(middleware.HeaderAgentToken, s.cfg.AgentToken)

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("failed to send event to manager: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
		return nil
	}

	bodyBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if readErr != nil {
		return fmt.Errorf("manager event sync failed with status %d", resp.StatusCode)
	}
	return fmt.Errorf("manager event sync failed with status %d: %s", resp.StatusCode, strings.TrimSpace(string(bodyBytes)))
}

func (s *EventService) ListEventsPaginated(ctx context.Context, params pagination.QueryParams) ([]types.Event, pagination.Response, error) {
	return s.paginateEvents(ctx, filterValues(params.Filters["environmentId"]), params)
}

func (s *EventService) ListRecentEnvironmentEvents(ctx context.Context, environmentID string, typeFilters []string, limit int) ([]types.Event, error) {
	var recent []types.Event
	for _, typeFilter := range kit.Ternary(len(typeFilters) > 0, typeFilters, []string{""}) {
		matched, _, err := s.ListEventsPaginated(ctx, pagination.QueryParams{
			Filters:    map[string]string{"environmentId": environmentID, "type": typeFilter},
			SortParams: pagination.SortParams{Sort: "timestamp", Order: pagination.SortDesc},
			Params:     pagination.Params{Limit: limit, SkipCount: true},
		})
		if err != nil {
			return nil, err
		}
		recent = append(recent, matched...)
	}
	return recent, nil
}

func (s *EventService) AggregateRecentEnvironmentEvents(ctx context.Context) (types.ApiResponse[[]types.Event], error) {
	collection, err := httpx.CollectEnvironments[types.ApiResponse[[]types.Event]](ctx, nil)
	if err != nil {
		return types.ApiResponse[[]types.Event]{}, err
	}
	var recent []types.Event
	for _, result := range collection.Results {
		recent = append(recent, result.Value.Data...)
	}
	slices.SortStableFunc(recent, func(left, right types.Event) int {
		return right.Timestamp.Compare(left.Timestamp)
	})
	return types.ApiResponse[[]types.Event]{
		Success:            true,
		Data:               recent,
		FailedEnvironments: collection.Failures,
	}, nil
}

func filterValues(value string) database.IDs {
	switch {
	case value == "":
		return nil
	case strings.Contains(value, ","):
		return kit.TrimNonEmpty(strings.Split(value, ","))
	default:
		return database.IDs{value}
	}
}

func (s *EventService) paginateEvents(ctx context.Context, environments database.IDs, params pagination.QueryParams) ([]types.Event, pagination.Response, error) {
	var search *string
	if term := strings.TrimSpace(params.Search); term != "" {
		search = new("%" + term + "%")
	}

	// Type values with a '.' are exact types; others are category prefixes. Comma-separated values are OR-ed.
	var exactTypes, typePatterns database.IDs
	for _, part := range kit.TrimNonEmpty(strings.Split(params.Filters["type"], ",")) {
		if strings.Contains(part, ".") {
			exactTypes = append(exactTypes, part)
		} else {
			typePatterns = append(typePatterns, part+".%")
		}
	}
	if exactTypes == nil && typePatterns != nil {
		exactTypes = database.IDs{}
	}

	severities := filterValues(params.Filters["severity"])
	resourceTypes := filterValues(params.Filters["resourceType"])
	usernames := filterValues(params.Filters["username"])
	offset, limit := params.OffsetLimit()
	pageSize := kit.Ternary(limit < 0, math.MaxInt64, int64(limit))

	environmentIDs := kit.Unique(kit.TrimNonEmpty(strings.Split(params.Filters["environmentId"], ",")))
	recent := params.SkipCount && params.Limit != -1 && params.Sort == "timestamp" && params.Order == pagination.SortDesc
	var branches int
	if len(environmentIDs) == 1 && len(typePatterns) == 0 {
		branches = len(kit.Unique(exactTypes))
	} else if len(exactTypes) == 0 && params.Filters["severity"] == "" && s.db.Name() == "sqlite" {
		branches = len(environmentIDs)
	}
	union := recent && branches > 1 && branches <= maxUnionTypes

	var eventRecords []database.Event
	var totalItems int64
	var err error
	// UNION ALL lets the database merge ordered index scans and stop at the page limit.
	switch {
	case union && len(environmentIDs) == 1:
		eventRecords, err = s.db.ListRecentEventsByType(ctx, database.ListRecentEventsByTypeParams{
			Types:         exactTypes,
			Environments:  environments,
			Search:        search,
			Severities:    severities,
			ResourceTypes: resourceTypes,
			Usernames:     usernames,
			PageSize:      pageSize,
			PageStart:     int64(offset),
		})
	case union:
		eventRecords, err = s.db.ListRecentEventsByEnvironment(ctx, database.ListRecentEventsByEnvironmentParams{
			Environments:  environments,
			Types:         exactTypes,
			TypePatterns:  typePatterns,
			Search:        search,
			ResourceTypes: resourceTypes,
			Usernames:     usernames,
			PageSize:      pageSize,
			PageStart:     int64(offset),
		})
	default:
		totalItems = kit.FromPtr(params.KnownTotal)
		if params.NeedsCount() {
			totalItems, err = s.db.CountEvents(ctx, database.CountEventsParams{
				Environments:  environments,
				Types:         exactTypes,
				TypePatterns:  typePatterns,
				Search:        search,
				Severities:    severities,
				ResourceTypes: resourceTypes,
				Usernames:     usernames,
			})
			if err != nil {
				return nil, pagination.Response{}, fmt.Errorf("failed to paginate events: %w", err)
			}
		}
		eventRecords, err = s.db.ListEvents(ctx, database.ListEventsParams{
			Environments:  environments,
			Types:         exactTypes,
			TypePatterns:  typePatterns,
			Search:        search,
			Severities:    severities,
			ResourceTypes: resourceTypes,
			Usernames:     usernames,
			SortDesc:      kit.Ternary(params.Order == pagination.SortDesc, params.Sort, ""),
			SortAsc:       kit.Ternary(params.Order == pagination.SortDesc, "", params.Sort),
			PageSize:      pageSize,
			PageStart:     int64(offset),
		})
	}
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("failed to paginate events: %w", err)
	}
	eventRecords, paginationResp := pagination.Page(params.Params, eventRecords, totalItems)

	events := make([]types.Event, len(eventRecords))
	for i := range eventRecords {
		record := &eventRecords[i]
		events[i] = types.Event{ //exhaustruct:enforce
			Timestamp:     record.Timestamp,
			CreatedAt:     record.CreatedAt,
			ResourceType:  record.ResourceType,
			ResourceID:    record.ResourceID,
			ResourceName:  record.ResourceName,
			UserID:        record.UserID,
			Username:      record.Username,
			EnvironmentID: record.EnvironmentID,
			Metadata:      record.Metadata,
			UpdatedAt:     record.UpdatedAt,
			ID:            record.ID,
			Type:          record.Type,
			Severity:      record.Severity,
			Title:         record.Title,
			Description:   kit.FromPtr(record.Description),
		}
	}

	return events, paginationResp, nil
}

func (s *EventService) GetEventSeverityCounts(ctx context.Context, environmentID string) (types.EventSeverityCounts, error) {
	rows, err := s.db.CountEventsBySeverity(ctx, filterValues(environmentID))
	if err != nil {
		return types.EventSeverityCounts{}, fmt.Errorf("failed to count events by severity: %w", err)
	}

	var counts types.EventSeverityCounts
	for _, r := range rows {
		switch EventSeverity(r.Severity) {
		case EventSeveritySuccess:
			counts.Success = r.Count
		case EventSeverityWarning:
			counts.Warning = r.Count
		case EventSeverityError:
			counts.Error = r.Count
		case EventSeverityInfo:
			counts.Info += r.Count
		default:
			// Unclassified severities fold into Info.
			counts.Info += r.Count
		}
		counts.Total += r.Count
	}
	return counts, nil
}

func (s *EventService) DeleteEvent(ctx context.Context, eventID string) error {
	deleted, err := s.db.DeleteEvent(ctx, eventID)
	if err != nil {
		return fmt.Errorf("failed to delete event: %w", err)
	}
	if deleted == 0 {
		return common.Classify(common.ErrNotFound, errors.New("event not found"))
	}
	s.PublishChange("0", "event")
	return nil
}

// DeleteEvents deletes every event, or only those of the comma-separated environment IDs.
func (s *EventService) DeleteEvents(ctx context.Context, environmentID string) error {
	environments := filterValues(environmentID)
	var affected []string
	err := s.db.InTx(ctx, func(tx *database.Queries) (err error) {
		affected, err = tx.ListEventEnvironments(ctx, environments)
		if err != nil {
			return fmt.Errorf("failed to list environments of events: %w", err)
		}
		if err = tx.DeleteEvents(ctx, environments); err != nil {
			return fmt.Errorf("failed to delete events: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	// Stream subscribers only receive changes of environments they can access.
	for _, id := range affected {
		s.PublishChange(id, "event")
	}
	return nil
}

func (s *EventService) DeleteOldEvents(ctx context.Context, olderThan time.Duration) error {
	deleted, err := s.db.DeleteEventsBefore(ctx, time.Now().Add(-olderThan))
	if err != nil {
		return fmt.Errorf("failed to delete old events: %w", err)
	}
	if deleted > 0 {
		s.PublishChange("0", "event")
	}
	return nil
}

func (s *EventService) LogResourceEvent(ctx context.Context, e ResourceEvent) error {
	title, description, severity := describeEvent(e.Type, e.ResourceType, e.ResourceName)
	_, err := s.CreateEvent(ctx, CreateEventRequest{
		Type:          e.Type,
		Severity:      severity,
		Title:         title,
		Description:   description,
		ResourceType:  new(e.ResourceType),
		ResourceID:    new(e.ResourceID),
		ResourceName:  new(e.ResourceName),
		UserID:        new(e.UserID),
		Username:      new(e.Username),
		EnvironmentID: new(e.EnvironmentID),
		Metadata:      e.Metadata,
	})
	return err
}

func (s *EventService) LogUserEvent(ctx context.Context, eventType EventType, userID, username string, metadata database.JSON) error {
	title, description, severity := describeEvent(eventType, "user", username)
	_, err := s.CreateEvent(ctx, CreateEventRequest{
		Type:        eventType,
		Severity:    severity,
		Title:       title,
		Description: description,
		UserID:      new(userID),
		Username:    new(username),
		Metadata:    metadata,
	})
	return err
}

func (s *EventService) LogErrorEvent(ctx context.Context, e ResourceEvent, err error) {
	if err == nil {
		return
	}

	// Detach cancellation but keep a bounded timeout to avoid unbounded goroutine fanout.
	logCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()

	eventMetadata := cloneEventMetadata(e.Metadata)
	eventMetadata["error"] = err.Error()

	titleCaser := cases.Title(language.English)
	title := titleCaser.String(e.ResourceType) + " error"
	if e.ResourceName != "" {
		title = fmt.Sprintf("%s error: %s", titleCaser.String(e.ResourceType), e.ResourceName)
	}

	description := fmt.Sprintf("Failed to perform operation on %s: %s", e.ResourceType, err.Error())

	_, logErr := s.CreateEvent(logCtx, CreateEventRequest{
		Type:          e.Type,
		Severity:      EventSeverityError,
		Title:         title,
		Description:   description,
		ResourceType:  new(e.ResourceType),
		ResourceID:    new(e.ResourceID),
		ResourceName:  new(e.ResourceName),
		UserID:        new(e.UserID),
		Username:      new(e.Username),
		EnvironmentID: new(e.EnvironmentID),
		Metadata:      eventMetadata,
	})
	if logErr != nil {
		slog.ErrorContext(logCtx, "Failed to log error event", "error", logErr)
	}
}

func cloneEventMetadata(metadata database.JSON) database.JSON {
	if metadata == nil {
		return database.JSON{}
	}

	cloned := make(database.JSON, len(metadata))
	for k, v := range metadata {
		cloned[k] = cloneEventMetadataValue(v)
	}
	return cloned
}

func cloneEventMetadataValue(value any) any {
	switch typed := value.(type) {
	case database.JSON:
		return cloneEventMetadata(typed)
	case map[string]any:
		return cloneEventMetadata(typed)
	case []any:
		out := make([]any, len(typed))
		for i := range typed {
			out[i] = cloneEventMetadataValue(typed[i])
		}
		return out
	default:
		return value
	}
}

func describeEvent(eventType EventType, resourceType, resourceName string) (string, string, EventSeverity) {
	definition, ok := eventDefinitions[eventType]
	if !ok {
		return "Event: " + string(eventType), fmt.Sprintf("%s operation performed on %s '%s'", string(eventType), resourceType, resourceName), EventSeverityInfo
	}
	return fmt.Sprintf(definition.TitleFormat, resourceName), fmt.Sprintf(definition.DescriptionFormat, resourceName), definition.Severity
}

func (s *EventService) PublishChange(environmentID, kind string) {
	head, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(kind)), ".")
	kind = cmp.Or(changeKindAliases[head], head)
	if kind == "" {
		return
	}
	environmentID = cmp.Or(strings.TrimSpace(environmentID), "0")

	s.changesMu.Lock()
	s.changeRevision++
	kinds := maps.Clone(s.changeKinds[environmentID])
	if kinds == nil {
		kinds = map[string]uint64{}
	}
	kinds[kind] = s.changeRevision
	s.changeKinds[environmentID] = kinds
	s.changesMu.Unlock()

	s.Changes.Publish(types.EnvironmentChanges{
		EnvironmentID: environmentID,
		Epoch:         s.changeEpoch,
		Kinds:         kinds,
	})
}

func (s *EventService) EnvironmentChanges(environmentID string) types.EnvironmentChanges {
	s.changesMu.RLock()
	defer s.changesMu.RUnlock()
	return types.EnvironmentChanges{
		EnvironmentID: environmentID,
		Epoch:         s.changeEpoch,
		Kinds:         s.changeKinds[environmentID],
	}
}

func (s *EventService) WaitForChanges(ctx context.Context, environmentID, epoch string, since, waitSeconds uint64) types.EnvironmentChanges {
	wake := make(chan struct{}, 1)
	unsubscribe := s.Changes.Subscribe(func(changes types.EnvironmentChanges) {
		if changes.EnvironmentID != environmentID {
			return
		}
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	defer unsubscribe()

	current := s.EnvironmentChanges(environmentID)
	if epoch != current.Epoch || slices.ContainsFunc(slices.Collect(maps.Values(current.Kinds)), func(revision uint64) bool {
		return revision > since
	}) {
		return current
	}

	limit := time.NewTimer(time.Duration(min(cmp.Or(waitSeconds, uint64(changeWaitLimit/time.Second)), uint64(changeWaitLimit/time.Second))) * time.Second)
	defer limit.Stop()
	select {
	case <-ctx.Done():
	case <-limit.C:
	case <-wake:
		coalesce := time.NewTimer(changeWaitCoalesce)
		defer coalesce.Stop()
		select {
		case <-ctx.Done():
		case <-coalesce.C:
		}
	}
	return s.EnvironmentChanges(environmentID)
}

func (s *EventService) RelayChanges(environmentID string, previous, current types.EnvironmentChanges) {
	switch {
	case previous.Epoch != current.Epoch:
		s.PublishChange(environmentID, changeKindAll)
	default:
		for kind, revision := range current.Kinds {
			if revision > previous.Kinds[kind] {
				s.PublishChange(environmentID, kind)
			}
		}
	}
}

func (s *EventService) RunStreamProducer(ctx context.Context, ps *authz.PermissionSet, streamEvents chan<- types.EventStreamEvent) {
	accessible := ps.AccessibleEnvironmentIDs()
	changed := make(chan struct{}, 1)
	unsubscribe := s.Changes.Subscribe(func(changes types.EnvironmentChanges) {
		if _, ok := slices.BinarySearch(accessible, changes.EnvironmentID); accessible != nil && !ok {
			return
		}
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	defer unsubscribe()

	send := func() bool {
		s.changesMu.RLock()
		changes := make([]types.EnvironmentChanges, 0, len(s.changeKinds))
		environmentIDs := accessible
		if environmentIDs == nil {
			environmentIDs = slices.Sorted(maps.Keys(s.changeKinds))
		}
		for _, environmentID := range environmentIDs {
			if kinds, ok := s.changeKinds[environmentID]; ok {
				changes = append(changes, types.EnvironmentChanges{
					EnvironmentID: environmentID,
					Epoch:         s.changeEpoch,
					Kinds:         kinds,
				})
			}
		}
		s.changesMu.RUnlock()
		return agg.Send(ctx, streamEvents, types.EventStreamEvent{
			Type:      "changed",
			Timestamp: time.Now(),
			Changes:   changes,
		})
	}

	if !send() {
		return
	}
	lastSent := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-changed:
		}
		flush := time.NewTimer(time.Until(lastSent.Add(changeStreamFlushInterval)))
		select {
		case <-ctx.Done():
			flush.Stop()
			return
		case <-flush.C:
		}
		select {
		case <-changed:
		default:
		}
		if !send() {
			return
		}
		lastSent = time.Now()
	}
}

func (s *EventService) SubscribeDockerEvents(eventBus *bus.DockerEventBus) (run func(context.Context) error, cleanup func()) {
	containers, unsubscribeContainers := eventBus.Subscribe(mobyEvents.ContainerEventType, bus.SubscribeOptions{Buffer: new(daemonEventChanBuffer)})
	images, unsubscribeImages := eventBus.Subscribe(mobyEvents.ImageEventType, bus.SubscribeOptions{Buffer: new(daemonEventChanBuffer)})
	volumes, unsubscribeVolumes := eventBus.Subscribe(mobyEvents.VolumeEventType, bus.SubscribeOptions{Buffer: new(daemonEventChanBuffer)})
	networks, unsubscribeNetworks := eventBus.Subscribe(mobyEvents.NetworkEventType, bus.SubscribeOptions{Buffer: new(daemonEventChanBuffer)})
	swarmChannels := make([]<-chan mobyEvents.Message, 0, len(swarmDaemonEventTypes))
	swarmUnsubscribes := make([]func(), 0, len(swarmDaemonEventTypes))
	for _, eventType := range swarmDaemonEventTypes {
		channel, unsubscribe := eventBus.Subscribe(eventType, bus.SubscribeOptions{Buffer: new(daemonEventChanBuffer)})
		swarmChannels = append(swarmChannels, channel)
		swarmUnsubscribes = append(swarmUnsubscribes, unsubscribe)
	}
	cleanup = sync.OnceFunc(func() {
		unsubscribeContainers()
		unsubscribeImages()
		unsubscribeVolumes()
		unsubscribeNetworks()
		for _, unsubscribe := range swarmUnsubscribes {
			unsubscribe()
		}
	})
	return func(ctx context.Context) error {
		swarmEvents := make(chan mobyEvents.Message, daemonEventChanBuffer)
		var forwarders sync.WaitGroup
		for _, channel := range swarmChannels {
			forwarders.Go(func() {
				for msg := range channel {
					select {
					case swarmEvents <- msg:
					case <-ctx.Done():
						return
					}
				}
			})
		}
		go func() {
			forwarders.Wait()
			close(swarmEvents)
		}()
		return s.runDockerEvents(ctx, containers, images, volumes, networks, swarmEvents)
	}, cleanup
}

func (s *EventService) runDockerEvents(ctx context.Context, containers, images, volumes, networks, swarmEvents <-chan mobyEvents.Message) error {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for containers != nil || images != nil || volumes != nil || networks != nil || swarmEvents != nil {
		var msg mobyEvents.Message
		var ok bool
		select {
		case <-ctx.Done():
			return nil
		case msg, ok = <-containers:
			if !ok {
				containers = nil
				continue
			}
		case msg, ok = <-images:
			if !ok {
				images = nil
				continue
			}
		case msg, ok = <-volumes:
			if !ok {
				volumes = nil
				continue
			}
		case msg, ok = <-networks:
			if !ok {
				networks = nil
				continue
			}
		case msg, ok = <-swarmEvents:
			if !ok {
				swarmEvents = nil
				continue
			}
		case <-ticker.C:
			s.correlation.Prune()
			continue
		}
		s.RecordDockerEvent(ctx, msg)
	}
	return nil
}

func (s *EventService) RecordDockerEvent(ctx context.Context, msg mobyEvents.Message) {
	if ctx.Err() != nil {
		return
	}
	req, ok := mapDaemonEvent(msg)
	if !ok {
		switch {
		case slices.Contains(swarmDaemonEventTypes, msg.Type):
			s.PublishChange("0", "swarm")
		case msg.Type == mobyEvents.NetworkEventType:
			s.PublishChange("0", string(mobyEvents.NetworkEventType))
		}
		return
	}
	if s.ShouldSuppressDaemonEvent(string(msg.Type), msg.Actor.ID, *req.ResourceName, msg.Actor.Attributes["com.docker.compose.project"]) {
		s.PublishChange("0", string(msg.Type))
		return
	}
	if msg.TimeNano != 0 {
		identity, err := json.Marshal(msg, json.Deterministic(true))
		if err != nil {
			slog.WarnContext(ctx, "Failed to identify Docker daemon event", "type", req.Type, "resourceId", msg.Actor.ID, "error", err)
			return
		}
		req.deduplicationKey = fmt.Sprintf("%x", sha256.Sum256(identity))
	}
	s.daemonStart.Do(func() { go s.writeDaemonEvents(context.WithoutCancel(ctx)) })
	s.daemonMu.RLock()
	queued := false
	if !s.daemonStopped {
		select {
		case s.daemonQueue <- req:
			queued = true
		default:
		}
	}
	s.daemonMu.RUnlock()
	if queued {
		return
	}
	// A full queue or stopped writer falls back to a direct insert rather than dropping the event.
	if _, err := s.CreateEvent(ctx, req); err != nil {
		slog.WarnContext(ctx, "Failed to log Docker daemon event", "type", req.Type, "resourceId", msg.Actor.ID, "error", err)
	}
}

func (s *EventService) writeDaemonEvents(ctx context.Context) {
	defer close(s.daemonDone)
	batch := make([]CreateEventRequest, 0, DaemonEventBatchSize)
	var flush <-chan time.Time
	for open := true; open; {
		select {
		case req, ok := <-s.daemonQueue:
			open = ok
			if ok {
				batch = append(batch, req)
				if flush == nil {
					flush = time.After(daemonEventFlushInterval)
				}
				if len(batch) < DaemonEventBatchSize {
					continue
				}
			}
		case <-flush:
		}
		if _, err := s.persistEvents(ctx, batch); err != nil {
			slog.WarnContext(ctx, "Failed to persist Docker daemon event batch; retrying individually", "count", len(batch), "error", err)
			for _, req := range batch {
				if _, createErr := s.CreateEvent(ctx, req); createErr != nil {
					slog.WarnContext(ctx, "Failed to log Docker daemon event", "type", req.Type, "resourceId", kit.FromPtr(req.ResourceID), "error", createErr)
				}
			}
		}
		batch = batch[:0]
		flush = nil
	}
}

func (s *EventService) Stop(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	s.daemonMu.Lock()
	if !s.daemonStopped {
		s.daemonStopped = true
		close(s.daemonQueue)
	}
	s.daemonMu.Unlock()
	s.daemonStart.Do(func() { close(s.daemonDone) })
	select {
	case <-s.daemonDone:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("failed to flush Docker daemon events: %w", ctx.Err())
	}
}

func mapDaemonEvent(msg mobyEvents.Message) (CreateEventRequest, bool) {
	eventType := daemonEventTypes[msg.Type][msg.Action]
	if eventType == "" || (msg.Actor.ID == "" && msg.Action != mobyEvents.ActionPrune) {
		return CreateEventRequest{}, false
	}
	abnormalExit := eventType == EventTypeContainerDie && msg.Actor.Attributes["exitCode"] != "0"
	severity := kit.Ternary(abnormalExit || eventType == EventTypeContainerUnhealthy, EventSeverityWarning, EventSeverityInfo)
	if eventType == EventTypeContainerOOM {
		severity = EventSeverityError
	}

	name := cmp.Or(msg.Actor.Attributes["name"], msg.Actor.ID, "prune")
	metadata := database.JSON{"source": "docker", "action": string(msg.Action), "scope": msg.Scope}
	for _, key := range []string{"name", "image", "exitCode", "signal"} {
		if value, ok := msg.Actor.Attributes[key]; ok {
			metadata[key] = value
		}
	}
	for attr, key := range map[string]string{"com.docker.compose.project": "composeProject", "com.docker.compose.service": "composeService"} {
		if value, ok := msg.Actor.Attributes[attr]; ok {
			metadata[key] = value
		}
	}
	return CreateEventRequest{
		Type: eventType, Severity: severity,
		Title:        fmt.Sprintf("Docker %s %s: %s", msg.Type, msg.Action, name),
		Description:  fmt.Sprintf("%s '%s': %s observed from the Docker daemon", msg.Type, name, msg.Action),
		ResourceType: new(string(msg.Type)), ResourceID: new(msg.Actor.ID), ResourceName: new(name),
		EnvironmentID: new("0"), Metadata: metadata,
	}, true
}

func (s *EventService) MarkDockerExpectation(resourceType, resourceID, resourceName string) {
	s.correlation.MarkExpectation(resourceType, resourceID, resourceName)
}

func (s *EventService) BeginComposeSuppressionWindow(composeProject string) func() {
	return s.correlation.BeginComposeWindow(composeProject)
}

func (s *EventService) BeginDockerResourceSuppressionWindow(resourceType, resourceID, resourceName string) func() {
	return s.correlation.BeginResourceWindow(resourceType, resourceID, resourceName)
}

func (s *EventService) BeginDockerTypeSuppressionWindow(resourceType string) func() {
	return s.correlation.BeginTypeWindow(resourceType)
}

func (s *EventService) SetDockerUpdatingContainers(source func() []string) {
	s.correlation.SetUpdatingContainers(source)
}

func (s *EventService) ShouldSuppressDaemonEvent(resourceType, actorID, actorName, composeProject string) bool {
	return s.correlation.ShouldSuppress(resourceType, actorID, actorName, composeProject)
}

func (s *EventService) correlateCreatedEvent(req CreateEventRequest) {
	if req.ResourceType == nil || req.Metadata["source"] == "docker" {
		return
	}
	if cmp.Or(kit.FromPtr(req.EnvironmentID), "0") != "0" {
		return
	}
	// Failure and observational records do not identify a successful Docker mutation.
	//exhaustive:ignore
	switch req.Type {
	case EventTypeContainerStart, EventTypeContainerStop, EventTypeContainerRestart,
		EventTypeContainerDelete, EventTypeContainerCreate, EventTypeContainerUpdate,
		EventTypeContainerDeploy, EventTypeContainerKill, EventTypeContainerPause, EventTypeContainerUnpause,
		EventTypeImagePull, EventTypeImageLoad, EventTypeImageTag, EventTypeImageCommit, EventTypeImageDelete,
		EventTypeVolumeCreate, EventTypeVolumeDelete, EventTypeVolumeRename,
		EventTypeNetworkCreate, EventTypeNetworkDelete:
	default:
		return
	}
	s.correlation.MarkExpectation(*req.ResourceType, kit.FromPtr(req.ResourceID), kit.FromPtr(req.ResourceName))
}
