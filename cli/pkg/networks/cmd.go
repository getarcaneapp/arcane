package networks

import (
	"cmp"
	"fmt"
	"maps"
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/internal/runtime"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/cli/v3/pkg/containers"
	"getarcane.dev/types/v3"
)

var networkRef = cmdutil.ResourceRef[types.NetworkInspect, types.NetworkSummary]{
	EnvironmentScoped: true,
	Singular:          "network",
	Plural:            "networks",
	IDHint:            "the network ID",
	ListCmd:           "arcane-cli networks list",
	GetPath:           clitypes.Network,
	IdentifierOf:      func(data types.NetworkInspect) string { return data.ID },
	ListPath:          clitypes.Networks,
	Matches: func(item types.NetworkSummary, identifierLower, original string) bool {
		return strings.Contains(strings.ToLower(item.ID), identifierLower) ||
			strings.Contains(strings.ToLower(item.Name), identifierLower) || strings.EqualFold(item.Name, original)
	},
	Label: func(match types.NetworkSummary) string {
		return fmt.Sprintf("%s (%s)", match.Name, match.ID[:min(len(match.ID), 12)])
	},
	Promote: func(match types.NetworkSummary) *types.NetworkInspect {
		return &types.NetworkInspect{
			ID:      match.ID,
			Name:    match.Name,
			Driver:  match.Driver,
			Scope:   match.Scope,
			Created: match.Created,
			Options: match.Options,
			Labels:  match.Labels,
		}
	},
}

func Command() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "networks",
		Aliases: []string{"network", "net", "n"},
		Short:   "Manage networks",
	}
	cmd.AddCommand(
		newListCmd(),
		newGetCmd(),
		newDeleteCmd(),
		newCountsCmd(),
		newPruneCmd(),
		newCreateCmd(),
		newConnectCmd(),
		newDisconnectCmd(),
		newTopologyCmd(),
	)
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newListCmd() *cobra.Command {
	var opts struct {
		cmdutil.SearchFlags
		label          string
		limitFlag      int
		startFlag      int
		allFlag        bool
		inUseOnlyFlag  bool
		unusedOnlyFlag bool
	}
	cmd := &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List networks",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			query := opts.Query()
			if opts.label != "" {
				query.Set("label", opts.label)
			}
			if opts.inUseOnlyFlag {
				query.Set("inUse", "true")
			}
			if opts.unusedOnlyFlag {
				query.Set("inUse", "false")
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.NetworkSummary]{
				Resource: "networks",
				Endpoint: clitypes.Networks(c.EnvID()),
				Params: cmdutil.ListParams{
					Resource:        "networks",
					Limit:           opts.limitFlag,
					FallbackDefault: 20,
					Start:           opts.startFlag,
					All:             opts.allFlag,
				},
				Query:   query,
				Headers: []string{"ID", "NAME", "DRIVER", "SCOPE", "SUBNET", "CREATED", "IN USE"},
				Row: func(net types.NetworkSummary) []string {
					subnets := make([]string, len(net.IPAM.Config))
					for i, config := range net.IPAM.Config {
						subnets[i] = config.Subnet
					}
					return []string{
						net.ID[:min(len(net.ID), 12)],
						net.Name,
						net.Driver,
						net.Scope,
						strings.Join(subnets, ", "),
						output.Time(net.Created),
						kit.Ternary(net.InUse || net.IsDefault, "Yes", "No"),
					}
				},
			})
		},
	}
	cmd.Flags().IntVarP(&opts.limitFlag, "limit", "n", 20, "Number of networks to show")
	cmd.Flags().IntVar(&opts.startFlag, "start", 0, cmdutil.StartFlagUsage)
	cmd.Flags().BoolVarP(&opts.allFlag, "all", "a", false, cmdutil.AllFlagUsage)
	cmd.Flags().BoolVar(&opts.inUseOnlyFlag, "inuse", false, "Only show networks currently in use")
	cmd.Flags().BoolVar(&opts.unusedOnlyFlag, "unused", false, "Only show networks not in use")
	cmd.Flags().StringVar(&opts.label, "label", "", "Filter by label (key or key=value)")
	opts.Register(cmd, "name, ID, driver, scope or subnet", "name", "driver", "scope", "subnet", "gateway", "created", "inUse")
	cmdutil.SetScope(cmdutil.ScopeMerged, cmd)
	cmd.PreRunE = func(cmd *cobra.Command, _ []string) error { return cmdutil.ExclusiveFlags(cmd, "inuse", "unused") }
	return cmd
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "get <network-id|name>",
		Short:        "Get network details",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			allowPrompt := cmdutil.AllowPrompt(cmd)
			resolved, err := networkRef.Fetch(cmd.Context(), c, args[0], allowPrompt)
			if err != nil {
				return err
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(resolved)
			}

			output.Header("Network Details")
			output.KeyValue("ID", resolved.ID)
			output.KeyValue("Name", resolved.Name)
			output.KeyValue("Driver", resolved.Driver)
			output.KeyValue("Scope", resolved.Scope)
			output.KeyValue("Created", resolved.Created)
			output.KeyValue("Internal", resolved.Internal)
			output.KeyValue("Attachable", resolved.Attachable)
			output.KeyValue("Ingress", resolved.Ingress)
			output.KeyValue("IPv4", resolved.EnableIPv4)
			output.KeyValue("IPv6", resolved.EnableIPv6)
			for _, config := range resolved.IPAM.Config {
				output.KeyValue("Subnet", config.Subnet)
				output.KeyValue("Gateway", config.Gateway)
				output.KeyValue("IP Range", config.IPRange)
			}
			for _, key := range slices.Sorted(maps.Keys(resolved.Options)) {
				output.KeyValue("Option", key+"="+resolved.Options[key])
			}
			for _, key := range slices.Sorted(maps.Keys(resolved.Labels)) {
				output.KeyValue("Label", key+"="+resolved.Labels[key])
			}
			rows := make([][]string, len(resolved.ContainersList))
			for i, item := range resolved.ContainersList {
				rows[i] = []string{item.Name, item.IPv4Address, item.IPv6Address}
			}
			return cmdutil.PrintTable(cmd, []string{"CONTAINER", "IPV4", "IPV6"}, rows, cmdutil.TableSummary{Resource: "connected containers"})
		},
	}
}

