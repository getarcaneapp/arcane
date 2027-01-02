package environment

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"

	"go.uber.org/fx"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

type (
	Lister struct {
		db      *database.DB
		tunnels *agent.TunnelRegistry
		config  *config.Config
	}

	ListerParams struct {
		fx.In

		DB      *database.DB
		Tunnels *agent.TunnelRegistry
		Config  *config.Config
	}
)

func NewLister(p ListerParams) *Lister {
	return &Lister{
		db:      p.DB,
		tunnels: p.Tunnels,
		config:  p.Config,
	}
}

func (l *Lister) ListAccessibleEnvironments(ctx context.Context, ps *authz.PermissionSet, params pagination.QueryParams) (types.Paginated[types.Environment], error) {
	envs, page, err := l.ListEnvironmentsPaginated(ctx, params, ps.AccessibleEnvironmentIDs())
	if err != nil {
		return types.Paginated[types.Environment]{}, err
	}
	return types.Paginated[types.Environment]{
		Success:    true,
		Data:       envs,
		Pagination: handlerutil.PaginationResponse(page),
	}, nil
}

func (l *Lister) ListEnvironmentsPaginated(ctx context.Context, params pagination.QueryParams, accessibleEnvIDs []string) ([]types.Environment, pagination.Response, error) {
	if strings.TrimSpace(params.Filters["type"]) != "" || strings.TrimSpace(params.Filters["status"]) != "" || params.Sort == "status" {
		envs, err := l.db.ListVisibleEnvironments(ctx)
		if err != nil {
			return nil, pagination.Response{}, fmt.Errorf("failed to list environments: %w", err)
		}

		items := make([]types.Environment, 0, len(envs))
		for i := range envs {
			if accessibleEnvIDs != nil && !slices.Contains(accessibleEnvIDs, envs[i].ID) {
				continue
			}
			items = append(items, l.ApplyRuntimeState(toDTO(&envs[i])))
		}

		result := pagination.Config[types.Environment]{
			SearchAccessors: []pagination.SearchAccessor[types.Environment]{
				func(env types.Environment) (string, error) { return env.Name, nil },
				func(env types.Environment) (string, error) { return env.ApiUrl, nil },
			},
			SortBindings: []pagination.SortBinding[types.Environment]{
				{
					Key: "id",
					Fn: func(a, b types.Environment) int {
						return strings.Compare(strings.ToLower(a.ID), strings.ToLower(b.ID))
					},
				},
				{
					Key: "name",
					Fn: func(a, b types.Environment) int {
						return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
					},
				},
				{
					Key: "status",
					Fn: func(a, b types.Environment) int {
						return strings.Compare(strings.ToLower(a.Status), strings.ToLower(b.Status))
					},
				},
				{
					Key: "enabled",
					Fn: func(a, b types.Environment) int {
						if a.Enabled == b.Enabled {
							return 0
						}
						return kit.Ternary(a.Enabled, 1, -1)
					},
				},
				{
					Key: "apiUrl",
					Fn: func(a, b types.Environment) int {
						return strings.Compare(strings.ToLower(a.ApiUrl), strings.ToLower(b.ApiUrl))
					},
				},
			},
			FilterAccessors: []pagination.FilterAccessor[types.Environment]{
				{
					Key: "status",
					Fn: func(item types.Environment, filterValue string) bool {
						return strings.EqualFold(item.Status, strings.TrimSpace(filterValue))
					},
				},
				{
					Key: "enabled",
					Fn: func(item types.Environment, filterValue string) bool {
						value, valid := kit.ParseBool(filterValue)
						return !valid || item.Enabled == value
					},
				},
				{
					Key: "type",
					Fn: func(item types.Environment, filterValue string) bool {
						if item.ID == LocalEnvironmentID {
							return false
						}
						// Disconnected agents classify by the transport they last used.
						switch strings.ToLower(strings.TrimSpace(kit.Ternary(kit.FromPtr(item.Connected) && item.AgentTransport != nil,
							kit.FromPtr(item.AgentTransport), kit.FromPtr(item.LastAgentTransport)))) {
						case agent.TransportWebSocket:
							return strings.ToLower(strings.TrimSpace(filterValue)) == "websocket"
						case agent.TransportGRPC:
							return strings.ToLower(strings.TrimSpace(filterValue)) == "grpc"
						default:
							return strings.ToLower(strings.TrimSpace(filterValue)) == "agent"
						}
					},
				},
			},
		}.SearchOrderAndPaginate(items, params)

		return result.Items, pagination.BuildResponse(result.TotalCount, result.TotalAvailable, params), nil
	}

	var search *string
	if term := strings.TrimSpace(params.Search); term != "" {
		search = new("%" + term + "%")
	}
	enabled := pagination.BooleanFilter(params.Filters["enabled"])
	offset, limit := params.OffsetLimit()
	// nil means no restriction; a non-nil slice limits results, so an empty one matches nothing.
	envs, err := l.db.ListEnvironments(ctx, database.ListEnvironmentsParams{ //exhaustruct:enforce
		Ids:       accessibleEnvIDs,
		Search:    search,
		Enabled:   enabled,
		SortDesc:  kit.Ternary(params.Order == pagination.SortDesc, params.Sort, ""),
		SortAsc:   kit.Ternary(params.Order == pagination.SortDesc, "", params.Sort),
		PageSize:  kit.Ternary(limit < 0, math.MaxInt64, int64(limit)),
		PageStart: int64(offset),
	})
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("failed to paginate environments: %w", err)
	}
	totalItems := kit.FromPtr(params.KnownTotal)
	if params.NeedsCount() {
		totalItems = int64(len(envs))
		if offset > 0 || len(envs) == limit {
			if totalItems, err = l.db.CountEnvironments(ctx, database.CountEnvironmentsParams{ //exhaustruct:enforce
				Ids:     accessibleEnvIDs,
				Search:  search,
				Enabled: enabled,
			}); err != nil {
				return nil, pagination.Response{}, fmt.Errorf("failed to paginate environments: %w", err)
			}
		}
	}
	envs, paginationResp := pagination.Page(params.Params, envs, totalItems)

	out := make([]types.Environment, len(envs))
	for i := range envs {
		out[i] = l.ApplyRuntimeState(toDTO(&envs[i]))
	}

	return out, paginationResp, nil
}

