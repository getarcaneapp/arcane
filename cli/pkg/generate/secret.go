package generate

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"
)

var secretFormats = []string{"base64", "hex", "env", "docker", "all"}

func newSecretCmd() *cli.Command {
	return &cli.Command{
		Name:     "secret",
		Synopsis: "Generate cryptographic secrets",
		Help:     `Generate a secure cryptographic secret for ARCANE_ENCRYPTION_KEY.`,
		Flags: cli.Flags{
			cli.Flag[string]{Name: "format", Short: "f", Default: "base64", Usage: "output format: " + strings.Join(secretFormats, ", ")},
			cli.Flag[int]{Name: "length", Short: "l", Default: 32, Usage: "secret length in bytes (default: 32 for AES-256)"},
		},
		Before: noArgs,
		Complete: func(cmd *cli.Context, _ string) []string {
			if len(cmd.RawArgs) > 0 && slices.Contains([]string{"--format", "-f"}, cmd.RawArgs[len(cmd.RawArgs)-1]) {
				return secretFormats
			}
			return nil
		},
		Run: func(cmd *cli.Context) error {
			opts := struct {
				format string
				length int
			}{
				format: cmd.Flag[string]("format"),
				length: cmd.Flag[int]("length"),
			}

			return generateSecrets(cmd, opts.format, opts.length)
		},
	}
}

func generateSecrets(cmd *cli.Context, secretFormat string, secretLength int) error {
	if !slices.Contains(secretFormats, secretFormat) {
		return fmt.Errorf("unknown format: %s (supported: %s)", secretFormat, strings.Join(secretFormats, ", "))
	}
	w := os.Stdout
	encryptionKey := make([]byte, secretLength)
	if _, err := rand.Read(encryptionKey); err != nil {
		return fmt.Errorf("failed to generate encryption key: %w", err)
	}

	if jsonOutput(cmd) {
		return printJSON(struct {
			EncryptionKey string `json:"encryptionKey"`
			Hex           string `json:"hex,omitempty"`
		}{
			EncryptionKey: kit.Ternary(secretFormat == "hex", hex.EncodeToString(encryptionKey), base64.StdEncoding.EncodeToString(encryptionKey)),
			Hex:           kit.Ternary(secretFormat == "all", hex.EncodeToString(encryptionKey), ""),
		})
	}
	switch secretFormat {
	case "base64":
		_, _ = fmt.Fprintln(w, "BASE64")
		_, _ = fmt.Fprintln(w, "------")
		_, _ = fmt.Fprintf(w, "ARCANE_ENCRYPTION_KEY=%s\n", base64.StdEncoding.EncodeToString(encryptionKey))
	case "hex":
		_, _ = fmt.Fprintln(w, "HEX")
		_, _ = fmt.Fprintln(w, "---")
		_, _ = fmt.Fprintf(w, "ARCANE_ENCRYPTION_KEY=%s\n", hex.EncodeToString(encryptionKey))
	case "env":
		_, _ = fmt.Fprintln(w, "ENV (.env) FORMAT")
		_, _ = fmt.Fprintln(w, "-------------------")
		_, _ = fmt.Fprintf(w, "ARCANE_ENCRYPTION_KEY=%s\n", base64.StdEncoding.EncodeToString(encryptionKey))
	case "docker":
		_, _ = fmt.Fprintln(w, "DOCKER COMPOSE ENVIRONMENT")
		_, _ = fmt.Fprintln(w, "--------------------------")
		_, _ = fmt.Fprintln(w, "environment:")
		_, _ = fmt.Fprintf(w, "  - ARCANE_ENCRYPTION_KEY=%s\n", base64.StdEncoding.EncodeToString(encryptionKey))
	case "all":
		_, _ = fmt.Fprintln(w, "Arcane cryptographic secrets")
		_, _ = fmt.Fprintln(w, "===========================")
		_, _ = fmt.Fprintln(w)

		_, _ = fmt.Fprintln(w, "ENV (.env) - recommended")
		_, _ = fmt.Fprintln(w, "------------------------")
		_, _ = fmt.Fprintf(w, "ARCANE_ENCRYPTION_KEY=%s\n", base64.StdEncoding.EncodeToString(encryptionKey))
		_, _ = fmt.Fprintln(w)

		_, _ = fmt.Fprintln(w, "Docker Compose (environment block)")
		_, _ = fmt.Fprintln(w, "-------------------------------")
		_, _ = fmt.Fprintln(w, "environment:")
		_, _ = fmt.Fprintf(w, "  - ARCANE_ENCRYPTION_KEY=%s\n", base64.StdEncoding.EncodeToString(encryptionKey))
		_, _ = fmt.Fprintln(w)

		_, _ = fmt.Fprintln(w, "HEX")
		_, _ = fmt.Fprintln(w, "---")
		_, _ = fmt.Fprintf(w, "ARCANE_ENCRYPTION_KEY=%s\n", hex.EncodeToString(encryptionKey))
		_, _ = fmt.Fprintln(w)
	}

	return nil
}
