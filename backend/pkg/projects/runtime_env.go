package projects

import (
	"strings"
	"sync"
	"time"

	"getarcane.dev/types/v3"
)

type runtimeGlobalEnvState struct {
	values       EnvMap
	noInjectKeys map[string]bool
	updatedAt    time.Time
	mu           sync.RWMutex
	generation   uint64
}

var runtimeGlobalEnv runtimeGlobalEnvState

// SetRuntimeGlobalEnv replaces the in-memory global variables (such as external
// secret provider entries) without writing them to disk.
func SetRuntimeGlobalEnv(vars []types.EnvVariable) {
	values := make(EnvMap, len(vars))
	noInjectKeys := make(map[string]bool)
	for _, entry := range vars {
		key := strings.TrimSpace(entry.Key)
		if key == "" {
			continue
		}
		values[key] = entry.Value
		if entry.NoInject {
			noInjectKeys[key] = true
		}
	}

	runtimeGlobalEnv.mu.Lock()
	runtimeGlobalEnv.values = values
	runtimeGlobalEnv.noInjectKeys = noInjectKeys
	runtimeGlobalEnv.updatedAt = time.Now()
	runtimeGlobalEnv.generation++
	runtimeGlobalEnv.mu.Unlock()
}

func mergeRuntimeGlobalEnv(envMap, injectionVars EnvMap) {
	runtimeGlobalEnv.mu.RLock()
	defer runtimeGlobalEnv.mu.RUnlock()

	for key, value := range runtimeGlobalEnv.values {
		envMap[key] = value
		if injectionVars != nil && !runtimeGlobalEnv.noInjectKeys[key] {
			injectionVars[key] = value
		}
	}
}

func runtimeGlobalEnvStamp() (uint64, time.Time) {
	runtimeGlobalEnv.mu.RLock()
	defer runtimeGlobalEnv.mu.RUnlock()
	return runtimeGlobalEnv.generation, runtimeGlobalEnv.updatedAt
}
