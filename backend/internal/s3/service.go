package s3

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"gorm.io/gorm"

	kit "kit.getarcane.app"
	"kit.getarcane.app/normalization"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/s3"
	"getarcane.dev/arcane/v3/pkg/update"
	"getarcane.dev/types/v3"
)

type (
	S3DestinationService struct {
		db                     *database.DB
		checkRemoteReferences  func(ctx context.Context, destinationID string) error
		forgetRemoteReferences func(ctx context.Context, destinationID string) error
		// uploads holds one *sync.RWMutex per destination ID, read-held while a backup is uploaded to it, so the
		// destination is not removed under the upload.
		// shortcut: a removed destination's lock stays in the map, drop it on removal if destinations churn.
		uploads sync.Map
	}

	S3DestinationServiceParams struct {
		DB *database.DB
		// CheckRemoteReferences fails when a remote environment still uses the destination.
		CheckRemoteReferences func(ctx context.Context, destinationID string) error
		// ForgetRemoteReferences makes every remote environment drop its own records for the destination.
		ForgetRemoteReferences func(ctx context.Context, destinationID string) error
	}
)

var (
	ErrS3DestinationNotFound = common.Classify(common.ErrNotFound, errors.New("S3 destination not found"))
	ErrS3DestinationInUse    = errors.New("S3 destination is in use")
	errUploadRunning         = fmt.Errorf("%w: wait for the running backup upload to finish", ErrS3DestinationInUse)
	errS3SecretRequired      = errors.New("re-enter the secret access key when changing the endpoint, bucket, region, access key ID, SSL mode, or path style")
)

func NewS3DestinationService(p S3DestinationServiceParams) *S3DestinationService {
	return &S3DestinationService{
		db:                     p.DB,
		checkRemoteReferences:  p.CheckRemoteReferences,
		forgetRemoteReferences: p.ForgetRemoteReferences,
	}
}

// HoldForUpload keeps the destination from being removed until release; take it before resolving the destination.
func (s *S3DestinationService) HoldForUpload(id string) (release func()) {
	lock := s.uploadLock(id)
	lock.RLock()
	return lock.RUnlock
}

func (s *S3DestinationService) uploadLock(id string) *sync.RWMutex {
	lock, _ := s.uploads.LoadOrStore(strings.TrimSpace(id), &sync.RWMutex{})
	return lock.(*sync.RWMutex)
}

func destinationConfiguration(id string, input types.S3Destination) s3.Configuration {
	return s3.Configuration{
		ID:              id,
		Name:            input.Name,
		Endpoint:        input.Endpoint,
		Bucket:          input.Bucket,
		Region:          input.Region,
		AccessKeyID:     input.AccessKeyID,
		SecretAccessKey: input.SecretAccessKey,
		Prefix:          input.Prefix,
		UseSSL:          input.UseSSL,
		ForcePathStyle:  input.ForcePathStyle,
	}.Normalized()
}

func (s *S3DestinationService) ListS3Destinations(ctx context.Context, params pagination.QueryParams) ([]types.S3Destination, pagination.Response, error) {
	var destinations []S3Destination
	query := s.db.WithContext(ctx).Model(&S3Destination{})
	if term := strings.TrimSpace(params.Search); term != "" {
		pattern := "%" + term + "%"
		query = query.Where("name LIKE ? OR endpoint LIKE ? OR bucket LIKE ? OR region LIKE ? OR prefix LIKE ?", pattern, pattern, pattern, pattern, pattern)
	}
	response, err := pagination.PaginateAndSortDB(params, query, &destinations)
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("failed to list S3 destinations: %w", err)
	}
	result := make([]types.S3Destination, len(destinations))
	for i := range destinations {
		result[i] = destinations[i].ToDTO()
	}
	return result, response, nil
}

func (s *S3DestinationService) ListAllS3Destinations(ctx context.Context) ([]types.S3Destination, error) {
	var destinations []S3Destination
	if err := s.db.WithContext(ctx).Order("name ASC").Find(&destinations).Error; err != nil {
		return nil, fmt.Errorf("failed to list S3 destinations: %w", err)
	}
	result := make([]types.S3Destination, len(destinations))
	for i := range destinations {
		result[i] = destinations[i].ToDTO()
	}
	return result, nil
}

func (s *S3DestinationService) DestinationsByID(ctx context.Context) map[string]types.S3Destination {
	destinations, err := s.ListAllS3Destinations(ctx)
	if err != nil {
		slog.WarnContext(ctx, "could not list S3 destinations", "error", err)
		return nil
	}
	indexed := make(map[string]types.S3Destination, len(destinations))
	for _, destination := range destinations {
		indexed[destination.ID] = destination
	}
	return indexed
}