func (l *Lister) ApplyRuntimeState(env types.Environment) types.Environment {
	if env.ID == LocalEnvironmentID {
		return types.Environment{ //exhaustruct:enforce
			ID:                   env.ID,
			Name:                 env.Name,
			ApiUrl:               env.ApiUrl,
			Status:               env.Status,
			Enabled:              env.Enabled,
			Failover:             env.Failover,
			LastSeen:             env.LastSeen,
			AgentTransport:       env.AgentTransport,
			LastAgentTransport:   env.LastAgentTransport,
			AgentSecurityMode:    env.AgentSecurityMode,
			AgentSessionID:       env.AgentSessionID,
			AgentInstance:        env.AgentInstance,
			AgentCapabilities:    env.AgentCapabilities,
			AgentRoundTripMs:     env.AgentRoundTripMs,
			AgentOpenStreams:     env.AgentOpenStreams,
			Connected:            env.Connected,
			ConnectedAt:          env.ConnectedAt,
			LastHeartbeat:        env.LastHeartbeat,
			AgentMTLSCertificate: env.AgentMTLSCertificate,
			AgentHost:            env.AgentHost,
			AgentTunnelStats:     env.AgentTunnelStats,
			LocalDockerEnabled:   new(l.config.LocalDockerEnabled),
		}
	}

	runtimeState, connected := l.tunnels.RuntimeState(env.ID).Get()
	return types.Environment{ //exhaustruct:enforce
		ID:     env.ID,
		Name:   env.Name,
		ApiUrl: env.ApiUrl,
		Status: func() string {
			switch {
			case connected && l.tunnels.Readiness(env.ID).State == agent.ReadinessNotReady:
				return string(EnvironmentStatusError)
			case connected:
				return string(EnvironmentStatusOnline)
			case env.Status != string(EnvironmentStatusPending):
				return string(EnvironmentStatusOffline)
			default:
				return env.Status
			}
		}(),
		Enabled:            env.Enabled,
		Failover:           env.Failover,
		LastSeen:           env.LastSeen,
		AgentTransport:     kit.Ternary(kit.FromPtr(runtimeState).Transport != "", new(kit.FromPtr(runtimeState).Transport), nil),
		LastAgentTransport: env.LastAgentTransport,
		AgentSecurityMode:  kit.Ternary(kit.FromPtr(runtimeState).SecurityMode != "", new(kit.FromPtr(runtimeState).SecurityMode), nil),
		AgentSessionID:     kit.Ternary(kit.FromPtr(runtimeState).SessionID != "", new(kit.FromPtr(runtimeState).SessionID), nil),
		AgentInstance:      kit.Ternary(kit.FromPtr(runtimeState).AgentInstance != "", new(kit.FromPtr(runtimeState).AgentInstance), nil),
		AgentCapabilities:  kit.Ternary(len(kit.FromPtr(runtimeState).Capabilities) > 0, slices.Clone(kit.FromPtr(runtimeState).Capabilities), nil),
		AgentRoundTripMs: kit.Ternary(kit.FromPtr(runtimeState).RoundTripTime != nil,
			new(float64(kit.FromPtr(kit.FromPtr(runtimeState).RoundTripTime).Microseconds())/1000), nil),
		AgentOpenStreams:     kit.Ternary(connected, new(kit.FromPtr(runtimeState).OpenStreams), nil),
		Connected:            new(connected),
		ConnectedAt:          kit.FromPtr(runtimeState).ConnectedAt,
		LastHeartbeat:        kit.FromPtr(runtimeState).LastHeartbeat,
		AgentMTLSCertificate: env.AgentMTLSCertificate,
		AgentHost:            agentHostInfo(runtimeState),
		AgentTunnelStats:     agentTunnelStats(runtimeState, l.tunnels.History(env.ID)),
		LocalDockerEnabled:   nil,
	}
}
