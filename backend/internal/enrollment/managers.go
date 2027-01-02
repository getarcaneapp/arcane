package enrollment

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	kit "kit.getarcane.app"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/environment/children/snippets"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/standby"
	"getarcane.dev/types/v3"
)

type (
	ManagerService struct {
		cfg      *config.Config
		kv       *kvInternal.KVService
		managers *standby.Managers
		stopApp  context.CancelCauseFunc
	}

	managerDatabaseInput struct {
		Body types.ManagerDatabaseRequest
	}

	managerJoinInput struct {
		Body types.ManagerJoinRequest
	}
)

const (
	restartDelay          = time.Second
	managerTokenKeyPrefix = "managers/join/"
	managerTokenLifetime  = time.Hour
	databaseCheckTimeout  = 5 * time.Second
)

var errInvalidManagerToken = common.Classify(common.ErrUnauthorized, errors.New("the join token is not valid or was already used; create a new one"))

func NewManagerService(cfg *config.Config, kvService *kvInternal.KVService, managers *standby.Managers, stopApp context.CancelCauseFunc) *ManagerService {
	return &ManagerService{
		cfg:      cfg,
		kv:       kvService,
		managers: managers,
		stopApp:  stopApp,
	}
}

func (s *ManagerService) Overview() types.ManagersOverview {
	known := kit.FromPtr(s.managers.Known.Load())
	overview := types.ManagersOverview{
		Database: kit.Ternary(strings.HasPrefix(s.cfg.DatabaseURL, "postgres"), "postgres", "sqlite"),
		Managers: make([]types.ManagerInstance, 0, len(known)),
	}
	for _, manager := range known {
		overview.Managers = append(overview.Managers, types.ManagerInstance(manager))
	}
	return overview
}

func (s *ManagerService) UsePostgres(ctx context.Context, request types.ManagerDatabaseRequest) error {
	if s.cfg.ManagerURL != "" {
		return common.Classify(common.ErrConflict, errors.New("other managers can already join this manager"))
	}
	managerURL, err := parseManagerURL(request.URL)
	if err != nil {
		return err
	}
	setup := types.ManagerSetup{
		DatabaseURL: strings.TrimSpace(request.DatabaseURL),
		ImportURL:   s.cfg.DatabaseURL,
		URL:         managerURL,
	}
	if strings.HasPrefix(s.cfg.DatabaseURL, "postgres") {
		setup = types.ManagerSetup{
			DatabaseURL: s.cfg.DatabaseURL,
			URL:         managerURL,
		}
	}
	if checkErr := checkDatabase(ctx, setup); checkErr != nil {
		return checkErr
	}
	if saveErr := config.SaveManagerSetup(setup); saveErr != nil {
		return saveErr
	}
	time.AfterFunc(restartDelay, func() { s.stopApp(common.ErrRestartRequested) })
	return nil
}

func (s *ManagerService) CreateToken(ctx context.Context) (*types.DeploymentSnippet, error) {
	if s.cfg.ManagerURL == "" {
		return nil, common.Classify(common.ErrConflict, errors.New("set up the database and the address of this manager first, then others can join"))
	}
	secret := rand.Text()
	encrypted, err := crypto.Encrypt(secret)
	if err != nil {
		return nil, fmt.Errorf("encrypt the join token: %w", err)
	}
	expires := time.Now().UTC().Add(managerTokenLifetime).Format(time.RFC3339)
	if setErr := s.kv.Set(ctx, managerTokenKeyPrefix+kit.SHA256Hex(secret), expires+" "+encrypted); setErr != nil {
		return nil, setErr
	}
	token := types.NewManagerToken(s.cfg.ManagerURL, secret)
	dockerRun, dockerCompose := snippets.Manager(token)
	return &types.DeploymentSnippet{
		DockerRun:       dockerRun,
		DockerCompose:   dockerCompose,
		EnrollmentToken: token,
	}, nil
}

func (s *ManagerService) Join(ctx context.Context, request types.ManagerJoinRequest, remoteIP string) (*types.ManagerJoinResponse, error) {
	key := managerTokenKeyPrefix + request.TokenID
	stored, found, err := s.kv.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	expiry, encrypted, _ := strings.Cut(stored, " ")
	expires, expiryErr := time.Parse(time.RFC3339, expiry)
	if !found || expiryErr != nil || time.Now().After(expires) {
		return nil, errInvalidManagerToken
	}
	secret, err := crypto.Decrypt(encrypted)
	if err != nil {
		return nil, fmt.Errorf("decrypt the join token: %w", err)
	}
	tokenKey, err := crypto.ParseKey(secret)
	if err != nil {
		return nil, fmt.Errorf("read the join token: %w", err)
	}
	encryptor, err := crypto.New(crypto.Keys{Primary: tokenKey})
	if err != nil {
		return nil, fmt.Errorf("read the join token: %w", err)
	}
	opened, err := encryptor.Decrypt(request.Address)
	if err != nil {
		return nil, errInvalidManagerToken
	}
	var address types.ManagerAddress
	if unmarshalErr := json.Unmarshal([]byte(opened), &address); unmarshalErr != nil {
		return nil, errInvalidManagerToken
	}
	managerURL, err := parseManagerURL(cmp.Or(address.URL, address.Scheme+"://"+net.JoinHostPort(remoteIP, address.Port)))
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(s.cfg.ManagerURL, "https:") && !strings.HasPrefix(managerURL, "https:") {
		return nil, common.Classify(common.ErrValidation, errors.New("the other managers use HTTPS; give this one a certificate with ARCANE_TLS_ENABLED, or set ARCANE_AGENT_URL to its HTTPS address"))
	}
	used, err := s.kv.CompareAndSwap(ctx, key, stored, "used")
	if err != nil {
		return nil, err
	}
	if !used {
		return nil, errInvalidManagerToken
	}
	setup, err := json.Marshal(types.ManagerSetup{
		DatabaseURL:   s.cfg.DatabaseURL,
		URL:           managerURL,
		AppURL:        s.cfg.AppUrl,
		EncryptionKey: s.cfg.EncryptionKey,
		Joined:        true,
	})
	if err != nil {
		return nil, fmt.Errorf("encode the manager setup: %w", err)
	}
	sealed, err := encryptor.Encrypt(string(setup))
	if err != nil {
		return nil, fmt.Errorf("encrypt the manager setup: %w", err)
	}
	return &types.ManagerJoinResponse{Setup: sealed}, nil
}

