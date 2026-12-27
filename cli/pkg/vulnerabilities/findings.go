package vulnerabilities

import (
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/cli/v3/pkg/images"
	"getarcane.dev/types/v3"
)

type (
	severityList string

	findingFilters struct {
		severity severityList
		image    string
		search   string
		fixable  bool
	}
)

const severityUsage = "Comma-separated severity filter (critical,high,medium,low,unknown)"

func (s *severityList) String() string { return string(*s) }

func (s *severityList) Type() string { return "string" }

func (s *severityList) Set(value string) error {
	severities := strings.Split(strings.ToUpper(value), ",")
	for i, severity := range severities {
		severities[i] = strings.TrimSpace(severity)
		if value != "" && !slices.Contains([]string{"CRITICAL", "HIGH", "MEDIUM", "LOW", "UNKNOWN"}, severities[i]) {
			return fmt.Errorf("unknown severity %q (allowed: critical, high, medium, low, unknown)", strings.ToLower(severities[i]))
		}
	}
	*s = severityList(strings.Join(severities, ","))
	return nil
}

func newImagesCmd() *cobra.Command {
	var severity severityList
	command := &cobra.Command{
		Annotations:  map[string]string{"arcane:scope": cmdutil.ScopeMerged},
		Use:          "images",
		Short:        "List the images that have vulnerabilities",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[[]string]{
				Method:         http.MethodGet,
				Path:           cmdutil.AppendQuery(clitypes.VulnerabilitiesImages(c.EnvID()), findingsQuery(findingFilters{severity: severity}, false, "", "")),
				FailureMessage: "failed to list images with vulnerabilities",
				Render: func(names []string) error {
					rows := make([][]string, len(names))
					for i, name := range names {
						rows[i] = []string{name}
					}
					if tableErr := cmdutil.PrintTable(cmd, []string{"IMAGE"}, rows, cmdutil.TableSummary{Resource: "images with vulnerabilities"}); tableErr != nil || len(rows) > 0 {
						return tableErr
					}
					return images.WarnUnscanned(cmd, c)
				},
			})
		},
	}
	command.Flags().Var(&severity, "severity", severityUsage)
	return command
}

func newScansCmd() *cobra.Command {
	return &cobra.Command{
		Annotations:  map[string]string{"arcane:scope": cmdutil.ScopeRead},
		Use:          "scans",
		Short:        "Show the last scan of every image",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			listed, err := c.GetJSON[[]types.ImageSummary](cmd.Context(), clitypes.Images(c.EnvID())+"?sort=repo&limit="+strconv.Itoa(cmdutil.ShowAllLimit))
			if err != nil {
				return fmt.Errorf("failed to list images: %w", err)
			}
			ids := make([]string, len(listed.Data))
			for i, image := range listed.Data {
				ids[i] = image.ID
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.VulnerabilityScanSummariesResponse]{
				Method:         http.MethodPost,
				Path:           clitypes.ImagesVulnerabilitySummaries(c.EnvID()),
				Body:           types.VulnerabilityScanSummariesRequest{ImageIDs: ids},
				FailureMessage: "failed to get scans",
				Render: func(data types.VulnerabilityScanSummariesResponse) error {
					rows := make([][]string, len(listed.Data))
					for i, image := range listed.Data {
						name := strings.TrimPrefix(image.ID, "sha256:")
						name = name[:min(len(name), 12)]
						if len(image.RepoTags) > 0 {
							name = image.RepoTags[0]
						}
						scan := kit.FromPtr(data.Summaries[image.ID])
						rows[i] = []string{name, cmp.Or(string(scan.Status), "not scanned"), output.Time(scan.ScanTime), "", "", "", "", ""}
						if scan.Summary != nil && hasResults(scan) {
							for column, count := range []int{scan.Summary.Critical, scan.Summary.High, scan.Summary.Medium, scan.Summary.Low, scan.Summary.Total} {
								rows[i][column+3] = strconv.Itoa(count)
							}
						}
					}
					return cmdutil.PrintTable(cmd, []string{"IMAGE", "STATUS", "SCANNED", "CRITICAL", "HIGH", "MEDIUM", "LOW", "TOTAL"}, rows, cmdutil.TableSummary{Resource: "images"})
				},
			})
		},
	}
}

