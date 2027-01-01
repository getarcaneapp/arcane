package apns

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"go.uber.org/fx"

	kit "kit.getarcane.app"
	"kit.getarcane.app/normalization"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/notifications"
	"getarcane.dev/types/v3"
)

type (
	ApnsService struct {
		db         *database.DB
		config     *config.Config
		settings   *settingsInternal.SettingsService
		roles      *roleInternal.RoleService
		events     *eventInternal.EventService
		httpClient *http.Client

		devicesChanged chan struct{}
		lifecycleCtx   context.Context
		channelMu      sync.Mutex
		drainMu        sync.Mutex
		drainPending   atomic.Bool
	}

	ApnsServiceParams struct {
		fx.In

		LifecycleCtx    context.Context
		DB              *database.DB
		Config          *config.Config
		SettingsService *settingsInternal.SettingsService
		RoleService     *roleInternal.RoleService
		EventService    *eventInternal.EventService
		HTTPClient      *http.Client
	}

	relayResult struct {
		UnknownRecipientIDs []string `json:"unknownRecipientIds"`
		Queued              int      `json:"queued"`
		Duplicate           bool     `json:"duplicate"`
	}

	relaySigner struct {
		algorithm string
		sign      func([]byte) ([]byte, error)
		publicKey []byte
	}

	DeviceUpdate struct {
		Submitted map[string]bool
		Request   types.ApnsDevice
	}
)

const (
	FeatureName          = "mobile-push-v1"
	signatureHeader      = "X-Arcane-Signature"
	pairingFormatV1      = "arcane-pair-v1"
	pairingTokenLifetime = 5 * time.Minute
	maxOutboxAttempts    = 10
	outboxBatchSize      = 50
	outboxFinishTimeout  = 30 * time.Second
	recipientRecheckAge  = 10 * time.Second
	maxRecipients        = 500
	maxTitleLen          = 120
	maxBodyLen           = 500
)

func NewApnsService(p ApnsServiceParams) *ApnsService {
	return &ApnsService{
		db:             p.DB,
		config:         p.Config,
		settings:       p.SettingsService,
		roles:          p.RoleService,
		events:         p.EventService,
		httpClient:     p.HTTPClient,
		lifecycleCtx:   p.LifecycleCtx,
		devicesChanged: make(chan struct{}, 1),
	}
}

func (s *ApnsService) Enabled(ctx context.Context) bool {
	return !s.config.AgentEnabled && s.settings.GetBoolSetting(ctx, "apnsEnabled")
}

func (s *ApnsService) signer(ctx context.Context, channelID string) (*relaySigner, error) {
	stored := s.settings.GetStringSetting(ctx, "apnsSigningKey")
	var algorithm string
	var seed []byte
	if stored != "" {
		decrypted, err := crypto.Decrypt(stored)
		if err != nil {
			return nil, fmt.Errorf("failed to decrypt push signing key: %w", err)
		}
		alg, encoded, ok := strings.Cut(decrypted, ":")
		if !ok {
			return nil, errors.New("push signing key is malformed")
		}
		seed, err = base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return nil, fmt.Errorf("failed to decode push signing key: %w", err)
		}
		algorithm = alg
	}
	if stored == "" && channelID != "" {
		return nil, errors.New("missing signing key for registered push channel")
	}
	if stored == "" || (algorithm == "ed25519" && channelID == "") {
		algorithm = "ml-dsa-87"
		seed = make([]byte, 32)
		if _, err := io.ReadFull(rand.Reader, seed); err != nil {
			return nil, fmt.Errorf("failed to generate push signing key: %w", err)
		}
		encrypted, err := crypto.Encrypt(algorithm + ":" + base64.StdEncoding.EncodeToString(seed))
		if err != nil {
			return nil, fmt.Errorf("failed to encrypt push signing key: %w", err)
		}
		if updateSettingErr := s.settings.UpdateSetting(ctx, "apnsSigningKey", encrypted); updateSettingErr != nil {
			return nil, updateSettingErr
		}
	}

	switch algorithm {
	case "ed25519":
		if len(seed) != ed25519.SeedSize {
			return nil, errors.New("invalid legacy push signing key length")
		}
		key := ed25519.NewKeyFromSeed(seed)
		return &relaySigner{
			algorithm: algorithm,
			publicKey: []byte(key[ed25519.SeedSize:]),
			sign:      func(msg []byte) ([]byte, error) { return ed25519.Sign(key, msg), nil },
		}, nil
	case "ml-dsa-87":
		key, err := mldsa.NewPrivateKey(mldsa.MLDSA87(), seed)
		if err != nil {
			return nil, fmt.Errorf("failed to load push signing key: %w", err)
		}
		return &relaySigner{
			algorithm: algorithm,
			publicKey: key.PublicKey().Bytes(),
			sign:      func(msg []byte) ([]byte, error) { return key.Sign(nil, msg, nil) },
		}, nil
	default:
		return nil, fmt.Errorf("unsupported push signing key algorithm %q", algorithm)
	}
}

