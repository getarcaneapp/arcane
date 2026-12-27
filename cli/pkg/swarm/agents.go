package swarm

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var joinResults = map[types.SwarmJoinEnvironmentResultState]string{
	types.SwarmJoinEnvironmentResultJoined:           "joined",
	types.SwarmJoinEnvironmentResultAlreadyMember:    "already in the swarm",
	types.SwarmJoinEnvironmentResultJoinedUnverified: "joined, not confirmed",
	types.SwarmJoinEnvironmentResultFailed:           "failed",
}

func newAgentsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "agents",
		Aliases: []string{"agent"},
		Short:   "Add Arcane agents to the swarm without a join token",
	}
	cmd.AddCommand(newAgentsListCmd(), newAgentsJoinCmd())
	return cmd
}

func newAgentsListCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List agents that can join the swarm",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.SwarmJoinCandidate]{
				Method:         http.MethodGet,
				Path:           clitypes.SwarmJoinCandidates(c.EnvID()),
				FailureMessage: "failed to list agents that can join",
				Render: func(candidates []types.SwarmJoinCandidate) error {
					rows := make([][]string, len(candidates))
					for i, candidate := range candidates {
						rows[i] = []string{candidate.EnvironmentID, candidate.EnvironmentName, candidate.Status}
					}
					return cmdutil.PrintTable(cmd, []string{"ID", "NAME", "STATUS"}, rows, cmdutil.TableSummary{Resource: "agents"})
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func newAgentsJoinCmd() *cobra.Command {
	var opts struct {
		addresses addressOptions
		role      types.SwarmJoinEnvironmentRole
		managers  []string
	}
	cmd := &cobra.Command{
		Use:          "join <agent-id|name>...",
		Short:        "Add agents to the swarm as workers or managers",
		Long:         "Add agents to the swarm as workers or managers. Arcane passes the join token to each agent. The flags apply to every agent you name.",
		Example:      "  arcane-cli swarm agents join web-2 web-3\n  arcane-cli swarm agents join db-1 --role manager --advertise-addr 192.168.1.20",
		Args:         cobra.MinimumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 1 && opts.addresses.advertise != "" {
				return fmt.Errorf("--advertise-addr belongs to one agent, but you named %d", len(args))
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			candidates, err := c.GetJSON[[]types.SwarmJoinCandidate](cmd.Context(), clitypes.SwarmJoinCandidates(c.EnvID()))
			if err != nil {
				return fmt.Errorf("failed to list agents that can join: %w", err)
			}
			names := make(map[string]string, len(args))
			targets := make([]types.SwarmJoinEnvironmentTarget, len(args))
			for i, arg := range args {
				matches := slices.DeleteFunc(slices.Clone(candidates.Data), func(candidate types.SwarmJoinCandidate) bool {
					return candidate.EnvironmentID != arg && !strings.EqualFold(candidate.EnvironmentName, arg)
				})
				if len(matches) == 0 {
					return fmt.Errorf("agent %q cannot join this swarm; see `arcane-cli swarm agents list` for the agents that can. "+
						"If it was a node before, delete that node first with `arcane-cli swarm nodes delete`", arg)
				}
				if len(matches) > 1 {
					return fmt.Errorf("%d agents are named %q; use the agent ID", len(matches), arg)
				}
				names[matches[0].EnvironmentID] = matches[0].EnvironmentName
				targets[i] = types.SwarmJoinEnvironmentTarget{
					EnvironmentID: matches[0].EnvironmentID,
					Role:          opts.role,
					Availability:  opts.addresses.availability,
					ListenAddr:    opts.addresses.listen,
					AdvertiseAddr: opts.addresses.advertise,
					DataPathAddr:  opts.addresses.dataPath,
				}
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.SwarmJoinEnvironmentsResponse]{
				Method: http.MethodPost,
				Path:   clitypes.SwarmJoinAgents(c.EnvID()),
				Body: types.SwarmJoinEnvironmentsRequest{
					RemoteAddrs: opts.managers,
					Targets:     targets,
				},
				FailureMessage: "failed to add agents to the swarm",
				Render: func(response types.SwarmJoinEnvironmentsResponse) error {
					rows := make([][]string, len(response.Results))
					for i, result := range response.Results {
						nodeID := kit.FromPtr(result.NodeID)
						rows[i] = []string{
							names[result.EnvironmentID],
							joinResults[result.State],
							nodeID[:min(len(nodeID), 12)],
							kit.FromPtr(result.Error),
						}
					}
					return cmdutil.PrintTable(cmd, []string{"AGENT", "RESULT", "NODE ID", "ERROR"}, rows)
				},
				Check: func(response types.SwarmJoinEnvironmentsResponse) error {
					failed := 0
					for _, result := range response.Results {
						if result.State == types.SwarmJoinEnvironmentResultFailed {
							failed++
						}
					}
					if failed > 0 {
						return fmt.Errorf("%d of %d agents did not join the swarm", failed, len(response.Results))
					}
					return nil
				},
			})
		},
	}
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.role, "role", "", types.SwarmJoinEnvironmentRoleWorker, "Role in the swarm",
		types.SwarmJoinEnvironmentRoleWorker, types.SwarmJoinEnvironmentRoleManager)
	cmd.Flags().StringSliceVar(&opts.managers, "manager-addr", nil, "Manager address the agents connect to (default: the managers the swarm knows)")
	addAddressFlags(cmd, &opts.addresses)
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}
