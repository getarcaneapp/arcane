package containers

import (
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"
	"kit.getarcane.app/docker"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/help"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	createOptions struct {
		file       string
		name       string
		image      string
		restart    string
		hostname   string
		user       string
		workdir    string
		entrypoint string
		cmd        string
		env        []string
		port       []string
		volume     []string
		label      []string
		network    []string
		memory     int64
		cpus       float64
		privileged bool
	}
)

var ContainerRef = cmdutil.ResourceRef[types.ContainerDetails, types.ContainerSummary]{
	EnvironmentScoped: true,
	Singular:          "container",
	Plural:            "containers",
	IDHint:            "the container ID",
	ListCmd:           "arcane containers list",
	GetPath:           clitypes.Container,
	ListPath:          clitypes.Containers,
	Matches: func(item types.ContainerSummary, identifierLower, original string) bool {
		return strings.Contains(strings.ToLower(item.ID), identifierLower) ||
			strings.Contains(strings.ToLower(item.Image), identifierLower) ||
			slices.ContainsFunc(item.Names, func(name string) bool {
				trimmedName := strings.TrimPrefix(name, "/")
				return strings.Contains(strings.ToLower(trimmedName), identifierLower) || strings.EqualFold(trimmedName, original) || strings.EqualFold(name, original)
			})
	},
	Label: func(item types.ContainerSummary) string {
		name := cmp.Or(docker.ContainerNameFromNames(item.Names), item.ID[:min(len(item.ID), 12)])
		image := cmp.Or(item.Image, "<unknown>")
		state := cmp.Or(item.State, "unknown")
		return fmt.Sprintf("%s (%s, %s)", name, item.ID[:min(len(item.ID), 12)], image+" / "+state)
	},
	Promote: func(summary types.ContainerSummary) *types.ContainerDetails {
		return &types.ContainerDetails{ID: summary.ID, Name: docker.ContainerNameFromNames(summary.Names)}
	},
	IDOf:         func(item types.ContainerSummary) string { return item.ID },
	IdentifierOf: func(details types.ContainerDetails) string { return details.ID },
}

func Command() *cli.Command {
	command := &cli.Command{
		Name:     "containers",
		Aliases:  []string{"container", "c"},
		Synopsis: "Manage containers",
		Commands: cli.Commands{
			newContainerListCmd(false),
			newContainerListCmd(true),
			newGetCmd(),
			newStartCmd(),
			newStopCmd(),
			newRestartCmd(),
			newUpdateCmd(),
			newRedeployCmd(),
			newDeleteCmd(),
			newCountsCmd(),
			newCreateCmd(),
			newKillCmd(),
			newPauseCmd(),
			newUnpauseCmd(),
			newCommitCmd(),
			newEditCmd(),
			newAutoUpdateCmd(),
		},
	}
	cmdutil.SetScope(cmdutil.ScopeResource, command)
	return command
}

