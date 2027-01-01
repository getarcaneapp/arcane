package destination

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"

	kit "kit.getarcane.app"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/database"
	databaseTesting "getarcane.dev/arcane/v3/internal/database/testing"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/remotestore"
	"getarcane.dev/types/v3"
)

func setupRemoteDestinationServiceTest(t *testing.T) (*RemoteDestinationService, *database.DB) {
	t.Helper()

	db := databaseTesting.New(t)
	crypto.InitEncryption(crypto.Config{
		EncryptionKey: "test-encryption-key-for-s3-destination-32bytes",
		Environment:   "test",
	})
	noReferences := func(context.Context, string) error { return nil }
	return NewRemoteDestinationService(RemoteDestinationServiceParams{DB: db, CheckRemoteReferences: noReferences, ForgetRemoteReferences: noReferences}), db
}

func TestRemoteDestinationService_CRUD(t *testing.T) {
	service, _ := setupRemoteDestinationServiceTest(t)
	ctx := t.Context()

	created, err := service.CreateRemoteDestination(ctx, types.RemoteDestination{
		Name:            "  Cafe\u0301 offsite  ",
		Endpoint:        "https://s3.example.com",
		Bucket:          "arcane-backups",
		Region:          "eu-central-1",
		AccessKeyID:     "access-key",
		SecretAccessKey: "secret-key",
		Prefix:          "/production/",
		UseSSL:          true,
		ForcePathStyle:  true,
	})
	require.NoError(t, err)
	require.NotEmpty(t, created.ID)
	require.Equal(t, "Café offsite", created.Name)
	require.True(t, created.SecretConfigured)
	require.Equal(t, "production", created.Prefix)

	stored, err := service.db.GetRemoteDestination(ctx, created.ID)
	require.NoError(t, err)
	require.NotEqual(t, "secret-key", stored.SecretAccessKey)

	listed, page, err := service.ListRemoteDestinations(ctx, pagination.QueryParams{
		Search: "arcane-backups",
		Limit:  20,
	})
	require.NoError(t, err)
	require.EqualValues(t, 1, page.TotalItems)
	require.Len(t, listed, 1)

	updated, err := service.UpdateRemoteDestination(ctx, created.ID, types.RemoteDestination{
		Name:           "  Primary cafe\u0301 offsite  ",
		Endpoint:       created.Endpoint,
		Bucket:         created.Bucket,
		Region:         created.Region,
		AccessKeyID:    created.AccessKeyID,
		Prefix:         created.Prefix,
		UseSSL:         created.UseSSL,
		UpdatedAt:      created.UpdatedAt,
		ForcePathStyle: created.ForcePathStyle,
	})
	require.NoError(t, err)
	require.Equal(t, "Primary café offsite", updated.Name)

	updatedStored, err := service.db.GetRemoteDestination(ctx, created.ID)
	require.NoError(t, err)
	require.Equal(t, stored.SecretAccessKey, updatedStored.SecretAccessKey)

	require.NoError(t, service.DeleteRemoteDestination(ctx, created.ID))
	_, err = service.GetRemoteDestination(ctx, created.ID)
	require.ErrorIs(t, err, ErrRemoteDestinationNotFound)
}

