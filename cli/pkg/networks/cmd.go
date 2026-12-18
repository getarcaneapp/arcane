package networks

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/ofkm/cli"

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
	ListCmd:           "arcane networks list",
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

func Command() *cli.Command {
	cmd := &cli.Command{
		Name:     "networks",
		Aliases:  []string{"network", "net", "n"},
		Synopsis: "Manage networks",
		Commands: cli.Commands{
			newListCmd(),
			newGetCmd(),
			newDeleteCmd(),
			newCountsCmd(),
			newPruneCmd(),
			newCreateCmd(),
			newConnectCmd(),
			newDisconnectCmd(),
			newTopologyCmd(),
		},
	}
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newListCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List networks",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of networks to show"},
			cli.Flag[int]{Name: "start", Usage: cmdutil.StartFlagUsage},
			cli.Flag[bool]{Name: "all", Short: "a", Usage: cmdutil.AllFlagUsage},
			cli.Flag[bool]{Name: "inuse", Usage: "Only show networks currently in use"},
			cli.Flag[bool]{Name: "unused", Usage: "Only show networks not in use"},
		},
		Before: func(cmd *cli.Context) error {
			if err := cmdutil.NoArgs(cmd); err != nil {
				return err
			}
			return cmdutil.ExclusiveFlags(cmd, "inuse", "unused")
		},
		Run: func(cmd *cli.Context) error {
			opts := struct {
				limitFlag      int
				startFlag      int
				allFlag        bool
				inUseOnlyFlag  bool
				unusedOnlyFlag bool
			}{
				limitFlag:      cmd.Flag[int]("limit"),
				startFlag:      cmd.Flag[int]("start"),
				allFlag:        cmd.Flag[bool]("all"),
				inUseOnlyFlag:  cmd.Flag[bool]("inuse"),
				unusedOnlyFlag: cmd.Flag[bool]("unused"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			query := url.Values{}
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
				Headers: []string{"ID", "NAME", "DRIVER", "SCOPE", "CREATED", "IN USE"},
				Row: func(net types.NetworkSummary) []string {
					return []string{
						net.ID[:min(len(net.ID), 12)],
						net.Name,
						net.Driver,
						net.Scope,
						net.Created.Format("2006-01-02 15:04"),
						kit.Ternary(net.InUse, "Yes", "No"),
					}
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeMerged, cmd)
	return cmd
}

func newGetCmd() *cli.Command {
	return &cli.Command{
		Name:     "get",
		Synopsis: "Get network details",
		Usage:    "<network-id|name>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			allowPrompt := cmdutil.AllowPrompt(cmd)
			resolved, err := networkRef.Fetch(cmd.Ctx, c, cmd.Args[0], allowPrompt)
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
			output.KeyValue("Created", resolved.Created.Format("2006-01-02 15:04"))
			output.KeyValue("Internal", resolved.Internal)
			output.KeyValue("Attachable", resolved.Attachable)
			output.KeyValue("Ingress", resolved.Ingress)
			output.KeyValue("Containers", len(resolved.ContainersList))
			return nil
		},
	}
}

func newDeleteCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "delete",
		Aliases:  []string{"rm", "remove"},
		Synopsis: "Delete a network",
		Usage:    "<network-id|name>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Force deletion without confirmation"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				forceFlag bool
			}{
				forceFlag: cmd.Flag[bool]("force"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := networkRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}

			display := cmp.Or(resolved.Name, resolved.ID[:min(len(resolved.ID), 12)])
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.forceFlag,
				Prompt:         fmt.Sprintf("Are you sure you want to delete network %s?", display),
				Path:           clitypes.Network(c.EnvID(), resolved.ID),
				FailureMessage: "failed to delete network",
				SuccessMessage: fmt.Sprintf("Network %s deleted successfully", display),
			})
		},
	}
	return cmd
}

func newCountsCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "counts",
		Synopsis: "Get network usage counts",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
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
					output.KeyValue("Total networks", data.Total)
					output.KeyValue("In use", data.Inuse)
					output.KeyValue("Unused", data.Unused)
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newPruneCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "prune",
		Synopsis: "Remove unused networks",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Force prune without confirmation"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				forceFlag bool
			}{
				forceFlag: cmd.Flag[bool]("force"),
			}

			confirmed, confirmationErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: "Are you sure you want to prune unused networks?", Force: opts.forceFlag})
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
					output.Success("Networks pruned successfully")
					output.KeyValue("Deleted networks", len(data.NetworksDeleted))
					output.KeyValue("Space Reclaimed", output.UnsignedBytes(data.SpaceReclaimed))
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeAll, cmd)
	return cmd
}

func newCreateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "create",
		Synopsis: "Create a network",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "name", Usage: "Network name (required)", Required: true},
			cli.Flag[string]{Name: "driver", Usage: "Network driver (e.g. bridge, overlay)"},
			cli.Flag[string]{Name: "subnet", Usage: "Subnet in CIDR format"},
			cli.Flag[string]{Name: "gateway", Usage: "IPv4 or IPv6 gateway for the subnet"},
			cli.Flag[string]{Name: "ip-range", Usage: "Allocate container IPs from a sub-range"},
			cli.Flag[bool]{Name: "internal", Usage: "Restrict external access to the network"},
			cli.Flag[bool]{Name: "attachable", Usage: "Allow manual container attachment"},
			cli.Flag[bool]{Name: "ipv6", Usage: "Enable IPv6 networking"},
			cli.Flag[[]string]{Name: "label", Usage: "Label (KEY=VALUE)"},
			cli.Flag[[]string]{Name: "opt", Usage: "Driver option (KEY=VALUE)"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				networkCreateName       string
				networkCreateDriver     string
				networkCreateSubnet     string
				networkCreateGateway    string
				networkCreateIPRange    string
				networkCreateLabels     []string
				networkCreateOpts       []string
				networkCreate           bool
				networkCreateAttachable bool
				networkCreateIPv6       bool
			}{
				networkCreateName:       cmd.Flag[string]("name"),
				networkCreateDriver:     cmd.Flag[string]("driver"),
				networkCreateSubnet:     cmd.Flag[string]("subnet"),
				networkCreateGateway:    cmd.Flag[string]("gateway"),
				networkCreateIPRange:    cmd.Flag[string]("ip-range"),
				networkCreate:           cmd.Flag[bool]("internal"),
				networkCreateAttachable: cmd.Flag[bool]("attachable"),
				networkCreateIPv6:       cmd.Flag[bool]("ipv6"),
				networkCreateLabels:     cmd.Flag[[]string]("label"),
				networkCreateOpts:       cmd.Flag[[]string]("opt"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			var ipam *types.NetworkIPAM
			var options, labels map[string]string

			if opts.networkCreateSubnet != "" || opts.networkCreateGateway != "" || opts.networkCreateIPRange != "" {
				ipam = &types.NetworkIPAM{
					Config: []types.NetworkIPAMConfig{{
						Subnet:  opts.networkCreateSubnet,
						Gateway: opts.networkCreateGateway,
						IPRange: opts.networkCreateIPRange,
					}},
				}
			}

			if len(opts.networkCreateOpts) > 0 {
				options = make(map[string]string)
				for _, opt := range opts.networkCreateOpts {
					parts := strings.SplitN(opt, "=", 2)
					if len(parts) == 2 {
						options[parts[0]] = parts[1]
					}
				}
			}

			if len(opts.networkCreateLabels) > 0 {
				labels = make(map[string]string)
				for _, lbl := range opts.networkCreateLabels {
					parts := strings.SplitN(lbl, "=", 2)
					if len(parts) == 2 {
						labels[parts[0]] = parts[1]
					}
				}
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.NetworkCreateResponse]{
				Method: http.MethodPost,
				Path:   clitypes.Networks(c.EnvID()),
				Body: types.Network{
					Name: opts.networkCreateName,
					Options: types.NetworkCreateOptions{
						Driver:     opts.networkCreateDriver,
						Internal:   opts.networkCreate,
						Attachable: opts.networkCreateAttachable,
						EnableIPv6: opts.networkCreateIPv6,
						IPAM:       ipam,
						Options:    options,
						Labels:     labels,
					},
				},
				FailureMessage: "failed to create network",
				Render: func(data types.NetworkCreateResponse) error {
					output.Success("Network %s created successfully", opts.networkCreateName)
					output.KeyValue("ID", data.ID)
					if data.Warning != "" {
						output.Warning("%s", data.Warning)
					}
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func newConnectCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "connect",
		Synopsis: "Connect a container to a network",
		Usage:    "<network-id|name> <container-id|name>",
		Flags: cli.Flags{
			cli.Flag[[]string]{Name: "alias", Usage: "Network-scoped alias for the container"},
			cli.Flag[string]{Name: "ip", Usage: "Static IPv4 address"},
			cli.Flag[string]{Name: "ip6", Usage: "Static IPv6 address"},
		},
		Before: cmdutil.ExactArgs(2),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				connectIPv4    string
				connectIPv6    string
				connectAliases []string
			}{
				connectAliases: cmd.Flag[[]string]("alias"),
				connectIPv4:    cmd.Flag[string]("ip"),
				connectIPv6:    cmd.Flag[string]("ip6"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			app, _ := runtime.From(cmd.Ctx)
			allEnvironments := app.AllEnvironments()
			allowPrompt := cmdutil.AllowPrompt(cmd)
			resolved, _, err := networkRef.Resolve(cmd.Ctx, c, cmd.Args[0], allowPrompt)
			if err != nil {
				return err
			}

			containerID := cmd.Args[1]
			if allEnvironments {
				dependent, _, resolveErr := containers.ContainerRef.Resolve(cmd.Ctx, c, cmd.Args[1], allowPrompt)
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
					output.Success("Container %s connected to network %s", cmd.Args[1], display)
					return nil
				},
			})
		},
	}
	return cmd
}

func newDisconnectCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "disconnect",
		Synopsis: "Disconnect a container from a network",
		Usage:    "<network-id|name> <container-id|name>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Force the disconnect"},
		},
		Before: cmdutil.ExactArgs(2),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				disconnectForce bool
			}{
				disconnectForce: cmd.Flag[bool]("force"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			app, _ := runtime.From(cmd.Ctx)
			allEnvironments := app.AllEnvironments()
			allowPrompt := cmdutil.AllowPrompt(cmd)
			resolved, _, err := networkRef.Resolve(cmd.Ctx, c, cmd.Args[0], allowPrompt)
			if err != nil {
				return err
			}

			containerID := cmd.Args[1]
			if allEnvironments {
				dependent, _, resolveErr := containers.ContainerRef.Resolve(cmd.Ctx, c, cmd.Args[1], allowPrompt)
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
					output.Success("Container %s disconnected from network %s", cmd.Args[1], display)
					return nil
				},
			})
		},
	}
	return cmd
}

func newTopologyCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "topology",
		Synopsis: "Show the network topology",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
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
