package enrollment

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"go.uber.org/fx"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	swarmInternal "getarcane.dev/arcane/v3/internal/swarm"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/types/v3"
)

type (
	EnrollmentService struct {
		environmentService *environmentInternal.EnvironmentService
		swarmService       *swarmInternal.SwarmService
		eventService       *eventInternal.EventService
		mtls               *agent.MTLS
	}

	EnrollmentServiceParams struct {
		fx.In

		EnvironmentService *environmentInternal.EnvironmentService
		SwarmService       *swarmInternal.SwarmService
		EventService       *eventInternal.EventService
		MTLS               *agent.MTLS
	}

	EnrollParams struct {
		EnrollmentToken string
		AgentToken      string
		Request         types.AgentEnrollRequest
	}

	EnrollMTLSParams struct {
		AgentToken string
		RemoteAddr string
		CSR        string
	}
)

var (
	errMTLSEnrollUnavailable = common.Classify(common.ErrNotFound, agent.ErrMTLSEnrollUnavailable)
	errAgentTokenRequired    = common.Classify(common.ErrUnauthorized, errors.New("agent token required"))
	errInvalidAgentToken     = common.Classify(common.ErrUnauthorized, errors.New("invalid agent token"))
	errMTLSEnrollCooldown    = common.NewAPIError(agent.ErrMTLSEnrollCooldown.Error(), common.APIErrorCodeTooManyRequests, http.StatusTooManyRequests)
	errMTLSEnrollInvalidCSR  = common.Classify(common.ErrValidation, agent.ErrMTLSEnrollInvalidCSR)
	errMTLSEnrollFailed      = errors.New("failed to generate agent mTLS assets")
)

func NewEnrollmentService(p EnrollmentServiceParams) *EnrollmentService {
	return &EnrollmentService{
		environmentService: p.EnvironmentService,
		swarmService:       p.SwarmService,
		eventService:       p.EventService,
		mtls:               p.MTLS,
	}
}