func (s *S3DestinationService) getS3DestinationModel(ctx context.Context, id string) (*S3Destination, error) {
	var destination S3Destination
	if err := s.db.WithContext(ctx).Where("id = ?", strings.TrimSpace(id)).First(&destination).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrS3DestinationNotFound
		}
		return nil, fmt.Errorf("failed to load S3 destination: %w", err)
	}
	return &destination, nil
}

func (s *S3DestinationService) GetS3Destination(ctx context.Context, id string) (*types.S3Destination, error) {
	destination, err := s.getS3DestinationModel(ctx, id)
	if err != nil {
		return nil, err
	}
	dto := destination.ToDTO()
	return &dto, nil
}

func (s *S3DestinationService) CreateS3Destination(ctx context.Context, input types.S3Destination) (*types.S3Destination, error) {
	if err := normalization.Normalize(&input); err != nil {
		return nil, err
	}
	configuration := destinationConfiguration("", input)
	if err := configuration.Validate(true); err != nil {
		return nil, err
	}
	encryptedSecret, err := crypto.Encrypt(configuration.SecretAccessKey)
	if err != nil {
		return nil, fmt.Errorf("failed to encrypt S3 secret access key: %w", err)
	}
	destination := &S3Destination{
		Name:            configuration.Name,
		Endpoint:        configuration.Endpoint,
		Bucket:          configuration.Bucket,
		Region:          configuration.Region,
		AccessKeyID:     configuration.AccessKeyID,
		SecretAccessKey: encryptedSecret,
		Prefix:          configuration.Prefix,
		UseSSL:          configuration.UseSSL,
		ForcePathStyle:  configuration.ForcePathStyle,
	}
	if createDestinationErr := s.db.WithContext(ctx).Create(destination).Error; createDestinationErr != nil {
		return nil, fmt.Errorf("failed to create S3 destination: %w", createDestinationErr)
	}
	dto := destination.ToDTO()
	return &dto, nil
}

func (s *S3DestinationService) MergeS3Destination(ctx context.Context, id string, patch types.S3Destination, submitted map[string]bool) (types.S3Destination, error) {
	destination, err := s.getS3DestinationModel(ctx, id)
	if err != nil {
		return types.S3Destination{}, err
	}
	return types.S3Destination{
		Name:            kit.Ternary(submitted["name"], patch.Name, destination.Name),
		Endpoint:        kit.Ternary(submitted["endpoint"], patch.Endpoint, destination.Endpoint),
		Bucket:          kit.Ternary(submitted["bucket"], patch.Bucket, destination.Bucket),
		Region:          kit.Ternary(submitted["region"], patch.Region, destination.Region),
		AccessKeyID:     kit.Ternary(submitted["accessKeyId"], patch.AccessKeyID, destination.AccessKeyID),
		SecretAccessKey: kit.Ternary(submitted["secretAccessKey"], patch.SecretAccessKey, ""),
		Prefix:          kit.Ternary(submitted["prefix"], patch.Prefix, destination.Prefix),
		UseSSL:          kit.Ternary(submitted["useSsl"], patch.UseSSL, destination.UseSSL),
		ForcePathStyle:  kit.Ternary(submitted["forcePathStyle"], patch.ForcePathStyle, destination.ForcePathStyle),
	}, nil
}

