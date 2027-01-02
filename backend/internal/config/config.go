package config

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	_ "time/tzdata"

	kit "kit.getarcane.app"
	"kit.getarcane.app/fs"
	atomicfs "kit.getarcane.app/fs/atomic"

	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
)

type (
	AppEnvironment string

	// Config holds all application configuration.
	// Fields tagged with `env` will be loaded from the corresponding environment variable.
	// Fields with `options:"file"` support Docker secrets via the _FILE suffix.
	Config struct {
		BuildablesConfig
		SignInProvider atomic.Pointer[string] `json:"-"`

		// Token from another Manager. This Manager receives the database connection and the encryption key with it on its first start.
		JoinToken string `env:"ARCANE_JOIN_TOKEN" default:"" options:"file"`
		// SQLite database to copy when the PostgreSQL database saved in ManagerSetupPath is still unused.
		DatabaseImportURL string `json:"-"`
		// Address where agents and other managers reach this Manager, saved in ManagerSetupPath.
		ManagerURL string `json:"-"`

		AppUrl      string `env:"ARCANE_APP_URL" default:""`
		DatabaseURL string `env:"ARCANE_DATABASE_URL" default:"file:data/arcane.db?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_txlock=immediate" options:"file"`
		ActorPort   string `env:"ARCANE_ACTOR_PORT" default:"3551"`
		Port        string `env:"ARCANE_PORT" default:"3552"`
		Listen      string `env:"ARCANE_LISTEN" default:""`
		// Optional host:port for a second Manager listener that serves only agent traffic (for example, 0.0.0.0:3553).
		// The main listener still accepts agents.
		AgentListen string `env:"ARCANE_AGENT_LISTEN" default:""`
		// URL agents use to reach the Manager, embedded in new enrollment tokens. Defaults to ARCANE_APP_URL.
		// Setting this URL does not open a listener.
		AgentURL          string         `env:"ARCANE_AGENT_URL" default:""`
		TLSCertFile       string         `env:"ARCANE_TLS_CERT_FILE" default:""`
		TLSKeyFile        string         `env:"ARCANE_TLS_KEY_FILE" default:""`
		Environment       AppEnvironment `env:"ARCANE_ENVIRONMENT" default:"production"`
		EncryptionKey     string         `env:"ARCANE_ENCRYPTION_KEY" default:"" options:"file"`
		AdminStaticAPIKey string         `env:"ARCANE_ADMIN_STATIC_API_KEY" default:"" options:"file"`
		ApnsRelayUrl      string         `env:"ARCANE_APNS_RELAY_URL" default:"https://apns.getarcane.app" options:"trimTrailingSlash"`

		OidcRoleMappings string `env:"ARCANE_OIDC_ROLE_MAPPINGS" default:"" options:"file"`

		DefaultAdminUsername string `env:"ARCANE_DEFAULT_ADMIN_USERNAME" default:"arcane"`
		DefaultAdminPassword string `env:"ARCANE_DEFAULT_ADMIN_PASSWORD" default:"" options:"file"`

		PUID         string `env:"PUID" default:""`
		PGID         string `env:"PGID" default:""`
		DockerConfig string `env:"DOCKER_CONFIG" default:""`
		LogLevel     string `env:"ARCANE_LOG_LEVEL" default:"info" options:"toLower"`
		AgentToken   string `env:"ARCANE_AGENT_TOKEN" default:"" options:"file"`
		// ARCANE_MANAGER_API_URL is deprecated: enrollment tokens carry the manager URL. It remains as an override.
		ManagerApiUrl       string `env:"ARCANE_MANAGER_API_URL" default:""`
		AgentTransport      string `env:"ARCANE_AGENT_TRANSPORT" default:"auto" options:"toLower"`
		AgentMTLSMode       string `env:"ARCANE_AGENT_MTLS_MODE" default:"disabled" options:"toLower"`
		AgentMTLSCAFile     string `env:"ARCANE_AGENT_MTLS_CA_FILE" default:""`
		AgentMTLSCertFile   string `env:"ARCANE_AGENT_MTLS_CERT_FILE" default:""`
		AgentMTLSKeyFile    string `env:"ARCANE_AGENT_MTLS_KEY_FILE" default:""`
		AgentMTLSServerName string `env:"ARCANE_AGENT_MTLS_SERVER_NAME" default:""`
		AgentMTLSAssetsDir  string `env:"ARCANE_AGENT_MTLS_ASSETS_DIR" default:""`

		TrustedProxies   string `env:"ARCANE_TRUSTED_PROXIES" default:""`
		GitWorkDir       string `env:"ARCANE_GIT_WORK_DIR" default:"data/git"`
		BackupVolumeName string `env:"ARCANE_BACKUP_VOLUME_NAME" default:"arcane-backups"`
		HTTPProxy        string `env:"HTTP_PROXY" default:""`
		HTTPSProxy       string `env:"HTTPS_PROXY" default:""`
		NoProxy          string `env:"NO_PROXY" default:""`
		Timezone         string `env:"TZ" default:"Local"`

		JWTRefreshExpiry        time.Duration `env:"ARCANE_JWT_REFRESH_EXPIRY" default:"168h"`
		AgentReconnectInterval  int           `env:"ARCANE_AGENT_RECONNECT_INTERVAL" default:"5"` // seconds
		FilePerm                os.FileMode   `env:"ARCANE_FILE_PERM" default:"0644"`
		DirPerm                 os.FileMode   `env:"ARCANE_DIR_PERM" default:"0755"`
		AllowDowngrade          bool          `env:"ARCANE_ALLOW_DOWNGRADE" default:"false"`
		AllowCLIPasswordReset   bool          `env:"ARCANE_ALLOW_CLI_PASSWORD_RESET" default:"false"`
		AllowCLIMFAReset        bool          `env:"ARCANE_ALLOW_CLI_MFA_RESET" default:"false"`
		DefaultAdminDisabled    bool          `env:"ARCANE_DEFAULT_ADMIN_DISABLED" default:"false"`
		TLSEnabled              bool          `env:"ARCANE_TLS_ENABLED" default:"false"`
		InContainer             bool          `env:"ARCANE_IN_CONTAINER" default:"false"`
		LogJson                 bool          `env:"ARCANE_LOG_JSON" default:"false"`
		UIConfigurationDisabled bool          `env:"ARCANE_UI_CONFIGURATION_DISABLED" default:"false"`

		AgentEnabled         bool `env:"ARCANE_AGENT" default:"false"`
		UpgradeKeepContainer bool `env:"ARCANE_UPGRADE_KEEP_CONTAINER" default:"false"`
		LocalDockerEnabled   bool `env:"ARCANE_LOCAL_DOCKER_ENABLED" default:"true"`
	}
)

