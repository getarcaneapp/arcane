package podman

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	internaltypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var podRef = cmdutil.ResourceRef[types.PodInspect, types.Pod]{
	EnvironmentScoped: true,
	Singular:          "pod",
	Plural:            "pods",
	IDHint:            "the pod ID",
	ListCmd:           "arcane-cli podman pods list",
	SearchCandidates: func(ctx context.Context, c *client.Client, identifier string) ([]types.Pod, error) {
		return searchPodman(ctx, c, internaltypes.PodmanPods(c.EnvID()), func(pod types.Pod) bool {
			return strings.EqualFold(pod.Name, identifier) || cmdutil.LooksLikeIDPrefix(strings.ToLower(identifier)) && strings.HasPrefix(pod.ID, strings.ToLower(identifier))
		})
	},
	Label: func(pod types.Pod) string {
		return fmt.Sprintf("%s (%s)", pod.Name, pod.ID[:min(len(pod.ID), 12)])
	},
	Promote: func(pod types.Pod) *types.PodInspect {
		return &types.PodInspect{
			ID:   pod.ID,
			Name: pod.Name,
		}
	},
	IdentifierOf: func(pod types.PodInspect) string {
		return pod.Name
	},
	Exact: func(pod types.Pod, identifierLower, original string) bool {
		return strings.EqualFold(pod.Name, original) || pod.ID == identifierLower
	},
}

func newPodsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "pods",
		Aliases: []string{"pod"},
		Short:   "Manage Podman pods",
	}
	cmd.AddCommand(
		newPodListCmd(),
		newPodInspectCmd(),
		newPodCreateCmd(),
		newPodDeleteCmd(),
		newPodKillCmd(),
		newPodPruneCmd(),
		newPodStatsCmd(),
		newPodTopCmd(),
	)
	for _, action := range []struct{ name, verb, done string }{
		{name: "start", verb: "Start", done: "started"},
		{name: "stop", verb: "Stop", done: "stopped"},
		{name: "restart", verb: "Restart", done: "restarted"},
		{name: "pause", verb: "Pause", done: "paused"},
		{name: "unpause", verb: "Unpause", done: "unpaused"},
	} {
		var timeout int
		actionCmd := &cobra.Command{
			Use:          action.name + " <pod>",
			Short:        action.verb + " a pod",
			Args:         cobra.ExactArgs(1),
			SilenceUsage: true,
			RunE: func(cmd *cobra.Command, args []string) error {
				c, err := cmdutil.ClientFromCommand(cmd)
				if err != nil {
					return err
				}

				return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
					Method:         http.MethodPost,
					Path:           internaltypes.PodmanPodAction(c.EnvID(), args[0], action.name),
					Body:           types.PodActionRequest{Timeout: kit.Ternary(cmd.Flags().Changed("timeout"), new(timeout), nil)},
					FailureMessage: "failed to " + action.name + " pod",
					Render: func(types.MessageResponse) error {
						output.Success("Pod %s %s", args[0], action.done)
						return nil
					},
				})
			},
		}
		cmdutil.SetResource(podRef, actionCmd)
		if action.name == "stop" {
			actionCmd.Flags().IntVarP(&timeout, "timeout", "t", 10, "Seconds to wait before killing the pod")
		}
		cmd.AddCommand(actionCmd)
	}
	return cmd
}

func newPodListCmd() *cobra.Command {
	var opts struct {
		cmdutil.SearchFlags
		limit int
		start int
		all   bool
	}
	cmd := &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List pods",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.Pod]{
				Resource: "pods",
				Endpoint: internaltypes.PodmanPods(c.EnvID()),
				Query:    opts.Query(),
				Params: cmdutil.ListParams{
					Resource:        "pods",
					Limit:           opts.limit,
					FallbackDefault: 20,
					Start:           opts.start,
					All:             opts.all,
				},
				Headers: []string{"ID", "NAME", "STATUS", "CONTAINERS", "CREATED"},
				Row: func(pod types.Pod) []string {
					return []string{
						pod.ID[:min(len(pod.ID), 12)],
						pod.Name,
						pod.Status,
						strconv.Itoa(len(pod.Containers)),
						output.Time(pod.Created),
					}
				},
			})
		},
	}
	cmd.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of pods to show")
	cmd.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	cmd.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	opts.Register(cmd, "name, ID, status or network", "name", "status", "created")
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newPodInspectCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "inspect <pod>",
		Aliases:      []string{"get"},
		Short:        "Show pod details",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.PodInspect]{
				Method:         http.MethodGet,
				Path:           internaltypes.PodmanPod(c.EnvID(), args[0]),
				FailureMessage: "failed to inspect pod",
				Render: func(data types.PodInspect) error {
					output.Header("Pod Details")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Name)
					output.KeyValue("State", data.State)
					output.KeyValue("Created", data.Created)
					output.KeyValue("Hostname", data.Hostname)
					output.KeyValue("Infra Container", data.InfraContainerID[:min(len(data.InfraContainerID), 12)])
					output.KeyValue("Shared Namespaces", data.SharedNamespaces)
					output.KeyValue("Restart Policy", data.RestartPolicy)
					output.KeyValue("Exit Policy", data.ExitPolicy)
					infra := kit.FromPtr(data.InfraConfig)
					output.KeyValue("Networks", infra.Networks)
					for _, port := range slices.Sorted(maps.Keys(infra.PortBindings)) {
						for _, binding := range infra.PortBindings[port] {
							output.KeyValue("Port", net.JoinHostPort(binding.HostIP, binding.HostPort)+" -> "+port)
						}
					}
					for _, mount := range data.Mounts {
						output.KeyValue("Mount", cmp.Or(mount.Name, mount.Source)+" -> "+mount.Destination+kit.Ternary(mount.RW, "", " (read-only)"))
					}
					if data.CPUQuota > 0 && data.CPUPeriod > 0 {
						output.KeyValue("CPU Limit", strconv.FormatFloat(float64(data.CPUQuota)/float64(data.CPUPeriod), 'g', 4, 64))
					}
					if data.MemoryLimit > 0 {
						output.KeyValue("Memory Limit", output.UnsignedBytes(data.MemoryLimit))
					}
					for _, key := range slices.Sorted(maps.Keys(data.Labels)) {
						output.KeyValue("Label", key+"="+data.Labels[key])
					}
					rows := make([][]string, len(data.Containers))
					for i, container := range data.Containers {
						rows[i] = []string{
							container.ID[:min(len(container.ID), 12)],
							container.Name,
							kit.Ternary(container.IsInfra, "(infra container)", container.Image),
							container.State,
						}
					}
					return cmdutil.PrintTable(cmd, []string{"ID", "NAME", "IMAGE", "STATE"}, rows, cmdutil.TableSummary{Resource: "containers"})
				},
			})
		},
	}
	cmdutil.SetResource(podRef, cmd)
	return cmd
}

func newPodDeleteCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	cmd := &cobra.Command{
		Use:          "delete <pod>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete a pod and its containers",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Delete pod %s and every container in it? Data in named volumes is kept.", args[0]),
				Path:           cmdutil.AppendQuery(internaltypes.PodmanPod(c.EnvID(), args[0]), url.Values{"force": []string{strconv.FormatBool(opts.force)}}),
				FailureMessage: "failed to delete pod",
				SuccessMessage: fmt.Sprintf("Pod %s deleted", args[0]),
			})
		},
	}
	cmdutil.SetResource(podRef, cmd)
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt and delete the pod even if its containers are running")
	return cmd
}