func (s *EnrollmentService) Enroll(ctx context.Context, p EnrollParams) (enrolled *types.AgentEnrollResponse, err error) {
	token, err := s.environmentService.ResolveEnrollmentToken(ctx, p.EnrollmentToken)
	if err != nil {
		return nil, err
	}

	current, err := s.environmentService.ResolveEnvironmentByAccessToken(ctx, p.AgentToken)
	if err != nil && !errors.Is(err, environmentInternal.ErrEnvironmentAccessTokenRequired) && !errors.Is(err, environmentInternal.ErrInvalidEnvironmentAccessToken) {
		return nil, err
	}
	// A new pairing must rotate the key even when the host kept its previous data volume.
	freshPairing := token.EnvironmentID != nil && token.UseCount == 0
	if !freshPairing && kit.FromPtr(current).Enabled && (kit.FromPtr(token.EnvironmentID) == current.ID ||
		token.EnvironmentID == nil && slices.Contains([]string{"", p.Request.SwarmNodeID}, strings.TrimSpace(kit.FromPtr(current.SwarmNodeID)))) {
		return &types.AgentEnrollResponse{
			EnvironmentID: current.ID,
			Token:         kit.FromPtr(current.AccessToken),
		}, nil
	}

	requestHash := kit.SHA256Hex(p.Request.RequestID)
	recorded, err := s.environmentService.FindEnrollmentRequestEnvironment(ctx, requestHash)
	if err != nil {
		return nil, err
	}
	if env, ok := recorded.Get(); ok && !freshPairing && env.Enabled && kit.FromPtr(env.AccessToken) != "" &&
		slices.Contains([]string{"", env.ID}, kit.FromPtr(token.EnvironmentID)) &&
		slices.Contains([]string{"", p.Request.SwarmNodeID}, strings.TrimSpace(kit.FromPtr(env.SwarmNodeID))) {
		return &types.AgentEnrollResponse{
			EnvironmentID: env.ID,
			Token:         kit.FromPtr(env.AccessToken),
		}, nil
	}

	if consumeErr := s.environmentService.ConsumeEnrollmentToken(ctx, token.ID); consumeErr != nil {
		return nil, consumeErr
	}
	defer func() {
		if err == nil {
			return
		}
		if refundErr := s.environmentService.RefundEnrollmentToken(context.WithoutCancel(ctx), token.ID); refundErr != nil {
			slog.WarnContext(ctx, "Failed to give back the enrollment token use of a failed enrollment", "tokenId", token.ID, "error", refundErr)
		}
	}()

	if env, ok := recorded.Get(); ok && env.ID != kit.FromPtr(token.EnvironmentID) {
		if clearErr := s.environmentService.ClearEnrollmentRequestHash(ctx, env.ID); clearErr != nil {
			return nil, clearErr
		}
	}
	stamp := kit.Ternary(p.Request.RequestID != "", new(requestHash), nil)

	if token.EnvironmentID != nil {
		env, getErr := s.environmentService.GetEnvironmentByID(ctx, *token.EnvironmentID)
		if getErr != nil {
			return nil, getErr
		}
		// Only an environment-specific pairing can establish a remote manager's identity.
		apiKey, rotateErr := s.environmentService.RegenerateEnvironmentApiKey(ctx, env, environmentInternal.AgentKeyParams{
			EnrollmentRequestHash: stamp,
			PairedSwarmManagerID:  kit.Ternary(p.Request.SwarmClusterID != "" && p.Request.SwarmNodeID != "", new(p.Request.SwarmNodeID), nil),
			UserID:                types.SystemUser.ID,
			Username:              types.SystemUser.Username,
		})
		if rotateErr != nil {
			return nil, rotateErr
		}
		return &types.AgentEnrollResponse{
			EnvironmentID: env.ID,
			Token:         apiKey,
		}, nil
	}

	if p.Request.SwarmNodeID != "" && (p.Request.SwarmClusterID != "" || len(p.Request.SwarmManagerIDs) > 0) {
		parent, findErr := s.swarmService.FindClusterManagerEnvironment(ctx, p.Request.SwarmClusterID, p.Request.SwarmManagerIDs)
		if findErr != nil {
			return nil, findErr
		}
		if parent != nil {
			return s.swarmService.EnrollNodeAgent(ctx, swarmInternal.EnrollNodeAgentParams{
				ParentEnvironmentID:   parent.EnvironmentID,
				SwarmManagerNodeID:    kit.Ternary(len(p.Request.SwarmManagerIDs) > 0, new(parent.NodeID), nil),
				NodeID:                p.Request.SwarmNodeID,
				EnrollmentRequestHash: stamp,
			})
		}
		if len(p.Request.SwarmManagerIDs) > 0 {
			return nil, swarmInternal.ErrClusterManagerUnreachable
		}
	}
	return s.environmentService.EnrollAgentEnvironment(ctx, environmentInternal.EnrollAgentEnvironmentParams{
		Hostname:              p.Request.Hostname,
		EnrollmentRequestHash: stamp,
	})
}