const (
	ManagerSetupPath = "data/manager.json"

	AppEnvironmentProduction  AppEnvironment = "production"
	AppEnvironmentDevelopment AppEnvironment = "development"
	AppEnvironmentTest        AppEnvironment = "test"

	AgentHealthSocket = "data/agent-health.sock"
)

var ErrDirectAgentRemoved = errors.New("direct agents were removed in v3; set ARCANE_AGENT=true and ARCANE_MANAGER_API_URL, then re-enroll from the manager")

func Load() (*Config, error) {
	cfg := &Config{}
	if err := loadFromEnv(cfg); err != nil {
		return nil, err
	}
	applyOptions(cfg)
	cfg.Listen = strings.TrimSpace(cfg.Listen)
	cfg.AgentListen = strings.TrimSpace(cfg.AgentListen)
	cfg.AgentURL = strings.TrimSpace(cfg.AgentURL)
	if err := applyManagerSetup(cfg); err != nil {
		return nil, err
	}
	if _, err := strconv.Atoi(cfg.Listen); err == nil {
		return nil, fmt.Errorf("ARCANE_LISTEN=%q is a port, not an address: set ARCANE_PORT=%s or ARCANE_LISTEN=:%s", cfg.Listen, cfg.Listen, cfg.Listen)
	}
	// ARCANE_LISTEN may carry a port (":80", "0.0.0.0:80", "[::1]:80"), which overrides ARCANE_PORT.
	if host, port, err := net.SplitHostPort(cfg.Listen); err == nil && port != "" {
		cfg.Listen, cfg.Port = host, port
	}
	applyProxyDefaults(cfg)
	// Enrollment tokens minted by a manager with ARCANE_APP_URL set carry the manager URL.
	if cfg.AgentEnabled && cfg.AgentToken != "" && types.EnrollmentTokenManagerURL(cfg.AgentToken) == "" {
		slog.WarnContext(context.Background(), //nolint:forbidigo // Configuration loads before any request context exists.
			"ARCANE_AGENT_TOKEN does not carry the manager URL; this token format and ARCANE_MANAGER_API_URL are deprecated, set ARCANE_APP_URL on the manager and deploy the agent with a new enrollment token")
	}
	cfg.ManagerApiUrl = cmp.Or(cfg.ManagerApiUrl, types.EnrollmentTokenManagerURL(cfg.AgentToken))

	key := strings.TrimSpace(cfg.EncryptionKey)
	if cfg.Environment.IsProdEnvironment() && !cfg.AgentEnabled && key != "" &&
		!strings.HasPrefix(key, "hex:") && !strings.HasPrefix(key, "base64:") && len(strings.TrimPrefix(key, "raw:")) < 32 {
		return nil, errors.New("ARCANE_ENCRYPTION_KEY passphrase must be at least 32 characters in production (or use a hex:/base64: encoded 32-byte key)")
	}
	if cfg.AgentEnabled && !cfg.LocalDockerEnabled {
		return nil, errors.New("ARCANE_LOCAL_DOCKER_ENABLED=false is only supported on the manager; an agent always manages its local Docker")
	}

	// Set global file permissions
	fs.FilePerm = cfg.FilePerm
	fs.DirPerm = cfg.DirPerm

	return cfg, nil
}

