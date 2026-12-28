package swarm

import (
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	mobySwarm "github.com/moby/moby/api/types/swarm"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/internal/runtime"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	addressOptions struct {
		listen       string
		advertise    string
		dataPath     string
		availability mobySwarm.NodeAvailability
	}

	swarmUpdate struct {
		failure   string
		success   string
		hint      string
		spec      mobySwarm.Spec
		rotateKey bool
	}
)

func addAddressFlags(cmd *cobra.Command, opts *addressOptions) {
	cmd.Flags().StringVar(&opts.listen, "listen-addr", "", "Address or interface other managers connect to (default 0.0.0.0:2377)")
	cmd.Flags().StringVar(&opts.advertise, "advertise-addr", "", "Address or interface other nodes use to reach this one (default: detected by Docker)")
	cmd.Flags().StringVar(&opts.dataPath, "data-path-addr", "", "Address or interface for traffic between containers (default: the advertised address)")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.availability, "availability", "", "", "Whether the node takes tasks",
		mobySwarm.NodeAvailabilityActive, mobySwarm.NodeAvailabilityPause, mobySwarm.NodeAvailabilityDrain)
}

func newStatusCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "status",
		Short:        "Show which agents are in a swarm",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			app, _ := runtime.From(cmd.Context())
			if !app.AllEnvironments() {
				return cmdutil.Run(cmd, c, cmdutil.Spec[types.SwarmRuntimeStatus]{
					Method:         http.MethodGet,
					Path:           clitypes.SwarmStatus(c.EnvID()),
					FailureMessage: "failed to read swarm status",
					Render: func(status types.SwarmRuntimeStatus) error {
						output.Header("Swarm Status")
						printFields(
							[2]string{"Agent", agentName(cmd, c.EnvID())},
							[2]string{"Role", swarmRole(status)},
							[2]string{"Node ID", status.ManagerNodeID},
							[2]string{"Swarm ID", status.ClusterID},
						)
						return nil
					},
				})
			}
			statuses, err := agentStatuses(cmd)
			if err != nil {
				return err
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return errors.Join(cmdutil.PrintJSON(statuses), agentFailures(statuses.FailedEnvironments))
			}
			rows := make([][]string, 0, len(statuses.Environments))
			for _, agent := range statuses.Environments {
				rows = append(rows, []string{
					agentName(cmd, agent.Environment.ID),
					swarmRole(agent.Data),
					agent.Data.ManagerNodeID[:min(len(agent.Data.ManagerNodeID), 12)],
					agent.Data.ClusterID[:min(len(agent.Data.ClusterID), 12)],
				})
			}
			agents, err := app.Agents(cmd.Context())
			if err != nil {
				return err
			}
			for _, agent := range agents {
				if agent.Enabled && agent.Status == "pending" {
					rows = append(rows, []string{agent.Name, "never connected", "", ""})
				}
			}
			return errors.Join(
				cmdutil.PrintTable(cmd, []string{"AGENT", "ROLE", "NODE ID", "SWARM ID"}, rows, cmdutil.TableSummary{Resource: "agents"}),
				agentFailures(statuses.FailedEnvironments),
			)
		},
	}
	cmdutil.SetScope(cmdutil.ScopeGlobal, cmd)
	return cmd
}

func swarmRole(status types.SwarmRuntimeStatus) string {
	switch {
	case status.Locked:
		return "locked"
	case !status.Enabled:
		return "no active swarm"
	case status.ManagerNodeID != "":
		return "manager"
	default:
		return "worker"
	}
}

func newInfoCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "info",
		Aliases:      []string{"get"},
		Short:        "Show the swarm and its settings",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.SwarmInfo]{
				Method:         http.MethodGet,
				Path:           clitypes.SwarmInfo(c.EnvID()),
				FailureMessage: "failed to read the swarm",
				Render: func(info types.SwarmInfo) error {
					spec := info.Spec
					history := "Docker default"
					if limit := spec.Orchestration.TaskHistoryRetentionLimit; limit != nil {
						history = strconv.FormatInt(*limit, 10) + " per replica"
					}
					output.Header("Swarm Details")
					printFields(
						[2]string{"ID", info.ID},
						[2]string{"Name", spec.Name},
						[2]string{"Created", info.CreatedAt.Format(time.RFC3339)},
						[2]string{"Updated", info.UpdatedAt.Format(time.RFC3339)},
						[2]string{"Manager Autolock", kit.Ternary(spec.EncryptionConfig.AutoLockManagers, "On", "Off")},
						[2]string{"Task History", history},
						[2]string{"Node Heartbeat", spec.Dispatcher.HeartbeatPeriod.String()},
						[2]string{"Certificate Expiry", strconv.FormatFloat(spec.CAConfig.NodeCertExpiry.Hours()/24, 'f', -1, 64) + " days"},
						[2]string{"Snapshot Interval", strconv.FormatUint(spec.Raft.SnapshotInterval, 10) + " log entries"},
						[2]string{"Root CA Rotation", kit.Ternary(info.RootRotationInProgress, "In progress", "")},
					)
					printLabels("Labels", spec.Labels)
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func newInitCmd() *cobra.Command {
	var opts struct {
		addresses addressOptions
		file      string
		pools     []string
		dataPort  uint32
		subnet    uint32
		autolock  bool
		forceNew  bool
	}
	cmd := &cobra.Command{
		Use:          "init",
		Short:        "Start a new swarm on an agent",
		Example:      "  arcane-cli swarm init --agent 0 --advertise-addr 192.168.1.10",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			var spec mobySwarm.Spec
			if opts.file != "" {
				data, readErr := cmdutil.ReadInput(cmd, opts.file, "swarm settings")
				if readErr != nil {
					return readErr
				}
				if spec, err = decodeSpec[mobySwarm.Spec](data, "swarm settings"); err != nil {
					return err
				}
			}
			if cmd.Flags().Changed("autolock") {
				spec.EncryptionConfig.AutoLockManagers = opts.autolock
			}
			encoded, err := json.Marshal(spec, jsonv1.FormatDurationAsNano(true))
			if err != nil {
				return fmt.Errorf("failed to encode swarm settings: %w", err)
			}
			body := types.SwarmInitRequest{
				ListenAddr:       opts.addresses.listen,
				AdvertiseAddr:    opts.addresses.advertise,
				DataPathAddr:     opts.addresses.dataPath,
				DataPathPort:     opts.dataPort,
				DefaultAddrPool:  opts.pools,
				SubnetSize:       opts.subnet,
				Availability:     opts.addresses.availability,
				ForceNewCluster:  opts.forceNew,
				AutoLockManagers: spec.EncryptionConfig.AutoLockManagers,
				Spec:             encoded,
			}
			name := agentName(cmd, c.EnvID())
			if opts.forceNew {
				kept := "Services, configs and secrets are kept as " + name + " last saw them, unless autolock is on: then they are lost."
				info, infoErr := c.GetJSON[jsontext.Value](cmd.Context(), clitypes.SwarmInfo(c.EnvID()))
				if infoErr == nil {
					current, decodeErr := decodeSpec[mobySwarm.Spec](info.Data, "swarm settings")
					if decodeErr != nil {
						return decodeErr
					}
					if current.EncryptionConfig.AutoLockManagers {
						return errors.New("autolock is on, and Docker loses all swarm data when it recovers such a swarm; turn it off first with `arcane-cli swarm update --autolock=false`")
					}
					kept = "Services, configs and secrets are kept as " + name + " last saw them."
				}
				confirmed, confirmErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
					Label: fmt.Sprintf("Start a new swarm from %s? Every other manager is dropped from the swarm and has to join again. %s", name, kept),
				})
				if confirmErr != nil || !confirmed {
					return confirmErr
				}
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.SwarmInitResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.SwarmInit(c.EnvID()),
				Body:           body,
				FailureMessage: "failed to start the swarm",
				Render: func(started types.SwarmInitResponse) error {
					output.Success("Swarm started with %s as its first manager", name)
					output.KeyValue("Node ID", started.NodeID)
					if body.AutoLockManagers {
						output.Info("Save the unlock key now. A restarted manager needs it: arcane-cli swarm key get")
					}
					return nil
				},
			})
		},
	}
	addAddressFlags(cmd, &opts.addresses)
	cmd.Flags().Uint32Var(&opts.dataPort, "data-path-port", 0, "UDP port for traffic between containers (default 4789)")
	cmd.Flags().StringSliceVar(&opts.pools, "default-addr-pool", nil, "Address range for overlay networks, such as 10.20.0.0/16")
	cmd.Flags().Uint32Var(&opts.subnet, "default-addr-pool-mask-length", 0, "Subnet size taken from each address range (default 24)")
	cmd.Flags().BoolVar(&opts.autolock, "autolock", false, "Keep restarted managers locked until they get the unlock key")
	cmd.Flags().BoolVar(&opts.forceNew, "force-new-cluster", false, "Recover a swarm that lost its quorum, with this agent as the only manager")
	cmd.Flags().StringVarP(&opts.file, "file", "f", "", "Path to a JSON file with swarm settings (- for stdin)")
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func newJoinCmd() *cobra.Command {
	var opts struct {
		token     string
		addresses addressOptions
	}
	cmd := &cobra.Command{
		Use:   "join <manager-address>...",
		Short: "Join an agent to a swarm with a join token",
		Long: "Join an agent to a swarm with a join token. The token decides whether it becomes a worker or a manager. " +
			"Without --token, the token is read from a hidden prompt or one line of stdin. " +
			"When Arcane already manages the swarm, `arcane-cli swarm agents join` needs no token.",
		Example:      "  arcane-cli swarm join 192.168.1.10:2377 --agent <id>\n  arcane-cli swarm join 192.168.1.10:2377 --agent <id> < token.txt",
		Args:         cobra.MinimumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			if opts.token == "" {
				if opts.token, err = output.Secret(cmd.Context(), cmd.InOrStdin(), cmd.ErrOrStderr(), "Join token", "token"); err != nil {
					return fmt.Errorf("failed to read the join token: %w", err)
				}
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method: http.MethodPost,
				Path:   clitypes.SwarmJoin(c.EnvID()),
				Body: types.SwarmJoinRequest{
					ListenAddr:    opts.addresses.listen,
					AdvertiseAddr: opts.addresses.advertise,
					DataPathAddr:  opts.addresses.dataPath,
					Availability:  opts.addresses.availability,
					JoinToken:     opts.token,
					RemoteAddrs:   args,
				},
				FailureMessage: "failed to join the swarm",
				Render: func(types.MessageResponse) error {
					output.Success("%s joined the swarm", agentName(cmd, c.EnvID()))
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.token, "token", "", "Worker or manager join token (default: ask for it)")
	addAddressFlags(cmd, &opts.addresses)
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func newLeaveCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          "leave",
		Short:        "Take an agent out of its swarm",
		Long:         "Take an agent out of its swarm. A manager only leaves with --force, and --force still asks for confirmation.",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			name := agentName(cmd, c.EnvID())
			prompt, err := leavePrompt(cmd, c, name, force)
			if err != nil {
				return err
			}
			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: prompt})
			if err != nil || !confirmed {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.SwarmLeave(c.EnvID()),
				Body:           types.SwarmLeaveRequest{Force: force},
				FailureMessage: "failed to leave the swarm",
				Render: func(types.MessageResponse) error {
					output.Success("%s left the swarm", name)
					return nil
				},
			})
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "Leave even if the agent is a manager")
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func leavePrompt(cmd *cobra.Command, c *client.Client, name string, force bool) (string, error) {
	status, err := c.GetJSON[types.SwarmRuntimeStatus](cmd.Context(), clitypes.SwarmStatus(c.EnvID()))
	if err != nil {
		return "", fmt.Errorf("failed to read swarm status: %w", err)
	}
	if status.Data.Locked {
		if !force {
			return "", fmt.Errorf("the swarm on %s is locked; unlock it first with `arcane-cli swarm unlock --agent %s`, or pass --force to leave without unlocking", name, c.EnvID())
		}
		return fmt.Sprintf("Take %s out of its locked swarm? Arcane can't check whether other managers remain. "+
			"If %s is the last manager, the swarm and all its services, configs and secrets are lost for good.", name, name), nil
	}
	if !status.Data.Enabled {
		return "", fmt.Errorf("%s is not in a running swarm", name)
	}
	if status.Data.ManagerNodeID == "" {
		return fmt.Sprintf("Take %s out of the swarm? Its swarm tasks stop and move to other nodes.", name), nil
	}
	if !force {
		return "", fmt.Errorf("%s is a swarm manager; demote it first with `arcane-cli swarm nodes demote`, or pass --force", name)
	}
	nodes, err := c.GetJSON[[]types.SwarmNode](cmd.Context(), clitypes.SwarmNodes(c.EnvID())+"?limit=-1")
	if err != nil {
		output.Warning("Could not count the other managers: %v", err)
		return fmt.Sprintf("Take manager %s out of the swarm? If it is the last manager, the swarm and all its services, configs and secrets are lost for good.", name), nil
	}
	managers, reachable := 0, 0
	for _, node := range nodes.Data {
		if node.Role != string(mobySwarm.NodeRoleManager) {
			continue
		}
		managers++
		if node.ID != status.Data.ManagerNodeID && node.Reachability == string(mobySwarm.ReachabilityReachable) {
			reachable++
		}
	}
	switch {
	case managers <= 1:
		return fmt.Sprintf("Destroy the swarm? %s is its last manager. All services, stacks, configs, secrets and join tokens are lost for good, and the other nodes are left without a swarm.", name), nil
	case reachable <= managers/2:
		return fmt.Sprintf("Take manager %s out of the swarm? Only %d of %d managers would remain, too few to agree. "+
			"Services keep running, but nobody can change the swarm until it is recovered with `arcane-cli swarm init --force-new-cluster`.", name, reachable, managers), nil
	default:
		return fmt.Sprintf("Take manager %s out of the swarm? Its swarm tasks move to other nodes and %d managers remain.", name, reachable), nil
	}
}

