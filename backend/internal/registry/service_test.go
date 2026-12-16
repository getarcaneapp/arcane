package registry

import (
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/registry"
	"github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
	"github.com/libtnb/sqlite"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"gorm.io/gorm"

	mobyAuthConfig "github.com/moby/moby/api/pkg/authconfig"
	mobyRegistry "github.com/moby/moby/api/types/registry"
	mobySystem "github.com/moby/moby/api/types/system"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/types/v3"
)

type (
	fakeRegistryDaemonClient struct {
		infoFn                func(ctx context.Context, options mobyClient.InfoOptions) (mobyClient.SystemInfoResult, error)
		registryLoginFn       func(ctx context.Context, options mobyClient.RegistryLoginOptions) (mobyClient.RegistryLoginResult, error)
		distributionInspectFn func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error)
	}

	roundTripFunc func(*http.Request) (*http.Response, error)
)

const (
	dockerHubChallenge = `Bearer realm="https://auth.docker.io/token",service="registry.docker.io"`
)

func setupContainerRegistryTestDB(t *testing.T) *database.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&ContainerRegistry{}, &kvInternal.KVEntry{}, &settingsInternal.SettingVariable{}))
	require.NoError(t, db.Exec("CREATE TABLE IF NOT EXISTS projects (id text PRIMARY KEY, name text, path text)").Error)

	crypto.InitEncryption(crypto.Config{
		Environment:   "test",
		EncryptionKey: "test-encryption-key-for-testing-32bytes-min",
	})

	return &database.DB{DB: db}
}

func createTestPullRegistry(t *testing.T, db *database.DB, localUrl, username, token string) {
	t.Helper()

	encryptedToken, err := crypto.Encrypt(token)
	require.NoError(t, err)

	record := &ContainerRegistry{
		URL:          localUrl,
		Username:     username,
		Token:        encryptedToken,
		Enabled:      true,
		RegistryType: RegistryTypeGeneric,
	}
	require.NoError(t, db.WithContext(t.Context()).Create(record).Error)
}

func createTestECRRegistry(t *testing.T, db *database.DB, ecrPassword string) *ContainerRegistry {
	t.Helper()

	var encryptedToken string
	var generatedAt *time.Time
	if ecrPassword != "" {
		var err error
		encryptedToken, err = crypto.Encrypt(ecrPassword)
		require.NoError(t, err)
		generatedAt = new(time.Now().UTC())
	}

	record := &ContainerRegistry{
		URL:                 "123456789012.dkr.ecr.us-east-1.amazonaws.com",
		RegistryType:        RegistryTypeECR,
		AWSRegion:           "us-east-1",
		ECRToken:            encryptedToken,
		ECRTokenGeneratedAt: generatedAt,
		Enabled:             true,
	}
	require.NoError(t, db.WithContext(t.Context()).Create(record).Error)
	return record
}

func decodeRegistryAuth(t *testing.T, encoded string) mobyRegistry.AuthConfig {
	t.Helper()

	cfg, err := mobyAuthConfig.Decode(encoded)
	require.NoError(t, err)
	return *cfg
}

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func (f *fakeRegistryDaemonClient) Info(ctx context.Context, options mobyClient.InfoOptions) (mobyClient.SystemInfoResult, error) {
	if f.infoFn == nil {
		return mobyClient.SystemInfoResult{}, nil
	}
	return f.infoFn(ctx, options)
}

func (f *fakeRegistryDaemonClient) RegistryLogin(ctx context.Context, options mobyClient.RegistryLoginOptions) (mobyClient.RegistryLoginResult, error) {
	if f.registryLoginFn == nil {
		return mobyClient.RegistryLoginResult{}, nil
	}
	return f.registryLoginFn(ctx, options)
}

func (f *fakeRegistryDaemonClient) DistributionInspect(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
	if f.distributionInspectFn == nil {
		return mobyClient.DistributionInspectResult{}, nil
	}
	return f.distributionInspectFn(ctx, imageRef, options)
}

func registryPing(w http.ResponseWriter, r *http.Request, challenge string) bool {
	if r.URL.Path != "/v2/" {
		return false
	}
	if challenge != "" {
		w.Header().Set("WWW-Authenticate", challenge)
		w.WriteHeader(http.StatusUnauthorized)
		return true
	}
	w.WriteHeader(http.StatusOK)
	return true
}

func writeManifestHead(w http.ResponseWriter, localDigest string) {
	w.Header().Set("Content-Type", "application/vnd.docker.distribution.manifest.v2+json")
	w.Header().Set("Content-Length", "0")
	w.Header().Set("Docker-Content-Digest", localDigest)
	w.WriteHeader(http.StatusOK)
}

func newDockerHubRateLimitTestClient(t *testing.T, handler http.HandlerFunc) *http.Client {
	t.Helper()

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if registryPing(w, r, dockerHubChallenge) {
			return
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)

	targetURL, err := url.Parse(server.URL)
	require.NoError(t, err)

	serverClient := server.Client()
	return &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host == "registry-1.docker.io" || req.URL.Host == "auth.docker.io" {
				rewritten := req.Clone(req.Context())
				// keep: http.Request is only copyable via Clone
				rewritten.URL.Scheme = targetURL.Scheme
				rewritten.URL.Host = targetURL.Host
				return serverClient.Transport.RoundTrip(rewritten)
			}

			return serverClient.Transport.RoundTrip(req)
		}),
		CheckRedirect: serverClient.CheckRedirect,
		Jar:           serverClient.Jar,
		Timeout:       serverClient.Timeout,
	}
}

func TestContainerRegistryService_GetAllRegistryAuthConfigs_NormalizesHosts(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	createTestPullRegistry(t, db, "https://index.docker.io/v1/", "docker-user", "docker-token")
	createTestPullRegistry(t, db, "https://GHCR.IO/", "gh-user", "gh-token")

	svc := newRegistryTestService(t, db, nil)
	authConfigs, err := svc.GetAllRegistryAuthConfigs(t.Context())
	require.NoError(t, err)
	require.NotNil(t, authConfigs)

	dockerCfg, ok := authConfigs["docker.io"]
	require.True(t, ok)
	assert.Equal(t, "docker-user", dockerCfg.Username)
	assert.Equal(t, "docker-token", dockerCfg.Password)
	assert.Equal(t, "https://index.docker.io/v1/", dockerCfg.ServerAddress)

	assert.Equal(t, dockerCfg, authConfigs["registry-1.docker.io"])
	assert.Equal(t, dockerCfg, authConfigs["index.docker.io"])

	ghcrCfg, ok := authConfigs["ghcr.io"]
	require.True(t, ok)
	assert.Equal(t, "gh-user", ghcrCfg.Username)
	assert.Equal(t, "gh-token", ghcrCfg.Password)
	assert.Equal(t, "ghcr.io", ghcrCfg.ServerAddress)
}

func TestContainerRegistryService_GetAllRegistryAuthConfigs_SkipsInvalidEntries(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	createTestPullRegistry(t, db, "https://docker.io", "  ", "docker-token")
	createTestPullRegistry(t, db, "https://ghcr.io", "gh-user", "   ")
	createTestPullRegistry(t, db, "https://registry.example.com", "example-user", "example-token")

	svc := newRegistryTestService(t, db, nil)
	authConfigs, err := svc.GetAllRegistryAuthConfigs(t.Context())
	require.NoError(t, err)
	require.NotNil(t, authConfigs)

	assert.NotContains(t, authConfigs, "docker.io")
	assert.NotContains(t, authConfigs, "ghcr.io")

	exampleCfg, ok := authConfigs["registry.example.com"]
	require.True(t, ok)
	assert.Equal(t, "example-user", exampleCfg.Username)
	assert.Equal(t, "example-token", exampleCfg.Password)
	assert.Equal(t, "registry.example.com", exampleCfg.ServerAddress)
}

func TestContainerRegistryService_GetRegistryAuthForImage_UsesDockerHubCredentials(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	createTestPullRegistry(t, db, "https://index.docker.io/v1/", "docker-user", "docker-token")

	svc := newRegistryTestService(t, db, nil)
	auth, err := svc.GetRegistryAuthForImage(t.Context(), "nginx:latest")
	require.NoError(t, err)
	require.NotEmpty(t, auth)

	cfg := decodeRegistryAuth(t, auth)
	assert.Equal(t, "docker-user", cfg.Username)
	assert.Equal(t, "docker-token", cfg.Password)
	assert.Equal(t, "https://index.docker.io/v1/", cfg.ServerAddress)
}

func TestContainerRegistryService_GetRegistryAuthForImage_UsesHostLookup(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	createTestPullRegistry(t, db, "https://ghcr.io", "gh-user", "gh-token")

	svc := newRegistryTestService(t, db, nil)
	auth, err := svc.GetRegistryAuthForImage(t.Context(), "ghcr.io/getarcaneapp/arcane:latest")
	require.NoError(t, err)
	require.NotEmpty(t, auth)

	cfg := decodeRegistryAuth(t, auth)
	assert.Equal(t, "gh-user", cfg.Username)
	assert.Equal(t, "gh-token", cfg.Password)
	assert.Equal(t, "ghcr.io", cfg.ServerAddress)
}

