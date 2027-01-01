package vulnerabilities

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/cli/v3/pkg/images"
	"getarcane.dev/types/v3"
)

var ignoreRef = cmdutil.ResourceRef[types.IgnoredVulnerability, types.IgnoredVulnerability]{
	EnvironmentScoped: true,
	Singular:          "ignore", Plural: "ignores",
	IDHint: "the ignore ID", ListCmd: "arcane-cli images vulnerabilities ignored",
	SearchCandidates: func(ctx context.Context, c *client.Client, identifier string) ([]types.IgnoredVulnerability, error) {
		ignored, err := c.GetJSON[[]types.IgnoredVulnerability](ctx, clitypes.VulnerabilitiesIgnored(c.EnvID())+"?limit="+strconv.Itoa(cmdutil.ShowAllLimit))
		if err != nil {
			return nil, fmt.Errorf("failed to list ignored vulnerabilities: %w", err)
		}
		return slices.DeleteFunc(ignored.Data, func(item types.IgnoredVulnerability) bool { return !strings.EqualFold(item.ID, identifier) }), nil
	},
	Label: func(item types.IgnoredVulnerability) string {
		return item.VulnerabilityID + " (" + item.ID + ")"
	},
	Promote:      func(item types.IgnoredVulnerability) *types.IgnoredVulnerability { return &item },
	IdentifierOf: func(item types.IgnoredVulnerability) string { return item.ID },
}

func Command() *cobra.Command {
	command := &cobra.Command{
		Annotations: map[string]string{"arcane:scope": cmdutil.ScopeResource},
		Use:         "vulnerabilities",
		Aliases:     []string{"vulns", "vuln", "cve"},
		Short:       "Manage image vulnerability scans",
	}
	command.AddCommand(
		newStatusCmd(), newSummaryCmd(), newListCmd(), newScanCmd(), newImageCmd(), newIgnoreCmd(), newIgnoredCmd(), newUnignoreCmd(),
		newOverviewCmd(), newGetCmd(), newScansCmd(), newImagesCmd(), newExportCmd(), newBulkCmd(),
	)
	return command
}

func newStatusCmd() *cobra.Command {
	return &cobra.Command{
		Annotations:  map[string]string{"arcane:scope": cmdutil.ScopeRead},
		Use:          "status",
		Short:        "Show vulnerability scanner status",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.VulnerabilityScannerStatus]{
				Method:         http.MethodGet,
				Path:           clitypes.VulnerabilitiesScannerStatus(c.EnvID()),
				FailureMessage: "failed to get scanner status",
				Render: func(data types.VulnerabilityScannerStatus) error {
					output.Header("Vulnerability Scanner")
					output.KeyValue("Available", data.Available)
					output.KeyValue("Version", data.Version)
					return nil
				},
			})
		},
	}
}

func newSummaryCmd() *cobra.Command {
	return &cobra.Command{
		Annotations:  map[string]string{"arcane:scope": cmdutil.ScopeRead},
		Use:          "summary",
		Short:        "Count vulnerabilities across all scanned images",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.EnvironmentVulnerabilitySummary]{
				Method:         http.MethodGet,
				Path:           clitypes.VulnerabilitiesSummary(c.EnvID()),
				FailureMessage: "failed to get vulnerability summary",
				Render: func(data types.EnvironmentVulnerabilitySummary) error {
					output.Header("Vulnerability Summary")
					output.KeyValue("Total Images", data.TotalImages)
					output.KeyValue("Scanned Images", data.ScannedImages)
					output.KeyValue("Need Attention", fmt.Sprintf("%d critical or high", data.ActionableCount))
					printSeveritySummary(kit.Ternary(data.ScannedImages == 0, nil, data.Summary))
					return nil
				},
			})
		},
	}
}