func (s *ApnsService) relayRequest(ctx context.Context, method, path string, body []byte, signer *relaySigner) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, s.config.ApnsRelayUrl+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, fmt.Errorf("failed to build push relay request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if signer != nil {
		sig, signErr := signer.sign(body)
		if signErr != nil {
			return 0, nil, fmt.Errorf("failed to sign push relay request: %w", signErr)
		}
		req.Header.Set(signatureHeader, base64.StdEncoding.EncodeToString(sig))
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("%s: %w", err.Error(), common.ErrApnsRelay)
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return 0, nil, fmt.Errorf("%s: %w", err.Error(), common.ErrApnsRelay)
	}
	return resp.StatusCode, respBody, nil
}

// EnsureChannel returns the channel with its signer, so a concurrent revoke cannot split the pair.
func (s *ApnsService) EnsureChannel(ctx context.Context) (string, *relaySigner, error) {
	if !s.Enabled(ctx) {
		return "", nil, common.ErrApnsDisabled
	}
	s.channelMu.Lock()
	defer s.channelMu.Unlock()
	channelID := s.settings.GetStringSetting(ctx, "apnsChannelId")
	signer, err := s.signer(ctx, channelID)
	if err != nil {
		return "", nil, err
	}
	// Only explicit revocation may use the old key: it clears paired devices and the outbox.
	if signer.algorithm == "ed25519" {
		return "", nil, common.ErrApnsRepairRequired
	}
	if channelID != "" {
		return channelID, signer, nil
	}
	body, err := json.Marshal(map[string]string{"algorithm": signer.algorithm, "publicKey": base64.StdEncoding.EncodeToString(signer.publicKey)})
	if err != nil {
		return "", nil, fmt.Errorf("failed to marshal channel registration: %w", err)
	}
	status, respBody, err := s.relayRequest(ctx, http.MethodPost, "/v1/channels", body, nil)
	if err != nil {
		return "", nil, err
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return "", nil, fmt.Errorf("channel registration returned %d: %s: %w", status, strings.TrimSpace(string(respBody)), common.ErrApnsRelay)
	}
	var parsed struct {
		ChannelID string `json:"channelId"`
	}
	if unmarshalErr := json.Unmarshal(respBody, &parsed); unmarshalErr != nil || parsed.ChannelID == "" {
		return "", nil, fmt.Errorf("channel registration returned no channel id: %w", common.ErrApnsRelay)
	}
	if updateSettingErr := s.settings.UpdateSetting(ctx, "apnsChannelId", parsed.ChannelID); updateSettingErr != nil {
		return "", nil, updateSettingErr
	}
	slog.InfoContext(ctx, "Registered push relay channel", "channelId", parsed.ChannelID, "algorithm", signer.algorithm)
	return parsed.ChannelID, signer, nil
}

func (s *ApnsService) ApplyEnabledUpdates(ctx context.Context, updates []types.SettingUpdate, rescheduleOutbox func() error) {
	for _, update := range updates {
		if update.Value == "true" {
			if _, _, err := s.EnsureChannel(ctx); err != nil {
				slog.WarnContext(ctx, "Failed to register push relay channel", "error", err)
			}
			continue
		}
		if err := s.RevokeChannel(ctx); err != nil {
			slog.WarnContext(ctx, "Failed to revoke push relay channel", "error", err)
		}
	}
	if err := rescheduleOutbox(); err != nil {
		slog.WarnContext(ctx, "Failed to reschedule push outbox job", "error", err)
	}
}

