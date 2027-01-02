package types

import (
	"encoding/base64"
	"strings"
	"time"
)

type (
	// ManagerSetup is what a manager saves when it moves to a shared database or joins other managers.
	ManagerSetup struct {
		DatabaseURL string `json:"databaseUrl"`
		// ImportURL is the SQLite database to copy; it is empty once the copy is done.
		ImportURL     string `json:"importUrl,omitempty"`
		URL           string `json:"url"`
		AppURL        string `json:"appUrl,omitempty"`
		EncryptionKey string `json:"encryptionKey,omitempty"`
		Joined        bool   `json:"joined,omitzero"`
	}

	ManagerInstance struct {
		LastSeen    time.Time `json:"lastSeen" doc:"When the manager last reported to the shared database"`
		URL         string    `json:"url" doc:"Address where agents and other managers reach it"`
		Version     string    `json:"version" doc:"Arcane version it runs"`
		LocalDocker bool      `json:"localDocker" doc:"Whether it also manages the Docker of its own host"`
		Online      bool      `json:"online" doc:"Whether it reported recently"`
		Active      bool      `json:"active" doc:"Whether it does the work; the others are on standby"`
	}

	ManagersOverview struct {
		Database string            `json:"database" enum:"sqlite,postgres" doc:"Database this manager uses"`
		Managers []ManagerInstance `json:"managers" doc:"Managers that share the database"`
	}

	ManagerDatabaseRequest struct {
		DatabaseURL string `json:"databaseUrl,omitempty" maxLength:"2048" doc:"Empty PostgreSQL database that every manager can reach; ignored when this manager already uses PostgreSQL"`
		URL         string `json:"url" maxLength:"2048" doc:"Address where agents and other managers reach this manager"`
	}

	ManagerJoinRequest struct {
		TokenID string `json:"tokenId" maxLength:"64" doc:"SHA-256 of the join token's secret"`
		Address string `json:"address" maxLength:"4096" doc:"ManagerAddress of the joining manager, encrypted with the join token's secret"`
	}

	ManagerAddress struct {
		URL    string `json:"url,omitempty"`
		Scheme string `json:"scheme"`
		Port   string `json:"port"`
	}

	ManagerJoinResponse struct {
		Setup string `json:"setup" doc:"Manager setup, encrypted with the join token's secret"`
	}
)

const ManagerTokenPrefix = "arc_mgr_"

func NewManagerToken(managerURL, secret string) string {
	return ManagerTokenPrefix + base64.RawURLEncoding.EncodeToString([]byte(managerURL)) + "." + secret
}

func ParseManagerToken(token string) (managerURL, secret string, ok bool) {
	rest, isManagerToken := strings.CutPrefix(strings.TrimSpace(token), ManagerTokenPrefix)
	encoded, secret, embedded := strings.Cut(rest, ".")
	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	return string(decoded), secret, isManagerToken && embedded && err == nil && secret != ""
}