func newListCmd() *cobra.Command {
	var opts struct {
		sort    string
		order   string
		filters findingFilters
		limit   int
		start   int
		all     bool
		ignored bool
	}
	command := &cobra.Command{
		Annotations:  map[string]string{"arcane:scope": cmdutil.ScopeMerged},
		Use:          "list",
		Aliases:      []string{"ls"},
		Short:        "List vulnerabilities across all scanned images",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			headers := []string{"CVE ID", "SEVERITY", "IMAGE", "PACKAGE", "VERSION", "FIXED IN"}
			if opts.ignored {
				headers = append(headers, "IGNORE ID")
			}
			found := 0
			listErr := cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.VulnerabilityWithImage]{
				Resource: "vulnerabilities",
				Endpoint: clitypes.VulnerabilitiesAll(c.EnvID()),
				Params:   cmdutil.ListParams{Resource: "vulnerabilities", Limit: opts.limit, FallbackDefault: 20, Start: opts.start, All: opts.all},
				Query:    findingsQuery(opts.filters, opts.ignored, opts.sort, opts.order),
				Headers:  headers,
				Row: func(item types.VulnerabilityWithImage) []string {
					found++
					return []string{
						item.VulnerabilityID,
						string(item.Severity),
						item.ImageName,
						item.PkgName,
						item.InstalledVersion,
						item.FixedVersion,
						item.IgnoreID,
					}
				},
			})
			if listErr != nil || found > 0 || opts.ignored || cmdutil.JSONOutputEnabled(cmd) {
				return listErr
			}
			return images.WarnUnscanned(cmd, c)
		},
	}
	command.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of vulnerabilities to show")
	command.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	command.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	addFindingFilters(command, &opts.filters)
	command.Flags().BoolVar(&opts.ignored, "ignored", false, "Show the ignored vulnerabilities instead")
	addSortFlags(command, &opts.sort, &opts.order, "severity", "vulnerabilityId", "pkgName", "installedVersion", "fixedVersion", "imageName")
	return command
}

func newScanCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "scan <image>",
		Short:        "Scan an image for vulnerabilities",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			imageID, err := resolveImageID(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}

			// Scans can take a long time on large images.
			c.SetTimeout(30 * time.Minute)

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.VulnerabilityScanResult]{
				Method:         http.MethodPost,
				Path:           clitypes.ImageVulnerabilitiesScan(c.EnvID(), imageID),
				Body:           nil,
				FailureMessage: "failed to scan image",
				Render: func(data types.VulnerabilityScanResult) error {
					if data.Status == types.VulnerabilityScanStatusPending || data.Status == types.VulnerabilityScanStatusScanning {
						output.Success("Scanning %s", data.ImageName)
						output.Info("Follow it with `arcane-cli images vulnerabilities get %s --agent %s`", args[0], c.EnvID())
						return nil
					}
					output.Header("Vulnerability Scan")
					output.KeyValue("Image", data.ImageName)
					output.KeyValue("Status", string(data.Status))
					output.KeyValue("Error", data.Error)
					output.KeyValue("Scanner", data.ScannerVersion)
					printSeveritySummary(data.Summary)
					return nil
				},
			})
		},
	}
}

