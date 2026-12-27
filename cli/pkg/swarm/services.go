package swarm

import (
	"cmp"
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"net/http"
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

type (
	serviceAction struct {
		name   string
		action string
		short  string
		prompt string
		done   string
	}

	taskNames struct {
		names    map[string]string
		endpoint string
	}
)

var (
	serviceRef = cmdutil.ResourceRef[types.SwarmServiceSummary, types.SwarmServiceSummary]{
		EnvironmentScoped: true,
		Singular:          "service",
		Plural:            "services",
		IDHint:            "the service ID",
		ListCmd:           "arcane-cli swarm services list",
		ListPath:          clitypes.SwarmServices,
		Matches: func(service types.SwarmServiceSummary, identifierLower, original string) bool {
			return service.Name == original || len(identifierLower) >= 4 && strings.HasPrefix(service.ID, identifierLower)
		},
		Exact: func(service types.SwarmServiceSummary, identifierLower, original string) bool {
			return service.Name == original || service.ID == identifierLower
		},
		Label: func(service types.SwarmServiceSummary) string {
			return fmt.Sprintf("%s (%s)", service.Name, service.ID[:min(len(service.ID), 12)])
		},
		Promote:      func(service types.SwarmServiceSummary) *types.SwarmServiceSummary { return &service },
		IdentifierOf: func(service types.SwarmServiceSummary) string { return service.ID },
	}

	serviceSorts   = []string{"name", "stackName", "image", "mode", "replicas", "created", "updated"}
	serviceHeaders = []string{"ID", "NAME", "MODE", "REPLICAS", "IMAGE", "PORTS", "NODES"}
)

func newServicesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "services",
		Aliases: []string{"service"},
		Short:   "Manage swarm services",
	}
	cmd.AddCommand(
		newListCmd(listSpec[types.SwarmServiceSummary]{
			use:      "list",
			short:    "List swarm services",
			resource: "services",
			endpoint: agentEndpoint(clitypes.SwarmServices),
			sorts:    serviceSorts,
			headers:  serviceHeaders,
			row:      serviceRow,
		}),
		newServiceGetCmd(),
		newServiceCreateCmd(),
		newServiceUpdateCmd(),
		newServiceScaleCmd(),
		newServiceActionCmd(serviceAction{
			name:   "rollback",
			action: "rollback",
			short:  "Return a service to its previous settings",
			prompt: "Roll back service %s to its previous settings? Its tasks restart, and the current settings are replaced.",
			done:   "Service %s is rolling back",
		}),
		newServiceActionCmd(serviceAction{
			name:   "redeploy",
			action: "force-update",
			short:  "Restart a service on the newest image for its tag",
			prompt: "Redeploy service %s? All its tasks restart on the newest image for the current tag.",
			done:   "Service %s is redeploying",
		}),
		newServiceDeleteCmd(),
		newServiceLogsCmd(),
		newListCmd(listSpec[types.SwarmTaskSummary]{
			use:      "tasks <service>",
			short:    "List the tasks of a service",
			resource: "tasks",
			sorts:    taskSorts,
			headers:  taskHeaders,
			row:      taskRow,
			endpoint: func(cmd *cobra.Command, args []string) (*client.Client, string, error) {
				c, service, err := resolve(cmd, serviceRef, args[0])
				if err != nil {
					return nil, "", err
				}
				return c, clitypes.SwarmServiceTasks(c.EnvID(), service.ID), nil
			},
		}),
	)
	return cmd
}

func serviceRow(service types.SwarmServiceSummary) []string {
	image, _, _ := strings.Cut(service.Image, "@")
	ports := make([]string, len(service.Ports))
	for i, port := range service.Ports {
		ports[i] = formatPort(port.PublishedPort, port.TargetPort, port.Protocol)
	}
	return []string{
		service.ID[:min(len(service.ID), 12)],
		service.Name,
		service.Mode,
		fmt.Sprintf("%d/%d", service.RunningReplicas, service.Replicas),
		image,
		strings.Join(ports, ", "),
		strings.Join(service.Nodes, ", "),
	}
}

func formatPort(published, target uint32, protocol string) string {
	port := fmt.Sprintf("%d/%s", target, cmp.Or(protocol, "tcp"))
	if published == 0 {
		return port
	}
	return fmt.Sprintf("%d:%s", published, port)
}

func newServiceGetCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "get <service>",
		Aliases:      []string{"inspect"},
		Short:        "Show service details",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, summary, err := resolve(cmd, serviceRef, args[0])
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.SwarmServiceInspect]{
				Method:         http.MethodGet,
				Path:           clitypes.SwarmService(c.EnvID(), summary.ID),
				FailureMessage: "failed to read service " + summary.Name,
				Render: func(service types.SwarmServiceInspect) error {
					return printService(cmd, summary, service)
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func printService(cmd *cobra.Command, summary *types.SwarmServiceSummary, service types.SwarmServiceInspect) error {
	container := kit.FromPtr(service.Spec.TaskTemplate.ContainerSpec)
	limits := kit.FromPtr(kit.FromPtr(service.Spec.TaskTemplate.Resources).Limits)
	ports := make([]string, len(service.Endpoint.Ports))
	for i, port := range service.Endpoint.Ports {
		ports[i] = formatPort(port.PublishedPort, port.TargetPort, string(port.Protocol))
	}
	update := kit.FromPtr(service.UpdateStatus)
	output.Header("Service Details")
	printFields(
		[2]string{"ID", service.ID},
		[2]string{"Name", service.Spec.Name},
		[2]string{"Stack", summary.StackName},
		[2]string{"Mode", summary.Mode},
		[2]string{"Replicas", fmt.Sprintf("%d of %d running", summary.RunningReplicas, summary.Replicas)},
		[2]string{"Image", container.Image},
		[2]string{"Command", strings.Join(slices.Concat(container.Command, container.Args), " ")},
		[2]string{"User", container.User},
		[2]string{"Working directory", container.Dir},
		[2]string{"Ports", strings.Join(ports, ", ")},
		[2]string{"Nodes", strings.Join(service.Nodes, ", ")},
		[2]string{"Networks", strings.Join(summary.Networks, ", ")},
		[2]string{"Constraints", strings.Join(kit.FromPtr(service.Spec.TaskTemplate.Placement).Constraints, ", ")},
		[2]string{"CPU limit", kit.Ternary(limits.NanoCPUs > 0, strconv.FormatFloat(float64(limits.NanoCPUs)/1e9, 'f', -1, 64), "")},
		[2]string{"Memory limit", kit.Ternary(limits.MemoryBytes > 0, output.Bytes(limits.MemoryBytes), "")},
		[2]string{"Last update", cmp.Or(update.Message, strings.ReplaceAll(string(update.State), "_", " "))},
		[2]string{"Created", service.CreatedAt.Format(time.RFC3339)},
		[2]string{"Updated", service.UpdatedAt.Format(time.RFC3339)},
	)
	if len(container.Env) > 0 {
		output.Header("Environment")
		for _, env := range container.Env {
			key, value, _ := strings.Cut(env, "=")
			output.KeyValue(key, value)
		}
	}
	printLabels("Labels", service.Spec.Labels)
	if len(service.Mounts) == 0 {
		return nil
	}
	rows := make([][]string, len(service.Mounts))
	for i, mount := range service.Mounts {
		rows[i] = []string{mount.Type, mount.Source, mount.Target, kit.Ternary(mount.ReadOnly, "Yes", "No")}
	}
	output.Header("Mounts")
	return cmdutil.PrintTable(cmd, []string{"TYPE", "SOURCE", "TARGET", "READ ONLY"}, rows)
}

func encodeServiceSpec(spec mobySwarm.ServiceSpec) (jsontext.Value, error) {
	encoded, err := json.Marshal(types.SwarmServiceSpec(spec), jsonv1.FormatDurationAsNano(true))
	if err != nil {
		return nil, fmt.Errorf("failed to encode service settings: %w", err)
	}
	return encoded, nil
}

func newServiceCreateCmd() *cobra.Command {
	var opts serviceOptions
	cmd := &cobra.Command{
		Use:   "create <name> [-- command...]",
		Short: "Create a swarm service",
		Long: "Create a swarm service. --file takes a Docker service spec as JSON, or the output of `arcane-cli swarm services get --json`. " +
			"The other flags are applied on top of it.",
		Example: "  arcane-cli swarm services create web --image nginx:alpine --replicas 2 --port 8080:80\n" +
			"  arcane-cli swarm services create worker --image alpine:latest --network backend -- sleep infinity\n" +
			"  arcane-cli swarm services create web --file web.json",
		Args:         cobra.MinimumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			var spec mobySwarm.ServiceSpec
			if opts.file != "" {
				data, err := cmdutil.ReadInput(cmd, opts.file, "service settings")
				if err != nil {
					return err
				}
				if spec, err = decodeSpec[mobySwarm.ServiceSpec](data, "service settings"); err != nil {
					return err
				}
			}
			spec.Name = args[0]
			if spec.Mode == (mobySwarm.ServiceMode{}) || cmd.Flags().Changed("mode") {
				spec.Mode = serviceModes[opts.mode]()
			}
			if err := opts.apply(cmd, &spec, args[1:]); err != nil {
				return err
			}
			encoded, err := encodeServiceSpec(spec)
			if err != nil {
				return err
			}
			auth, err := opts.encodedAuth(cmd)
			if err != nil {
				return err
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.SwarmServiceCreateResponse]{
				Method: http.MethodPost,
				Path:   clitypes.SwarmServices(c.EnvID()),
				Body: types.SwarmServiceCreateRequest{
					Spec: encoded,
					Options: &types.SwarmServiceCreateOptions{
						EncodedRegistryAuth: auth,
						QueryRegistry:       !opts.noResolve,
					},
				},
				FailureMessage: "failed to create service " + args[0],
				Render: func(created types.SwarmServiceCreateResponse) error {
					output.Success("Service %s created", args[0])
					output.KeyValue("ID", created.ID)
					for _, warning := range created.Warnings {
						output.Warning("%s", warning)
					}
					return nil
				},
			})
		},
	}
	addServiceFlags(cmd, &opts)
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.mode, "mode", "", "replicated", "How tasks are spread; a job runs its tasks until they finish", "replicated", "global", "replicated-job", "global-job")
	cmd.MarkFlagsOneRequired("image", "file")
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func newServiceUpdateCmd() *cobra.Command {
	var opts serviceOptions
	var authFrom mobySwarm.RegistryAuthSource
	cmd := &cobra.Command{
		Use:   "update <service> [-- command...]",
		Short: "Change a swarm service",
		Long: "Change a swarm service. Each flag changes one setting and leaves the rest alone. " +
			"--env-var and --label add or change single entries; --port, --volume, --network and --constraint replace the whole list. " +
			"--file replaces all settings and accepts the output of `arcane-cli swarm services get --json`.",
		Example: "  arcane-cli swarm services update web --image nginx:1.29 --env-var MODE=prod\n" +
			"  arcane-cli swarm services get web --json > web.json\n  arcane-cli swarm services update web --file web.json",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				cmd.MarkFlagsOneRequired("file", "image", "replicas", "env-var", "env-rm", "label", "label-rm", "port", "publish-mode", "volume", "network", "constraint",
					"memory", "cpus", "hostname", "user", "workdir", "registry-auth-file", "registry-auth-from")
			}
			return cobra.MinimumNArgs(1)(cmd, args)
		},
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, service, err := resolve(cmd, serviceRef, args[0])
			if err != nil {
				return err
			}
			var version uint64
			var data []byte
			if opts.file != "" {
				if data, err = cmdutil.ReadInput(cmd, opts.file, "service settings"); err != nil {
					return err
				}
			} else {
				current, currentErr := c.GetJSON[jsontext.Value](cmd.Context(), clitypes.SwarmService(c.EnvID(), service.ID))
				if currentErr != nil {
					return fmt.Errorf("failed to read service %s: %w", service.Name, currentErr)
				}
				var inspected struct {
					Version mobySwarm.Version `json:"version"`
				}
				if decodeErr := json.Unmarshal(current.Data, &inspected); decodeErr != nil {
					return fmt.Errorf("failed to read service %s: %w", service.Name, decodeErr)
				}
				data, version = current.Data, inspected.Version.Index
			}
			spec, err := decodeSpec[mobySwarm.ServiceSpec](data, "service settings")
			if err != nil {
				return err
			}
			if applyErr := opts.apply(cmd, &spec, args[1:]); applyErr != nil {
				return applyErr
			}
			encoded, err := encodeServiceSpec(spec)
			if err != nil {
				return err
			}
			auth, err := opts.encodedAuth(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.SwarmServiceUpdateResponse]{
				Method: http.MethodPut,
				Path:   clitypes.SwarmService(c.EnvID(), service.ID),
				Body: types.SwarmServiceUpdateRequest{
					Spec:    encoded,
					Version: version,
					Options: &types.SwarmServiceUpdateOptions{
						EncodedRegistryAuth: auth,
						RegistryAuthFrom:    authFrom,
						QueryRegistry:       !opts.noResolve && (opts.file != "" || cmd.Flags().Changed("image")),
					},
				},
				FailureMessage: "failed to update service " + service.Name,
				Render: func(updated types.SwarmServiceUpdateResponse) error {
					output.Success("Service %s updated", service.Name)
					for _, warning := range updated.Warnings {
						output.Warning("%s", warning)
					}
					return nil
				},
			})
		},
	}
	addServiceFlags(cmd, &opts)
	cmdutil.EnumVarP(cmd, cmd.Flags(), &authFrom, "registry-auth-from", "", "", "Which saved registry login to use without --registry-auth-file",
		mobySwarm.RegistryAuthFromSpec, mobySwarm.RegistryAuthFromPreviousSpec)
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newServiceScaleCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "scale <service> <replicas>",
		Short:        "Change how many tasks a service runs",
		Example:      "  arcane-cli swarm services scale web 3",
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			replicas, err := strconv.ParseUint(args[1], 10, 64)
			if err != nil {
				return fmt.Errorf("replicas must be a whole number of 0 or more, not %q", args[1])
			}
			c, service, err := resolve(cmd, serviceRef, args[0])
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.SwarmServiceUpdateResponse]{
				Method:         http.MethodPatch,
				Path:           clitypes.SwarmService(c.EnvID(), service.ID),
				Body:           types.SwarmServiceScaleRequest{Replicas: replicas},
				FailureMessage: "failed to scale service " + service.Name,
				Render: func(updated types.SwarmServiceUpdateResponse) error {
					output.Success("Service %s scaled from %d to %d", service.Name, service.Replicas, replicas)
					for _, warning := range updated.Warnings {
						output.Warning("%s", warning)
					}
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newServiceActionCmd(action serviceAction) *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          action.name + " <service>",
		Short:        action.short,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, service, err := resolve(cmd, serviceRef, args[0])
			if err != nil {
				return err
			}
			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: fmt.Sprintf(action.prompt, service.Name), Force: force})
			if err != nil || !confirmed {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.SwarmServiceUpdateResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.SwarmServiceAction(c.EnvID(), service.ID, action.action),
				FailureMessage: fmt.Sprintf("failed to %s service %s", action.name, service.Name),
				Render: func(updated types.SwarmServiceUpdateResponse) error {
					output.Success(action.done, service.Name)
					for _, warning := range updated.Warnings {
						output.Warning("%s", warning)
					}
					return nil
				},
			})
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newServiceDeleteCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          "delete <service>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete a swarm service",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, service, err := resolve(cmd, serviceRef, args[0])
			if err != nil {
				return err
			}
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          force,
				Prompt:         fmt.Sprintf("Delete service %s? All its tasks stop and its settings are lost. Volumes are kept.", service.Name),
				Path:           clitypes.SwarmService(c.EnvID(), service.ID),
				FailureMessage: "failed to delete service " + service.Name,
				SuccessMessage: fmt.Sprintf("Service %s deleted", service.Name),
			})
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newServiceLogsCmd() *cobra.Command {
	var opts cmdutil.LogOptions
	cmd := &cobra.Command{
		Use:          "logs <service>",
		Short:        "Show the logs of every task of a service",
		Example:      "  arcane-cli swarm services logs web -f\n  arcane-cli swarm services logs web --since 10m --tail all",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, service, err := resolve(cmd, serviceRef, args[0])
			if err != nil {
				return err
			}
			tasks := &taskNames{
				endpoint: clitypes.SwarmServiceTasks(c.EnvID(), service.ID) + "?limit=-1",
				names:    map[string]string{},
			}
			return cmdutil.StreamLogs(cmd, c, cmdutil.LogStream{
				Edit:       func(line *types.LogMessage) { tasks.label(cmd, c, line) },
				Path:       clitypes.SwarmServiceLogsStream(c.EnvID(), service.ID),
				Kind:       "service",
				LogOptions: opts,
			})
		},
	}
	cmdutil.AddLogFlags(cmd, &opts)
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func (t *taskNames) label(cmd *cobra.Command, c *client.Client, line *types.LogMessage) {
	details, message, _ := strings.Cut(line.Message, " ")
	_, id, found := strings.Cut(details, "com.docker.swarm.task.id=")
	if !found {
		return
	}
	id, _, _ = strings.Cut(id, ",")
	if _, known := t.names[id]; !known {
		t.names[id] = id[:min(len(id), 12)]
		if tasks, err := c.GetJSON[[]types.SwarmTaskSummary](cmd.Context(), t.endpoint); err == nil {
			for _, task := range tasks.Data {
				name := task.ServiceName
				if task.Slot != 0 {
					name += "." + strconv.Itoa(task.Slot)
				}
				t.names[task.ID] = name + "@" + task.NodeName
			}
		}
	}
	line.Service, line.Message = t.names[id], message
}
