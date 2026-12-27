package containers

import (
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/docker/go-connections/nat"
	"github.com/docker/go-units"
	"github.com/mattn/go-shellwords"
	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	configFlags struct {
		name           string
		image          string
		restart        string
		hostname       string
		user           string
		workdir        string
		entrypoint     string
		command        string
		memory         string
		memorySwap     string
		healthCmd      string
		env            []string
		labels         []string
		ports          []string
		volumes        []string
		mounts         []string
		networks       []string
		capAdd         []string
		capDrop        []string
		cpus           float64
		cpuShares      int64
		restartRetries int
		healthRetries  int
		healthInterval time.Duration
		healthTimeout  time.Duration
		healthStart    time.Duration
		healthProbe    time.Duration
		privileged     bool
		readOnly       bool
		autoRemove     bool
		noHealthcheck  bool
	}

	flagField struct {
		value any
		flag  string
		key   string
	}
)

var networkModes = []string{"host", "none", "container"}

func (o *configFlags) register(cmd *cobra.Command, listNote string) {
	flags := cmd.Flags()
	flags.StringVar(&o.name, "name", "", "Container name")
	flags.StringVar(&o.image, "image", "", "Image to run")
	flags.StringArrayVarP(&o.env, "env-var", "e", nil, "Environment variable (KEY=VALUE, repeatable)")
	flags.StringArrayVarP(&o.labels, "label", "l", nil, "Label (KEY=VALUE, repeatable)")
	flags.StringArrayVarP(&o.ports, "port", "p", nil, "Publish a port ([IP:][HOST:]CONTAINER[/PROTOCOL], repeatable"+listNote+")")
	flags.StringArrayVarP(&o.volumes, "volume", "v", nil, "Bind mount or named volume (SOURCE:TARGET[:OPTIONS], repeatable"+listNote+")")
	flags.StringArrayVar(&o.mounts, "mount", nil, "Mount (type=bind|volume|tmpfs,source=SOURCE,target=TARGET[,readonly], repeatable"+listNote+")")
	flags.StringArrayVar(&o.networks, "network", nil, "Network to join (NAME[:alias=A,ip=IP,ip6=IP], repeatable"+listNote+")")
	cmdutil.EnumVarP(cmd, flags, &o.restart, "restart", "", "", "Restart policy", "no", "always", "unless-stopped", "on-failure")
	flags.IntVar(&o.restartRetries, "restart-retries", 0, "Restart attempts for the on-failure policy (0 for no limit)")
	flags.StringVar(&o.memory, "memory", "", "Memory limit, such as 512m or 2g")
	flags.StringVar(&o.memorySwap, "memory-swap", "", "Memory plus swap limit, such as 1g")
	flags.Float64Var(&o.cpus, "cpus", 0, "Number of CPUs, such as 1.5")
	flags.Int64Var(&o.cpuShares, "cpu-shares", 0, "Relative CPU weight compared with other containers")
	flags.BoolVar(&o.privileged, "privileged", false, "Give the container full access to the host")
	flags.BoolVar(&o.readOnly, "read-only", false, "Make the container's own file system read-only")
	flags.BoolVar(&o.autoRemove, "rm", false, "Delete the container when it exits")
	flags.StringSliceVar(&o.capAdd, "cap-add", nil, "Linux capability to add (repeatable"+listNote+")")
	flags.StringSliceVar(&o.capDrop, "cap-drop", nil, "Linux capability to drop (repeatable"+listNote+")")
	flags.StringVar(&o.hostname, "hostname", "", "Container hostname")
	flags.StringVar(&o.user, "user", "", "User to run as (name or UID, with an optional :GROUP)")
	flags.StringVar(&o.workdir, "workdir", "", "Working directory")
	flags.StringVar(&o.entrypoint, "entrypoint", "", `Entrypoint, split into words like a shell does ("/bin/sh -c")`)
	flags.StringVar(&o.command, "cmd", "", `Command, split into words like a shell does ("sleep 1d")`)
	flags.StringVar(&o.healthCmd, "health-cmd", "", "Shell command that checks the container's health")
	flags.DurationVar(&o.healthInterval, "health-interval", 0, "Time between health checks, such as 30s")
	flags.DurationVar(&o.healthTimeout, "health-timeout", 0, "Time after which a health check fails")
	flags.DurationVar(&o.healthStart, "health-start-period", 0, "Time to start up before failures count")
	flags.DurationVar(&o.healthProbe, "health-start-interval", 0, "Time between health checks during the start period")
	flags.IntVar(&o.healthRetries, "health-retries", 0, "Failures in a row that make the container unhealthy")
	flags.BoolVar(&o.noHealthcheck, "no-healthcheck", false, "Turn off the image's health check")
	cmd.MarkFlagsMutuallyExclusive("no-healthcheck", "health-cmd")
}

