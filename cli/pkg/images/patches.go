package images

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func newPatchCmd() *cobra.Command {
	var opts struct {
		tag          string
		suffix       string
		timeout      time.Duration
		scan         bool
		ignoreErrors bool
	}
	cmd := &cobra.Command{
		Use:   "patch <image-id|name>",
		Short: "Create a patched copy of an image",
		Long: `Update the operating system packages of an image and save the result under a new tag, such as nginx:1.29-patched.
The original image stays as it is, and containers keep running it until you deploy the patched one.
An image that already has the new tag loses it.

The patch runs in the background. Follow it with ` + "`arcane-cli images patches list`" + `.`,
		Example: `  arcane-cli images patch nginx:1.29
  arcane-cli images patch nginx:1.29 --scan --tag 1.29-secure`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.timeout < 0 || opts.timeout%time.Second != 0 {
				return errors.New("--timeout must be a whole number of seconds, such as 90s or 15m")
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			resolved, _, err := ImageRef.Resolve(cmd.Context(), c, args[0], cmdutil.AllowPrompt(cmd))
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.PatchRecord]{
				Method: http.MethodPost,
				Path:   clitypes.ImagePatch(c.EnvID(), resolved.ID),
				Body: types.PatchOptions{
					Suffix:         opts.suffix,
					PatchedTag:     opts.tag,
					ScanID:         kit.Ternary(opts.scan, resolved.ID, ""),
					TimeoutSeconds: int(opts.timeout / time.Second),
					IgnoreErrors:   opts.ignoreErrors,
				},
				FailureMessage: "failed to patch image",
				Render: func(data types.PatchRecord) error {
					output.Success("Patching %s as %s", data.OriginalRef, data.PatchedRef)
					output.KeyValue("Activity", kit.FromPtr(data.ActivityID))
					output.Info("Follow it with `arcane-cli images patches list --agent %s`", c.EnvID())
					return nil
				},
			})
		},
	}
	cmd.Flags().BoolVar(&opts.scan, "scan", false, "Update only the packages that the last vulnerability scan reported (default: every outdated package)")
	cmd.Flags().StringVar(&opts.tag, "tag", "", "Tag for the patched image")
	cmd.Flags().StringVar(&opts.suffix, "suffix", "", "Text added to the current tag for the patched image (server default: patched)")
	cmd.Flags().DurationVar(&opts.timeout, "timeout", 0, "Stop the patch after this long, such as 15m (default: the server setting)")
	cmd.Flags().BoolVar(&opts.ignoreErrors, "ignore-errors", false, "Continue when a package cannot be updated")
	cmd.PreRunE = func(cmd *cobra.Command, _ []string) error { return cmdutil.ExclusiveFlags(cmd, "tag", "suffix") }
	return cmd
}

func newPatchesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "patches",
		Short: "Show image patches and the images that need one",
	}
	cmd.AddCommand(newPatchesListCmd(), newPatchesTargetsCmd())
	return cmd
}

func newPatchesListCmd() *cobra.Command {
	var opts struct {
		status string
		search string
		sort   string
		order  string
		limit  int
		start  int
		all    bool
	}
	cmd := &cobra.Command{
		Annotations:  map[string]string{"arcane:scope": cmdutil.ScopeRead},
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List past and running image patches",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.PatchRecord]{
				Resource: "patches",
				Endpoint: clitypes.ImagePatches(c.EnvID()),
				Params: cmdutil.ListParams{
					Resource:        "patches",
					Limit:           opts.limit,
					FallbackDefault: 20,
					Start:           opts.start,
					All:             opts.all,
				},
				Query: queryValues(map[string]string{
					"status":       opts.status,
					"search":       opts.search,
					"sort":         opts.sort,
					"order":        cmp.Or(opts.order, kit.Ternary(opts.sort == "", "desc", "")),
					"includeTotal": "true",
				}),
				Headers: []string{"IMAGE", "PATCHED IMAGE", "STATUS", "PACKAGES", "STARTED", "DURATION", "ERROR"},
				Row: func(record types.PatchRecord) []string {
					return []string{
						record.OriginalRef,
						record.PatchedRef,
						string(record.Status),
						kit.Ternary(record.PackagesUpdated == nil, "", strconv.Itoa(kit.FromPtr(record.PackagesUpdated))),
						output.Time(record.CreatedAt),
						formatDuration(record.DurationMs),
						kit.FromPtr(record.Error),
					}
				},
			})
		},
	}
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.status, "status", "", "", "Only show patches with this status", "patching", "completed", "failed")
	cmd.Flags().StringVar(&opts.search, "search", "", "Only show patches whose image contains this text")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.sort, "sort", "", "", "Field to sort by", "createdAt", "status")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.order, "order", "", "", "Sort order", "asc", "desc")
	cmd.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of patches to show")
	cmd.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	cmd.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	return cmd
}

