package agent

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json/v2"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"

	"kit.getarcane.app/fs"
	libcrypto "kit.getarcane.app/sys/crypto"

	certgen "getarcane.dev/cli/v3/pkg/generate"
)

func TestMain(m *testing.M) {
	libcrypto.InitEncryption(libcrypto.Config{
		EncryptionKey: "test-encryption-key-for-agent-mtls-32bytes-min",
		Environment:   "test",
	})
	os.Exit(m.Run())
}

func initAgentTestCrypto(t *testing.T) {
	t.Helper()
	libcrypto.InitEncryption(libcrypto.Config{
		EncryptionKey: "test-encryption-key-for-agent-mtls-32bytes-min",
		Environment:   "test",
	})
}

func newTestClientKey(t *testing.T) ([]byte, string) {
	t.Helper()
	key, err := certgen.GenerateMLDSA87PrivateKey()
	require.NoError(t, err)
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	require.NoError(t, err)
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}),
		string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER}))
}

func writeTestClientAssets(t *testing.T, dir string, assets *GeneratedMTLSAssets, keyPEM []byte) {
	t.Helper()
	for _, file := range assets.Files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, file.Name), []byte(file.Content), fs.FilePerm))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, generatedMTLSClientKeyName), keyPEM, 0o600))
}

func TestMTLSServer_GeneratesManagerCA(t *testing.T) {
	cfg := NewMTLS(MTLSConfig{
		Mode:      MTLSModeRequired,
		AssetsDir: t.TempDir(),
		AppURL:    "https://manager.example.com",
	})

	server, err := cfg.Server(t.Context())
	require.NoError(t, err)
	require.NotNil(t, server.GetConfigForClient)
	web, err := server.GetConfigForClient(&tls.ClientHelloInfo{SignatureSchemes: []tls.SignatureScheme{tls.ECDSAWithP256AndSHA256, tls.PSSWithSHA256}})
	require.NoError(t, err)
	require.NotNil(t, web)
	require.Equal(t, tls.NoClientCert, web.ClientAuth)
	agentConfig, err := server.GetConfigForClient(&tls.ClientHelloInfo{SignatureSchemes: []tls.SignatureScheme{tls.MLDSA87}})
	require.NoError(t, err)
	require.Nil(t, agentConfig, "agents use the original server config")
	require.Equal(t, tls.VerifyClientCertIfGiven, server.ClientAuth)
	require.NotEmpty(t, cfg.CAFile)
	require.FileExists(t, cfg.CAFile)

	configured := NewMTLS(MTLSConfig{
		Mode:      MTLSModeRequired,
		CAFile:    filepath.Join(t.TempDir(), "ca.crt"),
		AssetsDir: t.TempDir(),
	})
	_, err = configured.Server(t.Context())
	require.ErrorContains(t, err, "failed to load agent mTLS CA file")
	require.FileNotExists(t, filepath.Join(configured.AssetsDir, generatedMTLSCACertFileName))
}

