package generate

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"

	"github.com/ofkm/cli"
)

const (
	apiKeyPrefix = "arc_"
	apiKeyLength = 32
)

func newAPIKeyCmd() *cli.Command {
	return &cli.Command{
		Name:     "apikey",
		Aliases:  []string{"api-key"},
		Synopsis: "Generate a static admin API key",
		Help:     `Generate a static Arcane API key suitable for ARCANE_ADMIN_STATIC_API_KEY. This is just a local generation, nothing is stored to the database with these commands.`,
		Before:   noArgs,
		Run: func(cmd *cli.Context) error {
			apiKey, err := GenerateAPIKey()
			if err != nil {
				return err
			}
			if jsonOutput(cmd) {
				return printJSON(struct {
					Key string `json:"key"`
				}{Key: apiKey})
			}
			_, _ = fmt.Fprintln(os.Stdout, apiKey)
			return nil
		},
	}
}

func GenerateAPIKey() (string, error) {
	keyBytes := make([]byte, apiKeyLength)
	if _, err := rand.Read(keyBytes); err != nil {
		return "", fmt.Errorf("failed to generate API key: %w", err)
	}

	return apiKeyPrefix + hex.EncodeToString(keyBytes), nil
}
