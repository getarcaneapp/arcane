package swarm

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	mobySwarm "github.com/moby/moby/api/types/swarm"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type nodeAction struct {
	body   any
	name   string
	short  string
	prompt string
	done   string
}

var (
	nodeRef = cmdutil.ResourceRef[types.SwarmNode, types.SwarmNode]{
		EnvironmentScoped: true,
		Singular:          "node",
		Plural:            "nodes",
		IDHint:            "the node ID",
		ListCmd:           "arcane-cli swarm nodes list",
		ListPath:          clitypes.SwarmNodes,
		Matches: func(node types.SwarmNode, identifierLower, original string) bool {
			return strings.EqualFold(node.Hostname, original) || len(identifierLower) >= 4 && strings.HasPrefix(node.ID, identifierLower)
		},
		Exact: func(node types.SwarmNode, identifierLower, _ string) bool {
			return strings.ToLower(node.Hostname) == identifierLower || node.ID == identifierLower
		},
		Label: func(node types.SwarmNode) string {
			return fmt.Sprintf("%s (%s)", node.Hostname, node.ID[:min(len(node.ID), 12)])
		},
		Promote:      func(node types.SwarmNode) *types.SwarmNode { return &node },
		IdentifierOf: func(node types.SwarmNode) string { return node.ID },
	}

	nodeAgentStates = map[types.NodeAgentState]string{
		types.NodeAgentStateNone:       "none",
		types.NodeAgentStatePending:    "waiting for agent",
		types.NodeAgentStateOffline:    "offline",
		types.NodeAgentStateConnected:  "connected",
		types.NodeAgentStateMismatched: "on another node",
		types.NodeAgentStateAmbiguous:  "several agents",
	}
)

func newNodesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "nodes",
		Aliases: []string{"node"},
		Short:   "Manage swarm nodes",
	}
	cmd.AddCommand(
		newListCmd(listSpec[types.SwarmNode]{
			use:      "list",
			short:    "List swarm nodes",
			resource: "nodes",
			endpoint: agentEndpoint(clitypes.SwarmNodes),
			sorts:    []string{"hostname", "role", "status", "availability", "engineVersion", "created", "updated"},
			headers:  []string{"ID", "HOSTNAME", "ROLE", "STATUS", "AVAILABILITY", "ENGINE", "ARCANE AGENT"},
			row: func(node types.SwarmNode) []string {
				return []string{
					node.ID[:min(len(node.ID), 12)],
					node.Hostname,
					nodeRole(node),
					node.Status,
					node.Availability,
					node.EngineVersion,
					nodeAgent(node.Agent),
				}
			},
		}),
		newNodeGetCmd(),
		newNodeUpdateCmd(),
		newNodeDeleteCmd(),
		newListCmd(listSpec[types.SwarmTaskSummary]{
			use:      "tasks <node>",
			short:    "List the tasks on a node",
			resource: "tasks",
			sorts:    taskSorts,
			headers:  taskHeaders,
			row:      taskRow,
			endpoint: func(cmd *cobra.Command, args []string) (*client.Client, string, error) {
				c, node, err := resolve(cmd, nodeRef, args[0])
				if err != nil {
					return nil, "", err
				}
				return c, clitypes.SwarmNodeTasks(c.EnvID(), node.ID), nil
			},
		}),
		newNodeAgentsCmd(),
	)
	for _, action := range []nodeAction{
		{
			name:  "promote",
			short: "Make a node a manager",
			done:  "%s is now a manager",
		},
		{
			name:   "demote",
			short:  "Make a manager a worker",
			prompt: "Demote %s to a worker? The swarm loses a manager, so it survives fewer manager failures.",
			done:   "%s is now a worker",
		},
		{
			name:   "drain",
			short:  "Move all tasks off a node and give it no new ones",
			prompt: "Drain %s? Its tasks stop and move to other nodes.",
			done:   "%[1]s is drained. Undo with `arcane-cli swarm nodes activate %[1]s`",
			body:   map[string]any{"availability": mobySwarm.NodeAvailabilityDrain},
		},
		{
			name:  "pause",
			short: "Give a node no new tasks and keep the running ones",
			done:  "%s takes no new tasks",
			body:  map[string]any{"availability": mobySwarm.NodeAvailabilityPause},
		},
		{
			name:  "activate",
			short: "Let a node take tasks again",
			done:  "%s takes tasks again",
			body:  map[string]any{"availability": mobySwarm.NodeAvailabilityActive},
		},
	} {
		cmd.AddCommand(newNodeActionCmd(action))
	}
	return cmd
}