func (s *EnrollmentService) EnrollMTLS(ctx context.Context, p EnrollMTLSParams) ([]agent.GeneratedMTLSFile, error) {
	if !s.mtls.UsesGeneratedCA(ctx) {
		return nil, errMTLSEnrollUnavailable
	}
	if p.AgentToken == "" {
		return nil, errAgentTokenRequired
	}
	envID, err := s.environmentService.ResolveAgentEnvironmentByToken(ctx, p.AgentToken)
	if err != nil {
		slog.WarnContext(ctx, "Failed to resolve agent token for mTLS enrollment", "error", err)
		return nil, errInvalidAgentToken
	}

	env, getErr := s.environmentService.GetEnvironmentByID(ctx, envID)
	if getErr != nil {
		slog.WarnContext(ctx, "Failed to resolve environment name for agent mTLS enrollment", "environmentId", envID, "error", getErr)
	}
	envName := kit.FromPtr(env).Name

	enrollment, err := s.mtls.IssueEnrollment(ctx, agent.IssueClientOptions{
		EnvironmentID:   envID,
		EnvironmentName: envName,
		CSR:             p.CSR,
	})
	switch {
	case errors.Is(err, agent.ErrMTLSEnrollInvalidCSR):
		slog.WarnContext(ctx, "Rejected agent mTLS enrollment without a valid certificate signing request", "environmentId", envID, "remoteAddr", p.RemoteAddr, "error", err)
		return nil, errMTLSEnrollInvalidCSR
	case errors.Is(err, agent.ErrMTLSEnrollCooldown):
		slog.WarnContext(ctx, "Rejected repeated agent mTLS enrollment during cooldown", "environmentId", envID, "remoteAddr", p.RemoteAddr, "error", err)
		return nil, errMTLSEnrollCooldown
	case errors.Is(err, agent.ErrMTLSEnrollUnavailable):
		return nil, errMTLSEnrollUnavailable
	case err != nil:
		slog.ErrorContext(ctx, "Failed to enroll agent mTLS assets", "environmentId", envID, "error", err)
		return nil, errMTLSEnrollFailed
	case enrollment.Cached:
		slog.InfoContext(ctx, "Served cached agent mTLS enrollment during cooldown", "environmentId", envID, "remoteAddr", p.RemoteAddr)
		return enrollment.Assets.Files, nil
	case enrollment.Reenrolled:
		slog.WarnContext(ctx, "Agent mTLS certificate assets re-enrolled", "environmentId", envID, "remoteAddr", p.RemoteAddr, "certIssued", enrollment.Assets.CertIssued)
	default:
		slog.InfoContext(ctx, "Agent mTLS certificate assets enrolled", "environmentId", envID, "remoteAddr", p.RemoteAddr, "certIssued", enrollment.Assets.CertIssued)
	}

	events := []eventInternal.CreateEventRequest{{
		Type:          eventInternal.EventTypeEnvironmentMTLSEnroll,
		Severity:      kit.Ternary(enrollment.Reenrolled, eventInternal.EventSeverityWarning, eventInternal.EventSeverityInfo),
		Title:         "Agent mTLS enrollment",
		Description:   "Agent completed mTLS enrollment from " + p.RemoteAddr,
		ResourceType:  new("environment"),
		ResourceID:    &envID,
		ResourceName:  &envName,
		EnvironmentID: &envID,
		Metadata:      database.JSON{"remoteAddr": p.RemoteAddr, "reenrollment": enrollment.Reenrolled},
	}}
	if enrollment.Assets.CAGenerated {
		events = append(events, eventInternal.CreateEventRequest{
			Type:        eventInternal.EventTypeEnvironmentMTLSCAGenerated,
			Severity:    eventInternal.EventSeverityInfo,
			Title:       "Agent mTLS CA generated",
			Description: "Arcane generated a new agent mTLS certificate authority",
			Metadata:    database.JSON{"remoteAddr": p.RemoteAddr, "kind": "ca"},
		})
	}
	if enrollment.Assets.CertIssued {
		events = append(events, eventInternal.CreateEventRequest{
			Type:          eventInternal.EventTypeEnvironmentMTLSCertIssued,
			Severity:      kit.Ternary(enrollment.Reenrolled, eventInternal.EventSeverityWarning, eventInternal.EventSeverityInfo),
			Title:         "Agent mTLS certificate issued",
			Description:   fmt.Sprintf("Arcane issued an agent mTLS client certificate for environment '%s'", envName),
			ResourceType:  new("environment"),
			ResourceID:    &envID,
			ResourceName:  &envName,
			EnvironmentID: &envID,
			Metadata:      database.JSON{"remoteAddr": p.RemoteAddr, "kind": "client", "reenrollment": enrollment.Reenrolled},
		})
	}
	for _, req := range events {
		if _, eventErr := s.eventService.CreateEvent(context.WithoutCancel(ctx), req); eventErr != nil {
			slog.WarnContext(ctx, "Failed to record agent mTLS enrollment event", "environmentId", envID, "eventType", req.Type, "error", eventErr)
		}
	}
	return enrollment.Assets.Files, nil
}
