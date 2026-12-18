package generate

import (
	"context"
	"crypto"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"
	"kit.getarcane.app/fs/atomic"
)

type (
	agentMTLSPaths struct {
		CACertPath     string `json:"cACertPath"`
		CAKeyPath      string `json:"cAKeyPath"`
		ClientCertPath string `json:"clientCertPath"`
		ClientKeyPath  string `json:"clientKeyPath"`
	}

	serverTLSPaths struct {
		CertPath string `json:"certPath"`
		KeyPath  string `json:"keyPath"`
	}
)

const (
	certValidity       = 5 * 365 * 24 * time.Hour
	agentMTLSDNSSuffix = ".agent.tunnel.internal"
)

var agentMTLSNameSanitizer = regexp.MustCompile(`[^a-z0-9-]+`)

func newMTLSCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "mtls",
		Synopsis: "Generate Arcane agent mTLS assets",
		Help:     `Generate an Arcane-managed agent mTLS CA and agent client certificate bundle using ML-DSA-87.`,
		Flags: cli.Flags{
			cli.Flag[string]{Name: "out-dir", Default: "./agent-mtls", Usage: "directory to write generated agent mTLS assets"},
			cli.Flag[string]{Name: "agent-id", Default: "local-agent", Usage: "Agent ID to embed in the generated certificate"},
			cli.Flag[string]{Name: "app-url", Default: "http://localhost:3552", Usage: "Arcane manager app URL to embed as the agent mTLS SPIFFE trust domain"},
		},
		Before: noArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				outDir string
				envID  string
				appURL string
			}{
				outDir: cmd.Flag[string]("out-dir"),
				envID:  cmd.Flag[string]("agent-id"),
				appURL: cmd.Flag[string]("app-url"),
			}

			return generateMTLSOutput(cmd, opts.outDir, opts.envID, opts.appURL)
		},
	}
	return cmd
}

func newTLSCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "tls",
		Synopsis: "Generate Arcane HTTPS TLS assets",
		Help:     `Generate a self-signed Arcane HTTPS server certificate bundle using ML-DSA-87. HTTPS clients must support ML-DSA-87 certificates.`,
		Flags: cli.Flags{
			cli.Flag[string]{Name: "out-dir", Default: "./arcane-tls", Usage: "directory to write generated Arcane TLS assets"},
			cli.Flag[string]{Name: "common-name", Default: "localhost", Usage: "certificate common name"},
			cli.Flag[[]string]{Name: "host", Default: []string{"localhost", "127.0.0.1"}, Usage: "DNS name or IP SAN to include; repeat flag to add more"},
			cli.Flag[string]{Name: "cert-name", Default: "server.crt", Usage: "certificate file name to write under out-dir"},
			cli.Flag[string]{Name: "key-name", Default: "server.key", Usage: "private key file name to write under out-dir"},
		},
		Before: noArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				outDir     string
				commonName string
				certName   string
				keyName    string
				hosts      []string
			}{
				outDir:     cmd.Flag[string]("out-dir"),
				commonName: cmd.Flag[string]("common-name"),
				hosts:      strings.Split(strings.Join(cmd.Flag[[]string]("host"), ","), ","),
				certName:   cmd.Flag[string]("cert-name"),
				keyName:    cmd.Flag[string]("key-name"),
			}

			return generateTLSOutput(cmd, opts.outDir, opts.commonName, opts.hosts, opts.certName, opts.keyName)
		},
	}
	return cmd
}

func generateMTLSOutput(cmd *cli.Context, mtlsOutDir, mtlsEnvID, mtlsAppURL string) error {
	w := os.Stdout
	outDir, err := filepath.Abs(strings.TrimSpace(mtlsOutDir))
	if err != nil {
		return fmt.Errorf("failed to resolve output directory: %w", err)
	}

	paths, err := generateAgentMTLSBundle(cmd.Ctx, outDir, strings.TrimSpace(mtlsEnvID), strings.TrimSpace(mtlsAppURL))
	if err != nil {
		return err
	}

	if jsonOutput(cmd) {
		return printJSON(paths)
	}
	_, _ = fmt.Fprintln(w, "Generated Arcane agent mTLS assets (ML-DSA-87)")
	_, _ = fmt.Fprintf(w, "CA cert: %s\n", paths.CACertPath)
	_, _ = fmt.Fprintf(w, "CA key: %s\n", paths.CAKeyPath)
	_, _ = fmt.Fprintf(w, "Agent cert: %s\n", paths.ClientCertPath)
	_, _ = fmt.Fprintf(w, "Agent key: %s\n", paths.ClientKeyPath)
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "Manager env")
	_, _ = fmt.Fprintf(w, "ARCANE_AGENT_MTLS_MODE=required\nARCANE_AGENT_MTLS_CA_FILE=%s\n", paths.CACertPath)
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "Agent env")
	_, _ = fmt.Fprintf(w, "ARCANE_AGENT_MTLS_MODE=required\nARCANE_AGENT_MTLS_CA_FILE=%s\nARCANE_AGENT_MTLS_CERT_FILE=%s\nARCANE_AGENT_MTLS_KEY_FILE=%s\n",
		paths.CACertPath, paths.ClientCertPath, paths.ClientKeyPath)
	return nil
}

