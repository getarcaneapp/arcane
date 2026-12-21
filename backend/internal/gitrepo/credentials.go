package gitrepo

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	kit "kit.getarcane.app"
	"kit.getarcane.app/normalization"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/pkg/gitutil"
	"getarcane.dev/arcane/v3/pkg/sqlite"
	"getarcane.dev/types/v3"
)

func (s *GitRepositoryService) syncCredentials(ctx context.Context, request types.GitRepositorySyncRequest) error {
	repositoryIDs := make([]string, len(request.Repositories))
	for i, repo := range request.Repositories {
		repositoryIDs[i] = repo.ID
		if repo.CredentialID == nil {
			continue
		}
		input, ok := request.Credentials[*repo.CredentialID]
		if !ok || repo.AuthType != input.AuthType || repo.Token != "" || repo.SSHKey != "" || repo.SSHHostKeyVerification == "skip" && input.AuthType == "ssh" {
			return credentialError("credentialId", "invalid credential binding")
		}
		if err := (git.AuthConfig{AuthType: input.AuthType, CredentialHost: input.Host}).ValidateTarget(repo.URL); err != nil {
			return err
		}
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Omitted repositories still used by local syncs must keep their credentials.
		retained := tx.Model(&GitRepository{}).Select("credential_id").
			Where("credential_id IS NOT NULL AND id IN (?)", tx.Table("gitops_syncs").Select("repository_id"))
		if len(repositoryIDs) > 0 {
			retained = retained.Where("id NOT IN ?", repositoryIDs)
		}
		// Remove obsolete credentials first so replacements can reuse their names.
		obsolete := tx.Model(&GitCredential{}).Where("managed = ? AND id NOT IN (?)", true, retained)
		if len(request.Credentials) > 0 {
			obsolete = obsolete.Where("id NOT IN ?", slices.Collect(maps.Keys(request.Credentials)))
		}
		var obsoleteIDs []string
		if err := obsolete.Pluck("id", &obsoleteIDs).Error; err != nil {
			return fmt.Errorf("failed to list obsolete git credentials: %w", err)
		}
		if len(obsoleteIDs) > 0 {
			if err := tx.Model(&GitRepository{}).Where("credential_id IN ?", obsoleteIDs).Update("credential_id", nil).Error; err != nil {
				return fmt.Errorf("failed to unlink obsolete git credentials: %w", err)
			}
			if err := tx.Where("id IN ?", obsoleteIDs).Delete(&GitCredential{}).Error; err != nil {
				return fmt.Errorf("failed to delete obsolete git credentials: %w", err)
			}
		}
		for id, input := range request.Credentials {
			secret, err := encryptCredential(input)
			if err != nil {
				return err
			}
			credential := GitCredential{
				ID:       id,
				Name:     input.Name,
				Host:     input.Host,
				AuthType: input.AuthType,
				Secret:   secret,
				Managed:  true,
			}
			result := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "id"}},
				DoUpdates: clause.AssignmentColumns([]string{"name", "secret", "updated_at"}),
				Where: clause.Where{Exprs: []clause.Expression{
					gorm.Expr("git_credentials.managed = ? AND git_credentials.host = ? AND git_credentials.auth_type = ?", true, input.Host, input.AuthType),
				}},
			}).Create(&credential)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				return credentialError("credentialId", "conflicting credential")
			}
		}
		return nil
	})
}

func (s *GitRepositoryService) credentialQuery(ctx context.Context) *gorm.DB {
	return s.db.WithContext(ctx).Model(&GitCredential{}).Select(`id, name, host, auth_type, updated_at,
		(SELECT COUNT(*) FROM git_repositories WHERE credential_id = git_credentials.id) AS repository_count`)
}

func (s *GitRepositoryService) ListCredentials(ctx context.Context) ([]types.GitCredential, error) {
	var credentials []types.GitCredential
	if err := s.credentialQuery(ctx).Order("name").Find(&credentials).Error; err != nil {
		return nil, fmt.Errorf("failed to list git credentials: %w", err)
	}
	return credentials, nil
}

