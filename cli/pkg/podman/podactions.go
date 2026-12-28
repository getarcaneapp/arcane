package podman

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/internal/runtime"
	internaltypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func newPodKillCmd() *cobra.Command {
	var opts struct {
		signal string
		force  bool
	}
	cmd := &cobra.Command{
		Use:          "kill <pod>",
		Short:        "Send a signal to every container in a pod",
		Long:         "Send a signal to every container in a pod. The default, SIGKILL, stops them at once, so they lose whatever they have not written to disk. Use stop for a clean shutdown.",
		Example:      "  arcane-cli podman pods kill web\n  arcane-cli podman pods kill web --signal SIGHUP",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: fmt.Sprintf("Send %s to every container in pod %s? A killed container loses whatever it has not written to disk.", opts.signal, args[0]),
				Force: opts.force,
			})
			if err != nil || !confirmed {
				return err
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
				Method:         http.MethodPost,
				Path:           internaltypes.PodmanPodAction(c.EnvID(), args[0], "kill"),
				Body:           types.PodActionRequest{Signal: opts.signal},
				FailureMessage: "failed to kill pod",
				Render: func(types.MessageResponse) error {
					output.Success("Sent %s to pod %s", opts.signal, args[0])
					return nil
				},
			})
		},
	}
	cmdutil.SetResource(podRef, cmd)
	cmd.Flags().StringVar(&opts.signal, "signal", "SIGKILL", "Signal to send, such as SIGTERM or SIGHUP")
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return cmd
}

func newPodPruneCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:          "prune",
		Short:        "Delete every stopped pod and its containers",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: "Delete every stopped pod and its containers? They cannot be restored.",
				Force: force,
			})
			if err != nil || !confirmed {
				return err
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.PodPruneReport]{
				Method:         http.MethodPost,
				Path:           internaltypes.PodmanPodsPrune(c.EnvID()),
				FailureMessage: "failed to prune pods",
				Render: func(deleted []types.PodPruneReport) error {
					if len(deleted) == 0 {
						output.Info("No stopped pods to delete")
						return nil
					}
					ids := make([]string, len(deleted))
					for i, pod := range deleted {
						ids[i] = pod.ID[:min(len(pod.ID), 12)]
					}
					output.Success("%s pruned", output.Count(len(deleted), "stopped pods"))
					output.KeyValue("Deleted", ids)
					return nil
				},
			})
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")
	cmdutil.SetScope(cmdutil.ScopeAll, cmd)
	return cmd
}

func newPodStatsCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "stats [pod]...",
		Short:        "Show CPU, memory and network use of pods",
		Long:         "Show one sample of the CPU, memory, network and disk use of every container in the given pods, or in all pods.",
		Example:      "  arcane-cli podman pods stats\n  arcane-cli podman pods stats web api",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			app, _ := runtime.From(cmd.Context())
			if len(args) == 0 && app.AllEnvironments() {
				if err := selectPodmanAgents(cmd, args); err != nil {
					return err
				}
				return cmdutil.RunEnvironments(cmd, args, showPodStats, false)
			}
			if app.AllEnvironments() {
				defer app.SelectEnvironment("")
			}
			return showPodStats(cmd, args)
		},
	}
}

func showPodStats(cmd *cobra.Command, args []string) error {
	c, err := cmdutil.ClientFromCommand(cmd)
	if err != nil {
		return err
	}
	names := make([]string, len(args))
	for i, arg := range args {
		pod, _, resolveErr := podRef.Resolve(cmd.Context(), c, arg, cmdutil.AllowPrompt(cmd))
		if resolveErr != nil {
			return resolveErr
		}
		names[i] = pod.Name
	}
	path := internaltypes.PodmanPodsStats(c.EnvID())
	if len(names) > 0 {
		path += "?" + url.Values{"names": {strings.Join(names, ",")}}.Encode()
	}
	pods, err := c.GetJSON[[]types.Pod](cmd.Context(), fmt.Sprintf("%s?limit=%d", internaltypes.PodmanPods(c.EnvID()), cmdutil.ShowAllLimit))
	if err != nil {
		return fmt.Errorf("failed to list pods: %w", err)
	}
	return cmdutil.Run(cmd, c, cmdutil.Spec[[]types.PodStats]{
		Method:         http.MethodGet,
		Path:           path,
		FailureMessage: "failed to read pod stats",
		Render: func(stats []types.PodStats) error {
			rows := make([][]string, len(stats))
			for i, sample := range stats {
				pod := sample.Pod
				for _, item := range pods.Data {
					if strings.HasPrefix(item.ID, sample.Pod) {
						pod = item.Name
					}
				}
				rows[i] = []string{
					pod,
					sample.Name,
					sample.CPU,
					sample.MemUsage,
					sample.NetIO,
					sample.BlockIO,
					sample.PIDS,
				}
			}
			return cmdutil.PrintTable(cmd, []string{"POD", "CONTAINER", "CPU", "MEMORY", "NET IN / OUT", "DISK READ / WRITE", "PIDS"}, rows, cmdutil.TableSummary{Resource: "containers"})
		},
	})
}

func newPodTopCmd() *cobra.Command {
	var psArgs string
	cmd := &cobra.Command{
		Use:          "top <pod>",
		Aliases:      []string{"processes"},
		Short:        "List the processes running in a pod",
		Example:      "  arcane-cli podman pods top web\n  arcane-cli podman pods top web --ps-args pid,user,args",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			path := internaltypes.PodmanPodTop(c.EnvID(), args[0])
			if psArgs != "" {
				path += "?" + url.Values{"psArgs": {psArgs}}.Encode()
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.PodTop]{
				Method:         http.MethodGet,
				Path:           path,
				FailureMessage: "failed to list pod processes",
				Render: func(top types.PodTop) error {
					return cmdutil.PrintTable(cmd, top.Titles, top.Processes, cmdutil.TableSummary{Resource: "processes"})
				},
			})
		},
	}
	cmdutil.SetResource(podRef, cmd)
	cmd.Flags().StringVar(&psArgs, "ps-args", "", "Columns to show, such as pid,user,args,etime")
	return cmd
}
