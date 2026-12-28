package notifications

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/mail"
	"regexp"

	shoutrrrTypes "github.com/nicholas-fedor/shoutrrr/pkg/types"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/types/v3"
)

type (
	// EmailRenderOptions controls custom email template rendering.
	EmailRenderOptions struct {
		Template types.EmailTemplate
		// Strict returns an error when a custom part fails instead of falling back to the default.
		Strict bool
	}

	Content struct {
		Text   map[MessageFormat]string
		AppURL string

		// RenderEmail falls back to the default subject and layout for any part of opts.Template that is empty or fails unless opts.Strict is set.
		RenderEmail func(ctx context.Context, opts EmailRenderOptions) (subject, html string, err error)

		Vars      map[string]string
		Title     string
		NtfyTitle string

		DefaultTitle         string
		Level                shoutrrrTypes.MessageLevel
		RequireNtfyTopic     bool
		ValidatePushoverUser bool
	}

	delivererFunc func(ctx context.Context, config database.JSON, c Content) error

	deliveryError struct {
		err     error
		message string
	}
)

var (
	providerDeliverers = map[NotificationProvider]delivererFunc{
		NotificationProviderDiscord:    deliverDiscord,
		NotificationProviderEmail:      deliverEmail,
		NotificationProviderTelegram:   deliverTelegram,
		NotificationProviderSignal:     deliverSignal,
		NotificationProviderSlack:      deliverSlack,
		NotificationProviderNtfy:       deliverNtfy,
		NotificationProviderPushover:   deliverPushover,
		NotificationProviderGotify:     deliverGotify,
		NotificationProviderMatrix:     deliverMatrix,
		NotificationProviderGoogleChat: deliverGoogleChat,
		NotificationProviderGeneric:    deliverGeneric,
	}

	webhookURL = regexp.MustCompile(`(https?://)(?:[^@/?#\s"']*@)?([^/?#\s"']+)[^\s"']*`)
)

func Deliver(ctx context.Context, provider NotificationProvider, config database.JSON, c Content) (handled bool, err error) {
	deliver, ok := providerDeliverers[provider]
	if !ok {
		return false, nil
	}
	if deliverErr := deliver(ctx, config, c); deliverErr != nil {
		return true, deliveryError{message: webhookURL.ReplaceAllString(deliverErr.Error(), "${1}${2}"), err: deliverErr}
	}
	return true, nil
}

func (e deliveryError) Error() string { return e.message }

func (e deliveryError) Unwrap() error { return e.err }

func deliverDiscord(ctx context.Context, config database.JSON, c Content) error {
	discordConfig, err := DecodeConfig[DiscordConfig](config, "Discord")
	if err != nil {
		return err
	}
	if discordConfig.WebhookID == "" || discordConfig.Token == "" {
		return common.Classify(common.ErrValidation, errors.New("discord webhook ID or token not configured"))
	}
	if decryptStringCredentialErr := DecryptStringCredential(&discordConfig.Token); decryptStringCredentialErr != nil {
		return decryptStringCredentialErr
	}
	if sendDiscordErr := SendDiscord(ctx, discordConfig, c.DefaultTitle, c.Text[MessageFormatMarkdown], c.Level); sendDiscordErr != nil {
		return fmt.Errorf("failed to send Discord notification: %w", sendDiscordErr)
	}
	return nil
}

func ValidateEmailAddresses(config EmailConfig) error {
	if _, err := mail.ParseAddress(config.FromAddress); err != nil {
		return &types.FieldError{Field: "fromAddress", Err: fmt.Errorf("invalid from address: %w", err)}
	}
	for _, addr := range config.ToAddresses {
		if _, err := mail.ParseAddress(addr); err != nil {
			return &types.FieldError{Field: "toAddresses", Err: fmt.Errorf("invalid to address %s: %w", addr, err)}
		}
	}
	return nil
}

