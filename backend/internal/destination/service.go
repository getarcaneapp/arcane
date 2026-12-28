package destination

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
	"getarcane.dev/arcane/v3/pkg/remotestore"
	"getarcane.dev/arcane/v3/pkg/update"
	"getarcane.dev/types/v3"
)

type (
	RemoteDestinationService struct {
		db                     *database.DB
		checkRemoteReferences  func(ctx context.Context, destinationID string) error
		forgetRemoteReferences func(ctx context.Context, destinationID string) error
		// uploads holds one *sync.RWMutex per destination ID, read-held while a backup is uploaded to it, so the
		// destination is not removed under the upload.
		// shortcut: a removed destination's lock stays in the map, drop it on removal if destinations churn.
		uploads sync.Map
	}

	RemoteDestinationServiceParams struct {
		DB *database.DB
		// CheckRemoteReferences fails when a remote environment still uses the destination.
		CheckRemoteReferences func(ctx context.Context, destinationID string) error
		// ForgetRemoteReferences makes every remote environment drop its own records for the destination.
		ForgetRemoteReferences func(ctx context.Context, destinationID string) error
	}
)

const retainedOrRunning = "(remote_snapshot_id <> '' OR status = ?)"

var (
	ErrRemoteDestinationNotFound = common.Classify(common.ErrNotFound, errors.New("remote destination not found"))
	ErrRemoteDestinationInUse    = errors.New("remote destination is in use")
	errUploadRunning             = fmt.Errorf("%w: wait for the running backup upload to finish", ErrRemoteDestinationInUse)
	errS3SecretRequired          = errors.New("re-enter the secret access key, password or sign-in when changing the connection or folder of the destination")
)

func NewRemoteDestinationService(p RemoteDestinationServiceParams) *RemoteDestinationService {
	return &RemoteDestinationService{
		db:                     p.DB,
		checkRemoteReferences:  p.CheckRemoteReferences,
		forgetRemoteReferences: p.ForgetRemoteReferences,
	}
}

// HoldForUpload keeps the destination from being removed until release; take it before resolving the destination.
func (s *RemoteDestinationService) HoldForUpload(id string) (release func()) {
	lock := s.uploadLock(id)
	lock.RLock()
	return lock.RUnlock
}

func (s *RemoteDestinationService) uploadLock(id string) *sync.RWMutex {
	lock, _ := s.uploads.LoadOrStore(strings.TrimSpace(id), &sync.RWMutex{})
	return lock.(*sync.RWMutex)
}

func destinationConfiguration(id string, input types.RemoteDestination) remotestore.Configuration {
	return remotestore.Configuration{
		ID:              id,
		Name:            input.Name,
		Type:            input.Type,
		Endpoint:        input.Endpoint,
		Bucket:          input.Bucket,
		Region:          input.Region,
		AccessKeyID:     input.AccessKeyID,
		SecretAccessKey: input.SecretAccessKey,
		HostKey:         input.HostKey,
		Prefix:          input.Prefix,
		UseSSL:          input.UseSSL,
		ForcePathStyle:  input.ForcePathStyle,
	}.Normalized()
}

func (s *RemoteDestinationService) ListRemoteDestinations(ctx context.Context, params pagination.QueryParams) ([]types.RemoteDestination, pagination.Response, error) {
	var destinations []RemoteDestination
	query := s.db.WithContext(ctx).Model(&RemoteDestination{})
	if term := strings.TrimSpace(params.Search); term != "" {
		pattern := "%" + term + "%"
		query = query.Where("name LIKE ? OR endpoint LIKE ? OR bucket LIKE ? OR region LIKE ? OR prefix LIKE ?", pattern, pattern, pattern, pattern, pattern)
	}
	response, err := pagination.PaginateAndSortDB(params, query, &destinations)
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("failed to list remote destinations: %w", err)
	}
	result := make([]types.RemoteDestination, len(destinations))
	for i := range destinations {
		result[i] = destinations[i].ToDTO()
	}
	return result, response, nil
}

