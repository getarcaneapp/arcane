package federated

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	kit "kit.getarcane.app"
	"kit.getarcane.app/normalization"

	authInternal "getarcane.dev/arcane/v3/internal/auth"
	"getarcane.dev/arcane/v3/internal/common"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/types/v3"
)

func normalizeFederatedCredential(req types.FederatedCredential) (types.FederatedCredential, error) {
	if err := normalization.Normalize(&req); err != nil {
		return req, common.Classify(common.ErrFederatedCredentialInvalid, err)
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

func (s *FederatedCredentialService) validateRoleGrant(ctx context.Context, callerPerms *authz.PermissionSet, roleID string, environmentID *string) error {
	if err := s.roleService.ValidateRoleAssignmentAgainstCaller(ctx, callerPerms, roleID, environmentID); err != nil {
		if errors.Is(err, common.ErrRolePermissionEscalation) {
			return common.Classify(common.ErrFederatedCredentialPermissionEscalation, fmt.Errorf("cannot map a federated credential to a role you do not hold: %w", err))
		}
		return common.Classify(common.ErrFederatedCredentialInvalid, fmt.Errorf("invalid federated credential: %w", err))
	}
	if environmentID == nil {
		return nil
	}
	return roleInternal.VerifyIDsExist(s.db.WithContext(ctx).Table("environments"), map[string]struct{}{*environmentID: {}}, "environment")
}

func toFederatedCredentialDTO(credential *FederatedCredential) types.FederatedCredential {
	if credential == nil {
		return types.FederatedCredential{}
	}
	return types.FederatedCredential{
		ID:              credential.ID,
		Name:            credential.Name,
		Description:     credential.Description,
		Enabled:         credential.Enabled,
		IssuerURL:       credential.IssuerURL,
		Audiences:       []string(credential.Audiences),
		SubjectClaim:    credential.SubjectClaim,
		SubjectMatch:    credential.SubjectMatch,
		MatchType:       credential.MatchType,
		RoleID:          credential.RoleID,
		EnvironmentID:   credential.EnvironmentID,
		IdentityUserID:  credential.IdentityUserID,
		TokenTTLSeconds: credential.TokenTTLSeconds,
		LastUsedAt:      credential.LastUsedAt,
		ExpiresAt:       credential.ExpiresAt,
		CreatedAt:       credential.CreatedAt,
		UpdatedAt:       credential.UpdatedAt,
		ServiceUsername: kit.FromPtr(credential.IdentityUser).Username,
		RoleName:        kit.FromPtr(credential.Role).Name,
		EnvironmentName: kit.FromPtr(credential.Environment).Name,
	}
}