func changedFields(cmd *cobra.Command, fields []flagField) map[string]any {
	changed := make(map[string]any, len(fields))
	for _, field := range fields {
		if cmd.Flags().Changed(field.flag) {
			changed[field.key] = field.value
		}
	}
	return changed
}

func (o *configFlags) fields(cmd *cobra.Command) (map[string]any, error) {
	entrypoint, entrypointErr := shellwords.Parse(o.entrypoint)
	command, commandErr := shellwords.Parse(o.command)
	memory, memoryErr := units.RAMInBytes(cmp.Or(o.memory, "0"))
	memorySwap, swapErr := units.RAMInBytes(cmp.Or(o.memorySwap, "0"))
	ports, portsErr := parsePorts(o.ports)
	mounts, mountsErr := parseMounts(o.mounts)
	endpoints, networkMode, networksErr := parseNetworks(o.networks)
	for _, invalid := range []struct {
		err  error
		flag string
	}{
		{flag: "entrypoint", err: entrypointErr},
		{flag: "cmd", err: commandErr},
		{flag: "memory", err: memoryErr},
		{flag: "memory-swap", err: swapErr},
		{flag: "port", err: portsErr},
		{flag: "mount", err: mountsErr},
		{flag: "network", err: networksErr},
	} {
		if invalid.err != nil {
			return nil, fmt.Errorf("invalid --%s: %w", invalid.flag, invalid.err)
		}
	}

	fields := changedFields(cmd, []flagField{
		{flag: "name", key: "name", value: o.name},
		{flag: "image", key: "image", value: o.image},
		{flag: "env-var", key: "environment", value: o.env},
		{flag: "hostname", key: "hostname", value: o.hostname},
		{flag: "user", key: "user", value: o.user},
		{flag: "workdir", key: "workingDir", value: o.workdir},
		{flag: "entrypoint", key: "entrypoint", value: entrypoint},
		{flag: "cmd", key: "command", value: command},
	})
	host := changedFields(cmd, []flagField{
		{flag: "port", key: "portBindings", value: ports},
		{flag: "volume", key: "binds", value: o.volumes},
		{flag: "mount", key: "mounts", value: mounts},
		{flag: "memory", key: "memory", value: memory},
		{flag: "memory-swap", key: "memorySwap", value: memorySwap},
		{flag: "cpus", key: "nanoCpus", value: int64(o.cpus * 1e9)},
		{flag: "cpu-shares", key: "cpuShares", value: o.cpuShares},
		{flag: "privileged", key: "privileged", value: o.privileged},
		{flag: "read-only", key: "readonlyRootfs", value: o.readOnly},
		{flag: "rm", key: "autoRemove", value: o.autoRemove},
		{flag: "cap-add", key: "capAdd", value: o.capAdd},
		{flag: "cap-drop", key: "capDrop", value: o.capDrop},
	})
	if networkMode != "" {
		host["networkMode"] = networkMode
	} else if cmd.Flags().Changed("network") {
		fields["networkingConfig"] = types.ContainerNetworkingConfigCreate{EndpointsConfig: endpoints}
	}
	if policy := changedFields(cmd, []flagField{
		{flag: "restart", key: "name", value: o.restart},
		{flag: "restart-retries", key: "maximumRetryCount", value: o.restartRetries},
	}); len(policy) > 0 {
		host["restartPolicy"] = policy
	}
	if health := changedFields(cmd, []flagField{
		{flag: "health-cmd", key: "test", value: []string{"CMD-SHELL", o.healthCmd}},
		{flag: "no-healthcheck", key: "test", value: []string{"NONE"}},
		{flag: "health-interval", key: "interval", value: int64(o.healthInterval.Seconds())},
		{flag: "health-timeout", key: "timeout", value: int64(o.healthTimeout.Seconds())},
		{flag: "health-start-period", key: "startPeriod", value: int64(o.healthStart.Seconds())},
		{flag: "health-start-interval", key: "startInterval", value: int64(o.healthProbe.Seconds())},
		{flag: "health-retries", key: "retries", value: o.healthRetries},
	}); len(health) > 0 {
		fields["healthcheck"] = health
	}
	if len(host) > 0 {
		fields["hostConfig"] = host
	}
	return fields, nil
}

