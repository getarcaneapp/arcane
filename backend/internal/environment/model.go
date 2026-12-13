package environment

import (
	"time"

	"getarcane.dev/arcane/v3/internal/database"
)

type (
	Environment struct {
		database.BaseModel

		LastSeen              *time.Time `json:"lastSeen" gorm:"column:last_seen"`
		LastAgentTransport    *string    `json:"lastAgentTransport" gorm:"column:last_agent_transport"`
		AccessToken           *string    `json:"-" gorm:"column:access_token"`
		ApiKeyID              *string    `json:"-" gorm:"column:api_key_id"`
		ParentEnvironmentID   *string    `json:"-" gorm:"column:parent_environment_id"`
		PairedSwarmManagerID  *string    `json:"-" gorm:"column:paired_swarm_manager_id"`
		SwarmManagerNodeID    *string    `json:"-" gorm:"column:swarm_manager_node_id"`
		SwarmNodeID           *string    `json:"-" gorm:"column:swarm_node_id"`
		EnrollmentRequestHash *string    `json:"-" gorm:"column:enrollment_request_hash"`

		Name    string `json:"name" sortable:"true" unorm:"nfc" trim:"true"`
		ApiUrl  string `json:"apiUrl" gorm:"column:api_url" sortable:"true"`
		Status  string `json:"status" sortable:"true"`
		Enabled bool   `json:"enabled" sortable:"true"`
		Hidden  bool   `json:"hidden" gorm:"column:hidden;default:false"`
	}

	EnvironmentStatus string
)

const (
	EnvironmentStatusOnline  EnvironmentStatus = "online"
	EnvironmentStatusOffline EnvironmentStatus = "offline"
	EnvironmentStatusError   EnvironmentStatus = "error"
	EnvironmentStatusPending EnvironmentStatus = "pending"
)

func (Environment) TableName() string { return "environments" }
