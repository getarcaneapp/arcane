package destination

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync"
	"time"
	"uuid"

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
		syncs   sync.Mutex
	}

	RemoteDestinationServiceParams struct {
		DB *database.DB
		// CheckRemoteReferences fails when a remote environment still uses the destination.
		CheckRemoteReferences func(ctx context.Context, destinationID string) error
		// ForgetRemoteReferences makes every remote environment drop its own records for the destination.
		ForgetRemoteReferences func(ctx context.Context, destinationID string) error
	}

	syncedDestination struct {
		destination database.RemoteDestination
		exists      bool
		moved       bool
		nameTaken   bool
	}
)

var (
	ErrRemoteDestinationNotFound = common.Classify(common.ErrNotFound, errors.New("remote destination not found"))
	ErrRemoteDestinationInUse    = errors.New("remote destination is in use")
	errRemoteDestinationChanged  = common.Classify(common.ErrConflict, errors.New("remote destination was changed in the meantime: reload it and try again"))
	errRemoteDestinationHeld     = fmt.Errorf("%w: wait for the upload, discovery, backup start or policy change that uses it to finish", ErrRemoteDestinationInUse)
	errS3SecretRequired          = errors.New("re-enter the secret access key, password or sign-in when changing the connection or folder of the destination")
)

func NewRemoteDestinationService(p RemoteDestinationServiceParams) *RemoteDestinationService {
	return &RemoteDestinationService{
		db:                     p.DB,
		checkRemoteReferences:  p.CheckRemoteReferences,
		forgetRemoteReferences: p.ForgetRemoteReferences,
	}
}

// Hold keeps the destinations from being removed until release; take it before resolving them.
func (s *RemoteDestinationService) Hold(ids ...string) (release func()) {
	locks := make([]*sync.RWMutex, len(ids))
	for i, id := range ids {
		locks[i] = s.uploadLock(id)
		locks[i].RLock()
	}
	return sync.OnceFunc(func() {
		for _, lock := range locks {
			lock.RUnlock()
		}
	})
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
	var search *string
	if term := strings.TrimSpace(params.Search); term != "" {
		search = new("%" + term + "%")
	}
	offset, limit := params.OffsetLimit()
	destinations, err := s.db.ListRemoteDestinations(ctx, database.ListRemoteDestinationsParams{
		Search:    search,
		SortDesc:  kit.Ternary(params.Order == pagination.SortDesc, params.Sort, ""),
		SortAsc:   kit.Ternary(params.Order == pagination.SortDesc, "", params.Sort),
		PageSize:  kit.Ternary(limit < 0, math.MaxInt64, int64(limit)),
		PageStart: int64(offset),
	})
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("failed to list remote destinations: %w", err)
	}
	totalItems := kit.FromPtr(params.KnownTotal)
	if params.NeedsCount() {
		totalItems = int64(len(destinations))
		if offset > 0 || len(destinations) == limit {
			if totalItems, err = s.db.CountRemoteDestinations(ctx, search); err != nil {
				return nil, pagination.Response{}, fmt.Errorf("failed to list remote destinations: %w", err)
			}
		}
	}
	destinations, response := pagination.Page(params.Params, destinations, totalItems)
	result := make([]types.RemoteDestination, len(destinations))
	for i := range destinations {
		result[i] = toDTO(&destinations[i])
	}
	return result, response, nil
}