func applyFields(fields map[string]any, target any) error {
	overlay, err := json.Marshal(fields)
	if err != nil {
		return fmt.Errorf("failed to read the flags: %w", err)
	}
	if err = json.Unmarshal(overlay, target); err != nil {
		return fmt.Errorf("failed to apply the flags: %w", err)
	}
	return nil
}

func parsePorts(specs []string) (map[string][]types.ContainerPortBindingCreate, error) {
	ports := make(map[string][]types.ContainerPortBindingCreate, len(specs))
	for _, spec := range specs {
		mappings, err := nat.ParsePortSpec(spec)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", spec, err)
		}
		for _, mapping := range mappings {
			ports[string(mapping.Port)] = append(ports[string(mapping.Port)], types.ContainerPortBindingCreate{
				HostIP:   mapping.Binding.HostIP,
				HostPort: mapping.Binding.HostPort,
			})
		}
	}
	return ports, nil
}

func parseMounts(specs []string) ([]types.ContainerMountCreate, error) {
	mounts := make([]types.ContainerMountCreate, len(specs))
	for i, spec := range specs {
		values := map[string]string{"type": "volume"}
		for option := range strings.SplitSeq(spec, ",") {
			key, value, _ := strings.Cut(option, "=")
			switch key {
			case "type":
				values["type"] = value
			case "source", "src":
				values["source"] = value
			case "target", "dst", "destination":
				values["target"] = value
			case "readonly", "ro":
				if _, err := strconv.ParseBool(cmp.Or(value, "true")); err != nil {
					return nil, fmt.Errorf("%q: %s must be true or false", spec, key)
				}
				values["readonly"] = cmp.Or(value, "true")
			default:
				return nil, fmt.Errorf("%q: unknown option %q", spec, key)
			}
		}
		if values["target"] == "" {
			return nil, fmt.Errorf("%q: target is required", spec)
		}
		readOnly, _ := strconv.ParseBool(values["readonly"])
		mounts[i] = types.ContainerMountCreate{
			Type:     values["type"],
			Source:   values["source"],
			Target:   values["target"],
			ReadOnly: readOnly,
		}
	}
	return mounts, nil
}

func parseNetworks(specs []string) (map[string]types.ContainerEndpointSettingsCreate, string, error) {
	endpoints := make(map[string]types.ContainerEndpointSettingsCreate, len(specs))
	for _, spec := range specs {
		name, rest, _ := strings.Cut(spec, ":")
		if slices.Contains(networkModes, name) {
			if len(specs) > 1 {
				return nil, "", fmt.Errorf("%q cannot be combined with another network", spec)
			}
			return nil, spec, nil
		}
		var aliases []string
		addresses := make(map[string]string, 2)
		for option := range strings.SplitSeq(rest, ",") {
			key, value, _ := strings.Cut(option, "=")
			switch key {
			case "":
			case "alias":
				aliases = append(aliases, value)
			case "ip", "ip6":
				addresses[key] = value
			default:
				return nil, "", fmt.Errorf("%q: unknown option %q", spec, key)
			}
		}
		endpoints[name] = types.ContainerEndpointSettingsCreate{
			IPv4Address: addresses["ip"],
			IPv6Address: addresses["ip6"],
			Aliases:     aliases,
		}
	}
	return endpoints, "", nil
}