func newDeleteCmd() *cobra.Command {
	var opts struct {
		forceFlag bool
	}
	cmd := &cobra.Command{
		Use:          "delete <network-id|name>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete a network",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := networkRef.Resolve(cmd.Context(), c, args[0], false)
			if err != nil {
				return err
			}

			display := cmp.Or(resolved.Name, resolved.ID[:min(len(resolved.ID), 12)])
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.forceFlag,
				Prompt:         fmt.Sprintf("Delete network %s? Containers can no longer reach each other over it.", display),
				Path:           clitypes.Network(c.EnvID(), resolved.ID),
				FailureMessage: "failed to delete network",
				SuccessMessage: fmt.Sprintf("Network %s deleted", display),
			})
		},
	}
	cmd.Flags().BoolVarP(&opts.forceFlag, "force", "f", false, "Skip the confirmation prompt")
	return cmd
}

func newCountsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "counts",
		Short:        "Show how many networks are in use",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.NetworkUsageCounts]{
				Method:         http.MethodGet,
				Path:           clitypes.NetworksCounts(c.EnvID()),
				FailureMessage: "failed to get network counts",
				Render: func(data types.NetworkUsageCounts) error {
					output.Header("Network Usage Counts")
					output.KeyValue("Total Networks", data.Total)
					output.KeyValue("In Use", data.Inuse)
					output.KeyValue("Unused", data.Unused)
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newPruneCmd() *cobra.Command {
	var opts struct {
		forceFlag bool
	}
	cmd := &cobra.Command{
		Use:          "prune",
		Short:        "Delete every network that no container uses",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			confirmed, confirmationErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: "Delete every network that no container uses? You can create them again, but their settings and addresses are lost.",
				Force: opts.forceFlag,
			})
			if confirmationErr != nil || !confirmed {
				return confirmationErr
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.NetworkPruneReport]{
				Method:         http.MethodPost,
				Path:           clitypes.NetworksPrune(c.EnvID()),
				Body:           nil,
				FailureMessage: "failed to prune networks",
				Render: func(data types.NetworkPruneReport) error {
					output.Success("%s pruned", output.Count(len(data.NetworksDeleted), "networks"))
					output.KeyValue("Deleted", data.NetworksDeleted)
					return nil
				},
			})
		},
	}
	cmd.Flags().BoolVarP(&opts.forceFlag, "force", "f", false, "Skip the confirmation prompt")
	cmdutil.SetScope(cmdutil.ScopeAll, cmd)
	return cmd
}

