package updates

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"

	"github.com/ofkm/cli"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/internal/runtime"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func Command() *cli.Command {
	command := &cli.Command{
		Name:     "updates",
		Synopsis: "Check for image updates",
		Commands: cli.Commands{
			newCheckCmd(),
			newCheckAllCmd(),
			newCheckImageCmd(),
			newSummaryCmd(),
		},
	}
	return command
}

func newCheckCmd() *cli.Command {
	command := &cli.Command{
		Name:     "check",
		Synopsis: "Check image references for updates",
		Usage:    "[image-ref...]",
		Help: "Check image references for updates.\n\nWith a single reference the update status is checked directly; with " +
			"multiple references a batch check is performed. With --all every image is checked.",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "all", Usage: "Check every image for updates"},
		},
		Before: func(cmd *cli.Context) error {
			cmd.SetState(cmdutil.CommandScope{Name: cmdutil.ScopeAll, Flag: "", MergedActionFlag: "all"})
			return nil
		},
		Run: func(cmd *cli.Context) error {
			opts := struct {
				all bool
			}{
				all: cmd.Flag[bool]("all"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			if opts.all {
				if len(cmd.Args) > 0 {
					return errors.New("--all cannot be combined with image references")
				}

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

			if len(cmd.Args) == 0 {
				return errors.New("at least one image reference is required (or use --all)")
			}

			if len(cmd.Args) > 1 {
				result, checkBatchUpdatesErr := c.PostJSON[jsontext.Value](cmd.Ctx, clitypes.ImageUpdatesCheckAction(c.EnvID(), "batch"), types.BatchImageUpdateRequest{ImageRefs: cmd.Args})
				if checkBatchUpdatesErr != nil {
					return fmt.Errorf("failed to check updates: %w", checkBatchUpdatesErr)
				}
				return printBatchResults(cmd, result.Data)
			}

			result, err := c.GetJSON[jsontext.Value](cmd.Ctx, clitypes.ImageUpdatesCheck(c.EnvID(), cmd.Args[0]))
			if err != nil {
				return fmt.Errorf("failed to check updates: %w", err)
			}

			var data types.ImageUpdateResponse
			if decodeErr := json.Unmarshal(result.Data, &data); decodeErr != nil {
				return fmt.Errorf("failed to parse response: %w", decodeErr)
			}
			if app, ok := runtime.From(cmd.Ctx); ok && app != nil && app.AllConfirmed && data.Error != "" {
				return fmt.Errorf("failed to check updates: %s", data.Error)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return cmdutil.PrintRawJSON(result.Data)
			}
			return printUpdateStatus(data, cmd.Args[0])
		},
	}
	return command
}

func newCheckAllCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "check-all",
		Synopsis: "Check all images for updates",
		Hidden:   true,
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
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
	cmdutil.SetScope(cmdutil.ScopeMergedAction, cmd)
	return cmd
}

func newCheckImageCmd() *cli.Command {
	return &cli.Command{
		Name:     "check-image",
		Synopsis: "Check specific image for updates",
		Usage:    "<image-id>",
		Hidden:   true,
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.ImageUpdateResponse]{
				Method:         http.MethodGet,
				Path:           clitypes.ImageUpdatesCheckById(c.EnvID(), cmd.Args[0]),
				FailureMessage: "failed to check image update",
				Render:         func(data types.ImageUpdateResponse) error { return printUpdateStatus(data, "") },
			})
		},
	}
}

func newSummaryCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "summary",
		Synopsis: "Get image updates summary",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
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
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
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

func printBatchResults(cmd *cli.Context, raw jsontext.Value) error {
	var result types.ImageUpdateBatchResponse
	if decodeErr := json.Unmarshal(raw, &result); decodeErr != nil {
		return fmt.Errorf("failed to parse response: %w", decodeErr)
	}
	if app, ok := runtime.From(cmd.Ctx); ok && app != nil && app.AllConfirmed {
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
			rows = append(rows, []string{imageRef, "unknown", "", "", ""})
			continue
		}
		if update.Error != "" {
			rows = append(rows, []string{imageRef, "error", update.CurrentVersion, "", update.Error})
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
		rows = append(rows, []string{imageRef, "No", update.CurrentVersion, "", ""})
	}

	if tableErr := cmdutil.PrintTable(cmd, headers, rows); tableErr != nil {
		return tableErr
	}
	_, _ = fmt.Fprintf(output.Stdout(), "\nTotal: %d images checked, %d updates available\n", len(result), updatesAvailable)
	return nil
}

func printUpdateStatus(data types.ImageUpdateResponse, imageRef string) error {
	output.Header("Image Update Status")
	if imageRef != "" {
		output.KeyValue("Image", imageRef)
	}
	output.KeyValue("Has Update", strconv.FormatBool(data.HasUpdate))
	if data.HasUpdate {
		output.KeyValue("Update Type", data.UpdateType)
		output.KeyValue("Current Version", data.CurrentVersion)
		output.KeyValue("Latest Version", cmp.Or(data.LatestVersion, data.LatestDigest[:min(len(data.LatestDigest), 19)]))
	}
	output.KeyValue("Check Time", data.CheckTime.String())
	output.KeyValue("Response Time", fmt.Sprintf("%dms", data.ResponseTimeMs))
	return nil
}
