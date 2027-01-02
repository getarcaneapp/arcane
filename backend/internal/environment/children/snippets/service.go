package snippets

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"getarcane.dev/arcane/v3/internal/database"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
)

type (
	Service struct {
		eventService *eventInternal.EventService
	}

	AgentParams struct {
		ManagerURL string
		Token      string
		// MTLSAssetsDir switches the snippets to automatic mTLS enrollment when set.
		MTLSAssetsDir string
	}
)

const (
	DeploymentSnippetsDataPath = "/app/data"
	DeploymentSnippetsMTLSPath = "/app/data/agent-mtls-client"
)

func New(eventService *eventInternal.EventService) *Service {
	return &Service{eventService: eventService}
}

func Agent(p AgentParams) (string, string) {
	env := []string{
		"ARCANE_AGENT=true",
		"ARCANE_AGENT_TRANSPORT=auto",
		"ARCANE_AGENT_TOKEN=" + p.Token,
	}
	// Deprecated path: only tokens without an embedded manager URL need ARCANE_MANAGER_API_URL.
	if types.EnrollmentTokenManagerURL(p.Token) == "" {
		env = append(env, "ARCANE_MANAGER_API_URL="+p.ManagerURL)
	}
	comment := "# Agent - connects outbound, no exposed ports required"
	if p.MTLSAssetsDir != "" {
		env = append(env, "ARCANE_AGENT_MTLS_MODE=required", "ARCANE_AGENT_MTLS_ASSETS_DIR="+p.MTLSAssetsDir)
		comment = "# Agent with automatic mTLS enrollment"
	}

	dockerRun := []string{
		"docker run -d \\",
		"  --pull always \\",
		"  --name arcane-agent \\",
		"  --restart unless-stopped \\",
	}
	dockerCompose := []string{
		comment,
		"services:",
		"  arcane-agent:",
		"    image: ghcr.io/getarcaneapp/agent:latest",
		"    pull_policy: always",
		"    container_name: arcane-agent",
		"    restart: unless-stopped",
		"    environment:",
	}
	for _, entry := range env {
		dockerRun = append(dockerRun, "  -e "+entry+" \\")
		dockerCompose = append(dockerCompose, "      - "+entry)
	}

	return strings.Join(append(dockerRun,
			"  -v /var/run/docker.sock:/var/run/docker.sock \\",
			fmt.Sprintf("  -v arcane-data:%s \\", DeploymentSnippetsDataPath),
			"  ghcr.io/getarcaneapp/agent:latest",
		), "\n"),
		strings.Join(append(dockerCompose,
			"    volumes:",
			"      - /var/run/docker.sock:/var/run/docker.sock",
			"      - arcane-data:"+DeploymentSnippetsDataPath,
			"",
			"volumes:",
			"  arcane-data:",
		), "\n")
}

func Manager(token string) (dockerRun, dockerCompose string) {
	return strings.Join([]string{
			"docker run -d \\",
			"  --pull always \\",
			"  --name arcane \\",
			"  --restart unless-stopped \\",
			"  -p 3552:3552 \\",
			"  -e ARCANE_JOIN_TOKEN=" + token + " \\",
			"  -v arcane-data:" + DeploymentSnippetsDataPath + " \\",
			"  ghcr.io/getarcaneapp/manager:latest",
		}, "\n"),
		strings.Join([]string{
			"services:",
			"  arcane:",
			"    image: ghcr.io/getarcaneapp/manager:latest",
			"    pull_policy: always",
			"    container_name: arcane",
			"    restart: unless-stopped",
			"    ports:",
			"      - 3552:3552",
			"    environment:",
			"      - ARCANE_JOIN_TOKEN=" + token,
			"    volumes:",
			"      - arcane-data:" + DeploymentSnippetsDataPath,
			"",
			"volumes:",
			"  arcane-data:",
		}, "\n")
}

func Install(p AgentParams) string {
	command := "curl -fsSL '" + httpx.ManagerBaseURL(p.ManagerURL) + "/api/agents/install.sh' | sudo bash -s -- --token " + p.Token
	if types.EnrollmentTokenManagerURL(p.Token) == "" {
		command += " --manager-url '" + p.ManagerURL + "'"
	}
	return command
}

func (s *Service) GenerateMTLS(ctx context.Context, mtls *agent.MTLS, envID, envName, managerURL, apiKey string) (*agent.GeneratedMTLSAssets, string, string) {
	generatedAssets, err := mtls.IssueClient(ctx, agent.IssueClientOptions{
		EnvironmentID:   envID,
		EnvironmentName: envName,
		FallbackAppURL:  managerURL,
	})
	if err != nil {
		slog.WarnContext(ctx, "Failed to generate agent mTLS assets; returning basic snippets only", "environmentId", envID, "error", err)
		return nil, "", ""
	}
	if generatedAssets == nil {
		return nil, "", ""
	}
	if generatedAssets.CAGenerated {
		if _, caEventErr := s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
			Type:        eventInternal.EventTypeEnvironmentMTLSCAGenerated,
			Severity:    eventInternal.EventSeverityInfo,
			Title:       "Agent mTLS CA generated",
			Description: "Arcane generated a new agent mTLS certificate authority",
			Metadata:    database.JSON{"kind": "ca"},
		}); caEventErr != nil {
			slog.WarnContext(ctx, "Failed to create agent mTLS CA generation event", "error", caEventErr)
		}
	}
	if generatedAssets.CertIssued {
		if _, certEventErr := s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
			Type:          eventInternal.EventTypeEnvironmentMTLSCertIssued,
			Severity:      eventInternal.EventSeverityInfo,
			Title:         "Agent mTLS certificate issued",
			Description:   fmt.Sprintf("Arcane issued an agent mTLS client certificate for environment '%s'", envName),
			ResourceType:  new("environment"),
			ResourceID:    new(envID),
			ResourceName:  new(envName),
			EnvironmentID: new(envID),
			Metadata:      database.JSON{"kind": "client"},
		}); certEventErr != nil {
			slog.WarnContext(ctx, "Failed to create agent mTLS certificate issuance event", "environmentId", envID, "error", certEventErr)
		}
	}

	mtlsDockerRun, mtlsDockerCompose := Agent(AgentParams{
		ManagerURL:    managerURL,
		Token:         apiKey,
		MTLSAssetsDir: DeploymentSnippetsMTLSPath,
	})
	return generatedAssets, mtlsDockerRun, mtlsDockerCompose
}
