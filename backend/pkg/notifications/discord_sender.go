package notifications

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	shoutrrrTypes "github.com/nicholas-fedor/shoutrrr/pkg/types"
)

func BuildDiscordURL(config DiscordConfig) (string, error) {
	q := url.Values{"splitlines": {"no"}}
	if config.Username != "" {
		q.Set("username", config.Username)
	}
	if config.AvatarURL != "" {
		q.Set("avatar", config.AvatarURL)
	}

	return (&url.URL{
		Scheme:   "discord",
		User:     url.User(config.Token),
		Host:     config.WebhookID,
		RawQuery: q.Encode(),
	}).String(), nil
}

func SendDiscord(ctx context.Context, config DiscordConfig, title, message string, level shoutrrrTypes.MessageLevel) error {
	if config.WebhookID == "" {
		return errors.New("discord webhook ID is empty")
	}
	if config.Token == "" {
		return errors.New("discord token is empty")
	}

	shoutrrrURL, err := BuildDiscordURL(config)
	if err != nil {
		return fmt.Errorf("failed to build shoutrrr Discord URL: %w", err)
	}

	_, body, _ := strings.Cut(message, "\n")
	return sendShoutrrr(ctx, "Discord", shoutrrrURL, strings.TrimSpace(body), &shoutrrrTypes.Params{
		shoutrrrTypes.TitleKey: title,
		shoutrrrTypes.LevelKey: level.String(),
	})
}