func newNodeActionCmd(action nodeAction) *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          action.name + " <node>",
		Short:        action.short,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, node, err := resolve(cmd, nodeRef, args[0])
			if err != nil {
				return err
			}
			if action.prompt != "" {
				confirmed, confirmErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: fmt.Sprintf(action.prompt, node.Hostname), Force: force})
				if confirmErr != nil || !confirmed {
					return confirmErr
				}
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         kit.Ternary(action.body == nil, http.MethodPost, http.MethodPatch),
				Path:           kit.Ternary(action.body == nil, clitypes.SwarmNodeAction(c.EnvID(), node.ID, action.name), clitypes.SwarmNode(c.EnvID(), node.ID)),
				Body:           action.body,
				FailureMessage: fmt.Sprintf("failed to %s node %s", action.name, node.Hostname),
				Render: func(types.MessageResponse) error {
					output.Success(action.done, node.Hostname)
					return nil
				},
			})
		},
	}
	if action.prompt != "" {
		cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")
	}
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func nodeRole(node types.SwarmNode) string {
	if node.ManagerStatus == "leader" {
		return "manager (leader)"
	}
	return node.Role
}

func nodeAgent(status types.NodeAgentStatus) string {
	state := cmp.Or(nodeAgentStates[status.State], string(status.State))
	if status.State == types.NodeAgentStateNone && len(status.Candidates) == 1 {
		return status.Candidates[0].EnvironmentName + " (not attached)"
	}
	if name := kit.FromPtr(status.EnvironmentName); name != "" {
		return fmt.Sprintf("%s (%s)", name, state)
	}
	return state
}

func newNodeGetCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "get <node>",
		Aliases:      []string{"inspect"},
		Short:        "Show node details",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, found, err := resolve(cmd, nodeRef, args[0])
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.SwarmNode]{
				Method:         http.MethodGet,
				Path:           clitypes.SwarmNode(c.EnvID(), found.ID),
				FailureMessage: "failed to read node " + found.Hostname,
				Render: func(node types.SwarmNode) error {
					output.Header("Node Details")
					printFields(
						[2]string{"ID", node.ID},
						[2]string{"Hostname", node.Hostname},
						[2]string{"Name", node.Name},
						[2]string{"Role", nodeRole(node)},
						[2]string{"Status", output.TintStatus(node.Status)},
						[2]string{"Availability", node.Availability},
						[2]string{"Address", node.Address},
						[2]string{"Manager Address", node.ManagerAddress},
						[2]string{"Reachability", node.Reachability},
						[2]string{"Engine", node.EngineVersion},
						[2]string{"Platform", node.Platform},
						[2]string{"Joined", node.CreatedAt.Format(time.RFC3339)},
						[2]string{"Updated", node.UpdatedAt.Format(time.RFC3339)},
						[2]string{"Arcane Agent", nodeAgent(node.Agent)},
						[2]string{"Agent ID", kit.FromPtr(node.Agent.EnvironmentID)},
						[2]string{"Agent Reports Node", kit.FromPtr(node.Agent.ReportedHostname)},
					)
					for _, candidate := range node.Agent.Candidates {
						output.KeyValue("Can Attach", fmt.Sprintf("%s (%s)", candidate.EnvironmentName, candidate.EnvironmentID))
					}
					printLabels("Labels", node.Labels)
					printLabels("Engine Labels", node.SystemLabels)
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newNodeUpdateCmd() *cobra.Command {
	var opts struct {
		name   string
		labels labelOptions
	}
	cmd := &cobra.Command{
		Use:          "update <node>",
		Short:        "Change the labels or name of a node",
		Long:         "Change the labels or name of a node. Use promote, demote, drain, pause and activate for its role and availability.",
		Example:      "  arcane-cli swarm nodes update web-1 --label zone=east --label-rm old",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, node, err := resolve(cmd, nodeRef, args[0])
			if err != nil {
				return err
			}
			body := map[string]any{"version": node.Version}
			if cmd.Flags().Changed("name") {
				body["name"] = opts.name
			}
			if cmd.Flags().Changed("label") || cmd.Flags().Changed("label-rm") {
				body["labels"] = opts.labels.apply(node.Labels)
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPatch,
				Path:           clitypes.SwarmNode(c.EnvID(), node.ID),
				Body:           body,
				FailureMessage: "failed to update node " + node.Hostname,
				Render: func(types.MessageResponse) error {
					output.Success("Node %s updated", node.Hostname)
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.name, "name", "", "Name stored with the node, next to its hostname")
	addLabelFlags(cmd, &opts.labels)
	cmd.MarkFlagsOneRequired("name", "label", "label-rm")
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newNodeDeleteCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          "delete <node>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Remove a node from the swarm",
		Long:         "Remove a node from the swarm. Docker only removes a node that left the swarm or is down, unless you pass --force. Demote a manager first.",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, node, err := resolve(cmd, nodeRef, args[0])
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          force,
				Prompt:         fmt.Sprintf("Remove node %s from the swarm? Its tasks move to other nodes, and it needs a join token to come back.", node.Hostname),
				Path:           cmdutil.AppendQuery(clitypes.SwarmNode(c.EnvID(), node.ID), url.Values{"force": {strconv.FormatBool(force)}}),
				FailureMessage: "failed to remove node " + node.Hostname,
				SuccessMessage: fmt.Sprintf("Node %s removed", node.Hostname),
			})
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt and remove the node even if it is still running")
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newNodeAgentsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "agents",
		Aliases: []string{"agent"},
		Short:   "Connect swarm nodes to Arcane agents",
	}
	cmd.AddCommand(
		newNodeAgentDeployCmd(),
		newNodeAgentAttachCmd(),
		newNodeAgentDetachCmd(),
		newNodeAgentDeleteCmd(),
		newNodeAgentReconcileCmd(),
	)
	return cmd
}

func newNodeAgentDeployCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          "deploy <node>",
		Short:        "Show the commands that start an Arcane agent on a node",
		Long:         "Register an Arcane agent for a node and show the commands that start it. Run one of them on that node. The enrollment token is shown only once.",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, node, err := resolve(cmd, nodeRef, args[0])
			if err != nil {
				return err
			}
			if kit.FromPtr(node.Agent.BindingKind) == types.NodeAgentBindingKindLocal {
				return fmt.Errorf("node %s already runs %s", node.Hostname, kit.FromPtr(node.Agent.EnvironmentName))
			}
			if node.Agent.BindingKind != nil {
				confirmed, confirmErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
					Label: fmt.Sprintf("Create a new enrollment token for %s? An unused token stops working, and the agent that is connected now is replaced when the new one enrolls.", node.Hostname),
					Force: force,
				})
				if confirmErr != nil || !confirmed {
					return confirmErr
				}
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.DeploymentSnippet]{
				Method:         http.MethodPost,
				Path:           clitypes.SwarmNodeAgentDeployment(c.EnvID(), node.ID),
				FailureMessage: "failed to register an agent for node " + node.Hostname,
				Render: func(snippet types.DeploymentSnippet) error {
					output.Success("Agent registered for node %s. Run one of these on that node:", node.Hostname)
					output.Header("Docker")
					dockerErr := output.PrintText(strings.TrimSpace(snippet.DockerRun) + "\n")
					output.Header("Docker Compose")
					composeErr := output.PrintText(strings.TrimSpace(snippet.DockerCompose) + "\n")
					output.Header("Interactive installer")
					installErr := output.PrintText(snippet.InstallCommand + "\n")
					output.Info("The enrollment token in these commands is shown only once.")
					return errors.Join(dockerErr, composeErr, installErr)
				},
			})
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newNodeAgentAttachCmd() *cobra.Command {
	var opts struct {
		rebind bool
		force  bool
	}
	cmd := &cobra.Command{
		Use:   "attach <node> [agent-id|name]",
		Short: "Attach an agent that already runs on a node",
		Long: "Attach an agent that already runs on a node, so Arcane shows them together. " +
			"Leave out the agent when only one agent runs there. A hidden registration from an older Arcane version is replaced.",
		Args:         cobra.RangeArgs(1, 2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, node, err := resolve(cmd, nodeRef, args[0])
			if err != nil {
				return err
			}
			agentID, name, err := attachTarget(cmd, c, node, args[1:])
			if err != nil {
				return err
			}
			replaces := kit.FromPtr(node.Agent.BindingKind) == types.NodeAgentBindingKindDedicated
			if replaces {
				confirmed, confirmErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
					Label: fmt.Sprintf("Replace the agent registered for %s with %s? The old registration and its API key are deleted.", node.Hostname, name),
					Force: opts.force,
				})
				if confirmErr != nil || !confirmed {
					return confirmErr
				}
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.SwarmNode]{
				Method: http.MethodPut,
				Path:   clitypes.SwarmNodeAgentBinding(c.EnvID(), node.ID),
				Body: types.NodeAgentBindingRequest{
					EnvironmentID:     agentID,
					Rebind:            opts.rebind || replaces,
					ReplaceDeployment: replaces,
				},
				FailureMessage: fmt.Sprintf("failed to attach %s to node %s", name, node.Hostname),
				Render: func(types.SwarmNode) error {
					output.Success("%s attached to node %s", name, node.Hostname)
					return nil
				},
			})
		},
	}
	cmd.Flags().BoolVar(&opts.rebind, "rebind", false, "Move the agent or the node if either is already attached elsewhere")
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func attachTarget(cmd *cobra.Command, c *client.Client, node *types.SwarmNode, args []string) (string, string, error) {
	candidates := node.Agent.Candidates
	if len(args) == 0 {
		if len(candidates) != 1 {
			return "", "", fmt.Errorf("%d unattached agents run on node %s; name the agent to attach", len(candidates), node.Hostname)
		}
		return candidates[0].EnvironmentID, candidates[0].EnvironmentName, nil
	}
	agents, err := c.GetJSON[[]types.Environment](cmd.Context(), clitypes.Environments()+"?limit=-1")
	if err != nil {
		return "", "", fmt.Errorf("failed to list agents: %w", err)
	}
	matches := slices.DeleteFunc(agents.Data, func(agent types.Environment) bool {
		return agent.ID != args[0] && !strings.EqualFold(agent.Name, args[0])
	})
	if len(matches) == 0 {
		return "", "", fmt.Errorf("agent %q not found; run `arcane-cli agents list`", args[0])
	}
	if len(matches) > 1 {
		return "", "", fmt.Errorf("%d agents are named %q; use the agent ID", len(matches), args[0])
	}
	return matches[0].ID, matches[0].Name, nil
}

func newNodeAgentDetachCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          "detach <node>",
		Short:        "Detach the agent from a node and keep the agent",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, node, err := resolve(cmd, nodeRef, args[0])
			if err != nil {
				return err
			}
			if kit.FromPtr(node.Agent.BindingKind) != types.NodeAgentBindingKindEnvironment {
				return fmt.Errorf("node %s has no attached agent to detach", node.Hostname)
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          force,
				Prompt:         fmt.Sprintf("Detach %s from node %s? The agent keeps running and stays in Arcane.", kit.FromPtr(node.Agent.EnvironmentName), node.Hostname),
				Path:           clitypes.SwarmNodeAgentBinding(c.EnvID(), node.ID),
				FailureMessage: "failed to detach the agent from node " + node.Hostname,
				SuccessMessage: fmt.Sprintf("%s detached from node %s", kit.FromPtr(node.Agent.EnvironmentName), node.Hostname),
			})
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newNodeAgentDeleteCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          "delete <node>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete the hidden agent registration of a node",
		Long:         "Delete the hidden agent registration that older Arcane versions created for a node. Delete a regular agent with `arcane-cli agents delete`.",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, node, err := resolve(cmd, nodeRef, args[0])
			if err != nil {
				return err
			}
			if kit.FromPtr(node.Agent.BindingKind) != types.NodeAgentBindingKindDedicated {
				return fmt.Errorf("node %s has no hidden agent registration; delete a regular agent with `arcane-cli agents delete <id>`", node.Hostname)
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          force,
				Prompt:         fmt.Sprintf("Delete the hidden agent registration of node %s? Its API key goes too, so a running agent loses its connection. The agent container stays.", node.Hostname),
				Path:           clitypes.SwarmNodeAgentDeployment(c.EnvID(), node.ID),
				FailureMessage: "failed to delete the agent of node " + node.Hostname,
				SuccessMessage: "Agent registration of node " + node.Hostname + " deleted",
			})
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newNodeAgentReconcileCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "reconcile",
		Short:        "Attach every agent that matches exactly one node",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.NodeAgentReconcileResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.SwarmNodeAgentsReconcile(c.EnvID()),
				Body:           types.NodeAgentReconcileRequest{},
				FailureMessage: "failed to match agents to nodes",
				Render: func(response types.NodeAgentReconcileResponse) error {
					nodes, nodesErr := c.GetJSON[[]types.SwarmNode](cmd.Context(), clitypes.SwarmNodes(c.EnvID())+"?limit=-1")
					if nodesErr != nil {
						return fmt.Errorf("failed to list nodes: %w", nodesErr)
					}
					rows := make([][]string, len(nodes.Data))
					for i, node := range nodes.Data {
						rows[i] = []string{node.ID[:min(len(node.ID), 12)], node.Hostname, nodeAgent(node.Agent)}
					}
					output.Success("Checked %s", output.Count(len(response.Results), "nodes"))
					return cmdutil.PrintTable(cmd, []string{"ID", "HOSTNAME", "ARCANE AGENT"}, rows)
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}
