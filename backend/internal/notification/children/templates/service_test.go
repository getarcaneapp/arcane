package templates

import (
	"strings"
	"testing"

	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/arcane/v3/pkg/notifications"
	"getarcane.dev/types/v3"
)

func TestService_CustomEmailTemplate_EventScopedAndBounded(t *testing.T) {
	svc := NewService(func() string { return "https://arcane.example.com" })

	// A body for one event renders empty for the others, which keep Arcane's layout.
	scoped := types.EmailTemplate{BodyTemplate: `{{if eq .Event "auto_heal"}}<p>custom {{.Title}}</p>{{end}}`}
	require.NoError(t, svc.ValidateEmailTemplate(scoped))

	_, healed, err := svc.AutoHeal("Lab", "nginx").RenderEmail(t.Context(), notifications.EmailRenderOptions{Template: scoped, Strict: true})
	require.NoError(t, err)
	require.Equal(t, "<p>custom Container Auto-Healed</p>", healed)

	_, other, err := svc.TestEmail("Lab").RenderEmail(t.Context(), notifications.EmailRenderOptions{Template: scoped, Strict: true})
	require.NoError(t, err)
	require.Contains(t, other, "Open Arcane")

	huge := types.EmailTemplate{BodyTemplate: strings.Repeat(`{{printf "%1000000d" 1}}`, 2)}
	require.ErrorContains(t, svc.ValidateEmailTemplate(huge), "output exceeds")
}