func newCreateCmd() *cobra.Command {
	var opts struct {
		file       string
		domainname string
		expose     []string
		configFlags
		tty        bool
		stdin      bool
		publishAll bool
	}
	command := &cobra.Command{
		Annotations: map[string]string{"arcane:scope": cmdutil.ScopeDestination},
		Use:         "create",
		Short:       "Create and start a container",
		Long:        "Create and start a container. --file takes a JSON object with every field of the API; flags override its values.",
		Example: "  arcane-cli containers create --name web --image nginx --port 8080:80 --restart unless-stopped\n" +
			"  arcane-cli containers create --name db --image postgres:17 -e POSTGRES_PASSWORD=change-me -v db:/var/lib/postgresql/data --memory 512m\n" +
			"  arcane-cli containers create --file web.json --name web2",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var request types.Container
			if opts.file != "" {
				data, err := cmdutil.ReadInput(cmd, opts.file, "container file")
				if err != nil {
					return err
				}
				if err = json.Unmarshal(data, &request); err != nil {
					return fmt.Errorf("failed to parse container file: %w", err)
				}
			}
			fields, err := opts.fields(cmd)
			if err != nil {
				return err
			}
			maps.Copy(fields, changedFields(cmd, []flagField{
				{flag: "domainname", key: "domainname", value: opts.domainname},
				{flag: "tty", key: "tty", value: opts.tty},
				{flag: "interactive", key: "openStdin", value: opts.stdin},
				{flag: "cpus", key: "cpus", value: opts.cpus},
			}))
			if host, ok := fields["hostConfig"].(map[string]any); ok && host["memory"] != nil {
				fields["memory"] = host["memory"]
			}
			if opts.publishAll {
				host, _ := fields["hostConfig"].(map[string]any)
				fields["hostConfig"] = mergeFields(host, map[string]any{"publishAllPorts": true})
			}
			if len(opts.expose) > 0 {
				exposed := make(map[string]struct{}, len(opts.expose))
				for _, port := range opts.expose {
					exposed[port] = struct{}{}
				}
				fields["exposedPorts"] = exposed
			}
			if len(opts.labels) > 0 {
				fields["labels"] = parseLabels(opts.labels)
			}
			if applyErr := applyFields(fields, &request); applyErr != nil {
				return applyErr
			}
			if request.Name == "" || request.Image == "" {
				return errors.New("a container needs a name and an image; pass --name and --image, or set them in --file")
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ContainerCreated]{
				Method:         http.MethodPost,
				Path:           clitypes.Containers(c.EnvID()),
				Body:           request,
				Timeout:        30 * time.Minute,
				FailureMessage: "failed to create container",
				Render: func(data types.ContainerCreated) error {
					name := strings.TrimPrefix(data.Name, "/")
					output.Success("Container %s created", name)
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", name)
					output.KeyValue("Image", data.Image)
					output.KeyValue("Status", data.Status)
					return nil
				},
			})
		},
	}
	command.Flags().StringVarP(&opts.file, "file", "f", "", "Path to a JSON file with the container's settings (- for stdin)")
	opts.register(command, "")
	command.Flags().StringVar(&opts.domainname, "domainname", "", "Container domain name")
	command.Flags().StringSliceVar(&opts.expose, "expose", nil, "Port to expose without publishing it (PORT[/PROTOCOL], repeatable)")
	command.Flags().BoolVarP(&opts.publishAll, "publish-all", "P", false, "Publish every exposed port on a free host port")
	command.Flags().BoolVarP(&opts.tty, "tty", "t", false, "Allocate a terminal")
	command.Flags().BoolVarP(&opts.stdin, "interactive", "i", false, "Keep stdin open")
	return command
}

func mergeFields(base, added map[string]any) map[string]any {
	merged := make(map[string]any, len(base)+len(added))
	maps.Copy(merged, base)
	maps.Copy(merged, added)
	return merged
}

func parseLabels(values []string) map[string]string {
	labels := make(map[string]string, len(values))
	for _, value := range values {
		key, text, _ := strings.Cut(value, "=")
		labels[key] = text
	}
	return labels
}

func mergeEnvironment(current, changes, removed []string) []string {
	merged := slices.Clone(current)
	for _, change := range changes {
		key, _, _ := strings.Cut(change, "=")
		index := slices.IndexFunc(merged, func(entry string) bool { return entry == key || strings.HasPrefix(entry, key+"=") })
		if index < 0 {
			merged = append(merged, change)
			continue
		}
		merged[index] = change
	}
	return slices.DeleteFunc(merged, func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return slices.Contains(removed, key)
	})
}

