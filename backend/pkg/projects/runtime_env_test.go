package projects

import (
	"strconv"
	"testing"

	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/types/v3"
)

func TestRuntimeGlobalEnvKeysBoundsRetiredSecrets(t *testing.T) {
	t.Cleanup(func() { runtimeGlobalEnv = runtimeGlobalEnvState{} })
	for i := range retiredSecretLimit + 1 {
		SetRuntimeGlobalEnv([]types.EnvVariable{{Key: "TOKEN", Value: "token-" + strconv.Itoa(i) + "!", InMemory: true}}, nil)
	}
	SetRuntimeGlobalEnv(nil, nil)

	require.Equal(t, []string{"OLDEST", "LATEST"}, RuntimeGlobalEnvKeys([]string{
		"EVICTED=token-0!",
		"OLDEST=token-1!",
		"LATEST=prefix:token-" + strconv.Itoa(retiredSecretLimit) + "!:suffix",
		"UNRELATED=token-other",
	}))
}
