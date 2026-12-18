package projects

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/types/v3"
)

type runtimeGlobalEnvState struct {
	values       EnvMap
	noInjectKeys map[string]bool
	updatedAt    time.Time
	unavailable  []string
	mu           sync.RWMutex
	generation   uint64
}

var runtimeGlobalEnv runtimeGlobalEnvState

// SetRuntimeGlobalEnv replaces the in-memory global variables (such as external
// secret provider entries) without writing them to disk. Deploys are refused
// while unavailable names secret providers whose values are missing.
func SetRuntimeGlobalEnv(vars []types.EnvVariable, unavailable []string) {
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
	runtimeGlobalEnv.unavailable = unavailable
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

// RuntimeGlobalEnvKeys returns the keys of KEY=VALUE entries that carry a secret provider value.
func RuntimeGlobalEnvKeys(env []string) []string {
	runtimeGlobalEnv.mu.RLock()
	defer runtimeGlobalEnv.mu.RUnlock()

	var keys []string
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		_, injected := runtimeGlobalEnv.values[key]
		if injected || slices.ContainsFunc(slices.Collect(maps.Values(runtimeGlobalEnv.values)), func(secret string) bool {
			// shortcut: values under 6 characters only match by key so ordinary values like "true" stay readable, lower the limit if short secrets show up.
			return len(secret) >= 6 && strings.Contains(value, secret)
		}) {
			keys = append(keys, key)
		}
	}
	return keys
}

// RequireRuntimeGlobalEnv stops a deploy that would substitute empty values for missing secret provider entries.
func RequireRuntimeGlobalEnv() error {
	runtimeGlobalEnv.mu.RLock()
	defer runtimeGlobalEnv.mu.RUnlock()
	if len(runtimeGlobalEnv.unavailable) == 0 {
		return nil
	}
	return common.Classify(common.ErrUnavailable, fmt.Errorf(
		"deploy refused because secret provider values are not loaded (%s); check the providers and retry",
		strings.Join(runtimeGlobalEnv.unavailable, ", "),
	))
}
