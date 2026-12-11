package providers

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"time"

	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/cache"

	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
)

type (
	DockerClientFunc func(ctx context.Context) (*mobyClient.Client, error)

	EngineConfig struct {
		HTTPClient   *http.Client
		DockerClient DockerClientFunc
	}

	Request struct {
		Inputs      map[string]string        `json:"inputs"`
		Credentials map[string]string        `json:"credentials"`
		ProviderID  string                   `json:"providerId"`
		Path        string                   `json:"path"`
		Definition  types.ProviderDefinition `json:"definition"`
	}

	Engine struct {
		httpClient   *http.Client
		dockerClient DockerClientFunc
		tokens       *cache.Cache[string, loginToken]
	}

	loginToken struct {
		values     map[string]string
		providerID string
	}
)

const (
	requestTimeout     = 30 * time.Second
	fetchTimeout       = 2 * time.Minute
	maxResponseBytes   = 1 << 20
	defaultTokenTTL    = 5 * time.Minute
	expiresInCaptureID = "expiresIn"
)

func NewEngine(cfg EngineConfig) *Engine {
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = httpx.NewPrivateNetworkHTTPClient(httpx.PrivateNetworkClientConfig{
			Timeout:               requestTimeout,
			ResponseHeaderTimeout: requestTimeout,
		})
	}
	return &Engine{
		httpClient:   httpClient,
		dockerClient: cfg.DockerClient,
		tokens: &cache.Cache[string, loginToken]{
			TTL:             defaultTokenTTL,
			JanitorInterval: defaultTokenTTL,
		},
	}
}

func (e *Engine) Fetch(ctx context.Context, req Request) ([]types.EnvVariable, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()

	inputs, err := resolveFields("input", req.Definition.Inputs, req.Inputs, nil)
	if err != nil {
		return nil, err
	}
	credentials, err := resolveFields("credential", req.Definition.Credentials, req.Credentials, inputs)
	if err != nil {
		return nil, err
	}

	switch req.Definition.Kind {
	case KindHTTP:
		cacheKey, marshalErr := json.Marshal(req, json.Deterministic(true))
		if marshalErr != nil {
			return nil, fmt.Errorf("failed to key login cache: %w", marshalErr)
		}
		document, fetchErr := e.fetchHTTP(ctx, httpFetch{ //exhaustruct:enforce
			definition:  req.Definition,
			inputs:      inputs,
			credentials: credentials,
			path:        req.Path,
			providerID:  req.ProviderID,
			cacheKey:    kit.SHA256Hex(string(cacheKey)),
		})
		if fetchErr != nil {
			return nil, fetchErr
		}
		return extract(document, req.Definition.Extract)
	case KindContainer:
		return e.fetchContainer(ctx, req.Definition, templateData(inputs, credentials, req.Path, map[string]string{}))
	default:
		return nil, fmt.Errorf("unsupported provider kind %q", req.Definition.Kind)
	}
}

func (e *Engine) ForgetProvider(providerID string) {
	var keys []string
	for key, token := range e.tokens.Range {
		if token.providerID == providerID {
			keys = append(keys, key)
		}
	}
	e.tokens.Delete(keys...)
}