func (s *RemoteDestinationService) ListAllRemoteDestinations(ctx context.Context) ([]types.RemoteDestination, error) {
	var destinations []RemoteDestination
	if err := s.db.WithContext(ctx).Order("name ASC").Find(&destinations).Error; err != nil {
		return nil, fmt.Errorf("failed to list remote destinations: %w", err)
	}
	result := make([]types.RemoteDestination, len(destinations))
	for i := range destinations {
		result[i] = destinations[i].ToDTO()
	}
	return result, nil
}

func (s *RemoteDestinationService) DestinationsByID(ctx context.Context) map[string]types.RemoteDestination {
	destinations, err := s.ListAllRemoteDestinations(ctx)
	if err != nil {
		slog.WarnContext(ctx, "could not list remote destinations", "error", err)
		return nil
	}
	indexed := make(map[string]types.RemoteDestination, len(destinations))
	for _, destination := range destinations {
		indexed[destination.ID] = destination
	}
	return indexed
}

func (s *RemoteDestinationService) getRemoteDestinationModel(ctx context.Context, id string) (*RemoteDestination, error) {
	var destination RemoteDestination
	if err := s.db.WithContext(ctx).Where("id = ?", strings.TrimSpace(id)).First(&destination).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrRemoteDestinationNotFound
		}
		return nil, fmt.Errorf("failed to load remote destination: %w", err)
	}
	return &destination, nil
}

func (s *RemoteDestinationService) GetRemoteDestination(ctx context.Context, id string) (*types.RemoteDestination, error) {
	destination, err := s.getRemoteDestinationModel(ctx, id)
	if err != nil {
		return nil, err
	}
	dto := destination.ToDTO()
	return &dto, nil
}

func (s *RemoteDestinationService) CreateRemoteDestination(ctx context.Context, input types.RemoteDestination) (*types.RemoteDestination, error) {
	if err := normalization.Normalize(&input); err != nil {
		return nil, err
	}
	configuration := destinationConfiguration("", input)
	if err := configuration.Validate(true); err != nil {
		return nil, err
	}
	encryptedSecret, err := crypto.Encrypt(configuration.SecretAccessKey)
	if err != nil {
		return nil, fmt.Errorf("failed to encrypt destination secret: %w", err)
	}
	destination := &RemoteDestination{
		Name:            configuration.Name,
		Type:            configuration.Type,
		Endpoint:        configuration.Endpoint,
		Bucket:          configuration.Bucket,
		Region:          configuration.Region,
		AccessKeyID:     configuration.AccessKeyID,
		SecretAccessKey: encryptedSecret,
		HostKey:         configuration.HostKey,
		Prefix:          configuration.Prefix,
		UseSSL:          configuration.UseSSL,
		ForcePathStyle:  configuration.ForcePathStyle,
	}
	if createDestinationErr := s.db.WithContext(ctx).Create(destination).Error; createDestinationErr != nil {
		return nil, fmt.Errorf("failed to create remote destination: %w", createDestinationErr)
	}
	dto := destination.ToDTO()
	return &dto, nil
}

func (s *RemoteDestinationService) MergeRemoteDestination(ctx context.Context, id string, patch types.RemoteDestination, submitted map[string]bool) (types.RemoteDestination, error) {
	destination, err := s.getRemoteDestinationModel(ctx, id)
	if err != nil {
		return types.RemoteDestination{}, err
	}
	return types.RemoteDestination{
		Name:            kit.Ternary(submitted["name"], patch.Name, destination.Name),
		Type:            kit.Ternary(submitted["type"], patch.Type, destination.Type),
		Endpoint:        kit.Ternary(submitted["endpoint"], patch.Endpoint, destination.Endpoint),
		Bucket:          kit.Ternary(submitted["bucket"], patch.Bucket, destination.Bucket),
		Region:          kit.Ternary(submitted["region"], patch.Region, destination.Region),
		AccessKeyID:     kit.Ternary(submitted["accessKeyId"], patch.AccessKeyID, destination.AccessKeyID),
		SecretAccessKey: kit.Ternary(submitted["secretAccessKey"], patch.SecretAccessKey, ""),
		HostKey:         kit.Ternary(submitted["hostKey"], patch.HostKey, destination.HostKey),
		Prefix:          kit.Ternary(submitted["prefix"], patch.Prefix, destination.Prefix),
		UseSSL:          kit.Ternary(submitted["useSsl"], patch.UseSSL, destination.UseSSL),
		ForcePathStyle:  kit.Ternary(submitted["forcePathStyle"], patch.ForcePathStyle, destination.ForcePathStyle),
	}, nil
}

