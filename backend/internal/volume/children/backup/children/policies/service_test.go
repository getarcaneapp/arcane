package policies

import (
	"context"
	"testing"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	"kit.getarcane.app/sys/crypto"

	backupInternal "getarcane.dev/arcane/v3/internal/backup"
	"getarcane.dev/arcane/v3/internal/database"
	s3Internal "getarcane.dev/arcane/v3/internal/s3"
	"getarcane.dev/arcane/v3/internal/scheduler/runs"
	francistest "getarcane.dev/arcane/v3/pkg/francis/testing"
	"getarcane.dev/types/v3"
)

type (
	volumeBackupPolicyScheduler struct {
		jobs      map[string]types.SchedulerJob
		submitted []types.SchedulerRequest
	}
)

func noLatestRun(context.Context, string) (*types.VolumeBackupEntry, error) {
	return nil, nil
}

func newVolumeAdmissionForTest(t testing.TB) *runs.Admission {
	t.Helper()
	runtime := francistest.New(t)
	gate := runs.NewAdmission(runtime.Service(), t.Name())
	require.NoError(t, gate.Register(runtime))
	francistest.Start(t, runtime)
	return gate
}

func (s *volumeBackupPolicyScheduler) AddJob(_ context.Context, job types.SchedulerJob) error {
	s.jobs[job.Name()] = job
	return nil
}

func (s *volumeBackupPolicyScheduler) RemoveJob(_ context.Context, name string) {
	delete(s.jobs, name)
}

func (s *volumeBackupPolicyScheduler) HasJob(name string) bool {
	_, ok := s.jobs[name]
	return ok
}