func TestRemoteDestinationService_ForgetDropsBackupReferences(t *testing.T) {
	service, db := setupRemoteDestinationServiceTest(t)
	ctx := t.Context()
	destination, err := service.CreateRemoteDestination(ctx, types.RemoteDestination{
		Name:            "Dead bucket",
		Bucket:          "arcane-backups",
		Region:          "us-east-1",
		AccessKeyID:     "access-key",
		SecretAccessKey: "secret-key",
		UseSSL:          true,
	})
	require.NoError(t, err)
	insert := `INSERT INTO volume_backups (volume_name, size, created_at, s3_destination_id, remote_snapshot_id, local_snapshot_id, destination, status)
		VALUES ('data', 0, CURRENT_TIMESTAMP, ?, ?, ?, ?, 'succeeded')`
	databaseTesting.Exec(t, db, insert, destination.ID, "remote-1", nil, "s3")
	databaseTesting.Exec(t, db, insert, destination.ID, "remote-2", "local-2", "local_s3")
	databaseTesting.Exec(t, db, insert, "other", "remote-3", "", "s3")
	require.ErrorIs(t, service.DeleteRemoteDestination(ctx, destination.ID), ErrRemoteDestinationInUse)

	require.NoError(t, service.ForgetRemoteDestination(ctx, destination.ID))

	_, err = service.GetRemoteDestination(ctx, destination.ID)
	require.ErrorIs(t, err, ErrRemoteDestinationNotFound)
	var total, others int
	require.NoError(t, db.Reader.QueryRowContext(ctx, "SELECT COUNT(*), SUM(s3_destination_id = 'other') FROM volume_backups").Scan(&total, &others))
	require.Equal(t, 2, total)
	require.Equal(t, 1, others)
	var kept database.VolumeBackup
	require.NoError(t, db.Reader.QueryRowContext(ctx, "SELECT local_snapshot_id, destination, s3_destination_id, remote_snapshot_id FROM volume_backups WHERE local_snapshot_id = 'local-2'").
		Scan(&kept.LocalSnapshotID, &kept.Destination, &kept.S3DestinationID, &kept.RemoteSnapshotID))
	require.Equal(t, "local", kept.Destination)
	require.Empty(t, kit.FromPtr(kept.S3DestinationID)+kit.FromPtr(kept.RemoteSnapshotID))
}

func TestRemoteDestinationService_UpdateRejectsLocationChangeWhileInUse(t *testing.T) {
	service, db := setupRemoteDestinationServiceTest(t)
	ctx := t.Context()
	destination, err := service.CreateRemoteDestination(ctx, types.RemoteDestination{
		Name:            "In use",
		Bucket:          "arcane-backups",
		Region:          "us-east-1",
		AccessKeyID:     "access-key",
		SecretAccessKey: "secret-key",
		UseSSL:          true,
	})
	require.NoError(t, err)
	databaseTesting.Exec(t, db,
		"INSERT INTO volume_backups (volume_name, size, created_at, s3_destination_id, remote_snapshot_id) VALUES ('data', 0, CURRENT_TIMESTAMP, ?, ?)",
		destination.ID, "snapshot-1",
	)

	_, err = service.UpdateRemoteDestination(ctx, destination.ID, types.RemoteDestination{
		Name:            destination.Name,
		Bucket:          "other-bucket",
		Region:          destination.Region,
		AccessKeyID:     destination.AccessKeyID,
		SecretAccessKey: "secret-key",
		UseSSL:          destination.UseSSL,
		UpdatedAt:       destination.UpdatedAt,
	})
	require.ErrorIs(t, err, ErrRemoteDestinationInUse)

	updated, err := service.UpdateRemoteDestination(ctx, destination.ID, types.RemoteDestination{
		Name:        "Renamed",
		Bucket:      destination.Bucket,
		Region:      destination.Region,
		AccessKeyID: destination.AccessKeyID,
		UseSSL:      destination.UseSSL,
		UpdatedAt:   destination.UpdatedAt,
	})
	require.NoError(t, err)
	require.Equal(t, "Renamed", updated.Name)
}