func (s *ApnsService) RevokeChannel(ctx context.Context) error {
	s.channelMu.Lock()
	defer s.channelMu.Unlock()
	channelID := s.settings.GetStringSetting(ctx, "apnsChannelId")
	if channelID != "" {
		signer, err := s.signer(ctx, channelID)
		if err != nil {
			return err
		}
		body, err := json.Marshal(map[string]any{"channelId": channelID, "issuedAt": time.Now().UTC(), "nonce": uuid.New().String()})
		if err != nil {
			return fmt.Errorf("failed to marshal channel revocation: %w", err)
		}
		status, respBody, err := s.relayRequest(ctx, http.MethodDelete, "/v1/channels/"+channelID, body, signer)
		if err != nil {
			return err
		}
		if status != http.StatusNoContent && status != http.StatusNotFound && status != http.StatusGone {
			return fmt.Errorf("channel revocation returned %d: %s: %w", status, strings.TrimSpace(string(respBody)), common.ErrApnsRelay)
		}
	}
	if err := s.resetChannel(ctx); err != nil {
		return err
	}
	if channelID != "" {
		slog.InfoContext(ctx, "Revoked push relay channel", "channelId", channelID)
	}
	// The next channel gets a fresh key in the configured algorithm.
	return s.settings.UpdateSetting(ctx, "apnsSigningKey", "")
}

func (s *ApnsService) resetChannel(ctx context.Context) error {
	if err := s.settings.UpdateSettingWithChanges(ctx, "apnsChannelId", "", func(tx *database.Queries) error {
		if err := tx.DeleteApnsDevices(ctx); err != nil {
			return fmt.Errorf("failed to delete push devices: %w", err)
		}
		if err := tx.DeleteApnsOutbox(ctx); err != nil {
			return fmt.Errorf("failed to clear push outbox: %w", err)
		}
		return nil
	}); err != nil {
		return err
	}
	s.notifyDevicesChanged()
	return nil
}

func (s *ApnsService) IssuePairingToken(ctx context.Context) (types.ApnsPairingToken, error) {
	channelID, signer, err := s.EnsureChannel(ctx)
	if err != nil {
		return types.ApnsPairingToken{}, err
	}
	now := time.Now()
	expiresAt := now.Add(pairingTokenLifetime)
	payload, err := json.Marshal(struct {
		ChannelID string `json:"channelId"`
		Subject   string `json:"sub"`
		Nonce     string `json:"nonce"`
		IssuedAt  int64  `json:"iat"`
		ExpiresAt int64  `json:"exp"`
	}{
		ChannelID: channelID,
		Subject:   uuid.New().String(),
		Nonce:     uuid.New().String(),
		IssuedAt:  now.Unix(),
		ExpiresAt: expiresAt.Unix(),
	})
	if err != nil {
		return types.ApnsPairingToken{}, fmt.Errorf("failed to marshal pairing token: %w", err)
	}
	sig, err := signer.sign(payload)
	if err != nil {
		return types.ApnsPairingToken{}, fmt.Errorf("failed to sign pairing token: %w", err)
	}
	token := pairingFormatV1 + "." + base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(sig)
	return types.ApnsPairingToken{Token: token, ChannelID: channelID, ExpiresAt: expiresAt}, nil
}

// repairRequired reports a registered channel still signed by a legacy ed25519 key, which EnsureChannel refuses.
func (s *ApnsService) repairRequired(ctx context.Context) bool {
	if s.settings.GetStringSetting(ctx, "apnsChannelId") == "" {
		return false
	}
	decrypted, err := crypto.Decrypt(s.settings.GetStringSetting(ctx, "apnsSigningKey"))
	return err == nil && strings.HasPrefix(decrypted, "ed25519:")
}