func TestMTLSIssueClient(t *testing.T) {
	cfg := NewMTLS(MTLSConfig{
		Mode:      MTLSModeRequired,
		AssetsDir: t.TempDir(),
		AppURL:    "https://manager.example.com",
	})

	unissued, err := cfg.IssueClient(t.Context(), IssueClientOptions{EnvironmentID: "env-123"})
	require.NoError(t, err)
	require.False(t, unissued.CertIssued)
	require.Len(t, unissued.Files, 1, "nothing is issued without a certificate signing request")

	keyPEM, csr := newTestClientKey(t)
	assets, err := cfg.IssueClient(t.Context(), IssueClientOptions{EnvironmentID: "env-123", CSR: csr})
	require.NoError(t, err)
	require.NotNil(t, assets)
	require.Empty(t, cfg.CAFile)
	issued, err := cfg.ClientCertificate(t.Context(), "env-123")
	require.NoError(t, err)
	require.Equal(t, "env-123.agent.tunnel.internal", issued.Subject.CommonName)
	require.Equal(t, "./arcane-agent-certs", assets.HostDirHint)
	require.Len(t, assets.Files, 2)
	require.Equal(t, "ca.crt", assets.Files[0].Name)
	require.Contains(t, assets.Files[0].Content, "BEGIN CERTIFICATE")
	require.Equal(t, "/app/data/agent-mtls-client/ca.crt", assets.Files[0].ContainerPath)
	require.Equal(t, "/app/data/agent-mtls-client/agent.crt", assets.Files[1].ContainerPath)
	require.FileNotExists(t, filepath.Join(cfg.AssetsDir, generatedClientMTLSSubdir, "env-123", generatedMTLSClientKeyName))
	_, err = tls.X509KeyPair([]byte(assets.Files[1].Content), keyPEM)
	require.NoError(t, err)

	certBlock, _ := pem.Decode([]byte(assets.Files[1].Content))
	require.NotNil(t, certBlock)
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	require.NoError(t, err)
	publicKey, ok := cert.PublicKey.(*mldsa.PublicKey)
	require.True(t, ok)
	require.Equal(t, mldsa.MLDSA87(), publicKey.Parameters())
	require.Equal(t, "env-123.agent.tunnel.internal", cert.Subject.CommonName)
	require.Len(t, cert.URIs, 1)
	require.Equal(t, "spiffe://manager.example.com/agent/env-123", cert.URIs[0].String())
}

func TestMTLSManagerClientEnroll_RejectsPlainHTTPEnrollment(t *testing.T) {
	cfg := NewMTLS(MTLSConfig{
		Mode:       MTLSModeRequired,
		AssetsDir:  t.TempDir(),
		ManagerURL: "http://manager.example.com/api",
	})

	err := cfg.enrollClient(t.Context(), "valid-token")
	require.Error(t, err)
	require.Contains(t, err.Error(), "ARCANE_MANAGER_API_URL to use https for certificate enrollment")

	cfg.CertFile = filepath.Join(t.TempDir(), "agent.crt")
	cfg.KeyFile = filepath.Join(t.TempDir(), "agent.key")
	require.NoError(t, cfg.enrollClient(t.Context(), "valid-token"), "configured client files skip enrollment")
}

func TestMTLSManagerClientEnroll_EnrollsWithoutUnusableGeneratedCert(t *testing.T) {
	manager := NewMTLS(MTLSConfig{
		Mode:      MTLSModeRequired,
		AssetsDir: t.TempDir(),
		AppURL:    "https://manager.example.com",
	})

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var enrollReq EnrollMTLSRequest
		if r.TLS == nil || len(r.TLS.PeerCertificates) > 0 || json.UnmarshalRead(r.Body, &enrollReq) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		enrollment, enrollErr := manager.IssueEnrollment(r.Context(), IssueClientOptions{
			EnvironmentID: "env-renew",
			CSR:           enrollReq.CSR,
		})
		if enrollErr != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.MarshalWrite(w, EnrollMTLSResponse{Files: enrollment.Assets.Files})
	}))
	t.Cleanup(server.Close)

	caPath := filepath.Join(t.TempDir(), "manager.crt")
	require.NoError(t, os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: server.Certificate().Raw,
	}), 0o600))

	assetsDir := filepath.Join(t.TempDir(), "assets")
	require.NoError(t, os.MkdirAll(assetsDir, 0o700))
	certPath := filepath.Join(assetsDir, generatedMTLSClientCertName)
	keyPath := filepath.Join(assetsDir, generatedMTLSClientKeyName)
	require.NoError(t, os.WriteFile(certPath, []byte("not a certificate"), 0o600))
	require.NoError(t, os.WriteFile(keyPath, []byte("not a key"), 0o600))

	cfg := NewMTLS(MTLSConfig{
		Mode:       MTLSModeRequired,
		CAFile:     caPath,
		CertFile:   certPath,
		KeyFile:    keyPath,
		AssetsDir:  assetsDir,
		ManagerURL: server.URL + "/api",
	})

	require.NoError(t, cfg.enrollClient(t.Context(), "valid-token"))
	_, reason := loadClientCertificate(certPath, keyPath, time.Now(), 0)
	require.Empty(t, reason)
	require.FileNotExists(t, filepath.Join(assetsDir, generatedMTLSPendingKeyName))
	require.FileNotExists(t, filepath.Join(manager.AssetsDir, generatedClientMTLSSubdir, "env-renew", generatedMTLSClientKeyName))
}

