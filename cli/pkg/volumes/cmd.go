package volumes

import (
	"cmp"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	volumeSize struct {
		types.EnvironmentTag

		Name     string `json:"name"`
		Size     int64  `json:"size"`
		RefCount int64  `json:"refCount"`
	}

	volumeUsage struct {
		Containers []string `json:"containers"`
		InUse      bool     `json:"inUse"`
	}
)

var volumeRef = cmdutil.ResourceRef[types.Volume, types.Volume]{
	EnvironmentScoped: true,
	Singular:          "volume",
	Plural:            "volumes",
	IDHint:            "the volume name",
	ListCmd:           "arcane-cli volumes list",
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

func Command() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "volumes",
		Aliases: []string{"volume", "vol", "v"},
		Short:   "Manage volumes",
	}
	cmd.AddCommand(
		newWorkspaceCmd(),
		newRenameCmd(),
		newExportCmd(),
		newBackupsCmd(),
		newListCmd(),
		newGetCmd(),
		newDeleteCmd(),
		newCountsCmd(),
		newPruneCmd(),
		newSizesCmd(),
		newUsageCmd(),
		newCreateCmd(),
	)
	cmdutil.SetScope(cmdutil.ScopeResource, cmd)
	return cmd
}

func newListCmd() *cobra.Command {
	var opts struct {
		searchFlag     string
		labelFlag      string
		sortFlag       string
		orderFlag      string
		limitFlag      int
		startFlag      int
		allFlag        bool
		inUseOnlyFlag  bool
		unusedOnlyFlag bool
		includeFlag    bool
	}
	cmd := &cobra.Command{
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List volumes",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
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
				query.Set("includeInternal", "true")
			}
			for name, value := range map[string]string{
				"search": opts.searchFlag,
				"label":  opts.labelFlag,
				"sort":   opts.sortFlag,
				"order":  opts.orderFlag,
			} {
				if value != "" {
					query.Set(name, value)
				}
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
	cmd.Flags().IntVarP(&opts.limitFlag, "limit", "n", 20, "Number of volumes to show")
	cmd.Flags().IntVar(&opts.startFlag, "start", 0, cmdutil.StartFlagUsage)
	cmd.Flags().BoolVarP(&opts.allFlag, "all", "a", false, cmdutil.AllFlagUsage)
	cmd.Flags().BoolVar(&opts.inUseOnlyFlag, "inuse", false, "Only show volumes currently in use")
	cmd.Flags().BoolVar(&opts.unusedOnlyFlag, "unused", false, "Only show volumes not in use")
	cmd.Flags().BoolVar(&opts.includeFlag, "include-internal", false, "Include Arcane-internal volumes")
	cmd.Flags().StringVar(&opts.searchFlag, "search", "", "Only show volumes that match this text")
	cmd.Flags().StringVar(&opts.labelFlag, "label", "", "Only show volumes with this label (KEY or KEY=VALUE)")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.sortFlag, "sort", "", "", "Field to sort by", "name", "driver", "createdAt", "inUse", "size")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.orderFlag, "order", "", "", "Sort order", "asc", "desc")
	cmdutil.SetScope(cmdutil.ScopeMerged, cmd)
	cmd.PreRunE = func(cmd *cobra.Command, _ []string) error { return cmdutil.ExclusiveFlags(cmd, "inuse", "unused") }
	return cmd
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "get <volume-name>",
		Short:        "Get volume details",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			allowPrompt := cmdutil.AllowPrompt(cmd)
			resolved, err := volumeRef.Fetch(cmd.Context(), c, args[0], allowPrompt)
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
			output.KeyValue("Used By", slices.Sorted(maps.Values(resolved.ContainerNames)))
			for _, group := range []struct {
				values map[string]string
				title  string
			}{
				{title: "Labels", values: resolved.Labels},
				{title: "Driver Options", values: resolved.Options},
			} {
				if len(group.values) == 0 {
					continue
				}
				output.Header("%s", group.title)
				for _, name := range slices.Sorted(maps.Keys(group.values)) {
					output.KeyValue(name, group.values[name])
				}
			}
			return nil
		},
	}
}

func newDeleteCmd() *cobra.Command {
	var opts struct {
		forceFlag bool
	}
	cmd := &cobra.Command{
		Use:          "delete <volume-name>",
		Aliases:      []string{"rm", "remove"},
		Short:        "Delete a volume",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			allowPrompt := !opts.forceFlag && cmdutil.AllowPrompt(cmd)
			resolved, _, err := volumeRef.Resolve(cmd.Context(), c, args[0], allowPrompt)
			if err != nil {
				return err
			}

			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.forceFlag,
				Prompt:         fmt.Sprintf("Delete volume %s and all the data in it? This cannot be undone.", resolved.Name),
				Path:           cmdutil.AppendQuery(clitypes.Volume(c.EnvID(), resolved.Name), url.Values{"force": []string{strconv.FormatBool(opts.forceFlag)}}),
				FailureMessage: "failed to delete volume",
				SuccessMessage: fmt.Sprintf("Volume %s deleted", resolved.Name),
			})
		},
	}
	cmd.Flags().BoolVarP(&opts.forceFlag, "force", "f", false, "Skip the confirmation prompt and delete the volume even if it is in use")
	return cmd
}