func TestContainerRegistryService_GetRegistryPullUsage_AnonymousDockerHubLimit(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	require.NoError(t, db.WithContext(t.Context()).Create(&ContainerRegistry{
		URL:          "docker.io",
		Enabled:      true,
		RegistryType: RegistryTypeGeneric,
	}).Error)

	var tokenCalls int

	svc := newRegistryTestService(t, db, nil, newDockerHubRateLimitTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			tokenCalls++
			assert.Empty(t, r.Header.Get("Authorization"))
			_, _ = w.Write([]byte(`{"token":"anonymous-token"}`))
		case r.Method == http.MethodHead && r.URL.Path == "/v2/ratelimitpreview/test/manifests/latest":
			if r.Header.Get("Authorization") != "Bearer anonymous-token" {
				w.Header().Set("WWW-Authenticate", dockerHubChallenge)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("RateLimit-Limit", "100;w=21600")
			w.Header().Set("RateLimit-Remaining", "90;w=21600")
			w.WriteHeader(http.StatusOK)
		default:
			if !assert.Failf(t, "unexpected failure", "unexpected request %s %s", r.Method, r.URL.Path) {
				return
			}
		}
	}))

	result, err := svc.GetRegistryPullUsage(t.Context())
	require.NoError(t, err)

	require.Len(t, result.Registries, 1)
	registryRecord := result.Registries[0]
	assert.Equal(t, "dockerhub", registryRecord.Provider)
	assert.Equal(t, "anonymous", registryRecord.AuthMethod)
	assert.Empty(t, registryRecord.Error)
	require.NotNil(t, registryRecord.Limit)
	require.NotNil(t, registryRecord.Remaining)
	require.NotNil(t, registryRecord.Used)
	assert.Equal(t, 100, *registryRecord.Limit)
	assert.Equal(t, 90, *registryRecord.Remaining)
	assert.Equal(t, 10, *registryRecord.Used)
	assert.Equal(t, 1, tokenCalls)

	cachedResult, err := svc.GetRegistryPullUsage(t.Context())
	require.NoError(t, err)
	require.Len(t, cachedResult.Registries, 1)
	require.NotNil(t, cachedResult.Registries[0].Remaining)
	assert.Equal(t, 90, *cachedResult.Registries[0].Remaining)
	assert.Equal(t, 1, tokenCalls)
}

func TestContainerRegistryService_GetRegistryPullUsage_UsesDockerHubCredential(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	createTestPullRegistry(t, db, "https://index.docker.io/v1/", "docker-user", "docker-token")
	createTestPullRegistry(t, db, "https://ghcr.io", "gh-user", "gh-token")

	var tokenAuth string
	svc := newRegistryTestService(t, db, nil, newDockerHubRateLimitTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			tokenAuth = r.Header.Get("Authorization")
			_, _ = w.Write([]byte(`{"token":"credential-token"}`))
		case r.Method == http.MethodHead && r.URL.Path == "/v2/ratelimitpreview/test/manifests/latest":
			if r.Header.Get("Authorization") != "Bearer credential-token" {
				w.Header().Set("WWW-Authenticate", dockerHubChallenge)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("RateLimit-Limit", "200;w=21600")
			w.Header().Set("RateLimit-Remaining", "199;w=21600")
			w.WriteHeader(http.StatusOK)
		default:
			if !assert.Failf(t, "unexpected failure", "unexpected request %s %s", r.Method, r.URL.Path) {
				return
			}
		}
	}))

	result, err := svc.GetRegistryPullUsage(t.Context())
	require.NoError(t, err)

	require.Len(t, result.Registries, 2)
	registryRecord := result.Registries[0]
	assert.Equal(t, "credential", registryRecord.AuthMethod)
	assert.Equal(t, "docker-user", registryRecord.AuthUsername)
	assert.Empty(t, registryRecord.Error)
	require.NotNil(t, registryRecord.Limit)
	require.NotNil(t, registryRecord.Remaining)
	assert.Equal(t, 200, *registryRecord.Limit)
	assert.Equal(t, 199, *registryRecord.Remaining)
	assert.Contains(t, tokenAuth, "Basic ")
}

func TestContainerRegistryService_GetRegistryPullUsage_CredentialErrorIsNonFatal(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	createTestPullRegistry(t, db, "https://docker.io", "docker-user", "docker-token")

	svc := newRegistryTestService(t, db, nil, newDockerHubRateLimitTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			w.WriteHeader(http.StatusUnauthorized)
		case r.Method == http.MethodHead && r.URL.Path == "/v2/ratelimitpreview/test/manifests/latest":
			w.Header().Set("WWW-Authenticate", dockerHubChallenge)
			w.WriteHeader(http.StatusUnauthorized)
		default:
			if !assert.Failf(t, "unexpected failure", "unexpected request %s %s", r.Method, r.URL.Path) {
				return
			}
		}
	}))

	result, err := svc.GetRegistryPullUsage(t.Context())
	require.NoError(t, err)

	require.Len(t, result.Registries, 1)
	registryRecord := result.Registries[0]
	assert.Equal(t, "credential", registryRecord.AuthMethod)
	assert.Equal(t, "docker-user", registryRecord.AuthUsername)
	assert.Contains(t, registryRecord.Error, "401 Unauthorized")
}

func TestContainerRegistryService_RecordImagePull_IncrementsObservedRegistryCount(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	require.NoError(t, db.WithContext(t.Context()).Create(&ContainerRegistry{
		URL:          "ghcr.io",
		Enabled:      true,
		RegistryType: RegistryTypeGeneric,
	}).Error)

	svc := newRegistryTestService(t, db, nil)
	require.NoError(t, svc.RecordImagePull(t.Context(), "ghcr.io/example/app:latest"))
	require.NoError(t, svc.RecordImagePull(t.Context(), "ghcr.io/example/worker:latest"))

	result, err := svc.GetRegistryPullUsage(t.Context())
	require.NoError(t, err)
	require.Len(t, result.Registries, 1)
	assert.Equal(t, "ghcr.io", result.Registries[0].Registry)
	assert.Equal(t, int64(2), result.Registries[0].ObservedPulls)
	assert.Nil(t, result.Registries[0].Limit)
}

func TestContainerRegistryService_CreateRegistry_RejectsUnsupportedRegistryType(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	svc := newRegistryTestService(t, db, nil)

	_, err := svc.CreateRegistry(t.Context(), types.ContainerRegistry{
		URL:          "registry.example.com",
		RegistryType: "ECR-ish",
		Enabled:      true,
	}, nil)
	require.Error(t, err)

	require.ErrorIs(t, err, common.ErrValidation)
	fieldErr, ok := errors.AsType[*types.FieldError](err)
	require.True(t, ok)
	assert.Equal(t, "registryType", fieldErr.Field)
}

func TestContainerRegistryService_CreateRegistry_RejectsEmptyUsernameForGeneric(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	svc := newRegistryTestService(t, db, nil)

	_, err := svc.CreateRegistry(t.Context(), types.ContainerRegistry{
		URL:      "https://registry.example.com",
		Username: "",
		Token:    "my-token",
		Enabled:  true,
	}, nil)
	require.Error(t, err)

	require.ErrorIs(t, err, common.ErrValidation)
	fieldErr, ok := errors.AsType[*types.FieldError](err)
	require.True(t, ok)
	assert.Equal(t, "username", fieldErr.Field)
}

func TestContainerRegistryService_CreateRegistry_RejectsEmptyTokenForGeneric(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	svc := newRegistryTestService(t, db, nil)

	_, err := svc.CreateRegistry(t.Context(), types.ContainerRegistry{
		URL:      "https://registry.example.com",
		Username: "my-user",
		Token:    "",
		Enabled:  true,
	}, nil)
	require.Error(t, err)

	require.ErrorIs(t, err, common.ErrValidation)
	fieldErr, ok := errors.AsType[*types.FieldError](err)
	require.True(t, ok)
	assert.Equal(t, "token", fieldErr.Field)
}

func TestContainerRegistryService_CreateRegistry_AcceptsValidGenericCredentials(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	svc := newRegistryTestService(t, db, nil)

	reg, err := svc.CreateRegistry(t.Context(), types.ContainerRegistry{
		URL:      "https://registry.example.com",
		Username: "my-user",
		Token:    "my-token",
		Enabled:  true,
	}, nil)
	require.NoError(t, err)
	assert.Equal(t, "my-user", reg.Username)
	assert.NotEmpty(t, reg.Token)
}

func TestContainerRegistryService_UpdateRegistry_RejectsBlankingUsername(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	svc := newRegistryTestService(t, db, nil)

	reg, err := svc.CreateRegistry(t.Context(), types.ContainerRegistry{
		URL:      "https://registry.example.com",
		Username: "my-user",
		Token:    "my-token",
		Enabled:  true,
	}, nil)
	require.NoError(t, err)

	_, err = svc.UpdateRegistry(t.Context(), reg.ID, types.ContainerRegistry{
		Username: "",
	}, map[string]bool{"username": true})
	require.Error(t, err)

	require.ErrorIs(t, err, common.ErrValidation)
	fieldErr, ok := errors.AsType[*types.FieldError](err)
	require.True(t, ok)
	assert.Equal(t, "username", fieldErr.Field)
}

func TestContainerRegistryService_UpdateRegistry_KeepsExistingTokenWhenNotProvided(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	svc := newRegistryTestService(t, db, nil)

	reg, err := svc.CreateRegistry(t.Context(), types.ContainerRegistry{
		URL:      "https://registry.example.com",
		Username: "my-user",
		Token:    "my-token",
		Enabled:  true,
	}, nil)
	require.NoError(t, err)
	originalToken := reg.Token

	updated, err := svc.UpdateRegistry(t.Context(), reg.ID, types.ContainerRegistry{
		Username: "updated-user",
	}, map[string]bool{"username": true})
	require.NoError(t, err)
	assert.Equal(t, "updated-user", updated.Username)
	assert.Equal(t, originalToken, updated.Token)
}

func TestContainerRegistryService_UpdateRegistry_RejectsTargetChangeWhenStoredTokenWouldBeReused(t *testing.T) {
	tests := []struct {
		token *string
		name  string
	}{
		{name: "omitted token"},
		{name: "empty token", token: new("")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := setupContainerRegistryTestDB(t)
			svc := newRegistryTestService(t, db, nil)

			registryRecord, err := svc.CreateRegistry(t.Context(), types.ContainerRegistry{
				URL:      "https://registry.example.com",
				Username: "my-user",
				Token:    "my-token",
				Enabled:  true,
			}, nil)
			require.NoError(t, err)
			originalToken := registryRecord.Token

			_, err = svc.UpdateRegistry(t.Context(), registryRecord.ID, types.ContainerRegistry{
				URL:   "https://attacker.example.com",
				Token: kit.FromPtr(tt.token),
			}, map[string]bool{"url": true, "token": tt.token != nil})
			require.Error(t, err)

			require.ErrorIs(t, err, common.ErrValidation)
			fieldErr, ok := errors.AsType[*types.FieldError](err)
			require.True(t, ok)
			assert.Equal(t, "token", fieldErr.Field)

			stored, loadErr := svc.GetRegistryByID(t.Context(), registryRecord.ID)
			require.NoError(t, loadErr)
			assert.Equal(t, "https://registry.example.com", stored.URL)
			assert.Equal(t, originalToken, stored.Token)
		})
	}
}

