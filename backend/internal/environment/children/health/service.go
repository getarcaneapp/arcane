package health

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	mobyClient "github.com/moby/moby/client"

	"getarcane.dev/arcane/v3/internal/common"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	"getarcane.dev/arcane/v3/pkg/agent"
)

type (
	Service struct {
		dockerService *dockerInternal.DockerClientService
		tunnels       *agent.TunnelRegistry
	}
)

func New(dockerService *dockerInternal.DockerClientService, tunnels *agent.TunnelRegistry) *Service {
	return &Service{
		dockerService: dockerService,
		tunnels:       tunnels,
	}
}

func (s *Service) Probe(ctx context.Context, id string, authenticated func(context.Context) (int, error)) (string, error) {
	if id == "0" {
		reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()

		if _, pingErr := s.dockerService.Call(reqCtx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.PingResult, error) {
			return cli.Ping(ctx, mobyClient.PingOptions{})
		}); pingErr != nil {
			return "offline", common.Classify(common.ErrUnavailable, fmt.Errorf("docker ping failed: %w", pingErr))
		}
		return "online", nil
	}
	if !s.tunnels.Active(id).IsPresent() {
		return "offline", common.Classify(common.ErrUnavailable, agent.ErrEnvironmentUnavailable)
	}

	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	statusCode, err := authenticated(reqCtx)
	switch {
	case err != nil:
		err = fmt.Errorf("health check failed: %w", err)
		if _, ok := errors.AsType[*agent.TransportError](err); ok {
			err = common.Classify(common.ErrUnavailable, err)
		}
		return "offline", err
	case statusCode == http.StatusOK:
		return "online", nil
	case statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden:
		return "error", fmt.Errorf("environment rejected the access token: status code %d", statusCode)
	case statusCode == http.StatusServiceUnavailable:
		return "error", common.Classify(common.ErrUnavailable, errors.New("agent reported that its Docker daemon is not responsive"))
	default:
		return "error", fmt.Errorf("unexpected status code: %d", statusCode)
	}
}
