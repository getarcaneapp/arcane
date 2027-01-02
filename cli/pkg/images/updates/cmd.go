package updates

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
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
	"getarcane.dev/cli/v3/internal/runtime"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func Command() *cobra.Command {
	command := &cobra.Command{
		Use:   "updates",
		Short: "Check for image updates",
	}
	command.AddCommand(newCheckCmd(), newGetCmd(), newCheckAllCmd(), newCheckImageCmd(), newSummaryCmd())
	return command
}

func newCheckCmd() *cobra.Command {
	var opts struct {
		all bool
	}
	command := &cobra.Command{
		Annotations: map[string]string{
			"arcane:scope":              cmdutil.ScopeAll,
			"arcane:merged-action-flag": "all",
		},
		Use:   "check [image-ref...]",
		Short: "Check image references for updates",
		Example: `  arcane-cli images updates check nginx:alpine redis:7
  arcane-cli images updates check --all`,
		Long: "Check image references for updates.\n\nWith a single reference the update status is checked directly; with " +
			"multiple references a batch check is performed. With --all every image is checked.",
		Args: func(_ *cobra.Command, args []string) error {
			if opts.all && len(args) > 0 {
				return errors.New("--all cannot be combined with image references")
			}
			if !opts.all && len(args) == 0 {
				return errors.New("pass at least one image reference, or --all")
			}
			return nil
		},
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			if opts.all {
				return cmdutil.Run(cmd, c, cmdutil.Spec[jsontext.Value]{
					Method:         http.MethodPost,
					Path:           clitypes.ImageUpdatesCheckAction(c.EnvID(), "all"),
					Body:           struct{}{},
					FailureMessage: "failed to check all updates",
					Render: func(data jsontext.Value) error {
						return printBatchResults(cmd, data)
					},
				})
			}

			if len(args) > 1 {
				result, checkBatchUpdatesErr := c.PostJSON[jsontext.Value](cmd.Context(), clitypes.ImageUpdatesCheckAction(c.EnvID(), "batch"), types.BatchImageUpdateRequest{ImageRefs: args})
				if checkBatchUpdatesErr != nil {
					return fmt.Errorf("failed to check updates: %w", checkBatchUpdatesErr)
				}
				return printBatchResults(cmd, result.Data)
			}

			result, err := c.GetJSON[jsontext.Value](cmd.Context(), clitypes.ImageUpdatesCheck(c.EnvID(), args[0]))
			if err != nil {
				return fmt.Errorf("failed to check updates: %w", err)
			}

			var data types.ImageUpdateResponse
			if decodeErr := json.Unmarshal(result.Data, &data); decodeErr != nil {
				return fmt.Errorf("failed to parse response: %w", decodeErr)
			}
			if app, ok := runtime.From(cmd.Context()); ok && app != nil && app.AllConfirmed && data.Error != "" {
				return fmt.Errorf("failed to check updates: %s", data.Error)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintRawJSON(result.Data)
			}
			return printUpdateStatus(data, args[0])
		},
	}
	command.Flags().BoolVar(&opts.all, "all", false, "Check every image for updates")
	return command
}

func newGetCmd() *cobra.Command {
	known := map[string]bool{}
	return &cobra.Command{
		Annotations:  map[string]string{"arcane:scope": cmdutil.ScopeRead},
		Use:          "get <image-ref>...",
		Short:        "Show the result of the last update check",
		Long:         "Show what the last update check found, without contacting the registry. Run `arcane-cli images updates check` for a new check.",
		Example:      `  arcane-cli images updates get nginx:alpine redis:7`,
		Args:         cobra.MinimumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[map[string]*types.ImageUpdateInfo]{
				Method:         http.MethodGet,
				Path:           cmdutil.AppendQuery(clitypes.ImageUpdatesRefs(c.EnvID()), url.Values{"imageRefs": {strings.Join(args, ",")}}),
				FailureMessage: "failed to get update status",
				Render: func(data map[string]*types.ImageUpdateInfo) error {
					rows := make([][]string, len(args))
					for i, ref := range args {
						info := kit.FromPtr(data[ref])
						state := kit.Ternary(info.HasUpdate, "Yes", kit.Ternary(info.Skipped, "Skipped", "No"))
						switch {
						case data[ref] == nil:
							state = "Not checked yet"
							_, lookupErr := c.GetJSON[jsontext.Value](cmd.Context(), clitypes.Image(c.EnvID(), ref))
							statusErr, ok := errors.AsType[*client.StatusError](lookupErr)
							switch {
							case ok && statusErr.StatusCode == http.StatusNotFound:
								state = "No such image"
							case lookupErr != nil:
								return fmt.Errorf("failed to look up image %s: %w", ref, lookupErr)
							default:
								known[ref] = true
							}
						case info.Error != "":
							state = "Check failed"
						}
						known[ref] = known[ref] || data[ref] != nil
						rows[i] = []string{
							ref,
							state,
							info.CurrentVersion,
							kit.Ternary(info.HasUpdate, cmp.Or(info.LatestVersion, info.LatestDigest[:min(len(info.LatestDigest), 19)]), ""),
							output.Time(info.CheckTime),
							cmp.Or(info.Error, info.BlockedReason),
						}
					}
					return cmdutil.PrintTable(cmd, []string{"IMAGE", "UPDATE", "CURRENT", "LATEST", "CHECKED", "NOTE"}, rows, cmdutil.TableSummary{Resource: "images"})
				},
			})
		},
		PostRunE: func(cmd *cobra.Command, args []string) error {
			if cmdutil.JSONOutputEnabled(cmd) {
				return nil
			}
			missing := slices.DeleteFunc(slices.Clone(args), func(ref string) bool { return known[ref] })
			if len(missing) > 0 {
				return fmt.Errorf("image not found: %s; see `arcane-cli images list`", strings.Join(missing, ", "))
			}
			return nil
		},
	}
}