func (s *S3DestinationService) UpdateS3Destination(ctx context.Context, id string, input types.S3Destination) (*types.S3Destination, error) {
	if err := normalization.Normalize(&input); err != nil {
		return nil, err
	}
	configuration := destinationConfiguration("", input)
	if err := configuration.Validate(false); err != nil {
		return nil, err
	}
	destination, err := s.getS3DestinationModel(ctx, id)
	if err != nil {
		return nil, err
	}
	stored := s3.Configuration{
		ID:             destination.ID,
		Name:           destination.Name,
		Endpoint:       destination.Endpoint,
		Bucket:         destination.Bucket,
		Region:         destination.Region,
		AccessKeyID:    destination.AccessKeyID,
		Prefix:         destination.Prefix,
		UseSSL:         destination.UseSSL,
		ForcePathStyle: destination.ForcePathStyle,
	}.Normalized()
	if configuration.SecretAccessKey == "" && !s3.ConnectionFieldsEqual(stored, configuration) {
		return nil, errS3SecretRequired
	}
	locationChanged := stored.Endpoint != configuration.Endpoint || stored.Bucket != configuration.Bucket || stored.Region != configuration.Region || stored.Prefix != configuration.Prefix
	if locationChanged {
		if ensureUnusedErr := s.ensureUnused(ctx, id); ensureUnusedErr != nil {
			return nil, fmt.Errorf("the bucket, prefix, endpoint or region cannot change while backups use the destination: %w", ensureUnusedErr)
		}
	}
	encryptedSecret, err := func() (string, error) {
		if configuration.SecretAccessKey == "" {
			return destination.SecretAccessKey, nil
		}
		return crypto.Encrypt(configuration.SecretAccessKey)
	}()
	if err != nil {
		return nil, fmt.Errorf("failed to encrypt S3 secret access key: %w", err)
	}
	*destination = S3Destination{ //exhaustruct:enforce
		BaseModel:       destination.BaseModel,
		Name:            configuration.Name,
		Endpoint:        configuration.Endpoint,
		Bucket:          configuration.Bucket,
		Region:          configuration.Region,
		AccessKeyID:     configuration.AccessKeyID,
		SecretAccessKey: encryptedSecret,
		Prefix:          configuration.Prefix,
		UseSSL:          configuration.UseSSL,
		ForcePathStyle:  configuration.ForcePathStyle,
	}
	if updateDestinationErr := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if saveErr := tx.Save(destination).Error; saveErr != nil {
			return fmt.Errorf("failed to update S3 destination: %w", saveErr)
		}
		if locationChanged {
			return clearRepositoryStats(tx, destination.ID)
		}
		return nil
	}); updateDestinationErr != nil {
		return nil, updateDestinationErr
	}
	dto := destination.ToDTO()
	return &dto, nil
}

func (s *S3DestinationService) DeleteS3Destination(ctx context.Context, id string) error {
	destination, err := s.getS3DestinationModel(ctx, id)
	if err != nil {
		return err
	}
	uploads := s.uploadLock(id)
	if !uploads.TryLock() {
		return errUploadRunning
	}
	defer uploads.Unlock()
	if ensureUnusedErr := s.ensureUnused(ctx, id); ensureUnusedErr != nil {
		return ensureUnusedErr
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if clearErr := clearRepositoryStats(tx, destination.ID); clearErr != nil {
			return clearErr
		}
		if deleteDestinationErr := tx.Delete(destination).Error; deleteDestinationErr != nil {
			return fmt.Errorf("failed to delete S3 destination: %w", deleteDestinationErr)
		}
		return nil
	})
}

// ForgetS3Destination deletes a destination whose bucket is unreachable: remote copies are never contacted, and
// backup records here and on remote environments lose their reference to it (records with no local copy are removed).
func (s *S3DestinationService) ForgetS3Destination(ctx context.Context, id string) error {
	destination, err := s.getS3DestinationModel(ctx, id)
	if err != nil {
		return err
	}
	uploads := s.uploadLock(id)
	if !uploads.TryLock() {
		return errUploadRunning
	}
	defer uploads.Unlock()
	if ensureIdleErr := s.ensureIdle(s.db.WithContext(ctx), id); ensureIdleErr != nil {
		return ensureIdleErr
	}
	if forgetRemoteReferencesErr := s.forgetRemoteReferences(ctx, id); forgetRemoteReferencesErr != nil {
		return fmt.Errorf("%w: %s", ErrS3DestinationInUse, forgetRemoteReferencesErr.Error())
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Checked again with the cleanup, so a backup started meanwhile is not cleared mid-run.
		if ensureIdleErr := s.ensureIdle(tx, id); ensureIdleErr != nil {
			return ensureIdleErr
		}
		for _, table := range []string{"system_backup_runs", "volume_backups", "project_backups"} {
			if deleteErr := tx.Exec("DELETE FROM "+table+" WHERE s3_destination_id = ? AND remote_snapshot_id <> '' AND COALESCE(local_snapshot_id, '') = ''", id).Error; deleteErr != nil {
				return fmt.Errorf("failed to remove S3-only backup records: %w", deleteErr)
			}
			clearReferences := "UPDATE " + table + " SET remote_snapshot_id = '', s3_destination_id = '', destination = ? WHERE s3_destination_id = ?"
			if updateErr := tx.Exec(clearReferences, types.SystemBackupDestinationLocal, id).Error; updateErr != nil {
				return fmt.Errorf("failed to clear S3 backup references: %w", updateErr)
			}
		}
		if clearErr := clearRepositoryStats(tx, destination.ID); clearErr != nil {
			return clearErr
		}
		if deleteDestinationErr := tx.Delete(destination).Error; deleteDestinationErr != nil {
			return fmt.Errorf("failed to delete S3 destination: %w", deleteDestinationErr)
		}
		return nil
	})
}