func TestMTLSManagerClientEnroll_UsesDownloadedCAPathWhenPresent(t *testing.T) {
	assetsDir := t.TempDir()
	caPath := filepath.Join(assetsDir, generatedMTLSCACertFileName)

	keyPEM, csr := newTestClientKey(t)
	generated, err := NewMTLS(MTLSConfig{
		Mode:      MTLSModeRequired,
		AssetsDir: t.TempDir(),
		AppURL:    "https://manager.example.com",
	}).IssueClient(t.Context(), IssueClientOptions{EnvironmentID: "env-existing", CSR: csr})
	require.NoError(t, err)
	require.NotNil(t, generated)
	writeTestClientAssets(t, assetsDir, generated, keyPEM)

	cfg := NewMTLS(MTLSConfig{
		Mode:       MTLSModeRequired,
		AssetsDir:  assetsDir,
		ManagerURL: "https://manager.example.com/api",
	})

	require.NoError(t, cfg.enrollClient(t.Context(), "valid-token"))
	require.NotEmpty(t, cfg.CertFile)
	require.NotEmpty(t, cfg.KeyFile)
	require.FileExists(t, cfg.CertFile)
	require.FileExists(t, cfg.KeyFile)
	require.Equal(t, caPath, cfg.CAFile)
}

func TestRemoveStaleLock_RemovesOldLockDespiteLivePID(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), ".ca.lock")
	oldTimestamp := time.Now().Add(-(2*managerCALockTimeout + time.Second)).UTC().Format(time.RFC3339Nano)
	require.NoError(t, os.WriteFile(lockPath, fmt.Appendf(nil, "%d %s\n", os.Getpid(), oldTimestamp), 0o600))

	require.True(t, removeStaleLock(t.Context(), lockPath))
	require.FileNotExists(t, lockPath)
}

func TestTunnelServerRequireCertificateIdentity_RejectsWrongEnvironmentURI(t *testing.T) {
	tunnels := NewTunnelRegistry()
	uriSAN, err := url.Parse("spiffe://manager.example.com/agent/env-a")
	require.NoError(t, err)
	cert := &x509.Certificate{URIs: []*url.URL{uriSAN}}
	state := &tls.ConnectionState{
		PeerCertificates: []*x509.Certificate{cert},
		VerifiedChains:   [][]*x509.Certificate{{cert}},
	}
	server := NewTunnelServer(TunnelServerOptions{
		StreamWindowMiB: testStreamWindowMiB,
		Registry:        tunnels,
		MTLS:            NewMTLS(MTLSConfig{Mode: MTLSModeRequired, AppURL: "https://manager.example.com"}),
	})

	require.NoError(t, server.requireCertificateIdentity(state, "env-a"))
	require.Error(t, server.requireCertificateIdentity(state, "env-b"))

	server.MTLS.AppURL = "https://other.example.com"
	require.Error(t, server.requireCertificateIdentity(state, "env-a"), "a different trust domain must not match")
}

func TestTunnelServerRequiredMTLS_RejectsDirectTLSWithoutVerifiedClientCertificate(t *testing.T) {
	tunnels := NewTunnelRegistry()
	server := NewTunnelServer(TunnelServerOptions{
		StreamWindowMiB: testStreamWindowMiB,
		Registry:        tunnels,
		MTLS:            NewMTLS(MTLSConfig{Mode: MTLSModeRequired}),
	})

	req := httptest.NewRequest(http.MethodGet, "https://manager.example.com/api/tunnel/connect", http.NoBody)
	req.TLS = &tls.ConnectionState{}
	require.ErrorContains(t, server.requireCertificateIdentity(req.TLS, "env-a"), "verified agent mTLS client certificate is required")

	server.MTLS = NewMTLS(MTLSConfig{Mode: MTLSModeOptional})
	require.NoError(t, server.requireCertificateIdentity(req.TLS, "env-a"))
}