func deviceDTO(d database.ApnsDevice) types.ApnsDevice {
	return types.ApnsDevice{
		ID:             d.ID,
		Label:          d.Label,
		Events:         d.Events,
		EnvironmentIDs: d.EnvironmentIds,
		CreatedAt:      d.CreatedAt,
		LastSeenAt:     d.LastSeenAt,
	}
}

func (s *ApnsService) Status(ctx context.Context, userID string) (types.ApnsStatus, error) {
	enabled := s.Enabled(ctx)
	devices, err := s.db.ListApnsDevices(ctx, userID)
	if err != nil {
		return types.ApnsStatus{}, fmt.Errorf("failed to list push devices: %w", err)
	}
	deviceDTOs := make([]types.ApnsDevice, 0, len(devices))
	for _, d := range devices {
		deviceDTOs = append(deviceDTOs, deviceDTO(d))
	}
	return types.ApnsStatus{
		Enabled:        enabled,
		RepairRequired: enabled && s.repairRequired(ctx),
		RelayURL:       s.config.ApnsRelayUrl,
		ChannelID:      kit.Ternary(enabled, s.settings.GetStringSetting(ctx, "apnsChannelId"), ""),
		Devices:        deviceDTOs,
	}, nil
}

func (s *ApnsService) RegisterDevice(ctx context.Context, userID string, req types.ApnsRegisterDeviceRequest) (types.ApnsDevice, error) {
	if err := normalization.Normalize(&req); err != nil {
		return types.ApnsDevice{}, err
	}
	if !s.Enabled(ctx) {
		return types.ApnsDevice{}, common.ErrApnsDisabled
	}
	events := req.Events
	if events == nil {
		events = map[string]bool{}
		for _, t := range notifications.AllNotificationEventTypes {
			events[string(t)] = t.EnabledByDefault()
		}
	}
	now := time.Now()
	id := uuid.New().String()
	device, err := s.db.RegisterApnsDevice(ctx, database.RegisterApnsDeviceParams{
		ID:             id,
		UserID:         userID,
		RecipientID:    req.RecipientID,
		Label:          req.Label,
		Events:         events,
		EnvironmentIds: append(database.StringSlice{}, req.EnvironmentIDs...),
		CreatedAt:      now,
		UpdatedAt:      new(now.UTC()),
		LastSeenAt:     &now,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return types.ApnsDevice{}, common.ErrApnsDeviceConflict
	}
	if err != nil {
		return types.ApnsDevice{}, fmt.Errorf("failed to register push device: %w", err)
	}
	if device.ID == id {
		s.notifyDevicesChanged()
	}
	return deviceDTO(device), nil
}

func (s *ApnsService) UpdateDevice(ctx context.Context, userID, id string, change DeviceUpdate) (types.ApnsDevice, error) {
	if err := normalization.Normalize(&change.Request); err != nil {
		return types.ApnsDevice{}, err
	}
	now := time.Now()
	device, err := s.db.UpdateApnsDevice(ctx, database.UpdateApnsDeviceParams{
		Label:          kit.Ternary(change.Submitted["label"], &change.Request.Label, nil),
		Events:         kit.Ternary(change.Submitted["events"], change.Request.Events, nil),
		EnvironmentIds: kit.Ternary(change.Submitted["environmentIds"], append(database.StringSlice{}, change.Request.EnvironmentIDs...), nil),
		UpdatedAt:      new(now.UTC()),
		LastSeenAt:     &now,
		ID:             id,
		UserID:         userID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return types.ApnsDevice{}, common.ErrApnsDeviceNotFound
	}
	if err != nil {
		return types.ApnsDevice{}, fmt.Errorf("failed to update push device: %w", err)
	}
	return deviceDTO(device), nil
}

func (s *ApnsService) DeleteDevice(ctx context.Context, userID, id string) error {
	deleted, err := s.db.DeleteApnsDevice(ctx, database.DeleteApnsDeviceParams{ID: id, UserID: userID})
	if err != nil {
		return fmt.Errorf("failed to delete push device: %w", err)
	}
	if deleted == 0 {
		return common.ErrApnsDeviceNotFound
	}
	s.notifyDevicesChanged()
	return nil
}

func (s *ApnsService) TestDevice(ctx context.Context, userID, id string) error {
	recipientID, err := s.db.GetApnsRecipientID(ctx, database.GetApnsRecipientIDParams{ID: id, UserID: userID})
	if errors.Is(err, sql.ErrNoRows) {
		return common.ErrApnsDeviceNotFound
	}
	if err != nil {
		return fmt.Errorf("failed to load push device: %w", err)
	}
	channelID, signer, err := s.EnsureChannel(ctx)
	if err != nil {
		return err
	}
	body, err := json.Marshal(map[string]any{
		"channelId":   channelID,
		"issuedAt":    time.Now().UTC(),
		"nonce":       strings.ReplaceAll(uuid.New().String(), "-", ""),
		"recipientId": recipientID,
	})
	if err != nil {
		return fmt.Errorf("failed to marshal test push: %w", err)
	}
	status, respBody, err := s.relayRequest(ctx, http.MethodPost, "/v1/test", body, signer)
	if err != nil {
		return err
	}
	if status != http.StatusAccepted && status != http.StatusOK {
		return fmt.Errorf("test push returned %d: %s: %w", status, strings.TrimSpace(string(respBody)), common.ErrApnsRelay)
	}
	return nil
}

func truncate(s string, limit int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= limit {
		return string(r)
	}
	return string(r[:limit-1]) + "…"
}

func (s *ApnsService) Enqueue(ctx context.Context, environmentID, environmentName string, eventType notifications.NotificationEventType, subject string, metadata database.JSON) (bool, error) {
	if !s.Enabled(ctx) {
		return false, nil
	}
	if s.repairRequired(ctx) {
		// Not an error: callers that track delivery would retry it until devices pair again.
		slog.WarnContext(ctx, "Mobile push skipped", "error", common.ErrApnsRepairRequired)
		return false, nil
	}
	recipients, err := s.recipients(ctx, environmentID, eventType)
	if err != nil || len(recipients) == 0 {
		return false, err
	}

	batchCount := 0
	if batch, _ := metadata["batch"].(bool); batch {
		switch n := metadata["updateCount"].(type) {
		case int:
			batchCount = n
		case float64:
			batchCount = int(n)
		}
	}
	title, body, severity := "Arcane notification", subject, "info"
	route := types.ApnsRoute{Kind: "environment", EnvironmentID: environmentID}
	switch eventType {
	case notifications.NotificationEventImageUpdate:
		title, body = "Image update available", fmt.Sprintf("%s in %s", subject, environmentName)
		if batchCount > 1 {
			title = fmt.Sprintf("%d image updates available", batchCount)
		}
	case notifications.NotificationEventContainerUpdate:
		title, body = "Container updated", fmt.Sprintf("%s in %s", subject, environmentName)
		if batchCount > 1 {
			title = fmt.Sprintf("%d containers updated", batchCount)
		}
	case notifications.NotificationEventVulnerabilityFound:
		title, severity = "Vulnerability found", "warning"
		body = fmt.Sprintf("%v in %s (%s)", metadata["cveId"], subject, environmentName)
	case notifications.NotificationEventPruneReport:
		title, body = "Prune completed", "System prune finished in "+environmentName
	case notifications.NotificationEventAutoHeal:
		title, severity = "Container restarted", "warning"
		body = fmt.Sprintf("%s was restarted by auto-heal in %s", subject, environmentName)
		if containerID, _ := metadata["containerID"].(string); containerID != "" {
			route = types.ApnsRoute{Kind: "container", EnvironmentID: environmentID, ID: containerID}
		}
	case notifications.NotificationEventContainerOOM, notifications.NotificationEventContainerDied, notifications.NotificationEventContainerUnhealthy:
		severity = "warning"
		switch eventType {
		case notifications.NotificationEventContainerOOM:
			title = "Container out of memory"
		case notifications.NotificationEventContainerUnhealthy:
			title = "Container unhealthy"
		default:
			title = "Container crashed"
		}
		body = fmt.Sprintf("%s in %s", subject, environmentName)
		if containerID, _ := metadata["containerID"].(string); containerID != "" {
			route = types.ApnsRoute{Kind: "container", EnvironmentID: environmentID, ID: containerID}
		}
	case notifications.NotificationEventDeploymentSuccessful, notifications.NotificationEventDeploymentFailed:
		title = "Deployment successful"
		if eventType == notifications.NotificationEventDeploymentFailed {
			title, severity = "Deployment failed", "warning"
		}
		body = fmt.Sprintf("%s in %s (%v, %v)", subject, environmentName, metadata["source"], metadata["elapsed"])
	case notifications.NotificationEventMetricsAlert:
		resolved, _ := metadata["resolved"].(bool)
		title, severity = kit.Ternary(resolved, "Metrics recovered", "Metrics alert"), kit.Ternary(resolved, "info", "warning")
		body = fmt.Sprintf("%s in %s", subject, environmentName)
	case notifications.NotificationEventRiskAlert:
		title, severity = "Risk score alert", "warning"
		body = fmt.Sprintf("%s in %s", subject, environmentName)
	}
	enqueue := func(tx *database.Queries) error {
		now := time.Now().UTC()
		for batch := range slices.Chunk(recipients, maxRecipients) {
			eventID := uuid.New().String()
			raw, marshalErr := json.Marshal(types.ApnsEnvelope{
				Version:         1,
				EventID:         eventID,
				OccurredAt:      now,
				Type:            string(eventType),
				Severity:        severity,
				EnvironmentID:   environmentID,
				EnvironmentName: truncate(environmentName, 100),
				Title:           truncate(title, maxTitleLen),
				Body:            truncate(body, maxBodyLen),
				Route:           route,
				RecipientIDs:    batch,
			})
			if marshalErr != nil {
				return fmt.Errorf("failed to marshal push envelope: %w", marshalErr)
			}
			if createErr := tx.CreateApnsOutboxEntry(ctx, database.CreateApnsOutboxEntryParams{
				ID:            uuid.New().String(),
				EventID:       eventID,
				Envelope:      string(raw),
				NextAttemptAt: now,
				CreatedAt:     now,
				UpdatedAt:     &now,
			}); createErr != nil {
				return fmt.Errorf("failed to enqueue push notification: %w", createErr)
			}
		}
		return nil
	}
	if len(recipients) > maxRecipients {
		err = s.db.InTx(ctx, enqueue)
	} else {
		err = enqueue(s.db.Queries)
	}
	if err != nil {
		return false, err
	}
	go func() {
		if drainOutboxErr := s.DrainOutbox(s.lifecycleCtx); drainOutboxErr != nil && s.lifecycleCtx.Err() == nil {
			slog.WarnContext(s.lifecycleCtx, "Push outbox drain failed", "error", drainOutboxErr)
		}
	}()
	return true, nil
}

func (s *ApnsService) recipients(ctx context.Context, environmentID string, eventType notifications.NotificationEventType) ([]string, error) {
	devices, err := s.db.ListApnsRecipients(ctx, false)
	if err != nil {
		return nil, fmt.Errorf("failed to list push devices: %w", err)
	}
	eligible := devices[:0]
	userIDs := map[string]struct{}{}
	for _, d := range devices {
		// The relay gates Live Activities by the pairing’s ActivityKit token, not alert preferences.
		if eventType != liveActivityType && !d.Events[string(eventType)] {
			continue
		}
		if len(d.EnvironmentIds) > 0 && !slices.Contains(d.EnvironmentIds, environmentID) {
			continue
		}
		eligible = append(eligible, d)
		userIDs[d.UserID] = struct{}{}
	}
	if len(eligible) == 0 {
		return nil, nil
	}

	permissions, err := roleInternal.ResolvePermissionsForUsersInDB(ctx, s.db.Queries, slices.Collect(maps.Keys(userIDs)))
	if err != nil {
		// A malformed role should only exclude the affected users.
		permissions = make(map[string]*authz.PermissionSet, len(userIDs))
		for id := range userIDs {
			ps, resolveErr := roleInternal.ResolvePermissionsForUsersInDB(ctx, s.db.Queries, []string{id})
			if resolveErr != nil {
				slog.WarnContext(ctx, "Skipping push device: cannot resolve permissions", "userId", id, "error", resolveErr)
				continue
			}
			permissions[id] = ps[id]
		}
	}

	permission := authz.PermContainersList
	switch eventType {
	case liveActivityType:
		permission = authz.PermActivitiesList
	case notifications.NotificationEventDeploymentSuccessful, notifications.NotificationEventDeploymentFailed:
		permission = authz.PermProjectsList
	case notifications.NotificationEventRiskAlert:
		permission = authz.PermVulnsList
	}
	var recipients []string
	for _, d := range eligible {
		if !permissions[d.UserID].Allows(permission, environmentID) {
			continue
		}
		recipients = append(recipients, d.RecipientID)
	}
	return recipients, nil
}

func (s *ApnsService) DrainOutbox(ctx context.Context) error {
	s.drainPending.Store(true)
	for s.drainPending.Load() {
		if !s.drainMu.TryLock() {
			return nil
		}
		for s.drainPending.Swap(false) {
			if err := s.drainOutbox(ctx); err != nil {
				s.drainMu.Unlock()
				return err
			}
		}
		s.drainMu.Unlock()
	}
	return nil
}

func (s *ApnsService) drainOutbox(ctx context.Context) error {
	if !s.Enabled(ctx) {
		return nil
	}
	entries, err := s.db.ListDueApnsOutbox(ctx, database.ListDueApnsOutboxParams{Now: time.Now().UTC(), BatchSize: outboxBatchSize})
	if err != nil {
		slog.ErrorContext(ctx, "Failed to load push outbox", "error", err)
		return err
	}
	if len(entries) == 0 {
		return nil
	}
	channelID, signer, err := s.EnsureChannel(ctx)
	if errors.Is(err, common.ErrApnsRepairRequired) {
		// These can never be sent from this channel; re-pairing clears the outbox anyway.
		for _, entry := range entries {
			var envelope types.ApnsEnvelope
			// Ignored: the row is dropped either way, and a bad envelope only blanks the failure event's title.
			_ = json.Unmarshal([]byte(entry.Envelope), &envelope)
			s.finishOutbox(ctx, entry, envelope, err.Error())
		}
	}
	if err != nil {
		slog.WarnContext(ctx, "Push outbox drain skipped", "error", err)
		return err
	}
	for _, entry := range entries {
		if channelRevoked := s.sendOutboxEntry(ctx, entry, channelID, signer); channelRevoked {
			return errors.New("push channel revoked")
		}
	}
	return nil
}

func (s *ApnsService) postEvent(ctx context.Context, channelID string, raw []byte, signer *relaySigner) (int, []byte, relayResult, error) {
	status, respBody, err := s.relayRequest(ctx, http.MethodPost, "/v1/events", raw, signer)
	switch {
	case err == nil && (status == http.StatusAccepted || status == http.StatusOK):
		var parsed relayResult
		if json.Unmarshal(respBody, &parsed) == nil && len(parsed.UnknownRecipientIDs) > 0 {
			if deleteUnknownDevicesErr := s.db.DeleteApnsRecipients(ctx, parsed.UnknownRecipientIDs); deleteUnknownDevicesErr != nil {
				slog.WarnContext(ctx, "Failed to prune stale push devices", "error", deleteUnknownDevicesErr)
			}
			s.notifyDevicesChanged()
		}
		return status, respBody, parsed, nil
	case err == nil && status == http.StatusGone:
		s.channelMu.Lock()
		defer s.channelMu.Unlock()
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), outboxFinishTimeout)
		defer cancel()
		if s.settings.GetStringSetting(cleanupCtx, "apnsChannelId") != channelID {
			break
		}
		err = s.resetChannel(cleanupCtx)
	}
	return status, respBody, relayResult{}, err
}