func (s *GitRepositoryService) CredentialPublicKey(ctx context.Context, id string) (string, error) {
	credential, err := sqlite.FirstWhere[GitCredential](ctx, s.db.DB, common.Classify(common.ErrNotFound, errors.New("SSH credential not found")), "id = ? AND auth_type = ?", id, "ssh")
	if err != nil {
		return "", err
	}
	// Key by the stored ciphertext so rotation and agent sync invalidate prior exports.
	cacheKey := credential.Host + ":" + kit.SHA256Hex(credential.Secret)
	key, _, err := s.publicKeys.GetOrLoad(cacheKey, func(string) (string, bool, error) {
		input, decryptErr := credential.Decrypt()
		if decryptErr != nil {
			return "", false, decryptErr
		}
		signer, signErr := (git.AuthConfig{SSHKey: input.SSHKey, SSHKeyPassphrase: input.SSHKeyPassphrase}).SSHSigner()
		if signErr != nil {
			return "", false, errors.New("failed to read stored SSH key")
		}
		return string(ssh.MarshalAuthorizedKey(signer.PublicKey())), true, nil
	})
	return key, err
}

func (c GitCredential) Decrypt() (types.GitCredentialInput, error) {
	plain, err := crypto.Decrypt(c.Secret)
	if err != nil {
		return types.GitCredentialInput{}, fmt.Errorf("failed to decrypt git credential: %w", err)
	}
	var input types.GitCredentialInput
	if err = json.Unmarshal([]byte(plain), &input); err != nil {
		return types.GitCredentialInput{}, errors.New("invalid encrypted git credential")
	}
	if input.Host != c.Host || input.AuthType != c.AuthType {
		return types.GitCredentialInput{}, errors.New("git credential target mismatch")
	}
	return input, nil
}

func credentialError(field, message string) error {
	return common.Classify(common.ErrValidation, &types.FieldError{Field: field, Err: errors.New(message)})
}

func encryptCredential(input types.GitCredentialInput) (string, error) {
	if input.Name == "" {
		return "", credentialError("name", "credential name is required")
	}
	u, err := url.Parse("https://" + input.Host)
	if err != nil || u.Host != input.Host || u.Hostname() == "" || strings.ContainsAny(input.Host, "*%") || strings.HasSuffix(input.Host, ":") {
		return "", credentialError("host", "enter an exact hostname with optional port, without a scheme or path")
	}
	if port := u.Port(); port != "" {
		if n, parseErr := strconv.ParseUint(port, 10, 16); parseErr != nil || n == 0 {
			return "", credentialError("host", "invalid port")
		}
	}
	switch input.AuthType {
	case "http":
		if input.Token == "" || input.SSHKey != "" || input.SSHKeyPassphrase != "" {
			return "", credentialError("token", "HTTPS credentials require a token and cannot include an SSH key or passphrase")
		}
	case "ssh":
		if input.Username != "" || input.Token != "" {
			return "", credentialError("sshKey", "SSH credentials cannot include an HTTPS username or token")
		}
		if _, keyErr := (git.AuthConfig{SSHKey: input.SSHKey, SSHKeyPassphrase: input.SSHKeyPassphrase}).SSHSigner(); keyErr != nil {
			return "", credentialError("sshKey", "invalid SSH private key or passphrase")
		}
	default:
		return "", credentialError("authType", "choose HTTPS or SSH authentication")
	}
	plain, err := json.Marshal(input)
	if err != nil {
		return "", errors.New("invalid git credential")
	}
	return crypto.Encrypt(string(plain))
}

