package podman

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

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
	ListCmd:           "arcane-cli podman quadlets list",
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

func newQuadletsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "quadlets",
		Aliases: []string{"quadlet", "q"},
		Short:   "Manage Podman quadlets",
	}
	cmd.AddCommand(
		newQuadletListCmd(),
		newQuadletGetCmd(),
		newQuadletInstallCmd(),
		newQuadletDeleteCmd(),
		newQuadletUpdateCmd(),
		newQuadletFileCmd(),
		newQuadletPreviewCmd(),
		newQuadletJournalCmd(),
	)
	for _, action := range []struct{ name, verb, done string }{
		{name: "start", verb: "Start", done: "started"},
		{name: "stop", verb: "Stop", done: "stopped"},
		{name: "restart", verb: "Restart", done: "restarted"},
	} {
		actionCmd := &cobra.Command{
			Use:          action.name + " <name>",
			Short:        action.verb + " a quadlet's systemd unit",
			Args:         cobra.ExactArgs(1),
			SilenceUsage: true,
			RunE: func(cmd *cobra.Command, args []string) error {
				c, err := cmdutil.ClientFromCommand(cmd)
				if err != nil {
					return err
				}

				return cmdutil.Run(cmd, c, cmdutil.Spec[types.PodmanUnitStatus]{
					Method:         http.MethodPost,
					Path:           internaltypes.PodmanQuadletAction(c.EnvID(), args[0], action.name),
					FailureMessage: "failed to " + action.name + " quadlet",
					Render: func(data types.PodmanUnitStatus) error {
						output.Success("Quadlet %s %s", args[0], action.done)
						output.KeyValue("Unit", data.Name)
						output.KeyValue("State", data.ActiveState+" ("+data.SubState+")")
						return nil
					},
				})
			},
		}
		cmdutil.SetResource(quadletRef, actionCmd)
		cmd.AddCommand(actionCmd)
	}
	return cmd
}

func newQuadletListCmd() *cobra.Command {
	var opts struct {
		cmdutil.SearchFlags
		names    []string
		statuses []string
		limit    int
		start    int
		all      bool
	}
	cmd := &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List quadlets",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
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
				Query:    opts.Query(),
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
						quadlet.Status,
						quadlet.App,
					}
				},
			})
		},
	}
	cmd.Flags().StringArrayVar(&opts.names, "name", nil, "Only show the quadlet with this name (repeatable)")
	cmd.Flags().StringArrayVar(&opts.statuses, "status", nil, "Filter by status")
	cmd.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of quadlets to show")
	cmd.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	cmd.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	opts.Register(cmd, "name, unit, type, status or app", "name", "type", "status", "unitName", "app")
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newQuadletGetCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "get <name>",
		Aliases:      []string{"inspect"},
		Short:        "Show quadlet details",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.QuadletDetail]{
				Method:         http.MethodGet,
				Path:           internaltypes.PodmanQuadlet(c.EnvID(), args[0]),
				FailureMessage: "failed to get quadlet",
				Render: func(data types.QuadletDetail) error {
					output.Header("Quadlet Details")
					output.KeyValue("Name", data.Name)
					output.KeyValue("Unit", data.UnitName)
					output.KeyValue("Type", data.Type)
					output.KeyValue("Path", data.Path)
					output.KeyValue("Status", data.Status)
					output.KeyValue("App", data.App)
					output.KeyValue("Template", kit.Ternary(data.Template, "Yes", "No"))
					if data.UnitStatus != nil {
						output.KeyValue("Load State", data.UnitStatus.LoadState)
						output.KeyValue("Active State", data.UnitStatus.ActiveState+" ("+data.UnitStatus.SubState+")")
					}
					output.KeyValue("Journal", kit.Ternary(data.JournalAvailable, "Available", "Not available"))
					if len(data.Containers) == 0 {
						return nil
					}
					rows := make([][]string, len(data.Containers))
					for i, container := range data.Containers {
						rows[i] = []string{
							container.ID[:min(len(container.ID), 12)],
							strings.Join(container.Names, ", "),
							container.Image,
							container.State,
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

func newQuadletInstallCmd() *cobra.Command {
	var opts struct {
		app        string
		extraFiles []string
	}
	cmd := &cobra.Command{
		Use:     "install <file>",
		Short:   "Install a quadlet file",
		Example: "  arcane-cli podman quadlets install web.container\n  arcane-cli podman quadlets install app.kube --extra-file app.yaml",
		Long: "Install a quadlet file. Installing does not start it.\n\n" +
			"The file name, including its extension (.container, .pod, .kube, .network, .volume, .image, .build, .artifact), becomes the quadlet name.",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			files, err := readQuadletFiles(cmd, append([]string{args[0]}, opts.extraFiles...))
			if err != nil {
				return err
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.QuadletInstallReport]{
				Method: http.MethodPost,
				Path:   internaltypes.PodmanQuadlets(c.EnvID()),
				Body: types.QuadletInstallRequest{
					Name:       files[0].Name,
					Content:    files[0].Content,
					ExtraFiles: files[1:],
					App:        opts.app,
				},
				FailureMessage: "failed to install quadlet",
				Render: func(data types.QuadletInstallReport) error {
					for _, name := range slices.Sorted(maps.Keys(data.InstalledQuadlets)) {
						output.Success("Installed %s at %s", filepath.Base(name), data.InstalledQuadlets[name])
					}
					return nil
				},
				Check: checkQuadletInstall,
			})
		},
	}
	cmd.Flags().StringVar(&opts.app, "app", "", "Application the quadlet belongs to (Podman 6.1+)")
	cmd.Flags().StringArrayVar(&opts.extraFiles, "extra-file", nil, "Additional file installed beside the quadlet, such as kube YAML (repeatable)")
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func newQuadletDeleteCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	cmd := &cobra.Command{
		Use:          "delete <name>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete a quadlet",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Delete quadlet %s? Arcane stops its unit and deletes the file from the agent.", args[0]),
				Path:           internaltypes.PodmanQuadlet(c.EnvID(), args[0]),
				FailureMessage: "failed to delete quadlet",
				SuccessMessage: fmt.Sprintf("Quadlet %s deleted", args[0]),
			})
		},
	}
	cmdutil.SetResource(quadletRef, cmd)
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return cmd
}
