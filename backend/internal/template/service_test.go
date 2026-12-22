package template

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	kit "kit.getarcane.app"
	"kit.getarcane.app/cache"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

func setupTemplateServiceTestDB(t *testing.T) *database.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&TemplateRegistry{}, &ComposeTemplate{}))

	return &database.DB{DB: db}
}

func setTestWorkingDir(t *testing.T, dir string) {
	t.Helper()

	originalDir, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(dir))

	t.Cleanup(func() {
		require.NoError(t, os.Chdir(originalDir))
	})
}

func makePublicTestClient(t *testing.T, server *httptest.Server) (*http.Client, httpx.LookupIPFunc, string) {
	t.Helper()

	parsedURL, err := url.Parse(server.URL)
	require.NoError(t, err)

	listenerAddr := server.Listener.Addr().String()
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		dialer := &net.Dialer{}
		return dialer.DialContext(ctx, network, listenerAddr)
	}

	client := &http.Client{
		Transport: transport,
		Timeout:   10 * time.Second,
	}

	lookupIP := func(ctx context.Context, host string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("93.184.216.34")}, nil
	}

	baseURL := "http://templates.example.test:" + parsedURL.Port()
	return client, lookupIP, baseURL
}

func TestFetchRegistryTemplates_ReusesCachedIconsOnNotModified(t *testing.T) {
	var composeHits atomic.Int32
	var composeURL string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/registry.json":
			if r.Header.Get("If-Modified-Since") != "" {
				w.WriteHeader(http.StatusNotModified)
				return
			}

			w.Header().Set("Last-Modified", "Mon, 02 Jan 2006 15:04:05 GMT")
			_, _ = w.Write([]byte(`{
  "name": "Demo Registry",
  "description": "Registry used in tests",
  "version": "1.0.0",
  "author": "Arcane",
  "templates": [
    {
      "id": "good",
      "name": "Good Template",
      "description": "Has a registry icon",
      "version": "1.0.0",
      "author": "Arcane",
      "compose_url": "` + composeURL + `",
      "env_url": "",
      "documentation_url": "",
      "icon_url": "https://cdn.example/good.png",
      "tags": ["demo"]
    },
    {
      "id": "plain",
      "name": "Plain Template",
      "description": "Only has a compose icon",
      "version": "1.0.0",
      "author": "Arcane",
      "compose_url": "` + composeURL + `",
      "env_url": "",
      "documentation_url": "",
      "tags": ["demo"]
    }
  ]
}`))
		case "/compose.yml":
			composeHits.Add(1)
			_, _ = w.Write([]byte(`x-arcane:
  icon: https://cdn.example/compose.png
services:
  app:
    image: nginx:alpine
`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, lookupIP, baseURL := makePublicTestClient(t, server)
	registryURL := baseURL + "/registry.json"
	composeURL = baseURL + "/compose.yml"

	service := &TemplateService{
		httpClient:        client,
		lookupIP:          lookupIP,
		registryFetchMeta: make(map[string]*registryFetchMeta),
	}
	registry := &TemplateRegistry{
		ID:      "reg-1",
		Name:    "Demo Registry",
		URL:     registryURL,
		Enabled: true,
	}

	templates, err := service.fetchRegistryTemplates(t.Context(), registry, service.remoteGeneration.Load())
	require.NoError(t, err)
	require.Len(t, templates, 2)
	require.NotNil(t, templates[0].Metadata)
	require.NotNil(t, templates[0].Metadata.IconURL)
	require.Equal(t, "https://cdn.example/good.png", *templates[0].Metadata.IconURL)
	require.Nil(t, templates[1].Metadata.IconURL)

	cachedTemplates, err := service.fetchRegistryTemplates(t.Context(), registry, service.remoteGeneration.Load())
	require.NoError(t, err)
	require.Len(t, cachedTemplates, 2)
	require.NotNil(t, cachedTemplates[0].Metadata)
	require.NotNil(t, cachedTemplates[0].Metadata.IconURL)
	require.Equal(t, "https://cdn.example/good.png", *cachedTemplates[0].Metadata.IconURL)
	require.Zero(t, composeHits.Load())
}

func TestDownloadTemplate_PreservesIconURL(t *testing.T) {
	tempDir := t.TempDir()
	setTestWorkingDir(t, tempDir)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/compose.yaml":
			_, _ = w.Write([]byte(`services:
  app:
    image: nginx:alpine
`))
		case "/template.env":
			_, _ = w.Write([]byte("APP_PORT=8080\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, lookupIP, baseURL := makePublicTestClient(t, server)

	settingsSvc := minimalSettingsServiceForTest(t)
	require.NoError(t, settingsSvc.UpdateSetting(t.Context(), "templatesDirectory", filepath.Join(tempDir, "templates")))

	service := &TemplateService{
		db:                setupTemplateServiceTestDB(t),
		httpClient:        client,
		lookupIP:          lookupIP,
		settingsService:   settingsSvc,
		registryFetchMeta: make(map[string]*registryFetchMeta),
	}

	remoteTemplate := &ComposeTemplate{
		ID:          "remote:reg-1:demo",
		Name:        "Demo Template",
		Description: "Remote template",
		IsRemote:    true,
		IsCustom:    false,
		RegistryID:  kit.NonZeroPtr(strings.TrimSpace("reg-1")),
		Metadata: &ComposeTemplateMetadata{
			RemoteURL:       kit.NonZeroPtr(strings.TrimSpace(baseURL + "/compose.yaml")),
			EnvURL:          kit.NonZeroPtr(strings.TrimSpace(baseURL + "/template.env")),
			IconURL:         kit.NonZeroPtr(strings.TrimSpace("https://cdn.example/download.png")),
			RegistryIconURL: kit.NonZeroPtr(strings.TrimSpace("https://cdn.example/download.png")),
		},
	}

	downloaded, err := service.DownloadTemplate(t.Context(), remoteTemplate)
	require.NoError(t, err)
	require.NotNil(t, downloaded)
	require.False(t, downloaded.IsRemote)
	require.NotNil(t, downloaded.Metadata)
	require.NotNil(t, downloaded.Metadata.IconURL)
	require.Equal(t, "https://cdn.example/download.png", *downloaded.Metadata.IconURL)

	var stored ComposeTemplate
	require.NoError(t, service.db.WithContext(t.Context()).First(&stored, "id = ?", downloaded.ID).Error)
	require.NotNil(t, stored.Metadata)
	require.NotNil(t, stored.Metadata.IconURL)
	require.Equal(t, "https://cdn.example/download.png", *stored.Metadata.IconURL)

	// Filesystem sync and parsed content must not clear the registry icon.
	content, err := service.GetTemplateContentWithParsedData(t.Context(), downloaded.ID)
	require.NoError(t, err)
	require.NotNil(t, content.Template.Metadata)
	require.NotNil(t, content.Template.Metadata.IconURL)
	require.Equal(t, "https://cdn.example/download.png", *content.Template.Metadata.IconURL)

	// A compose icon wins, and removing it restores the registry icon.
	for _, tc := range []struct{ compose, icon string }{
		{"x-arcane:\n  icon: https://cdn.example/compose.png\nservices:\n  app:\n    image: nginx:alpine\n", "https://cdn.example/compose.png"},
		{"services:\n  app:\n    image: nginx:alpine\n", "https://cdn.example/download.png"},
	} {
		require.NoError(t, service.UpdateTemplate(t.Context(), downloaded.ID, types.Template{Content: tc.compose}, map[string]bool{"content": true, "envContent": true}))
		require.NoError(t, service.db.WithContext(t.Context()).First(&stored, "id = ?", downloaded.ID).Error)
		require.NotNil(t, stored.Metadata)
		require.NotNil(t, stored.Metadata.IconURL)
		require.Equal(t, tc.icon, *stored.Metadata.IconURL)
	}
}

func TestDownloadTemplate_DoesNotOverwriteUnownedTemplate(t *testing.T) {
	tempDir := t.TempDir()
	setTestWorkingDir(t, tempDir)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/compose.yaml" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("services:\n  app:\n    image: nginx:alpine\n"))
	}))
	defer server.Close()

	client, lookupIP, baseURL := makePublicTestClient(t, server)

	templatesDir := filepath.Join(tempDir, "templates")
	settingsSvc := minimalSettingsServiceForTest(t)
	require.NoError(t, settingsSvc.UpdateSetting(t.Context(), "templatesDirectory", templatesDir))

	service := &TemplateService{
		db:                setupTemplateServiceTestDB(t),
		httpClient:        client,
		lookupIP:          lookupIP,
		settingsService:   settingsSvc,
		registryFetchMeta: make(map[string]*registryFetchMeta),
	}

	customCompose := "services:\n  custom:\n    image: busybox\n"
	customComposePath := filepath.Join(templatesDir, "nginx", "compose.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(customComposePath), 0o755))
	require.NoError(t, os.WriteFile(customComposePath, []byte(customCompose), 0o600))
	custom := &ComposeTemplate{
		ID:          "custom-nginx",
		Name:        "nginx",
		Description: "Imported from " + customComposePath,
		Content:     customCompose,
		IsCustom:    true,
	}
	require.NoError(t, service.db.WithContext(t.Context()).Create(custom).Error)

	remoteTemplate := &ComposeTemplate{
		ID:       "remote:reg-1:nginx",
		Name:     "nginx",
		IsRemote: true,
		Metadata: &ComposeTemplateMetadata{
			RemoteURL: new(baseURL + "/compose.yaml"),
		},
	}

	downloaded, err := service.DownloadTemplate(t.Context(), remoteTemplate)
	require.NoError(t, err)
	require.NotEqual(t, custom.ID, downloaded.ID)
	require.Equal(t, "nginx-2", downloaded.Name)

	onDisk, err := os.ReadFile(customComposePath)
	require.NoError(t, err)
	require.Equal(t, customCompose, string(onDisk))

	var stored ComposeTemplate
	require.NoError(t, service.db.WithContext(t.Context()).First(&stored, "id = ?", custom.ID).Error)
	require.Equal(t, customCompose, stored.Content)

	redownloaded, err := service.DownloadTemplate(t.Context(), remoteTemplate)
	require.NoError(t, err)
	require.Equal(t, downloaded.ID, redownloaded.ID)

	movedDir := filepath.Join(templatesDir, "nginx-3")
	require.NoError(t, os.Rename(filepath.Join(templatesDir, "nginx-2"), movedDir))
	require.NoError(t, service.db.WithContext(t.Context()).Model(&ComposeTemplate{}).Where("id = ?", downloaded.ID).Updates(map[string]any{
		"name":        "nginx-3",
		"description": "Imported from " + filepath.Join(movedDir, "compose.yaml"),
	}).Error)

	movedDownload, err := service.DownloadTemplate(t.Context(), remoteTemplate)
	require.NoError(t, err)
	require.Equal(t, downloaded.ID, movedDownload.ID)
	require.Equal(t, "nginx-3", movedDownload.Name)
	require.DirNotExists(t, filepath.Join(templatesDir, "nginx-2"))
	require.FileExists(t, filepath.Join(movedDir, "compose.yaml"))
}

func TestGetAllTemplatesPaginated_FiltersByType(t *testing.T) {
	tempDir := t.TempDir()
	setTestWorkingDir(t, tempDir)

	now := time.Now()
	db := setupTemplateServiceTestDB(t)
	localTemplates := []ComposeTemplate{
		{
			ID: "local-one", CreatedAt: now, UpdatedAt: &now,
			Name:        "Local One",
			Description: "Local template",
			Content:     "services: {}",
			IsCustom:    true,
			IsRemote:    false,
		},
		{
			ID: "local-two", CreatedAt: now, UpdatedAt: &now,
			Name:        "Local Two",
			Description: "Local template",
			Content:     "services: {}",
			IsCustom:    true,
			IsRemote:    false,
		},
	}
	require.NoError(t, db.WithContext(t.Context()).Create(&localTemplates).Error)

	service := NewTemplateService(t.Context(), db, http.DefaultClient, minimalSettingsServiceForTest(t))
	service.remoteCache.Set(cache.Entry[uint64, []ComposeTemplate]{
		Key: service.remoteGeneration.Load(),
		Value: []ComposeTemplate{
			{
				ID: "remote-one", CreatedAt: now, UpdatedAt: &now,
				Name:        "Remote One",
				Description: "Remote template",
				Content:     "services: {}",
				IsRemote:    true,
				RegistryID:  kit.NonZeroPtr(strings.TrimSpace("registry-one")),
			},
		},
	})

	tests := []struct {
		name       string
		typeFilter string
		wantIDs    []string
	}{
		{name: "local", typeFilter: "false", wantIDs: []string{"local-one", "local-two"}},
		{name: "remote", typeFilter: "true", wantIDs: []string{"remote-one"}},
		{name: "both", typeFilter: "false,true", wantIDs: []string{"local-one", "local-two", "remote-one"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			templates, _, err := service.GetAllTemplatesPaginated(t.Context(), pagination.QueryParams{
				Start: 0, Limit: 20,
				Filters: map[string]string{"type": tt.typeFilter},
			})
			require.NoError(t, err)
			require.ElementsMatch(t, tt.wantIDs, templateIDs(templates))
		})
	}
}

func templateIDs(templates []types.Template) []string {
	ids := make([]string, 0, len(templates))
	for _, template := range templates {
		ids = append(ids, template.ID)
	}
	return ids
}

func TestFetchRaw_BlocksUnsafeRemoteURL(t *testing.T) {
	service := &TemplateService{
		httpClient:        http.DefaultClient,
		registryFetchMeta: make(map[string]*registryFetchMeta),
	}

	_, err := service.FetchRaw(t.Context(), "http://127.0.0.1:8080/registry.json")
	require.Error(t, err)
	require.ErrorIs(t, err, common.ErrUnsafeRemoteURL)
}

func TestSyncLocalTemplatesFromFilesystem_PopulatesIconURL(t *testing.T) {
	tempDir := t.TempDir()

	templatesRoot := filepath.Join(tempDir, "templates")
	templateDir := filepath.Join(templatesRoot, "example")
	require.NoError(t, os.MkdirAll(templateDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(templateDir, "compose.yaml"), []byte(`x-arcane:
  icon: https://cdn.example/local.png
services:
  app:
    image: nginx:alpine
`), 0o644))

	settingsSvc := minimalSettingsServiceForTest(t)
	require.NoError(t, settingsSvc.UpdateSetting(t.Context(), "templatesDirectory", templatesRoot))

	service := &TemplateService{
		db:                setupTemplateServiceTestDB(t),
		httpClient:        http.DefaultClient,
		settingsService:   settingsSvc,
		registryFetchMeta: make(map[string]*registryFetchMeta),
	}

	require.NoError(t, service.SyncLocalTemplatesFromFilesystem(t.Context()))

	var stored ComposeTemplate
	require.NoError(t, service.db.WithContext(t.Context()).First(&stored, "name = ?", "example").Error)
	require.NotNil(t, stored.Metadata)
	require.NotNil(t, stored.Metadata.IconURL)
	require.Equal(t, "https://cdn.example/local.png", *stored.Metadata.IconURL)

	var queries, updates int
	require.NoError(t, service.db.Callback().Query().After("gorm:query").Register("count_queries", func(*gorm.DB) { queries++ }))
	require.NoError(t, service.db.Callback().Update().After("gorm:update").Register("count_updates", func(*gorm.DB) { updates++ }))
	service.lastFsSync = time.Time{}
	require.NoError(t, service.SyncLocalTemplatesFromFilesystem(t.Context()))
	require.Equal(t, 1, queries, "unchanged templates only need the catalog query")
	require.Zero(t, updates)
}

func TestGetTemplate_ForceRefreshesRemoteCacheOnMiss(t *testing.T) {
	tempDir := t.TempDir()
	setTestWorkingDir(t, tempDir)

	var registryHits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/registry.json" {
			http.NotFound(w, r)
			return
		}
		registryHits.Add(1)
		_, _ = w.Write([]byte(`{
  "name": "Demo Registry",
  "description": "Test",
  "version": "1.0.0",
  "author": "Arcane",
  "templates": [
    {
      "id": "affine",
      "name": "AFFiNE",
      "description": "",
      "version": "1.0.0",
      "author": "Arcane",
      "compose_url": "",
      "env_url": "",
      "documentation_url": "",
      "tags": []
    }
  ]
}`))
	}))
	defer server.Close()

	client, lookupIP, baseURL := makePublicTestClient(t, server)
	db := setupTemplateServiceTestDB(t)

	registry := &TemplateRegistry{
		ID:      "reg-1",
		Name:    "Demo",
		URL:     baseURL + "/registry.json",
		Enabled: true,
	}
	require.NoError(t, db.WithContext(t.Context()).Create(registry).Error)

	settingsSvc := minimalSettingsServiceForTest(t)
	// Point templates+projects directories at tempDir so sync calls don't try to
	// touch the real /app filesystem during tests.
	require.NoError(t, settingsSvc.UpdateSetting(t.Context(), "templatesDirectory", filepath.Join(tempDir, "templates")))
	require.NoError(t, settingsSvc.UpdateSetting(t.Context(), "projectsDirectory", filepath.Join(tempDir, "projects")))

	service := NewTemplateService(t.Context(), db, client, settingsSvc)
	service.lookupIP = lookupIP

	got, err := service.GetTemplate(t.Context(), "remote:reg-1:affine")
	require.NoError(t, err)
	require.NotNil(t, got)
	require.True(t, got.IsRemote)
	require.Equal(t, "AFFiNE", got.Name)
	require.GreaterOrEqual(t, registryHits.Load(), int32(1), "registry should be fetched at least once")

	_, err = service.GetTemplate(t.Context(), "remote:reg-1:does-not-exist")
	require.Error(t, err)
	require.Contains(t, err.Error(), "not found")
}

func minimalSettingsServiceForTest(t *testing.T) *settingsInternal.SettingsService {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&settingsInternal.SettingVariable{}))
	svc, err := newSettingsServiceForTest(t, t.Context(), &database.DB{DB: db})
	require.NoError(t, err)
	return svc
}

func newSettingsServiceForTest(t testing.TB, ctx context.Context, db *database.DB) (*settingsInternal.SettingsService, error) {
	t.Helper()
	svc, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	if err == nil {
		t.Cleanup(func() { require.NoError(t, svc.Stop(context.WithoutCancel(t.Context()))) })
	}
	return svc, err
}