func newExportCmd() *cobra.Command {
	var opts struct {
		sort    string
		order   string
		filters findingFilters
		ignored bool
	}
	command := &cobra.Command{
		Annotations: map[string]string{"arcane:scope": cmdutil.ScopeMerged},
		Use:         "export [output-file]",
		Short:       "Save vulnerabilities as a CSV file",
		Example: `  arcane-cli images vulnerabilities export findings.csv --severity critical,high
  arcane-cli images vulnerabilities export - --fixable | sort`,
		Long:         "Save every vulnerability that matches the filters as a CSV file. Pass - to write to stdout.",
		SilenceUsage: true,
		Args:         cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			toStdout := slices.Equal(args, []string{"-"})
			if toStdout && cmdutil.JSONOutputEnabled(cmd) {
				return errors.New("the export is a CSV file; pass a file name with --json, or drop --json")
			}
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			c.SetTimeout(30 * time.Minute)
			resp, err := c.Request(cmd.Context(), http.MethodGet, cmdutil.AppendQuery(clitypes.VulnerabilitiesExport(c.EnvID()), findingsQuery(opts.filters, opts.ignored, opts.sort, opts.order)), nil)
			if err != nil {
				return fmt.Errorf("failed to export vulnerabilities: %w", err)
			}
			defer func() { _ = resp.Body.Close() }()
			if statusErr := cmdutil.EnsureSuccessStatus(resp); statusErr != nil {
				return fmt.Errorf("failed to export vulnerabilities: %w", statusErr)
			}

			outputFile := cmp.Or(slices.Concat(args, []string{""})[0], "vulnerabilities-"+time.Now().Format("20060102-150405")+".csv")
			missing := missingAgents(resp.Header.Get("X-Arcane-Failed-Environments"))
			if toStdout {
				if output.IsTerminal(output.Stdout()) {
					content, readErr := io.ReadAll(resp.Body)
					_, printErr := fmt.Fprint(output.Stdout(), images.WithoutControlCodes(string(content)))
					err = errors.Join(readErr, printErr)
				} else {
					_, err = io.Copy(output.Stdout(), resp.Body)
				}
				if err != nil {
					err = fmt.Errorf("failed to write the export: %w", err)
				}
				return errors.Join(err, missing, images.WarnUnscanned(cmd, c))
			}
			written, err := saveExport(cmd, outputFile, resp)
			if err != nil {
				return fmt.Errorf("failed to write the export: %w", err)
			}
			if cmdutil.JSONOutputEnabled(cmd) {
				return errors.Join(missing, cmdutil.PrintJSON(struct {
					Path  string `json:"path"`
					Bytes int64  `json:"bytes"`
				}{Path: outputFile, Bytes: written}))
			}
			output.Success("Saved %s (%s)", outputFile, output.Bytes(written))
			return errors.Join(missing, images.WarnUnscanned(cmd, c))
		},
	}
	addFindingFilters(command, &opts.filters)
	command.Flags().BoolVar(&opts.ignored, "ignored", false, "Export the ignored vulnerabilities instead")
	addSortFlags(command, &opts.sort, &opts.order, "severity", "vulnerabilityId", "pkgName", "installedVersion", "fixedVersion", "imageName")
	return command
}

func newBulkCmd() *cobra.Command {
	command := &cobra.Command{
		Use:   "bulk",
		Short: "Ignore or restore many vulnerabilities at once",
	}
	command.AddCommand(newBulkActionCmd("ignore"), newBulkActionCmd("unignore"))
	return command
}