func newPatchesTargetsCmd() *cobra.Command {
	var opts struct {
		search string
		sort   string
		order  string
		limit  int
		start  int
		all    bool
	}
	cmd := &cobra.Command{
		Annotations:  map[string]string{"arcane:scope": cmdutil.ScopeMerged},
		Use:          "targets",
		Short:        "List images with vulnerabilities that a patch can fix",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			found := 0
			listErr := cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.PatchTarget]{
				Resource: "images to patch",
				Endpoint: clitypes.ImagePatchTargets(c.EnvID()),
				Params: cmdutil.ListParams{
					Resource:        "patches",
					Limit:           opts.limit,
					FallbackDefault: 20,
					Start:           opts.start,
					All:             opts.all,
				},
				Query: queryValues(map[string]string{
					"search": opts.search,
					"sort":   opts.sort,
					"order":  opts.order,
				}),
				Headers: []string{"IMAGE", "FIXABLE", "SCANNED", "LAST PATCH", "PATCHED IMAGE"},
				Row: func(target types.PatchTarget) []string {
					found++
					patch := kit.FromPtr(target.LastPatch)
					return []string{
						target.ImageRef,
						fmt.Sprintf("%d of %d", target.FixableCount, target.TotalCount),
						output.Time(target.ScanTime),
						lastPatchState(target),
						kit.Ternary(patch.Status == types.PatchStatusCompleted && !target.PatchRemoved, patch.PatchedRef, ""),
					}
				},
			})
			if listErr != nil || found > 0 || cmdutil.JSONOutputEnabled(cmd) {
				return listErr
			}
			return WarnUnscanned(cmd, c)
		},
	}
	cmd.Flags().StringVar(&opts.search, "search", "", "Only show images whose name contains this text")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.sort, "sort", "", "", "Field to sort by", "imageName", "fixableCount", "scanTime")
	cmdutil.EnumVarP(cmd, cmd.Flags(), &opts.order, "order", "", "", "Sort order", "asc", "desc")
	cmd.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of images to show")
	cmd.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	cmd.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	return cmd
}

func WarnUnscanned(cmd *cobra.Command, c *client.Client) error {
	summary, err := c.GetJSON[types.EnvironmentVulnerabilitySummary](cmd.Context(), clitypes.VulnerabilitiesSummary(c.EnvID()))
	if err != nil {
		return fmt.Errorf("failed to check which images have been scanned: %w", err)
	}
	if summary.Data.ScannedImages < summary.Data.TotalImages {
		output.Warning("Only scanned images are included: %d of %d. See `arcane-cli images vulnerabilities scans`", summary.Data.ScannedImages, summary.Data.TotalImages)
	}
	return nil
}

func lastPatchState(target types.PatchTarget) string {
	scan := kit.FromPtr(target.LastPatchScan)
	switch {
	case target.LastPatch == nil && target.LocalOnly:
		return "built locally, cannot be patched"
	case target.LastPatch == nil:
		return "never"
	case target.LastPatch.Status != types.PatchStatusCompleted:
		return string(target.LastPatch.Status)
	case target.PatchRemoved:
		return "patched image was removed"
	case scan.Status == "completed":
		return fmt.Sprintf("completed, %d fixable left", scan.FixableCount)
	case scan.Status == "failed":
		return "completed, follow-up scan failed"
	default:
		return "completed, not scanned yet"
	}
}

func queryValues(values map[string]string) url.Values {
	query := url.Values{}
	for key, value := range values {
		if value != "" {
			query.Set(key, value)
		}
	}
	return query
}

func formatDuration(milliseconds *int64) string {
	if milliseconds == nil {
		return ""
	}
	return output.Duration(time.Duration(*milliseconds) * time.Millisecond)
}
