package federated

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"uuid"

	kit "kit.getarcane.app"
	"kit.getarcane.app/normalization"

	authInternal "getarcane.dev/arcane/v3/internal/auth"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/types/v3"
)

func normalizeFederatedCredential(req types.FederatedCredential) (types.FederatedCredential, error) {
	if err := normalization.Normalize(&req); err != nil {
		return req, common.Classify(common.ErrFederatedCredentialInvalid, err)
	}
	if req.ExpiresAt != nil {
		req.ExpiresAt = new(req.ExpiresAt.UTC())
	}
	normalized := types.FederatedCredential{
		Name:         req.Name,
		Description:  req.Description,
		Enabled:      req.Enabled,
		IssuerURL:    strings.TrimRight(strings.TrimSpace(req.IssuerURL), "/"),
		Audiences:    kit.Unique(kit.TrimNonEmpty(req.Audiences)),
		SubjectClaim: cmp.Or(strings.TrimSpace(req.SubjectClaim), defaultFederatedSubjectClaim),
		SubjectMatch: strings.TrimSpace(req.SubjectMatch),
		MatchType: kit.Ternary(
			strings.EqualFold(strings.TrimSpace(req.MatchType), types.FederatedMatchTypeGlob),
			types.FederatedMatchTypeGlob,
			types.FederatedMatchTypeExact,
		),
		RoleID:          strings.TrimSpace(req.RoleID),
		EnvironmentID:   kit.NonZeroPtr(strings.TrimSpace(kit.FromPtr(req.EnvironmentID))),
		TokenTTLSeconds: authInternal.ClampFederatedTokenTTLSeconds(req.TokenTTLSeconds),
		ExpiresAt:       req.ExpiresAt,
	}
	if normalized.Name == "" || normalized.SubjectMatch == "" || normalized.RoleID == "" || len(normalized.Audiences) == 0 {
		return normalized, common.Classify(common.ErrFederatedCredentialInvalid, errors.New("invalid federated credential"))
	}
	if err := validateIssuerURL(normalized.IssuerURL); err != nil {
		return normalized, err
	}
	if err := validateSubjectMatch(normalized.MatchType, normalized.SubjectMatch); err != nil {
		return normalized, err
	}
	return normalized, nil
}

func validateIssuerURL(rawURL string) error {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed == nil || parsed.Host == "" || parsed.Scheme != "https" {
		return common.Classify(common.ErrFederatedCredentialInvalid, errors.New("invalid federated credential: issuerUrl must be an HTTPS URL"))
	}
	return nil
}

func validateSubjectMatch(matchType, subjectMatch string) error {
	if strings.TrimSpace(subjectMatch) == "" || strings.EqualFold(strings.TrimSpace(matchType), types.FederatedMatchTypeGlob) && strings.TrimSpace(subjectMatch) == "*" {
		return common.Classify(common.ErrFederatedCredentialInvalid, errors.New("invalid federated credential"))
	}
	return nil
}

func (s *FederatedCredentialService) validateRoleGrant(ctx context.Context, tx *database.Queries, callerPerms *authz.PermissionSet, roleID string, environmentID *string) error {
	err := s.roleService.ValidateRoleAssignmentAgainstCaller(ctx, tx, callerPerms, roleID, environmentID)
	if errors.Is(err, common.ErrRolePermissionEscalation) {
		return common.Classify(common.ErrFederatedCredentialPermissionEscalation, fmt.Errorf("cannot map a federated credential to a role you do not hold: %w", err))
	}
	if err != nil {
		return common.Classify(common.ErrFederatedCredentialInvalid, fmt.Errorf("invalid federated credential: %w", err))
	}
	if environmentID == nil {
		return nil
	}
	return roleInternal.VerifyIDsExist(ctx, tx.FindEnvironmentIDs, map[string]struct{}{*environmentID: {}}, "environment")
}

func createWithServiceUser(ctx context.Context, tx *database.Queries, username string, displayName *string, credential types.FederatedCredential) (string, error) {
	now := time.Now().UTC()
	userID := uuid.New().String()
	if err := tx.CreateUser(ctx, database.CreateUserParams{
		ID:               userID,
		Username:         username,
		DisplayName:      displayName,
		CreatedAt:        now,
		UpdatedAt:        &now,
		IsServiceAccount: true,
		TimeFormat:       types.TimeFormatAuto,
	}); err != nil {
		return "", fmt.Errorf("failed to create federated service user: %w", err)
	}

	credentialID := uuid.New().String()
	//exhaustruct:enforce
	if err := tx.SaveFederatedCredential(ctx, database.SaveFederatedCredentialParams{
		ID:              credentialID,
		Name:            credential.Name,
		Description:     credential.Description,
		Enabled:         credential.Enabled,
		IssuerURL:       credential.IssuerURL,
		Audiences:       credential.Audiences,
		SubjectClaim:    credential.SubjectClaim,
		SubjectMatch:    credential.SubjectMatch,
		MatchType:       credential.MatchType,
		RoleID:          credential.RoleID,
		EnvironmentID:   credential.EnvironmentID,
		IdentityUserID:  userID,
		TokenTTLSeconds: credential.TokenTTLSeconds,
		LastUsedAt:      nil,
		ExpiresAt:       credential.ExpiresAt,
		CreatedAt:       now,
		UpdatedAt:       &now,
	}); err != nil {
		return "", fmt.Errorf("failed to create federated credential: %w", err)
	}

	//exhaustruct:enforce
	if err := tx.CreateUserAssignment(ctx, database.CreateUserAssignmentParams{
		ID:            uuid.New().String(),
		UserID:        userID,
		RoleID:        credential.RoleID,
		EnvironmentID: credential.EnvironmentID,
		Source:        roleInternal.RoleAssignmentSourceManual,
		CreatedAt:     now,
		UpdatedAt:     &now,
		ResourceType:  nil,
		ResourceID:    nil,
	}); err != nil {
		return "", fmt.Errorf("failed to create federated role assignment: %w", err)
	}
	return credentialID, nil
}

func credentialLoadError(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return common.Classify(common.ErrFederatedCredentialNotFound, errors.New("federated credential not found"))
	}
	return fmt.Errorf("failed to load federated credential: %w", err)
}

func toFederatedCredentialDTO(row database.GetFederatedCredentialRow) types.FederatedCredential {
	credential := row.FederatedCredential
	//exhaustruct:enforce
	return types.FederatedCredential{
		CreatedAt:       credential.CreatedAt,
		Description:     credential.Description,
		EnvironmentID:   credential.EnvironmentID,
		LastUsedAt:      credential.LastUsedAt,
		ExpiresAt:       credential.ExpiresAt,
		UpdatedAt:       credential.UpdatedAt,
		ID:              credential.ID,
		Name:            credential.Name,
		IssuerURL:       credential.IssuerURL,
		SubjectClaim:    credential.SubjectClaim,
		SubjectMatch:    credential.SubjectMatch,
		MatchType:       credential.MatchType,
		RoleID:          credential.RoleID,
		IdentityUserID:  credential.IdentityUserID,
		ServiceUsername: row.ServiceUsername,
		RoleName:        row.RoleName,
		EnvironmentName: kit.FromPtr(row.EnvironmentName),
		Audiences:       credential.Audiences,
		TokenTTLSeconds: credential.TokenTTLSeconds,
		Enabled:         credential.Enabled,
	}
}
