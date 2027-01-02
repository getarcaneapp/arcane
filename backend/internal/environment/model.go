package environment

import (
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/types/v3"
)

type EnvironmentStatus string

const (
	EnvironmentStatusOnline  EnvironmentStatus = "online"
	EnvironmentStatusOffline EnvironmentStatus = "offline"
	EnvironmentStatusError   EnvironmentStatus = "error"
	EnvironmentStatusPending EnvironmentStatus = "pending"
)

func toDTO(e *database.Environment) types.Environment {
	return types.Environment{ //exhaustruct:enforce
		ID:                   e.ID,
		Name:                 e.Name,
		ApiUrl:               e.ApiURL,
		Status:               e.Status,
		Enabled:              e.Enabled,
		Failover:             e.Failover,
		LastSeen:             e.LastSeen,
		LastAgentTransport:   e.LastAgentTransport,
		AgentTransport:       nil,
		AgentSecurityMode:    nil,
		AgentSessionID:       nil,
		AgentInstance:        nil,
		AgentCapabilities:    nil,
		AgentRoundTripMs:     nil,
		AgentOpenStreams:     nil,
		Connected:            nil,
		ConnectedAt:          nil,
		LastHeartbeat:        nil,
		AgentMTLSCertificate: nil,
		AgentHost:            nil,
		AgentTunnelStats:     nil,
		LocalDockerEnabled:   nil,
	}
}