func generateTLSOutput(cmd *cli.Context, tlsOutDir, tlsCommonName string, tlsHosts []string, tlsCertName, tlsKeyName string) error {
	w := os.Stdout
	outDir, err := filepath.Abs(strings.TrimSpace(tlsOutDir))
	if err != nil {
		return fmt.Errorf("failed to resolve output directory: %w", err)
	}

	paths, err := generateServerTLSBundle(cmd.Ctx, outDir, strings.TrimSpace(tlsCommonName), tlsHosts, strings.TrimSpace(tlsCertName), strings.TrimSpace(tlsKeyName))
	if err != nil {
		return err
	}

	if jsonOutput(cmd) {
		return printJSON(paths)
	}
	_, _ = fmt.Fprintln(w, "Generated Arcane TLS assets (ML-DSA-87)")
	_, _ = fmt.Fprintf(w, "Server cert: %s\n", paths.CertPath)
	_, _ = fmt.Fprintf(w, "Server key: %s\n", paths.KeyPath)
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "Manager env")
	_, _ = fmt.Fprintf(w, "ARCANE_TLS_ENABLED=true\nARCANE_TLS_CERT_FILE=%s\nARCANE_TLS_KEY_FILE=%s\n", paths.CertPath, paths.KeyPath)
	return nil
}

func generateAgentMTLSBundle(ctx context.Context, outDir, envID, appURL string) (*agentMTLSPaths, error) {
	if envID == "" {
		return nil, errors.New("env ID is required")
	}
	if err := (acfs.Host{}).MkdirAll(ctx, outDir, 0o755); err != nil {
		return nil, fmt.Errorf("failed to create output directory: %w", err)
	}

	caKey, err := GenerateMLDSA87PrivateKey()
	if err != nil {
		return nil, fmt.Errorf("failed to generate CA private key: %w", err)
	}
	caTemplate, err := NewAgentMTLSCATemplate()
	if err != nil {
		return nil, err
	}

	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, caKey.PublicKey(), caKey)
	if err != nil {
		return nil, fmt.Errorf("failed to create CA certificate: %w", err)
	}

	clientKey, err := GenerateMLDSA87PrivateKey()
	if err != nil {
		return nil, fmt.Errorf("failed to generate client private key: %w", err)
	}
	clientTemplate, err := NewAgentMTLSClientTemplate(envID, "", BuildAgentMTLSURISAN(appURL, envID))
	if err != nil {
		return nil, err
	}

	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		return nil, fmt.Errorf("failed to parse generated CA certificate: %w", err)
	}
	clientDER, err := x509.CreateCertificate(rand.Reader, clientTemplate, caCert, clientKey.PublicKey(), caKey)
	if err != nil {
		return nil, fmt.Errorf("failed to create client certificate: %w", err)
	}

	paths := &agentMTLSPaths{
		CACertPath:     filepath.Join(outDir, "ca.crt"),
		CAKeyPath:      filepath.Join(outDir, "ca.key"),
		ClientCertPath: filepath.Join(outDir, "agent.crt"),
		ClientKeyPath:  filepath.Join(outDir, "agent.key"),
	}
	if writeCertificateBundleErr := writeCertificateBundle(paths.CACertPath, paths.CAKeyPath, caDER, caKey); writeCertificateBundleErr != nil {
		return nil, writeCertificateBundleErr
	}
	if writeClientBundleErr := writeCertificateBundle(paths.ClientCertPath, paths.ClientKeyPath, clientDER, clientKey); writeClientBundleErr != nil {
		return nil, writeClientBundleErr
	}

	return paths, nil
}

func generateServerTLSBundle(ctx context.Context, outDir, commonName string, hosts []string, certName, keyName string) (*serverTLSPaths, error) {
	if commonName == "" {
		return nil, errors.New("common name is required")
	}
	certName = filepath.Base(strings.TrimSpace(certName))
	if certName == "." || certName == "" {
		return nil, errors.New("certificate file name is required")
	}
	keyName = filepath.Base(strings.TrimSpace(keyName))
	if keyName == "." || keyName == "" {
		return nil, errors.New("key file name is required")
	}
	if err := (acfs.Host{}).MkdirAll(ctx, outDir, 0o755); err != nil {
		return nil, fmt.Errorf("failed to create output directory: %w", err)
	}

	privateKey, err := GenerateMLDSA87PrivateKey()
	if err != nil {
		return nil, fmt.Errorf("failed to generate server private key: %w", err)
	}

	template, err := NewServerTLSTemplate(commonName, hosts)
	if err != nil {
		return nil, err
	}

	certDER, err := x509.CreateCertificate(rand.Reader, template, template, privateKey.PublicKey(), privateKey)
	if err != nil {
		return nil, fmt.Errorf("failed to create server certificate: %w", err)
	}

	paths := &serverTLSPaths{
		CertPath: filepath.Join(outDir, certName),
		KeyPath:  filepath.Join(outDir, keyName),
	}
	if writeCertificateBundleErr := writeCertificateBundle(paths.CertPath, paths.KeyPath, certDER, privateKey); writeCertificateBundleErr != nil {
		return nil, writeCertificateBundleErr
	}
	return paths, nil
}

