//go:build playwright

package federated

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"uuid"

	"gorm.io/gorm"

	"getarcane.dev/arcane/v3/internal/database"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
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
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		serviceUser := database.User{
			ID:               uuid.New().String(),
			Username:         "svc_federated_e2e_" + strings.ReplaceAll(uuid.New().String(), "-", ""),
			CreatedAt:        time.Now(),
			IsServiceAccount: true,
			TimeFormat:       types.TimeFormatAuto,
		}
		if err := tx.Create(&serviceUser).Error; err != nil {
			return fmt.Errorf("failed to create federated e2e user: %w", err)
		}

		credential := FederatedCredential{
			Name:            "Playwright Federated Credential",
			Enabled:         true,
			IssuerURL:       strings.TrimRight(strings.TrimSpace(issuerURL), "/"),
			Audiences:       database.StringSlice(audiences),
			SubjectClaim:    "sub",
			SubjectMatch:    strings.TrimSpace(subject),
			MatchType:       FederatedCredentialMatchExact,
			RoleID:          strings.TrimSpace(roleID),
			IdentityUserID:  serviceUser.ID,
			TokenTTLSeconds: tokenTTLSeconds,
		}
		if err := tx.Create(&credential).Error; err != nil {
			return fmt.Errorf("failed to create federated e2e credential: %w", err)
		}

		assignment := database.UserRoleAssignment{
			ID:     uuid.New().String(),
			UserID: serviceUser.ID,
			RoleID: credential.RoleID,
			Source: roleInternal.RoleAssignmentSourceManual,
		}
		if err := tx.Create(&assignment).Error; err != nil {
			return fmt.Errorf("failed to create federated e2e role assignment: %w", err)
		}

		credentialID = credential.ID
		return nil
	})
	if err != nil {
		return "", err
	}
	return credentialID, nil
}
