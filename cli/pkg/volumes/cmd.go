package volumes

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/ofkm/cli"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var volumeRef = cmdutil.ResourceRef[types.Volume, types.Volume]{
	EnvironmentScoped: true,
	Singular:          "volume",
	Plural:            "volumes",
	IDHint:            "the volume name",
	ListCmd:           "arcane volumes list",
	GetPath:           clitypes.Volume,
	IdentifierOf:      func(data types.Volume) string { return data.Name },
	ListPath:          clitypes.Volumes,
	Matches: func(item types.Volume, identifierLower, original string) bool {
		idLower := strings.ToLower(item.ID)
		return strings.EqualFold(item.Name, original) || strings.Contains(strings.ToLower(item.Name), identifierLower) ||
			idLower == identifierLower || (len(identifierLower) >= 4 && strings.HasPrefix(idLower, identifierLower))
	},
	Label: func(match types.Volume) string {
		if match.Driver != "" {
			return fmt.Sprintf("%s (%s)", match.Name, match.Driver)
		}
		return match.Name
	},
	Promote: func(match types.Volume) *types.Volume { return &match },
}

func Command() *cli.Command {
	cmd := &cli.Command{
		Name:     "volumes",
		Aliases:  []string{"volume", "vol", "v"},
		Synopsis: "Manage volumes",
		Commands: cli.Commands{
			newWorkspaceCmd(),
			newRenameCmd(),
			newBackupsCmd(),
			newListCmd(),
			newGetCmd(),
			newDeleteCmd(),
			newCountsCmd(),
			newPruneCmd(),
			newSizesCmd(),
			newUsageCmd(),
			newCreateCmd(),
		},
	}
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newListCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List volumes",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of volumes to show"},
			cli.Flag[int]{Name: "start", Usage: cmdutil.StartFlagUsage},
			cli.Flag[bool]{Name: "all", Short: "a", Usage: cmdutil.AllFlagUsage},
			cli.Flag[bool]{Name: "inuse", Usage: "Only show volumes currently in use"},
			cli.Flag[bool]{Name: "unused", Usage: "Only show volumes not in use"},
			cli.Flag[bool]{Name: "include-internal", Usage: "Include Arcane-internal volumes"},
		},
		Before: func(cmd *cli.Context) error {
			if err := cmdutil.NoArgs(cmd); err != nil {
				return err
			}
			return cmdutil.ExclusiveFlags(cmd, "inuse", "unused")
		},
		Run: func(cmd *cli.Context) error {
			opts := struct {
				limitFlag      int
				startFlag      int
				allFlag        bool
				inUseOnlyFlag  bool
				unusedOnlyFlag bool
				includeFlag    bool
			}{
				limitFlag:      cmd.Flag[int]("limit"),
				startFlag:      cmd.Flag[int]("start"),
				allFlag:        cmd.Flag[bool]("all"),
				inUseOnlyFlag:  cmd.Flag[bool]("inuse"),
				unusedOnlyFlag: cmd.Flag[bool]("unused"),
				includeFlag:    cmd.Flag[bool]("include-internal"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			query := url.Values{}
			if opts.inUseOnlyFlag {
				query.Set("inUse", "true")
			}
			if opts.unusedOnlyFlag {
				query.Set("inUse", "false")
			}
			if opts.includeFlag {
				query.Set("include", "true")
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.Volume]{
				Resource: "volumes",
				Endpoint: clitypes.Volumes(c.EnvID()),
				Params: cmdutil.ListParams{
					Resource:        "volumes",
					Limit:           opts.limitFlag,
					FallbackDefault: 20,
					Start:           opts.startFlag,
					All:             opts.allFlag,
				},
				Query:   query,
				Headers: []string{"NAME", "DRIVER", "MOUNTPOINT", "CREATED", "IN USE"},
				Row: func(vol types.Volume) []string {
					return []string{
						vol.Name,
						vol.Driver,
						vol.Mountpoint,
						vol.CreatedAt,
						kit.Ternary(vol.InUse, "Yes", "No"),
					}
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeMerged, cmd)
	return cmd
}

func newGetCmd() *cli.Command {
	return &cli.Command{
		Name:     "get",
		Synopsis: "Get volume details",
		Usage:    "<volume-name>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			allowPrompt := cmdutil.AllowPrompt(cmd)
			resolved, err := volumeRef.Fetch(cmd.Ctx, c, cmd.Args[0], allowPrompt)
			if err != nil {
				return err
			}

			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintJSON(resolved)
			}

			output.Header("Volume Details")
			output.KeyValue("Name", resolved.Name)
			output.KeyValue("Driver", resolved.Driver)
			output.KeyValue("Mountpoint", resolved.Mountpoint)
			output.KeyValue("Scope", resolved.Scope)
			output.KeyValue("Created", resolved.CreatedAt)
			output.KeyValue("In Use", resolved.InUse)
			if resolved.Size > 0 {
				output.KeyValue("Size", output.Bytes(resolved.Size))
			}
			return nil
		},
	}
}

func newDeleteCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "delete",
		Aliases:  []string{"rm", "remove"},
		Synopsis: "Delete a volume",
		Usage:    "<volume-name>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Force removal of a volume that is in use and skip the confirmation prompt"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				forceFlag bool
			}{
				forceFlag: cmd.Flag[bool]("force"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			allowPrompt := !opts.forceFlag && cmdutil.AllowPrompt(cmd)
			resolved, _, err := volumeRef.Resolve(cmd.Ctx, c, cmd.Args[0], allowPrompt)
			if err != nil {
				return err
			}

			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.forceFlag,
				Prompt:         fmt.Sprintf("Are you sure you want to delete volume %s?", resolved.Name),
				Path:           cmdutil.AppendQuery(clitypes.Volume(c.EnvID(), resolved.Name), url.Values{"force": []string{strconv.FormatBool(opts.forceFlag)}}),
				FailureMessage: "failed to delete volume",
				SuccessMessage: fmt.Sprintf("Volume %s deleted successfully", resolved.Name),
			})
		},
	}
	return cmd
}

func newCountsCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "counts",
		Synopsis: "Get volume usage counts",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[any]{
				Method:         http.MethodGet,
				Path:           clitypes.VolumesCounts(c.EnvID()),
				FailureMessage: "failed to get volume counts",
				Render: func(data any) error {
					output.Header("Volume Usage Counts")
					return cmdutil.PrintJSON(data)
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newPruneCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "prune",
		Synopsis: "Remove unused volumes",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Force prune without confirmation"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				forceFlag bool
			}{
				forceFlag: cmd.Flag[bool]("force"),
			}

			confirmed, confirmationErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{Label: "Are you sure you want to prune unused volumes?", Force: opts.forceFlag})
			if confirmationErr != nil || !confirmed {
				return confirmationErr
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[any]{
				Method:         http.MethodPost,
				Path:           clitypes.VolumesPrune(c.EnvID()),
				FailureMessage: "failed to prune volumes",
				Render:         func(any) error { output.Success("%s", "Volumes pruned successfully"); return nil },
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeAll, cmd)
	return cmd
}

func newSizesCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "sizes",
		Synopsis: "Get volume sizes",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[any]{
				Method:         http.MethodGet,
				Path:           clitypes.VolumesSizes(c.EnvID()),
				FailureMessage: "failed to get volume sizes",
				Render: func(data any) error {
					output.Header("Volume Sizes")
					return cmdutil.PrintJSON(data)
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeMerged, cmd)
	return cmd
}

func newUsageCmd() *cli.Command {
	return &cli.Command{
		Name:     "usage",
		Synopsis: "Get specific volume usage",
		Usage:    "<volume-name>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			allowPrompt := cmdutil.AllowPrompt(cmd)
			resolved, _, err := volumeRef.Resolve(cmd.Ctx, c, cmd.Args[0], allowPrompt)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[any]{
				Method:         http.MethodGet,
				Path:           clitypes.VolumeUsage(c.EnvID(), resolved.Name),
				FailureMessage: "failed to get volume usage",
				Render: func(data any) error {
					output.Header("Volume Usage: %s", resolved.Name)
					return cmdutil.PrintJSON(data)
				},
			})
		},
	}
}

func newCreateCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "create",
		Synopsis: "Create a volume",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "name", Usage: "Volume name", Required: true},
			cli.Flag[string]{Name: "driver", Usage: "Volume driver"},
			cli.Flag[[]string]{Name: "opt", Usage: "Driver option (KEY=VALUE)"},
			cli.Flag[[]string]{Name: "label", Usage: "Label (KEY=VALUE)"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				volumeCreateName   string
				volumeCreateDriver string
				volumeCreateOpts   []string
				volumeCreateLabels []string
			}{
				volumeCreateName:   cmd.Flag[string]("name"),
				volumeCreateDriver: cmd.Flag[string]("driver"),
				volumeCreateOpts:   cmd.Flag[[]string]("opt"),
				volumeCreateLabels: cmd.Flag[[]string]("label"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			var driverOpts, labels map[string]string

			if len(opts.volumeCreateOpts) > 0 {
				driverOpts = make(map[string]string)
				for _, opt := range opts.volumeCreateOpts {
					parts := strings.SplitN(opt, "=", 2)
					if len(parts) == 2 {
						driverOpts[parts[0]] = parts[1]
					}
				}
			}

			if len(opts.volumeCreateLabels) > 0 {
				labels = make(map[string]string)
				for _, lbl := range opts.volumeCreateLabels {
					parts := strings.SplitN(lbl, "=", 2)
					if len(parts) == 2 {
						labels[parts[0]] = parts[1]
					}
				}
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.Volume]{
				Method: http.MethodPost,
				Path:   clitypes.Volumes(c.EnvID()),
				Body: types.Volume{
					Name:    opts.volumeCreateName,
					Driver:  opts.volumeCreateDriver,
					Options: driverOpts,
					Labels:  labels,
				},
				FailureMessage: "failed to create volume",
				Render: func(data types.Volume) error {
					output.Success("Volume %s created successfully", data.Name)
					output.KeyValue("Name", data.Name)
					output.KeyValue("Driver", data.Driver)
					output.KeyValue("Mountpoint", data.Mountpoint)
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}
