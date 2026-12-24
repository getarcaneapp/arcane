package template

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/httpx"
)

func setupTemplateServiceTestDB(t *testing.T) *database.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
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
	}

	lookupIP := func(ctx context.Context, host string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("93.184.216.34")}, nil
	}

	baseURL := "http://templates.example.test:" + parsedURL.Port()
	return client, lookupIP, baseURL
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

func TestFetchRaw_BlocksUnsafeRemoteURL(t *testing.T) {
	service := &TemplateService{
		httpClient:        http.DefaultClient,
		registryFetchMeta: make(map[string]*registryFetchMeta),
	}

	_, err := service.FetchRaw(t.Context(), "http://127.0.0.1:8080/registry.json")
	require.Error(t, err)
	require.ErrorIs(t, err, common.ErrUnsafeRemoteURL)
}

func minimalSettingsServiceForTest(t *testing.T) *settingsInternal.SettingsService {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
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