func GenerateMLDSA87PrivateKey() (*mldsa.PrivateKey, error) {
	return mldsa.GenerateKey(mldsa.MLDSA87())
}

func NewAgentMTLSCATemplate() (*x509.Certificate, error) {
	template, err := newCertificateTemplate("Arcane Agent mTLS CA")
	if err != nil {
		return nil, err
	}
	template.Subject = pkix.Name{CommonName: "Arcane Agent mTLS CA", Organization: []string{"Arcane"}}
	template.IsCA = true
	template.BasicConstraintsValid = true
	template.MaxPathLen = 1
	template.KeyUsage = x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature
	return template, nil
}

// NewAgentMTLSClientTemplate names the certificate "<envName>.agent.tunnel.internal" and
// "<envID>.agent.tunnel.internal", the name first when there is one. The URI SAN stays the identity.
func NewAgentMTLSClientTemplate(envID, envName string, uriSAN *url.URL) (*x509.Certificate, error) {
	envID = strings.TrimSpace(envID)
	if envID == "" {
		return nil, errors.New("env ID is required")
	}
	dnsNames := []string{envID + agentMTLSDNSSuffix}
	label := agentMTLSNameSanitizer.ReplaceAllString(strings.ToLower(envName), "-")
	if label = strings.Trim(label[:min(len(label), 63)], "-"); label != "" {
		dnsNames = []string{label + agentMTLSDNSSuffix, dnsNames[0]}
	}
	// Common names are limited to 64 characters.
	commonName := dnsNames[0][:min(len(dnsNames[0]), 64)]
	template, err := newCertificateTemplate(commonName)
	if err != nil {
		return nil, err
	}
	template.NotBefore = time.Now().UTC().Add(-24 * time.Hour)
	template.Subject = pkix.Name{
		CommonName:   commonName,
		Organization: []string{"Arcane Agents"},
	}
	template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	template.KeyUsage = x509.KeyUsageDigitalSignature
	if uriSAN != nil {
		template.URIs = []*url.URL{uriSAN}
	}
	template.DNSNames = dnsNames
	return template, nil
}

func NewServerTLSTemplate(commonName string, hosts []string) (*x509.Certificate, error) {
	commonName = strings.TrimSpace(commonName)
	if commonName == "" {
		return nil, errors.New("common name is required")
	}
	template, err := newCertificateTemplate(commonName)
	if err != nil {
		return nil, err
	}
	template.Subject = pkix.Name{CommonName: commonName, Organization: []string{"Arcane"}}
	template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	template.KeyUsage = x509.KeyUsageDigitalSignature

	for _, host := range kit.TrimNonEmpty(hosts) {
		if ip := net.ParseIP(host); ip != nil {
			template.IPAddresses = append(template.IPAddresses, ip)
			continue
		}
		template.DNSNames = append(template.DNSNames, host)
	}
	if len(template.DNSNames) == 0 && len(template.IPAddresses) == 0 {
		template.DNSNames = []string{commonName}
	}
	return template, nil
}

func AgentMTLSTrustDomain(appURL string) string {
	appURL = strings.TrimSpace(appURL)
	if appURL == "" {
		return ""
	}
	parseURL := appURL
	if !strings.Contains(parseURL, "://") {
		parseURL = "https://" + parseURL
	}
	parsed, err := url.Parse(parseURL)
	if err == nil {
		if host := strings.TrimSpace(parsed.Hostname()); host != "" {
			return strings.ToLower(strings.TrimSuffix(host, "."))
		}
	}
	return strings.ToLower(strings.TrimSuffix(appURL, "."))
}

func BuildAgentMTLSURISAN(appURL, envID string) *url.URL {
	trustDomain := AgentMTLSTrustDomain(appURL)
	envID = strings.TrimSpace(envID)
	if trustDomain == "" || envID == "" {
		return nil
	}
	return &url.URL{Scheme: "spiffe", Host: trustDomain, Path: "/agent/" + envID}
}

func newCertificateTemplate(commonName string) (*x509.Certificate, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to generate certificate serial: %w", err)
	}

	now := time.Now().UTC()
	return &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: commonName},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(certValidity),
	}, nil
}

func writeCertificateBundle(certPath, keyPath string, certDER []byte, privateKey crypto.PrivateKey) error {
	keyDER, err := x509.MarshalPKCS8PrivateKey(privateKey)
	if err != nil {
		return fmt.Errorf("failed to marshal private key: %w", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})
	if certPEM == nil {
		return fmt.Errorf("failed to encode PEM file %s", certPath)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	if keyPEM == nil {
		return fmt.Errorf("failed to encode PEM file %s", keyPath)
	}
	if writeErr := atomic.WriteFile(certPath, certPEM, 0o644); writeErr != nil {
		return writeErr
	}
	return atomic.WriteFile(keyPath, keyPEM, 0o600)
}