func TestContainerRegistryService_UpdateRegistry_AllowsPathChangeOnSameHostWithoutToken(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	svc := newRegistryTestService(t, db, nil)

	registryRecord, err := svc.CreateRegistry(t.Context(), types.ContainerRegistry{
		URL:      "https://registry.example.com/one",
		Username: "my-user",
		Token:    "my-token",
		Enabled:  true,
	}, nil)
	require.NoError(t, err)
	originalToken := registryRecord.Token

	updated, err := svc.UpdateRegistry(t.Context(), registryRecord.ID, types.ContainerRegistry{
		URL: "REGISTRY.EXAMPLE.COM/two",
	}, map[string]bool{"url": true})
	require.NoError(t, err)
	assert.Equal(t, "REGISTRY.EXAMPLE.COM/two", updated.URL)
	assert.Equal(t, originalToken, updated.Token)
}

func TestContainerRegistryService_UpdateRegistry_AllowsTargetChangeWhenTokenIsResupplied(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	svc := newRegistryTestService(t, db, nil)

	registryRecord, err := svc.CreateRegistry(t.Context(), types.ContainerRegistry{
		URL:      "https://registry.example.com",
		Username: "my-user",
		Token:    "my-token",
		Enabled:  true,
	}, nil)
	require.NoError(t, err)

	updated, err := svc.UpdateRegistry(t.Context(), registryRecord.ID, types.ContainerRegistry{
		URL:   "https://registry.example.net",
		Token: "new-token",
	}, map[string]bool{"url": true, "token": true})
	require.NoError(t, err)
	assert.Equal(t, "https://registry.example.net", updated.URL)

	decryptedToken, decryptErr := crypto.Decrypt(updated.Token)
	require.NoError(t, decryptErr)
	assert.Equal(t, "new-token", decryptedToken)
}

func TestContainerRegistryService_UpdateRegistryRejectsECRTargetChangeWithStoredCredentials(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	svc := newRegistryTestService(t, db, nil)

	registryRecord, err := svc.CreateRegistry(t.Context(), types.ContainerRegistry{
		URL:                "123456789012.dkr.ecr.us-east-1.amazonaws.com",
		RegistryType:       RegistryTypeECR,
		AWSAccessKeyID:     "old-access-key",
		AWSSecretAccessKey: "old-secret-key",
		AWSRegion:          "us-east-1",
		Enabled:            true,
	}, nil)
	require.NoError(t, err)
	originalSecret := registryRecord.AWSSecretAccessKey

	_, err = svc.UpdateRegistry(t.Context(), registryRecord.ID, types.ContainerRegistry{
		URL: "999999999999.dkr.ecr.us-east-1.amazonaws.com",
	}, map[string]bool{"url": true})
	require.Error(t, err)

	var apiErr *common.APIError
	require.ErrorAs(t, err, &apiErr)
	require.Equal(t, common.APIErrorCodeValidationError, apiErr.Code)
	require.ElementsMatch(t, []string{"awsAccessKeyId", "awsSecretAccessKey"}, apiErr.Details.(map[string]any)["fields"])

	stored, loadErr := svc.GetRegistryByID(t.Context(), registryRecord.ID)
	require.NoError(t, loadErr)
	require.Equal(t, "123456789012.dkr.ecr.us-east-1.amazonaws.com", stored.URL)
	require.Equal(t, originalSecret, stored.AWSSecretAccessKey)

	updated, err := svc.UpdateRegistry(t.Context(), registryRecord.ID, types.ContainerRegistry{
		URL:                "999999999999.dkr.ecr.us-east-1.amazonaws.com",
		AWSAccessKeyID:     "new-access-key",
		AWSSecretAccessKey: "new-secret-key",
	}, map[string]bool{"url": true, "awsAccessKeyId": true, "awsSecretAccessKey": true})
	require.NoError(t, err)
	require.Equal(t, "999999999999.dkr.ecr.us-east-1.amazonaws.com", updated.URL)

	decryptedSecret, decryptErr := crypto.Decrypt(updated.AWSSecretAccessKey)
	require.NoError(t, decryptErr)
	require.Equal(t, "new-secret-key", decryptedSecret)
}

func TestContainerRegistryService_CreateRegistry_AcceptsECRWithoutKeysForIAMRole(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	svc := newRegistryTestService(t, db, nil)

	reg, err := svc.CreateRegistry(t.Context(), types.ContainerRegistry{
		URL:          "123456789012.dkr.ecr.us-east-1.amazonaws.com",
		RegistryType: RegistryTypeECR,
		AWSRegion:    "us-east-1",
		Enabled:      true,
	}, nil)
	require.NoError(t, err)
	assert.Empty(t, reg.AWSAccessKeyID)
	assert.Empty(t, reg.AWSSecretAccessKey)
	assert.Equal(t, "us-east-1", reg.AWSRegion)
}

func TestContainerRegistryService_CreateRegistry_RejectsIncompleteECRKeyPair(t *testing.T) {
	tests := []struct {
		name  string
		keyID string
		key   string
		field string
	}{
		{name: "key id without secret", keyID: "access-key", field: "awsSecretAccessKey"},
		{name: "secret without key id", key: "secret-key", field: "awsAccessKeyId"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := setupContainerRegistryTestDB(t)
			svc := newRegistryTestService(t, db, nil)

			_, err := svc.CreateRegistry(t.Context(), types.ContainerRegistry{
				URL:                "123456789012.dkr.ecr.us-east-1.amazonaws.com",
				RegistryType:       RegistryTypeECR,
				AWSAccessKeyID:     tt.keyID,
				AWSSecretAccessKey: tt.key,
				AWSRegion:          "us-east-1",
				Enabled:            true,
			}, nil)
			require.ErrorIs(t, err, common.ErrValidation)
			fieldErr, ok := errors.AsType[*types.FieldError](err)
			require.True(t, ok)
			assert.Equal(t, tt.field, fieldErr.Field)
		})
	}
}

func TestContainerRegistryService_UpdateRegistry_ClearingECRKeysSwitchesToIAMRole(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	svc := newRegistryTestService(t, db, nil)

	reg, err := svc.CreateRegistry(t.Context(), types.ContainerRegistry{
		URL:                "123456789012.dkr.ecr.us-east-1.amazonaws.com",
		RegistryType:       RegistryTypeECR,
		AWSAccessKeyID:     "access-key",
		AWSSecretAccessKey: "secret-key",
		AWSRegion:          "us-east-1",
		Enabled:            true,
	}, nil)
	require.NoError(t, err)

	require.NoError(t, db.WithContext(t.Context()).Model(reg).Updates(ContainerRegistry{
		ECRToken:            "cached-token",
		ECRTokenGeneratedAt: new(time.Now().UTC()),
	}).Error)

	updated, err := svc.UpdateRegistry(t.Context(), reg.ID, types.ContainerRegistry{
		AWSAccessKeyID: "",
	}, map[string]bool{"awsAccessKeyId": true})
	require.NoError(t, err)
	assert.Empty(t, updated.AWSAccessKeyID)
	assert.Empty(t, updated.AWSSecretAccessKey)
	assert.Empty(t, updated.ECRToken)
	assert.Nil(t, updated.ECRTokenGeneratedAt)
}

func TestContainerRegistryService_SyncRegistries_ClearsECRSecretWhenManagerSendsNoKeys(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	svc := newRegistryTestService(t, db, nil)

	existing, err := svc.CreateRegistry(t.Context(), types.ContainerRegistry{
		URL:                "123456789012.dkr.ecr.us-east-1.amazonaws.com",
		RegistryType:       RegistryTypeECR,
		AWSAccessKeyID:     "access-key",
		AWSSecretAccessKey: "secret-key",
		AWSRegion:          "us-east-1",
		Enabled:            true,
	}, nil)
	require.NoError(t, err)

	err = svc.SyncRegistries(t.Context(), []types.ContainerRegistrySync{
		{
			ID:           existing.ID,
			URL:          existing.URL,
			Enabled:      true,
			RegistryType: RegistryTypeECR,
			AWSRegion:    "us-east-1",
			CreatedAt:    existing.CreatedAt,
			UpdatedAt:    existing.UpdatedAt,
		},
	})
	require.NoError(t, err)

	var updated ContainerRegistry
	require.NoError(t, db.WithContext(t.Context()).First(&updated, "id = ?", existing.ID).Error)
	assert.Empty(t, updated.AWSAccessKeyID)
	assert.Empty(t, updated.AWSSecretAccessKey)
}

func TestContainerRegistryService_UpdateRegistry_RejectsChangingRegistryType(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	svc := newRegistryTestService(t, db, nil)

	reg, err := svc.CreateRegistry(t.Context(), types.ContainerRegistry{
		URL:      "https://registry.example.com",
		Username: "my-user",
		Token:    "my-token",
		Enabled:  true,
	}, nil)
	require.NoError(t, err)

	_, err = svc.UpdateRegistry(t.Context(), reg.ID, types.ContainerRegistry{
		RegistryType: "ecr",
	}, map[string]bool{"registryType": true})
	require.Error(t, err)

	require.ErrorIs(t, err, common.ErrValidation)
	fieldErr, ok := errors.AsType[*types.FieldError](err)
	require.True(t, ok)
	assert.Equal(t, "registryType", fieldErr.Field)
}

