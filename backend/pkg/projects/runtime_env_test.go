package projects

import (
	"testing"

	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/types/v3"
)

func TestRuntimeGlobalEnvKeys(t *testing.T) {
	t.Cleanup(func() { SetRuntimeGlobalEnv(nil, nil) })
	SetRuntimeGlobalEnv([]types.EnvVariable{
		{Key: "DB_PASS", Value: "s3cr3t-value"},
		{Key: "FLAG", Value: "true"},
	}, nil)

	require.Equal(t, []string{"FLAG", "RENAMED", "DATABASE_URL"}, RuntimeGlobalEnvKeys([]string{
		"FLAG=rotated",
		"RENAMED=s3cr3t-value",
		"DATABASE_URL=postgres://app:s3cr3t-value@db/app",
		"DEBUG=true",
		"PATH=/usr/bin",
		"NAME_ONLY",
	}))
}