func newImageCmd() *cobra.Command {
	var opts struct {
		severity severityList
		search   string
		sort     string
		order    string
		limit    int
		start    int
		all      bool
		summary  bool
	}
	command := &cobra.Command{
		Use:          "image <image>",
		Short:        "List vulnerabilities for an image",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			imageID, err := resolveImageID(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}

			if opts.summary {
				return cmdutil.Run(cmd, c, cmdutil.Spec[types.VulnerabilityScanSummary]{
					Method:         http.MethodGet,
					Path:           clitypes.ImageVulnerabilitiesSummary(c.EnvID(), imageID),
					FailureMessage: "failed to get image vulnerability summary",
					Render: func(data types.VulnerabilityScanSummary) error {
						output.Header("Image Vulnerability Summary")
						output.KeyValue("Image ID", data.ImageID)
						output.KeyValue("Status", string(data.Status))
						output.KeyValue("Scanned", cmp.Or(data.CompletedAt, &data.ScanTime))
						output.KeyValue("Phase", strings.ReplaceAll(string(data.ScanPhase), "_", " "))
						output.KeyValue("Error", data.Error)
						if hasResults(data) {
							printSeveritySummary(data.Summary)
						}
						return nil
					},
				})
			}

			if !cmdutil.JSONOutputEnabled(cmd) {
				scan, scanErr := c.GetJSON[types.VulnerabilityScanSummary](cmd.Context(), clitypes.ImageVulnerabilitiesSummary(c.EnvID(), imageID))
				if scanErr != nil {
					return scanError(args[0], scanErr)
				}
				switch {
				case scan.Data.Status != types.VulnerabilityScanStatusCompleted && scan.Data.CompletedAt != nil:
					latest := kit.Ternary(scan.Data.Status == types.VulnerabilityScanStatusFailed, "failed: "+scan.Data.Error, "is still running")
					output.Info("These results are from %s. The latest scan %s", output.Time(*scan.Data.CompletedAt), latest)
				case hasResults(scan.Data):
				case scan.Data.Status == types.VulnerabilityScanStatusFailed:
					return fmt.Errorf("the last scan of %s failed: %s", args[0], scan.Data.Error)
				default:
					output.Info("The scan of %s is still running, so there are no results yet", args[0])
					return nil
				}
			}

			query := findingsQuery(findingFilters{severity: opts.severity, search: opts.search}, false, opts.sort, opts.order)
			if !cmdutil.JSONOutputEnabled(cmd) && opts.sort == "" && opts.order == "" {
				query.Set("sort", "severity")
				query.Set("order", "desc")
			}
			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.Vulnerability]{
				Resource: "vulnerabilities",
				Endpoint: clitypes.ImageVulnerabilitiesList(c.EnvID(), imageID),
				Params:   cmdutil.ListParams{Resource: "vulnerabilities", Limit: opts.limit, FallbackDefault: 20, Start: opts.start, All: opts.all},
				Query:    query,
				Headers:  []string{"CVE ID", "SEVERITY", "PACKAGE", "VERSION", "FIXED IN"},
				Row: func(item types.Vulnerability) []string {
					return []string{
						item.VulnerabilityID,
						string(item.Severity),
						item.PkgName,
						item.InstalledVersion,
						item.FixedVersion,
					}
				},
			})
		},
	}
	command.Flags().BoolVar(&opts.summary, "summary", false, "Show the scan summary instead of the detailed list")
	command.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of vulnerabilities to show")
	command.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	command.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	command.Flags().Var(&opts.severity, "severity", severityUsage)
	command.Flags().StringVar(&opts.search, "search", "", "Only show vulnerabilities whose ID, package or title contains this text")
	addSortFlags(command, &opts.sort, &opts.order, "severity", "vulnerabilityId", "pkgName", "installedVersion", "fixedVersion")
	return command
}

func newIgnoreCmd() *cobra.Command {
	var opts struct {
		image   string
		pkg     string
		version string
		reason  string
	}
	command := &cobra.Command{
		Use:          "ignore <cve-id>",
		Short:        "Ignore a vulnerability for an image",
		Example:      `  arcane-cli images vulnerabilities ignore CVE-2026-1234 --image nginx:alpine --package openssl --reason "Not reachable"`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			imageID, err := resolveImageID(cmd.Context(), c, opts.image)
			if err != nil {
				return err
			}

			payload := types.IgnoredVulnerability{
				ImageID:          imageID,
				VulnerabilityID:  args[0],
				PkgName:          opts.pkg,
				InstalledVersion: opts.version,
				Reason:           kit.Ternary(cmd.Flags().Changed("reason"), &opts.reason, nil),
			}

			return cmdutil.Run(cmd, c, cmdutil.Spec[types.IgnoredVulnerability]{
				Method:         http.MethodPost,
				Path:           clitypes.VulnerabilitiesIgnored(c.EnvID()),
				Body:           payload,
				FailureMessage: "failed to ignore vulnerability",
				Render: func(data types.IgnoredVulnerability) error {
					output.Success("Vulnerability %s ignored", data.VulnerabilityID)
					output.KeyValue("Ignore ID", data.ID)
					return nil
				},
			})
		},
	}
	command.Flags().StringVar(&opts.image, "image", "", "Image containing the vulnerability")
	command.Flags().StringVar(&opts.pkg, "package", "", "Package name containing the vulnerability")
	command.Flags().StringVar(&opts.version, "version", "", "Installed version of the vulnerable package")
	command.Flags().StringVar(&opts.reason, "reason", "", "Reason for ignoring this vulnerability")
	_ = command.MarkFlagRequired("image")
	_ = command.MarkFlagRequired("package")
	return command
}