func TestContainerRegistryService_UpdateRegistry_AllowsSameRegistryType(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	svc := newRegistryTestService(t, db, nil)

	reg, err := svc.CreateRegistry(t.Context(), types.ContainerRegistry{
		URL:      "https://registry.example.com",
		Username: "my-user",
		Token:    "my-token",
		Enabled:  true,
	}, nil)
	require.NoError(t, err)

	updated, err := svc.UpdateRegistry(t.Context(), reg.ID, types.ContainerRegistry{
		RegistryType: "generic",
		Username:     "updated-user",
	}, map[string]bool{"registryType": true, "username": true})
	require.NoError(t, err)
	assert.Equal(t, "updated-user", updated.Username)
	assert.Equal(t, "generic", updated.RegistryType)
}

func TestContainerRegistryService_SyncRegistries_ClearsGenericTokenWhenManagerSendsEmptyValue(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	createTestPullRegistry(t, db, "https://registry.example.com", "registry-user", "old-token")

	var existing ContainerRegistry
	require.NoError(t, db.WithContext(t.Context()).First(&existing).Error)

	svc := newRegistryTestService(t, db, nil)
	err := svc.SyncRegistries(t.Context(), []types.ContainerRegistrySync{
		{
			ID:           existing.ID,
			URL:          existing.URL,
			Username:     existing.Username,
			Token:        "",
			Enabled:      true,
			RegistryType: RegistryTypeGeneric,
			CreatedAt:    existing.CreatedAt,
			UpdatedAt:    existing.UpdatedAt,
		},
	})
	require.NoError(t, err)

	var updated ContainerRegistry
	require.NoError(t, db.WithContext(t.Context()).First(&updated, "id = ?", existing.ID).Error)

	decryptedToken, err := crypto.Decrypt(updated.Token)
	require.NoError(t, err)
	assert.Empty(t, decryptedToken)
}

func TestContainerRegistryService_TestRegistry_UsesDockerDaemon(t *testing.T) {
	svc := newRegistryTestService(t, setupContainerRegistryTestDB(t), func(context.Context) (RegistryDaemonClient, error) {
		return &fakeRegistryDaemonClient{
			registryLoginFn: func(ctx context.Context, options mobyClient.RegistryLoginOptions) (mobyClient.RegistryLoginResult, error) {
				assert.Equal(t, "user", options.Username)
				assert.Equal(t, "token", options.Password)
				assert.Equal(t, "registry.example.com:5443", options.ServerAddress)
				return mobyClient.RegistryLoginResult{}, nil
			},
		}, nil
	})

	err := svc.TestRegistry(t.Context(), "https://registry.example.com:5443", "user", "token")
	require.NoError(t, err)
}

func TestContainerRegistryService_TestRegistry_PropagatesDaemonError(t *testing.T) {
	expectedErr := errors.New("tls: failed to verify certificate: x509: certificate signed by unknown authority")
	svc := newRegistryTestService(t, setupContainerRegistryTestDB(t), func(context.Context) (RegistryDaemonClient, error) {
		return &fakeRegistryDaemonClient{
			registryLoginFn: func(ctx context.Context, options mobyClient.RegistryLoginOptions) (mobyClient.RegistryLoginResult, error) {
				return mobyClient.RegistryLoginResult{}, expectedErr
			},
		}, nil
	})

	err := svc.TestRegistry(t.Context(), "registry.example.com", "user", "token")
	require.Error(t, err)
	assert.ErrorIs(t, err, expectedErr)
}

func TestContainerRegistryService_TestRegistry_SkipsLoginForEmptyCredentials(t *testing.T) {
	svc := newRegistryTestService(t, setupContainerRegistryTestDB(t), func(context.Context) (RegistryDaemonClient, error) {
		return &fakeRegistryDaemonClient{
			registryLoginFn: func(ctx context.Context, options mobyClient.RegistryLoginOptions) (mobyClient.RegistryLoginResult, error) {
				require.FailNow(t, "RegistryLogin should not be called with empty credentials")
				return mobyClient.RegistryLoginResult{}, nil
			},
		}, nil
	})

	err := svc.TestRegistry(t.Context(), "registry.example.com", "", "")
	require.NoError(t, err)

	err = svc.TestRegistry(t.Context(), "registry.example.com", "  ", "  ")
	require.NoError(t, err)
}

func TestContainerRegistryService_InspectImageDigest_AnonymousSuccess(t *testing.T) {
	wantDigest := digest.FromString("anonymous-success").String()

	svc := newRegistryTestService(t, setupContainerRegistryTestDB(t), func(context.Context) (RegistryDaemonClient, error) {
		return &fakeRegistryDaemonClient{
			distributionInspectFn: func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
				assert.Equal(t, "registry.example.com:5443/team/app:1.2.3", imageRef)
				assert.Empty(t, options.EncodedRegistryAuth)
				return mobyClient.DistributionInspectResult{
					Descriptor: ocispec.Descriptor{
						Digest: digest.Digest(wantDigest),
					},
				}, nil
			},
		}, nil
	})

	result, err := svc.InspectImageDigest(t.Context(), "registry.example.com:5443/team/app:1.2.3", nil)
	require.NoError(t, err)
	assert.Equal(t, wantDigest, result.Digest)
	assert.Equal(t, "anonymous", result.AuthMethod)
	assert.Equal(t, "registry.example.com:5443", result.AuthRegistry)
}

func TestContainerRegistryService_GetImageDigest_HonorsCallerCancellation(t *testing.T) {
	started := make(chan struct{}, 1)
	svc := newRegistryTestService(t, setupContainerRegistryTestDB(t), func(context.Context) (RegistryDaemonClient, error) {
		return &fakeRegistryDaemonClient{
			distributionInspectFn: func(ctx context.Context, _ string, _ mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
				select {
				case started <- struct{}{}:
				default:
				}
				<-ctx.Done()
				return mobyClient.DistributionInspectResult{}, ctx.Err()
			},
		}, nil
	})
	t.Cleanup(svc.cache.Close)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := svc.ImageDigest(ctx, "registry.example.com/team/app:latest")
		result <- err
	}()

	select {
	case <-started:
	case <-time.After(time.Second):
		require.FailNow(t, "registry lookup did not start")
	}
	cancel()

	select {
	case err := <-result:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		require.FailNow(t, "registry lookup did not honor caller cancellation")
	}
}

func TestContainerRegistryService_InspectImageDigest_UsesStoredDockerHubCredentialsOnFirstAttempt(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	createTestPullRegistry(t, db, "https://index.docker.io/v1/", "docker-user", "docker-token")
	wantDigest := digest.FromString("stored-credentials").String()

	var calls int
	svc := newRegistryTestService(t, db, func(context.Context) (RegistryDaemonClient, error) {
		return &fakeRegistryDaemonClient{
			distributionInspectFn: func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
				calls++
				assert.Equal(t, "docker.io/library/nginx:latest", imageRef)

				authCfg := decodeRegistryAuth(t, options.EncodedRegistryAuth)
				assert.Equal(t, "docker-user", authCfg.Username)
				assert.Equal(t, "docker-token", authCfg.Password)
				assert.Equal(t, "https://index.docker.io/v1/", authCfg.ServerAddress)

				return mobyClient.DistributionInspectResult{
					Descriptor: ocispec.Descriptor{
						Digest: digest.Digest(wantDigest),
					},
				}, nil
			},
		}, nil
	})

	result, err := svc.InspectImageDigest(t.Context(), "registry-1.docker.io/library/nginx:latest", nil)
	require.NoError(t, err)
	assert.Equal(t, 1, calls)
	assert.Equal(t, wantDigest, result.Digest)
	assert.Equal(t, "credential", result.AuthMethod)
	assert.Equal(t, "docker-user", result.AuthUsername)
	assert.True(t, result.UsedCredential)
}

func TestContainerRegistryService_InspectImageDigest_UsesStoredDockerHubCredentialsForRegistryImage(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	createTestPullRegistry(t, db, "https://index.docker.io/v1/", "docker-user", "docker-token")
	wantDigest := digest.FromString("stored-credentials-rate-limit").String()

	var calls int
	svc := newRegistryTestService(t, db, func(context.Context) (RegistryDaemonClient, error) {
		return &fakeRegistryDaemonClient{
			distributionInspectFn: func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
				calls++
				assert.Equal(t, "docker.io/library/registry:3", imageRef)

				authCfg := decodeRegistryAuth(t, options.EncodedRegistryAuth)
				assert.Equal(t, "docker-user", authCfg.Username)
				assert.Equal(t, "docker-token", authCfg.Password)
				assert.Equal(t, "https://index.docker.io/v1/", authCfg.ServerAddress)

				return mobyClient.DistributionInspectResult{
					Descriptor: ocispec.Descriptor{
						Digest: digest.Digest(wantDigest),
					},
				}, nil
			},
		}, nil
	})

	result, err := svc.InspectImageDigest(t.Context(), "docker.io/library/registry:3", nil)
	require.NoError(t, err)
	assert.Equal(t, 1, calls)
	assert.Equal(t, wantDigest, result.Digest)
	assert.Equal(t, "credential", result.AuthMethod)
	assert.Equal(t, "docker-user", result.AuthUsername)
	assert.True(t, result.UsedCredential)
}

func TestContainerRegistryService_InspectImageDigest_UsesStoredCredentialsForNonDockerHubRegistry(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	createTestPullRegistry(t, db, "ghcr.io", "ghcr-user", "ghcr-token")
	wantDigest := digest.FromString("ghcr-stored-credentials").String()

	var calls int
	svc := newRegistryTestService(t, db, func(context.Context) (RegistryDaemonClient, error) {
		return &fakeRegistryDaemonClient{
			distributionInspectFn: func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
				calls++
				assert.Equal(t, "ghcr.io/getarcaneapp/agent:latest", imageRef)

				authCfg := decodeRegistryAuth(t, options.EncodedRegistryAuth)
				assert.Equal(t, "ghcr-user", authCfg.Username)
				assert.Equal(t, "ghcr-token", authCfg.Password)

				return mobyClient.DistributionInspectResult{
					Descriptor: ocispec.Descriptor{
						Digest: digest.Digest(wantDigest),
					},
				}, nil
			},
		}, nil
	})

	result, err := svc.InspectImageDigest(t.Context(), "ghcr.io/getarcaneapp/agent:latest", nil)
	require.NoError(t, err)
	assert.Equal(t, 1, calls)
	assert.Equal(t, wantDigest, result.Digest)
	assert.Equal(t, "credential", result.AuthMethod)
	assert.Equal(t, "ghcr-user", result.AuthUsername)
	assert.True(t, result.UsedCredential)
}

