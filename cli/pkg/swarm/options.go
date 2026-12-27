package swarm

import (
	"encoding/base64"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/docker/go-connections/nat"
	"github.com/docker/go-units"
	"github.com/spf13/cobra"

	mobyMount "github.com/moby/moby/api/types/mount"
	mobyNetwork "github.com/moby/moby/api/types/network"
	mobySwarm "github.com/moby/moby/api/types/swarm"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
)

type serviceOptions struct {
	labels      labelOptions
	file        string
	image       string
	mode        string
	hostname    string
	user        string
	workdir     string
	memory      string
	authFile    string
	publishMode mobySwarm.PortConfigPublishMode
	env         []string
	envRemove   []string
	ports       []string
	volumes     []string
	networks    []string
	constraints []string
	replicas    uint64
	cpus        float64
	noResolve   bool
}

var serviceModes = map[string]func() mobySwarm.ServiceMode{
	"replicated": func() mobySwarm.ServiceMode {
		return mobySwarm.ServiceMode{Replicated: &mobySwarm.ReplicatedService{Replicas: new(uint64(1))}}
	},
	"global": func() mobySwarm.ServiceMode {
		return mobySwarm.ServiceMode{Global: &mobySwarm.GlobalService{}}
	},
	"replicated-job": func() mobySwarm.ServiceMode {
		return mobySwarm.ServiceMode{ReplicatedJob: &mobySwarm.ReplicatedJob{MaxConcurrent: new(uint64(1)), TotalCompletions: new(uint64(1))}}
	},
	"global-job": func() mobySwarm.ServiceMode {
		return mobySwarm.ServiceMode{GlobalJob: &mobySwarm.GlobalJob{}}
	},
}

func addServiceFlags(cmd *cobra.Command, opts *serviceOptions) {
	flags := cmd.Flags()
	flags.StringVarP(&opts.file, "file", "f", "", "Path to a JSON file with all service settings (- for stdin)")
	flags.StringVar(&opts.image, "image", "", "Image to run")
	flags.Uint64Var(&opts.replicas, "replicas", 1, "Number of tasks to run, for replicated services and jobs")
	flags.StringArrayVarP(&opts.env, "env-var", "e", nil, "Environment variable (KEY=VALUE)")
	flags.StringSliceVar(&opts.envRemove, "env-rm", nil, "Environment variable to remove (KEY)")
	flags.StringArrayVarP(&opts.ports, "port", "p", nil, "Port to publish (PUBLISHED:TARGET[/PROTOCOL])")
	cmdutil.EnumVarP(cmd, flags, &opts.publishMode, "publish-mode", "", mobySwarm.PortConfigPublishModeIngress,
		"Publish ports on every node (ingress) or only where a task runs (host)", mobySwarm.PortConfigPublishModeIngress, mobySwarm.PortConfigPublishModeHost)
	flags.StringArrayVarP(&opts.volumes, "volume", "v", nil, "Volume or host path to mount (SRC:DST[:ro])")
	flags.StringArrayVar(&opts.networks, "network", nil, "Overlay network to connect to")
	flags.StringArrayVar(&opts.constraints, "constraint", nil, "Rule for the nodes that may run it, such as node.role==worker")
	flags.StringVar(&opts.memory, "memory", "", "Memory limit per task, such as 512m")
	flags.Float64Var(&opts.cpus, "cpus", 0, "Limit of CPUs per task, such as 0.5")
	flags.StringVar(&opts.hostname, "hostname", "", "Container hostname")
	flags.StringVar(&opts.user, "user", "", "User to run as")
	flags.StringVar(&opts.workdir, "workdir", "", "Working directory")
	flags.StringVar(&opts.authFile, "registry-auth-file", "", "Path to a JSON file with username, password and serveraddress for a private registry (- for stdin)")
	flags.BoolVar(&opts.noResolve, "no-resolve-image", false, "Do not ask the registry which image the tag points to")
	addLabelFlags(cmd, &opts.labels)
}

func (o serviceOptions) apply(cmd *cobra.Command, spec *mobySwarm.ServiceSpec, command []string) error {
	changed := cmd.Flags().Changed
	container := kit.FromPtr(spec.TaskTemplate.ContainerSpec)
	for name, value := range map[string]*string{"image": &container.Image, "hostname": &container.Hostname, "user": &container.User, "workdir": &container.Dir} {
		if changed(name) {
			*value = map[string]string{"image": o.image, "hostname": o.hostname, "user": o.user, "workdir": o.workdir}[name]
		}
	}
	if len(command) > 0 {
		container.Args = command
	}
	container.Env = o.environment(container.Env)
	if changed("volume") {
		mounts, err := parseMounts(o.volumes)
		if err != nil {
			return err
		}
		container.Mounts = mounts
	}
	spec.TaskTemplate.ContainerSpec = &container
	spec.Labels = o.labels.apply(spec.Labels)
	if changed("network") {
		spec.TaskTemplate.Networks = make([]mobySwarm.NetworkAttachmentConfig, len(o.networks))
		for i, name := range o.networks {
			spec.TaskTemplate.Networks[i] = mobySwarm.NetworkAttachmentConfig{Target: name}
		}
	}
	if changed("constraint") {
		placement := kit.FromPtr(spec.TaskTemplate.Placement)
		placement.Constraints = o.constraints
		spec.TaskTemplate.Placement = &placement
	}
	if changed("port") || changed("publish-mode") {
		endpoint := kit.FromPtr(spec.EndpointSpec)
		if changed("port") {
			ports, err := parsePorts(o.ports)
			if err != nil {
				return err
			}
			endpoint.Ports = ports
		}
		for i := range endpoint.Ports {
			endpoint.Ports[i].PublishMode = o.publishMode
		}
		spec.EndpointSpec = &endpoint
	}
	if err := o.applyLimits(cmd, spec); err != nil {
		return err
	}
	if !changed("replicas") {
		return nil
	}
	switch {
	case spec.Mode.Replicated != nil:
		spec.Mode.Replicated.Replicas = &o.replicas
	case spec.Mode.ReplicatedJob != nil:
		spec.Mode.ReplicatedJob.TotalCompletions = &o.replicas
	default:
		return errors.New("--replicas needs a replicated service; a global service runs one task on every node")
	}
	return nil
}