func newIgnoredCmd() *cobra.Command {
	var opts struct {
		search string
		sort   string
		order  string
		limit  int
		start  int
		all    bool
	}
	command := &cobra.Command{
		Annotations:  map[string]string{"arcane:scope": cmdutil.ScopeRead},
		Use:          "ignored",
		Short:        "List ignored vulnerabilities",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.IgnoredVulnerability]{
				Resource: "ignored vulnerabilities",
				Endpoint: clitypes.VulnerabilitiesIgnored(c.EnvID()),
				Params:   cmdutil.ListParams{Resource: "vulnerabilities", Limit: opts.limit, FallbackDefault: 20, Start: opts.start, All: opts.all},
				Query:    findingsQuery(findingFilters{search: opts.search}, false, opts.sort, opts.order),
				Headers:  []string{"ID", "CVE ID", "IMAGE ID", "PACKAGE", "REASON", "CREATED"},
				Row: func(item types.IgnoredVulnerability) []string {
					imageID := strings.TrimPrefix(item.ImageID, "sha256:")
					imageID = imageID[:min(len(imageID), 12)]
					return []string{
						item.ID,
						item.VulnerabilityID,
						imageID,
						item.PkgName,
						kit.FromPtr(item.Reason),
						output.Time(item.CreatedAt),
					}
				},
			})
		},
	}
	command.Flags().IntVarP(&opts.limit, "limit", "n", 20, "Number of ignore records to show")
	command.Flags().IntVar(&opts.start, "start", 0, cmdutil.StartFlagUsage)
	command.Flags().BoolVarP(&opts.all, "all", "a", false, cmdutil.AllFlagUsage)
	command.Flags().StringVar(&opts.search, "search", "", "Only show records whose CVE ID, package, version, image ID or reason contains this text")
	addSortFlags(command, &opts.sort, &opts.order, "createdAt", "vulnerabilityId")
	return command
}

func newUnignoreCmd() *cobra.Command {
	var opts struct {
		force bool
	}
	command := &cobra.Command{
		Use:          "unignore <ignore-id>",
		Short:        "Remove a vulnerability ignore record",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.RunDelete(cmd, c, cmdutil.DeleteSpec{
				Force:          opts.force,
				Prompt:         fmt.Sprintf("Are you sure you want to remove ignore record %s?", args[0]),
				Path:           clitypes.VulnerabilityIgnored(c.EnvID(), args[0]),
				FailureMessage: "failed to remove ignore record",
				SuccessMessage: fmt.Sprintf("Ignore record %s removed", args[0]),
			})
		},
	}
	command.Flags().BoolVarP(&opts.force, "force", "f", false, "Skip the confirmation prompt")
	cmdutil.SetResource(ignoreRef, command)
	return command
}

func printSeveritySummary(s *types.VulnerabilitySeveritySummary) {
	if s == nil {
		output.Info("No scan results yet. Run `arcane-cli images vulnerabilities scan <image>`")
		return
	}
	output.KeyValue("Critical", s.Critical)
	output.KeyValue("High", s.High)
	output.KeyValue("Medium", s.Medium)
	output.KeyValue("Low", s.Low)
	output.KeyValue("Unknown", s.Unknown)
	output.KeyValue("Total", s.Total)
}

func hasResults(scan types.VulnerabilityScanSummary) bool {
	return scan.Status == types.VulnerabilityScanStatusCompleted || scan.CompletedAt != nil || kit.FromPtr(scan.Summary).Total > 0
}

func scanError(image string, err error) error {
	if statusErr, ok := errors.AsType[*client.StatusError](err); ok && statusErr.StatusCode == http.StatusNotFound {
		return fmt.Errorf("%s has not been scanned yet; run `arcane-cli images vulnerabilities scan %s`", image, image)
	}
	return err
}

func resolveImageID(ctx context.Context, c *client.Client, identifier string) (string, error) {
	resolved, _, err := images.ImageRef.Resolve(ctx, c, identifier, false)
	if err != nil {
		return "", err
	}
	return resolved.ID, nil
}
