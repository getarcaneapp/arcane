package podman

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/docker/go-connections/nat"
	"github.com/ofkm/cli"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	internaltypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	podCreateOptions struct {
		labels             map[string]string
		sysctl             map[string]string
		name               string
		hostname           string
		exitPolicy         string
		restart            string
		infraImage         string
		infraCommand       string
		infraName          string
		infraConmonPidFile string
		share              string
		pid                string
		ipc                string
		uts                string
		userns             string
		ip                 string
		ip6                string
		macAddress         string
		hostsFile          string
		cgroupParent       string
		cpusetCPUs         string
		cpusetMems         string
		memory             string
		memorySwap         string
		shmSize            string
		shmSizeSystemd     string
		labelFiles         []string
		uidMap             []string
		gidMap             []string
		networks           []string
		networkAliases     []string
		publish            []string
		dns                []string
		dnsSearch          []string
		dnsOptions         []string
		addHosts           []string
		blkioWeightDevices []string
		deviceReadBps      []string
		deviceWriteBps     []string
		devices            []string
		gpus               []string
		volumes            []string
		volumesFrom        []string
		securityOpt        []string
		cpus               float64
		cpuShares          uint64
		blkioWeight        uint16
		infra              bool
		shareParent        bool
		noHosts            bool
		noHostname         bool
	}
)

var podNetworkModes = []string{"bridge", "host", "none", "private", "slirp4netns", "pasta", "ns"}

func newPodCreateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "create",
		Synopsis: "Create a pod",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "name", Short: "n", Usage: "Pod name (required)", Required: true},
			cli.Flag[string]{Name: "hostname", Usage: "Pod hostname"},
			cli.Flag[[]string]{Name: "label-file", Usage: "Read labels from a local file of KEY=VALUE lines"},
			cli.Flag[string]{Name: "exit-policy", Usage: "Behaviour when the last container exits (continue or stop)"},
			cli.Flag[string]{Name: "restart", Usage: "Restart policy for containers (no, always, on-failure[:N], unless-stopped)"},
			cli.Flag[bool]{Name: "infra", Default: true, Usage: "Create an infra container to share namespaces with"},
			cli.Flag[string]{Name: "infra-image", Usage: "Image for the infra container"},
			cli.Flag[string]{Name: "infra-command", Usage: "Entrypoint of the infra container"},
			cli.Flag[string]{Name: "infra-name", Usage: "Name of the infra container"},
			cli.Flag[string]{Name: "infra-conmon-pidfile", Usage: "Path that receives the infra container's conmon PID"},
			cli.Flag[string]{Name: "share", Usage: "Comma-separated namespaces to share (default ipc,net,uts; prefix + to add to the default)"},
			cli.Flag[bool]{Name: "share-parent", Default: true, Usage: "Use the pod's cgroup as the cgroup parent of its containers"},
			cli.Flag[string]{Name: "pid", Usage: "PID namespace (host, private, ns:PATH, container:ID)"},
			cli.Flag[string]{Name: "ipc", Usage: "IPC namespace (host, private, shareable, none, ns:PATH, container:ID)"},
			cli.Flag[string]{Name: "uts", Usage: "UTS namespace (host, private, ns:PATH, container:ID)"},
			cli.Flag[string]{Name: "userns", Usage: "User namespace (auto, keep-id[:OPTS], host, nomap, ns:PATH)"},
			cli.Flag[[]string]{Name: "uidmap", Usage: "UID mapping CONTAINER:HOST:SIZE"},
			cli.Flag[[]string]{Name: "gidmap", Usage: "GID mapping CONTAINER:HOST:SIZE"},
			cli.Flag[[]string]{Name: "network", Usage: "Network mode (bridge, host, none, private, slirp4netns[:OPTS], pasta[:OPTS], ns:PATH) or network NAME[:alias=A,ip=IP,mac=MAC,interface_name=IF]"},
			cli.Flag[[]string]{Name: "network-alias", Usage: "Network-scoped alias on the --network"},
			cli.Flag[string]{Name: "ip", Usage: "Static IPv4 address on the --network"},
			cli.Flag[string]{Name: "ip6", Usage: "Static IPv6 address on the --network"},
			cli.Flag[string]{Name: "mac-address", Usage: "Static MAC address on the --network"},
			cli.Flag[[]string]{Name: "publish", Short: "p", Usage: "Publish a port ([hostIp:][hostPort:]containerPort[/protocol])"},
			cli.Flag[[]string]{Name: "dns", Usage: "DNS server, or none to keep the image's resolv.conf"},
			cli.Flag[[]string]{Name: "dns-search", Usage: "DNS search domain"},
			cli.Flag[[]string]{Name: "dns-option", Usage: "DNS resolver option"},
			cli.Flag[[]string]{Name: "add-host", Usage: "Extra /etc/hosts entry (HOST:IP)"},
			cli.Flag[bool]{Name: "no-hosts", Usage: "Use the image's /etc/hosts"},
			cli.Flag[bool]{Name: "no-hostname", Usage: "Use the image's /etc/hostname"},
			cli.Flag[string]{Name: "hosts-file", Usage: "Base file for /etc/hosts, or image or none"},
			cli.Flag[string]{Name: "cgroup-parent", Usage: "Parent cgroup of the pod"},
			cli.Flag[float64]{Name: "cpus", Usage: "Number of CPUs"},
			cli.Flag[string]{Name: "cpuset-cpus", Usage: "CPUs allowed to run the pod (0-3, 0,1)"},
			cli.Flag[string]{Name: "cpuset-mems", Usage: "Memory nodes allowed to run the pod (0-3, 0,1)"},
			cli.Flag[string]{Name: "memory", Short: "m", Usage: "Memory limit (512m, 2g)"},
			cli.Flag[string]{Name: "memory-swap", Usage: "Memory plus swap limit, or -1 for unlimited swap"},
			cli.Flag[[]string]{Name: "blkio-weight-device", Usage: "Per-device block IO weight (MAJOR:MINOR:WEIGHT)"},
			cli.Flag[[]string]{Name: "device-read-bps", Usage: "Per-device read rate limit (MAJOR:MINOR:RATE, e.g. 8:0:1mb)"},
			cli.Flag[[]string]{Name: "device-write-bps", Usage: "Per-device write rate limit (MAJOR:MINOR:RATE, e.g. 8:0:1mb)"},
			cli.Flag[[]string]{Name: "device", Usage: "Host device (HOST[:CONTAINER[:PERMISSIONS]])"},
			cli.Flag[[]string]{Name: "gpus", Usage: "NVIDIA GPUs to add through CDI, or all"},
			cli.Flag[[]string]{Name: "volume", Short: "v", Usage: "Bind mount or named volume (SOURCE:DESTINATION[:OPTIONS])"},
			cli.Flag[[]string]{Name: "volumes-from", Usage: "Mount volumes from a container (CONTAINER[:OPTIONS])"},
			cli.Flag[string]{Name: "shm-size", Usage: "Size of /dev/shm (64m)"},
			cli.Flag[string]{Name: "shm-size-systemd", Usage: "Size of systemd tmpfs mounts (64m)"},
			cli.Flag[[]string]{Name: "security-opt", Usage: "Security option (label=disable, seccomp=unconfined)"},
			cli.Flag[[]string]{Name: "label", Short: "l", Usage: "Label (KEY=VALUE)"},
			cli.Flag[uint64]{Name: "cpu-shares", Short: "c", Usage: "CPU shares (relative weight)"},
			cli.Flag[uint16]{Name: "blkio-weight", Usage: "Block IO weight (10-1000)", Parse: func(value string) (uint16, error) {
				weight, err := strconv.ParseUint(value, 0, 16)
				return uint16(weight), err
			}},
			cli.Flag[[]string]{Name: "sysctl", Usage: "Namespaced kernel parameter (KEY=VALUE)"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			labels, err := cmdutil.KeyValues(cmd.Flag[[]string]("label"))
			if err != nil {
				return err
			}
			sysctl, err := cmdutil.KeyValues(cmd.Flag[[]string]("sysctl"))
			if err != nil {
				return err
			}
			opts := podCreateOptions{
				labels:             labels,
				sysctl:             sysctl,
				cpuShares:          cmd.Flag[uint64]("cpu-shares"),
				blkioWeight:        cmd.Flag[uint16]("blkio-weight"),
				name:               cmd.Flag[string]("name"),
				hostname:           cmd.Flag[string]("hostname"),
				labelFiles:         cmd.Flag[[]string]("label-file"),
				exitPolicy:         cmd.Flag[string]("exit-policy"),
				restart:            cmd.Flag[string]("restart"),
				infra:              cmd.Flag[bool]("infra"),
				infraImage:         cmd.Flag[string]("infra-image"),
				infraCommand:       cmd.Flag[string]("infra-command"),
				infraName:          cmd.Flag[string]("infra-name"),
				infraConmonPidFile: cmd.Flag[string]("infra-conmon-pidfile"),
				share:              cmd.Flag[string]("share"),
				shareParent:        cmd.Flag[bool]("share-parent"),
				pid:                cmd.Flag[string]("pid"),
				ipc:                cmd.Flag[string]("ipc"),
				uts:                cmd.Flag[string]("uts"),
				userns:             cmd.Flag[string]("userns"),
				uidMap:             cmdutil.CommaValues(cmd.Flag[[]string]("uidmap")),
				gidMap:             cmdutil.CommaValues(cmd.Flag[[]string]("gidmap")),
				networks:           cmd.Flag[[]string]("network"),
				networkAliases:     cmdutil.CommaValues(cmd.Flag[[]string]("network-alias")),
				ip:                 cmd.Flag[string]("ip"),
				ip6:                cmd.Flag[string]("ip6"),
				macAddress:         cmd.Flag[string]("mac-address"),
				publish:            cmd.Flag[[]string]("publish"),
				dns:                cmdutil.CommaValues(cmd.Flag[[]string]("dns")),
				dnsSearch:          cmdutil.CommaValues(cmd.Flag[[]string]("dns-search")),
				dnsOptions:         cmdutil.CommaValues(cmd.Flag[[]string]("dns-option")),
				addHosts:           cmdutil.CommaValues(cmd.Flag[[]string]("add-host")),
				noHosts:            cmd.Flag[bool]("no-hosts"),
				noHostname:         cmd.Flag[bool]("no-hostname"),
				hostsFile:          cmd.Flag[string]("hosts-file"),
				cgroupParent:       cmd.Flag[string]("cgroup-parent"),
				cpus:               cmd.Flag[float64]("cpus"),
				cpusetCPUs:         cmd.Flag[string]("cpuset-cpus"),
				cpusetMems:         cmd.Flag[string]("cpuset-mems"),
				memory:             cmd.Flag[string]("memory"),
				memorySwap:         cmd.Flag[string]("memory-swap"),
				blkioWeightDevices: cmd.Flag[[]string]("blkio-weight-device"),
				deviceReadBps:      cmd.Flag[[]string]("device-read-bps"),
				deviceWriteBps:     cmd.Flag[[]string]("device-write-bps"),
				devices:            cmd.Flag[[]string]("device"),
				gpus:               cmdutil.CommaValues(cmd.Flag[[]string]("gpus")),
				volumes:            cmd.Flag[[]string]("volume"),
				volumesFrom:        cmd.Flag[[]string]("volumes-from"),
				shmSize:            cmd.Flag[string]("shm-size"),
				shmSizeSystemd:     cmd.Flag[string]("shm-size-systemd"),
				securityOpt:        cmd.Flag[[]string]("security-opt"),
			}

			req, err := opts.request(cmd)
			if err != nil {
				return err
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.PodCreateResponse]{
				Method:         http.MethodPost,
				Path:           internaltypes.PodmanPods(c.EnvID()),
				Body:           req,
				FailureMessage: "failed to create pod",
				Render: func(data types.PodCreateResponse) error {
					output.Success("Pod %s created successfully", opts.name)
					output.KeyValue("ID", data.ID)
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func (o podCreateOptions) request(cmd *cli.Context) (types.PodCreateRequest, error) {
	labels, err := o.allLabels(cmd.Ctx)
	if err != nil {
		return types.PodCreateRequest{}, err
	}

	ports := make([]types.PodPortMapping, 0, len(o.publish))
	for _, spec := range o.publish {
		mappings, parseErr := nat.ParsePortSpec(spec)
		if parseErr != nil {
			return types.PodCreateRequest{}, fmt.Errorf("invalid --publish %q: %w", spec, parseErr)
		}
		for _, mapping := range mappings {
			hostPort, portErr := strconv.ParseUint(cmp.Or(mapping.Binding.HostPort, "0"), 10, 16)
			if portErr != nil {
				return types.PodCreateRequest{}, fmt.Errorf("invalid --publish %q: %w", spec, portErr)
			}
			ports = append(ports, types.PodPortMapping{
				ContainerPort: uint16(mapping.Port.Int()),
				HostPort:      uint16(hostPort),
				HostIP:        mapping.Binding.HostIP,
				Protocol:      mapping.Port.Proto(),
			})
		}
	}

	networkMode, networkOptions, networks, err := o.networkSettings()
	if err != nil {
		return types.PodCreateRequest{}, err
	}

	deviceLimits := func(flag string, values []string) ([]types.PodDeviceLimit, error) {
		out := make([]types.PodDeviceLimit, 0, len(values))
		for _, value := range values {
			index := strings.LastIndex(value, ":")
			if index <= 0 {
				return nil, fmt.Errorf("invalid --%s %q: use MAJOR:MINOR:VALUE", flag, value)
			}
			out = append(out, types.PodDeviceLimit{Device: value[:index], Value: value[index+1:]})
		}
		return out, nil
	}
	weightDevices, err := deviceLimits("blkio-weight-device", o.blkioWeightDevices)
	if err != nil {
		return types.PodCreateRequest{}, err
	}
	readBps, err := deviceLimits("device-read-bps", o.deviceReadBps)
	if err != nil {
		return types.PodCreateRequest{}, err
	}
	writeBps, err := deviceLimits("device-write-bps", o.deviceWriteBps)
	if err != nil {
		return types.PodCreateRequest{}, err
	}

	volumes := make([]types.PodVolume, 0, len(o.volumes))
	for _, value := range o.volumes {
		parts := strings.SplitN(value, ":", 3)
		if len(parts) < 2 {
			return types.PodCreateRequest{}, fmt.Errorf("invalid --volume %q: use SOURCE:DESTINATION[:OPTIONS]", value)
		}
		volumes = append(volumes, types.PodVolume{
			Source:      parts[0],
			Destination: parts[1],
			Options:     kit.Ternary(len(parts) == 3, strings.Split(parts[len(parts)-1], ","), nil),
		})
	}

	policy, retries, hasRetries := strings.Cut(o.restart, ":")
	restartRetries, err := strconv.ParseUint(cmp.Or(retries, "0"), 10, 32)
	if err != nil {
		return types.PodCreateRequest{}, fmt.Errorf("invalid --restart %q: %w", o.restart, err)
	}

	share := strings.TrimSpace(o.share)
	noShare := cmd.Flags.IsSet("share") && (share == "" || share == "none")
	return types.PodCreateRequest{
		Name:               o.name,
		Hostname:           o.hostname,
		Labels:             kit.Ternary(len(labels) > 0, labels, nil),
		ExitPolicy:         o.exitPolicy,
		RestartPolicy:      kit.Ternary(policy == "never", "no", policy),
		RestartRetries:     kit.Ternary(hasRetries, new(uint(restartRetries)), nil),
		NoInfra:            !o.infra || (noShare && !cmd.Flags.IsSet("infra")),
		InfraImage:         o.infraImage,
		InfraCommand:       strings.Fields(o.infraCommand),
		InfraName:          o.infraName,
		InfraConmonPidFile: o.infraConmonPidFile,
		SharedNamespaces: func() []string {
			if share == "" || noShare {
				return nil
			}
			if added, ok := strings.CutPrefix(share, "+"); ok {
				return append([]string{"ipc", "net", "uts"}, strings.Split(added, ",")...)
			}
			return strings.Split(share, ",")
		}(),
		ShareParent:    kit.Ternary(cmd.Flags.IsSet("share-parent"), new(o.shareParent), nil),
		Pid:            o.pid,
		Ipc:            o.ipc,
		Uts:            o.uts,
		Userns:         o.userns,
		UIDMap:         o.uidMap,
		GIDMap:         o.gidMap,
		NetworkMode:    networkMode,
		NetworkOptions: networkOptions,
		Networks:       networks,
		PortMappings:   ports,
		DNSServers: slices.DeleteFunc(slices.Clone(o.dns), func(server string) bool {
			return server == "none"
		}),
		DNSSearch:          o.dnsSearch,
		DNSOptions:         o.dnsOptions,
		NoManageResolvConf: slices.Contains(o.dns, "none"),
		AddHosts:           o.addHosts,
		NoHosts:            o.noHosts,
		NoHostname:         o.noHostname,
		HostsFile:          o.hostsFile,
		CgroupParent:       o.cgroupParent,
		CPUs:               o.cpus,
		CPUShares:          o.cpuShares,
		CPUSetCPUs:         o.cpusetCPUs,
		CPUSetMems:         o.cpusetMems,
		Memory:             o.memory,
		MemorySwap:         o.memorySwap,
		BlkioWeight:        o.blkioWeight,
		BlkioWeightDevices: weightDevices,
		DeviceReadBps:      readBps,
		DeviceWriteBps:     writeBps,
		Devices:            o.devices,
		GPUs:               o.gpus,
		Volumes:            volumes,
		VolumesFrom:        o.volumesFrom,
		ShmSize:            o.shmSize,
		ShmSizeSystemd:     o.shmSizeSystemd,
		SecurityOpt:        o.securityOpt,
		Sysctl:             o.sysctl,
	}, nil
}

func (o podCreateOptions) allLabels(ctx context.Context) (map[string]string, error) {
	labels := map[string]string{}
	for _, path := range o.labelFiles {
		labelPath, err := filepath.Abs(path)
		if err != nil {
			return nil, fmt.Errorf("read --label-file: %w", err)
		}
		file, err := acfs.Host{Special: true}.OpenFile(ctx, labelPath, acfs.OpenOptions{Read: true})
		if err != nil {
			return nil, fmt.Errorf("read --label-file: %w", err)
		}
		scanner := bufio.NewScanner(file)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			key, value, _ := strings.Cut(line, "=")
			labels[key] = value
		}
		if readErr := cmp.Or(scanner.Err(), file.Close()); readErr != nil {
			return nil, fmt.Errorf("read --label-file %s: %w", path, readErr)
		}
	}
	maps.Copy(labels, o.labels)
	return labels, nil
}

func (o podCreateOptions) networkSettings() (string, []string, []types.PodNetwork, error) {
	var mode string
	var options []string
	var networks []types.PodNetwork
	for _, value := range o.networks {
		name, rest, _ := strings.Cut(value, ":")
		if slices.Contains(podNetworkModes, name) {
			mode = kit.Ternary(name == "ns", value, name)
			options = kit.Ternary(name == "ns" || rest == "", options, strings.Split(rest, ","))
			continue
		}
		network := types.PodNetwork{Name: name}
		for option := range strings.SplitSeq(rest, ",") {
			key, optionValue, _ := strings.Cut(option, "=")
			switch key {
			case "":
			case "alias":
				network.Aliases = append(network.Aliases, optionValue)
			case "ip", "ip6":
				network.StaticIPs = append(network.StaticIPs, optionValue)
			case "mac":
				network.StaticMAC = optionValue
			case "interface_name":
				network.InterfaceName = optionValue
			default:
				return "", nil, nil, fmt.Errorf("invalid --network option %q", option)
			}
		}
		networks = append(networks, network)
	}
	if len(o.networkAliases) == 0 && o.ip == "" && o.ip6 == "" && o.macAddress == "" {
		return mode, options, networks, nil
	}
	if len(networks) != 1 {
		return "", nil, nil, errors.New("--ip, --ip6, --mac-address, and --network-alias need exactly one --network NAME")
	}
	networks[0] = types.PodNetwork{
		Name:    networks[0].Name,
		Aliases: append(networks[0].Aliases, o.networkAliases...),
		StaticIPs: slices.DeleteFunc(append(networks[0].StaticIPs, o.ip, o.ip6), func(ip string) bool {
			return ip == ""
		}),
		StaticMAC:     cmp.Or(o.macAddress, networks[0].StaticMAC),
		InterfaceName: networks[0].InterfaceName,
	}
	return mode, options, networks, nil
}
