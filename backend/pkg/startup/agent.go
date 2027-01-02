package startup

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/cenkalti/backoff/v7"

	kit "kit.getarcane.app"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
)

type (
	EnrollAgentOptions struct {
		Config       *agent.Config
		Store        agent.Store
		DescribeHost func(context.Context) (types.AgentEnrollRequest, error)
	}

	agentEnrollmentAttempt struct {
		config      *agent.Config
		storedToken string
		requestID   string
		host        types.AgentEnrollRequest
	}

	enrollmentRejectedError struct {
		*agent.StatusError
	}
)

const (
	enrolledAgentTokenKey  = "agent.enrolledToken"
	enrollmentRequestIDKey = "agent.enrollmentRequestId"
	enrolledSwarmWorkerKey = "agent.enrolledSwarmWorker"
)

var ErrAwaitingSwarmManagers = errors.New("waiting for Docker to report Swarm managers")

func EnrollAgent(ctx context.Context, opts EnrollAgentOptions) (string, error) {
	if !strings.HasPrefix(opts.Config.AgentToken, types.EnrollmentTokenPrefix) {
		return opts.Config.AgentToken, nil
	}
	stored := loadEnrolledAgentToken(ctx, opts.Store)
	requestID := loadEnrollmentRequestID(ctx, opts.Store)
	// A swarm worker's stored key may belong to a retired node, so only a known standalone agent uses it without asking the manager.
	storedWorker, _, _ := opts.Store.Get(ctx, enrolledSwarmWorkerKey) // A read failure leaves the state unknown, which waits like a worker.
	worker := storedWorker

	learned, loadErr := agent.LoadLearnedManagers(ctx, opts.Store, opts.Config.MTLS.ManagerURL)
	if loadErr != nil {
		slog.WarnContext(ctx, "Failed to load the known manager addresses", "error", loadErr)
	}
	managers := agent.ManagerURLs(opts.Config.MTLS.ManagerURL, learned)
	attempt := 0

	token, err := backoff.Retry(ctx, func() (string, error) {
		opts.Config.MTLS.ManagerURL = managers[attempt%len(managers)]
		attempt++
		host, describeErr := opts.DescribeHost(ctx)
		if describeErr != nil {
			describeErr = fmt.Errorf("failed to describe the agent host: %w", describeErr)
			// A rejoined worker, or an agent not yet known to be standalone, waits instead of reusing a possibly retired key.
			if stored != "" && storedWorker == "false" && !errors.Is(describeErr, ErrAwaitingSwarmManagers) {
				slog.WarnContext(ctx, "Agent enrollment failed; using the stored agent token", "error", describeErr)
				return stored, nil
			}
			return "", describeErr
		}
		worker = strconv.FormatBool(len(host.SwarmManagerIDs) > 0)
		token, err := requestAgentEnrollment(ctx, agentEnrollmentAttempt{
			config:      opts.Config,
			storedToken: stored,
			requestID:   requestID,
			host:        host,
		})
		if err == nil {
			return token, nil
		}
		rejected, ok := errors.AsType[*enrollmentRejectedError](err)
		permanent := ok && rejected.StatusCode < http.StatusInternalServerError && rejected.StatusCode != http.StatusRequestTimeout && rejected.StatusCode != http.StatusTooManyRequests
		// A rejoined worker can still have its retired node's key on disk.
		if stored != "" && (len(host.SwarmManagerIDs) == 0 || permanent) {
			slog.WarnContext(ctx, "Agent enrollment failed; using the stored agent token", "error", err)
			return stored, nil
		}
		if permanent {
			return "", backoff.Permanent(err)
		}
		return token, err
	},
		backoff.WithBackOff(&backoff.ExponentialBackOff{
			InitialInterval:     max(time.Duration(opts.Config.AgentReconnectInterval)*time.Second, time.Second),
			RandomizationFactor: backoff.DefaultRandomizationFactor,
			Multiplier:          backoff.DefaultMultiplier,
			MaxInterval:         5 * time.Minute,
		}),
		backoff.WithMaxElapsedTime(0),
		backoff.WithNotify(func(err error, next time.Duration) {
			slog.WarnContext(ctx, "Agent enrollment failed; retrying", "error", err, "retryIn", next.String())
		}),
	)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", fmt.Errorf("agent enrollment with %s was refused (%w); set ARCANE_AGENT_TOKEN to a valid enrollment token from the manager",
			opts.Config.MTLS.ManagerURL, backoff.AsRetryError(err).LastErr)
	}

	if worker != storedWorker {
		if setErr := opts.Store.Set(ctx, enrolledSwarmWorkerKey, worker); setErr != nil {
			slog.WarnContext(ctx, "Failed to store the agent's swarm worker state", "error", setErr)
		}
	}
	if token != stored {
		ciphertext, storeErr := crypto.Encrypt(token)
		if storeErr == nil {
			storeErr = opts.Store.Set(ctx, enrolledAgentTokenKey, ciphertext)
		}
		if storeErr != nil {
			slog.WarnContext(ctx, "Failed to store the enrolled agent token; the agent enrolls again on restart", "error", storeErr)
		}
		if discardErr := opts.Config.MTLS.ResetClient(ctx); discardErr != nil {
			slog.WarnContext(ctx, "Failed to discard the agent mTLS client certificate of the previous enrollment", "error", discardErr)
		}
		slog.InfoContext(ctx, "Enrolled agent with manager", "managerUrl", opts.Config.MTLS.ManagerURL)
	}
	return token, nil
}