func TestContainerRegistryService_InspectImageDigest_UsesStoredCredentialsInsteadOfRateLimitedAnonymous(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	createTestPullRegistry(t, db, "ghcr.io", "ghcr-user", "ghcr-token")
	wantDigest := digest.FromString("ghcr-rate-limit").String()

	var anonymousCalls int
	svc := newRegistryTestService(t, db, func(context.Context) (RegistryDaemonClient, error) {
		return &fakeRegistryDaemonClient{
			distributionInspectFn: func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
				if options.EncodedRegistryAuth == "" {
					anonymousCalls++
					return mobyClient.DistributionInspectResult{}, errors.New(
						"Error response from daemon: toomanyrequests: retry-after: 1.246809ms, allowed: 44000/minute",
					)
				}

				return mobyClient.DistributionInspectResult{
					Descriptor: ocispec.Descriptor{
						Digest: digest.Digest(wantDigest),
					},
				}, nil
			},
		}, nil
	})

	result, err := svc.InspectImageDigest(t.Context(), "ghcr.io/getarcaneapp/agent:latest", nil)
	require.NoError(t, err)
	assert.Zero(t, anonymousCalls)
	assert.Equal(t, wantDigest, result.Digest)
	assert.Equal(t, "credential", result.AuthMethod)
	assert.True(t, result.UsedCredential)
}

func TestContainerRegistryService_InspectImageDigest_FallsBackToAnonymousWhenStoredCredentialRejected(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	createTestPullRegistry(t, db, "ghcr.io", "ghcr-user", "expired-token")
	wantDigest := digest.FromString("ghcr-anonymous-fallback").String()

	var anonymousCalls int
	svc := newRegistryTestService(t, db, func(context.Context) (RegistryDaemonClient, error) {
		return &fakeRegistryDaemonClient{
			distributionInspectFn: func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
				if options.EncodedRegistryAuth != "" {
					return mobyClient.DistributionInspectResult{}, errors.New("Error response from daemon: unauthorized: authentication required")
				}

				anonymousCalls++
				return mobyClient.DistributionInspectResult{
					Descriptor: ocispec.Descriptor{
						Digest: digest.Digest(wantDigest),
					},
				}, nil
			},
		}, nil
	})

	result, err := svc.InspectImageDigest(t.Context(), "ghcr.io/immich-app/immich-server:release", nil)
	require.NoError(t, err)
	assert.Equal(t, 1, anonymousCalls)
	assert.Equal(t, wantDigest, result.Digest)
	assert.Equal(t, "anonymous", result.AuthMethod)
	assert.False(t, result.UsedCredential)
}

// A rate-limited credential must not fall back to anonymous: both paths share the per-registry quota.
func TestContainerRegistryService_InspectImageDigest_DoesNotFallBackToAnonymousOnCredentialRateLimit(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	createTestPullRegistry(t, db, "ghcr.io", "ghcr-user", "ghcr-token")

	var anonymousCalls int
	svc := newRegistryTestService(t, db, func(context.Context) (RegistryDaemonClient, error) {
		return &fakeRegistryDaemonClient{
			distributionInspectFn: func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
				if options.EncodedRegistryAuth == "" {
					anonymousCalls++
				}
				return mobyClient.DistributionInspectResult{}, errors.New(
					"Error response from daemon: toomanyrequests: retry-after: 1.246809ms, allowed: 44000/minute",
				)
			},
		}, nil
	})

	result, err := svc.InspectImageDigest(t.Context(), "ghcr.io/getarcaneapp/agent:latest", nil)
	require.Error(t, err)
	assert.Zero(t, anonymousCalls, "must not burn anonymous quota when the credential itself is rate limited")
	require.NotNil(t, result)
	assert.Equal(t, "credential", result.AuthMethod)
	assert.True(t, result.UsedCredential)
}

// Sub-millisecond retry-after values must not pin every retry to a fixed delay; the jittered exponential backoff applies.
func TestContainerRegistryService_InspectImageDigest_ShortRetryAfterUsesExponentialBackoff(t *testing.T) {
	db := setupContainerRegistryTestDB(t)

	var callTimes []time.Time
	svc := newRegistryTestService(t, db, func(context.Context) (RegistryDaemonClient, error) {
		return &fakeRegistryDaemonClient{
			distributionInspectFn: func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
				callTimes = append(callTimes, time.Now())
				return mobyClient.DistributionInspectResult{}, errors.New(
					"Error response from daemon: toomanyrequests: retry-after: 623.703µs, allowed: 44000/minute",
				)
			},
		}, nil
	})

	_, err := svc.InspectImageDigest(t.Context(), "ghcr.io/getarcaneapp/agent:latest", nil)
	require.Error(t, err)
	require.Len(t, callTimes, 5)
	firstGap := callTimes[1].Sub(callTimes[0])
	lastGap := callTimes[4].Sub(callTimes[3])
	// Jittered gaps are ~500ms then ~1.7s (±30%); a fixed 500ms delay keeps them equal.
	assert.Greater(t, lastGap, firstGap+digestRetryInitialInterval/2)
}

// The direct-HTTP fallback must not spend an anonymous request when a stored credential resolves the digest.
func TestContainerRegistryService_InspectImageDigest_FallbackUsesStoredCredentialsBeforeAnonymous(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	createTestPullRegistry(t, db, "ghcr.io", "ghcr-user", "ghcr-token")
	wantDigest := digest.FromString("fallback-stored-credentials").String()

	var anonymousCalls int
	svc := newRegistryTestService(t, db, func(context.Context) (RegistryDaemonClient, error) {
		return &fakeRegistryDaemonClient{
			distributionInspectFn: func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
				return mobyClient.DistributionInspectResult{}, errors.New("Error response from daemon: Not Found")
			},
		}, nil
	}, &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			// The version check never carries credentials; only manifest requests count.
			if req.URL.Path == "/v2/" {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: http.NoBody}, nil
			}
			authorization := req.Header.Get("Authorization")
			if authorization == "" {
				anonymousCalls++
				return nil, errors.New("unexpected anonymous registry request")
			}
			assert.Equal(t, "Basic "+base64.StdEncoding.EncodeToString([]byte("ghcr-user:ghcr-token")), authorization)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header: http.Header{
					"Docker-Content-Digest": []string{wantDigest},
					"Content-Type":          []string{"application/vnd.docker.distribution.manifest.v2+json"},
				},
				Body: http.NoBody,
			}, nil
		}),
	})

	result, err := svc.InspectImageDigest(t.Context(), "ghcr.io/getarcaneapp/agent:latest", nil)
	require.NoError(t, err)
	assert.Zero(t, anonymousCalls)
	assert.Equal(t, wantDigest, result.Digest)
	assert.Equal(t, "credential", result.AuthMethod)
	assert.Equal(t, "ghcr-user", result.AuthUsername)
	assert.True(t, result.UsedCredential)
}

func TestContainerRegistryService_InspectImageDigest_FallsBackWhenDistributionNotFound(t *testing.T) {
	wantDigest := digest.FromString("fallback-not-found").String()

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if registryPing(w, r, "") {
			return
		}
		if r.URL.Path == "/v2/team/app/manifests/1.2.3" {
			writeManifestHead(w, wantDigest)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	serverURL, err := url.Parse(server.URL)
	require.NoError(t, err)

	var calls int
	svc := newRegistryTestService(t, setupContainerRegistryTestDB(t), func(context.Context) (RegistryDaemonClient, error) {
		return &fakeRegistryDaemonClient{
			distributionInspectFn: func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
				calls++
				assert.Equal(t, serverURL.Host+"/team/app:1.2.3", imageRef)
				assert.Empty(t, options.EncodedRegistryAuth)
				return mobyClient.DistributionInspectResult{}, errors.New("Error response from daemon: Not Found")
			},
		}, nil
	}, server.Client())

	result, err := svc.InspectImageDigest(t.Context(), serverURL.Host+"/team/app:1.2.3", nil)
	require.NoError(t, err)
	assert.Equal(t, 1, calls)
	assert.Equal(t, wantDigest, result.Digest)
	assert.Equal(t, "anonymous", result.AuthMethod)
	assert.Equal(t, serverURL.Host, result.AuthRegistry)
}

func TestContainerRegistryService_InspectImageDigest_FallsBackWhenDistributionForbidden(t *testing.T) {
	wantDigest := digest.FromString("fallback-forbidden").String()

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if registryPing(w, r, "") {
			return
		}
		if r.URL.Path == "/v2/team/app/manifests/1.2.3" {
			writeManifestHead(w, wantDigest)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	serverURL, err := url.Parse(server.URL)
	require.NoError(t, err)

	var calls int
	svc := newRegistryTestService(t, setupContainerRegistryTestDB(t), func(context.Context) (RegistryDaemonClient, error) {
		return &fakeRegistryDaemonClient{
			distributionInspectFn: func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
				calls++
				assert.Equal(t, serverURL.Host+"/team/app:1.2.3", imageRef)
				assert.Empty(t, options.EncodedRegistryAuth)
				return mobyClient.DistributionInspectResult{}, errors.New("Error response from daemon: <html><body><h1>403 Forbidden</h1> Request forbidden by administrative r" +
					"ules. </body></html>")
			},
		}, nil
	}, server.Client())

	result, err := svc.InspectImageDigest(t.Context(), serverURL.Host+"/team/app:1.2.3", nil)
	require.NoError(t, err)
	assert.Equal(t, 1, calls)
	assert.Equal(t, wantDigest, result.Digest)
	assert.Equal(t, "anonymous", result.AuthMethod)
	assert.Equal(t, serverURL.Host, result.AuthRegistry)
}

