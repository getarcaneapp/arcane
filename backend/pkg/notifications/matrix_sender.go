package notifications

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	shoutrrrFormat "github.com/nicholas-fedor/shoutrrr/pkg/format"
	shoutrrrTypes "github.com/nicholas-fedor/shoutrrr/pkg/types"

	"getarcane.dev/arcane/v3/internal/common"
)

const matrixFormattedSizeLimit = 45_000

func BuildMatrixURL(config MatrixConfig) (string, error) {
	if config.Host == "" {
		return "", common.Classify(common.ErrValidation, errors.New("matrix host is required"))
	}

	var user *url.Userinfo
	if config.Password != "" {
		user = url.UserPassword(config.Username, config.Password)
	}

	host := config.Host
	if config.Port > 0 {
		host = fmt.Sprintf("%s:%d", host, config.Port)
	}

	q := url.Values{}
	if config.Rooms != "" {
		q.Set("rooms", config.Rooms)
	}
	if config.DisableTLSVerification {
		q.Set("disabletls", "yes")
	}
	if config.InsecureSkipVerify {
		q.Set("skiptlsverify", "yes")
	}

	return (&url.URL{
		Scheme:   "matrix",
		User:     user,
		Host:     host,
		RawQuery: strings.ReplaceAll(q.Encode(), "%21", "!"), // required by Matrix notification syntax
	}).String(), nil
}

func SendMatrix(ctx context.Context, config MatrixConfig, plain, markdown string) error {
	shoutrrrURL, err := BuildMatrixURL(config)
	if err != nil {
		return fmt.Errorf("failed to build shoutrrr Matrix URL: %w", err)
	}

	lines := strings.Split(markdown, "\n")
	for i, line := range lines {
		text := strings.TrimLeft(line, " \t")
		indent := strings.ReplaceAll(strings.TrimSuffix(line, text), "\t", "    ")
		lines[i] = strings.Repeat("\u00a0", len(indent)) + text
	}
	indented := strings.Join(lines, "\n")

	formatted, err := shoutrrrFormat.ConvertFormat(indented, "markdown", "html")
	if err != nil {
		return fmt.Errorf("failed to render Matrix message: %w", err)
	}
	if len(plain)+len(formatted) > matrixFormattedSizeLimit {
		return sendShoutrrr(ctx, "Matrix", shoutrrrURL, plain, &shoutrrrTypes.Params{"format": "Text"})
	}

	return sendShoutrrr(ctx, "Matrix", shoutrrrURL, indented, &shoutrrrTypes.Params{"format": "Markdown"})
}
