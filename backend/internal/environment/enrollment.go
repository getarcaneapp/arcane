package environment

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"uuid"

	kit "kit.getarcane.app"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/types/v3"
)

type (
	CreateEnrollmentTokenParams struct {
		Request types.CreateEnrollmentTokenRequest
		Actor   types.Actor
	}

	RevealEnrollmentTokenParams struct {
		Permissions *authz.PermissionSet
		ID          string
		Actor       types.Actor
	}

	mintEnrollmentTokenParams struct {
		EnvironmentID *string
		MaxUses       *int
		Name          string
	}
)

const enrollmentSecretLength = 32

var (
	errEnrollmentTokenNotFound = common.Classify(common.ErrNotFound, errors.New("enrollment token not found"))
	errInvalidEnrollmentToken  = common.Classify(common.ErrUnauthorized, errors.New("invalid enrollment token"))
)

func (s *EnvironmentService) ListEnrollmentTokens(ctx context.Context) ([]types.EnrollmentToken, error) {
	rows, err := s.db.ListEnrollmentTokens(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list enrollment tokens: %w", err)
	}
	tokens := make([]types.EnrollmentToken, len(rows))
	for i, row := range rows {
		tokens[i] = types.EnrollmentToken{ //exhaustruct:enforce
			CreatedAt:       row.CreatedAt,
			LastUsedAt:      row.LastUsedAt,
			EnvironmentID:   row.EnvironmentID,
			EnvironmentName: row.EnvironmentName,
			MaxUses:         row.MaxUses,
			ID:              row.ID,
			Name:            row.Name,
			UseCount:        row.UseCount,
		}
	}
	return tokens, nil
}

func (s *EnvironmentService) mintEnrollmentToken(ctx context.Context, p mintEnrollmentTokenParams) (types.EnrollmentTokenCreated, error) {
	random := make([]byte, enrollmentSecretLength)
	if _, err := rand.Read(random); err != nil {
		return types.EnrollmentTokenCreated{}, fmt.Errorf("failed to generate enrollment token: %w", err)
	}
	// The manager URL is embedded in the token when set.
	managerURL := strings.TrimRight(strings.TrimSpace(cmp.Or(s.config.AgentURL, s.config.AppUrl)), "/")
	if managerURL == "" {
		slog.WarnContext(ctx, "ARCANE_APP_URL is not set; minting a deprecated enrollment token without the manager URL, agents using it must set ARCANE_MANAGER_API_URL")
	}
	secret := types.NewEnrollmentToken(managerURL, hex.EncodeToString(random))
	encrypted, err := crypto.Encrypt(secret)
	if err != nil {
		return types.EnrollmentTokenCreated{}, fmt.Errorf("failed to encrypt enrollment token: %w", err)
	}
	now := time.Now().UTC()
	token := database.SaveEnrollmentTokenParams{ //exhaustruct:enforce
		ID:             uuid.New().String(),
		CreatedAt:      now,
		UpdatedAt:      &now,
		EnvironmentID:  p.EnvironmentID,
		MaxUses:        p.MaxUses,
		Name:           strings.TrimSpace(p.Name),
		TokenHash:      kit.SHA256Hex(secret),
		TokenEncrypted: encrypted,
	}
	if saveErr := s.db.SaveEnrollmentToken(ctx, token); saveErr != nil {
		return types.EnrollmentTokenCreated{}, fmt.Errorf("failed to create enrollment token: %w", saveErr)
	}
	return types.EnrollmentTokenCreated{
		CreatedAt: token.CreatedAt,
		MaxUses:   token.MaxUses,
		ID:        token.ID,
		Name:      token.Name,
		Token:     secret,
	}, nil
}

func (s *EnvironmentService) CreateEnrollmentToken(ctx context.Context, p CreateEnrollmentTokenParams) (*types.EnrollmentTokenCreated, error) {
	created, err := s.mintEnrollmentToken(ctx, mintEnrollmentTokenParams{
		MaxUses: p.Request.MaxUses,
		Name:    p.Request.Name,
	})
	if err != nil {
		return nil, err
	}
	if _, eventErr := s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
		Type:         eventInternal.EventTypeEnrollmentTokenCreate,
		Severity:     eventInternal.EventSeveritySuccess,
		Title:        "Enrollment token created",
		Description:  fmt.Sprintf("Created enrollment token '%s'", created.Name),
		ResourceType: new("enrollment_token"),
		ResourceID:   new(created.ID),
		ResourceName: new(created.Name),
		UserID:       new(p.Actor.ID),
		Username:     new(p.Actor.Username),
	}); eventErr != nil {
		slog.WarnContext(ctx, "Failed to record enrollment token event", "tokenId", created.ID, "error", eventErr)
	}
	return &created, nil
}