func EnvNames() []string {
	var names []string
	visitConfigFields(reflect.ValueOf(&Config{}).Elem(), func(_ reflect.Value, fieldType reflect.StructField) {
		if envTag := fieldType.Tag.Get("env"); envTag != "" {
			names = append(names, envTag)
		}
	})
	return names
}

// applyProxyDefaults auto-trusts loopback proxies when LISTEN binds to a
// loopback address. This is the canonical convenience-script setup
// (LISTEN=127.0.0.1 + local reverse proxy like Caddy/Nginx/Traefik); auto-
// detecting it lets X-Forwarded-* headers work without operators having to
// discover TRUSTED_PROXIES.
func applyProxyDefaults(cfg *Config) {
	if cfg.TrustedProxies != "" {
		return
	}
	host := strings.Trim(strings.TrimSpace(cfg.Listen), "[]")
	if host == "" {
		return
	}
	// Require an explicit loopback IP literal. Hostnames like "localhost" are
	// intentionally not auto-trusted: /etc/hosts can map them to non-loopback
	// addresses, in which case auto-trusting would silently trust external
	// X-Forwarded-* headers. Operators using a hostname must set
	// TRUSTED_PROXIES explicitly.
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return
	}
	cfg.TrustedProxies = "127.0.0.0/8,::1/128"
	slog.InfoContext(context.Background(), //nolint:forbidigo // Configuration loads before any request context exists.
		"ARCANE_LISTEN bound to loopback; trusting loopback proxies for X-Forwarded headers",
		"listen", cfg.Listen, "trustedProxies", cfg.TrustedProxies)
}

func SaveManagerSetup(setup types.ManagerSetup) error {
	data, err := json.Marshal(setup)
	if err != nil {
		return fmt.Errorf("encode the database connection: %w", err)
	}
	if err = atomicfs.WriteFile(ManagerSetupPath, data, 0o600); err != nil {
		return fmt.Errorf("save the database connection: %w", err)
	}
	return nil
}