func (s *RemoteDestinationService) UpdateRemoteDestination(ctx context.Context, id string, input types.RemoteDestination) (*types.RemoteDestination, error) {
	if err := normalization.Normalize(&input); err != nil {
		return nil, err
	}
	configuration := destinationConfiguration("", input)
	if err := configuration.Validate(false); err != nil {
		return nil, err
	}
	destination, err := s.getRemoteDestinationModel(ctx, id)
	if err != nil {
		return nil, err
	}
	stored, err := s.Configuration(ctx, id)
	if err != nil {
		return nil, err
	}
	if configuration.SecretAccessKey == "" && !remotestore.ConnectionFieldsEqual(stored, configuration) {
		return nil, errS3SecretRequired
	}
	locationChanged := !remotestore.SameLocation(stored, configuration)
	if locationChanged {
		uploads := s.uploadLock(id)
		if !uploads.TryLock() {
			return nil, errUploadRunning
		}
		defer uploads.Unlock()
		if ensureUnusedErr := s.ensureUnused(ctx, id); ensureUnusedErr != nil {
			return nil, fmt.Errorf("where the destination stores backups cannot change while backups use it: %w", ensureUnusedErr)
		}
	}
	encryptedSecret, err := func() (string, error) {
		if configuration.SecretAccessKey == "" {
			return destination.SecretAccessKey, nil
		}
		return crypto.Encrypt(configuration.SecretAccessKey)
	}()
	if err != nil {
		return nil, fmt.Errorf("failed to encrypt destination secret: %w", err)
	}
	*destination = RemoteDestination{ //exhaustruct:enforce
		BaseModel:       destination.BaseModel,
		Name:            configuration.Name,
		Type:            configuration.Type,
		Endpoint:        configuration.Endpoint,
		Bucket:          configuration.Bucket,
		Region:          configuration.Region,
		AccessKeyID:     configuration.AccessKeyID,
		SecretAccessKey: encryptedSecret,
		HostKey:         configuration.HostKey,
		Prefix:          configuration.Prefix,
		UseSSL:          configuration.UseSSL,
		ForcePathStyle:  configuration.ForcePathStyle,
	}
	if updateDestinationErr := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if saveErr := tx.Save(destination).Error; saveErr != nil {
			return fmt.Errorf("failed to update remote destination: %w", saveErr)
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

func (s *RemoteDestinationService) DeleteRemoteDestination(ctx context.Context, id string) error {
	destination, err := s.getRemoteDestinationModel(ctx, id)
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
			return fmt.Errorf("failed to delete remote destination: %w", deleteDestinationErr)
		}
		return nil
	})
}