func TestRemoteDestinationService_SyncRemoteDestinations(t *testing.T) {
	service, db := setupRemoteDestinationServiceTest(t)
	ctx := t.Context()

	legacy, err := service.CreateRemoteDestination(ctx, types.RemoteDestination{
		Name:            "Legacy",
		Bucket:          "legacy-bucket",
		Region:          "us-east-1",
		AccessKeyID:     "legacy-access-key",
		SecretAccessKey: "legacy-secret",
		UseSSL:          true,
	})
	require.NoError(t, err)

	createdAt := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	require.NoError(t, service.SyncRemoteDestinations(ctx, []types.RemoteDestination{
		{
			ID:              "destination-1",
			Name:            "Remote primary",
			Endpoint:        "https://s3.example.com",
			Bucket:          "volume-backups",
			Region:          "eu-central-1",
			AccessKeyID:     "remote-access-key",
			SecretAccessKey: "remote-secret",
			Prefix:          "/agents/",
			UseSSL:          true,
			ForcePathStyle:  true,
			CreatedAt:       createdAt,
		},
	}))

	synced, err := service.db.GetRemoteDestination(ctx, "destination-1")
	require.NoError(t, err)
	require.Equal(t, "Remote primary", synced.Name)
	require.Equal(t, "agents", kit.FromPtr(synced.Prefix))
	require.NotEqual(t, "remote-secret", synced.SecretAccessKey)
	secret, err := crypto.Decrypt(synced.SecretAccessKey)
	require.NoError(t, err)
	require.Equal(t, "remote-secret", secret)

	_, err = service.GetRemoteDestination(ctx, legacy.ID)
	require.ErrorIs(t, err, ErrRemoteDestinationNotFound)

	for _, id := range []string{"system:s3:destination-1", "volumes:s3:destination-1:inst-1", "system:local", "volumes:s3:other:inst-1"} {
		databaseTesting.Exec(t, db, "INSERT INTO backup_repository_stats (id) VALUES (?)", id)
	}
	require.NoError(t, service.SyncRemoteDestinations(ctx, []types.RemoteDestination{
		{
			ID:              "destination-1",
			Name:            "Remote primary updated",
			Bucket:          "updated-volume-backups",
			Region:          "eu-west-1",
			AccessKeyID:     "updated-access-key",
			SecretAccessKey: "updated-secret",
			UseSSL:          true,
		},
	}))

	var remainingStats string
	require.NoError(t, db.Reader.QueryRowContext(ctx, "SELECT group_concat(id, ',' ORDER BY id) FROM backup_repository_stats").Scan(&remainingStats))
	require.Equal(t, "system:local,volumes:s3:other:inst-1", remainingStats)

	synced, err = service.db.GetRemoteDestination(ctx, "destination-1")
	require.NoError(t, err)
	require.Equal(t, "Remote primary updated", synced.Name)
	require.Equal(t, "updated-volume-backups", synced.Bucket)
	secret, err = crypto.Decrypt(synced.SecretAccessKey)
	require.NoError(t, err)
	require.Equal(t, "updated-secret", secret)
}