func clearRepositoryStats(db *gorm.DB, id string) error {
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(id)
	if err := db.Exec(
		"DELETE FROM backup_repository_stats WHERE id = ? OR id LIKE ? ESCAPE '\\'",
		"system:s3:"+id,
		"volumes:s3:"+escaped+":%",
	).Error; err != nil {
		return fmt.Errorf("failed to clear backup repository stats: %w", err)
	}
	return nil
}

// ensureIdle fails while a backup policy or a running backup uses the destination.
func (s *S3DestinationService) ensureIdle(db *gorm.DB, id string) error {
	blocked, err := referenced(db, id, "status = ?")
	if err != nil {
		return err
	}
	if blocked {
		return fmt.Errorf("%w: remove it from backup configurations and wait for running backups first", ErrS3DestinationInUse)
	}
	return nil
}

func (s *S3DestinationService) ensureUnused(ctx context.Context, id string) error {
	inUse, err := s.DestinationInUse(ctx, id)
	if err != nil {
		return err
	}
	if inUse {
		return fmt.Errorf("%w: remove it from backup configurations and retained backups first", ErrS3DestinationInUse)
	}
	if checkRemoteReferencesErr := s.checkRemoteReferences(ctx, id); checkRemoteReferencesErr != nil {
		return fmt.Errorf("%w: %s", ErrS3DestinationInUse, checkRemoteReferencesErr.Error())
	}
	return nil
}

func (s *S3DestinationService) DestinationInUse(ctx context.Context, id string) (bool, error) {
	return referenced(s.db.WithContext(ctx), id, "(remote_snapshot_id <> '' OR status = ?)")
}

// referenced reports whether a backup policy, or a backup record matching backupCondition, uses the destination.
func referenced(db *gorm.DB, id, backupCondition string) (bool, error) {
	counts := []*gorm.DB{
		db.Table("system_backup_runs").Where("s3_destination_id = ? AND "+backupCondition, id, types.SystemBackupStatusRunning),
		db.Table("volume_backups").Where("s3_destination_id = ? AND "+backupCondition, id, types.VolumeBackupStatusRunning),
		db.Table("backup_policies").Where("s3_destination_id = ? AND s3_enabled = ?", id, true),
		db.Table("project_backups").Where("s3_destination_id = ? AND "+backupCondition, id, types.VolumeBackupStatusRunning),
	}
	for _, query := range counts {
		var count int64
		if err := query.Count(&count).Error; err != nil {
			return false, fmt.Errorf("failed to check S3 destination references: %w", err)
		}
		if count > 0 {
			return true, nil
		}
	}
	return false, nil
}

func (s *S3DestinationService) S3DestinationExists(ctx context.Context, id string) bool {
	if strings.TrimSpace(id) == "" {
		return false
	}
	var count int64
	return s.db.WithContext(ctx).Model(&S3Destination{}).Where("id = ?", id).Count(&count).Error == nil && count == 1
}

