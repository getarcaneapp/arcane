package policies

import (
	"context"
	"testing"

	"github.com/go-openapi/testify/v2/require"

	backupInternal "getarcane.dev/arcane/v3/internal/backup"
	"getarcane.dev/arcane/v3/internal/database"
	databaseTesting "getarcane.dev/arcane/v3/internal/database/testing"
)

func TestProjectRetentionUsesCurrentS3Setting(t *testing.T) {
	db := databaseTesting.New(t)
	policy := database.BackupPolicy{
		ID:             "policy",
		SubjectKind:    backupInternal.PolicyProject,
		SubjectID:      "project",
		RetentionCount: 2,
		LocalEnabled:   true,
		S3Enabled:      true,
	}
	require.NoError(t, db.SaveBackupPolicy(t.Context(), database.SaveBackupPolicyParams(policy)))

	var remote []bool
	svc := NewService(Dependencies{
		Policies: backupInternal.NewPolicies(db),
		Expire: func(_ context.Context, _ string, _ int, includeRemote bool) error {
			remote = append(remote, includeRemote)
			return nil
		},
	})

	svc.retainPolicy(t.Context(), &policy, "project", "series", false)
	withoutS3 := policy
	withoutS3.S3Enabled = false
	require.NoError(t, db.SaveBackupPolicy(t.Context(), database.SaveBackupPolicyParams(withoutS3)))
	svc.retainPolicy(t.Context(), &policy, "project", "series", false)
	require.Equal(t, []bool{true, false}, remote)

	remote = nil
	svc.retainPolicy(t.Context(), &policy, "project", "series", true)
	svc.retainPolicy(t.Context(), &withoutS3, "project", "series", true)
	require.Equal(t, []bool{true, false}, remote)
}
