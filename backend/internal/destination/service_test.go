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
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	kit "kit.getarcane.app"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/remotestore"
	"getarcane.dev/types/v3"
)

func setupRemoteDestinationServiceTest(t *testing.T) (*RemoteDestinationService, *gorm.DB) {
	t.Helper()

	gormDB, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := gormDB.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, gormDB.AutoMigrate(&RemoteDestination{}))
	require.NoError(t, gormDB.Exec("CREATE TABLE system_backup_runs (s3_destination_id text, remote_snapshot_id text, local_snapshot_id text, destination text, status text)").Error)
	require.NoError(t, gormDB.Exec("CREATE TABLE volume_backups (s3_destination_id text, remote_snapshot_id text, local_snapshot_id text, destination text, status text)").Error)
	require.NoError(t, gormDB.Exec("CREATE TABLE backup_policies (s3_destination_id text, s3_enabled numeric)").Error)
	require.NoError(t, gormDB.Exec("CREATE TABLE project_backups (s3_destination_id text, remote_snapshot_id text, local_snapshot_id text, destination text, status text)").Error)
	require.NoError(t, gormDB.Exec("CREATE TABLE backup_repository_stats (id text)").Error)
	crypto.InitEncryption(crypto.Config{
		EncryptionKey: "test-encryption-key-for-s3-destination-32bytes",
		Environment:   "test",
	})
	noReferences := func(context.Context, string) error { return nil }
	return NewRemoteDestinationService(RemoteDestinationServiceParams{DB: &database.DB{DB: gormDB}, CheckRemoteReferences: noReferences, ForgetRemoteReferences: noReferences}), gormDB
}

func TestRemoteDestinationService_CRUD(t *testing.T) {
	service, gormDB := setupRemoteDestinationServiceTest(t)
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

	var stored RemoteDestination
	require.NoError(t, gormDB.First(&stored, "id = ?", created.ID).Error)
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
		ForcePathStyle: created.ForcePathStyle,
	})
	require.NoError(t, err)
	require.Equal(t, "Primary café offsite", updated.Name)

	var updatedStored RemoteDestination
	require.NoError(t, gormDB.First(&updatedStored, "id = ?", created.ID).Error)
	require.Equal(t, stored.SecretAccessKey, updatedStored.SecretAccessKey)

	require.NoError(t, service.DeleteRemoteDestination(ctx, created.ID))
	_, err = service.GetRemoteDestination(ctx, created.ID)
	require.ErrorIs(t, err, ErrRemoteDestinationNotFound)
}

func TestRemoteDestinationService_ForgetDropsBackupReferences(t *testing.T) {
	service, gormDB := setupRemoteDestinationServiceTest(t)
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
	insert := "INSERT INTO volume_backups (s3_destination_id, remote_snapshot_id, local_snapshot_id, destination, status) VALUES (?, ?, ?, ?, 'succeeded')"
	require.NoError(t, gormDB.Exec(insert, destination.ID, "remote-1", nil, "s3").Error)
	require.NoError(t, gormDB.Exec(insert, destination.ID, "remote-2", "local-2", "local_s3").Error)
	require.NoError(t, gormDB.Exec(insert, "other", "remote-3", "", "s3").Error)
	require.ErrorIs(t, service.DeleteRemoteDestination(ctx, destination.ID), ErrRemoteDestinationInUse)

	require.NoError(t, service.ForgetRemoteDestination(ctx, destination.ID))

	_, err = service.GetRemoteDestination(ctx, destination.ID)
	require.ErrorIs(t, err, ErrRemoteDestinationNotFound)
	var rows []struct{ S3DestinationID, RemoteSnapshotID, LocalSnapshotID, Destination string }
	require.NoError(t, gormDB.Table("volume_backups").Order("remote_snapshot_id").Find(&rows).Error)
	require.Len(t, rows, 2)
	require.Equal(t, "local-2", rows[0].LocalSnapshotID)
	require.Equal(t, "local", rows[0].Destination)
	require.Empty(t, rows[0].S3DestinationID+rows[0].RemoteSnapshotID)
	require.Equal(t, "other", rows[1].S3DestinationID)
}

func TestRemoteDestinationService_UpdateRejectsLocationChangeWhileInUse(t *testing.T) {
	service, gormDB := setupRemoteDestinationServiceTest(t)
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
	require.NoError(t, gormDB.Exec("INSERT INTO volume_backups (s3_destination_id, remote_snapshot_id) VALUES (?, ?)", destination.ID, "snapshot-1").Error)

	_, err = service.UpdateRemoteDestination(ctx, destination.ID, types.RemoteDestination{
		Name:            destination.Name,
		Bucket:          "other-bucket",
		Region:          destination.Region,
		AccessKeyID:     destination.AccessKeyID,
		SecretAccessKey: "secret-key",
		UseSSL:          destination.UseSSL,
	})
	require.ErrorIs(t, err, ErrRemoteDestinationInUse)

	updated, err := service.UpdateRemoteDestination(ctx, destination.ID, types.RemoteDestination{
		Name:        "Renamed",
		Bucket:      destination.Bucket,
		Region:      destination.Region,
		AccessKeyID: destination.AccessKeyID,
		UseSSL:      destination.UseSSL,
	})
	require.NoError(t, err)
	require.Equal(t, "Renamed", updated.Name)
}

func TestRemoteDestinationService_SyncRemoteDestinations(t *testing.T) {
	service, gormDB := setupRemoteDestinationServiceTest(t)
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

	var synced RemoteDestination
	require.NoError(t, gormDB.First(&synced, "id = ?", "destination-1").Error)
	require.Equal(t, "Remote primary", synced.Name)
	require.Equal(t, "agents", synced.Prefix)
	require.NotEqual(t, "remote-secret", synced.SecretAccessKey)
	secret, err := crypto.Decrypt(synced.SecretAccessKey)
	require.NoError(t, err)
	require.Equal(t, "remote-secret", secret)

	_, err = service.GetRemoteDestination(ctx, legacy.ID)
	require.ErrorIs(t, err, ErrRemoteDestinationNotFound)

	for _, id := range []string{"system:s3:destination-1", "volumes:s3:destination-1:inst-1", "system:local", "volumes:s3:other:inst-1"} {
		require.NoError(t, gormDB.Exec("INSERT INTO backup_repository_stats (id) VALUES (?)", id).Error)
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

	var remainingStats []string
	require.NoError(t, gormDB.Table("backup_repository_stats").Order("id").Pluck("id", &remainingStats).Error)
	require.Equal(t, []string{"system:local", "volumes:s3:other:inst-1"}, remainingStats)

	require.NoError(t, gormDB.First(&synced, "id = ?", "destination-1").Error)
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