func TestContainerRegistryService_InspectImageDigest_RetriesStoredCredentialsAfterRegistryAuth403(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	wantDigest := digest.FromString("stored-credential-fallback").String()

	var authHeaders []string
	var tokenURL string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		challenge := `Bearer realm="` + tokenURL + `",service="registry.example.com"`
		if registryPing(w, r, challenge) {
			return
		}
		switch r.URL.Path {
		case "/v2/team/app/manifests/1.2.3":
			authHeaders = append(authHeaders, r.Header.Get("Authorization"))
			switch r.Header.Get("Authorization") {
			case "Bearer credential-token":
				w.WriteHeader(http.StatusForbidden)
			case "Bearer anonymous-token":
				writeManifestHead(w, wantDigest)
			default:
				w.Header().Set("WWW-Authenticate", challenge)
				w.WriteHeader(http.StatusUnauthorized)
			}
		case "/token":
			username, password, ok := r.BasicAuth()
			if !ok {
				if !assert.Empty(t, r.Header.Get("Authorization")) {
					return
				}
				if !assert.NoError(t, json.MarshalWrite(w, map[string]string{
					"token": "anonymous-token",
				})) {
					return
				}
				return
			}
			if !assert.Equal(t, "stored-user", username) {
				return
			}
			if !assert.Equal(t, "stored-token", password) {
				return
			}
			if !assert.NoError(t, json.MarshalWrite(w, map[string]string{
				"token": "credential-token",
			})) {
				return
			}
		default:
			http.NotFound(w, r)
		}
	})
	server := httptest.NewTLSServer(handler)
	defer server.Close()
	tokenURL = server.URL + "/token"

	serverURL, err := url.Parse(server.URL)
	require.NoError(t, err)
	createTestPullRegistry(t, db, server.URL, "stored-user", "stored-token")

	svc := newRegistryTestService(t, db, func(context.Context) (RegistryDaemonClient, error) {
		return &fakeRegistryDaemonClient{
			distributionInspectFn: func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
				return mobyClient.DistributionInspectResult{}, errors.New("Error response from daemon: Not Found")
			},
		}, nil
	}, server.Client())

	result, err := svc.InspectImageDigest(t.Context(), serverURL.Host+"/team/app:1.2.3", nil)
	require.NoError(t, err)
	assert.Equal(t, wantDigest, result.Digest)
	// Stored credentials go first; only after rejection does the lookup retry anonymously.
	assert.Equal(t, []string{"Bearer credential-token", "Bearer anonymous-token"}, authHeaders)
	assert.Equal(t, "anonymous", result.AuthMethod)
	assert.False(t, result.UsedCredential)
}

func TestContainerRegistryService_InspectImageDigest_DoesNotFallbackOnTLSFailure(t *testing.T) {
	svc := newRegistryTestService(t, setupContainerRegistryTestDB(t), func(context.Context) (RegistryDaemonClient, error) {
		return &fakeRegistryDaemonClient{
			distributionInspectFn: func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
				assert.Equal(t, "registry.example.com/team/app:1.2.3", imageRef)
				assert.Empty(t, options.EncodedRegistryAuth)
				return mobyClient.DistributionInspectResult{}, errors.New("tls: failed to verify certificate: x509: certificate signed by unknown authority")
			},
		}, nil
	})

	result, err := svc.InspectImageDigest(t.Context(), "registry.example.com/team/app:1.2.3", nil)
	require.Error(t, err)
	require.NotNil(t, result)
	assert.Contains(t, strings.ToLower(err.Error()), "x509")
	assert.NotContains(t, err.Error(), "registry fallback failed")
	assert.Equal(t, "anonymous", result.AuthMethod)
	assert.Equal(t, "registry.example.com", result.AuthRegistry)
}

func TestContainerRegistryService_InspectImageDigest_PreservesDaemonAndFallbackErrors(t *testing.T) {
	daemonErr := errors.New("Error response from daemon: dial tcp: lookup registry.example.com on [::1]:53: dial udp [::1]:53: socket: address family not supported by protocol")
	fallbackErr := errors.New("dial tcp: i/o timeout")

	svc := newRegistryTestService(t, setupContainerRegistryTestDB(t), func(context.Context) (RegistryDaemonClient, error) {
		return &fakeRegistryDaemonClient{
			distributionInspectFn: func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
				return mobyClient.DistributionInspectResult{}, daemonErr
			},
		}, nil
	}, &http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, fallbackErr
		}),
	})

	result, err := svc.InspectImageDigest(t.Context(), "registry.example.com/team/app:1.2.3", nil)
	require.Error(t, err)
	require.NotNil(t, result)
	require.ErrorIs(t, err, daemonErr)
	assert.ErrorIs(t, err, fallbackErr)
}

func TestContainerRegistryService_InspectImageDigest_FallbackUsesDaemonMirror(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	createTestPullRegistry(t, db, "https://index.docker.io/v1/", "hub-user", "hub-secret")
	wantDigest := digest.FromString("daemon-mirror-digest").String()

	var mirrorAuthHeaders []string
	mirrorServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mirrorAuthHeaders = append(mirrorAuthHeaders, r.Header.Get("Authorization"))
		if registryPing(w, r, "") {
			return
		}
		if r.URL.Path == "/v2/lc121a/caddy-ui/manifests/latest" {
			writeManifestHead(w, wantDigest)
			return
		}
		http.NotFound(w, r)
	}))
	defer mirrorServer.Close()

	mirrorURL, err := url.Parse(mirrorServer.URL)
	require.NoError(t, err)

	var upstreamDials int
	baseTransport := mirrorServer.Client().Transport.(*http.Transport).Clone()
	baseTransport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != mirrorURL.Host {
			upstreamDials++
			return nil, context.DeadlineExceeded
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}

	var infoCalls int
	var distributionInspectCalls int
	daemonClient := &fakeRegistryDaemonClient{
		infoFn: func(context.Context, mobyClient.InfoOptions) (mobyClient.SystemInfoResult, error) {
			infoCalls++
			return mobyClient.SystemInfoResult{
				Info: mobySystem.Info{
					RegistryConfig: &mobyRegistry.ServiceConfig{
						Mirrors: []string{mirrorServer.URL + "/"},
						IndexConfigs: map[string]*mobyRegistry.IndexInfo{
							"docker.io": {
								Name:     "docker.io",
								Mirrors:  []string{mirrorServer.URL + "/"},
								Secure:   true,
								Official: true,
							},
						},
					},
				},
			}, nil
		},
		distributionInspectFn: func(context.Context, string, mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
			distributionInspectCalls++
			return mobyClient.DistributionInspectResult{}, context.DeadlineExceeded
		},
	}

	svc := newRegistryTestService(t, db, func(context.Context) (RegistryDaemonClient, error) {
		return daemonClient, nil
	}, &http.Client{Transport: baseTransport})

	result, err := svc.InspectImageDigest(t.Context(), "lc121a/caddy-ui:latest", nil)
	require.NoError(t, err)
	assert.Equal(t, wantDigest, result.Digest)
	assert.Equal(t, "anonymous", result.AuthMethod)
	assert.Equal(t, "docker.io", result.AuthRegistry)
	assert.Zero(t, distributionInspectCalls)
	assert.False(t, result.UsedCredential)
	assert.Zero(t, upstreamDials)
	require.NotEmpty(t, mirrorAuthHeaders)
	for _, header := range mirrorAuthHeaders {
		assert.Empty(t, header, "Docker Hub credentials must not be forwarded to mirror hosts")
	}

	second, err := svc.InspectImageDigest(t.Context(), "lc121a/caddy-ui:latest", nil)
	require.NoError(t, err)
	assert.Equal(t, wantDigest, second.Digest)
	assert.Equal(t, 1, infoCalls, "daemon registry config should be cached across lookups")
}

