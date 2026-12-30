package rustic

import (
	"runtime"

	kit "kit.getarcane.app"
)

const (
	CacheVolume = "arcane-rustic-cache"

	// SecretsVolumePrefix names the short-lived volumes that hold a run's plain-text secrets.
	SecretsVolumePrefix = "arcane-rustic-secrets-"

	secretsDir = "arcane-secrets"
)

// DefaultImage is published by getarcaneapp/tools for Windows, where upstream has no image.
var DefaultImage = "ghcr.io/" + kit.Ternary(runtime.GOOS == "windows", "getarcaneapp", "rustic-rs") + "/rustic:v0.12.0"