func newEditCmd() *cobra.Command {
	var opts struct {
		file        string
		unsetEnv    []string
		unsetLabels []string
		configFlags
		clearHealthcheck bool
	}
	command := &cobra.Command{
		Use:   "edit <container-id|name>",
		Short: "Edit a container's configuration",
		Long: "Change a container's settings. Arcane deletes the container and creates it again with the new settings, so files written inside it and outside a volume are lost.\n\n" +
			"Without flags, this prints the current settings as JSON. Save them to a file, edit it, and apply it with --file.\n" +
			"--env-var and --label keep the other variables and labels. The other list flags replace the whole list.",
		Example: "  arcane-cli containers edit web --memory 1g --restart always\n" +
			"  arcane-cli containers edit web --env-var LOG_LEVEL=debug --env-rm OLD_SETTING\n" +
			"  arcane-cli containers edit web > web.json && arcane-cli containers edit web --file web.json",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			fields, err := opts.fields(cmd)
			if err != nil {
				return err
			}
			if host, ok := fields["hostConfig"].(map[string]any); ok && host["networkMode"] != nil {
				return errors.New("an existing container cannot switch to host, none or another container's network; create a new one instead")
			}
			delete(fields, "environment")
			changesEnv := cmd.Flags().Changed("env-var") || cmd.Flags().Changed("env-rm")
			changesLabels := cmd.Flags().Changed("label") || cmd.Flags().Changed("label-rm")
			changed := len(fields) > 0 || changesEnv || changesLabels || opts.clearHealthcheck
			if changed && opts.file != "" {
				return errors.New("--file cannot be combined with other settings")
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			resolved, _, err := ContainerRef.Resolve(cmd.Context(), c, args[0], false)
			if err != nil {
				return err
			}

			var body types.ContainerEdit
			switch {
			case opts.file != "":
				data, readErr := cmdutil.ReadInput(cmd, opts.file, "container file")
				if readErr != nil {
					return readErr
				}
				var networks struct {
					Networks map[string]types.ContainerEndpointSettingsCreate `json:"networks"`
				}
				if readErr = errors.Join(json.Unmarshal(data, &body), json.Unmarshal(data, &networks)); readErr != nil {
					return fmt.Errorf("failed to parse container file: %w", readErr)
				}
				if body.NetworkingConfig == nil && networks.Networks != nil {
					body.NetworkingConfig = &types.ContainerNetworkingConfigCreate{EndpointsConfig: networks.Networks}
				}
			case !changed:
				return printEditConfig(cmd, c, resolved.ID)
			default:
				config, configErr := c.GetJSON[types.ContainerEditConfig](cmd.Context(), clitypes.ContainerConfig(c.EnvID(), resolved.ID))
				if configErr != nil {
					return fmt.Errorf("failed to read the container's settings: %w", configErr)
				}
				current := config.Data
				if changesEnv {
					fields["environment"] = mergeEnvironment(current.Environment, opts.env, opts.unsetEnv)
				}
				if changesLabels {
					labels := make(map[string]string, len(current.Labels))
					maps.Copy(labels, current.Labels)
					maps.Copy(labels, parseLabels(opts.labels))
					maps.DeleteFunc(labels, func(key, _ string) bool { return slices.Contains(opts.unsetLabels, key) })
					fields["labels"] = labels
				}
				body = types.ContainerEdit{
					Healthcheck:      kit.Ternary(fields["healthcheck"] != nil, current.Healthcheck, nil),
					ClearHealthcheck: opts.clearHealthcheck,
				}
				host, _ := fields["hostConfig"].(map[string]any)
				if policy, ok := host["restartPolicy"].(map[string]any); ok {
					host["restartPolicy"] = mergeFields(map[string]any{
						"name":              cmp.Or(current.HostConfig.RestartPolicy.Name, "no"),
						"maximumRetryCount": kit.Ternary(policy["name"] == nil, current.HostConfig.RestartPolicy.MaximumRetryCount, 0),
					}, policy)
				}
				if applyErr := applyFields(fields, &body); applyErr != nil {
					return applyErr
				}
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ContainerDetails]{
				Method:         http.MethodPut,
				Path:           clitypes.ContainerConfig(c.EnvID(), resolved.ID),
				Body:           body,
				Timeout:        30 * time.Minute,
				FailureMessage: "failed to edit container",
				Render: func(data types.ContainerDetails) error {
					output.Success("Container %s edited", containerDisplayName(resolved))
					output.KeyValue("New ID", data.ID)
					return nil
				},
			})
		},
	}
	command.Flags().StringVarP(&opts.file, "file", "f", "", "Path to a JSON file with the changed settings (- for stdin)")
	opts.register(command, "; replaces the current list")
	command.Flags().StringSliceVar(&opts.unsetEnv, "env-rm", nil, "Environment variable to remove (repeatable)")
	cmdutil.AliasFlags(command, map[string]string{"unset-env": "env-rm", "unset-label": "label-rm"})
	command.Flags().StringSliceVar(&opts.unsetLabels, "label-rm", nil, "Label to remove (repeatable)")
	command.Flags().BoolVar(&opts.clearHealthcheck, "clear-healthcheck", false, "Go back to the image's own health check")
	return command
}