func newContainerListCmd(updatesOnly bool) *cli.Command {
	flags := cli.Flags{
		cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of containers to show"},
		cli.Flag[int]{Name: "start", Usage: cmdutil.StartFlagUsage},
		cli.Flag[bool]{Name: "all", Short: "a", Usage: cmdutil.AllFlagUsage},
	}
	if !updatesOnly {
		flags = append(flags,
			cmdutil.Enum(cli.Flag[string]{Name: "updates", Usage: "Filter by update status"}, "has_update", "up_to_date", "error", "unknown"),
			cmdutil.Enum(cli.Flag[string]{Name: "standalone", Usage: "Filter standalone containers only"}, "true", "false"),
			cli.Flag[string]{Name: "label", Usage: "Filter by label (key or key=value)"},
			cli.Flag[bool]{Name: "include-hidden", Usage: "Include hidden containers"},
			cli.Flag[bool]{Name: "include-internal", Usage: "Include Arcane-internal containers"},
		)
	}
	command := &cli.Command{
		Name:     kit.Ternary(updatesOnly, "updates", "list"),
		Aliases:  kit.Ternary(updatesOnly, []string(nil), []string{"ls"}),
		Synopsis: kit.Ternary(updatesOnly, "List containers with available updates", "List containers"),
		Flags:    flags,
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				updatesFilter string
				standalone    string
				labelFilter   string
				limit         int
				start         int
				all           bool
				include       bool
				includeHidden bool
			}{
				updatesFilter: cmd.Flag[string]("updates"),
				standalone:    cmd.Flag[string]("standalone"),
				labelFilter:   cmd.Flag[string]("label"),
				limit:         cmd.Flag[int]("limit"),
				start:         cmd.Flag[int]("start"),
				all:           cmd.Flag[bool]("all"),
				include:       cmd.Flag[bool]("include-internal"),
				includeHidden: cmd.Flag[bool]("include-hidden"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			query := url.Values{}
			if opts.standalone != "" {
				query.Set("standalone", opts.standalone)
			}
			if opts.includeHidden {
				query.Set("includeHidden", "true")
			}
			if opts.include {
				query.Set("include", "true")
			}
			updatesFilter := kit.Ternary(updatesOnly, "has_update", strings.TrimSpace(opts.updatesFilter))
			if updatesFilter != "" {
				query.Set("updates", updatesFilter)
			}
			if labelFilter := strings.TrimSpace(opts.labelFilter); labelFilter != "" {
				query.Set("label", labelFilter)
			}

			if updatesFilter != "" && !cmdutil.JSONOutputEnabled(cmd) {
				output.Header("Container Updates")
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.ContainerSummary]{
				Resource: "containers",
				Endpoint: clitypes.Containers(c.EnvID()),
				Params:   cmdutil.ListParams{Resource: "containers", Limit: opts.limit, FallbackDefault: 20, Start: opts.start, All: opts.all},
				Query:    query,
				Headers:  kit.Ternary(updatesFilter != "", []string{"ID", "NAME", "IMAGE", "STATE", "UPDATES", "LATEST"}, []string{"ID", "NAME", "IMAGE", "STATE", "STATUS"}),
				Row: func(item types.ContainerSummary) []string {
					if updatesFilter == "" {
						return []string{
							item.ID[:min(len(item.ID), 12)],
							docker.ContainerNameFromNames(item.Names),
							item.Image,
							item.State,
							item.Status,
						}
					}
					status, latest := "unknown", "-"
					if item.UpdateInfo != nil {
						switch {
						case item.UpdateInfo.Error != "":
							status = "error"
						case item.UpdateInfo.Blocked:
							status = types.UpdaterStatusBlocked
						case item.UpdateInfo.HasUpdate:
							status = "has_update"
						default:
							status = "up_to_date"
						}
						switch {
						case strings.TrimSpace(item.UpdateInfo.LatestVersion) != "":
							latest = item.UpdateInfo.LatestVersion
						case strings.TrimSpace(item.UpdateInfo.LatestDigest) != "":
							latest = item.UpdateInfo.LatestDigest
						}
					}
					return []string{
						item.ID[:min(len(item.ID), 12)],
						docker.ContainerNameFromNames(item.Names),
						item.Image,
						item.State,
						status,
						latest,
					}
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeMerged, command)

	return command
}

func newGetCmd() *cli.Command {
	return &cli.Command{
		Name:     "get",
		Synopsis: "Get detailed container information",
		Usage:    "<container-id|name>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, err := ContainerRef.Fetch(cmd.Ctx, c, cmd.Args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(resolved)
			}

			output.Header("Container Details")
			output.KeyValue("ID", resolved.ID)
			output.KeyValue("Name", resolved.Name)
			output.KeyValue("Image", resolved.Image)
			output.KeyValue("State", fmt.Sprintf("%s (Running: %v)", resolved.State.Status, resolved.State.Running))
			output.KeyValue("Created", resolved.Created)
			return nil
		},
	}
}

func newStartCmd() *cli.Command {
	return &cli.Command{
		Name:     "start",
		Synopsis: "Start a container",
		Usage:    "<container-id|name>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ContainerRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.ContainerAction(c.EnvID(), resolved.ID, "start"),
				FailureMessage: "failed to start container",
				Render: func(types.MessageResponse) error {
					output.Success("Container %s started successfully", containerDisplayName(resolved))
					return nil
				},
			})
		},
	}
}

func newStopCmd() *cli.Command {
	return &cli.Command{
		Name:     "stop",
		Synopsis: "Stop a container",
		Usage:    "<container-id|name>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ContainerRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.ContainerAction(c.EnvID(), resolved.ID, "stop"),
				FailureMessage: "failed to stop container",
				Render: func(types.MessageResponse) error {
					output.Success("Container %s stopped successfully", containerDisplayName(resolved))
					return nil
				},
			})
		},
	}
}

func newRestartCmd() *cli.Command {
	return &cli.Command{
		Name:     "restart",
		Synopsis: "Restart a container",
		Usage:    "<container-id|name>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ContainerRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.ContainerAction(c.EnvID(), resolved.ID, "restart"),
				FailureMessage: "failed to restart container",
				Render: func(types.MessageResponse) error {
					output.Success("Container %s restarted successfully", containerDisplayName(resolved))
					return nil
				},
			})
		},
	}
}