func (s *EnvironmentService) DeleteEnrollmentToken(ctx context.Context, id string, actor types.Actor) error {
	deleted, err := s.db.DeleteEnrollmentToken(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return errEnrollmentTokenNotFound
	}
	if err != nil {
		return fmt.Errorf("failed to delete enrollment token: %w", err)
	}
	if _, eventErr := s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
		Type:          eventInternal.EventTypeEnrollmentTokenDelete,
		Severity:      eventInternal.EventSeverityWarning,
		Title:         "Enrollment token revoked",
		Description:   fmt.Sprintf("Revoked enrollment token '%s'", deleted.Name),
		ResourceType:  new("enrollment_token"),
		ResourceID:    new(deleted.ID),
		ResourceName:  new(deleted.Name),
		UserID:        new(actor.ID),
		Username:      new(actor.Username),
		EnvironmentID: deleted.EnvironmentID,
	}); eventErr != nil {
		slog.WarnContext(ctx, "Failed to record enrollment token event", "tokenId", deleted.ID, "error", eventErr)
	}
	return nil
}

func (s *EnvironmentService) RevealEnrollmentToken(ctx context.Context, p RevealEnrollmentTokenParams) (*types.EnrollmentTokenSecret, error) {
	token, err := s.db.GetEnrollmentToken(ctx, p.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errEnrollmentTokenNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to load enrollment token: %w", err)
	}
	secret, err := crypto.Decrypt(token.TokenEncrypted)
	if err != nil {
		return nil, fmt.Errorf("failed to decrypt enrollment token: %w", err)
	}
	if token.EnvironmentID != nil && !p.Permissions.Allows(authz.PermEnvironmentsPair, *token.EnvironmentID) {
		return nil, ErrEnrollmentTokenRevealForbidden
	}
	if _, eventErr := s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
		Type:          eventInternal.EventTypeEnrollmentTokenReveal,
		Severity:      eventInternal.EventSeverityInfo,
		Title:         "Enrollment token revealed",
		Description:   fmt.Sprintf("Revealed enrollment token '%s'", token.Name),
		ResourceType:  new("enrollment_token"),
		ResourceID:    new(token.ID),
		ResourceName:  new(token.Name),
		UserID:        new(p.Actor.ID),
		Username:      new(p.Actor.Username),
		EnvironmentID: token.EnvironmentID,
	}); eventErr != nil {
		slog.WarnContext(ctx, "Failed to record enrollment token event", "tokenId", token.ID, "error", eventErr)
	}
	return &types.EnrollmentTokenSecret{Token: secret}, nil
}

func (s *EnvironmentService) MintDeploymentSnippets(ctx context.Context, envID string, agentMTLS *agent.MTLS) (*DeploymentSnippets, error) {
	if envID == LocalEnvironmentID {
		return nil, ErrLocalEnvironmentTunnel
	}
	env, err := s.GetEnvironmentByID(ctx, envID)
	if err != nil {
		return nil, err
	}

	created, err := s.mintEnrollmentToken(ctx, mintEnrollmentTokenParams{
		EnvironmentID: &env.ID,
		MaxUses:       new(1),
		Name:          env.Name,
	})
	if err != nil {
		return nil, err
	}

	generated, err := s.GenerateAgentDeploymentSnippets(ctx, AgentDeploymentSnippetsParams{
		EnvironmentID: env.ID,
		ManagerURL:    cmp.Or(s.config.AgentURL, agentMTLS.AppURL),
		Token:         created.Token,
		MTLS:          agentMTLS,
	})
	if err != nil {
		return nil, err
	}
	return &DeploymentSnippets{
		MTLS:            generated.MTLS,
		DockerRun:       generated.DockerRun,
		DockerCompose:   generated.DockerCompose,
		InstallCommand:  generated.InstallCommand,
		EnrollmentToken: created.Token,
	}, nil
}

func (s *EnvironmentService) ResolveEnrollmentToken(ctx context.Context, secret string) (types.EnrollmentToken, error) {
	token, err := s.db.GetEnrollmentTokenByHash(ctx, kit.SHA256Hex(strings.TrimSpace(secret)))
	if errors.Is(err, sql.ErrNoRows) {
		return types.EnrollmentToken{}, errInvalidEnrollmentToken
	}
	if err != nil {
		return types.EnrollmentToken{}, fmt.Errorf("failed to resolve enrollment token: %w", err)
	}
	return types.EnrollmentToken{
		CreatedAt:     token.CreatedAt,
		LastUsedAt:    token.LastUsedAt,
		EnvironmentID: token.EnvironmentID,
		MaxUses:       token.MaxUses,
		ID:            token.ID,
		Name:          token.Name,
		UseCount:      token.UseCount,
	}, nil
}

func (s *EnvironmentService) ConsumeEnrollmentToken(ctx context.Context, id string) error {
	consumed, err := s.db.ConsumeEnrollmentToken(ctx, database.ConsumeEnrollmentTokenParams{ //exhaustruct:enforce
		ID:  id,
		Now: new(time.Now().UTC()),
	})
	if err != nil {
		return fmt.Errorf("failed to consume enrollment token: %w", err)
	}
	if consumed == 0 {
		return errInvalidEnrollmentToken
	}
	return nil
}

func (s *EnvironmentService) RefundEnrollmentToken(ctx context.Context, id string) error {
	if err := s.db.RefundEnrollmentToken(ctx, database.RefundEnrollmentTokenParams{ //exhaustruct:enforce
		ID:        id,
		UpdatedAt: new(time.Now().UTC()),
	}); err != nil {
		return fmt.Errorf("failed to refund enrollment token: %w", err)
	}
	return nil
}
