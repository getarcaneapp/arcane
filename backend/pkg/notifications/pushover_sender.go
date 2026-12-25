package notifications

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	shoutrrrTypes "github.com/nicholas-fedor/shoutrrr/pkg/types"
)

func BuildPushoverURL(config PushoverConfig) (string, error) {
	user := strings.TrimSpace(config.User)
	token := strings.TrimSpace(config.Token)

	if user == "" {
		return "", errors.New("pushover user key is required")
	}
	if token == "" {
		return "", errors.New("pushover token is required")
	}
	if config.Priority < -2 || config.Priority > 2 {
		return "", errors.New("pushover priority must be between -2 and 2")
	}

	q := url.Values{}
	devices := make([]string, 0, len(config.Devices))
	for _, device := range config.Devices {
		trimmed := strings.TrimSpace(device)
		if trimmed != "" {
			devices = append(devices, trimmed)
		}
	}
	if len(devices) > 0 {
		q.Set("devices", strings.Join(devices, ","))
	}
	if config.Priority != 0 && !config.AutoPriority {
		q.Set("priority", strconv.FormatInt(int64(config.Priority), 10))
	}
	if title := strings.TrimSpace(config.Title); title != "" {
		q.Set("title", title)
	}

	return (&url.URL{
		Scheme:   "pushover",
		Host:     user,
		User:     url.UserPassword("", token),
		RawQuery: q.Encode(),
	}).String(), nil
}

func SendPushover(ctx context.Context, config PushoverConfig, message string, level shoutrrrTypes.MessageLevel) error {
	if strings.TrimSpace(config.Token) == "" {
		return errors.New("pushover token is empty")
	}
	if strings.TrimSpace(config.User) == "" {
		return errors.New("pushover user key is empty")
	}
	if config.Priority < -2 || config.Priority > 2 {
		return errors.New("pushover priority must be between -2 and 2")
	}

	shoutrrrURL, err := BuildPushoverURL(config)
	if err != nil {
		return fmt.Errorf("failed to build shoutrrr Pushover URL: %w", err)
	}

	if config.AutoPriority {
		return sendShoutrrr(ctx, "Pushover", shoutrrrURL, message, &shoutrrrTypes.Params{shoutrrrTypes.LevelKey: level.String()})
	}
	return sendShoutrrr(ctx, "Pushover", shoutrrrURL, message, nil)
}