func (s *S3DestinationService) SyncS3Destinations(ctx context.Context, destinations []types.S3Destination) error {
	if err := normalization.Normalize(&destinations); err != nil {
		return err
	}
	var existing []S3Destination
	if err := s.db.WithContext(ctx).Find(&existing).Error; err != nil {
		return fmt.Errorf("failed to load existing S3 destinations: %w", err)
	}
	existingByID := make(map[string]S3Destination, len(existing))
	for _, destination := range existing {
		existingByID[destination.ID] = destination
	}

	syncedIDs := make(map[string]struct{}, len(destinations))
	for _, item := range destinations {
		configuration := destinationConfiguration(item.ID, item)
		if configuration.ID == "" {
			return errors.New("S3 destination ID is required")
		}
		if err := configuration.Validate(true); err != nil {
			return fmt.Errorf("invalid S3 destination %s: %w", configuration.ID, err)
		}
		current, exists := existingByID[configuration.ID]
		// The manager resends the full set every health tick; unchanged rows
		// keep their ciphertext and skip the write.
		encryptedSecret := current.SecretAccessKey
		secretChanged, err := update.ApplyEncrypted(&encryptedSecret, configuration.SecretAccessKey)
		if err != nil {
			return fmt.Errorf("failed to apply S3 secret access key for %s: %w", configuration.ID, err)
		}
		locationChanged := exists && (current.Endpoint != configuration.Endpoint ||
			current.Bucket != configuration.Bucket ||
			current.Region != configuration.Region ||
			current.Prefix != configuration.Prefix)
		changed := !exists || secretChanged || locationChanged ||
			current.Name != configuration.Name ||
			current.AccessKeyID != configuration.AccessKeyID ||
			current.UseSSL != configuration.UseSSL ||
			current.ForcePathStyle != configuration.ForcePathStyle ||
			(!item.CreatedAt.IsZero() && !current.CreatedAt.Equal(item.CreatedAt)) ||
			(item.UpdatedAt != nil && !kit.FromPtr(current.UpdatedAt).Equal(*item.UpdatedAt))
		if changed {
			if syncDestinationErr := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				if saveErr := tx.Save(&S3Destination{ //exhaustruct:enforce
					BaseModel: database.BaseModel{
						ID:        configuration.ID,
						CreatedAt: kit.Ternary(item.CreatedAt.IsZero(), current.CreatedAt, item.CreatedAt),
						UpdatedAt: kit.Ternary(item.UpdatedAt != nil, item.UpdatedAt, current.UpdatedAt),
					},
					Name:            configuration.Name,
					Endpoint:        configuration.Endpoint,
					Bucket:          configuration.Bucket,
					Region:          configuration.Region,
					AccessKeyID:     configuration.AccessKeyID,
					SecretAccessKey: encryptedSecret,
					Prefix:          configuration.Prefix,
					UseSSL:          configuration.UseSSL,
					ForcePathStyle:  configuration.ForcePathStyle,
				}).Error; saveErr != nil {
					return fmt.Errorf("failed to sync S3 destination %s: %w", configuration.ID, saveErr)
				}
				if locationChanged {
					return clearRepositoryStats(tx, configuration.ID)
				}
				return nil
			}); syncDestinationErr != nil {
				return syncDestinationErr
			}
		}
		syncedIDs[configuration.ID] = struct{}{}
	}

	// One undeletable destination (still referenced locally) must not abort
	// the rest of the reconciliation; report every failure after the sweep.
	var removeErr error
	for i := range existing {
		if _, ok := syncedIDs[existing[i].ID]; ok {
			continue
		}
		if err := s.DeleteS3Destination(ctx, existing[i].ID); err != nil {
			removeErr = errors.Join(removeErr, fmt.Errorf("failed to remove unsynced S3 destination %s: %w", existing[i].ID, err))
		}
	}
	return removeErr
}

func (s *S3DestinationService) Configuration(ctx context.Context, id string) (s3.Configuration, error) {
	destination, err := s.getS3DestinationModel(ctx, id)
	if err != nil {
		return s3.Configuration{}, err
	}
	secret, err := crypto.Decrypt(destination.SecretAccessKey)
	if err != nil {
		return s3.Configuration{}, fmt.Errorf("failed to decrypt S3 secret access key: %w", err)
	}
	return s3.Configuration{
		ID:              destination.ID,
		Name:            destination.Name,
		Endpoint:        destination.Endpoint,
		Bucket:          destination.Bucket,
		Region:          destination.Region,
		AccessKeyID:     destination.AccessKeyID,
		SecretAccessKey: secret,
		Prefix:          destination.Prefix,
		UseSSL:          destination.UseSSL,
		ForcePathStyle:  destination.ForcePathStyle,
	}.Normalized(), nil
}

func (s *S3DestinationService) TestS3Destination(ctx context.Context, id string, input *types.S3Destination) error {
	configuration, err := s.Configuration(ctx, id)
	if err != nil {
		return err
	}
	if input == nil {
		return s3.TestConnection(ctx, configuration)
	}
	if normalizeErr := normalization.Normalize(input); normalizeErr != nil {
		return normalizeErr
	}
	updated := destinationConfiguration(configuration.ID, *input)
	// The stored secret may only sign requests against the stored
	// connection settings; any change requires a fresh secret.
	if updated.SecretAccessKey == "" && !s3.ConnectionFieldsEqual(configuration, updated) {
		return errS3SecretRequired
	}
	return s3.TestConnection(ctx, s3.Configuration{
		ID:              updated.ID,
		Name:            updated.Name,
		Endpoint:        updated.Endpoint,
		Bucket:          updated.Bucket,
		Region:          updated.Region,
		AccessKeyID:     updated.AccessKeyID,
		SecretAccessKey: cmp.Or(updated.SecretAccessKey, configuration.SecretAccessKey),
		Prefix:          updated.Prefix,
		UseSSL:          updated.UseSSL,
		ForcePathStyle:  updated.ForcePathStyle,
	})
}

func (s *S3DestinationService) TestS3DestinationConfiguration(ctx context.Context, input types.S3Destination) error {
	if err := normalization.Normalize(&input); err != nil {
		return err
	}
	return s3.TestConnection(ctx, destinationConfiguration("", input))
}