func newUpdateCmd() *cli.Command {
	return &cli.Command{
		Name:     "update",
		Synopsis: "Update a container",
		Usage:    "<container-id|name>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ContainerRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}

			// This route is served by the updater handler, so it answers with an
			// updater.Result rather than a container.ActionResult.
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.UpdaterResult]{
				Method:         http.MethodPost,
				Path:           clitypes.ContainerUpdate(c.EnvID(), resolved.ID),
				FailureMessage: "failed to update container",
				Render: func(types.UpdaterResult) error {
					output.Success("Container %s updated successfully", containerDisplayName(resolved))
					return nil
				},
				Timeout: 30 * time.Minute,
			})
		},
	}
}

func newRedeployCmd() *cli.Command {
	return &cli.Command{
		Name:     "redeploy",
		Synopsis: "Redeploy a container (pull image and recreate)",
		Usage:    "<container-id|name>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ContainerRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ContainerDetails]{
				Method:         http.MethodPost,
				Path:           clitypes.ContainerRedeploy(c.EnvID(), resolved.ID),
				FailureMessage: "failed to redeploy container",
				Render: func(types.ContainerDetails) error {
					output.Success("Container %s redeployed successfully", containerDisplayName(resolved))
					return nil
				},
				Timeout: 30 * time.Minute,
			})
		},
	}
}

func newDeleteCmd() *cli.Command {
	command := &cli.Command{
		Name:     "delete",
		Aliases:  []string{"rm", "remove"},
		Synopsis: "Delete a container",
		Usage:    "<container-id|name>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Force removal of a running container and skip the confirmation prompt"},
			cli.Flag[bool]{Name: "volumes", Usage: "Remove anonymous volumes associated with the container"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				deleteVolumes bool
				force         bool
			}{
				force:         cmd.Flag[bool]("force"),
				deleteVolumes: cmd.Flag[bool]("volumes"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			resolved, _, err := ContainerRef.Resolve(cmd.Ctx, c, cmd.Args[0], false)
			if err != nil {
				return err
			}

			displayName := containerDisplayName(resolved)

			query := url.Values{
				"force":   {strconv.FormatBool(opts.force)},
				"volumes": {strconv.FormatBool(opts.deleteVolumes)},
			}
			path := clitypes.Container(c.EnvID(), resolved.ID) + "?" + query.Encode()
			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Are you sure you want to delete container %s?", displayName),
				Path:           path,
				FailureMessage: "failed to delete container",
				SuccessMessage: fmt.Sprintf("Container %s deleted successfully", displayName),
			})
		},
	}
	return command
}

func newCountsCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "counts",
		Synopsis: "Get container status counts",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ContainerStatusCounts]{
				Method:         http.MethodGet,
				Path:           clitypes.ContainersCounts(c.EnvID()),
				FailureMessage: "failed to get container counts",
				Render: func(data types.ContainerStatusCounts) error {
					output.Header("Container Status Counts")
					output.KeyValue("Running", data.RunningContainers)
					output.KeyValue("Stopped", data.StoppedContainers)
					output.KeyValue("Total", data.TotalContainers)
					output.KeyValue("Unhealthy", data.UnhealthyContainers)
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newCreateCmd() *cli.Command {
	command := &cli.Command{
		Name:     "create",
		Synopsis: "Create a new container",
		Help:     "Create a new container" + help.Examples + "  arcane containers create --name web --image nginx --env-var KEY=VALUE\n  arcane containers create --name web --image nginx -e KEY=VALUE",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "file", Short: "f", Usage: "JSON config file for container creation"},
			cli.Flag[string]{Name: "name", Usage: "Container name"},
			cli.Flag[string]{Name: "image", Usage: "Docker image"},
			cli.Flag[[]string]{Name: "env-var", Short: "e", Usage: "Environment variable (KEY=VALUE)"},
			cli.Flag[[]string]{Name: "port", Short: "p", Usage: "Port mapping (HOST:CONTAINER)"},
			cli.Flag[[]string]{Name: "volume", Short: "v", Usage: "Volume mount (SRC:DST)"},
			cli.Flag[[]string]{Name: "label", Short: "l", Usage: "Label (KEY=VALUE)"},
			cli.Flag[[]string]{Name: "network", Usage: "Networks to connect to"},
			cmdutil.Enum(cli.Flag[string]{Name: "restart", Usage: "Restart policy"}, "no", "always", "unless-stopped", "on-failure"),
			cli.Flag[int64]{Name: "memory", Usage: "Memory limit in bytes"},
			cli.Flag[float64]{Name: "cpus", Usage: "Number of CPUs"},
			cli.Flag[bool]{Name: "privileged", Usage: "Run in privileged mode"},
			cli.Flag[string]{Name: "hostname", Usage: "Container hostname"},
			cli.Flag[string]{Name: "user", Usage: "User to run as"},
			cli.Flag[string]{Name: "workdir", Usage: "Working directory"},
			cli.Flag[string]{Name: "entrypoint", Usage: "Entrypoint command"},
			cli.Flag[string]{Name: "cmd", Usage: "Command to run"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := createOptions{
				file:       cmd.Flag[string]("file"),
				name:       cmd.Flag[string]("name"),
				image:      cmd.Flag[string]("image"),
				restart:    cmd.Flag[string]("restart"),
				hostname:   cmd.Flag[string]("hostname"),
				user:       cmd.Flag[string]("user"),
				workdir:    cmd.Flag[string]("workdir"),
				entrypoint: cmd.Flag[string]("entrypoint"),
				cmd:        cmd.Flag[string]("cmd"),
				env:        cmd.Flag[[]string]("env-var"),
				port:       cmd.Flag[[]string]("port"),
				volume:     cmd.Flag[[]string]("volume"),
				label:      cmd.Flag[[]string]("label"),
				network:    cmd.Flag[[]string]("network"),
				memory:     cmd.Flag[int64]("memory"),
				cpus:       cmd.Flag[float64]("cpus"),
				privileged: cmd.Flag[bool]("privileged"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			c.SetTimeout(30 * time.Minute)

			req, requestErr := opts.request(cmd)
			if requestErr != nil {
				return requestErr
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ContainerCreated]{
				Method:         http.MethodPost,
				Path:           clitypes.Containers(c.EnvID()),
				Body:           req,
				FailureMessage: "failed to create container",
				Render: func(data types.ContainerCreated) error {
					output.Success("Container %s created successfully", data.Name)
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Name)
					output.KeyValue("Image", data.Image)
					output.KeyValue("Status", data.Status)
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, command)
	return command
}

func containerDisplayName(details *types.ContainerDetails) string {
	if details == nil {
		return ""
	}
	if strings.TrimSpace(details.Name) != "" {
		return details.Name
	}
	return details.ID[:min(len(details.ID), 12)]
}

func (opts *createOptions) request(cmd *cli.Context) (types.Container, error) {
	var req types.Container

	if opts.file != "" {
		filePath, absErr := filepath.Abs(opts.file)
		if absErr != nil {
			return req, fmt.Errorf("failed to read file %s: %w", opts.file, absErr)
		}
		data, readFileErr := acfs.Host{Special: true}.ReadFile(cmd.Ctx, filePath)
		if readFileErr != nil {
			return req, fmt.Errorf("failed to read file %s: %w", opts.file, readFileErr)
		}
		if unmarshalErr := json.Unmarshal(data, &req); unmarshalErr != nil {
			return req, fmt.Errorf("failed to parse config file: %w", unmarshalErr)
		}
	}

	if cmd.Flags.IsSet("name") {
		req.Name = opts.name
	}
	if cmd.Flags.IsSet("image") {
		req.Image = opts.image
	}
	if cmd.Flags.IsSet("env-var") {
		req.Env = opts.env
	}
	if cmd.Flags.IsSet("port") {
		req.Ports = make(map[string]string)
		for _, p := range opts.port {
			parts := strings.SplitN(p, ":", 2)
			if len(parts) == 2 {
				req.Ports[parts[1]] = parts[0]
			}
		}
	}
	if cmd.Flags.IsSet("volume") {
		req.Volumes = opts.volume
	}
	if cmd.Flags.IsSet("label") {
		req.Labels = make(map[string]string)
		for _, l := range opts.label {
			parts := strings.SplitN(l, "=", 2)
			if len(parts) == 2 {
				req.Labels[parts[0]] = parts[1]
			}
		}
	}
	if cmd.Flags.IsSet("network") {
		req.Networks = opts.network
	}
	if cmd.Flags.IsSet("restart") {
		req.RestartPolicy = opts.restart
	}
	if cmd.Flags.IsSet("memory") {
		req.Memory = opts.memory
	}
	if cmd.Flags.IsSet("cpus") {
		req.CPUs = opts.cpus
	}
	if cmd.Flags.IsSet("privileged") {
		req.Privileged = opts.privileged
	}
	if cmd.Flags.IsSet("hostname") {
		req.Hostname = opts.hostname
	}
	if cmd.Flags.IsSet("user") {
		req.User = opts.user
	}
	if cmd.Flags.IsSet("workdir") {
		req.WorkingDir = opts.workdir
	}
	if cmd.Flags.IsSet("entrypoint") {
		req.Entrypoint = []string{opts.entrypoint}
	}
	if cmd.Flags.IsSet("cmd") {
		req.Cmd = []string{opts.cmd}
	}

	if req.Name == "" {
		return req, errors.New("--name is required")
	}
	if req.Image == "" {
		return req, errors.New("--image is required")
	}
	return req, nil
}
