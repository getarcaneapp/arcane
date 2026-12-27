package swarm

import (
	"cmp"
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/internal/runtime"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	listSpec[T any] struct {
		endpoint func(cmd *cobra.Command, args []string) (*client.Client, string, error)
		row      func(T) []string
		use      string
		short    string
		resource string
		headers  []string
		sorts    []string
	}

	labelOptions struct {
		set    map[string]string
		remove []string
	}
)

func Command() *cobra.Command {
	command := &cobra.Command{
		Use:   "swarm",
		Short: "Manage Docker Swarm clusters",
		Long: "Manage Docker Swarm clusters. Commands that need a swarm manager find it on their own; " +
			"pass --agent when your agents belong to more than one swarm.",
	}
	stacks := newStacksCmd()
	managed := []*cobra.Command{
		newInfoCmd(),
		newUpdateCmd(),
		newTokensCmd(),
		newKeyCmd(),
		newAgentsCmd(),
		newNodesCmd(),
		newServicesCmd(),
		newTasksCmd(),
		newConfigsCmd(),
		newSecretsCmd(),
	}
	anyAgent := []*cobra.Command{
		newInitCmd(),
		newJoinCmd(),
		newLeaveCmd(),
		newUnlockCmd(),
	}
	setPreRun(findManagers, managed...)
	setPreRun(findStackManagers, stacks)
	setPreRun(selectOnlyAgent, anyAgent...)
	command.AddCommand(newStatusCmd(), stacks)
	command.AddCommand(anyAgent...)
	command.AddCommand(managed...)
	return command
}

func setPreRun(run func(*cobra.Command, []string) error, commands ...*cobra.Command) {
	for _, cmd := range commands {
		if cmd.RunE != nil {
			cmd.PreRunE = run
		}
		setPreRun(run, cmd.Commands()...)
	}
}

func selectOnlyAgent(cmd *cobra.Command, _ []string) error {
	app, _ := runtime.From(cmd.Context())
	if !app.AllEnvironments() {
		return nil
	}
	agents, err := app.Environments(cmd.Context())
	if err != nil {
		return err
	}
	if len(agents) == 1 {
		app.SelectEnvironment(agents[0].ID)
	}
	return nil
}

func findManagers(cmd *cobra.Command, _ []string) error {
	app, _ := runtime.From(cmd.Context())
	if !app.AllEnvironments() {
		return nil
	}
	managers, err := managerAgents(cmd)
	if err != nil {
		return err
	}
	limitAgents(cmd, app, onePerCluster(managers))
	return nil
}

func findStackManagers(cmd *cobra.Command, args []string) error {
	app, _ := runtime.From(cmd.Context())
	if !app.AllEnvironments() {
		return nil
	}
	managers, err := managerAgents(cmd)
	if err != nil {
		return err
	}
	ids := make([]string, len(managers))
	for i, manager := range managers {
		ids[i] = manager.Environment.ID
	}
	if len(args) == 0 {
		limitAgents(cmd, app, ids)
		return nil
	}
	var owners []string
	if len(ids) > 1 {
		c, clientErr := cmdutil.ClientFromCommand(cmd)
		if clientErr != nil {
			return clientErr
		}
		query := url.Values{"limit": {"-1"}, "search": {args[0]}}
		listed, listErr := c.GetJSON[[]types.SwarmStackSummary](cmd.Context(), cmdutil.AppendQuery(clitypes.SwarmStacks(strings.Join(ids, ",")), query))
		if listErr != nil {
			return fmt.Errorf("failed to find stack %s: %w", args[0], listErr)
		}
		for _, stack := range listed.Data {
			if stack.Name == args[0] {
				owners = append(owners, stack.EnvironmentID)
			}
		}
	}
	if len(owners) == 0 {
		owners = onePerCluster(managers)
	}
	limitAgents(cmd, app, owners)
	return nil
}

func limitAgents(cmd *cobra.Command, app *runtime.AppContext, ids []string) {
	app.LimitEnvironments(ids)
	if len(ids) == 1 && (cmdutil.Scope(cmd) != cmdutil.ScopeMerged || !cmdutil.JSONOutputEnabled(cmd)) {
		app.SelectEnvironment(ids[0])
	}
}