func newCheckAllCmd() *cobra.Command {
	return &cobra.Command{
		Annotations:  map[string]string{"arcane:scope": cmdutil.ScopeMergedAction},
		Use:          "check-all",
		Hidden:       true,
		Short:        "Check all images for updates",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[jsontext.Value]{
				Method:         http.MethodPost,
				Path:           clitypes.ImageUpdatesCheckAction(c.EnvID(), "all"),
				Body:           struct{}{},
				FailureMessage: "failed to check all updates",
				Render: func(data jsontext.Value) error {
					return printBatchResults(cmd, data)
				},
				Check: checkBatchResults,
			})
		},
	}
}

func newCheckImageCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "check-image <image-id>",
		Hidden:       true,
		Short:        "Check specific image for updates",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ImageUpdateResponse]{
				Method:         http.MethodGet,
				Path:           clitypes.ImageUpdatesCheckById(c.EnvID(), args[0]),
				FailureMessage: "failed to check image update",
				Render:         func(data types.ImageUpdateResponse) error { return printUpdateStatus(data, "") },
			})
		},
	}
}

func newSummaryCmd() *cobra.Command {
	return &cobra.Command{
		Annotations:  map[string]string{"arcane:scope": cmdutil.ScopeRead},
		Use:          "summary",
		Short:        "Show how many images have updates",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ImageUpdateSummary]{
				Method:         http.MethodGet,
				Path:           clitypes.ImageUpdatesSummary(c.EnvID()),
				FailureMessage: "failed to get summary",
				Render: func(data types.ImageUpdateSummary) error {
					output.Header("Image Updates Summary")
					output.KeyValue("Total Images", strconv.Itoa(data.TotalImages))
					output.KeyValue("Images with Updates", strconv.Itoa(data.ImagesWithUpdates))
					output.KeyValue("Digest Updates", strconv.Itoa(data.DigestUpdates))
					output.KeyValue("Errors", strconv.Itoa(data.ErrorsCount))
					return nil
				},
			})
		},
	}
}

func checkBatchResults(raw jsontext.Value) error {
	var result types.ImageUpdateBatchResponse
	if decodeErr := json.Unmarshal(raw, &result); decodeErr != nil {
		return fmt.Errorf("failed to parse response: %w", decodeErr)
	}
	for _, ref := range slices.Sorted(maps.Keys(result)) {
		if result[ref] == nil {
			return fmt.Errorf("image update check failed for %s: no result", ref)
		}
		if result[ref].Error != "" {
			return fmt.Errorf("image update check failed for %s: %s", ref, result[ref].Error)
		}
	}
	return nil
}

func printBatchResults(cmd *cobra.Command, raw jsontext.Value) error {
	var result types.ImageUpdateBatchResponse
	if decodeErr := json.Unmarshal(raw, &result); decodeErr != nil {
		return fmt.Errorf("failed to parse response: %w", decodeErr)
	}
	if app, ok := runtime.From(cmd.Context()); ok && app != nil && app.AllConfirmed {
		if checkErr := checkBatchResults(raw); checkErr != nil {
			return checkErr
		}
	}
	if cmdutil.JSONOutputEnabled(cmd) {
		return cmdutil.PrintRawJSON(raw)
	}

	refs := slices.Sorted(maps.Keys(result))

	headers := []string{"IMAGE", "UPDATE", "CURRENT", "LATEST", "TYPE"}
	rows := make([][]string, 0, len(refs))
	updatesAvailable := 0
	for _, imageRef := range refs {
		update := result[imageRef]
		if update == nil {
			rows = append(rows, []string{imageRef, "Unknown", "", "", ""})
			continue
		}
		if update.Error != "" {
			rows = append(rows, []string{imageRef, "Error", update.CurrentVersion, "", update.Error})
			continue
		}
		if update.HasUpdate {
			updatesAvailable++
			rows = append(rows, []string{
				imageRef,
				"Yes",
				update.CurrentVersion,
				cmp.Or(update.LatestVersion, update.LatestDigest[:min(len(update.LatestDigest), 19)]),
				update.UpdateType,
			})
			continue
		}
		rows = append(rows, []string{imageRef, kit.Ternary(update.Skipped, "Skipped", "No"), update.CurrentVersion, "", ""})
	}

	if tableErr := cmdutil.PrintTable(cmd, headers, rows); tableErr != nil {
		return tableErr
	}
	_, _ = fmt.Fprintf(output.Stdout(), "\n  Total: %s checked, %d with updates\n", output.Count(len(result), "images"), updatesAvailable)
	return nil
}

func printUpdateStatus(data types.ImageUpdateResponse, imageRef string) error {
	output.Header("Image Update Status")
	output.KeyValue("Image", imageRef)
	output.KeyValue("Has Update", kit.Ternary(data.Skipped, "skipped", strconv.FormatBool(data.HasUpdate)))
	if data.HasUpdate {
		output.KeyValue("Update Type", data.UpdateType)
		output.KeyValue("Current Version", data.CurrentVersion)
		output.KeyValue("Latest Version", cmp.Or(data.LatestVersion, data.LatestDigest[:min(len(data.LatestDigest), 19)]))
	}
	output.KeyValue("Checked", data.CheckTime)
	output.KeyValue("Error", data.Error)
	return nil
}
