package templates

import (
	"bytes"
	"cmp"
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

	// limitedBuffer fails a custom template whose output outgrows maxRenderedEmailBytes, so repeated padding cannot exhaust memory.
	limitedBuffer struct {
		buf bytes.Buffer
	}
)

const (
	maxSubjectTemplateBytes = 1 << 10
	maxBodyTemplateBytes    = 64 << 10
	maxRenderedEmailBytes   = 1 << 20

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

// renderEmail applies the custom subject and body when set. A custom part that is empty, renders
// empty, or fails uses Arcane's own, so a broken template never stops an alert from going out.
// opts.Strict returns the failure instead.
func renderEmail(ctx context.Context, data emailData, opts notifications.EmailRenderOptions) (string, string, error) {
	subject, subjectErr := renderSubject(opts.Template.SubjectTemplate, data)
	body, bodyErr := renderBody(opts.Template.BodyTemplate, data)
	if err := errors.Join(subjectErr, bodyErr); err != nil {
		if opts.Strict {
			return "", "", err
		}
		slog.WarnContext(ctx, "Custom email template failed; using the default", "event", data.Event, "error", err)
	}
	subject = cmp.Or(subject, data.Subject)
	if body != "" {
		return subject, body, nil
	}

	var buf bytes.Buffer
	if err := emailTemplate.Execute(&buf, data); err != nil {
		return "", "", fmt.Errorf("failed to execute email template: %w", err)
	}
	return subject, buf.String(), nil
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > maxRenderedEmailBytes {
		return 0, fmt.Errorf("output exceeds %d KiB", maxRenderedEmailBytes>>10)
	}
	return b.buf.Write(p)
}

// renderSubject executes a subject template on one line, so a value cannot add mail headers.
// An empty result means the template has no subject for this event.
func renderSubject(source string, data emailData) (string, error) {
	if strings.TrimSpace(source) == "" {
		return "", nil
	}
	if len(source) > maxSubjectTemplateBytes {
		return "", fmt.Errorf("subject template exceeds %d bytes", maxSubjectTemplateBytes)
	}
	tmpl, err := texttemplate.New("subject").Parse(source)
	if err != nil {
		return "", fmt.Errorf("invalid subject template: %w", err)
	}
	var out limitedBuffer
	if execErr := tmpl.Execute(&out, data); execErr != nil {
		return "", fmt.Errorf("subject template failed: %w", execErr)
	}
	return strings.Join(strings.Fields(out.buf.String()), " "), nil
}

// renderBody executes an HTML body template; html/template escapes container names and other values.
// An empty result means the template has no body for this event.
func renderBody(source string, data emailData) (string, error) {
	if strings.TrimSpace(source) == "" {
		return "", nil
	}
	if len(source) > maxBodyTemplateBytes {
		return "", fmt.Errorf("body template exceeds %d KiB", maxBodyTemplateBytes>>10)
	}
	tmpl, err := htmltemplate.New("body").Parse(source)
	if err != nil {
		return "", fmt.Errorf("invalid body template: %w", err)
	}
	var out limitedBuffer
	if execErr := tmpl.Execute(&out, data); execErr != nil {
		return "", fmt.Errorf("body template failed: %w", execErr)
	}
	if strings.TrimSpace(out.buf.String()) == "" {
		return "", nil
	}
	return out.buf.String(), nil
}