func newCountsCmd() *cobra.Command {
	var includeInternal bool
	cmd := &cobra.Command{
		Use:          "counts",
		Short:        "Show how many volumes are in use",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.VolumeUsageCounts]{
				Method:         http.MethodGet,
				Path:           cmdutil.AppendQuery(clitypes.VolumesCounts(c.EnvID()), url.Values{"includeInternal": {strconv.FormatBool(includeInternal)}}),
				FailureMessage: "failed to get volume counts",
				Render: func(data types.VolumeUsageCounts) error {
					output.Header("Volume Usage Counts")
					output.KeyValue("Total Volumes", data.Total)
					output.KeyValue("In Use", data.Inuse)
					output.KeyValue("Unused", data.Unused)
					return nil
				},
			})
		},
	}
	cmd.Flags().BoolVar(&includeInternal, "include-internal", false, "Include Arcane-internal volumes")
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newPruneCmd() *cobra.Command {
	var opts struct {
		forceFlag bool
	}
	cmd := &cobra.Command{
		Use:          "prune",
		Short:        "Remove unused volumes",
		Long:         "Delete the anonymous volumes that no container uses, with the data in them. Volumes with a name are kept; delete those with `arcane-cli volumes delete`.",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			confirmed, confirmationErr := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: "Delete every unnamed volume that no container uses, with the data in it? This cannot be undone.",
				Force: opts.forceFlag,
			})
			if confirmationErr != nil || !confirmed {
				return confirmationErr
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.VolumePruneReport]{
				Method:         http.MethodPost,
				Path:           clitypes.VolumesPrune(c.EnvID()),
				FailureMessage: "failed to prune volumes",
				Render: func(data types.VolumePruneReport) error {
					output.Success("%s pruned, %s reclaimed", output.Count(len(data.VolumesDeleted), "volumes"), output.UnsignedBytes(data.SpaceReclaimed))
					output.KeyValue("Deleted", data.VolumesDeleted)
					return nil
				},
			})
		},
	}
	cmd.Flags().BoolVarP(&opts.forceFlag, "force", "f", false, "Skip the confirmation prompt")
	cmdutil.SetScope(cmdutil.ScopeAll, cmd)
	return cmd
}

func newSizesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "sizes",
		Short:        "Show how much space each volume takes",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[[]volumeSize]{
				Method:         http.MethodGet,
				Path:           clitypes.VolumesSizes(c.EnvID()),
				FailureMessage: "failed to get volume sizes",
				Render: func(data []volumeSize) error {
					slices.SortFunc(data, func(a, b volumeSize) int { return cmp.Or(cmp.Compare(b.Size, a.Size), cmp.Compare(a.Name, b.Name)) })
					merged := slices.ContainsFunc(data, func(item volumeSize) bool { return item.EnvironmentName != "" })
					headers := []string{"NAME", "SIZE", "CONTAINERS"}
					if merged {
						headers = slices.Concat([]string{"AGENT"}, headers)
					}
					rows := make([][]string, len(data))
					for i, item := range data {
						rows[i] = []string{item.Name, output.Bytes(item.Size), strconv.FormatInt(item.RefCount, 10)}
						if merged {
							rows[i] = slices.Concat([]string{item.EnvironmentName}, rows[i])
						}
					}
					return cmdutil.PrintTable(cmd, headers, rows, cmdutil.TableSummary{Resource: "volumes"})
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeMerged, cmd)
	return cmd
}

func newUsageCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "usage <volume-name>",
		Short:        "Show which containers use a volume",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			allowPrompt := cmdutil.AllowPrompt(cmd)
			resolved, _, err := volumeRef.Resolve(cmd.Context(), c, args[0], allowPrompt)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[volumeUsage]{
				Method:         http.MethodGet,
				Path:           clitypes.VolumeUsage(c.EnvID(), resolved.Name),
				FailureMessage: "failed to get volume usage",
				Render: func(data volumeUsage) error {
					output.Header("Volume Usage: %s", resolved.Name)
					output.KeyValue("In Use", data.InUse)
					for i, id := range data.Containers {
						data.Containers[i] = id[:min(len(id), 12)]
					}
					output.KeyValue("Containers", data.Containers)
					return nil
				},
			})
		},
	}
}

func newCreateCmd() *cobra.Command {
	var opts struct {
		volumeCreateName   string
		volumeCreateDriver string
		volumeCreateOpts   []string
		volumeCreateLabels []string
	}
	cmd := &cobra.Command{
		Use:          "create",
		Short:        "Create a volume",
		Example:      `  arcane-cli volumes create --name app-data --label team=web`,
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			driverOpts, err := parsePairs("opt", opts.volumeCreateOpts)
			if err != nil {
				return err
			}
			labels, err := parsePairs("label", opts.volumeCreateLabels)
			if err != nil {
				return err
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
					output.Success("Volume %s created", data.Name)
					output.KeyValue("Name", data.Name)
					output.KeyValue("Driver", data.Driver)
					output.KeyValue("Mountpoint", data.Mountpoint)
					return nil
				},
			})
		},
	}
	cmd.Flags().StringVar(&opts.volumeCreateName, "name", "", "Volume name")
	cmd.Flags().StringVar(&opts.volumeCreateDriver, "driver", "", "Volume driver")
	cmd.Flags().StringArrayVar(&opts.volumeCreateOpts, "opt", nil, "Driver option (KEY=VALUE)")
	cmd.Flags().StringArrayVar(&opts.volumeCreateLabels, "label", nil, "Label (KEY=VALUE)")
	_ = cmd.MarkFlagRequired("name")
	cmdutil.SetScope(cmdutil.ScopeDestination, cmd)
	return cmd
}

func parsePairs(flag string, values []string) (map[string]string, error) {
	pairs := make(map[string]string, len(values))
	for _, value := range values {
		key, pair, found := strings.Cut(value, "=")
		if !found || key == "" {
			return nil, fmt.Errorf("invalid --%s %q: expected KEY=VALUE", flag, value)
		}
		pairs[key] = pair
	}
	return pairs, nil
}
