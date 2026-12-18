package podman

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	internaltypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var quadletRef = cmdutil.ResourceRef[types.QuadletDetail, types.QuadletDetail]{
	EnvironmentScoped: true,
	Singular:          "quadlet",
	Plural:            "quadlets",
	IDHint:            "the quadlet file name",
	ListCmd:           "arcane podman quadlets list",
	SearchCandidates: func(ctx context.Context, c *client.Client, identifier string) ([]types.QuadletDetail, error) {
		return searchPodman(ctx, c, internaltypes.PodmanQuadlets(c.EnvID()), func(quadlet types.QuadletDetail) bool {
			return strings.EqualFold(quadlet.Name, identifier) || strings.EqualFold(quadlet.UnitName, identifier)
		})
	},
	Label: func(quadlet types.QuadletDetail) string {
		return fmt.Sprintf("%s (%s)", quadlet.Name, quadlet.UnitName)
	},
	Promote: func(quadlet types.QuadletDetail) *types.QuadletDetail {
		return &quadlet
	},
	IdentifierOf: func(quadlet types.QuadletDetail) string {
		return quadlet.Name
	},
	Exact: func(quadlet types.QuadletDetail, identifierLower, original string) bool {
		return quadlet.Name == original
	},
}

func newQuadletsCmd() *cli.Command {
	commands := cli.Commands{
		newQuadletListCmd(),
		newQuadletGetCmd(),
		newQuadletInstallCmd(),
		newQuadletDeleteCmd(),
	}
	for _, action := range []struct{ name, verb string }{
		{name: "start", verb: "Start"},
		{name: "stop", verb: "Stop"},
		{name: "restart", verb: "Restart"},
	} {
		actionCmd := &cli.Command{
			Name:     action.name,
			Usage:    "<name>",
			Synopsis: action.verb + " a quadlet's systemd unit",
			Before:   cmdutil.ExactArgs(1),
			Run: func(cmd *cli.Context) error {
				c, err := cmdutil.ClientFromCommand(cmd)
				if err != nil {
					return err
				}

				return cmdutil.Run(cmd, c, cmdutil.Spec[types.PodmanUnitStatus]{
					Method:         http.MethodPost,
					Path:           internaltypes.PodmanQuadletAction(c.EnvID(), cmd.Args[0], action.name),
					FailureMessage: "failed to " + action.name + " quadlet",
					Render: func(data types.PodmanUnitStatus) error {
						output.Success("Quadlet %s: %s completed", cmd.Args[0], action.name)
						output.KeyValue("Unit", data.Name)
						output.KeyValue("State", output.TintStatus(data.ActiveState)+" ("+data.SubState+")")
						return nil
					},
				})
			},
		}
		cmdutil.SetResource(quadletRef, actionCmd)
		commands = append(commands, actionCmd)
	}
	return &cli.Command{
		Name:     "quadlets",
		Aliases:  []string{"quadlet", "q"},
		Synopsis: "Manage Podman quadlets",
		Commands: commands,
	}
}

func newQuadletListCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List quadlets",
		Flags: cli.Flags{
			cli.Flag[[]string]{Name: "name", Usage: "Filter by quadlet name"},
			cli.Flag[[]string]{Name: "status", Usage: "Filter by status"},
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of quadlets to show"},
			cli.Flag[int]{Name: "start", Usage: cmdutil.StartFlagUsage},
			cli.Flag[bool]{Name: "all", Short: "a", Usage: cmdutil.AllFlagUsage},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				names    []string
				statuses []string
				limit    int
				start    int
				all      bool
			}{
				names:    cmd.Flag[[]string]("name"),
				statuses: cmd.Flag[[]string]("status"),
				limit:    cmd.Flag[int]("limit"),
				start:    cmd.Flag[int]("start"),
				all:      cmd.Flag[bool]("all"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			query := url.Values{
				"name":   opts.names,
				"status": opts.statuses,
			}.Encode()
			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.QuadletDetail]{
				Resource: "quadlets",
				Endpoint: internaltypes.PodmanQuadlets(c.EnvID()) + kit.Ternary(query != "", "?"+query, ""),
				Params: cmdutil.ListParams{
					Resource:        "quadlets",
					Limit:           opts.limit,
					FallbackDefault: 20,
					Start:           opts.start,
					All:             opts.all,
				},
				Headers: []string{"NAME", "UNIT", "TYPE", "STATUS", "APP"},
				Row: func(quadlet types.QuadletDetail) []string {
					return []string{
						quadlet.Name,
						quadlet.UnitName,
						string(quadlet.Type),
						output.TintStatus(quadlet.Status),
						cmp.Or(quadlet.App, "-"),
					}
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newQuadletGetCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "get",
		Aliases:  []string{"inspect"},
		Synopsis: "Show quadlet details",
		Usage:    "<name>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.QuadletDetail]{
				Method:         http.MethodGet,
				Path:           internaltypes.PodmanQuadlet(c.EnvID(), cmd.Args[0]),
				FailureMessage: "failed to get quadlet",
				Render: func(data types.QuadletDetail) error {
					output.Header("Quadlet Details")
					output.KeyValue("Name", data.Name)
					output.KeyValue("Unit", data.UnitName)
					output.KeyValue("Type", data.Type)
					output.KeyValue("Path", data.Path)
					output.KeyValue("Status", output.TintStatus(data.Status))
					output.KeyValue("App", cmp.Or(data.App, "-"))
					output.KeyValue("Template", kit.Ternary(data.Template, "Yes", "No"))
					if data.UnitStatus != nil {
						output.KeyValue("Load state", data.UnitStatus.LoadState)
						output.KeyValue("Active state", output.TintStatus(data.UnitStatus.ActiveState)+" ("+data.UnitStatus.SubState+")")
					}
					if len(data.Containers) == 0 {
						return nil
					}
					rows := make([][]string, len(data.Containers))
					for i, container := range data.Containers {
						rows[i] = []string{
							container.ID[:min(len(container.ID), 12)],
							strings.Join(container.Names, ", "),
							container.Image,
							output.TintStatus(container.State),
						}
					}
					return cmdutil.PrintTable(cmd, []string{"ID", "NAME", "IMAGE", "STATE"}, rows)
				},
			})
		},
	}
	cmdutil.SetResource(quadletRef, cmd)
	return cmd
}

func newQuadletInstallCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "install",
		Synopsis: "Install a quadlet file",
		Usage:    "<file>",
		Help:     "Install a quadlet file. The file name, including its extension (.container, .pod, .kube, .network, .volume, .image, .build), becomes the quadlet name.",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "app", Usage: "Application the quadlet belongs to (Podman 6.1+)"},
			cli.Flag[[]string]{Name: "extra-file", Usage: "Additional file installed beside the quadlet, such as kube YAML (repeatable)"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				app        string
				extraFiles []string
			}{
				app:        cmd.Flag[string]("app"),
				extraFiles: cmd.Flag[[]string]("extra-file"),
			}

			quadletPath, err := filepath.Abs(cmd.Args[0])
			if err != nil {
				return fmt.Errorf("failed to read quadlet file: %w", err)
			}
			content, err := acfs.Host{Special: true}.ReadFile(cmd.Ctx, quadletPath)
			if err != nil {
				return fmt.Errorf("failed to read quadlet file: %w", err)
			}
			extraFiles := make([]types.QuadletFile, len(opts.extraFiles))
			for i, extraPath := range opts.extraFiles {
				extraHostPath, readErr := filepath.Abs(extraPath)
				if readErr != nil {
					return fmt.Errorf("failed to read extra file: %w", readErr)
				}
				extraContent, readErr := acfs.Host{Special: true}.ReadFile(cmd.Ctx, extraHostPath)
				if readErr != nil {
					return fmt.Errorf("failed to read extra file: %w", readErr)
				}
				extraFiles[i] = types.QuadletFile{
					Name:    filepath.Base(extraPath),
					Content: string(extraContent),
				}
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.QuadletInstallReport]{
				Method: http.MethodPost,
				Path:   internaltypes.PodmanQuadlets(c.EnvID()),
				Body: types.QuadletInstallRequest{
					Name:       filepath.Base(cmd.Args[0]),
					Content:    string(content),
					ExtraFiles: extraFiles,
					App:        opts.app,
				},
				FailureMessage: "failed to install quadlet",
				Render: func(data types.QuadletInstallReport) error {
					for _, name := range slices.Sorted(maps.Keys(data.InstalledQuadlets)) {
						output.Success("Installed %s at %s", name, data.InstalledQuadlets[name])
					}
					for _, name := range slices.Sorted(maps.Keys(data.QuadletErrors)) {
						output.Warning("%s: %s", name, data.QuadletErrors[name])
					}
					if len(data.QuadletErrors) > 0 {
						return fmt.Errorf("%d quadlet file(s) failed to install", len(data.QuadletErrors))
					}
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func newQuadletDeleteCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "delete",
		Aliases:  []string{"rm", "remove"},
		Synopsis: "Delete a quadlet",
		Usage:    "<name>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Force deletion without confirmation"},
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
				Prompt:         fmt.Sprintf("Are you sure you want to delete quadlet %s?", cmd.Args[0]),
				Path:           internaltypes.PodmanQuadlet(c.EnvID(), cmd.Args[0]),
				FailureMessage: "failed to delete quadlet",
				SuccessMessage: fmt.Sprintf("Quadlet %s deleted successfully", cmd.Args[0]),
			})
		},
	}
	cmdutil.SetResource(quadletRef, cmd)
	return cmd
}
