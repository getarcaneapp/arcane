package rustic

const (
	DefaultImage = "docker.io/getarcaneapp/rustic:v0.12.0"

	CacheVolume = "arcane-rustic-cache"

	// SecretsVolumePrefix names the short-lived volumes that hold a run's plain-text secrets.
	SecretsVolumePrefix = "arcane-rustic-secrets-"

	secretsDir = "arcane-secrets"
)