func TestLoadClientCertificate_RenewBeforeOnlyAppliesWhenRequested(t *testing.T) {
	assetsDir := t.TempDir()
	keyPEM, csr := newTestClientKey(t)
	assets, err := NewMTLS(MTLSConfig{
		Mode:      MTLSModeRequired,
		AssetsDir: t.TempDir(),
		AppURL:    "https://manager.example.com",
	}).IssueClient(t.Context(), IssueClientOptions{EnvironmentID: "env-window", CSR: csr})
	require.NoError(t, err)
	writeTestClientAssets(t, assetsDir, assets, keyPEM)

	certPath := filepath.Join(assetsDir, generatedMTLSClientCertName)
	keyPath := filepath.Join(assetsDir, generatedMTLSClientKeyName)
	cert, reason := loadClientCertificate(certPath, keyPath, time.Now(), 0)
	require.Empty(t, reason)

	nearExpiry := cert.Leaf.NotAfter.Add(-24 * time.Hour)
	_, reason = loadClientCertificate(certPath, keyPath, nearExpiry, 0)
	require.Empty(t, reason, "a certificate inside the renewal window stays usable when no window is requested")

	_, reason = loadClientCertificate(certPath, keyPath, nearExpiry, agentMTLSRenewBefore)
	require.Contains(t, reason, "expires soon")
}

func TestMTLSIssueClient_ReissuesMismatchedKeyPair(t *testing.T) {
	cfg := NewMTLS(MTLSConfig{
		Mode:      MTLSModeRequired,
		AssetsDir: t.TempDir(),
		AppURL:    "https://manager.example.com",
	})
	_, originalCSR := newTestClientKey(t)
	_, err := cfg.IssueClient(t.Context(), IssueClientOptions{EnvironmentID: "env-123", CSR: originalCSR})
	require.NoError(t, err)

	replacementKeyPEM, replacementCSR := newTestClientKey(t)
	assets, err := cfg.IssueClient(t.Context(), IssueClientOptions{EnvironmentID: "env-123", CSR: replacementCSR})
	require.NoError(t, err)
	require.True(t, assets.CertIssued, "a key that no longer matches the certificate must be reissued")
	_, err = tls.X509KeyPair([]byte(assets.Files[1].Content), replacementKeyPEM)
	require.NoError(t, err)
}

func TestMTLSIssueClient_PreservesCertificateWhenEnvironmentNameChanges(t *testing.T) {
	cfg := NewMTLS(MTLSConfig{
		Mode:      MTLSModeRequired,
		AssetsDir: t.TempDir(),
		AppURL:    "https://manager.example.com",
	})
	_, csr := newTestClientKey(t)
	original, err := cfg.IssueClient(t.Context(), IssueClientOptions{EnvironmentID: "env-123", EnvironmentName: "", CSR: csr})
	require.NoError(t, err)

	renamed, err := cfg.IssueClient(t.Context(), IssueClientOptions{EnvironmentID: "env-123", EnvironmentName: "Lab Server", CSR: csr})
	require.NoError(t, err)
	require.False(t, renamed.CertIssued)
	require.Equal(t, original.Files[1].Content, renamed.Files[1].Content)

	certBlock, _ := pem.Decode([]byte(renamed.Files[1].Content))
	require.NotNil(t, certBlock)
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	require.NoError(t, err)
	require.Equal(t, "env-123.agent.tunnel.internal", cert.Subject.CommonName)
}

