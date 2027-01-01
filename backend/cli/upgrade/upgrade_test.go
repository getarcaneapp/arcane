package upgrade

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"

	mobyClient "github.com/moby/moby/client"

	"kit.getarcane.app/updater/labels"

	"getarcane.dev/arcane/v3/pkg/selfcontainer"
)

func TestNormalizeRecreatedArcaneLabels(t *testing.T) {
	tests := []struct {
		labels     map[string]string
		want       map[string]string
		wantSource map[string]string
		name       string
	}{
		{
			name: "legacy server gains current Arcane label",
			labels: map[string]string{
				labels.LabelArcaneLegacyServer: "true",
				labels.LabelUpdater:            "false",
				"com.example.unrelated":        "keep",
			},
			want: map[string]string{
				labels.LabelArcaneLegacyServer: "true",
				labels.LabelArcane:             "true",
				labels.LabelUpdater:            "false",
				"com.example.unrelated":        "keep",
			},
			wantSource: map[string]string{
				labels.LabelArcaneLegacyServer: "true",
				labels.LabelUpdater:            "false",
				"com.example.unrelated":        "keep",
			},
		},
		{
			name: "agent gains current Arcane label",
			labels: map[string]string{
				labels.LabelArcaneAgent: "true",
			},
			want: map[string]string{
				labels.LabelArcane:      "true",
				labels.LabelArcaneAgent: "true",
			},
			wantSource: map[string]string{
				labels.LabelArcaneAgent: "true",
			},
		},
		{
			name: "unrelated labels are preserved without Arcane label",
			labels: map[string]string{
				"com.example.unrelated": "keep",
			},
			want: map[string]string{
				"com.example.unrelated": "keep",
			},
			wantSource: map[string]string{
				"com.example.unrelated": "keep",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := normalizeRecreatedArcaneLabels(tt.labels)

			require.Equal(t, tt.want, got)
			require.Equal(t, tt.wantSource, tt.labels)
		})
	}
}

func TestRefreshRecreatedImageLabels(t *testing.T) {
	containerLabels := map[string]string{
		"ORG.OPENCONTAINERS.IMAGE.VERSION":  "v2.6.0-next.30",
		"org.opencontainers.image.revision": "old-revision",
		"org.opencontainers.image.authors":  "https://container.example/override",
		"com.docker.compose.image":          "sha256:old-image",
		"com.docker.compose.project":        "arcane",
		labels.LabelArcane:                  "true",
		labels.LabelUpdater:                 "false",
		"com.example.custom":                "keep",
	}
	originalContainerLabels := map[string]string{
		"ORG.OPENCONTAINERS.IMAGE.VERSION":  "v2.6.0-next.30",
		"org.opencontainers.image.revision": "old-revision",
		"org.opencontainers.image.authors":  "https://container.example/override",
		"com.docker.compose.image":          "sha256:old-image",
		"com.docker.compose.project":        "arcane",
		labels.LabelArcane:                  "true",
		labels.LabelUpdater:                 "false",
		"com.example.custom":                "keep",
	}
	targetImageLabels := map[string]string{
		"org.opencontainers.image.version":  "v2.7.0-next.17",
		"org.opencontainers.image.revision": "new-revision",
		"org.opencontainers.image.authors":  "new-author",
		"org.opencontainers.image.title":    "Arcane",
		"com.example.image":                 "must-not-be-copied",
	}
	previousImageLabels := map[string]string{
		"org.opencontainers.image.version":  "v2.6.0-next.30",
		"org.opencontainers.image.revision": "old-revision",
		"org.opencontainers.image.authors":  "old-author",
	}

	got := refreshRecreatedImageLabels(containerLabels, previousImageLabels, targetImageLabels, "sha256:new-image")

	require.Equal(t, map[string]string{
		"org.opencontainers.image.version":  "v2.7.0-next.17",
		"org.opencontainers.image.revision": "new-revision",
		"org.opencontainers.image.authors":  "https://container.example/override",
		"org.opencontainers.image.title":    "Arcane",
		"com.docker.compose.image":          "sha256:new-image",
		"com.docker.compose.project":        "arcane",
		labels.LabelArcane:                  "true",
		labels.LabelUpdater:                 "false",
		"com.example.custom":                "keep",
	}, got)
	require.Equal(t, originalContainerLabels, containerLabels)
}