func newUnlockCmd() *cobra.Command {
	var key string
	cmd := &cobra.Command{
		Use:          "unlock",
		Short:        "Unlock a restarted swarm manager",
		Long:         "Unlock a restarted swarm manager. Without --key, the unlock key is read from a hidden prompt or one line of stdin.",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			if key == "" {
				if key, err = output.Secret(cmd.Context(), cmd.InOrStdin(), cmd.ErrOrStderr(), "Unlock key", "key"); err != nil {
					return fmt.Errorf("failed to read the unlock key: %w", err)
				}
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.SwarmUnlock(c.EnvID()),
				Body:           types.SwarmUnlockRequest{Key: key},
				FailureMessage: "failed to unlock the swarm",
				Render: func(types.MessageResponse) error {
					output.Success("Swarm unlocked on %s", agentName(cmd, c.EnvID()))
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&key, "key", "", "Unlock key (default: ask for it)")
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func newUpdateCmd() *cobra.Command {
	var opts struct {
		file        string
		labels      labelOptions
		taskHistory int64
		snapshot    uint64
		heartbeat   time.Duration
		certExpiry  time.Duration
		autolock    bool
	}
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Change the settings of the swarm",
		Long: "Change the settings of the swarm. --file replaces all settings and accepts the output of `arcane-cli swarm info --json`. " +
			"The other flags change one setting each and are applied last.",
		Example:      "  arcane-cli swarm update --autolock\n  arcane-cli swarm update --task-history 3 --cert-expiry 720h",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			var data []byte
			if opts.file != "" {
				data, err = cmdutil.ReadInput(cmd, opts.file, "swarm settings")
			} else {
				data, err = currentSettings(cmd, c)
			}
			if err != nil {
				return err
			}
			spec, err := decodeSpec[mobySwarm.Spec](data, "swarm settings")
			if err != nil {
				return err
			}
			flags := cmd.Flags()
			spec.Labels = opts.labels.apply(spec.Labels)
			if flags.Changed("autolock") {
				spec.EncryptionConfig.AutoLockManagers = opts.autolock
			}
			if flags.Changed("task-history") {
				spec.Orchestration.TaskHistoryRetentionLimit = &opts.taskHistory
			}
			if flags.Changed("snapshot-interval") {
				spec.Raft.SnapshotInterval = opts.snapshot
			}
			if flags.Changed("heartbeat") {
				spec.Dispatcher.HeartbeatPeriod = opts.heartbeat
			}
			if flags.Changed("cert-expiry") {
				spec.CAConfig.NodeCertExpiry = opts.certExpiry
			}
			return updateSwarm(cmd, c, swarmUpdate{
				spec:    spec,
				failure: "failed to update the swarm",
				success: "Swarm settings updated",
				hint:    kit.Ternary(flags.Changed("autolock") && opts.autolock, "Save the unlock key now. A restarted manager needs it: arcane-cli swarm key get", ""),
			})
		},
	}
	cmd.Flags().StringVarP(&opts.file, "file", "f", "", "Path to a JSON file with all swarm settings (- for stdin)")
	cmd.Flags().BoolVar(&opts.autolock, "autolock", false, "Keep restarted managers locked until they get the unlock key")
	cmd.Flags().Int64Var(&opts.taskHistory, "task-history", 0, "Number of old tasks to keep per replica")
	cmd.Flags().DurationVar(&opts.certExpiry, "cert-expiry", 0, "How long node certificates are valid, at least 1h")
	cmd.Flags().DurationVar(&opts.heartbeat, "heartbeat", 0, "How often nodes report to the managers, such as 5s")
	cmd.Flags().Uint64Var(&opts.snapshot, "snapshot-interval", 0, "Number of log entries between snapshots")
	addLabelFlags(cmd, &opts.labels)
	cmd.MarkFlagsOneRequired("file", "autolock", "task-history", "cert-expiry", "heartbeat", "snapshot-interval", "label", "label-rm")
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func currentSettings(cmd *cobra.Command, c *client.Client) ([]byte, error) {
	info, err := c.GetJSON[jsontext.Value](cmd.Context(), clitypes.SwarmInfo(c.EnvID()))
	if err != nil {
		return nil, fmt.Errorf("failed to read the swarm: %w", err)
	}
	return info.Data, nil
}

func updateSwarm(cmd *cobra.Command, c *client.Client, update swarmUpdate) error {
	spec, err := json.Marshal(update.spec, jsonv1.FormatDurationAsNano(true))
	if err != nil {
		return fmt.Errorf("failed to encode swarm settings: %w", err)
	}
	return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
		Method: http.MethodPut,
		Path:   clitypes.SwarmSpec(c.EnvID()),
		Body: types.SwarmUpdateRequest{
			Spec:                   spec,
			RotateManagerUnlockKey: update.rotateKey,
		},
		FailureMessage: update.failure,
		Render: func(types.MessageResponse) error {
			output.Success("%s", update.success)
			if update.hint != "" {
				output.Info("%s", update.hint)
			}
			return nil
		},
	})
}

func newTokensCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "tokens",
		Aliases: []string{"token"},
		Short:   "Show and replace the swarm join tokens",
	}
	cmd.AddCommand(newTokensGetCmd(), newTokensRotateCmd())
	return cmd
}

func newTokensGetCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "get",
		Short:        "Show the worker and manager join tokens",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.SwarmJoinTokensResponse]{
				Method:         http.MethodGet,
				Path:           clitypes.SwarmJoinTokens(c.EnvID()),
				FailureMessage: "failed to read the join tokens",
				Render: func(tokens types.SwarmJoinTokensResponse) error {
					output.Header("Join Tokens")
					output.KeyValue("Worker", tokens.Worker)
					output.KeyValue("Manager", tokens.Manager)
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func newTokensRotateCmd() *cobra.Command {
	var opts struct {
		worker  bool
		manager bool
		force   bool
	}
	cmd := &cobra.Command{
		Use:          "rotate",
		Short:        "Replace the join tokens",
		Long:         "Replace the join tokens. Without --worker or --manager, both are replaced. Nodes that already joined are not affected.",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			which := "worker and manager join tokens"
			if opts.worker != opts.manager {
				which = kit.Ternary(opts.worker, "worker join token", "manager join token")
			}
			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: fmt.Sprintf("Replace the %s? The old one stops working at once, so any script that uses it fails.", which),
				Force: opts.force,
			})
			if err != nil || !confirmed {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method: http.MethodPost,
				Path:   clitypes.SwarmJoinTokensAction(c.EnvID(), "rotate"),
				Body: types.SwarmRotateJoinTokensRequest{
					RotateWorkerToken:  opts.worker,
					RotateManagerToken: opts.manager,
				},
				FailureMessage: "failed to replace the join tokens",
				Render: func(types.MessageResponse) error {
					output.Success("Replaced the %s", which)
					output.Info("Show the new tokens: arcane-cli swarm tokens get")
					return nil
				},
			})
		},
	}
	cmd.Flags().BoolVar(&opts.worker, "worker", false, "Replace the worker token")
	cmd.Flags().BoolVar(&opts.manager, "manager", false, "Replace the manager token")
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func newKeyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "key",
		Short: "Show and replace the key that unlocks restarted managers",
	}
	cmd.AddCommand(newKeyGetCmd(), newKeyRotateCmd())
	return cmd
}

func newKeyGetCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "get",
		Short:        "Show the unlock key",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.SwarmUnlockKeyResponse]{
				Method:         http.MethodGet,
				Path:           clitypes.SwarmUnlockKey(c.EnvID()),
				FailureMessage: "failed to read the unlock key",
				Render: func(key types.SwarmUnlockKeyResponse) error {
					if key.UnlockKey == "" {
						output.Info("This swarm has no unlock key because autolock is off. Turn it on with `arcane-cli swarm update --autolock`")
						return nil
					}
					output.KeyValue("Unlock Key", key.UnlockKey)
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func newKeyRotateCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          "rotate",
		Short:        "Replace the unlock key",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			data, err := currentSettings(cmd, c)
			if err != nil {
				return err
			}
			spec, err := decodeSpec[mobySwarm.Spec](data, "swarm settings")
			if err != nil {
				return err
			}
			if !spec.EncryptionConfig.AutoLockManagers {
				return errors.New("this swarm has no unlock key because autolock is off; turn it on with `arcane-cli swarm update --autolock`")
			}
			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: "Replace the unlock key? Keep the old key for a few minutes, because a manager that is offline now may still need it.",
				Force: force,
			})
			if err != nil || !confirmed {
				return err
			}
			return updateSwarm(cmd, c, swarmUpdate{
				spec:      spec,
				rotateKey: true,
				failure:   "failed to replace the unlock key",
				success:   "Unlock key replaced",
				hint:      "Save the new key now: arcane-cli swarm key get",
			})
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}