func TestContainerRegistryService_InspectImageDigest_PreservesAnonymousUnauthorizedWhenCredentialLookupFails(t *testing.T) {
	db := setupContainerRegistryTestDB(t)

	var tokenURL string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		challenge := `Bearer realm="` + tokenURL + `",service="registry.example.com"`
		if registryPing(w, r, challenge) {
			return
		}
		switch r.URL.Path {
		case "/v2/team/app/manifests/1.2.3":
			w.Header().Set("WWW-Authenticate", challenge)
			w.WriteHeader(http.StatusUnauthorized)
		case "/token":
			if !assert.NoError(t, json.MarshalWrite(w, map[string]string{
				"token": "anonymous-token",
			})) {
				return
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	tokenURL = server.URL + "/token"

	serverURL, err := url.Parse(server.URL)
	require.NoError(t, err)

	svc := newRegistryTestService(t, db, func(context.Context) (RegistryDaemonClient, error) {
		return &fakeRegistryDaemonClient{
			distributionInspectFn: func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
				return mobyClient.DistributionInspectResult{}, errors.New("Error response from daemon: Not Found")
			},
		}, nil
	}, server.Client())
	sqlDB, err := db.DB.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	result, err := svc.InspectImageDigest(t.Context(), serverURL.Host+"/team/app:1.2.3", nil)
	require.Error(t, err)
	require.NotNil(t, result)
	assert.Equal(t, "anonymous", result.AuthMethod)
	assert.Contains(t, err.Error(), "anonymous access unauthorized")
	assert.Contains(t, err.Error(), "401 Unauthorized")
	assert.Contains(t, err.Error(), "failed to load enabled registries")
}

func createRegistryWithRepositoryNames(t *testing.T, svc *ContainerRegistryService, repositoryNames ...string) *ContainerRegistry {
	t.Helper()

	registryRecord, err := svc.CreateRegistry(t.Context(), types.ContainerRegistry{
		URL:             "https://registry.example.com",
		Username:        "my-user",
		Token:           "my-token",
		RepositoryNames: repositoryNames,
		Enabled:         true,
	}, nil)
	require.NoError(t, err)

	return registryRecord
}

func fetchRegistry(t *testing.T, db *database.DB, id string) ContainerRegistry {
	t.Helper()

	var fetched ContainerRegistry
	require.NoError(t, db.WithContext(t.Context()).First(&fetched, "id = ?", id).Error)

	return fetched
}

func TestContainerRegistryService_CreateRegistry_NormalizesAndPersistsRepositoryNames(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	svc := newRegistryTestService(t, db, nil)

	registryRecord := createRegistryWithRepositoryNames(t, svc, " team ", "", "team", "team/platform", " team ")
	assert.Equal(t, database.StringSlice{"team", "team/platform"}, registryRecord.RepositoryNames)
	assert.Equal(t, database.StringSlice{"team", "team/platform"}, fetchRegistry(t, db, registryRecord.ID).RepositoryNames)
}

func TestContainerRegistryService_CreateRegistry_RejectsInvalidRepositoryName(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	svc := newRegistryTestService(t, db, nil)

	_, err := svc.CreateRegistry(t.Context(), types.ContainerRegistry{
		URL:             "https://registry.example.com",
		RepositoryNames: []string{"team:latest"},
		Enabled:         true,
	}, nil)
	require.ErrorIs(t, err, common.ErrValidation)
	fieldErr, ok := errors.AsType[*types.FieldError](err)
	require.True(t, ok)
	assert.Equal(t, "repositoryNames", fieldErr.Field)
}

func TestContainerRegistryService_UpdateRegistry_RepositoryNamesPointerSemantics(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	svc := newRegistryTestService(t, db, nil)

	registryRecord := createRegistryWithRepositoryNames(t, svc, "team", "team/platform")

	// A nil pointer leaves the existing names untouched.
	updated, err := svc.UpdateRegistry(t.Context(), registryRecord.ID, types.ContainerRegistry{
		Username: "updated-user",
	}, map[string]bool{"username": true})
	require.NoError(t, err)
	assert.Equal(t, database.StringSlice{"team", "team/platform"}, updated.RepositoryNames)

	updated, err = svc.UpdateRegistry(t.Context(), registryRecord.ID, types.ContainerRegistry{
		RepositoryNames: []string{},
	}, map[string]bool{"repositoryNames": true})
	require.NoError(t, err)
	assert.Empty(t, updated.RepositoryNames)
	assert.Empty(t, fetchRegistry(t, db, registryRecord.ID).RepositoryNames)
}

func TestContainerRegistryService_InspectImageDigest_ECRCredentials(t *testing.T) {
	const ecrHost = "123456789012.dkr.ecr.us-east-1.amazonaws.com"
	const ecrImageRef = ecrHost + "/team/app:latest"
	wantDigest := digest.FromString("ecr-credentials").String()

	t.Run("resolves stored ECR alongside caller credential for another registry", func(t *testing.T) {
		db := setupContainerRegistryTestDB(t)
		createTestPullRegistry(t, db, "https://index.docker.io/v1/", "docker-user", "docker-token")
		createTestECRRegistry(t, db, "ecr-password")

		var gotAuth mobyRegistry.AuthConfig
		svc := newRegistryTestService(t, db, func(context.Context) (RegistryDaemonClient, error) {
			return &fakeRegistryDaemonClient{
				distributionInspectFn: func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
					gotAuth = decodeRegistryAuth(t, options.EncodedRegistryAuth)
					return mobyClient.DistributionInspectResult{
						Descriptor: ocispec.Descriptor{Digest: digest.Digest(wantDigest)},
					}, nil
				},
			}, nil
		})

		result, err := svc.InspectImageDigest(t.Context(), ecrImageRef, []types.ContainerRegistryCredential{
			{URL: "https://index.docker.io/v1/", Username: "docker-user", Token: "docker-token", Enabled: true},
		})
		require.NoError(t, err)
		assert.Equal(t, "AWS", gotAuth.Username)
		assert.Equal(t, "ecr-password", gotAuth.Password)
		assert.Equal(t, wantDigest, result.Digest)
		assert.Equal(t, "credential", result.AuthMethod)
		assert.True(t, result.UsedCredential)
	})

	t.Run("skips unrelated ECR and caller-covered ECR entries", func(t *testing.T) {
		db := setupContainerRegistryTestDB(t)
		createTestPullRegistry(t, db, "https://index.docker.io/v1/", "docker-user", "docker-token")
		createTestECRRegistry(t, db, "stored-ecr-password")

		var gotAuth mobyRegistry.AuthConfig
		svc := newRegistryTestService(t, db, func(context.Context) (RegistryDaemonClient, error) {
			return &fakeRegistryDaemonClient{
				distributionInspectFn: func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
					gotAuth = decodeRegistryAuth(t, options.EncodedRegistryAuth)
					return mobyClient.DistributionInspectResult{
						Descriptor: ocispec.Descriptor{Digest: digest.Digest(wantDigest)},
					}, nil
				},
			}, nil
		})

		_, err := svc.InspectImageDigest(t.Context(), "docker.io/library/nginx:latest", nil)
		require.NoError(t, err)
		assert.Equal(t, "docker-user", gotAuth.Username)
		assert.Zero(t, svc.ecrCredentials.Len())

		_, err = svc.InspectImageDigest(t.Context(), ecrImageRef, []types.ContainerRegistryCredential{
			{URL: ecrHost, Username: "AWS", Token: "caller-ecr-password", Enabled: true},
		})
		require.NoError(t, err)
		assert.Equal(t, "caller-ecr-password", gotAuth.Password)
		assert.Zero(t, svc.ecrCredentials.Len())
	})

	t.Run("late reader cannot poison ECR cache after UpdateRegistry", func(t *testing.T) {
		db := setupContainerRegistryTestDB(t)
		record := createTestECRRegistry(t, db, "old-ecr-password")

		var gotAuth mobyRegistry.AuthConfig
		svc := newRegistryTestService(t, db, func(context.Context) (RegistryDaemonClient, error) {
			return &fakeRegistryDaemonClient{
				distributionInspectFn: func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
					gotAuth = decodeRegistryAuth(t, options.EncodedRegistryAuth)
					return mobyClient.DistributionInspectResult{
						Descriptor: ocispec.Descriptor{Digest: digest.Digest(wantDigest)},
					}, nil
				},
			}, nil
		})

		staleEntries, err := svc.loadEnabledRegistryEntries(t.Context())
		require.NoError(t, err)
		require.Len(t, staleEntries, 1)

		_, err = svc.UpdateRegistry(t.Context(), record.ID, types.ContainerRegistry{
			AWSRegion:          "us-east-1",
			AWSAccessKeyID:     "AKIAUPDATED",
			AWSSecretAccessKey: "updated-secret",
		}, map[string]bool{
			"awsRegion":          true,
			"awsAccessKeyId":     true,
			"awsSecretAccessKey": true,
		})
		require.NoError(t, err)

		newEncryptedToken, err := crypto.Encrypt("new-ecr-password")
		require.NoError(t, err)
		require.NoError(t, db.WithContext(t.Context()).Model(&ContainerRegistry{}).Where("id = ?", record.ID).Updates(map[string]any{
			"ecr_token":              newEncryptedToken,
			"ecr_token_generated_at": time.Now().UTC(),
		}).Error)

		staleCred, err := svc.resolveCachedCredential(t.Context(), staleEntries[0])
		require.NoError(t, err)
		assert.Equal(t, "old-ecr-password", staleCred.Token)

		_, err = svc.InspectImageDigest(t.Context(), ecrImageRef, nil)
		require.NoError(t, err)
		assert.Equal(t, "new-ecr-password", gotAuth.Password)
	})

	t.Run("prefers more specific saved namespace credential over host-wide caller credential", func(t *testing.T) {
		db := setupContainerRegistryTestDB(t)
		createTestPullRegistry(t, db, "ghcr.io/team", "team-user", "team-token")
		createTestECRRegistry(t, db, "unused-ecr-password")

		var gotAuth mobyRegistry.AuthConfig
		svc := newRegistryTestService(t, db, func(context.Context) (RegistryDaemonClient, error) {
			return &fakeRegistryDaemonClient{
				distributionInspectFn: func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
					gotAuth = decodeRegistryAuth(t, options.EncodedRegistryAuth)
					return mobyClient.DistributionInspectResult{
						Descriptor: ocispec.Descriptor{Digest: digest.Digest(wantDigest)},
					}, nil
				},
			}, nil
		})

		result, err := svc.InspectImageDigest(t.Context(), "ghcr.io/team/app:latest", []types.ContainerRegistryCredential{
			{URL: "ghcr.io", Username: "host-user", Token: "host-token", Enabled: true},
		})
		require.NoError(t, err)
		assert.Equal(t, "team-user", gotAuth.Username)
		assert.Equal(t, "team-token", gotAuth.Password)
		assert.Equal(t, wantDigest, result.Digest)
		assert.Zero(t, svc.ecrCredentials.Len())
	})

	t.Run("GetOrRefreshECRToken respects caller cancellation", func(t *testing.T) {
		db := setupContainerRegistryTestDB(t)
		record := createTestECRRegistry(t, db, "")
		svc := newRegistryTestService(t, db, nil)

		canceledCtx, cancel := context.WithCancel(t.Context())
		cancel()

		_, _, err := svc.GetOrRefreshECRToken(canceledCtx, record)
		require.ErrorIs(t, err, context.Canceled)
	})
}