func TestRefreshRecreatedContainerLabelsInternalPreservesLabelsWhenTargetInspectFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/images/target:latest/json",
			"unexpected Docker API request: %s %s", r.Method, r.URL.Path)

		http.Error(w, "target inspect failed", http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)

	dockerClient, err := mobyClient.New(
		mobyClient.WithHost("tcp://"+strings.TrimPrefix(server.URL, "http://")),
		mobyClient.WithAPIVersion("1.41"),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = dockerClient.Close() })

	containerLabels := map[string]string{
		"org.opencontainers.image.version": "v2.6.0-next.30",
		"org.opencontainers.image.authors": "operator",
		"com.docker.compose.image":         "sha256:old-image",
	}

	got := refreshRecreatedContainerLabels(
		t.Context(),
		dockerClient,
		containerLabels,
		"sha256:old-image",
		"target:latest",
	)

	require.Equal(t, containerLabels, got)
	got["org.opencontainers.image.version"] = "changed"
	require.Equal(t, "v2.6.0-next.30", containerLabels["org.opencontainers.image.version"])
}

func TestApplyRecoveredEnvironmentRenamesLegacyKeys(t *testing.T) {
	result := applyRecoveredEnvironment([]string{
		"PORT=4000",
		"ENCRYPTION_KEY_FILE=/run/secrets/key",
		"AGENT_TOKEN__FILE=/run/secrets/agent",
		"TLS_CERT_FILE=/certs/tls.crt",
		"LOG_LEVEL=debug",
		"ARCANE_LOG_LEVEL=info",
		"PUID=1000",
	}, nil)

	require.ElementsMatch(t, []string{
		"ARCANE_PORT=4000",
		"ARCANE_ENCRYPTION_KEY_FILE=/run/secrets/key",
		"ARCANE_AGENT_TOKEN__FILE=/run/secrets/agent",
		"ARCANE_TLS_CERT_FILE=/certs/tls.crt",
		"LOG_LEVEL=debug",
		"ARCANE_LOG_LEVEL=info",
		"PUID=1000",
	}, result)
}

func TestPrepareUpgradeImage(t *testing.T) {
	const (
		selected = "registry.example.com/private/manager:latest"
		frozen   = "registry.example.com/private/manager@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		imageID  = "sha256:local"
	)
	for _, tt := range []struct {
		name, ref, expectedID string
		wantPull, wantTag     bool
	}{
		{name: "self-upgrade uses the local image", ref: selected, expectedID: imageID},
		{name: "self-upgrade tags the local digest", ref: frozen, expectedID: imageID, wantTag: true},
		{name: "rejects a changed tag", ref: selected, expectedID: "sha256:other"},
		{name: "rejects a changed digest before tagging", ref: frozen, expectedID: "sha256:other"},
		{name: "CLI pulls the selected image", ref: selected, wantPull: true},
		{name: "CLI pulls and tags the digest", ref: frozen, wantPull: true, wantTag: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(selfcontainer.UpgradeImageIDEnv, tt.expectedID)
			var pulled, tagged atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/images/create"):
					pulled.Store(true)
					if !tt.wantPull {
						http.Error(w, "pull access denied", http.StatusUnauthorized)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					_, err := w.Write([]byte(`{"status":"Downloaded"}`))
					assert.NoError(t, err)
				case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/images/"+frozen+"/tag"):
					assert.Equal(t, "registry.example.com/private/manager", r.URL.Query().Get("repo"))
					assert.Equal(t, "latest", r.URL.Query().Get("tag"))
					tagged.Store(true)
					w.WriteHeader(http.StatusCreated)
				case r.Method == http.MethodGet && (strings.HasSuffix(r.URL.Path, "/images/"+tt.ref+"/json") ||
					tagged.Load() && strings.HasSuffix(r.URL.Path, "/images/"+selected+"/json")):
					w.Header().Set("Content-Type", "application/json")
					_, err := w.Write([]byte(`{"Id":"` + imageID + `"}`))
					assert.NoError(t, err)
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(server.Close)
			dockerClient, err := mobyClient.New(
				mobyClient.WithHost("tcp://"+strings.TrimPrefix(server.URL, "http://")),
				mobyClient.WithAPIVersion("1.41"),
			)
			require.NoError(t, err)
			t.Cleanup(func() { _ = dockerClient.Close() })

			got, err := prepareUpgradeImage(t.Context(), dockerClient, tt.ref, selected)
			require.Equal(t, tt.wantPull, pulled.Load())
			require.Equal(t, tt.wantTag, tagged.Load())
			if tt.expectedID == "sha256:other" {
				require.ErrorContains(t, err, "expected "+tt.expectedID)
				require.Empty(t, got)
				return
			}
			require.NoError(t, err)
			require.Equal(t, imageID, got)
		})
	}
}
