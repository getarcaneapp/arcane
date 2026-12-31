package gitrepo

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
	"uuid"

	"golang.org/x/crypto/ssh"

	kit "kit.getarcane.app"
	"kit.getarcane.app/normalization"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/pkg/gitutil"
	"getarcane.dev/types/v3"
)

type (
	credentialSync struct {
		changed     []database.SaveGitCredentialParams
		takenNames  []string
		obsoleteIDs []string
	}
)

func (s *GitRepositoryService) planCredentialSync(ctx context.Context, request types.GitRepositorySyncRequest) (credentialSync, error) {
	for _, repo := range request.Repositories {
		if repo.CredentialID == nil {
			continue
		}
		input, ok := request.Credentials[*repo.CredentialID]
		if !ok || repo.AuthType != input.AuthType || repo.Token != "" || repo.SSHKey != "" || repo.SSHHostKeyVerification == "skip" && input.AuthType == "ssh" {
			return credentialSync{}, credentialError("credentialId", "invalid credential binding")
		}
		if err := (git.AuthConfig{AuthType: input.AuthType, CredentialHost: input.Host}).ValidateTarget(repo.URL); err != nil {
			return credentialSync{}, err
		}
	}
	credentials, err := s.db.ListAllGitCredentials(ctx)
	if err != nil {
		return credentialSync{}, fmt.Errorf("failed to list git credentials: %w", err)
	}
	var plan credentialSync
	existing := make(map[string]database.GitCredential, len(credentials))
	nameOwners := make(map[string]string, len(credentials))
	for _, credential := range credentials {
		existing[credential.ID] = credential
		nameOwners[credential.Name] = credential.ID
		if _, synced := request.Credentials[credential.ID]; !synced && credential.Managed {
			plan.obsoleteIDs = append(plan.obsoleteIDs, credential.ID)
		}
	}
	for id, input := range request.Credentials {
		current := existing[id]
		if current.Managed && current.Name == input.Name {
			if stored, decryptErr := DecryptCredential(current); decryptErr == nil && stored == input {
				continue
			}
		}
		secret, encryptErr := encryptCredential(input)
		if encryptErr != nil {
			return credentialSync{}, encryptErr
		}
		if owner, taken := nameOwners[input.Name]; taken && owner != id {
			plan.takenNames = append(plan.takenNames, input.Name)
		}
		plan.changed = append(plan.changed, database.SaveGitCredentialParams{ //exhaustruct:enforce
			ID:        id,
			Name:      input.Name,
			Host:      input.Host,
			AuthType:  input.AuthType,
			Secret:    secret,
			Managed:   true,
			CreatedAt: time.Now(),
			UpdatedAt: new(time.Now().UTC()),
		})
	}
	return plan, nil
}

func (p credentialSync) save(ctx context.Context, tx *database.Queries) error {
	if len(p.takenNames) > 0 {
		if err := tx.ReleaseGitCredentialNames(ctx, p.takenNames); err != nil {
			return fmt.Errorf("failed to release git credential names: %w", err)
		}
	}
	for _, credential := range p.changed {
		saved, err := tx.SaveGitCredential(ctx, credential)
		if err != nil {
			return fmt.Errorf("failed to save git credential %s: %w", credential.ID, err)
		}
		if saved == 0 {
			return credentialError("credentialId", "conflicting credential")
		}
	}
	return nil
}

func (s *GitRepositoryService) ListCredentials(ctx context.Context, id *string) ([]types.GitCredential, error) {
	rows, err := s.db.ListGitCredentials(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("failed to list git credentials: %w", err)
	}
	credentials := make([]types.GitCredential, len(rows))
	for i, row := range rows {
		credentials[i] = types.GitCredential{ //exhaustruct:enforce
			ID:              row.ID,
			Name:            row.Name,
			Host:            row.Host,
			AuthType:        row.AuthType,
			UpdatedAt:       kit.FromPtr(row.UpdatedAt),
			RepositoryCount: row.RepositoryCount,
		}
	}
	return credentials, nil
}

