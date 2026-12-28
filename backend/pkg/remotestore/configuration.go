package remotestore

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/pkg/s3"
	"getarcane.dev/types/v3"
)

type Configuration struct {
	Type    string
	HostKey string
	s3.Configuration
}

const reachableTimeout = 30 * time.Second

func (c Configuration) Normalized() Configuration {
	base := c.Configuration.Normalized()
	isSFTP := c.Type == types.RemoteDestinationTypeSFTP
	return Configuration{
		ID:              base.ID,
		Name:            base.Name,
		Endpoint:        base.Endpoint,
		Bucket:          base.Bucket,
		Region:          base.Region,
		AccessKeyID:     base.AccessKeyID,
		SecretAccessKey: kit.Ternary(isSFTP, c.SecretAccessKey, base.SecretAccessKey),
		Prefix:          kit.Ternary(isSFTP && strings.HasPrefix(strings.TrimSpace(c.Prefix), "/"), "/"+base.Prefix, base.Prefix),
		UseSSL:          base.UseSSL,
		ForcePathStyle:  base.ForcePathStyle,
		Type:            cmp.Or(strings.TrimSpace(c.Type), types.RemoteDestinationTypeS3),
		HostKey:         strings.TrimSpace(c.HostKey),
	}
}

func (c Configuration) Validate(requireSecret bool) error {
	c = c.Normalized()
	switch c.Type {
	case types.RemoteDestinationTypeS3:
		return c.Configuration.Validate(requireSecret)
	case types.RemoteDestinationTypeSFTP, types.RemoteDestinationTypeGoogleDrive:
	default:
		return fmt.Errorf("unknown backup destination type %q", c.Type)
	}
	if c.Name == "" {
		return errors.New("name is required")
	}
	if c.Type == types.RemoteDestinationTypeSFTP {
		if c.Endpoint == "" || c.AccessKeyID == "" {
			return errors.New("the SFTP server and username are required")
		}
		if requireSecret && c.SecretAccessKey == "" {
			return errors.New("an SFTP password or private key is required")
		}
		return nil
	}
	if c.AccessKeyID == "" {
		return errors.New("the Google OAuth client ID is required")
	}
	if requireSecret || c.SecretAccessKey != "" {
		_, err := parseGoogleDriveSecret(c.SecretAccessKey)
		return err
	}
	return nil
}

func ConnectionFieldsEqual(a, b Configuration) bool {
	a, b = a.Normalized(), b.Normalized()
	return a.Type == b.Type &&
		a.HostKey == b.HostKey &&
		(a.Type != types.RemoteDestinationTypeSFTP || a.Prefix == b.Prefix) &&
		s3.ConnectionFieldsEqual(a.Configuration, b.Configuration)
}

func SameLocation(stored, updated Configuration) bool {
	stored, updated = stored.Normalized(), updated.Normalized()
	if stored.Type != updated.Type ||
		stored.Endpoint != updated.Endpoint ||
		stored.Bucket != updated.Bucket ||
		stored.Region != updated.Region ||
		stored.Prefix != updated.Prefix {
		return false
	}
	if stored.Type == types.RemoteDestinationTypeS3 {
		return true
	}
	before, _ := parseGoogleDriveSecret(stored.SecretAccessKey)
	after, _ := parseGoogleDriveSecret(updated.SecretAccessKey)
	return stored.AccessKeyID == updated.AccessKeyID && (updated.SecretAccessKey == "" || before.Account == after.Account)
}

func (c Configuration) options(rootParts ...string) Options {
	return Options{
		Type:     c.Type,
		Endpoint: c.Endpoint,
		User:     c.AccessKeyID,
		Secret:   c.SecretAccessKey,
		HostKey:  c.HostKey,
		Root:     path.Join(append([]string{c.Prefix}, rootParts...)...),
	}
}

func (c Configuration) RusticEnvironment(rootParts ...string) ([]string, error) {
	c = c.Normalized()
	if c.Type == types.RemoteDestinationTypeS3 {
		return c.Configuration.RusticEnvironment(rootParts...), nil
	}
	options, err := json.Marshal(c.options(rootParts...))
	if err != nil {
		return nil, fmt.Errorf("prepare the backup destination: %w", err)
	}
	return []string{Environment + "=" + string(options)}, nil
}

func TestConnection(ctx context.Context, configuration *Configuration) error {
	*configuration = configuration.Normalized()
	if err := configuration.Validate(true); err != nil {
		return err
	}
	if configuration.Type == types.RemoteDestinationTypeS3 {
		return s3.TestConnection(ctx, configuration.Configuration)
	}
	options := configuration.options()
	options.TrustHostKey = true
	store, err := Open(ctx, options)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	configuration.HostKey = store.HostKey()
	return testStore(ctx, store)
}

func CheckReachable(ctx context.Context, configuration Configuration) error {
	configuration = configuration.Normalized()
	if configuration.Type == types.RemoteDestinationTypeS3 {
		return s3.CheckReachable(ctx, configuration.Configuration)
	}
	checkCtx, cancel := context.WithTimeout(ctx, reachableTimeout)
	defer cancel()
	store, err := Open(checkCtx, configuration.options())
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		return common.NewAPIError(
			fmt.Sprintf("backup destination %s cannot be reached: %s", configuration.Name, err), common.APIErrorCodeInternalServerError, http.StatusBadGateway,
		)
	}
	return store.Close()
}

func CheckRepository(ctx context.Context, configuration Configuration, root, snapshotID string) (types.BackupRepositoryObservation, error) {
	configuration = configuration.Normalized()
	if configuration.Type == types.RemoteDestinationTypeS3 {
		return s3.CheckRepository(ctx, configuration.Configuration, root, snapshotID)
	}
	store, err := Open(ctx, configuration.options(root))
	if err != nil {
		return types.BackupRepositoryObservation{}, err
	}
	defer func() { _ = store.Close() }()
	exists, err := store.Exists(ctx, "config")
	if err != nil {
		return types.BackupRepositoryObservation{}, err
	}
	if !exists {
		return types.BackupRepositoryObservation{Reason: s3.RepositoryReasonMissingRepository}, nil
	}
	if snapshotID == "" {
		return types.BackupRepositoryObservation{Available: true}, nil
	}
	entries, err := store.List(ctx, "snapshots")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return types.BackupRepositoryObservation{}, err
	}
	snapshots := make([]string, 0, len(entries))
	for _, entry := range entries {
		snapshots = append(snapshots, entry.Name)
	}
	return types.BackupRepositoryObservation{
		Snapshots:         snapshots,
		Available:         true,
		SnapshotAvailable: slices.Contains(snapshots, snapshotID),
	}, nil
}

func ListRepositoryRoots(ctx context.Context, configuration Configuration, root string) ([]string, error) {
	configuration = configuration.Normalized()
	if configuration.Type == types.RemoteDestinationTypeS3 {
		return s3.ListRepositoryRoots(ctx, configuration.Configuration, root)
	}
	store, err := Open(ctx, configuration.options(root))
	if err != nil {
		return nil, err
	}
	defer func() { _ = store.Close() }()
	entries, err := store.List(ctx, "")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("failed to list backup repositories: %w", err)
	}
	var roots []string
	for _, entry := range entries {
		if entry.IsDirectory {
			roots = append(roots, entry.Name)
		}
	}
	return roots, nil
}