func applyManagerSetup(cfg *Config) error {
	if cfg.AgentEnabled || strings.HasPrefix(cfg.DatabaseURL, "postgres") {
		return nil
	}
	data, err := os.ReadFile(ManagerSetupPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	var setup types.ManagerSetup
	if err == nil {
		err = json.Unmarshal(data, &setup)
	}
	if err != nil {
		return fmt.Errorf("read the database connection in %s: %w", ManagerSetupPath, err)
	}
	if setup.EncryptionKey == "" {
		cfg.DatabaseImportURL = cfg.DatabaseURL
	} else {
		cfg.EncryptionKey = setup.EncryptionKey
		cfg.LocalDockerEnabled = false
	}
	cfg.DatabaseURL = setup.DatabaseURL
	cfg.ManagerURL = setup.URL
	cfg.AppUrl = cmp.Or(cfg.AppUrl, setup.AppURL)
	return nil
}

// loadFromEnv uses reflection to load configuration from environment variables.
func loadFromEnv(cfg *Config) error {
	var errs []error
	v := reflect.ValueOf(cfg).Elem()
	visitConfigFields(v, func(field reflect.Value, fieldType reflect.StructField) {
		envTag := fieldType.Tag.Get("env")
		if envTag == "" {
			return
		}

		envValue := os.Getenv(envTag)
		var fromFile bool
		if slices.Contains(strings.Split(fieldType.Tag.Get("options"), ","), "file") {
			envValue, _, fromFile = kit.LookupEnvOrFile(envTag)
		}
		if !fromFile {
			envValue = cmp.Or(kit.TrimQuotes(envValue), fieldType.Tag.Get("default"))
		}

		if err := setFieldValue(field, envValue); err != nil {
			errs = append(errs, fmt.Errorf("invalid environment variable %s: %w", envTag, err))
		}
	})
	return errors.Join(errs...)
}

// applyOptions processes special options for Config fields after initial load.
func applyOptions(cfg *Config) {
	v := reflect.ValueOf(cfg).Elem()
	visitConfigFields(v, func(field reflect.Value, fieldType reflect.StructField) {
		optionsTag := fieldType.Tag.Get("options")
		if optionsTag == "" {
			return
		}

		options := strings.SplitSeq(optionsTag, ",")
		for option := range options {
			switch strings.TrimSpace(option) {
			case "toLower":
				if field.Kind() == reflect.String {
					field.SetString(strings.ToLower(field.String()))
				}
			case "trimTrailingSlash":
				if field.Kind() == reflect.String {
					field.SetString(strings.TrimRight(field.String(), "/"))
				}
			}
		}
	})
}

func visitConfigFields(v reflect.Value, fn func(reflect.Value, reflect.StructField)) {
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return
	}

	t := v.Type()
	for i := range v.NumField() {
		field := v.Field(i)
		fieldType := t.Field(i)

		if fieldType.Anonymous {
			if field.Kind() == reflect.Struct {
				visitConfigFields(field, fn)
				continue
			}
			if field.Kind() == reflect.Pointer && field.Type().Elem().Kind() == reflect.Struct {
				if field.IsNil() {
					if field.CanSet() {
						field.Set(reflect.New(field.Type().Elem()))
					} else {
						continue
					}
				}
				visitConfigFields(field.Elem(), fn)
				continue
			}
		}

		fn(field, fieldType)
	}
}

// setFieldValue sets a reflect.Value from a string based on the field's type.
func setFieldValue(field reflect.Value, value string) error {
	if !field.CanSet() {
		return nil
	}

	switch {
	case field.Kind() == reflect.String:
		field.SetString(value)
	case field.Kind() == reflect.Bool:
		b, err := strconv.ParseBool(value)
		if err != nil {
			return err
		}
		field.SetBool(b)
	case field.Kind() == reflect.Uint32:
		i, err := strconv.ParseUint(value, 8, 32)
		if err != nil {
			return fmt.Errorf("expected an octal file mode: %w", err)
		}
		field.SetUint(i)
	case field.Type() == reflect.TypeFor[time.Duration]():
		d, err := time.ParseDuration(value)
		if err != nil {
			return err
		}
		if d <= 0 {
			return fmt.Errorf("duration %q must be positive", value)
		}
		field.SetInt(int64(d))
	case field.Kind() == reflect.Int:
		i, err := strconv.Atoi(value)
		if err != nil {
			return err
		}
		field.SetInt(int64(i))
	case field.Type().ConvertibleTo(reflect.TypeFor[string]()):
		field.Set(reflect.ValueOf(value).Convert(field.Type()))
	}
	return nil
}