func (o serviceOptions) environment(current []string) []string {
	env := slices.DeleteFunc(slices.Clone(current), func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return slices.Contains(o.envRemove, key)
	})
	for _, entry := range o.env {
		key, _, _ := strings.Cut(entry, "=")
		index := slices.IndexFunc(env, func(existing string) bool {
			name, _, _ := strings.Cut(existing, "=")
			return name == key
		})
		if index < 0 {
			env = append(env, entry)
			continue
		}
		env[index] = entry
	}
	return env
}

func (o serviceOptions) applyLimits(cmd *cobra.Command, spec *mobySwarm.ServiceSpec) error {
	if !cmd.Flags().Changed("memory") && !cmd.Flags().Changed("cpus") {
		return nil
	}
	resources := kit.FromPtr(spec.TaskTemplate.Resources)
	limits := kit.FromPtr(resources.Limits)
	if cmd.Flags().Changed("memory") {
		bytes, err := units.RAMInBytes(o.memory)
		if err != nil {
			return fmt.Errorf("invalid --memory %q: use a size such as 512m or 1g", o.memory)
		}
		limits.MemoryBytes = bytes
	}
	if cmd.Flags().Changed("cpus") {
		limits.NanoCPUs = int64(o.cpus * 1e9)
	}
	resources.Limits = &limits
	spec.TaskTemplate.Resources = &resources
	return nil
}

func (o serviceOptions) encodedAuth(cmd *cobra.Command) (string, error) {
	if o.authFile == "" {
		return "", nil
	}
	if o.authFile == "-" && o.file == "-" {
		return "", errors.New("--file and --registry-auth-file cannot both read from stdin")
	}
	data, err := cmdutil.ReadInput(cmd, o.authFile, "registry login")
	if err != nil {
		return "", err
	}
	if !jsontext.Value(data).IsValid() {
		return "", errors.New(`the registry login must be JSON, such as {"username":"me","password":"...","serveraddress":"registry.example.com"}`)
	}
	return base64.URLEncoding.EncodeToString(data), nil
}

func parsePorts(specs []string) ([]mobySwarm.PortConfig, error) {
	var ports []mobySwarm.PortConfig
	for _, spec := range specs {
		mappings, err := nat.ParsePortSpec(spec)
		if err != nil {
			return nil, fmt.Errorf("invalid --port %q: %w", spec, err)
		}
		for _, mapping := range mappings {
			if mapping.Binding.HostIP != "" {
				return nil, fmt.Errorf("invalid --port %q: a swarm service cannot publish on one IP address", spec)
			}
			var published uint64
			if mapping.Binding.HostPort != "" {
				if published, err = strconv.ParseUint(mapping.Binding.HostPort, 10, 16); err != nil {
					return nil, fmt.Errorf("invalid --port %q: publish one port, not a range", spec)
				}
			}
			target, targetErr := strconv.ParseUint(mapping.Port.Port(), 10, 16)
			if targetErr != nil {
				return nil, fmt.Errorf("invalid --port %q: %w", spec, targetErr)
			}
			ports = append(ports, mobySwarm.PortConfig{
				Protocol:      mobyNetwork.IPProtocol(mapping.Port.Proto()),
				TargetPort:    uint32(target),
				PublishedPort: uint32(published),
			})
		}
	}
	return ports, nil
}

func parseMounts(specs []string) ([]mobyMount.Mount, error) {
	mounts := make([]mobyMount.Mount, len(specs))
	for i, spec := range specs {
		parts := strings.Split(spec, ":")
		readOnly := len(parts) == 3 && parts[2] == "ro"
		if len(parts) < 2 || len(parts) > 3 || parts[0] == "" || !strings.HasPrefix(parts[1], "/") || len(parts) == 3 && !readOnly && parts[2] != "rw" {
			return nil, fmt.Errorf("invalid --volume %q: use SRC:DST or SRC:DST:ro, with DST as an absolute path", spec)
		}
		mounts[i] = mobyMount.Mount{
			Type:     kit.Ternary(strings.HasPrefix(parts[0], "/"), mobyMount.TypeBind, mobyMount.TypeVolume),
			Source:   parts[0],
			Target:   parts[1],
			ReadOnly: readOnly,
		}
	}
	return mounts, nil
}
