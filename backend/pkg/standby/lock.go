package standby

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
)

type (
	Lock struct {
		config       *pgx.ConnConfig
		conn         *pgx.Conn
		manager      *config.Config
		managers     *Managers
		announced    time.Time
		candidate    Manager
		handBackSign int
	}

	Manager struct {
		LastSeen    time.Time
		URL         string
		Version     string
		LocalDocker bool
		Online      bool
		Active      bool
	}

	Managers struct {
		Known atomic.Pointer[[]Manager]
	}
)

const (
	announceQuery = "INSERT INTO kv (key, value, created_at, updated_at) VALUES ($1, $2, now(), now()) " +
		"ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at"
	managersQuery = "SELECT updated_at, substr(key, length($1) + 1), value::jsonb->>'version', (value::jsonb->>'localDocker')::boolean, " +
		"updated_at > now() - interval '25 seconds', key = $1 || COALESCE((SELECT value FROM kv WHERE key = $2), '') " +
		"FROM kv WHERE starts_with(key, $1) AND updated_at > now() - interval '1 hour' ORDER BY key"
	managerKeyPrefix = "managers/url/"
	activeManagerKey = "managers/active"
	announceInterval = 10 * time.Second
	handBackSigns    = 3
	lockQuery        = "SELECT pg_try_advisory_lock(hashtext('arcane-manager'), hashtext(current_schema()))"
	checkInterval    = time.Second
	lockAttempts     = 5
	callTimeout      = 10 * time.Second
	startupTimeout   = time.Minute
)

var ErrHeld = errors.New("another Arcane manager is using this database")

func NewLock(databaseURL string) (*Lock, error) {
	connConfig, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse the database URL for the manager lock: %w", err)
	}
	maps.Copy(connConfig.RuntimeParams, map[string]string{
		"lock_timeout":            "1000",
		"tcp_keepalives_idle":     "10",
		"tcp_keepalives_interval": "5",
		"tcp_keepalives_count":    "4",
		"tcp_user_timeout":        "30000",
	})
	return &Lock{config: connConfig}, nil
}

func LockAll(ctx context.Context, databaseURLs []string) (release func(), err error) {
	var locks []*Lock
	release = func() {
		for _, lock := range locks {
			_ = lock.Close(ctx)
		}
	}
	for _, databaseURL := range databaseURLs {
		if !strings.HasPrefix(databaseURL, "postgres") {
			continue
		}
		lock, lockErr := NewLock(databaseURL)
		if lockErr != nil {
			return release, lockErr
		}
		if slices.ContainsFunc(locks, func(other *Lock) bool {
			return other.config.Host == lock.config.Host && other.config.Port == lock.config.Port && other.config.Database == lock.config.Database &&
				other.config.RuntimeParams["search_path"] == lock.config.RuntimeParams["search_path"]
		}) {
			continue
		}
		locks = append(locks, lock)
		held := false
		for attempt := 0; !held && attempt < lockAttempts; attempt++ {
			if attempt > 0 {
				time.Sleep(checkInterval)
			}
			if held, lockErr = lock.Try(ctx); lockErr != nil {
				return release, lockErr
			}
		}
		if !held {
			return release, fmt.Errorf("%w; stop the other managers first", ErrHeld)
		}
	}
	return release, nil
}

func (l *Lock) Try(ctx context.Context) (held bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	if l.conn == nil || l.conn.IsClosed() {
		if l.conn, err = pgx.ConnectConfig(ctx, l.config); err != nil {
			return false, fmt.Errorf("connect for the manager lock: %w", err)
		}
	}
	if err = l.conn.QueryRow(ctx, lockQuery).Scan(&held); err != nil {
		return false, fmt.Errorf("request the manager lock: %w", err)
	}
	return held, nil
}

func (l *Lock) announce(ctx context.Context, active bool) error {
	if time.Since(l.announced) < announceInterval {
		return nil
	}
	state, err := json.Marshal(map[string]any{"version": config.Version, "localDocker": l.manager.LocalDockerEnabled})
	if err == nil {
		_, err = l.conn.Exec(ctx, announceQuery, managerKeyPrefix+l.manager.ManagerURL, string(state))
	}
	if err == nil && active {
		_, err = l.conn.Exec(ctx, announceQuery, activeManagerKey, l.manager.ManagerURL)
	}
	if err == nil {
		l.announced = time.Now()
	}
	return err
}

func (l *Lock) refresh(ctx context.Context, active bool) []Manager {
	if l.manager.ManagerURL == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	err := l.announce(ctx, active)
	var known []Manager
	if err == nil {
		rows, _ := l.conn.Query(ctx, managersQuery, managerKeyPrefix, activeManagerKey)
		known, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Manager])
	}
	if err != nil {
		slog.DebugContext(ctx, "Failed to exchange manager addresses", "error", err)
		if !active {
			l.managers.Known.Store(nil)
		}
		return nil
	}
	l.managers.Known.Store(&known)
	return known
}

func (l *Lock) handBack(known []Manager) bool {
	index := slices.IndexFunc(known, func(other Manager) bool { return other.LocalDocker && other.Online })
	if l.manager.LocalDockerEnabled || index < 0 {
		l.handBackSign = 0
		return false
	}
	if known[index].URL != l.candidate.URL {
		l.candidate, l.handBackSign = known[index], 0
	}
	if known[index].LastSeen.After(l.candidate.LastSeen) {
		l.candidate = known[index]
		l.handBackSign++
	}
	return l.handBackSign >= handBackSigns
}

func (l *Lock) Close(ctx context.Context) error {
	if l.conn == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), callTimeout)
	defer cancel()
	return l.conn.Close(ctx)
}

func (l *Lock) Hold(ctx context.Context, onLost func(error)) (release func()) {
	holdCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := l.watch(holdCtx); err != nil {
			onLost(err)
		}
	}()
	return func() {
		cancel()
		<-done
		if err := l.Close(ctx); err != nil {
			slog.WarnContext(ctx, "Failed to release the manager lock", "error", err)
		}
	}
}

func (l *Lock) watch(ctx context.Context) error {
	ticker := time.NewTicker(checkInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
		if l.conn.IsClosed() {
			return common.ErrRestartRequested
		}
		if _, err := l.Try(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Lost the manager lock; restarting to request it again", "error", err)
			return common.ErrRestartRequested
		}
		if l.handBack(l.refresh(ctx, true)) {
			slog.InfoContext(ctx, "The manager with the local Docker is back; handing over to it")
			return common.ErrRestartRequested
		}
	}
}