func (s *ApnsService) sendOutboxEntry(ctx context.Context, entry database.ListDueApnsOutboxRow, channelID string, signer *relaySigner) bool {
	var envelope types.ApnsEnvelope
	if err := json.Unmarshal([]byte(entry.Envelope), &envelope); err != nil {
		s.finishOutbox(ctx, entry, envelope, "invalid envelope: "+err.Error())
		return false
	}
	if entry.Attempts > 0 || time.Since(entry.NextAttemptAt) > recipientRecheckAge {
		recipients, err := s.recipients(ctx, envelope.EnvironmentID, notifications.NotificationEventType(envelope.Type))
		if err != nil {
			s.retryOutbox(ctx, entry, envelope, err.Error())
			return false
		}
		allowed := make(map[string]bool, len(recipients))
		for _, id := range recipients {
			allowed[id] = true
		}
		envelope.RecipientIDs = slices.DeleteFunc(envelope.RecipientIDs, func(id string) bool { return !allowed[id] })
		if len(envelope.RecipientIDs) == 0 {
			s.finishOutbox(ctx, entry, envelope, "")
			return false
		}
	}
	envelope.ChannelID = channelID
	envelope.OccurredAt = time.Now().UTC()
	raw, err := json.Marshal(envelope)
	if err != nil {
		s.finishOutbox(ctx, entry, envelope, "marshal: "+err.Error())
		return false
	}
	status, respBody, _, err := s.postEvent(ctx, channelID, raw, signer)
	switch {
	case err == nil && (status == http.StatusAccepted || status == http.StatusOK):
		s.finishOutbox(ctx, entry, envelope, "")
	case err == nil && status == http.StatusGone:
		s.finishOutbox(ctx, entry, envelope, "relay channel revoked; devices must pair again")
		return true
	case err == nil && status >= 400 && status < 500 && status != http.StatusTooManyRequests && status != http.StatusRequestTimeout:
		s.finishOutbox(ctx, entry, envelope, fmt.Sprintf("relay returned %d: %s", status, strings.TrimSpace(string(respBody))))
	default:
		reason := fmt.Sprintf("relay returned %d", status)
		if err != nil {
			reason = err.Error()
		}
		s.retryOutbox(ctx, entry, envelope, reason)
	}
	return false
}