func managerAgents(cmd *cobra.Command) ([]types.EnvironmentData[types.SwarmRuntimeStatus], error) {
	statuses, err := agentStatuses(cmd)
	if err != nil {
		return nil, err
	}
	managers := slices.DeleteFunc(slices.Clone(statuses.Environments), func(agent types.EnvironmentData[types.SwarmRuntimeStatus]) bool {
		return agent.Data.ManagerNodeID == ""
	})
	var locked []string
	for _, agent := range statuses.Environments {
		if agent.Data.Locked {
			locked = append(locked, agentName(cmd, agent.Environment.ID))
		}
	}
	if len(managers) == 0 {
		reason := errors.New("no agent is a swarm manager; start a swarm with `arcane-cli swarm init` or join one with `arcane-cli swarm join`")
		if len(locked) > 0 {
			reason = fmt.Errorf("the swarm is locked on %s; unlock it with `arcane-cli swarm unlock`", strings.Join(locked, ", "))
		}
		return nil, errors.Join(reason, agentFailures(statuses.FailedEnvironments))
	}
	if len(locked) > 0 {
		output.Warning("Skipped agents whose swarm is locked: %s", strings.Join(locked, ", "))
	}
	if len(statuses.FailedEnvironments) > 0 {
		skipped := make([]string, len(statuses.FailedEnvironments))
		for i, failure := range statuses.FailedEnvironments {
			skipped[i] = failure.Environment.Name
		}
		output.Warning("Skipped agents that did not answer: %s", strings.Join(skipped, ", "))
	}
	return managers, nil
}

func onePerCluster(managers []types.EnvironmentData[types.SwarmRuntimeStatus]) []string {
	seen := make(map[string]bool, len(managers))
	var ids []string
	for _, manager := range managers {
		if !seen[manager.Data.ClusterID] {
			seen[manager.Data.ClusterID] = true
			ids = append(ids, manager.Environment.ID)
		}
	}
	return ids
}

func agentStatuses(cmd *cobra.Command) (types.ApiResponse[types.SwarmRuntimeStatus], error) {
	merged := types.ApiResponse[types.SwarmRuntimeStatus]{Success: true}
	app, _ := runtime.From(cmd.Context())
	agents, err := app.Environments(cmd.Context())
	if err != nil {
		return merged, err
	}
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return merged, err
	}
	limit, err := cmdutil.AgentLimit(cmd, len(agents))
	if err != nil {
		return merged, err
	}
	agents = slices.DeleteFunc(slices.Clone(agents), func(agent types.Environment) bool { return agent.Status == "pending" })
	for chunk := range slices.Chunk(agents, limit) {
		ids := make([]string, len(chunk))
		names := make(map[string]string, len(chunk))
		for i, agent := range chunk {
			ids[i], names[agent.ID] = agent.ID, agent.Name
		}
		ref := types.EnvironmentRef{ID: chunk[0].ID, Name: cmp.Or(chunk[0].Name, chunk[0].ID)}
		response, requestErr := c.GetJSON[types.SwarmRuntimeStatus](cmd.Context(), clitypes.SwarmStatus(strings.Join(ids, ",")))
		if requestErr != nil && len(chunk) > 1 {
			return merged, fmt.Errorf("failed to read swarm status: %w", requestErr)
		}
		if requestErr != nil {
			merged.FailedEnvironments = append(merged.FailedEnvironments, types.EnvironmentFailure{Environment: ref, Message: requestErr.Error()})
			continue
		}
		if len(chunk) == 1 {
			response.Environments = []types.EnvironmentData[types.SwarmRuntimeStatus]{{Environment: ref, Data: response.Data}}
		}
		for i := range response.FailedEnvironments {
			failed := &response.FailedEnvironments[i].Environment
			failed.Name = cmp.Or(names[failed.ID], failed.Name, failed.ID)
		}
		merged.Data.Enabled = merged.Data.Enabled || response.Data.Enabled
		merged.Data.Locked = merged.Data.Locked || response.Data.Locked
		merged.Environments = append(merged.Environments, response.Environments...)
		merged.FailedEnvironments = append(merged.FailedEnvironments, response.FailedEnvironments...)
	}
	return merged, nil
}

func agentFailures(failures []types.EnvironmentFailure) error {
	joined := make([]error, len(failures))
	for i, failure := range failures {
		joined[i] = fmt.Errorf("%s (%s): %s", failure.Environment.Name, failure.Environment.ID, failure.Message)
	}
	return errors.Join(joined...)
}