func newCreateCmd() *cobra.Command {
	var opts struct {
		options    map[string]string
		ipamOpts   map[string]string
		name       string
		driver     string
		ipamDriver string
		labels     []string
		subnets    []string
		gateways   []string
		ipRanges   []string
		reserved   []string
		internal   bool
		attachable bool
		ingress    bool
		ipv4       bool
		ipv6       bool
	}
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a network",
		Example: "  arcane-cli networks create --name backend --subnet 10.20.0.0/24 --gateway 10.20.0.1\n" +
			"  arcane-cli networks create --name lan --driver macvlan --subnet 192.168.1.0/24 --opt parent=eth0\n" +
			"  arcane-cli networks create --name dual --ipv6 --subnet 10.30.0.0/24 --subnet fd00:30::/64",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			pools, err := addressPools(opts.subnets, opts.gateways, opts.ipRanges, opts.reserved)
			if err != nil {
				return err
			}
			var ipam *types.NetworkIPAM
			if len(pools) > 0 || opts.ipamDriver != "" || len(opts.ipamOpts) > 0 {
				ipam = &types.NetworkIPAM{
					Driver:  opts.ipamDriver,
					Options: opts.ipamOpts,
					Config:  pools,
				}
			}
			labels := make(map[string]string, len(opts.labels))
			for _, label := range opts.labels {
				key, value, _ := strings.Cut(label, "=")
				labels[key] = value
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.NetworkCreateResponse]{
				Method: http.MethodPost,
				Path:   clitypes.Networks(c.EnvID()),
				Body: types.Network{
					Name: opts.name,
					Options: types.NetworkCreateOptions{
						Driver:     opts.driver,
						Internal:   opts.internal,
						Attachable: opts.attachable,
						Ingress:    opts.ingress,
						EnableIPv4: kit.Ternary(cmd.Flags().Changed("ipv4"), &opts.ipv4, nil),
						EnableIPv6: opts.ipv6,
						IPAM:       ipam,
						Options:    opts.options,
						Labels:     labels,
					},
				},
				FailureMessage: "failed to create network",
				Render: func(data types.NetworkCreateResponse) error {
					output.Success("Network %s created", opts.name)
					output.KeyValue("ID", data.ID)
					if data.Warning != "" {
						output.Warning("%s", data.Warning)
					}
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.name, "name", "", "Network name (required)")
	cmd.Flags().StringVar(&opts.driver, "driver", "", "Network driver, such as bridge, overlay, macvlan or ipvlan (default bridge)")
	cmd.Flags().StringArrayVar(&opts.subnets, "subnet", nil, "Subnet in CIDR format (repeatable)")
	cmd.Flags().StringArrayVar(&opts.gateways, "gateway", nil, "Gateway, IPv4 or IPv6, of a subnet (repeatable)")
	cmd.Flags().StringArrayVar(&opts.ipRanges, "ip-range", nil, "Part of a subnet that containers get addresses from (repeatable)")
	cmd.Flags().StringArrayVar(&opts.reserved, "aux-address", nil, "Address that containers never get (NAME=IP, repeatable)")
	cmd.Flags().BoolVar(&opts.internal, "internal", false, "Restrict external access to the network")
	cmd.Flags().BoolVar(&opts.attachable, "attachable", false, "Allow manual container attachment")
	cmd.Flags().BoolVar(&opts.ingress, "ingress", false, "Create the swarm's routing-mesh network")
	cmd.Flags().BoolVar(&opts.ipv4, "ipv4", true, "Enable IPv4 networking")
	cmd.Flags().BoolVar(&opts.ipv6, "ipv6", false, "Enable IPv6 networking")
	cmd.Flags().StringArrayVar(&opts.labels, "label", nil, "Label (KEY=VALUE)")
	cmd.Flags().StringToStringVar(&opts.options, "opt", nil, "Driver option (KEY=VALUE)")
	cmd.Flags().StringVar(&opts.ipamDriver, "ipam-driver", "", "Address management driver")
	cmd.Flags().StringToStringVar(&opts.ipamOpts, "ipam-opt", nil, "Address management driver option (KEY=VALUE)")
	_ = cmd.MarkFlagRequired("name")
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func addressPools(subnets, gateways, ipRanges, reserved []string) ([]types.NetworkIPAMConfig, error) {
	if len(subnets) == 0 && len(gateways) <= 1 && len(ipRanges) <= 1 && len(reserved) == 0 {
		if len(gateways)+len(ipRanges) == 0 {
			return nil, nil
		}
		return []types.NetworkIPAMConfig{{
			Gateway: strings.Join(gateways, ""),
			IPRange: strings.Join(ipRanges, ""),
		}}, nil
	}
	prefixes := make([]netip.Prefix, len(subnets))
	pools := make([]types.NetworkIPAMConfig, len(subnets))
	for i, subnet := range subnets {
		prefix, err := netip.ParsePrefix(subnet)
		if err != nil {
			return nil, fmt.Errorf("invalid --subnet %q: use CIDR format, such as 10.20.0.0/24", subnet)
		}
		prefixes[i] = prefix
		pools[i] = types.NetworkIPAMConfig{Subnet: subnet}
	}
	poolOf := func(flag, value, address string) (int, error) {
		parsed, err := netip.ParseAddr(address)
		if err != nil {
			return 0, fmt.Errorf("invalid --%s %q", flag, value)
		}
		index := slices.IndexFunc(prefixes, func(prefix netip.Prefix) bool { return prefix.Contains(parsed) })
		if index < 0 {
			return 0, fmt.Errorf("--%s %s is not inside any --subnet", flag, value)
		}
		return index, nil
	}
	for _, gateway := range gateways {
		index, err := poolOf("gateway", gateway, gateway)
		if err != nil {
			return nil, err
		}
		pools[index].Gateway = gateway
	}
	for _, ipRange := range ipRanges {
		address, _, _ := strings.Cut(ipRange, "/")
		index, err := poolOf("ip-range", ipRange, address)
		if err != nil {
			return nil, err
		}
		pools[index].IPRange = ipRange
	}
	for _, entry := range reserved {
		name, address, _ := strings.Cut(entry, "=")
		index, err := poolOf("aux-address", entry, address)
		if err != nil {
			return nil, err
		}
		if pools[index].AuxAddress == nil {
			pools[index].AuxAddress = make(map[string]string)
		}
		pools[index].AuxAddress[name] = address
	}
	return pools, nil
}

func newConnectCmd() *cobra.Command {
	var opts struct {
		connectIPv4    string
		connectIPv6    string
		connectAliases []string
	}
	cmd := &cobra.Command{
		Use:          "connect <network-id|name> <container-id|name>",
		Short:        "Connect a container to a network",
		Example:      `  arcane-cli networks connect backend web --alias api`,
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			app, _ := runtime.From(cmd.Context())
			allEnvironments := app.AllEnvironments()
			allowPrompt := cmdutil.AllowPrompt(cmd)
			resolved, _, err := networkRef.Resolve(cmd.Context(), c, args[0], allowPrompt)
			if err != nil {
				return err
			}

			containerID := args[1]
			if allEnvironments {
				dependent, _, resolveErr := containers.ContainerRef.Resolve(cmd.Context(), c, args[1], allowPrompt)
				if resolveErr != nil {
					return resolveErr
				}
				containerID = dependent.ID
			}

			req := types.NetworkContainerRequest{
				ContainerID: containerID,
				Aliases:     opts.connectAliases,
				IPv4Address: opts.connectIPv4,
				IPv6Address: opts.connectIPv6,
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.NetworkAction(c.EnvID(), resolved.ID, "connect"),
				Body:           req,
				FailureMessage: "failed to connect container to network",
				Render: func(types.MessageResponse) error {
					display := cmp.Or(resolved.Name, resolved.ID[:min(len(resolved.ID), 12)])
					output.Success("Container %s connected to network %s", args[1], display)
					return nil
				},
			})
		},
	}
	cmd.Flags().StringArrayVar(&opts.connectAliases, "alias", nil, "Network-scoped alias for the container")
	cmd.Flags().StringVar(&opts.connectIPv4, "ip", "", "Static IPv4 address")
	cmd.Flags().StringVar(&opts.connectIPv6, "ip6", "", "Static IPv6 address")
	return cmd
}