func (s *ApnsService) retryOutbox(ctx context.Context, entry database.ListDueApnsOutboxRow, envelope types.ApnsEnvelope, reason string) {
	if ctx.Err() != nil {
		return
	}
	if entry.Attempts+1 >= maxOutboxAttempts {
		s.finishOutbox(ctx, entry, envelope, "gave up after "+reason)
		return
	}
	now := time.Now().UTC()
	if err := s.db.RescheduleApnsOutboxEntry(ctx, database.RescheduleApnsOutboxEntryParams{
		NextAttemptAt: now.Add(min(time.Duration(1<<uint(entry.Attempts+1))*5*time.Second, 15*time.Minute)),
		LastError:     &reason,
		UpdatedAt:     &now,
		ID:            entry.ID,
	}); err != nil {
		slog.WarnContext(ctx, "Failed to reschedule push outbox entry", "error", err)
	}
}

func (s *ApnsService) finishOutbox(ctx context.Context, entry database.ListDueApnsOutboxRow, envelope types.ApnsEnvelope, failure string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), outboxFinishTimeout)
	defer cancel()
	if err := s.db.DeleteApnsOutboxEntry(ctx, entry.ID); err != nil {
		slog.WarnContext(ctx, "Failed to delete push outbox entry", "error", err)
	}
	if failure == "" {
		return
	}
	if _, err := s.events.CreateEvent(ctx, eventInternal.CreateEventRequest{
		Type:          eventInternal.EventTypeNotificationSend,
		Severity:      eventInternal.EventSeverityError,
		Title:         "Notification failed via mobile push",
		Description:   fmt.Sprintf("%s: %s", envelope.Title, failure),
		ResourceType:  new("notification"),
		ResourceName:  new("mobile-push"),
		EnvironmentID: new(envelope.EnvironmentID),
		Metadata:      database.JSON{"provider": "mobile-push", "status": "failed", "eventType": envelope.Type},
	}); err != nil {
		slog.WarnContext(ctx, "Failed to log push failure event", "error", err)
	}
}