func agentName(cmd *cobra.Command, id string) string {
	app, _ := runtime.From(cmd.Context())
	agents, _ := app.Environments(cmd.Context())
	for _, agent := range agents {
		if agent.ID == id && agent.Name != "" {
			return agent.Name
		}
	}
	return "agent " + id
}

func resolve[D, S any](cmd *cobra.Command, ref cmdutil.ResourceRef[D, S], identifier string) (*client.Client, *D, error) {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return nil, nil, err
	}
	found, _, err := ref.Resolve(cmd.Context(), c, identifier, cmdutil.AllowPrompt(cmd))
	return c, found, err
}

func newListCmd[T any](spec listSpec[T]) *cobra.Command {
	var opts struct {
		search string
		sort   string
		order  string
		limit  int
		start  int
		all    bool
	}
	cmd := &cobra.Command{
		Use:          spec.use,
		Short:        spec.short,
		Args:         cobra.ExactArgs(strings.Count(spec.use, "<")),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, endpoint, err := spec.endpoint(cmd, args)
			if err != nil {
				return err
			}
			query := url.Values{}
			for key, value := range map[string]string{"search": opts.search, "sort": opts.sort, "order": opts.order} {
				if value != "" {
					query.Set(key, value)
				}
			}
			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[T]{
				Resource: spec.resource,
				Endpoint: endpoint,
				Query:    query,
				Params: cmdutil.ListParams{
					Resource:        spec.resource,
					Limit:           opts.limit,
					FallbackDefault: 20,
					Start:           opts.start,
					All:             opts.all,
				},
				Headers: spec.headers,
				Row:     spec.row,
			})
		},
	}
	if spec.use == "list" {
		cmd.Aliases = []string{"ls"}
	}
	cmd.Flags().StringVar(&opts.search, "search", "", "Only show "+spec.resource+" that match this text")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.sort, "sort", "", "", "Field to sort by", spec.sorts...)
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.order, "order", "", "", "Sort order", "asc", "desc")
	cmd.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of "+spec.resource+" to show")
	cmd.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	cmd.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	if strings.Contains(spec.use, "<") {
		cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	} else {
		cmdutil.SetScope(cmdutil.ScopeMerged, cmd)
	}
	return cmd
}

func agentEndpoint(path func(envID string) string) func(*cobra.Command, []string) (*client.Client, string, error) {
	return func(cmd *cobra.Command, _ []string) (*client.Client, string, error) {
		c, err := cmdutil.ClientFromCommand(cmd)
		if err != nil {
			return nil, "", err
		}
		return c, path(c.EnvID()), nil
	}
}

func addLabelFlags(cmd *cobra.Command, opts *labelOptions) {
	cmd.Flags().StringToStringVarP(&opts.set, "label", "l", nil, "Label to add or change (KEY=VALUE)")
	cmd.Flags().StringSliceVar(&opts.remove, "label-rm", nil, "Label to remove (KEY)")
}

func (o labelOptions) apply(current map[string]string) map[string]string {
	labels := make(map[string]string, len(current)+len(o.set))
	maps.Copy(labels, current)
	for _, key := range o.remove {
		delete(labels, key)
	}
	maps.Copy(labels, o.set)
	return labels
}

func decodeSpec[T any](data []byte, label string) (T, error) {
	var spec T
	var saved struct {
		Spec jsontext.Value `json:"spec"`
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		return spec, fmt.Errorf("failed to parse %s: %w", label, err)
	}
	if len(saved.Spec) > 0 {
		data = saved.Spec
	}
	if err := json.Unmarshal(data, &spec, jsonv1.FormatDurationAsNano(true), json.RejectUnknownMembers(true)); err != nil {
		return spec, fmt.Errorf("failed to parse %s: %w", label, err)
	}
	return spec, nil
}

func printFields(fields ...[2]string) {
	for _, field := range fields {
		if field[1] != "" {
			output.KeyValue(field[0], field[1])
		}
	}
}

func printLabels(title string, labels map[string]string) {
	if len(labels) == 0 {
		return
	}
	output.Header("%s", title)
	for _, key := range slices.Sorted(maps.Keys(labels)) {
		output.KeyValue(key, labels[key])
	}
}