func parseManagerURL(rawURL string) (string, error) {
	parsed, err := httpx.ValidateOutboundHTTPURL(rawURL)
	if err != nil {
		return "", common.Classify(common.ErrValidation, fmt.Errorf("manager address: %w", err))
	}
	address, addressErr := netip.ParseAddr(parsed.Hostname())
	switch {
	case parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || strings.Trim(parsed.Path, "/") != "":
		return "", common.Classify(common.ErrValidation, errors.New("use only the scheme, host and port for the manager address, for example http://10.0.0.1:3552"))
	case strings.EqualFold(parsed.Hostname(), "localhost") || (addressErr == nil && (address.IsLoopback() || address.IsUnspecified())):
		return "", common.Classify(common.ErrValidation, errors.New("use a manager address that other hosts can reach, not localhost"))
	}
	return parsed.Scheme + "://" + parsed.Host, nil
}

func checkDatabase(ctx context.Context, setup types.ManagerSetup) error {
	parsed, err := url.Parse(setup.DatabaseURL)
	if err != nil || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") {
		return common.Classify(common.ErrValidation, errors.New("enter a PostgreSQL URL, for example postgres://arcane:password@10.0.0.5:5432/arcane"))
	}
	connConfig, err := pgx.ParseConfig(setup.DatabaseURL)
	if err != nil {
		return common.Classify(common.ErrValidation, errors.New("the PostgreSQL URL is not valid"))
	}
	address, addressErr := netip.ParseAddr(connConfig.Host)
	if (addressErr != nil && !strings.Contains(connConfig.Host, ".")) || (addressErr == nil && address.IsLoopback()) {
		return common.Classify(common.ErrValidation, fmt.Errorf("other hosts cannot reach PostgreSQL at %q; use its IP address or full host name in the database URL", connConfig.Host))
	}
	ctx, cancel := context.WithTimeout(ctx, databaseCheckTimeout)
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, connConfig)
	if err != nil {
		return common.Classify(common.ErrValidation, fmt.Errorf("cannot connect to PostgreSQL: %w", err))
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	var readOnly, writable, used bool
	if err = conn.QueryRow(ctx, "SELECT pg_is_in_recovery(), has_schema_privilege(current_schema(), 'CREATE'), "+
		"EXISTS (SELECT 1 FROM pg_tables WHERE schemaname = current_schema())").Scan(&readOnly, &writable, &used); err != nil {
		return common.Classify(common.ErrValidation, fmt.Errorf("cannot read the PostgreSQL database: %w", err))
	}
	switch {
	case readOnly:
		return common.Classify(common.ErrValidation, errors.New("this PostgreSQL server is a read-only replica; use the address of the primary"))
	case !writable:
		return common.Classify(common.ErrValidation, errors.New("this PostgreSQL user cannot create tables; make it the owner of the database"))
	case used && setup.ImportURL != "":
		return common.Classify(common.ErrValidation, errors.New("this PostgreSQL database already has tables; create an empty one for Arcane"))
	}
	return nil
}

func (s *ManagerService) list(context.Context, *struct{}) (*handlerutil.Out[types.ManagersOverview], error) {
	return handlerutil.OK(s.Overview()), nil
}

func (s *ManagerService) usePostgres(ctx context.Context, input *managerDatabaseInput) (*handlerutil.Out[types.MessageResponse], error) {
	if err := s.UsePostgres(ctx, input.Body); err != nil {
		return nil, handlerutil.APIError(err)
	}
	return handlerutil.MessageOutput("Arcane restarts to apply the setup", ""), nil
}

func (s *ManagerService) createToken(ctx context.Context, _ *struct{}) (*handlerutil.Out[types.DeploymentSnippet], error) {
	snippet, err := s.CreateToken(ctx)
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	return handlerutil.OK(*snippet), nil
}

func (s *ManagerService) join(ctx context.Context, input *managerJoinInput) (*handlerutil.Out[types.ManagerJoinResponse], error) {
	remoteIP, _ := ctx.Value(middleware.ContextKeyRemoteAddr).(string)
	joined, err := s.Join(ctx, input.Body, remoteIP)
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	return handlerutil.OK(*joined), nil
}
