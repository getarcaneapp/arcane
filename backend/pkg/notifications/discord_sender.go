package notifications

import (
	"context"
	"errors"
	"fmt"

	"github.com/nicholas-fedor/shoutrrr/pkg/services/chat/discord"
)

func BuildDiscordURL(config DiscordConfig) (string, error) {
	discordConfig := &discord.Config{
		WebhookID: config.WebhookID,
		Token:     config.Token,
		Username:  config.Username,
		Avatar:    config.AvatarURL,
	}

	url := discordConfig.GetURL()
	return url.String(), nil
}

func SendDiscord(ctx context.Context, config DiscordConfig, message string) error {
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

	return sendShoutrrr(ctx, "Discord", shoutrrrURL, message, nil)
}
