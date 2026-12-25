package notifications

import (
	"strings"
	"testing"

	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/types/v3"
)

func TestNtfyImageUpdateTagUsesVersions(t *testing.T) {
	message := BuildImageUpdateNotificationMessage(
		MessageFormatNtfyMarkdown,
		"Local Docker",
		"example/app:1.2",
		&types.ImageUpdateResponse{
			HasUpdate:      true,
			UpdateType:     "tag",
			CurrentVersion: "1.2.3",
			LatestVersion:  "1.3.0",
			CurrentDigest:  "sha256:1111111111111111111111111111111111111111111111111111111111111111",
			LatestDigest:   "sha256:2222222222222222222222222222222222222222222222222222222222222222",
		},
	)

	require.Contains(t, message, "🔄 `1.2.3` → `1.3.0`")
	require.NotContains(t, message, "sha256:")
}

func TestBuildBatchImageUpdateNotificationMessage_ReleaseLinksByFormat(t *testing.T) {
	updates := map[string]*types.ImageUpdateResponse{
		"nginx:latest": {
			HasUpdate:     true,
			UpdateType:    "digest",
			CurrentDigest: "sha256:aaa",
			LatestDigest:  "sha256:bbb",
			ReleaseURL:    "https://github.com/nginx/nginx/releases",
		},
		"postgres:18": {
			HasUpdate:      true,
			UpdateType:     "tag",
			CurrentVersion: "17",
			LatestVersion:  "18",
		},
	}
	tests := []struct {
		format MessageFormat
		want   string
	}{
		{format: MessageFormatPlain, want: "• Latest: sha256:bbb\n• Release notes: https://github.com/nginx/nginx/releases\n\npostgres:18\n"},
		{format: MessageFormatMarkdown, want: "• **Release notes:** <https://github.com/nginx/nginx/releases>\n\n**postgres:18**\n"},
		{format: MessageFormatSlack, want: "• <https://github.com/nginx/nginx/releases|Release notes>\n\n*postgres:18*\n"},
		{format: MessageFormatHTML, want: "• <b>Release notes:</b> <a href=\"https://github.com/nginx/nginx/releases\">https://github.com/nginx/nginx/releases</a>\n\n<b>postgres:18</b>\n"},
	}
	for _, tt := range tests {
		t.Run(string(tt.format), func(t *testing.T) {
			enabled := BuildBatchImageUpdateNotificationMessage(tt.format, "Local Docker", updates, true)
			require.Contains(t, enabled, tt.want)
			require.Equal(t, 1, strings.Count(enabled, "Release notes"))
			require.NotContains(t, BuildBatchImageUpdateNotificationMessage(tt.format, "Local Docker", updates, false), "Release notes")
		})
	}
}
