package projects

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"uuid"

	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/runtime"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func resolveProject(cmd *cobra.Command, identifier string) (*client.Client, *types.Project, error) {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return nil, nil, err
	}
	project, _, err := ProjectRef.Resolve(cmd.Context(), c, identifier, cmdutil.AllowPrompt(cmd))
	return c, project, err
}

func searchProjects(ctx context.Context, c *client.Client, identifier string) ([]types.Project, error) {
	query := url.Values{
		"archived": {"all"},
		"limit":    {strconv.Itoa(cmdutil.ShowAllLimit)},
		"search":   {identifier},
	}
	identifierLower := strings.ToLower(identifier)
	for {
		found, err := c.GetJSON[[]types.Project](ctx, cmdutil.AppendQuery(clitypes.Projects(c.EnvID()), query))
		if err != nil {
			return nil, fmt.Errorf("failed to search projects: %w", err)
		}
		matches := slices.DeleteFunc(found.Data, func(project types.Project) bool {
			return !strings.Contains(strings.ToLower(project.Name), identifierLower) &&
				!strings.Contains(strings.ToLower(project.Path), identifierLower) &&
				!strings.HasPrefix(project.ID, identifierLower)
		})
		if len(matches) > 0 || !query.Has("search") || !cmdutil.LooksLikeIDPrefix(identifierLower) {
			return matches, nil
		}
		query.Del("search")
	}
}

func resolveListedID(cmd *cobra.Command, c *client.Client, listPath, identifier string) (string, error) {
	if _, err := uuid.Parse(identifier); err == nil {
		return identifier, nil
	}
	items, err := c.GetJSON[[]struct {
		ID string `json:"id"`
	}](cmd.Context(), fmt.Sprintf("%s?limit=%d", listPath, cmdutil.ShowAllLimit))
	if err != nil {
		return "", fmt.Errorf("failed to look up ID %q: %w", identifier, err)
	}
	ids := make([]string, len(items.Data))
	for i, item := range items.Data {
		ids[i] = item.ID
	}
	matches := slices.DeleteFunc(ids, func(id string) bool { return !strings.HasPrefix(id, strings.ToLower(identifier)) })
	switch {
	case identifier == "" || len(matches) == 0:
		return "", fmt.Errorf("no ID starts with %q", identifier)
	case len(matches) > 1:
		return "", fmt.Errorf("more than one ID starts with %q; use more characters", identifier)
	}
	return matches[0], nil
}

func resolveAgent(cmd *cobra.Command, identifier string) (types.Environment, error) {
	app, ok := runtime.From(cmd.Context())
	if !ok {
		return types.Environment{ID: identifier, Name: identifier}, nil
	}
	agents, err := app.Environments(cmd.Context())
	if err != nil {
		return types.Environment{}, err
	}
	var named []types.Environment
	for _, agent := range agents {
		if agent.ID == identifier {
			agent.Name = cmp.Or(agent.Name, agent.ID)
			return agent, nil
		}
		if agent.Name == identifier {
			named = append(named, agent)
		}
	}
	switch len(named) {
	case 0:
		return types.Environment{}, fmt.Errorf("agent %q not found or not enabled; run `arcane-cli agents list`", identifier)
	case 1:
		return named[0], nil
	}
	return types.Environment{}, errors.New("more than one agent has that name; use the agent ID")
}
