package runtime

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/config"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	contextKey string

	OutputMode string

	Options struct {
		EnvOverride    string
		OutputMode     OutputMode
		AssumeYes      bool
		NoColor        bool
		RequestTimeout time.Duration
	}

	AppContext struct {
		environmentsErr error

		clientErr       error
		unauthClientErr error
		cfg             *clitypes.Config
		client          *client.Client

		unauthClient *client.Client
		selectedEnv  string
		agents       []types.Environment
		environments []types.Environment
		waiting      []string
		Options
		environmentsOnce sync.Once

		clientOnce sync.Once

		unauthClientOnce sync.Once
		AllConfirmed     bool
	}
)

const (
	AppContextKey  contextKey = "arcane_app_context"
	OutputModeText OutputMode = "text"
	OutputModeJSON OutputMode = "json"
)

func New(ctx context.Context, opts Options) (*AppContext, error) {
	cfg, err := config.Load(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}

	mode := cmp.Or(opts.OutputMode, OutputModeText)
	switch mode {
	case OutputModeText, OutputModeJSON:
	default:
		return nil, fmt.Errorf("invalid output mode %q (expected text or json)", mode)
	}

	opts.OutputMode = mode
	opts.EnvOverride = strings.TrimSpace(opts.EnvOverride)
	return &AppContext{Options: opts, cfg: cfg}, nil
}

func From(ctx context.Context) (*AppContext, bool) {
	if ctx == nil {
		return nil, false
	}
	app, ok := ctx.Value(AppContextKey).(*AppContext)
	return app, ok && app != nil
}

func (a *AppContext) Config() *clitypes.Config {
	if a == nil || a.cfg == nil {
		return nil
	}
	return a.cfg.Clone()
}

func (a *AppContext) EnvID() string {
	if a == nil {
		return ""
	}
	return cmp.Or(a.selectedEnv, a.EnvOverride, "0")
}

func (a *AppContext) IsJSON() bool {
	return a != nil && a.OutputMode == OutputModeJSON
}

func (a *AppContext) Client() (*client.Client, error) {
	a.clientOnce.Do(func() {
		if a.clientErr = config.RequireFile(); a.clientErr != nil {
			return
		}
		a.client, a.clientErr = client.New(a.Config())
		if a.clientErr != nil {
			return
		}
		a.client.SetEnvironment(a.EnvID())
		if a.RequestTimeout > 0 {
			a.client.SetTimeout(a.RequestTimeout)
		}
	})
	return a.client, a.clientErr
}

func (a *AppContext) UnauthClient() (*client.Client, error) {
	a.unauthClientOnce.Do(func() {
		a.unauthClient, a.unauthClientErr = client.NewUnauthenticated(a.Config())
		if a.unauthClientErr != nil {
			return
		}
		a.unauthClient.SetEnvironment(a.EnvID())
		if a.RequestTimeout > 0 {
			a.unauthClient.SetTimeout(a.RequestTimeout)
		}
	})
	return a.unauthClient, a.unauthClientErr
}

func (a *AppContext) AllEnvironments() bool {
	return a != nil && a.EnvOverride == "" && a.selectedEnv == ""
}

func (a *AppContext) SelectEnvironment(id string) {
	a.selectedEnv = id
	if a.client != nil {
		a.client.SetEnvironment(a.EnvID())
	}
}

func (a *AppContext) LimitEnvironments(ids []string) {
	a.environments = slices.DeleteFunc(slices.Clone(a.environments), func(env types.Environment) bool { return !slices.Contains(ids, env.ID) })
}

func (a *AppContext) FindAgent(ctx context.Context, identifier string) (types.Environment, error) {
	agents, err := a.Agents(ctx)
	if err != nil {
		return types.Environment{}, err
	}
	if i := slices.IndexFunc(agents, func(agent types.Environment) bool { return agent.ID == identifier }); i >= 0 {
		return agents[i], nil
	}
	named := slices.DeleteFunc(slices.Clone(agents), func(agent types.Environment) bool { return agent.Name != identifier })
	switch len(named) {
	case 0:
		return types.Environment{}, fmt.Errorf("agent %q not found; run `arcane-cli agents list`", identifier)
	case 1:
		return named[0], nil
	}
	matches := make([]string, len(named))
	for i, agent := range named {
		matches[i] = fmt.Sprintf("\n%s (%s)", agent.Name, agent.ID)
	}
	return types.Environment{}, fmt.Errorf("%d agents are named %q; use the ID of one of them:%s", len(named), identifier, strings.Join(matches, ""))
}

func (a *AppContext) AgentID(ctx context.Context, identifier string) (string, error) {
	if _, err := uuid.Parse(identifier); err == nil || identifier == types.LocalDockerEnvironmentID {
		return identifier, nil
	}
	agent, err := a.FindAgent(ctx, identifier)
	return agent.ID, err
}

func (a *AppContext) ResolveOverride(ctx context.Context) error {
	if a.EnvOverride == "" {
		return nil
	}
	id, err := a.AgentID(ctx, a.EnvOverride)
	if err != nil {
		return err
	}
	a.EnvOverride = id
	a.SelectEnvironment(a.selectedEnv)
	return nil
}

func (a *AppContext) Environments(ctx context.Context) ([]types.Environment, error) {
	_, err := a.Agents(ctx)
	if len(a.waiting) > 0 && a.AllEnvironments() {
		output.Warning("Skipped agents that have not connected yet: %s", strings.Join(a.waiting, ", "))
		a.waiting = nil
	}
	return a.environments, err
}

func (a *AppContext) Agents(ctx context.Context) ([]types.Environment, error) {
	a.environmentsOnce.Do(func() {
		c, err := a.Client()
		if err != nil {
			a.environmentsErr = err
			return
		}
		response, err := c.GetJSON[[]types.Environment](ctx, clitypes.Environments()+"?limit=-1")
		if statusErr, ok := errors.AsType[*client.StatusError](err); ok && statusErr.StatusCode == http.StatusForbidden {
			a.environmentsErr = errors.New("these credentials cannot list agents; pass --agent <id> to choose one by its ID")
			return
		}
		if err != nil {
			a.environmentsErr = fmt.Errorf("failed to discover agents: %w", err)
			return
		}
		a.agents = response.Data
		slices.SortFunc(a.agents, func(left, right types.Environment) int {
			return cmp.Or(cmp.Compare(strings.ToLower(cmp.Or(left.Name, left.ID)), strings.ToLower(cmp.Or(right.Name, right.ID))), cmp.Compare(left.ID, right.ID))
		})
		for _, agent := range a.agents {
			switch {
			case !agent.Enabled:
			case agent.Status == "pending":
				a.waiting = append(a.waiting, cmp.Or(agent.Name, agent.ID))
			default:
				a.environments = append(a.environments, agent)
			}
		}
	})
	return a.agents, a.environmentsErr
}
