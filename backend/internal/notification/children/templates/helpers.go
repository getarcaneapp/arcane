package templates

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	htmltemplate "html/template"
	"log/slog"
	"strings"
	texttemplate "text/template"

	"getarcane.dev/arcane/v3/pkg/notifications"
)

type (
	emailRow struct {
		Label string
		Value string
	}

	// emailData is what both Arcane's layout and a custom template can use.
	emailData struct {
		// Subject is Arcane's own subject for the event, so a custom subject can wrap or reuse it.
		Subject     string
		Title       string
		Intro       string
		Environment string
		Event       string
		AppURL      string
		Rows        []emailRow
	}
)

const (
	maxSubjectTemplateBytes = 1 << 10
	maxBodyTemplateBytes    = 64 << 10

	// Test emails have no notification event of their own.
	testEmailEvent = "test"

	defaultSubjectTemplate = "{{.Subject}}"

	emailLayout = `<!DOCTYPE html>
<html>
<body style="font-family: Arial, Helvetica, sans-serif;">
<h2>{{.Title}}</h2>
{{if .Intro}}<p>{{.Intro}}</p>{{end}}
<table cellpadding="6" cellspacing="0" border="0">
{{range .Rows}}<tr><td><strong>{{.Label}}</strong></td><td>{{.Value}}</td></tr>
{{end}}</table>
<p><a href="{{.AppURL}}">Open Arcane</a></p>
</body>
</html>`
)

var (
	emailTemplate = htmltemplate.Must(htmltemplate.New("email").Parse(emailLayout))

	// sampleEmailData checks a custom template on save; it mirrors a metrics alert, which uses every field.
	sampleEmailData = emailData{
		Subject:     "[Local Docker] Metrics Alert: CPU usage 92.0%",
		Title:       "Metrics Alert",
		Intro:       "Above 90% for 5 minute(s).",
		Environment: "Local Docker",
		Event:       string(notifications.NotificationEventMetricsAlert),
		AppURL:      "https://arcane.example.com",
		Rows: []emailRow{
			{Label: "Environment", Value: "Local Docker"},
			{Label: "Metric", Value: "CPU usage"},
			{Label: "Value", Value: "92.0%"},
			{Label: "Threshold", Value: "90%"},
		},
	}
)

// renderEmail applies the custom subject and body when set. A custom part that fails falls back to
// Arcane's own unless opts.Strict is set, so a broken template never stops an alert from going out.
func renderEmail(ctx context.Context, data emailData, opts notifications.EmailRenderOptions) (string, string, error) {
	subject := data.Subject
	if rendered, ok, err := renderCustomPart(ctx, opts.Template.SubjectTemplate, data.Event, "subject", opts.Strict, func(src string) (string, error) {
		return renderSubject(src, data)
	}); err != nil {
		return "", "", err
	} else if ok {
		subject = rendered
	}

	if rendered, ok, err := renderCustomPart(ctx, opts.Template.BodyTemplate, data.Event, "body", opts.Strict, func(src string) (string, error) {
		return renderBody(src, data)
	}); err != nil {
		return "", "", err
	} else if ok {
		return subject, rendered, nil
	}

	var buf bytes.Buffer
	if err := emailTemplate.Execute(&buf, data); err != nil {
		return "", "", fmt.Errorf("failed to execute email template: %w", err)
	}
	return subject, buf.String(), nil
}

func renderCustomPart(
	ctx context.Context,
	source string,
	event string,
	part string,
	strict bool,
	render func(string) (string, error),
) (string, bool, error) {
	if strings.TrimSpace(source) == "" {
		return "", false, nil
	}
	rendered, err := render(source)
	if err == nil {
		return rendered, true, nil
	}
	if strict {
		return "", false, err
	}
	slog.WarnContext(ctx, "Custom email template failed; using the default", "part", part, "event", event, "error", err)
	return "", false, nil
}

// renderSubject executes a subject template on one line, so a value cannot add mail headers.
func renderSubject(source string, data emailData) (string, error) {
	if len(source) > maxSubjectTemplateBytes {
		return "", fmt.Errorf("subject template exceeds %d bytes", maxSubjectTemplateBytes)
	}
	tmpl, err := texttemplate.New("subject").Parse(source)
	if err != nil {
		return "", fmt.Errorf("invalid subject template: %w", err)
	}
	var buf bytes.Buffer
	if execErr := tmpl.Execute(&buf, data); execErr != nil {
		return "", fmt.Errorf("subject template failed: %w", execErr)
	}
	subject := strings.Join(strings.Fields(buf.String()), " ")
	if subject == "" {
		return "", errors.New("subject template rendered an empty subject")
	}
	return subject, nil
}

// renderBody executes an HTML body template; html/template escapes container names and other values.
func renderBody(source string, data emailData) (string, error) {
	if len(source) > maxBodyTemplateBytes {
		return "", fmt.Errorf("body template exceeds %d KiB", maxBodyTemplateBytes>>10)
	}
	tmpl, err := htmltemplate.New("body").Parse(source)
	if err != nil {
		return "", fmt.Errorf("invalid body template: %w", err)
	}
	var buf bytes.Buffer
	if execErr := tmpl.Execute(&buf, data); execErr != nil {
		return "", fmt.Errorf("body template failed: %w", execErr)
	}
	// A body that only renders for some events would otherwise send those others blank.
	if strings.TrimSpace(buf.String()) == "" {
		return "", errors.New("body template rendered an empty email")
	}
	return buf.String(), nil
}