func TestCAKey_EncryptedOnDiskWhenCryptoInitialized(t *testing.T) {
	initAgentTestCrypto(t)

	assetsDir := t.TempDir()
	ca, generated, err := ensureManagerCA(t.Context(), assetsDir)
	require.NoError(t, err)
	require.True(t, generated)

	raw, err := os.ReadFile(filepath.Join(assetsDir, generatedMTLSCAKeyFileName))
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(string(raw), caKeyEncryptedPrefix))
	require.NotContains(t, string(raw), "BEGIN PRIVATE KEY", "encrypted CA key file must not contain plain PEM markers")

	reused, generated, err := ensureManagerCA(t.Context(), assetsDir)
	require.NoError(t, err)
	require.False(t, generated, "the encrypted CA key must decrypt and be reused")
	require.Equal(t, ca.Certificate, reused.Certificate)

	_, err = NewMTLS(MTLSConfig{
		Mode:      MTLSModeRequired,
		AssetsDir: assetsDir,
		AppURL:    "https://manager.example.com",
	}).IssueClient(t.Context(), IssueClientOptions{EnvironmentID: "env-round"})
	require.NoError(t, err)
}

func TestCAKey_EncryptionFailureReturnsError(t *testing.T) {
	originalEncrypt := caKeyEncrypt
	t.Cleanup(func() {
		caKeyEncrypt = originalEncrypt
	})
	caKeyEncrypt = func(string) (string, error) {
		return "", errors.New("encrypt failed")
	}

	assetsDir := t.TempDir()
	_, _, err := ensureManagerCA(t.Context(), assetsDir)
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to encrypt agent mTLS CA private key")
	require.FileNotExists(t, filepath.Join(assetsDir, generatedMTLSCAKeyFileName))
}