func deliverEmail(ctx context.Context, config database.JSON, c Content) error {
	emailConfig, err := DecodeConfig[EmailConfig](config, "email")
	if err != nil {
		return err
	}
	if emailConfig.SMTPHost == "" || emailConfig.SMTPPort == 0 {
		return common.Classify(common.ErrValidation, errors.New("SMTP host or port not configured"))
	}
	if len(emailConfig.ToAddresses) == 0 {
		return common.Classify(common.ErrValidation, errors.New("no recipient email addresses configured"))
	}
	if validateErr := ValidateEmailAddresses(emailConfig); validateErr != nil {
		return validateErr
	}
	if decryptStringCredentialErr := DecryptStringCredential(&emailConfig.SMTPPassword); decryptStringCredentialErr != nil {
		return decryptStringCredentialErr
	}
	if c.RenderEmail == nil {
		return errors.New("email rendering not configured for this notification")
	}
	subject, htmlBody, err := c.RenderEmail(ctx, EmailRenderOptions{Template: emailConfig.EmailTemplate})
	if err != nil {
		return err
	}
	if sendEmailErr := sendEmail(ctx, emailConfig, subject, htmlBody, c.Text[MessageFormatPlain], smtpBuildOptionsFromContext(ctx)); sendEmailErr != nil {
		return fmt.Errorf("failed to send email: %w", sendEmailErr)
	}
	return nil
}

func deliverTelegram(ctx context.Context, config database.JSON, c Content) error {
	telegramConfig, err := DecodeConfig[TelegramConfig](config, "Telegram")
	if err != nil {
		return err
	}
	if telegramConfig.BotToken == "" {
		return common.Classify(common.ErrValidation, errors.New("telegram bot token not configured"))
	}
	if len(telegramConfig.ChatIDs) == 0 {
		return common.Classify(common.ErrValidation, errors.New("no telegram chat IDs configured"))
	}
	if decryptStringCredentialErr := DecryptStringCredential(&telegramConfig.BotToken); decryptStringCredentialErr != nil {
		return decryptStringCredentialErr
	}
	telegramConfig.ParseMode = cmp.Or(telegramConfig.ParseMode, "HTML")
	if sendTelegramErr := SendTelegram(ctx, telegramConfig, c.Text[MessageFormatHTML]); sendTelegramErr != nil {
		return fmt.Errorf("failed to send Telegram notification: %w", sendTelegramErr)
	}
	return nil
}

func deliverSignal(ctx context.Context, config database.JSON, c Content) error {
	signalConfig, err := DecodeConfig[SignalConfig](config, "Signal")
	if err != nil {
		return err
	}
	if signalConfig.Host == "" || signalConfig.Port == 0 || signalConfig.Source == "" || len(signalConfig.Recipients) == 0 {
		return common.Classify(common.ErrValidation, errors.New("signal not fully configured"))
	}
	hasBasicAuth := signalConfig.User != "" && signalConfig.Password != ""
	hasTokenAuth := signalConfig.Token != ""
	if !hasBasicAuth && !hasTokenAuth {
		return common.Classify(common.ErrValidation, errors.New("signal requires either basic auth (user/password) or token authentication"))
	}
	if hasBasicAuth && hasTokenAuth {
		return common.Classify(common.ErrValidation, errors.New("signal cannot use both basic auth and token authentication simultaneously"))
	}
	if decryptStringCredentialErr := DecryptStringCredential(&signalConfig.Password); decryptStringCredentialErr != nil {
		return decryptStringCredentialErr
	}
	if decryptStringCredentialErr2 := DecryptStringCredential(&signalConfig.Token); decryptStringCredentialErr2 != nil {
		return decryptStringCredentialErr2
	}
	if sendSignalErr := SendSignal(ctx, signalConfig, c.Text[MessageFormatPlain]); sendSignalErr != nil {
		return fmt.Errorf("failed to send Signal notification: %w", sendSignalErr)
	}
	return nil
}

func deliverSlack(ctx context.Context, config database.JSON, c Content) error {
	slackConfig, err := PrepareSlackConfig(config, "Slack")
	if err != nil {
		return err
	}
	if sendSlackErr := SendSlack(ctx, slackConfig, c.Text[MessageFormatSlack]); sendSlackErr != nil {
		return fmt.Errorf("failed to send Slack notification: %w", sendSlackErr)
	}
	return nil
}

func deliverNtfy(ctx context.Context, config database.JSON, c Content) error {
	ntfyConfig, err := PrepareNtfyConfig(config, "Ntfy")
	if err != nil {
		return err
	}
	if c.RequireNtfyTopic && ntfyConfig.Topic == "" {
		return common.Classify(common.ErrValidation, errors.New("ntfy topic is required"))
	}
	ntfyConfig.Title = cmp.Or(ntfyConfig.Title, c.NtfyTitle)
	ntfyConfig.AppURL = c.AppURL
	if sendNtfyErr := SendNtfy(ctx, ntfyConfig, c.Text[MessageFormatNtfyMarkdown], c.Level); sendNtfyErr != nil {
		return fmt.Errorf("failed to send Ntfy notification: %w", sendNtfyErr)
	}
	return nil
}

