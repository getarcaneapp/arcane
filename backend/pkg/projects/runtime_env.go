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
	builtins     EnvMap // Public interpolation values, not provider secrets.
	values       EnvMap
	noInjectKeys map[string]bool
	// retired holds values a refresh replaced, so containers still running them stay marked.
	// shortcut: kept in memory only and never trimmed, persist or cap it if rotations between restarts get large.
	retired     map[string]struct{}
	updatedAt   time.Time
	unavailable []string
	mu          sync.RWMutex
	generation  uint64
}

var runtimeGlobalEnv runtimeGlobalEnvState

// SetRuntimeGlobalEnv replaces the in-memory global variables (such as external
// secret provider entries) without writing them to disk. Deploys are refused
// while unavailable names secret providers whose values are missing.
func SetRuntimeGlobalEnv(vars []types.EnvVariable, unavailable []string) {
	builtins := make(EnvMap)
	values := make(EnvMap, len(vars))
	noInjectKeys := make(map[string]bool)
	for _, entry := range vars {
		key := strings.TrimSpace(entry.Key)
		if key == "" {
			continue
		}
		if entry.Builtin {
			builtins[key] = entry.Value
			continue
		}
		values[key] = entry.Value
		if entry.NoInject {
			noInjectKeys[key] = true
		}
	}

	runtimeGlobalEnv.mu.Lock()
	defer runtimeGlobalEnv.mu.Unlock()
	// Periodic re-syncs resend the same set; leaving the generation alone keeps cached compose projects valid.
	if runtimeGlobalEnv.generation > 0 && maps.Equal(runtimeGlobalEnv.builtins, builtins) && maps.Equal(runtimeGlobalEnv.values, values) &&
		maps.Equal(runtimeGlobalEnv.noInjectKeys, noInjectKeys) && slices.Equal(runtimeGlobalEnv.unavailable, unavailable) {
		return
	}
	current := slices.Collect(maps.Values(values))
	for _, old := range runtimeGlobalEnv.values {
		if !slices.Contains(current, old) {
			if runtimeGlobalEnv.retired == nil {
				runtimeGlobalEnv.retired = make(map[string]struct{})
			}
			runtimeGlobalEnv.retired[old] = struct{}{}
		}
	}
	runtimeGlobalEnv.builtins = builtins
	runtimeGlobalEnv.values = values
	runtimeGlobalEnv.noInjectKeys = noInjectKeys
	runtimeGlobalEnv.unavailable = unavailable
	runtimeGlobalEnv.updatedAt = time.Now()
	runtimeGlobalEnv.generation++
}

func mergeRuntimeGlobalEnv(envMap, injectionVars EnvMap) {
	runtimeGlobalEnv.mu.RLock()
	defer runtimeGlobalEnv.mu.RUnlock()

	maps.Copy(envMap, runtimeGlobalEnv.builtins)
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
		if runtimeGlobalEnvCarries(key, value) {
			keys = append(keys, key)
		}
	}
	return keys
}

// runtimeGlobalEnvCarries needs the caller to hold the read lock.
func runtimeGlobalEnvCarries(key, value string) bool {
	if _, injected := runtimeGlobalEnv.values[key]; injected {
		return true
	}
	// shortcut: values under 6 characters only match by key so ordinary values like "true" stay readable, lower the limit if short secrets show up.
	carries := func(secret string) bool { return len(secret) >= 6 && strings.Contains(value, secret) }
	for _, secret := range runtimeGlobalEnv.values {
		if carries(secret) {
			return true
		}
	}
	for secret := range runtimeGlobalEnv.retired {
		if carries(secret) {
			return true
		}
	}
	return false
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