func newDisconnectCmd() *cobra.Command {
	var opts struct {
		disconnectForce bool
	}
	cmd := &cobra.Command{
		Use:          "disconnect <network-id|name> <container-id|name>",
		Short:        "Disconnect a container from a network",
		Example:      `  arcane-cli networks disconnect backend web`,
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			app, _ := runtime.From(cmd.Context())
			allEnvironments := app.AllEnvironments()
			allowPrompt := cmdutil.AllowPrompt(cmd)
			resolved, _, err := networkRef.Resolve(cmd.Context(), c, args[0], allowPrompt)
			if err != nil {
				return err
			}

			containerID := args[1]
			if allEnvironments {
				dependent, _, resolveErr := containers.ContainerRef.Resolve(cmd.Context(), c, args[1], allowPrompt)
				if resolveErr != nil {
					return resolveErr
				}
				containerID = dependent.ID
			}

			req := types.NetworkContainerRequest{
				ContainerID: containerID,
				Force:       opts.disconnectForce,
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.NetworkAction(c.EnvID(), resolved.ID, "disconnect"),
				Body:           req,
				FailureMessage: "failed to disconnect container from network",
				Render: func(types.MessageResponse) error {
					display := cmp.Or(resolved.Name, resolved.ID[:min(len(resolved.ID), 12)])
					output.Success("Container %s disconnected from network %s", args[1], display)
					return nil
				},
			})
		},
	}
	cmd.Flags().BoolVarP(&opts.disconnectForce, "force", "f", false, "Disconnect the container even if it no longer responds")
	return cmd
}

func newTopologyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "topology",
		Short:        "Show which containers are on which network",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.NetworkTopology]{
				Method:         http.MethodGet,
				Path:           clitypes.NetworksTopology(c.EnvID()),
				FailureMessage: "failed to get network topology",
				Render: func(data types.NetworkTopology) error {
					nodeNames := make(map[string]string, len(data.Nodes))
					networkCount := 0
					containerCount := 0
					for _, node := range data.Nodes {
						nodeNames[node.ID] = cmp.Or(node.Name, node.ID[:min(len(node.ID), 12)])
						switch node.Type {
						case types.NetworkTopologyNodeTypeNetwork:
							networkCount++
						case types.NetworkTopologyNodeTypeContainer:
							containerCount++
						}
					}

					output.Header("Network Topology")
					output.KeyValue("Networks", networkCount)
					output.KeyValue("Containers", containerCount)
					output.KeyValue("Connections", len(data.Edges))

					if len(data.Edges) == 0 {
						return nil
					}

					headers := []string{"NETWORK", "CONTAINER", "IPV4", "IPV6"}
					rows := make([][]string, len(data.Edges))
					for i, edge := range data.Edges {
						source := cmp.Or(nodeNames[edge.Source], edge.Source[:min(len(edge.Source), 12)])
						target := cmp.Or(nodeNames[edge.Target], edge.Target[:min(len(edge.Target), 12)])
						rows[i] = []string{source, target, edge.IPv4Address, edge.IPv6Address}
					}
					return cmdutil.PrintTable(cmd, headers, rows)
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}
