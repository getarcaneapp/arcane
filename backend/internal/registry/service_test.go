package registry

import (
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	mobyAuthConfig "github.com/moby/moby/api/pkg/authconfig"
	mobyRegistry "github.com/moby/moby/api/types/registry"
	mobySystem "github.com/moby/moby/api/types/system"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	databaseTesting "getarcane.dev/arcane/v3/internal/database/testing"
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

func setupContainerRegistryTestDB(t *testing.T) *database.DB {
	t.Helper()

	db := databaseTesting.New(t)
	require.NoError(t, db.Exec("CREATE TABLE IF NOT EXISTS projects (id text PRIMARY KEY, name text, path text)").Error)

	crypto.InitEncryption(crypto.Config{
		Environment:   "test",
		EncryptionKey: "test-encryption-key-for-testing-32bytes-min",
	})

	return db
}

func createTestPullRegistry(t *testing.T, db *database.DB, localUrl, username, token string) {
	t.Helper()

	encryptedToken, err := crypto.Encrypt(token)
	require.NoError(t, err)

	require.NoError(t, db.SaveContainerRegistry(t.Context(), database.SaveContainerRegistryParams{
		ID:              uuid.New().String(),
		URL:             localUrl,
		Username:        username,
		Token:           encryptedToken,
		Enabled:         true,
		RegistryType:    RegistryTypeGeneric,
		RepositoryNames: database.StringSlice{},
		CreatedAt:       time.Now(),
	}))
}

func createTestECRRegistry(t *testing.T, db *database.DB, ecrPassword string) *database.ContainerRegistry {
	t.Helper()

	var encryptedToken string
	var generatedAt *time.Time
	if ecrPassword != "" {
		var err error
		encryptedToken, err = crypto.Encrypt(ecrPassword)
		require.NoError(t, err)
		generatedAt = new(time.Now().UTC())
	}

	record := &database.ContainerRegistry{
		ID:                  uuid.New().String(),
		URL:                 "123456789012.dkr.ecr.us-east-1.amazonaws.com",
		RegistryType:        RegistryTypeECR,
		AWSAccessKeyID:      new(""),
		AWSSecretAccessKey:  new(""),
		AWSRegion:           new("us-east-1"),
		ECRToken:            &encryptedToken,
		ECRTokenGeneratedAt: generatedAt,
		Enabled:             true,
		RepositoryNames:     database.StringSlice{},
		CreatedAt:           time.Now(),
	}
	require.NoError(t, db.SaveContainerRegistry(t.Context(), database.SaveContainerRegistryParams(*record)))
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

	decryptedSecret, decryptErr := crypto.Decrypt(kit.FromPtr(updated.AWSSecretAccessKey))
	require.NoError(t, decryptErr)
	require.Equal(t, "new-secret-key", decryptedSecret)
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

	require.NoError(t, db.SetContainerRegistryECRToken(t.Context(), database.SetContainerRegistryECRTokenParams{
		ID:                  reg.ID,
		URL:                 reg.URL,
		AWSRegion:           reg.AWSRegion,
		AWSAccessKeyID:      reg.AWSAccessKeyID,
		AWSSecretAccessKey:  reg.AWSSecretAccessKey,
		ECRToken:            new("cached-token"),
		ECRTokenGeneratedAt: new(time.Now().UTC()),
	}))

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
			UpdatedAt:    kit.FromPtr(existing.UpdatedAt),
		},
	})
	require.NoError(t, err)

	updated, err := db.GetContainerRegistry(t.Context(), existing.ID)
	require.NoError(t, err)
	assert.Empty(t, updated.AWSAccessKeyID)
	assert.Empty(t, updated.AWSSecretAccessKey)
}

func TestContainerRegistryService_SyncRegistries_ClearsGenericTokenWhenManagerSendsEmptyValue(t *testing.T) {
	db := setupContainerRegistryTestDB(t)
	createTestPullRegistry(t, db, "https://registry.example.com", "registry-user", "old-token")

	registries, err := db.ListAllContainerRegistries(t.Context())
	require.NoError(t, err)
	require.Len(t, registries, 1)
	existing := registries[0]

	svc := newRegistryTestService(t, db, nil)
	err = svc.SyncRegistries(t.Context(), []types.ContainerRegistrySync{
		{
			ID:           existing.ID,
			URL:          existing.URL,
			Username:     existing.Username,
			Token:        "",
			Enabled:      true,
			RegistryType: RegistryTypeGeneric,
			CreatedAt:    existing.CreatedAt,
			UpdatedAt:    kit.FromPtr(existing.UpdatedAt),
		},
	})
	require.NoError(t, err)

	updated, err := db.GetContainerRegistry(t.Context(), existing.ID)
	require.NoError(t, err)

	decryptedToken, err := crypto.Decrypt(updated.Token)
	require.NoError(t, err)
	assert.Empty(t, decryptedToken)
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

		updated, err := svc.UpdateRegistry(t.Context(), record.ID, types.ContainerRegistry{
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
		require.NoError(t, db.SetContainerRegistryECRToken(t.Context(), database.SetContainerRegistryECRTokenParams{
			ID:                  updated.ID,
			URL:                 updated.URL,
			AWSRegion:           updated.AWSRegion,
			AWSAccessKeyID:      updated.AWSAccessKeyID,
			AWSSecretAccessKey:  updated.AWSSecretAccessKey,
			ECRToken:            &newEncryptedToken,
			ECRTokenGeneratedAt: new(time.Now().UTC()),
		}))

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
