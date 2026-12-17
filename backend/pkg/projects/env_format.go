package projects

import (
	"fmt"
	"io"
	"strings"

	"github.com/compose-spec/compose-go/v2/dotenv"
	"github.com/docker/cli/pkg/kvfile"
)

// rawEnvFileFormat is the env_file "format: raw" value from the Compose specification.
const rawEnvFileFormat = "raw"

// compose-go only knows the ".env" format unless callers register more. The
// docker compose CLI registers "raw" in its own main package, which library
// users such as Arcane never run.
func init() {
	dotenv.RegisterFormat(rawEnvFileFormat, rawEnv)
}

// rawEnv loads an env_file with the parser used by `docker run --env-file`,
// without interpolating or evaluating values. It mirrors the docker compose CLI.
func rawEnv(r io.Reader, filename string, vars map[string]string, lookup func(key string) (string, bool)) error {
	lines, err := kvfile.ParseFromReader(r, lookup)
	if err != nil {
		return fmt.Errorf("failed to parse env_file %s: %w", filename, err)
	}
	for _, line := range lines {
		key, value, _ := strings.Cut(line, "=")
		vars[key] = value
	}
	return nil
}