func newBulkActionCmd(action string) *cobra.Command {
	var opts struct {
		filters findingFilters
		all     bool
		force   bool
	}
	ignore := action == "ignore"
	command := &cobra.Command{
		Annotations:  map[string]string{"arcane:scope": cmdutil.ScopeMergedAction},
		Use:          action,
		Short:        kit.Ternary(ignore, "Ignore every vulnerability that matches the filters", "Stop ignoring every vulnerability that matches the filters"),
		Example:      fmt.Sprintf("  arcane-cli images vulnerabilities bulk %s --image nginx --severity low,unknown", action),
		SilenceUsage: true,
		Args: func(cmd *cobra.Command, args []string) error {
			if opts.all == (opts.filters != findingFilters{}) {
				return errors.New("pass at least one filter such as --severity or --image, or --all on its own")
			}
			return cobra.NoArgs(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			confirmed, err := cmdutil.ConfirmOrCancel(cmd, cmdutil.ConfirmOptions{
				Label: cmd.Short + "?",
				Force: opts.force,
			})
			if err != nil || !confirmed {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.VulnerabilityBulkIgnoreResponse]{
				Method: http.MethodPost,
				Path:   clitypes.VulnerabilitiesIgnoredBulk(c.EnvID(), action),
				Body: types.BulkVulnerabilityFilters{
					Search:       opts.filters.search,
					Severity:     string(opts.filters.severity),
					ImageName:    opts.filters.image,
					FixAvailable: opts.filters.fixable,
				},
				FailureMessage: "failed to " + action + " vulnerabilities",
				Render: func(data types.VulnerabilityBulkIgnoreResponse) error {
					if data.AffectedCount == 0 {
						output.Info("No vulnerability matches the filters")
						return nil
					}
					output.Success("%s %d %s", kit.Ternary(ignore, "Ignored", "Restored"), data.AffectedCount, kit.Ternary(data.AffectedCount == 1, "vulnerability", "vulnerabilities"))
					return nil
				},
			})
		},
	}
	addFindingFilters(command, &opts.filters)
	command.Flags().BoolVar(&opts.all, "all", false, "Match every vulnerability")
	command.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	return command
}

func addFindingFilters(command *cobra.Command, filters *findingFilters) {
	command.Flags().Var(&filters.severity, "severity", severityUsage)
	command.Flags().StringVar(&filters.image, "image", "", "Filter by image name (substring)")
	command.Flags().StringVar(&filters.search, "search", "", "Show only vulnerabilities whose ID, package, version or title contains this text")
	command.Flags().BoolVar(&filters.fixable, "fixable", false, "Show only vulnerabilities that a newer package version fixes")
}

func addSortFlags(command *cobra.Command, sort, order *string, fields ...string) {
	cmdutil.EnumVarP(command, command.Flags(), sort, "sort", "", "", "Field to sort by", fields...)
	cmdutil.EnumVarP(command, command.Flags(), order, "order", "", "", "Sort order", "asc", "desc")
}

func findingsQuery(filters findingFilters, ignored bool, sort, order string) url.Values {
	query := url.Values{}
	for key, value := range map[string]string{
		"severity":     string(filters.severity),
		"imageName":    filters.image,
		"search":       filters.search,
		"fixAvailable": kit.Ternary(filters.fixable, "true", ""),
		"ignored":      kit.Ternary(ignored, "true", ""),
		"sort":         sort,
		"order":        order,
	} {
		if value != "" {
			query.Set(key, value)
		}
	}
	return query
}

func saveExport(cmd *cobra.Command, outputFile string, resp *http.Response) (int64, error) {
	outputPath, err := filepath.Abs(outputFile)
	if err != nil {
		return 0, err
	}
	file, err := acfs.Host{Special: true}.OpenFile(cmd.Context(), outputPath, acfs.OpenOptions{
		Mode:     0o600,
		Write:    true,
		Create:   true,
		Truncate: true,
	})
	if err != nil {
		return 0, err
	}
	written, copyErr := output.Copy(cmd.Context(), file, resp.Body, output.TransferOptions{
		Total:        resp.ContentLength,
		Label:        "Exporting vulnerabilities",
		ShowProgress: !cmdutil.JSONOutputEnabled(cmd),
	})
	return written, errors.Join(copyErr, file.Close())
}

func missingAgents(header string) error {
	if header == "" {
		return nil
	}
	decoded, err := url.PathUnescape(header)
	if err != nil {
		return fmt.Errorf("failed to read which agents are missing from the export: %w", err)
	}
	var failures []types.EnvironmentFailure
	if err = json.Unmarshal([]byte(decoded), &failures); err != nil {
		return fmt.Errorf("failed to read which agents are missing from the export: %w", err)
	}
	missing := make([]error, len(failures))
	for i, failure := range failures {
		missing[i] = fmt.Errorf("%s is missing from the export: %s", cmp.Or(failure.Environment.Name, failure.Environment.ID), failure.Message)
	}
	return errors.Join(missing...)
}
