package startup

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	kit "kit.getarcane.app"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/types/v3"
)

type (
	JoinManagerOptions struct {
		Token  string
		URL    string
		Scheme string
		Port   string
	}
)

func JoinManager(ctx context.Context, opts JoinManagerOptions) (setup types.ManagerSetup, err error) {
	managerURL, secret, ok := types.ParseManagerToken(opts.Token)
	if !ok {
		return setup, errors.New("ARCANE_JOIN_TOKEN is not a manager join token")
	}
	key, err := crypto.ParseKey(secret)
	if err != nil {
		return setup, fmt.Errorf("read the join token: %w", err)
	}
	encryptor, err := crypto.New(crypto.Keys{Primary: key})
	if err != nil {
		return setup, fmt.Errorf("read the join token: %w", err)
	}
	address, err := json.Marshal(types.ManagerAddress{
		URL:    opts.URL,
		Scheme: opts.Scheme,
		Port:   opts.Port,
	})
	if err != nil {
		return setup, fmt.Errorf("encode the manager address: %w", err)
	}
	sealed, err := encryptor.Encrypt(string(address))
	if err != nil {
		return setup, fmt.Errorf("encrypt the manager address: %w", err)
	}
	body, err := json.Marshal(types.ManagerJoinRequest{
		TokenID: kit.SHA256Hex(secret),
		Address: sealed,
	})
	if err != nil {
		return setup, fmt.Errorf("encode the join request: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, managerURL+"/api/managers/join", bytes.NewReader(body))
	if err != nil {
		return setup, fmt.Errorf("create the join request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return setup, fmt.Errorf("reach the manager at %s: %w", managerURL, err)
	}
	defer func() { _ = response.Body.Close() }()
	answer, err := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	if err != nil {
		return setup, fmt.Errorf("read the join response: %w", err)
	}
	if response.StatusCode != http.StatusOK {
		return setup, fmt.Errorf("the manager at %s refused the join token: %w", managerURL, &agent.StatusError{StatusCode: response.StatusCode, Body: answer})
	}
	var joined types.ApiResponse[types.ManagerJoinResponse]
	if err = json.Unmarshal(answer, &joined); err != nil {
		return setup, fmt.Errorf("decode the join response: %w", err)
	}
	opened, err := encryptor.Decrypt(joined.Data.Setup)
	if err != nil {
		return setup, fmt.Errorf("decrypt the join response: %w", err)
	}
	if err = json.Unmarshal([]byte(opened), &setup); err != nil {
		return setup, fmt.Errorf("decode the manager setup: %w", err)
	}
	return setup, nil
}
