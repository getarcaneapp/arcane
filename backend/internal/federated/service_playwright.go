//go:build playwright

package federated

import (
	"context"
	"errors"
	"strings"
	"uuid"

	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/types/v3"
)

func (s *FederatedCredentialService) CreatePlaywrightCredential(ctx context.Context, issuerURL string, audiences []string, subject, roleID string, tokenTTLSeconds int) (string, error) {
	if strings.TrimSpace(issuerURL) == "" || strings.TrimSpace(subject) == "" || strings.TrimSpace(roleID) == "" || len(audiences) == 0 {
		return "", errors.New("issuerUrl, subject, roleId, and audiences are required")
	}
	if tokenTTLSeconds <= 0 {
		tokenTTLSeconds = 600
	}

	var credentialID string
	err := s.db.InTx(ctx, func(tx *database.Queries) (err error) {
		credentialID, err = createWithServiceUser(ctx, tx, "svc_federated_e2e_"+strings.ReplaceAll(uuid.New().String(), "-", ""), nil, types.FederatedCredential{
			Name:            "Playwright Federated Credential",
			Enabled:         true,
			IssuerURL:       strings.TrimRight(strings.TrimSpace(issuerURL), "/"),
			Audiences:       audiences,
			SubjectClaim:    defaultFederatedSubjectClaim,
			SubjectMatch:    strings.TrimSpace(subject),
			MatchType:       types.FederatedMatchTypeExact,
			RoleID:          strings.TrimSpace(roleID),
			TokenTTLSeconds: tokenTTLSeconds,
		})
		return err
	})
	if err != nil {
		return "", err
	}
	return credentialID, nil
}
