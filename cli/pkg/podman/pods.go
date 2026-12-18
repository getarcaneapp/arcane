package podman

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/ofkm/cli"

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
	ListCmd:           "arcane podman pods list",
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

func newPodsCmd() *cli.Command {
	commands := cli.Commands{
		newPodListCmd(),
		newPodInspectCmd(),
		newPodCreateCmd(),
		newPodDeleteCmd(),
	}
	for _, action := range []struct{ name, verb string }{
		{name: "start", verb: "Start"},
		{name: "stop", verb: "Stop"},
		{name: "restart", verb: "Restart"},
	} {
		actionCmd := &cli.Command{
			Name:     action.name,
			Usage:    "<pod>",
			Synopsis: action.verb + " a pod",
			Flags: kit.Ternary(action.name == "stop", cli.Flags{
				cli.Flag[int]{Name: "timeout", Short: "t", Default: 10, Usage: "Seconds to wait before killing the pod"},
			}, nil),
			Before: cmdutil.ExactArgs(1),
			Run: func(cmd *cli.Context) error {
				c, err := cmdutil.ClientFromCommand(cmd)
				if err != nil {
					return err
				}

				return cmdutil.Run(cmd, c, cmdutil.Spec[types.MessageResponse]{
					Method:         http.MethodPost,
					Path:           internaltypes.PodmanPodAction(c.EnvID(), cmd.Args[0], action.name),
					Body:           types.PodActionRequest{Timeout: kit.Ternary(cmd.Flags.IsSet("timeout"), new(cmd.Flag[int]("timeout")), nil)},
					FailureMessage: "failed to " + action.name + " pod",
					Render: func(types.MessageResponse) error {
						output.Success("Pod %s: %s completed", cmd.Args[0], action.name)
						return nil
					},
				})
			},
		}
		cmdutil.SetResource(podRef, actionCmd)
		commands = append(commands, actionCmd)
	}
	return &cli.Command{
		Name:     "pods",
		Aliases:  []string{"pod"},
		Synopsis: "Manage Podman pods",
		Commands: commands,
	}
}

func newPodListCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List pods",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of pods to show"},
			cli.Flag[int]{Name: "start", Usage: cmdutil.StartFlagUsage},
			cli.Flag[bool]{Name: "all", Short: "a", Usage: cmdutil.AllFlagUsage},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				limit int
				start int
				all   bool
			}{
				limit: cmd.Flag[int]("limit"),
				start: cmd.Flag[int]("start"),
				all:   cmd.Flag[bool]("all"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.Pod]{
				Resource: "pods",
				Endpoint: internaltypes.PodmanPods(c.EnvID()),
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
						output.TintStatus(pod.Status),
						strconv.Itoa(len(pod.Containers)),
						pod.Created.Format("2006-01-02 15:04"),
					}
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newPodInspectCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "inspect",
		Aliases:  []string{"get"},
		Synopsis: "Show pod details",
		Usage:    "<pod>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.PodInspect]{
				Method:         http.MethodGet,
				Path:           internaltypes.PodmanPod(c.EnvID(), cmd.Args[0]),
				FailureMessage: "failed to inspect pod",
				Render: func(data types.PodInspect) error {
					output.Header("Pod Details")
					output.KeyValue("ID", data.ID)
					output.KeyValue("Name", data.Name)
					output.KeyValue("State", output.TintStatus(data.State))
					output.KeyValue("Created", data.Created.Format("2006-01-02 15:04"))
					output.KeyValue("Hostname", cmp.Or(data.Hostname, "-"))
					output.KeyValue("Infra container", cmp.Or(data.InfraContainerID[:min(len(data.InfraContainerID), 12)], "-"))
					output.KeyValue("Shared namespaces", cmp.Or(strings.Join(data.SharedNamespaces, ", "), "-"))
					output.KeyValue("Containers", data.NumContainers)
					if len(data.Containers) == 0 {
						return nil
					}
					rows := make([][]string, len(data.Containers))
					for i, container := range data.Containers {
						rows[i] = []string{container.ID[:min(len(container.ID), 12)], container.Name, output.TintStatus(container.State)}
					}
					return cmdutil.PrintTable(cmd, []string{"ID", "NAME", "STATE"}, rows)
				},
			})
		},
	}
	cmdutil.SetResource(podRef, cmd)
	return cmd
}

func newPodDeleteCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "delete",
		Aliases:  []string{"rm", "remove"},
		Synopsis: "Delete a pod",
		Usage:    "<pod>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Stop and remove running containers and skip the confirmation prompt"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				force bool
			}{
				force: cmd.Flag[bool]("force"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Are you sure you want to delete pod %s?", cmd.Args[0]),
				Path:           cmdutil.AppendQuery(internaltypes.PodmanPod(c.EnvID(), cmd.Args[0]), url.Values{"force": []string{strconv.FormatBool(opts.force)}}),
				FailureMessage: "failed to delete pod",
				SuccessMessage: fmt.Sprintf("Pod %s deleted successfully", cmd.Args[0]),
			})
		},
	}
	cmdutil.SetResource(podRef, cmd)
	return cmd
}