// ForgetRemoteDestination deletes a destination whose bucket is unreachable: remote copies are never contacted, and
// backup records here and on remote environments lose their reference to it (records with no local copy are removed).
func (s *RemoteDestinationService) ForgetRemoteDestination(ctx context.Context, id string) error {
	destination, err := s.getRemoteDestinationModel(ctx, id)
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
		return fmt.Errorf("%w: %s", ErrRemoteDestinationInUse, forgetRemoteReferencesErr.Error())
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Checked again with the cleanup, so a backup started meanwhile is not cleared mid-run.
		if ensureIdleErr := s.ensureIdle(tx, id); ensureIdleErr != nil {
			return ensureIdleErr
		}
		for _, table := range []string{"system_backup_runs", "volume_backups", "project_backups"} {
			if deleteErr := tx.Exec("DELETE FROM "+table+" WHERE s3_destination_id = ? AND remote_snapshot_id <> '' AND COALESCE(local_snapshot_id, '') = ''", id).Error; deleteErr != nil {
				return fmt.Errorf("failed to remove remote-only backup records: %w", deleteErr)
			}
			clearReferences := "UPDATE " + table + " SET remote_snapshot_id = '', s3_destination_id = '', destination = ? WHERE s3_destination_id = ?"
			if updateErr := tx.Exec(clearReferences, types.SystemBackupDestinationLocal, id).Error; updateErr != nil {
				return fmt.Errorf("failed to clear remote backup references: %w", updateErr)
			}
		}
		if clearErr := clearRepositoryStats(tx, destination.ID); clearErr != nil {
			return clearErr
		}
		if deleteDestinationErr := tx.Delete(destination).Error; deleteDestinationErr != nil {
			return fmt.Errorf("failed to delete remote destination: %w", deleteDestinationErr)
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
func (s *RemoteDestinationService) ensureIdle(db *gorm.DB, id string) error {
	blocked, err := referenced(db, id, "status = ?")
	if err != nil {
		return err
	}
	if blocked {
		return fmt.Errorf("%w: remove it from backup configurations and wait for running backups first", ErrRemoteDestinationInUse)
	}
	return nil
}

func (s *RemoteDestinationService) ensureUnused(ctx context.Context, id string) error {
	inUse, err := referenced(s.db.WithContext(ctx), id, retainedOrRunning)
	if err != nil {
		return err
	}
	if inUse {
		return fmt.Errorf("%w: remove it from backup configurations and retained backups first", ErrRemoteDestinationInUse)
	}
	if checkRemoteReferencesErr := s.checkRemoteReferences(ctx, id); checkRemoteReferencesErr != nil {
		return fmt.Errorf("%w: %s", ErrRemoteDestinationInUse, checkRemoteReferencesErr.Error())
	}
	return nil
}

func (s *RemoteDestinationService) DestinationInUse(ctx context.Context, id string) (bool, error) {
	uploads := s.uploadLock(id)
	if !uploads.TryLock() {
		return true, nil
	}
	uploads.Unlock()
	return referenced(s.db.WithContext(ctx), id, retainedOrRunning)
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
			return false, fmt.Errorf("failed to check remote destination references: %w", err)
		}
		if count > 0 {
			return true, nil
		}
	}
	return false, nil
}

func (s *RemoteDestinationService) RemoteDestinationExists(ctx context.Context, id string) bool {
	if strings.TrimSpace(id) == "" {
		return false
	}
	var count int64
	return s.db.WithContext(ctx).Model(&RemoteDestination{}).Where("id = ?", id).Count(&count).Error == nil && count == 1
}