func TestMTLSServer_MigratesLegacyP384CA(t *testing.T) {
	assetsDir := t.TempDir()
	// The CA path is configured explicitly; it must be migrated at startup like the default one.
	cfg := MTLSConfig{
		Mode: MTLSModeRequired, AssetsDir: assetsDir, AppURL: "https://manager.example.com",
		CAFile: filepath.Join(assetsDir, generatedMTLSCACertFileName),
	}

	legacyKey, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	require.NoError(t, err)
	caTemplate, err := certgen.NewAgentMTLSCATemplate()
	require.NoError(t, err)
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &legacyKey.PublicKey, legacyKey)
	require.NoError(t, err)
	legacyCA, err := x509.ParseCertificate(caDER)
	require.NoError(t, err)
	keyDER, err := x509.MarshalPKCS8PrivateKey(legacyKey)
	require.NoError(t, err)
	encryptedKey, err := libcrypto.Encrypt(string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(assetsDir, generatedMTLSCACertFileName), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), fs.FilePerm))
	require.NoError(t, os.WriteFile(filepath.Join(assetsDir, generatedMTLSCAKeyFileName), []byte(caKeyEncryptedPrefix+encryptedKey), 0o600))

	clientTemplate, err := certgen.NewAgentMTLSClientTemplate("env-old", "", certgen.BuildAgentMTLSURISAN(cfg.AppURL, "env-old"))
	require.NoError(t, err)
	clientDER, err := x509.CreateCertificate(rand.Reader, clientTemplate, legacyCA, &legacyKey.PublicKey, legacyKey)
	require.NoError(t, err)
	clientCert, err := x509.ParseCertificate(clientDER)
	require.NoError(t, err)
	clientDir := filepath.Join(assetsDir, generatedClientMTLSSubdir, "env-old")
	require.NoError(t, os.MkdirAll(clientDir, fs.DirPerm))
	require.NoError(t, os.WriteFile(filepath.Join(clientDir, generatedMTLSClientCertName), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: clientDER}), fs.FilePerm))
	verifies := func(serverTLS *tls.Config) error {
		_, verifyErr := clientCert.Verify(x509.VerifyOptions{Roots: serverTLS.ClientCAs, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
		return verifyErr
	}

	manager := NewMTLS(cfg)
	serverTLS, err := manager.Server(t.Context())
	require.NoError(t, err)
	ca, generated, err := ensureManagerCA(t.Context(), assetsDir)
	require.NoError(t, err)
	require.False(t, generated)
	require.True(t, supportedGeneratedKey(ca.Leaf.PublicKey), "the P-384 CA must be replaced with ML-DSA-87")
	require.NoError(t, verifies(serverTLS), "the not yet migrated agent must still connect")
	require.Nil(t, serverTLS.GetConfigForClient, "legacy clients still need a certificate request")

	_, csr := newTestClientKey(t)
	assets, err := manager.IssueClient(t.Context(), IssueClientOptions{EnvironmentID: "env-old", CSR: csr})
	require.NoError(t, err)
	require.True(t, assets.CertIssued)
	reissued, err := manager.ClientCertificate(t.Context(), "env-old")
	require.NoError(t, err)
	_, err = reissued.Verify(x509.VerifyOptions{Roots: serverTLS.ClientCAs, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	require.NoError(t, err, "the running server must verify certificates from the new CA")
	require.NoError(t, verifies(serverTLS), "the running server must keep trusting the legacy CA until restart")
	require.FileExists(t, filepath.Join(assetsDir, generatedMTLSLegacyCAName))

	server := NewTunnelServer(TunnelServerOptions{Registry: NewTunnelRegistry(), MTLS: manager, StreamWindowMiB: testStreamWindowMiB})
	legacyState := &tls.ConnectionState{PeerCertificates: []*x509.Certificate{clientCert}, VerifiedChains: [][]*x509.Certificate{{clientCert, legacyCA}}}
	require.NoError(t, server.requireCertificateIdentity(legacyState, "env-old"), "an agent that missed its enrollment response must still connect")
	reissuedState := &tls.ConnectionState{PeerCertificates: []*x509.Certificate{reissued}, VerifiedChains: [][]*x509.Certificate{{reissued, ca.Leaf}}}
	require.NoError(t, server.requireCertificateIdentity(reissuedState, "env-old"))
	require.True(t, server.presentsCurrentCA(reissuedState))
	require.False(t, server.presentsCurrentCA(legacyState))
	require.NoError(t, server.requireCertificateIdentity(legacyState, "env-old"), "a new cert that was not accepted as a tunnel must not lock out the legacy agent")
	manager.migrated.Store("env-old", true)
	require.Error(t, server.requireCertificateIdentity(legacyState, "env-old"), "the legacy cert must be refused once the agent connected with its new one")

	serverTLS, err = NewMTLS(cfg).Server(t.Context())
	require.NoError(t, err)
	require.Error(t, verifies(serverTLS), "legacy trust must end on the next startup once every agent re-enrolled")
	require.FileNotExists(t, filepath.Join(assetsDir, generatedMTLSLegacyCAName))
}

func TestMTLSServer_KeepsSuppliedCAAtGeneratedPath(t *testing.T) {
	assetsDir := t.TempDir()
	caKey, err := certgen.GenerateMLDSA87PrivateKey()
	require.NoError(t, err)
	caTemplate, err := certgen.NewAgentMTLSCATemplate()
	require.NoError(t, err)
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, caKey.PublicKey(), caKey)
	require.NoError(t, err)
	keyDER, err := x509.MarshalPKCS8PrivateKey(caKey)
	require.NoError(t, err)
	certPath := filepath.Join(assetsDir, generatedMTLSCACertFileName)
	keyPath := filepath.Join(assetsDir, generatedMTLSCAKeyFileName)
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	require.NoError(t, os.WriteFile(certPath, certPEM, fs.FilePerm))
	require.NoError(t, os.WriteFile(keyPath, keyPEM, 0o600))

	manager := NewMTLS(MTLSConfig{Mode: MTLSModeRequired, AssetsDir: assetsDir, CAFile: certPath, AppURL: "https://manager.example.com"})
	_, err = manager.Server(t.Context())
	require.NoError(t, err)
	_, csr := newTestClientKey(t)
	assets, err := manager.IssueClient(t.Context(), IssueClientOptions{EnvironmentID: "env-custom", CSR: csr})
	require.NoError(t, err)
	require.Nil(t, assets, "Arcane must not issue from a supplied CA")

	gotCert, err := os.ReadFile(certPath)
	require.NoError(t, err)
	gotKey, err := os.ReadFile(keyPath)
	require.NoError(t, err)
	require.Equal(t, certPEM, gotCert)
	require.Equal(t, keyPEM, gotKey)
}