func PairAgent(ctx context.Context, cfg *agent.Config) error {
	slog.InfoContext(ctx, "Agent mode detected with token, attempting auto-pairing", "managerUrl", cfg.MTLS.ManagerURL)

	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, httpx.ManagerBaseURL(cfg.MTLS.ManagerURL)+"/api/agents/pair", http.NoBody)
	if err != nil {
		return fmt.Errorf("failed to create pairing request: %w", err)
	}
	req.Header.Set(agent.HeaderAPIKey, cfg.AgentToken)

	httpClient, err := cfg.MTLS.ManagerClient(ctx, agent.ManagerClientOptions{Timeout: 10 * time.Second})
	if err != nil {
		return fmt.Errorf("failed to configure agent pairing client: %w", err)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("pairing request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))

	switch {
	case resp.StatusCode == http.StatusOK:
		slog.InfoContext(ctx, "Successfully paired agent with manager", "managerUrl", cfg.MTLS.ManagerURL)
		return nil
	case resp.StatusCode == http.StatusBadRequest && strings.Contains(string(body), "not in pending status"):
		slog.InfoContext(ctx, "Agent already paired with manager", "managerUrl", cfg.MTLS.ManagerURL)
		return nil
	case resp.StatusCode == http.StatusUnauthorized:
		slog.WarnContext(ctx, "Manager did not recognize ARCANE_AGENT_TOKEN; set ARCANE_AGENT_TOKEN to a new enrollment token from the manager", "managerUrl", cfg.MTLS.ManagerURL)
		return nil
	}
	return fmt.Errorf("pairing failed: %w", &agent.StatusError{StatusCode: resp.StatusCode, Body: body})
}

func loadEnrolledAgentToken(ctx context.Context, store agent.Store) string {
	encrypted, found, err := store.Get(ctx, enrolledAgentTokenKey)
	if err != nil {
		slog.WarnContext(ctx, "Failed to load the stored agent token; enrolling again", "error", err)
		return ""
	}
	if !found {
		return ""
	}
	token, err := crypto.Decrypt(encrypted)
	if err != nil {
		slog.WarnContext(ctx, "Failed to decrypt the stored agent token; enrolling again", "error", err)
		return ""
	}
	return token
}

func loadEnrollmentRequestID(ctx context.Context, store agent.Store) string {
	stored, found, err := store.Get(ctx, enrollmentRequestIDKey)
	if err != nil {
		slog.WarnContext(ctx, "Failed to load the stored enrollment request ID; starting a new enrollment request", "error", err)
	}
	if found && stored != "" {
		return stored
	}
	requestID := kit.RandomString(43)
	if setErr := store.Set(ctx, enrollmentRequestIDKey, requestID); setErr != nil {
		slog.WarnContext(ctx, "Failed to store the enrollment request ID; a restart cannot recover a lost enrollment reply", "error", setErr)
	}
	return requestID
}

func requestAgentEnrollment(ctx context.Context, attempt agentEnrollmentAttempt) (string, error) {
	body, err := json.Marshal(types.AgentEnrollRequest{
		Hostname:        attempt.host.Hostname,
		SwarmNodeID:     attempt.host.SwarmNodeID,
		SwarmClusterID:  attempt.host.SwarmClusterID,
		SwarmManagerIDs: attempt.host.SwarmManagerIDs,
		RequestID:       attempt.requestID,
	})
	if err != nil {
		return "", fmt.Errorf("failed to encode enrollment request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, httpx.ManagerBaseURL(attempt.config.MTLS.ManagerURL)+"/api/agents/enroll", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("failed to create enrollment request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(agent.HeaderEnrollmentToken, attempt.config.AgentToken)
	if attempt.storedToken != "" {
		req.Header.Set(agent.HeaderAgentToken, attempt.storedToken)
	}

	httpClient, err := attempt.config.MTLS.ManagerClient(ctx, agent.ManagerClientOptions{Timeout: 30 * time.Second})
	if err != nil {
		return "", fmt.Errorf("failed to configure enrollment client: %w", err)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("enrollment request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		rejection, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return "", &enrollmentRejectedError{
			StatusError: &agent.StatusError{StatusCode: resp.StatusCode, Body: rejection},
		}
	}

	var enrolled types.ApiResponse[types.AgentEnrollResponse]
	if decodeErr := json.UnmarshalRead(io.LimitReader(resp.Body, 64<<10), &enrolled); decodeErr != nil {
		return "", fmt.Errorf("failed to decode enrollment response: %w", decodeErr)
	}
	token := strings.TrimSpace(enrolled.Data.Token)
	if !enrolled.Success || token == "" {
		return "", errors.New("manager returned no agent token")
	}
	return token, nil
}