func (s *RemoteDestinationService) SyncRemoteDestinations(ctx context.Context, destinations []types.RemoteDestination) error {
	if err := normalization.Normalize(&destinations); err != nil {
		return err
	}
	var existing []RemoteDestination
	if err := s.db.WithContext(ctx).Find(&existing).Error; err != nil {
		return fmt.Errorf("failed to load existing remote destinations: %w", err)
	}
	existingByID := make(map[string]RemoteDestination, len(existing))
	for _, destination := range existing {
		existingByID[destination.ID] = destination
	}

	syncedIDs := make(map[string]struct{}, len(destinations))
	for _, item := range destinations {
		configuration := destinationConfiguration(item.ID, item)
		if configuration.ID == "" {
			return errors.New("remote destination ID is required")
		}
		if err := configuration.Validate(true); err != nil {
			return fmt.Errorf("invalid remote destination %s: %w", configuration.ID, err)
		}
		current, exists := existingByID[configuration.ID]
		// The manager resends the full set every health tick; unchanged rows
		// keep their ciphertext and skip the write.
		encryptedSecret := current.SecretAccessKey
		secretChanged, err := update.ApplyEncrypted(&encryptedSecret, configuration.SecretAccessKey)
		if err != nil {
			return fmt.Errorf("failed to apply destination secret for %s: %w", configuration.ID, err)
		}
		locationChanged := exists && (current.Type != configuration.Type ||
			current.Endpoint != configuration.Endpoint ||
			current.Bucket != configuration.Bucket ||
			current.Region != configuration.Region ||
			current.Prefix != configuration.Prefix)
		changed := !exists || secretChanged || locationChanged ||
			current.Name != configuration.Name ||
			current.AccessKeyID != configuration.AccessKeyID ||
			current.HostKey != configuration.HostKey ||
			current.UseSSL != configuration.UseSSL ||
			current.ForcePathStyle != configuration.ForcePathStyle ||
			(!item.CreatedAt.IsZero() && !current.CreatedAt.Equal(item.CreatedAt)) ||
			(item.UpdatedAt != nil && !kit.FromPtr(current.UpdatedAt).Equal(*item.UpdatedAt))
		if changed {
			if syncDestinationErr := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				if saveErr := tx.Save(&RemoteDestination{ //exhaustruct:enforce
					BaseModel: database.BaseModel{
						ID:        configuration.ID,
						CreatedAt: kit.Ternary(item.CreatedAt.IsZero(), current.CreatedAt, item.CreatedAt),
						UpdatedAt: kit.Ternary(item.UpdatedAt != nil, item.UpdatedAt, current.UpdatedAt),
					},
					Name:            configuration.Name,
					Type:            configuration.Type,
					Endpoint:        configuration.Endpoint,
					Bucket:          configuration.Bucket,
					Region:          configuration.Region,
					AccessKeyID:     configuration.AccessKeyID,
					SecretAccessKey: encryptedSecret,
					HostKey:         configuration.HostKey,
					Prefix:          configuration.Prefix,
					UseSSL:          configuration.UseSSL,
					ForcePathStyle:  configuration.ForcePathStyle,
				}).Error; saveErr != nil {
					return fmt.Errorf("failed to sync remote destination %s: %w", configuration.ID, saveErr)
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
		if err := s.DeleteRemoteDestination(ctx, existing[i].ID); err != nil {
			removeErr = errors.Join(removeErr, fmt.Errorf("failed to remove unsynced remote destination %s: %w", existing[i].ID, err))
		}
	}
	return removeErr
}

func (s *RemoteDestinationService) Configuration(ctx context.Context, id string) (remotestore.Configuration, error) {
	destination, err := s.getRemoteDestinationModel(ctx, id)
	if err != nil {
		return remotestore.Configuration{}, err
	}
	secret, err := crypto.Decrypt(destination.SecretAccessKey)
	if err != nil {
		return remotestore.Configuration{}, fmt.Errorf("failed to decrypt destination secret: %w", err)
	}
	return remotestore.Configuration{
		ID:              destination.ID,
		Name:            destination.Name,
		Type:            destination.Type,
		Endpoint:        destination.Endpoint,
		Bucket:          destination.Bucket,
		Region:          destination.Region,
		AccessKeyID:     destination.AccessKeyID,
		SecretAccessKey: secret,
		HostKey:         destination.HostKey,
		Prefix:          destination.Prefix,
		UseSSL:          destination.UseSSL,
		ForcePathStyle:  destination.ForcePathStyle,
	}.Normalized(), nil
}

func (s *RemoteDestinationService) TestRemoteDestination(ctx context.Context, id string, input *types.RemoteDestination) error {
	configuration, err := s.Configuration(ctx, id)
	if err != nil {
		return err
	}
	if input == nil {
		return remotestore.TestConnection(ctx, &configuration)
	}
	if normalizeErr := normalization.Normalize(input); normalizeErr != nil {
		return normalizeErr
	}
	updated := destinationConfiguration(configuration.ID, *input)
	// The stored secret may only sign requests against the stored
	// connection settings; any change requires a fresh secret.
	if updated.SecretAccessKey == "" && !remotestore.ConnectionFieldsEqual(configuration, updated) {
		return errS3SecretRequired
	}
	tested := remotestore.Configuration{
		ID:              updated.ID,
		Name:            updated.Name,
		Type:            updated.Type,
		Endpoint:        updated.Endpoint,
		Bucket:          updated.Bucket,
		Region:          updated.Region,
		AccessKeyID:     updated.AccessKeyID,
		SecretAccessKey: cmp.Or(updated.SecretAccessKey, configuration.SecretAccessKey),
		HostKey:         updated.HostKey,
		Prefix:          updated.Prefix,
		UseSSL:          updated.UseSSL,
		ForcePathStyle:  updated.ForcePathStyle,
	}
	err = remotestore.TestConnection(ctx, &tested)
	input.HostKey = tested.HostKey
	return err
}

func (s *RemoteDestinationService) TestRemoteDestinationConfiguration(ctx context.Context, input *types.RemoteDestination) error {
	if err := normalization.Normalize(input); err != nil {
		return err
	}
	tested := destinationConfiguration("", *input)
	err := remotestore.TestConnection(ctx, &tested)
	input.HostKey = tested.HostKey
	return err
}