func TestVolumeBackupPolicy_UpdateRegistersIndependentJobsAndSettings(t *testing.T) {
	gormDB, err := gorm.Open(sqlite.Open("file:volume-backup-schedule?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, gormDB.AutoMigrate(&backupInternal.Policy{}))
	db := &database.DB{DB: gormDB}
	jobScheduler := &volumeBackupPolicyScheduler{jobs: make(map[string]types.SchedulerJob)}
	service := NewService(Dependencies{
		Policies:       backupInternal.NewPolicies(db),
		S3Destinations: s3Internal.NewS3DestinationService(s3Internal.S3DestinationServiceParams{DB: db, CheckRemoteReferences: func(context.Context, string) error { return nil }}),
		LatestRun:      noLatestRun,
		Ctx:            t.Context(),
		Scheduler:      jobScheduler,
		Admission:      newVolumeAdmissionForTest(t),
	})

	collection, err := service.UpdateBackupPolicies(t.Context(), "app-data", []types.UpdateBackupPolicy{
		{Enabled: true, Schedule: "*/15 * * * *", RetentionCount: 5, StopContainers: true, LocalEnabled: true},
		{Enabled: true, Schedule: "0 2 * * *", RetentionCount: 30, LocalEnabled: true},
	})
	require.NoError(t, err)
	require.Len(t, collection.Policies, 2)
	require.Equal(t, 5, collection.Policies[0].RetentionCount)
	require.True(t, collection.Policies[0].StopContainers)
	require.Equal(t, 30, collection.Policies[1].RetentionCount)
	require.Len(t, jobScheduler.jobs, 2)

	firstID := collection.Policies[0].ID
	collection, err = service.UpdateBackupPolicies(t.Context(), "app-data", []types.UpdateBackupPolicy{{
		ID: firstID, Schedule: "*/30 * * * *", RetentionCount: 9, LocalEnabled: true,
	}})
	require.NoError(t, err)
	require.Len(t, collection.Policies, 1)
	require.Equal(t, firstID, collection.Policies[0].ID)
	require.Equal(t, 9, collection.Policies[0].RetentionCount)
	require.Empty(t, jobScheduler.jobs)
}

func TestVolumeBackupPolicy_GetReturnsLastRunForEachPolicy(t *testing.T) {
	gormDB, err := gorm.Open(sqlite.Open("file:volume-backup-last-runs?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, gormDB.AutoMigrate(&backupInternal.Policy{}))
	first := &backupInternal.Policy{SubjectKind: backupInternal.PolicyVolume, SubjectID: "app-data", Schedule: "0 2 * * *", LocalEnabled: true}
	second := &backupInternal.Policy{SubjectKind: backupInternal.PolicyVolume, SubjectID: "app-data", Schedule: "0 14 * * *", LocalEnabled: true}
	require.NoError(t, gormDB.Create(first).Error)
	require.NoError(t, gormDB.Create(second).Error)
	latest := map[string]*types.VolumeBackupEntry{
		first.ID:  {VolumeName: "app-data", PolicyID: first.ID, Status: types.VolumeBackupStatusSucceeded},
		second.ID: {VolumeName: "app-data", PolicyID: second.ID, Status: types.VolumeBackupStatusFailed},
	}

	service := NewService(Dependencies{
		Policies:       backupInternal.NewPolicies(&database.DB{DB: gormDB}),
		S3Destinations: s3Internal.NewS3DestinationService(s3Internal.S3DestinationServiceParams{DB: &database.DB{DB: gormDB}, CheckRemoteReferences: func(context.Context, string) error { return nil }}),
		LatestRun: func(_ context.Context, policyID string) (*types.VolumeBackupEntry, error) {
			return latest[policyID], nil
		},
	})
	collection, err := service.GetBackupPolicies(t.Context(), "app-data")
	require.NoError(t, err)
	require.Len(t, collection.Policies, 2)
	require.Equal(t, "succeeded", collection.Policies[0].LastRun.Status)
	require.Equal(t, "failed", collection.Policies[1].LastRun.Status)
}

func TestVolumeBackupPolicy_UpdateUsesSelectedS3Destination(t *testing.T) {
	gormDB, err := gorm.Open(sqlite.Open("file:volume-backup-s3-secret?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, gormDB.AutoMigrate(&backupInternal.Policy{}, &s3Internal.S3Destination{}))
	db := &database.DB{DB: gormDB}
	crypto.InitEncryption(crypto.Config{
		EncryptionKey: "test-encryption-key-for-volume-backups-32bytes",
		Environment:   "test",
	})
	encryptedSecret, err := crypto.Encrypt("destination-s3-secret")
	require.NoError(t, err)
	destination := &s3Internal.S3Destination{
		Name:            "Offsite",
		Bucket:          "volume-backups",
		Region:          "us-east-1",
		AccessKeyID:     "destination-access-key",
		SecretAccessKey: encryptedSecret,
		UseSSL:          true,
	}
	require.NoError(t, gormDB.Create(destination).Error)
	service := NewService(Dependencies{
		Policies:       backupInternal.NewPolicies(db),
		S3Destinations: s3Internal.NewS3DestinationService(s3Internal.S3DestinationServiceParams{DB: db}),
		LatestRun:      noLatestRun,
		Ctx:            t.Context(),
		Scheduler:      &volumeBackupPolicyScheduler{jobs: make(map[string]types.SchedulerJob)},
	})
	collection, err := service.UpdateBackupPolicies(t.Context(), "app-data", []types.UpdateBackupPolicy{{
		Schedule:        "0 2 * * *",
		RetentionCount:  7,
		S3Enabled:       true,
		S3DestinationID: destination.ID,
	}})
	require.NoError(t, err)
	require.Len(t, collection.Policies, 1)
	policy := collection.Policies[0]
	require.False(t, policy.LocalEnabled)
	require.True(t, policy.S3Enabled)
	require.True(t, policy.S3Available)
	require.Equal(t, destination.ID, policy.S3DestinationID)
	require.Equal(t, "Offsite", policy.S3DestinationName)
	require.Equal(t, "volume-backups", policy.S3Bucket)

	var stored backupInternal.Policy
	require.NoError(t, gormDB.Where("subject_kind = ? AND subject_id = ?", backupInternal.PolicyVolume, "app-data").First(&stored).Error)
	require.False(t, stored.LocalEnabled)
	require.True(t, stored.S3Enabled)
	require.Equal(t, destination.ID, stored.S3DestinationID)
}

func TestBackupPolicyDestinationLookupFailure(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&backupInternal.Policy{}, &s3Internal.S3Destination{}))
	policy := &backupInternal.Policy{SubjectKind: backupInternal.PolicyVolume, SubjectID: "app-data", Schedule: "0 2 * * *", S3DestinationID: "missing"}
	require.NoError(t, db.Create(policy).Error)
	service := NewService(Dependencies{
		Policies:       backupInternal.NewPolicies(&database.DB{DB: db}),
		S3Destinations: s3Internal.NewS3DestinationService(s3Internal.S3DestinationServiceParams{DB: &database.DB{DB: db}}),
		LatestRun:      noLatestRun,
		Ctx:            t.Context(),
		Scheduler:      &volumeBackupPolicyScheduler{jobs: make(map[string]types.SchedulerJob)},
	})
	for _, drop := range []bool{false, true} {
		if drop {
			require.NoError(t, db.Migrator().DropTable(&s3Internal.S3Destination{}))
		}
		collection, getBackupPoliciesErr := service.GetBackupPolicies(t.Context(), "app-data")
		require.NoError(t, getBackupPoliciesErr)
		require.Len(t, collection.Policies, 1)
		require.False(t, collection.S3Available)
		require.Empty(t, collection.Policies[0].S3DestinationName)
		require.Empty(t, collection.Policies[0].S3Bucket)
	}
}

func (s *volumeBackupPolicyScheduler) Submit(_ context.Context, request types.SchedulerRequest) (types.SchedulerRun, error) {
	s.submitted = append(s.submitted, request)
	return types.SchedulerRun{ID: request.RunID, JobID: request.JobID, EnvironmentID: request.EnvironmentID, Status: types.RunStatusQueued}, nil
}
