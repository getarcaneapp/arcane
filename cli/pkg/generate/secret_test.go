package generate_test

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/go-openapi/testify/v2/require"
	"github.com/ofkm/cli"

	"getarcane.dev/cli/v3/pkg/generate"
)

func captureOutput(fn func() error) (string, error) {
	oldOut := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		return "", err
	}
	os.Stdout = w

	runErr := fn()

	_ = w.Close()
	os.Stdout = oldOut

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	_ = r.Close()
	return buf.String(), runErr
}

func TestSecretDefaultBase64(t *testing.T) {
	cmd := &cli.CLI{Name: "arcane", Commands: cli.Commands{generate.Command()}, Args: []string{"generate", "secret"}}

	out, err := captureOutput(func() error {
		_, err := cmd.Run(t.Context())
		return err
	})

	require.NoError(t, err,
		"command failed: %v", err)

	require.False(t, strings.Contains(out, "📋") || strings.Contains(out, "🐳") || strings.Contains(out, "🔢") || strings.Contains(out, "⚠️"),
		"output contains emoji/box characters: %q", out)

	require.Contains(t, out, "BASE64",
		"expected BASE64 header in output, got: %q", out)

	var encVal string
	for line := range strings.SplitSeq(out, "\n") {
		if after, ok := strings.CutPrefix(line, "ARCANE_ENCRYPTION_KEY="); ok {
			encVal = after
		}
	}

	require.NotEmpty(t, encVal,
		"missing ARCANE_ENCRYPTION_KEY in output: %q", out)
	require.NotContains(t, out, "JWT_SECRET",
		"JWT_SECRET is no longer emitted, got: %q", out)

	if b, decodeStringErr := base64.StdEncoding.DecodeString(encVal); decodeStringErr != nil {
		require.FailNowf(t, "unexpected failure", "ARCANE_ENCRYPTION_KEY is not valid base64: %v (value=%q)", decodeStringErr, encVal)
	} else if len(b) != 32 {
		require.Len(t, b, 32,
			"ARCANE_ENCRYPTION_KEY decoded length != 32 bytes: %d", len(b))
	}
}

func TestSecretAllFormatContainsSections(t *testing.T) {
	cmd := &cli.CLI{Name: "arcane", Commands: cli.Commands{generate.Command()}, Args: []string{"generate", "secret", "-f", "all"}}

	out, err := captureOutput(func() error {
		_, err := cmd.Run(t.Context())
		return err
	})

	require.NoError(t, err,
		"command failed: %v", err)

	require.False(t, strings.Contains(out, "📋") || strings.Contains(out, "🐳") || strings.Contains(out, "🔢") || strings.Contains(out, "⚠️"),
		"output contains emoji/box characters: %q", out)

	mustContain := []string{
		"ENV (.env) - recommended",
		"Docker Compose (environment block)",
		"HEX",
	}
	for _, s := range mustContain {
		require.Contains(t, out, s,
			"expected section %q not found in output:\n%s", s, out)
	}

	var hexEnc string
	for line := range strings.SplitSeq(out, "\n") {
		if after, ok := strings.CutPrefix(line, "ARCANE_ENCRYPTION_KEY="); ok {
			v := after
			// prefer hex if line length looks like hex (64 chars)
			if len(v) >= 64 {
				hexEnc = v
				continue
			}
		}
	}

	require.NotEmpty(t, hexEnc,
		"hex value not found in output:\n%s", out)
	require.NotContains(t, out, "JWT_SECRET",
		"JWT_SECRET is no longer emitted, got: %q", out)

	if b, decodeStringErr := hex.DecodeString(strings.TrimSpace(hexEnc)); decodeStringErr != nil {
		require.FailNowf(t, "unexpected failure", "ARCANE_ENCRYPTION_KEY hex decode failed: %v", decodeStringErr)
	} else if len(b) != 32 {
		require.Len(t, b, 32,
			"ARCANE_ENCRYPTION_KEY hex decoded length != 32: %d", len(b))
	}
}