func (s *RemoteDestinationService) ListAllRemoteDestinations(ctx context.Context) ([]types.RemoteDestination, error) {
	destinations, err := s.db.ListRemoteDestinationsByName(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list remote destinations: %w", err)
	}
	result := make([]types.RemoteDestination, len(destinations))
	for i := range destinations {
		result[i] = toDTO(&destinations[i])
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

func (s *RemoteDestinationService) getRemoteDestinationModel(ctx context.Context, id string) (*database.RemoteDestination, error) {
	destination, err := s.db.GetRemoteDestination(ctx, strings.TrimSpace(id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRemoteDestinationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to load remote destination: %w", err)
	}
	return &destination, nil
}

func (s *RemoteDestinationService) GetRemoteDestination(ctx context.Context, id string) (*types.RemoteDestination, error) {
	destination, err := s.getRemoteDestinationModel(ctx, id)
	if err != nil {
		return nil, err
	}
	dto := toDTO(destination)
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
	destination := database.RemoteDestination{ //exhaustruct:enforce
		ID:              uuid.New().String(),
		Name:            configuration.Name,
		Type:            configuration.Type,
		Endpoint:        &configuration.Endpoint,
		Bucket:          configuration.Bucket,
		Region:          configuration.Region,
		AccessKeyID:     configuration.AccessKeyID,
		SecretAccessKey: encryptedSecret,
		HostKey:         configuration.HostKey,
		Prefix:          &configuration.Prefix,
		UseSSL:          configuration.UseSSL,
		ForcePathStyle:  configuration.ForcePathStyle,
		CreatedAt:       time.Now(),
		UpdatedAt:       new(time.Now().UTC()),
	}
	if createDestinationErr := s.db.SaveRemoteDestination(ctx, database.SaveRemoteDestinationParams(destination)); createDestinationErr != nil {
		return nil, fmt.Errorf("failed to create remote destination: %w", createDestinationErr)
	}
	dto := toDTO(&destination)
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
		Endpoint:        kit.Ternary(submitted["endpoint"], patch.Endpoint, kit.FromPtr(destination.Endpoint)),
		Bucket:          kit.Ternary(submitted["bucket"], patch.Bucket, destination.Bucket),
		Region:          kit.Ternary(submitted["region"], patch.Region, destination.Region),
		AccessKeyID:     kit.Ternary(submitted["accessKeyId"], patch.AccessKeyID, destination.AccessKeyID),
		SecretAccessKey: kit.Ternary(submitted["secretAccessKey"], patch.SecretAccessKey, ""),
		HostKey:         kit.Ternary(submitted["hostKey"], patch.HostKey, destination.HostKey),
		Prefix:          kit.Ternary(submitted["prefix"], patch.Prefix, kit.FromPtr(destination.Prefix)),
		UseSSL:          kit.Ternary(submitted["useSsl"], patch.UseSSL, destination.UseSSL),
		ForcePathStyle:  kit.Ternary(submitted["forcePathStyle"], patch.ForcePathStyle, destination.ForcePathStyle),
		UpdatedAt:       destination.UpdatedAt,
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
	stored, err := storedConfiguration(destination)
	if err != nil {
		return nil, err
	}
	if configuration.SecretAccessKey == "" && !remotestore.ConnectionFieldsEqual(stored, configuration) {
		return nil, errS3SecretRequired
	}
	locationChanged := !remotestore.SameLocation(stored, configuration)
	if locationChanged {
		uploads := s.uploadLock(destination.ID)
		if !uploads.TryLock() {
			return nil, errRemoteDestinationHeld
		}
		defer uploads.Unlock()
		if ensureUnusedErr := s.ensureUnused(ctx, destination.ID); ensureUnusedErr != nil {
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
	s.syncs.Lock()
	defer s.syncs.Unlock()
	var updated database.RemoteDestination
	if updateDestinationErr := s.db.InTx(ctx, func(tx *database.Queries) error {
		current, currentErr := lockRemoteDestination(ctx, tx, destination.ID)
		if currentErr != nil {
			return currentErr
		}
		if !kit.FromPtr(current.UpdatedAt).Equal(kit.FromPtr(input.UpdatedAt)) {
			return errRemoteDestinationChanged
		}
		if locationChanged {
			if referencedErr := ensureUnreferenced(ctx, tx, destination.ID, true); referencedErr != nil {
				return fmt.Errorf("where the destination stores backups cannot change while backups use it: %w", referencedErr)
			}
		}
		updated = database.RemoteDestination{ //exhaustruct:enforce
			ID:              destination.ID,
			Name:            configuration.Name,
			Type:            configuration.Type,
			Endpoint:        &configuration.Endpoint,
			Bucket:          configuration.Bucket,
			Region:          configuration.Region,
			AccessKeyID:     configuration.AccessKeyID,
			SecretAccessKey: encryptedSecret,
			HostKey:         configuration.HostKey,
			Prefix:          &configuration.Prefix,
			UseSSL:          configuration.UseSSL,
			ForcePathStyle:  configuration.ForcePathStyle,
			CreatedAt:       current.CreatedAt,
			UpdatedAt:       new(time.Now().UTC()),
		}
		if saveErr := tx.SaveRemoteDestination(ctx, database.SaveRemoteDestinationParams(updated)); saveErr != nil {
			return fmt.Errorf("failed to update remote destination: %w", saveErr)
		}
		if locationChanged {
			return clearRepositoryStats(ctx, tx, destination.ID)
		}
		return nil
	}); updateDestinationErr != nil {
		return nil, updateDestinationErr
	}
	dto := toDTO(&updated)
	return &dto, nil
}

func (s *RemoteDestinationService) DeleteRemoteDestination(ctx context.Context, id string) error {
	destination, err := s.getRemoteDestinationModel(ctx, id)
	if err != nil {
		return err
	}
	uploads := s.uploadLock(destination.ID)
	if !uploads.TryLock() {
		return errRemoteDestinationHeld
	}
	defer uploads.Unlock()
	if ensureUnusedErr := s.ensureUnused(ctx, destination.ID); ensureUnusedErr != nil {
		return ensureUnusedErr
	}
	return s.db.InTx(ctx, func(tx *database.Queries) error {
		if _, lockErr := lockRemoteDestination(ctx, tx, destination.ID); lockErr != nil {
			return lockErr
		}
		if referencedErr := ensureUnreferenced(ctx, tx, destination.ID, true); referencedErr != nil {
			return referencedErr
		}
		if clearErr := clearRepositoryStats(ctx, tx, destination.ID); clearErr != nil {
			return clearErr
		}
		if deleteDestinationErr := tx.DeleteRemoteDestination(ctx, destination.ID); deleteDestinationErr != nil {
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
	uploads := s.uploadLock(destination.ID)
	if !uploads.TryLock() {
		return errRemoteDestinationHeld
	}
	defer uploads.Unlock()
	if ensureIdleErr := ensureUnreferenced(ctx, s.db.Queries, destination.ID, false); ensureIdleErr != nil {
		return ensureIdleErr
	}
	if forgetRemoteReferencesErr := s.forgetRemoteReferences(ctx, destination.ID); forgetRemoteReferencesErr != nil {
		return fmt.Errorf("%w: %s", ErrRemoteDestinationInUse, forgetRemoteReferencesErr.Error())
	}
	return s.db.InTx(ctx, func(tx *database.Queries) error {
		if _, lockErr := lockRemoteDestination(ctx, tx, destination.ID); lockErr != nil {
			return lockErr
		}
		// Checked again with the cleanup, so a backup started meanwhile is not cleared mid-run.
		if ensureIdleErr := ensureUnreferenced(ctx, tx, destination.ID, false); ensureIdleErr != nil {
			return ensureIdleErr
		}
		for _, deleteRemoteOnly := range []func(context.Context, string) error{tx.DeleteRemoteOnlySystemBackups, tx.DeleteRemoteOnlyVolumeBackups, tx.DeleteRemoteOnlyProjectBackups} {
			if deleteErr := deleteRemoteOnly(ctx, destination.ID); deleteErr != nil {
				return fmt.Errorf("failed to remove remote-only backup records: %w", deleteErr)
			}
		}
		for _, clearReferences := range []func(context.Context, string) error{tx.ClearSystemBackupDestination, tx.ClearVolumeBackupDestination, tx.ClearProjectBackupDestination} {
			if updateErr := clearReferences(ctx, destination.ID); updateErr != nil {
				return fmt.Errorf("failed to clear remote backup references: %w", updateErr)
			}
		}
		if clearErr := clearRepositoryStats(ctx, tx, destination.ID); clearErr != nil {
			return clearErr
		}
		if deleteDestinationErr := tx.DeleteRemoteDestination(ctx, destination.ID); deleteDestinationErr != nil {
			return fmt.Errorf("failed to delete remote destination: %w", deleteDestinationErr)
		}
		return nil
	})
}

func lockRemoteDestination(ctx context.Context, tx *database.Queries, id string) (database.RemoteDestination, error) {
	destination, err := tx.GetRemoteDestinationForUpdate(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return database.RemoteDestination{}, ErrRemoteDestinationNotFound
	}
	if err != nil {
		return database.RemoteDestination{}, fmt.Errorf("failed to load remote destination: %w", err)
	}
	return destination, nil
}

func clearRepositoryStats(ctx context.Context, q *database.Queries, id string) error {
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(id)
	if err := q.DeleteRemoteDestinationStats(ctx, database.DeleteRemoteDestinationStatsParams{
		SystemID:       "system:s3:" + id,
		VolumesPattern: "volumes:s3:" + escaped + ":%",
	}); err != nil {
		return fmt.Errorf("failed to clear backup repository stats: %w", err)
	}
	return nil
}

func ensureUnreferenced(ctx context.Context, q *database.Queries, id string, retained bool) error {
	inUse, err := referenced(ctx, q, id, retained)
	if err != nil {
		return err
	}
	if inUse {
		return fmt.Errorf("%w: remove it from backup configurations and %s first", ErrRemoteDestinationInUse, kit.Ternary(retained, "retained backups", "wait for running backups"))
	}
	return nil
}

func (s *RemoteDestinationService) ensureUnused(ctx context.Context, id string) error {
	if err := ensureUnreferenced(ctx, s.db.Queries, id, true); err != nil {
		return err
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
	return referenced(ctx, s.db.Queries, strings.TrimSpace(id), true)
}

func referenced(ctx context.Context, q *database.Queries, id string, retained bool) (bool, error) {
	inUse, err := q.RemoteDestinationUsedBySystemBackups(ctx, database.RemoteDestinationUsedBySystemBackupsParams{DestinationID: id, Retained: retained})
	if err == nil && !inUse {
		inUse, err = q.RemoteDestinationUsedByPoliciesOrResources(ctx, database.RemoteDestinationUsedByPoliciesOrResourcesParams{DestinationID: id, Retained: retained})
	}
	if err != nil {
		return false, fmt.Errorf("failed to check remote destination references: %w", err)
	}
	return inUse, nil
}

func (s *RemoteDestinationService) SyncRemoteDestinations(ctx context.Context, destinations []types.RemoteDestination) error {
	if err := normalization.Normalize(&destinations); err != nil {
		return err
	}
	s.syncs.Lock()
	defer s.syncs.Unlock()
	existing, loadErr := s.db.ListAllRemoteDestinations(ctx)
	if loadErr != nil {
		return fmt.Errorf("failed to load existing remote destinations: %w", loadErr)
	}
	existingByID := make(map[string]database.RemoteDestination, len(existing))
	existingNames := make(map[string]string, len(existing))
	for _, destination := range existing {
		existingByID[destination.ID] = destination
		existingNames[destination.Name] = destination.ID
	}

	var refused []error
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
		syncedIDs[configuration.ID] = struct{}{}
		changed := !exists || secretChanged ||
			current.Type != configuration.Type ||
			kit.FromPtr(current.Endpoint) != configuration.Endpoint ||
			current.Bucket != configuration.Bucket ||
			current.Region != configuration.Region ||
			kit.FromPtr(current.Prefix) != configuration.Prefix ||
			current.Name != configuration.Name ||
			current.AccessKeyID != configuration.AccessKeyID ||
			current.HostKey != configuration.HostKey ||
			current.UseSSL != configuration.UseSSL ||
			current.ForcePathStyle != configuration.ForcePathStyle ||
			(!item.CreatedAt.IsZero() && !current.CreatedAt.Truncate(time.Microsecond).Equal(item.CreatedAt.Truncate(time.Microsecond))) ||
			(item.UpdatedAt != nil && !kit.FromPtr(current.UpdatedAt).Truncate(time.Microsecond).Equal(item.UpdatedAt.Truncate(time.Microsecond)))
		if !changed {
			continue
		}
		storedSecret, decryptErr := crypto.Decrypt(current.SecretAccessKey)
		stored := destinationConfiguration(configuration.ID, ToSync(current, kit.Ternary(decryptErr == nil, storedSecret, configuration.SecretAccessKey)))
		holder, taken := existingNames[configuration.Name]
		saveErr := s.saveSyncedDestination(ctx, syncedDestination{
			exists:    exists,
			nameTaken: taken && holder != configuration.ID,
			moved:     exists && !remotestore.SameLocation(stored, configuration),
			destination: database.RemoteDestination{ //exhaustruct:enforce
				ID:              configuration.ID,
				Name:            configuration.Name,
				Type:            configuration.Type,
				Endpoint:        &configuration.Endpoint,
				Bucket:          configuration.Bucket,
				Region:          configuration.Region,
				AccessKeyID:     configuration.AccessKeyID,
				SecretAccessKey: encryptedSecret,
				HostKey:         configuration.HostKey,
				Prefix:          &configuration.Prefix,
				UseSSL:          configuration.UseSSL,
				ForcePathStyle:  configuration.ForcePathStyle,
				CreatedAt:       cmp.Or(item.CreatedAt, current.CreatedAt, time.Now().UTC()),
				UpdatedAt:       cmp.Or(item.UpdatedAt, new(time.Now().UTC())),
			},
		})
		if errors.Is(saveErr, ErrRemoteDestinationInUse) {
			refused = append(refused, fmt.Errorf("failed to move remote destination %s: %w", configuration.ID, saveErr))
			continue
		}
		if saveErr != nil {
			return fmt.Errorf("failed to sync remote destination %s: %w", configuration.ID, saveErr)
		}
	}

	// One undeletable destination (still referenced locally) must not abort
	// the rest of the reconciliation; report every failure after the sweep.
	for i := range existing {
		if _, ok := syncedIDs[existing[i].ID]; ok {
			continue
		}
		err := s.DeleteRemoteDestination(ctx, existing[i].ID)
		if err == nil || errors.Is(err, ErrRemoteDestinationNotFound) {
			continue
		}
		err = fmt.Errorf("failed to remove unsynced remote destination %s: %w", existing[i].ID, err)
		if !errors.Is(err, ErrRemoteDestinationInUse) {
			return err
		}
		refused = append(refused, err)
	}
	return errors.Join(refused...)
}

func (s *RemoteDestinationService) saveSyncedDestination(ctx context.Context, synced syncedDestination) error {
	destination := synced.destination
	if synced.moved {
		uploads := s.uploadLock(destination.ID)
		if !uploads.TryLock() {
			return errRemoteDestinationHeld
		}
		defer uploads.Unlock()
	}
	return s.db.InTx(ctx, func(tx *database.Queries) error {
		if synced.nameTaken {
			if synced.exists {
				if _, err := lockRemoteDestination(ctx, tx, destination.ID); errors.Is(err, ErrRemoteDestinationNotFound) {
					return nil
				} else if err != nil {
					return err
				}
			}
			if err := tx.ReleaseRemoteDestinationName(ctx, database.ReleaseRemoteDestinationNameParams{
				ID:           destination.ID,
				Name:         destination.Name,
				ReleasedName: destination.Name + " (" + uuid.New().String() + ")",
			}); err != nil {
				return err
			}
		}
		if !synced.exists {
			return tx.SaveRemoteDestination(ctx, database.SaveRemoteDestinationParams(destination))
		}
		updated, err := tx.UpdateRemoteDestination(ctx, database.UpdateRemoteDestinationParams{ //exhaustruct:enforce
			ID:              destination.ID,
			Name:            destination.Name,
			Type:            destination.Type,
			Endpoint:        destination.Endpoint,
			Bucket:          destination.Bucket,
			Region:          destination.Region,
			AccessKeyID:     destination.AccessKeyID,
			SecretAccessKey: destination.SecretAccessKey,
			HostKey:         destination.HostKey,
			Prefix:          destination.Prefix,
			UseSSL:          destination.UseSSL,
			ForcePathStyle:  destination.ForcePathStyle,
			CreatedAt:       destination.CreatedAt,
			UpdatedAt:       destination.UpdatedAt,
		})
		if err != nil || updated == 0 || !synced.moved {
			return err
		}
		if referencedErr := ensureUnreferenced(ctx, tx, destination.ID, true); referencedErr != nil {
			return referencedErr
		}
		return clearRepositoryStats(ctx, tx, destination.ID)
	})
}

func (s *RemoteDestinationService) Configuration(ctx context.Context, id string) (remotestore.Configuration, error) {
	destination, err := s.getRemoteDestinationModel(ctx, id)
	if err != nil {
		return remotestore.Configuration{}, err
	}
	return storedConfiguration(destination)
}

func storedConfiguration(destination *database.RemoteDestination) (remotestore.Configuration, error) {
	secret, err := crypto.Decrypt(destination.SecretAccessKey)
	if err != nil {
		return remotestore.Configuration{}, fmt.Errorf("failed to decrypt destination secret: %w", err)
	}
	return remotestore.Configuration{
		ID:              destination.ID,
		Name:            destination.Name,
		Type:            destination.Type,
		Endpoint:        kit.FromPtr(destination.Endpoint),
		Bucket:          destination.Bucket,
		Region:          destination.Region,
		AccessKeyID:     destination.AccessKeyID,
		SecretAccessKey: secret,
		HostKey:         destination.HostKey,
		Prefix:          kit.FromPtr(destination.Prefix),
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