func deliverPushover(ctx context.Context, config database.JSON, c Content) error {
	pushoverConfig, err := PrepareConfig[PushoverConfig](config, "Pushover", func(cfg *PushoverConfig) *string { return &cfg.Token })
	if err != nil {
		return err
	}
	if c.ValidatePushoverUser {
		if pushoverConfig.Token == "" {
			return common.Classify(common.ErrValidation, errors.New("pushover API token not configured"))
		}
		if pushoverConfig.User == "" {
			return common.Classify(common.ErrValidation, errors.New("pushover user key not configured"))
		}
	}
	pushoverConfig.Title = cmp.Or(pushoverConfig.Title, c.DefaultTitle)
	if sendPushoverErr := SendPushover(ctx, pushoverConfig, c.Text[MessageFormatPlain], c.Level); sendPushoverErr != nil {
		return fmt.Errorf("failed to send Pushover notification: %w", sendPushoverErr)
	}
	return nil
}

func deliverGotify(ctx context.Context, config database.JSON, c Content) error {
	gotifyConfig, err := PrepareConfig[GotifyConfig](config, "Gotify", func(cfg *GotifyConfig) *string { return &cfg.Token })
	if err != nil {
		return err
	}
	gotifyConfig.Title = cmp.Or(gotifyConfig.Title, c.DefaultTitle)
	if sendGotifyErr := SendGotify(ctx, gotifyConfig, c.Text[MessageFormatPlain], c.Level); sendGotifyErr != nil {
		return fmt.Errorf("failed to send Gotify notification: %w", sendGotifyErr)
	}
	return nil
}

func deliverMatrix(ctx context.Context, config database.JSON, c Content) error {
	matrixConfig, err := PrepareConfig[MatrixConfig](config, "Matrix", func(cfg *MatrixConfig) *string { return &cfg.Password })
	if err != nil {
		return err
	}
	if sendMatrixErr := SendMatrix(ctx, matrixConfig, c.Text[MessageFormatPlain], c.Text[MessageFormatMarkdown]); sendMatrixErr != nil {
		return fmt.Errorf("failed to send Matrix notification: %w", sendMatrixErr)
	}
	return nil
}

func deliverGoogleChat(ctx context.Context, config database.JSON, c Content) error {
	googleChatConfig, err := DecodeConfig[GoogleChatConfig](config, "Google Chat")
	if err != nil {
		return err
	}
	if googleChatConfig.WebhookURL == "" {
		return common.Classify(common.ErrValidation, errors.New("google chat webhook URL not configured"))
	}
	if decryptStringCredentialErr := DecryptStringCredential(&googleChatConfig.WebhookURL); decryptStringCredentialErr != nil {
		return decryptStringCredentialErr
	}
	if sendGoogleChatErr := SendGoogleChat(ctx, googleChatConfig, c.Text[MessageFormatPlain]); sendGoogleChatErr != nil {
		return fmt.Errorf("failed to send Google Chat notification: %w", sendGoogleChatErr)
	}
	return nil
}

func deliverGeneric(ctx context.Context, config database.JSON, c Content) error {
	genericConfig, err := DecodeConfig[GenericConfig](config, "Generic")
	if err != nil {
		return err
	}
	if genericConfig.WebhookURL == "" {
		return common.Classify(common.ErrValidation, errors.New("webhook URL not configured"))
	}
	if sendGenericWithTitleErr := SendGenericWithTitle(ctx, genericConfig, c.Title, c.Text[MessageFormatPlain], c.Vars); sendGenericWithTitleErr != nil {
		return fmt.Errorf("failed to send Generic webhook notification: %w", sendGenericWithTitleErr)
	}
	return nil
}

func TextByFormat(build func(MessageFormat) string) map[MessageFormat]string {
	formats := []MessageFormat{
		MessageFormatMarkdown,
		MessageFormatNtfyMarkdown,
		MessageFormatHTML,
		MessageFormatSlack,
		MessageFormatPlain,
	}
	text := make(map[MessageFormat]string, len(formats))
	for _, format := range formats {
		text[format] = build(format)
	}
	return text
}