func TestListImageTagsCredentials(t *testing.T) {
	for _, tt := range []struct {
		name         string
		wantUser     string
		wantPassword string
		external     []types.ContainerRegistryCredential
	}{
		{name: "stored", wantUser: "stored-user", wantPassword: "stored-token"},
		{
			name: "external overrides stored",
			external: []types.ContainerRegistryCredential{{
				URL:      "docker.io",
				Username: "external-user",
				Token:    "external-token",
				Enabled:  true,
			}},
			wantUser:     "external-user",
			wantPassword: "external-token",
		},
		{
			name:         "external for another registry keeps stored",
			wantUser:     "stored-user",
			wantPassword: "stored-token",
			external:     []types.ContainerRegistryCredential{{URL: "other.test", Username: "external-user", Token: "external-token", Enabled: true}},
		},
		{
			name:         "disabled external ignored",
			wantUser:     "stored-user",
			wantPassword: "stored-token",
			external:     []types.ContainerRegistryCredential{{URL: "docker.io", Username: "external-user", Token: "external-token", Enabled: false}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := setupContainerRegistryTestDB(t)
			createTestPullRegistry(t, db, "https://index.docker.io/v1/", "stored-user", "stored-token")
			calls := 0
			httpClient := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				assert.Equal(t, "registry-1.docker.io", req.URL.Host)
				if req.URL.Path == "/v2/" {
					return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Header: http.Header{}}, nil
				}
				calls++
				assert.Equal(t, "/v2/library/nginx/tags/list", req.URL.Path)
				user, password, _ := req.BasicAuth()
				assert.Equal(t, tt.wantUser, user)
				assert.Equal(t, tt.wantPassword, password)
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"name":"library/nginx","tags":["1.2.3","1.2.4"]}`)), Header: http.Header{}}, nil
			})}
			svc := newRegistryTestService(t, db, nil, httpClient)
			tags, err := svc.ListImageTags(t.Context(), "nginx:1.2.3", tt.external)
			require.NoError(t, err)
			assert.Equal(t, []string{"1.2.3", "1.2.4"}, tags)
			assert.Equal(t, 1, calls)
		})
	}
}

func TestListImageTagsDoesNotFallBackOnRateLimit(t *testing.T) {
	// The registry client retries 429s itself, so count credentialed and anonymous listings rather than requests.
	credentialed, anonymous := 0, 0
	svc := newRegistryTestService(t, setupContainerRegistryTestDB(t), nil, &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/v2/" {
			return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Header: http.Header{}}, nil
		}
		if req.Header.Get("Authorization") == "" {
			anonymous++
		} else {
			credentialed++
		}
		return &http.Response{StatusCode: http.StatusTooManyRequests, Body: http.NoBody, Header: http.Header{}}, nil
	})})
	tags, err := svc.ListImageTags(
		t.Context(),
		"registry.test/team/app:1.0.0",
		[]types.ContainerRegistryCredential{{
			URL:      "registry.test",
			Username: "user",
			Token:    "token",
			Enabled:  true,
		}},
	)
	require.Error(t, err)
	assert.Nil(t, tags)
	assert.Positive(t, credentialed)
	assert.Zero(t, anonymous, "a rate-limited credential must not spend the anonymous quota")
}

func TestListImageTagsCancellation(t *testing.T) {
	svc := newRegistryTestService(t, setupContainerRegistryTestDB(t), nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := svc.ListImageTags(ctx, "registry.test/team/app:1.0.0", nil)
	require.ErrorIs(t, err, context.Canceled, "error = %v", err)
}

func TestListImageTagsRejectedCredentialFallback(t *testing.T) {
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("user:token"))
	for _, tt := range []struct {
		name          string
		host          string
		wantTokenAuth []string
		wantError     bool
	}{
		{name: "private registry public image", host: "registry.test", wantTokenAuth: []string{basic, ""}},
		{name: "docker hub preserves quota", host: "docker.io", wantError: true, wantTokenAuth: []string{basic}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// The registry challenges at /v2/ and its token endpoint rejects the stored credential but serves anonymous tokens.
			var tokenAuth []string
			svc := newRegistryTestService(t, setupContainerRegistryTestDB(t), nil, &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case "/v2/":
					return &http.Response{
						StatusCode: http.StatusUnauthorized,
						Header:     http.Header{"Www-Authenticate": []string{`Bearer realm="https://auth.test/token"`}},
						Body:       http.NoBody,
					}, nil
				case "/token":
					tokenAuth = append(tokenAuth, req.Header.Get("Authorization"))
					if req.Header.Get("Authorization") != "" {
						return &http.Response{StatusCode: http.StatusUnauthorized, Header: http.Header{}, Body: http.NoBody}, nil
					}
					return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"token":"anonymous-token"}`))}, nil
				default:
					return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"tags":["1.0.1"]}`))}, nil
				}
			})})
			tags, err := svc.ListImageTags(t.Context(), tt.host+"/team/app:1.0.0", []types.ContainerRegistryCredential{{URL: tt.host, Username: "user", Token: "token", Enabled: true}})
			if tt.wantError {
				require.Error(t, err)
				assert.Nil(t, tags)
			} else {
				require.NoError(t, err)
				assert.Equal(t, []string{"1.0.1"}, tags)
			}
			assert.Equal(t, tt.wantTokenAuth, tokenAuth)
		})
	}
}

func newLabelTestRegistry(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(registry.New(registry.Logger(log.New(io.Discard, "", 0))))
	t.Cleanup(server.Close)
	serverURL, err := url.Parse(server.URL)
	require.NoError(t, err)
	return "localhost:" + serverURL.Port()
}

func pushLabeledImage(t *testing.T, imageRef string, imageLabels map[string]string) v1.Image {
	t.Helper()
	img, err := random.Image(64, 1)
	require.NoError(t, err)

	if imageLabels != nil {
		img, err = mutate.Config(img, v1.Config{Labels: imageLabels})
		require.NoError(t, err)
	}

	ref, err := name.ParseReference(imageRef)
	require.NoError(t, err)
	require.NoError(t, remote.Write(ref, img))
	return img
}

func TestContainerRegistryService_ImageConfig(t *testing.T) {
	host := newLabelTestRegistry(t)
	imageRef := host + "/getarcaneapp/arcane:next"
	img := pushLabeledImage(t, imageRef, map[string]string{
		OCIImageVersionLabel: "v2.8.0-next.66",
	})

	svc := newRegistryTestService(t, setupContainerRegistryTestDB(t), nil)

	cfg, err := svc.ImageConfig(t.Context(), imageRef, ImageConfigOptions{})
	require.NoError(t, err)
	assert.Equal(t, "v2.8.0-next.66", cfg.Config.Labels[OCIImageVersionLabel])

	// Digest references resolve too — the version service prefers them.
	imgDigest, err := img.Digest()
	require.NoError(t, err)
	cfg, err = svc.ImageConfig(t.Context(), host+"/getarcaneapp/arcane@"+imgDigest.String(), ImageConfigOptions{})
	require.NoError(t, err)
	assert.Equal(t, "v2.8.0-next.66", cfg.Config.Labels[OCIImageVersionLabel])
}

func TestContainerRegistryService_ImageConfigWithoutVersionLabel(t *testing.T) {
	host := newLabelTestRegistry(t)
	imageRef := host + "/getarcaneapp/arcane:next"
	pushLabeledImage(t, imageRef, nil)

	svc := newRegistryTestService(t, setupContainerRegistryTestDB(t), nil)
	cfg, err := svc.ImageConfig(t.Context(), imageRef, ImageConfigOptions{})
	require.NoError(t, err)
	assert.NotContains(t, cfg.Config.Labels, OCIImageVersionLabel)
}

func TestContainerRegistryService_ImageConfigErrorNotCached(t *testing.T) {
	host := newLabelTestRegistry(t)
	imageRef := host + "/getarcaneapp/arcane:next"

	svc := newRegistryTestService(t, setupContainerRegistryTestDB(t), nil)

	_, err := svc.ImageConfig(t.Context(), imageRef, ImageConfigOptions{})
	require.Error(t, err)

	// ...and the failure must not be cached: after the push the same ref resolves.
	pushLabeledImage(t, imageRef, map[string]string{
		OCIImageVersionLabel: "v2.8.0-next.67",
	})
	cfg, err := svc.ImageConfig(t.Context(), imageRef, ImageConfigOptions{})
	require.NoError(t, err)
	assert.Equal(t, "v2.8.0-next.67", cfg.Config.Labels[OCIImageVersionLabel])
}

func TestClassifyDigestError(t *testing.T) {
	cases := map[string]struct {
		err  error
		kind error
	}{
		"rate limit":         {errors.New("toomanyrequests: rate limit exceeded"), common.ErrUnavailable},
		"server error":       {&transport.Error{StatusCode: http.StatusBadGateway}, common.ErrUnavailable},
		"connection refused": {errors.New("dial tcp 10.0.0.1:443: connect: connection refused"), common.ErrUnavailable},
		"unauthorized":       {&transport.Error{StatusCode: http.StatusUnauthorized}, common.ErrBadRequest},
		"not found":          {&transport.Error{StatusCode: http.StatusNotFound}, common.ErrNotFound},
		"manifest unknown":   {errors.New("MANIFEST_UNKNOWN: manifest unknown"), common.ErrNotFound},
	}
	for name, tc := range cases {
		require.ErrorIs(t, classifyDigestError(tc.err), tc.kind, name)
	}

	plain := errors.New("x509: certificate signed by unknown authority")
	classified := classifyDigestError(plain)
	require.Equal(t, plain, classified)
	require.NotErrorIs(t, classified, common.ErrUnavailable)
	// A host that does not resolve never comes back, so it must not be retried like an outage.
	unknownHost := &url.Error{Op: "Get", URL: "https://invalid-registry.example.com/v2/", Err: &net.DNSError{Err: "no such host", Name: "invalid-registry.example.com", IsNotFound: true}}
	require.NotErrorIs(t, classifyDigestError(unknownHost), common.ErrUnavailable)
}

func newRegistryTestService(t *testing.T, db *database.DB, dockerClient registryDaemonGetter, httpClients ...*http.Client) *ContainerRegistryService {
	t.Helper()

	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	return NewContainerRegistryService(ContainerRegistryServiceParams{
		DB:              db,
		DockerClient:    dockerClient,
		KVService:       kvInternal.NewKVService(db),
		SettingsService: settingsService,
		HTTPClient:      slices.Concat(httpClients, []*http.Client{nil})[0],
	})
}
