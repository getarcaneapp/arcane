package podman

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	internaltypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func newKubeCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "kube",
		Synopsis: "Play, tear down, and generate Kubernetes YAML",
		Commands: cli.Commands{
			newKubePlayCmd(),
			newKubeDownCmd(),
			newKubeGenerateCmd(),
		},
	}
	return cmd
}

func newKubePlayCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "play",
		Synopsis: "Create pods from Kubernetes YAML",
		Usage:    "<file>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "replace", Usage: "Replace existing pods and containers"},
			cli.Flag[bool]{Name: "no-start", Usage: "Create the pods without starting them"},
			cli.Flag[[]string]{Name: "network", Usage: "Network to attach the pods to (repeatable)"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				networks []string
				replace  bool
				noStart  bool
			}{
				replace:  cmd.Flag[bool]("replace"),
				noStart:  cmd.Flag[bool]("no-start"),
				networks: cmd.Flag[[]string]("network"),
			}

			kubePath, err := filepath.Abs(cmd.Args[0])
			if err != nil {
				return fmt.Errorf("failed to read kube YAML: %w", err)
			}
			content, err := acfs.Host{Special: true}.ReadFile(cmd.Ctx, kubePath)
			if err != nil {
				return fmt.Errorf("failed to read kube YAML: %w", err)
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.KubePlayReport]{
				Method: http.MethodPost,
				Path:   internaltypes.PodmanKube(c.EnvID(), "play"),
				Body: types.KubePlayRequest{
					YAML:     string(content),
					Start:    kit.Ternary(opts.noStart, new(false), nil),
					Replace:  opts.replace,
					Networks: opts.networks,
				},
				FailureMessage: "failed to play kube YAML",
				Render: func(data types.KubePlayReport) error {
					failed := slices.ContainsFunc(data.Pods, func(pod types.KubePlayPod) bool {
						return len(pod.ContainerErrors) > 0
					})
					if !failed {
						output.Success("Kube YAML played successfully")
					}
					for _, volume := range data.Volumes {
						output.KeyValue("Volume", volume.Name)
					}
					if len(data.Pods) == 0 {
						return nil
					}
					rows := make([][]string, len(data.Pods))
					for i, pod := range data.Pods {
						rows[i] = []string{
							pod.ID[:min(len(pod.ID), 12)],
							strconv.Itoa(len(pod.Containers)),
							strings.Join(pod.ContainerErrors, "; "),
						}
					}
					if printErr := cmdutil.PrintTable(cmd, []string{"POD", "CONTAINERS", "ERRORS"}, rows); printErr != nil {
						return printErr
					}
					if failed {
						return errors.New("some containers failed to start")
					}
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func newKubeDownCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "down",
		Synopsis: "Remove pods created from Kubernetes YAML",
		Usage:    "<file>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Also remove volumes created by the YAML and skip the confirmation prompt"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				force bool
			}{
				force: cmd.Flag[bool]("force"),
			}

			kubePath, err := filepath.Abs(cmd.Args[0])
			if err != nil {
				return fmt.Errorf("failed to read kube YAML: %w", err)
			}
			content, err := acfs.Host{Special: true}.ReadFile(cmd.Ctx, kubePath)
			if err != nil {
				return fmt.Errorf("failed to read kube YAML: %w", err)
			}

			confirmed, confirmationErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: fmt.Sprintf("Are you sure you want to tear down the pods in %s?", cmd.Args[0]), Force: opts.force})
			if confirmationErr != nil || !confirmed {
				return confirmationErr
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.KubeDownReport]{
				Method: http.MethodPost,
				Path:   internaltypes.PodmanKube(c.EnvID(), "down"),
				Body: types.KubeDownRequest{
					YAML:  string(content),
					Force: opts.force,
				},
				FailureMessage: "failed to tear down kube YAML",
				Render: func(data types.KubeDownReport) error {
					output.Success("Kube YAML torn down successfully")
					output.KeyValue("Stopped pods", len(data.StopReport))
					output.KeyValue("Removed pods", len(data.RmReport))
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func newKubeGenerateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "generate",
		Synopsis: "Generate Kubernetes YAML from pods, containers, or volumes",
		Usage:    "<name>...",
		Flags: cli.Flags{
			cmdutil.Enum(cli.Flag[types.KubeGenerateType]{Name: "type", Default: types.KubeGenerateTypePod, Usage: "Kubernetes kind to generate"},
				types.KubeGenerateTypePod, types.KubeGenerateTypeDeployment, types.KubeGenerateTypeDaemonSet, types.KubeGenerateTypeJob,
			),
			cli.Flag[bool]{Name: "service", Usage: "Also generate a Kubernetes service"},
		},
		Before: cmdutil.MinimumNArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				kind    types.KubeGenerateType
				service bool
			}{
				kind:    cmd.Flag[types.KubeGenerateType]("type"),
				service: cmd.Flag[bool]("service"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.KubeGenerateResponse]{
				Method: http.MethodPost,
				Path:   internaltypes.PodmanKube(c.EnvID(), "generate"),
				Body: types.KubeGenerateRequest{
					Names:   cmd.Args,
					Type:    opts.kind,
					Service: opts.service,
				},
				FailureMessage: "failed to generate kube YAML",
				Render: func(data types.KubeGenerateResponse) error {
					_, writeErr := fmt.Fprint(output.Stdout(), data.YAML)
					return writeErr
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}