func (s *GitRepositoryService) SaveCredential(ctx context.Context, id string, input types.GitCredentialInput, submitted map[string]bool) (*types.GitCredential, error) {
	if err := normalization.Normalize(&input); err != nil {
		return nil, err
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if id != "" {
			current, loadErr := sqlite.FirstWhere[GitCredential](
				ctx,
				tx.Clauses(clause.Locking{Strength: "UPDATE"}),
				common.Classify(common.ErrNotFound, errors.New("git credential not found")),
				"id = ? AND managed = ?",
				id,
				false,
			)
			if loadErr != nil {
				return loadErr
			}
			if submitted["host"] && !strings.EqualFold(input.Host, current.Host) || submitted["authType"] && input.AuthType != current.AuthType {
				return credentialError("host", "create another credential to change host or protocol")
			}
			stored, decryptErr := current.Decrypt()
			if decryptErr != nil {
				return decryptErr
			}
			input = types.GitCredentialInput{ //exhaustruct:enforce
				Host: stored.Host, AuthType: stored.AuthType,
				Name:             kit.Ternary(submitted["name"], input.Name, stored.Name),
				Username:         kit.Ternary(submitted["username"], input.Username, stored.Username),
				Token:            kit.Ternary(submitted["token"], input.Token, stored.Token),
				SSHKey:           kit.Ternary(submitted["sshKey"], input.SSHKey, stored.SSHKey),
				SSHKeyPassphrase: kit.Ternary(submitted["sshKeyPassphrase"], input.SSHKeyPassphrase, stored.SSHKeyPassphrase),
			}
		}
		secret, encryptErr := encryptCredential(input)
		if encryptErr != nil {
			return encryptErr
		}
		if id != "" {
			return tx.Model(&GitCredential{}).Where("id = ?", id).Updates(map[string]any{"name": input.Name, "secret": secret}).Error
		}
		credential := GitCredential{Name: input.Name, Host: input.Host, AuthType: input.AuthType, Secret: secret}
		if createErr := tx.Create(&credential).Error; createErr != nil {
			return createErr
		}
		id = credential.ID
		return nil
	})
	if err != nil {
		if database.IsDuplicateKeyError(s.db.DB, err) {
			return nil, common.Classify(common.ErrConflict, errors.New("git credential name already exists"))
		}
		return nil, err
	}
	return sqlite.FirstWhere[types.GitCredential](ctx, s.credentialQuery(ctx), common.Classify(common.ErrNotFound, errors.New("git credential not found")), "id = ?", id)
}

func (s *GitRepositoryService) DeleteCredential(ctx context.Context, id string) error {
	result := s.db.WithContext(ctx).Where("id = ? AND managed = ? AND NOT EXISTS (SELECT 1 FROM git_repositories WHERE credential_id = ?)", id, false, id).Delete(&GitCredential{})
	if database.IsForeignKeyError(s.db.DB, result.Error) {
		return common.Classify(common.ErrConflict, errors.New("git credential is still used by repositories"))
	}
	if result.Error != nil {
		return fmt.Errorf("failed to delete git credential: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		if _, err := sqlite.FirstWhere[GitCredential](ctx, s.db.Select("id"), common.Classify(common.ErrNotFound, errors.New("git credential not found")), "id = ?", id); err != nil {
			return err
		}
		return common.Classify(common.ErrConflict, errors.New("git credential is managed or still used by repositories"))
	}
	return nil
}

func (c GitCredential) validateBinding(req types.GitRepository) error {
	if req.Token != "" || req.Username != "" || req.SSHKey != "" {
		return credentialError("credentialId", "choose a saved credential or inline authentication, not both")
	}
	if req.AuthType != "" && req.AuthType != c.AuthType {
		return credentialError("authType", "authentication type must match the saved credential")
	}
	if c.AuthType == "ssh" && req.SSHHostKeyVerification == "skip" {
		return credentialError("sshHostKeyVerification", "saved SSH credentials require host key verification")
	}
	return nil
}

func (s *GitRepositoryService) repositoryCredential(ctx context.Context, id, rawURL string) (*GitCredential, error) {
	credential, err := sqlite.FirstWhere[GitCredential](ctx, s.db.DB, credentialError("credentialId", "git credential not found"), "id = ?", id)
	if err != nil {
		return nil, err
	}
	auth := git.AuthConfig{AuthType: credential.AuthType, CredentialHost: credential.Host}
	if err = auth.ValidateTarget(rawURL); err != nil {
		return nil, credentialError("url", err.Error())
	}
	return credential, nil
}