func (s *GitRepositoryService) CredentialPublicKey(ctx context.Context, id string) (string, error) {
	credential, err := s.db.GetGitCredential(ctx, id)
	if errors.Is(err, sql.ErrNoRows) || err == nil && credential.AuthType != "ssh" {
		return "", common.Classify(common.ErrNotFound, errors.New("SSH credential not found"))
	}
	if err != nil {
		return "", fmt.Errorf("failed to get git credential: %w", err)
	}
	// Key by the stored ciphertext so rotation and agent sync invalidate prior exports.
	cacheKey := credential.Host + ":" + kit.SHA256Hex(credential.Secret)
	key, _, err := s.publicKeys.GetOrLoad(cacheKey, func(string) (string, bool, error) {
		input, decryptErr := DecryptCredential(credential)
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

func DecryptCredential(c database.GitCredential) (types.GitCredentialInput, error) {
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
	err := normalization.Normalize(&input)
	if err != nil {
		return nil, err
	}
	if id == "" {
		id, err = s.createCredential(ctx, input)
	} else {
		err = s.updateCredential(ctx, id, input, submitted)
	}
	if err != nil {
		if database.IsDuplicateKeyError(s.db.DB, err) {
			return nil, common.Classify(common.ErrConflict, errors.New("git credential name already exists"))
		}
		return nil, err
	}
	credentials, err := s.ListCredentials(ctx, &id)
	if err != nil {
		return nil, err
	}
	if len(credentials) == 0 {
		return nil, common.Classify(common.ErrNotFound, errors.New("git credential not found"))
	}
	return &credentials[0], nil
}

func (s *GitRepositoryService) createCredential(ctx context.Context, input types.GitCredentialInput) (string, error) {
	secret, err := encryptCredential(input)
	if err != nil {
		return "", err
	}
	id := uuid.New().String()
	_, err = s.db.SaveGitCredential(ctx, database.SaveGitCredentialParams{ //exhaustruct:enforce
		ID:        id,
		Name:      input.Name,
		Host:      input.Host,
		AuthType:  input.AuthType,
		Secret:    secret,
		Managed:   false,
		CreatedAt: time.Now(),
		UpdatedAt: new(time.Now().UTC()),
	})
	return id, err
}

func (s *GitRepositoryService) updateCredential(ctx context.Context, id string, input types.GitCredentialInput, submitted map[string]bool) error {
	return s.db.InTx(ctx, func(tx *database.Queries) error {
		current, err := tx.GetGitCredentialForUpdate(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return common.Classify(common.ErrNotFound, errors.New("git credential not found"))
		}
		if err != nil {
			return fmt.Errorf("failed to get git credential: %w", err)
		}
		if submitted["host"] && !strings.EqualFold(input.Host, current.Host) || submitted["authType"] && input.AuthType != current.AuthType {
			return credentialError("host", "create another credential to change host or protocol")
		}
		stored, err := DecryptCredential(current)
		if err != nil {
			return err
		}
		merged := types.GitCredentialInput{ //exhaustruct:enforce
			Host:             stored.Host,
			AuthType:         stored.AuthType,
			Name:             kit.Ternary(submitted["name"], input.Name, stored.Name),
			Username:         kit.Ternary(submitted["username"], input.Username, stored.Username),
			Token:            kit.Ternary(submitted["token"], input.Token, stored.Token),
			SSHKey:           kit.Ternary(submitted["sshKey"], input.SSHKey, stored.SSHKey),
			SSHKeyPassphrase: kit.Ternary(submitted["sshKeyPassphrase"], input.SSHKeyPassphrase, stored.SSHKeyPassphrase),
		}
		secret, err := encryptCredential(merged)
		if err != nil {
			return err
		}
		_, err = tx.SaveGitCredential(ctx, database.SaveGitCredentialParams{ //exhaustruct:enforce
			ID:        id,
			Name:      merged.Name,
			Host:      current.Host,
			AuthType:  current.AuthType,
			Secret:    secret,
			Managed:   current.Managed,
			CreatedAt: current.CreatedAt,
			UpdatedAt: new(time.Now().UTC()),
		})
		return err
	})
}

func (s *GitRepositoryService) DeleteCredential(ctx context.Context, id string) error {
	deleted, err := s.db.DeleteGitCredential(ctx, id)
	if database.IsForeignKeyError(s.db.DB, err) {
		return common.Classify(common.ErrConflict, errors.New("git credential is still used by repositories"))
	}
	if err != nil {
		return fmt.Errorf("failed to delete git credential: %w", err)
	}
	if deleted > 0 {
		return nil
	}
	if _, err = s.db.GetGitCredential(ctx, id); errors.Is(err, sql.ErrNoRows) {
		return common.Classify(common.ErrNotFound, errors.New("git credential not found"))
	}
	if err != nil {
		return fmt.Errorf("failed to get git credential: %w", err)
	}
	return common.Classify(common.ErrConflict, errors.New("git credential is managed or still used by repositories"))
}

func validateBinding(c database.GitCredential, req types.GitRepository) error {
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

func repositoryCredential(ctx context.Context, queries *database.Queries, id, rawURL string) (database.GitCredential, error) {
	credential, err := queries.GetGitCredential(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return database.GitCredential{}, credentialError("credentialId", "git credential not found")
	}
	if err != nil {
		return database.GitCredential{}, fmt.Errorf("failed to get git credential: %w", err)
	}
	auth := git.AuthConfig{AuthType: credential.AuthType, CredentialHost: credential.Host}
	if err = auth.ValidateTarget(rawURL); err != nil {
		return database.GitCredential{}, credentialError("url", err.Error())
	}
	return credential, nil
}