func (a AppEnvironment) IsProdEnvironment() bool {
	return a == AppEnvironmentProduction
}

func (a AppEnvironment) IsTestEnvironment() bool {
	return a == AppEnvironmentTest
}

// ListenAddr returns the effective address for the HTTP server to bind to.
func (c *Config) ListenAddr() string {
	host := strings.TrimSpace(c.Listen)
	port := cmp.Or(c.Port, "3552")
	if host == "" {
		return ":" + port
	}
	return net.JoinHostPort(host, port)
}

func (c *Config) Validate() error {
	if DirectAgentRequested(os.Getenv) && !c.AgentEnabled {
		return ErrDirectAgentRemoved
	}
	if c.AgentListen != "" {
		_, port, err := net.SplitHostPort(c.AgentListen)
		n, portErr := strconv.ParseUint(port, 10, 16)
		if err != nil || portErr != nil || n == 0 {
			return errors.New("ARCANE_AGENT_LISTEN requires a host:port address with a port between 1 and 65535")
		}
	}
	if c.AgentURL != "" {
		u, err := httpx.ValidateOutboundHTTPURL(c.AgentURL)
		if err != nil {
			return fmt.Errorf("invalid ARCANE_AGENT_URL: %w", err)
		}
		if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
			return errors.New("ARCANE_AGENT_URL must not contain a query or fragment")
		}
	}
	if c.AgentEnabled && (c.ManagerApiUrl == "" || c.AgentToken == "") {
		return errors.New("ARCANE_AGENT=true requires ARCANE_AGENT_TOKEN, and ARCANE_MANAGER_API_URL when the token does not carry the manager URL")
	}
	if !slices.Contains([]string{agent.TransportAuto, agent.TransportGRPC, agent.TransportWebSocket}, c.AgentTransport) {
		return fmt.Errorf("unsupported ARCANE_AGENT_TRANSPORT %q: use auto, grpc, or websocket", c.AgentTransport)
	}
	return nil
}

func DirectAgentRequested(getenv func(string) string) bool {
	return slices.ContainsFunc([]string{"ARCANE_AGENT_MODE", "AGENT_MODE"}, func(name string) bool {
		enabled, _ := strconv.ParseBool(kit.TrimQuotes(getenv(name)))
		return enabled
	})
}

// GetLocation returns the timezone location for cron scheduling.
// It parses the Timezone config (TZ env var) into a *time.Location.
// Returns the system's local timezone if Timezone is "Local".
// Defaults to UTC if not set or if the timezone cannot be loaded.
func (c *Config) GetLocation() *time.Location {
	tz := strings.TrimSpace(c.Timezone)
	if tz == "" {
		return time.UTC
	}

	loc, err := time.LoadLocation(tz)
	if err != nil {
		slog.WarnContext(context.Background(), "Failed to load timezone, falling back to UTC", "timezone", tz, "error", err) //nolint:forbidigo // Timezone resolution is a process-wide setting lookup.
		return time.UTC
	}
	return loc
}

func (c *Config) TimezoneName() string {
	loc := c.GetLocation()
	if loc != time.Local {
		return loc.String()
	}
	zone, _ := time.Now().In(loc).Zone()
	return zone
}

// GetAppURL returns the effective application URL.
func (c *Config) GetAppURL() string {
	scheme := kit.Ternary(c.TLSEnabled, "https", "http")
	return cmp.Or(c.AppUrl, kit.Ternary(c.AgentEnabled, httpx.ManagerBaseURL(c.ManagerApiUrl), ""), scheme+"://localhost:"+c.Port)
}