func TestRemoteDestinationService_TestRemoteDestinationRoundTrip(t *testing.T) {
	var object []byte
	var requestMethods []string
	expectedPathPrefix := "/arcane-backups/production/.arcane-connection-test-"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !assert.NotEmpty(t, r.Header.Get("Authorization")) {
			return
		}
		if !assert.True(t, strings.HasPrefix(r.URL.Path, expectedPathPrefix)) {
			return
		}
		requestMethods = append(requestMethods, r.Method)
		switch r.Method {
		case http.MethodPut:
			var err error
			object, err = io.ReadAll(r.Body)
			if !assert.NoError(t, err) {
				return
			}
			w.Header().Set("ETag", `"test-etag"`)
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			w.Header().Set("Content-Length", strconv.Itoa(len(object)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(object)
		case http.MethodDelete:
			object = nil
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "unsupported method", http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()

	service, _ := setupRemoteDestinationServiceTest(t)
	require.NoError(t, service.TestRemoteDestinationConfiguration(t.Context(), &types.RemoteDestination{
		Name:            "Unsaved destination",
		Endpoint:        server.URL,
		Bucket:          "arcane-backups",
		Region:          "",
		AccessKeyID:     "access-key",
		SecretAccessKey: "secret-key",
		Prefix:          "production",
		UseSSL:          false,
		ForcePathStyle:  true,
	}))
	destination, err := service.CreateRemoteDestination(t.Context(), types.RemoteDestination{
		Name:            "Test destination",
		Endpoint:        server.URL,
		Bucket:          "arcane-backups",
		Region:          "",
		AccessKeyID:     "access-key",
		SecretAccessKey: "secret-key",
		Prefix:          "production",
		UseSSL:          false,
		ForcePathStyle:  true,
	})
	require.NoError(t, err)

	require.NoError(t, service.TestRemoteDestination(t.Context(), destination.ID, nil))

	requestsBeforeRejection := len(requestMethods)
	err = service.TestRemoteDestination(t.Context(), destination.ID, &types.RemoteDestination{
		Name:           destination.Name,
		Endpoint:       server.URL,
		Bucket:         "edited-bucket",
		Region:         "",
		AccessKeyID:    destination.AccessKeyID,
		Prefix:         "edited",
		UseSSL:         false,
		ForcePathStyle: true,
	})
	require.ErrorContains(t, err, "re-enter the secret access key")
	require.Len(t, requestMethods, requestsBeforeRejection)

	expectedPathPrefix = "/edited-bucket/edited/.arcane-connection-test-"
	require.NoError(t, service.TestRemoteDestination(t.Context(), destination.ID, &types.RemoteDestination{
		Name:            destination.Name,
		Endpoint:        server.URL,
		Bucket:          "edited-bucket",
		Region:          "",
		AccessKeyID:     destination.AccessKeyID,
		SecretAccessKey: "secret-key",
		Prefix:          "edited",
		UseSSL:          false,
		ForcePathStyle:  true,
	}))

	require.Equal(t, []string{
		http.MethodPut, http.MethodGet, http.MethodDelete,
		http.MethodPut, http.MethodGet, http.MethodDelete,
		http.MethodPut, http.MethodGet, http.MethodDelete,
	}, requestMethods)
	require.Empty(t, object)
	persisted, err := service.GetRemoteDestination(t.Context(), destination.ID)
	require.NoError(t, err)
	require.Equal(t, "arcane-backups", persisted.Bucket)
	require.Equal(t, "production", persisted.Prefix)
	require.Empty(t, persisted.Region)

	for _, scenario := range []struct {
		name          string
		code          string
		reason        string
		status        int
		wantError     bool
		snapshotError bool
		configOnly    bool
	}{
		{name: "only the requested snapshot is read"},
		{name: "repository check reads only config", configOnly: true},
		{name: "confirmed bucket loss", code: "NoSuchBucket", status: http.StatusNotFound, reason: "missing_bucket"},
		{name: "confirmed repository loss", code: "NoSuchKey", status: http.StatusNotFound, reason: "missing_repository"},
		{name: "access denied is not deletion", code: "AccessDenied", status: http.StatusForbidden, wantError: true},
		{name: "generic not found is inconclusive", code: "NotFound", status: http.StatusNotFound, wantError: true},
		{name: "missing snapshot leaves repository available", code: "NoSuchKey", status: http.StatusNotFound, snapshotError: true},
		{name: "snapshot access denied is inconclusive", code: "AccessDenied", status: http.StatusForbidden, snapshotError: true, wantError: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			snapshotID := strings.Repeat("a", 64)
			metadataServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				isConfig := r.URL.Path == "/arcane-backups/production/repository/config"
				isSnapshot := !scenario.configOnly && r.URL.Path == "/arcane-backups/production/repository/snapshots/"+snapshotID
				if r.Method != http.MethodGet || (!isConfig && !isSnapshot) || r.URL.Query().Get("list-type") != "" {
					t.Errorf("unexpected metadata request: %s %s", r.Method, r.URL)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if r.Header.Get("Range") != "bytes=0-0" {
					t.Errorf("metadata request must be limited to one byte")
				}
				if scenario.code != "" && (!scenario.snapshotError || !isConfig) {
					w.Header().Set("Content-Type", "application/xml")
					w.WriteHeader(scenario.status)
					_, _ = io.WriteString(w, "<Error><Code>"+scenario.code+"</Code><Message>test response</Message></Error>")
					return
				}
				w.Header().Set("Content-Range", "bytes 0-0/100")
				w.WriteHeader(http.StatusPartialContent)
				_, _ = io.WriteString(w, "x")
			}))
			defer metadataServer.Close()
			configuration := remotestore.Configuration{
				Name: "Metadata destination", Endpoint: metadataServer.URL, Bucket: "arcane-backups",
				AccessKeyID: "test-access", SecretAccessKey: "test-secret", Prefix: "production", ForcePathStyle: true,
			}
			requestedID := kit.Ternary(scenario.configOnly, "", snapshotID)
			observation, checkErr := remotestore.CheckRepository(t.Context(), configuration, "repository", requestedID)
			if scenario.wantError {
				require.Error(t, checkErr)
				require.Empty(t, observation.Reason)
				return
			}
			require.NoError(t, checkErr)
			require.Equal(t, scenario.reason, observation.Reason)
			require.Equal(t, scenario.reason == "", observation.Available)
			require.Equal(t, scenario.reason == "" && !scenario.configOnly && !scenario.snapshotError, observation.SnapshotAvailable)
		})
	}
}
