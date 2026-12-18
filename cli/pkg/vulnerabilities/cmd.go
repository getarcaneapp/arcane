package vulnerabilities

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ofkm/cli"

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
	IDHint: "the identifier", ListCmd: "arcane-cli images vulnerabilities ignored",
	GetPath: nil, ListPath: clitypes.VulnerabilitiesIgnored,
	Matches: func(item types.IgnoredVulnerability, lower, original string) bool {
		return strings.EqualFold(item.ID, original)
	},
	Label: func(item types.IgnoredVulnerability) string {
		return item.VulnerabilityID + " (" + item.ID + ")"
	},
	Promote:      func(item types.IgnoredVulnerability) *types.IgnoredVulnerability { return &item },
	IdentifierOf: func(item types.IgnoredVulnerability) string { return item.ID },
}

func Command() *cli.Command {
	command := &cli.Command{
		Name:     "vulnerabilities",
		Aliases:  []string{"vulns", "vuln", "cve"},
		Synopsis: "Manage image vulnerability scans",
		Commands: cli.Commands{
			newStatusCmd(),
			newSummaryCmd(),
			newListCmd(),
			newScanCmd(),
			newImageCmd(),
			newIgnoreCmd(),
			newIgnoredCmd(),
			newUnignoreCmd(),
		},
	}
	cmdutil.SetScope(cmdutil.ScopeResource, command)
	return command
}

func newStatusCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "status",
		Synopsis: "Show vulnerability scanner status",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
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
					if data.Version != "" {
						output.KeyValue("Version", data.Version)
					}
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newSummaryCmd() *cli.Command {
	cmd := &cli.Command{
		Name:     "summary",
		Synopsis: "Show agent-wide vulnerability summary",
		Before:   cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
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
					printSeveritySummary(data.Summary)
					return nil
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, cmd)
	return cmd
}

func newListCmd() *cli.Command {
	command := &cli.Command{
		Name:     "list",
		Aliases:  []string{"ls"},
		Synopsis: "List vulnerabilities across all scanned images",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of vulnerabilities to show"},
			cli.Flag[int]{Name: "start", Usage: cmdutil.StartFlagUsage},
			cli.Flag[bool]{Name: "all", Short: "a", Usage: cmdutil.AllFlagUsage},
			cli.Flag[string]{Name: "severity", Usage: "Comma-separated severity filter (critical,high,medium,low,unknown)"},
			cli.Flag[string]{Name: "image", Usage: "Filter by image name (substring)"},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				severity string
				image    string
				limit    int
				start    int
				all      bool
			}{
				limit:    cmd.Flag[int]("limit"),
				start:    cmd.Flag[int]("start"),
				all:      cmd.Flag[bool]("all"),
				severity: cmd.Flag[string]("severity"),
				image:    cmd.Flag[string]("image"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			query := url.Values{}
			if opts.severity != "" {
				query.Set("severity", strings.ToUpper(opts.severity))
			}
			if opts.image != "" {
				query.Set("imageName", opts.image)
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.VulnerabilityWithImage]{
				Resource: "vulnerabilities",
				Endpoint: clitypes.VulnerabilitiesAll(c.EnvID()),
				Params:   cmdutil.ListParams{Resource: "vulnerabilities", Limit: opts.limit, FallbackDefault: 20, Start: opts.start, All: opts.all},
				Query:    query,
				Headers:  []string{"CVE ID", "SEVERITY", "IMAGE", "PACKAGE", "VERSION", "FIXED IN"},
				Row: func(item types.VulnerabilityWithImage) []string {
					return []string{
						item.VulnerabilityID,
						string(item.Severity),
						item.ImageName,
						item.PkgName,
						item.InstalledVersion,
						cmp.Or(item.FixedVersion, "-"),
					}
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeMerged, command)
	return command
}

func newScanCmd() *cli.Command {
	return &cli.Command{
		Name:     "scan",
		Synopsis: "Scan an image for vulnerabilities",
		Usage:    "<image>",
		Before:   cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			imageID, err := resolveImageID(cmd.Ctx, c, cmd.Args[0])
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
					output.Header("Vulnerability Scan")
					output.KeyValue("Image", data.ImageName)
					output.KeyValue("Status", string(data.Status))
					if data.ScanPhase != "" {
						output.KeyValue("Phase", string(data.ScanPhase))
					}
					if data.Error != "" {
						output.KeyValue("Error", data.Error)
					}
					if data.ScannerVersion != "" {
						output.KeyValue("Scanner", data.ScannerVersion)
					}
					printSeveritySummary(data.Summary)
					return nil
				},
			})
		},
	}
}

func newImageCmd() *cli.Command {
	command := &cli.Command{
		Name:     "image",
		Synopsis: "List vulnerabilities for an image",
		Usage:    "<image>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "summary", Usage: "Show the scan summary instead of the detailed list"},
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of vulnerabilities to show"},
			cli.Flag[int]{Name: "start", Usage: cmdutil.StartFlagUsage},
			cli.Flag[bool]{Name: "all", Short: "a", Usage: cmdutil.AllFlagUsage},
			cli.Flag[string]{Name: "severity", Usage: "Comma-separated severity filter (critical,high,medium,low,unknown)"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				severity string
				limit    int
				start    int
				all      bool
				summary  bool
			}{
				summary:  cmd.Flag[bool]("summary"),
				limit:    cmd.Flag[int]("limit"),
				start:    cmd.Flag[int]("start"),
				all:      cmd.Flag[bool]("all"),
				severity: cmd.Flag[string]("severity"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			imageID, err := resolveImageID(cmd.Ctx, c, cmd.Args[0])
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
						output.KeyValue("Scan Time", data.ScanTime.Format(time.RFC3339))
						if data.ScanPhase != "" {
							output.KeyValue("Phase", string(data.ScanPhase))
						}
						if data.Error != "" {
							output.KeyValue("Error", data.Error)
						}
						printSeveritySummary(data.Summary)
						return nil
					},
				})
			}

			query := url.Values{}
			if opts.severity != "" {
				query.Set("severity", strings.ToUpper(opts.severity))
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
						cmp.Or(item.FixedVersion, "-"),
					}
				},
			})
		},
	}
	return command
}

func newIgnoreCmd() *cli.Command {
	command := &cli.Command{
		Name:     "ignore",
		Synopsis: "Ignore a vulnerability for an image",
		Usage:    "<cve-id>",
		Flags: cli.Flags{
			cli.Flag[string]{Name: "image", Usage: "Image containing the vulnerability", Required: true},
			cli.Flag[string]{Name: "package", Usage: "Package name containing the vulnerability", Required: true},
			cli.Flag[string]{Name: "version", Usage: "Installed version of the vulnerable package"},
			cli.Flag[string]{Name: "reason", Usage: "Reason for ignoring this vulnerability"},
		},
		Before: cmdutil.ExactArgs(1),
		Run: func(cmd *cli.Context) error {
			opts := struct {
				image   string
				pkg     string
				version string
				reason  string
			}{
				image:   cmd.Flag[string]("image"),
				pkg:     cmd.Flag[string]("package"),
				version: cmd.Flag[string]("version"),
				reason:  cmd.Flag[string]("reason"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			imageID, err := resolveImageID(cmd.Ctx, c, opts.image)
			if err != nil {
				return err
			}

			payload := types.IgnoredVulnerability{
				ImageID:          imageID,
				VulnerabilityID:  cmd.Args[0],
				PkgName:          opts.pkg,
				InstalledVersion: opts.version,
				Reason:           kit.Ternary(cmd.Flags.IsSet("reason"), &opts.reason, nil),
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
	return command
}

func newIgnoredCmd() *cli.Command {
	command := &cli.Command{
		Name:     "ignored",
		Synopsis: "List ignored vulnerabilities",
		Flags: cli.Flags{
			cli.Flag[int]{Name: "limit", Short: "n", Default: 20, Usage: "Number of ignore records to show"},
			cli.Flag[int]{Name: "start", Usage: cmdutil.StartFlagUsage},
			cli.Flag[bool]{Name: "all", Short: "a", Usage: cmdutil.AllFlagUsage},
		},
		Before: cmdutil.NoArgs,
		Run: func(cmd *cli.Context) error {
			opts := struct {
				limit int
				start int
				all   bool
			}{
				limit: cmd.Flag[int]("limit"),
				start: cmd.Flag[int]("start"),
				all:   cmd.Flag[bool]("all"),
			}

			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}

			return cmdutil.RunList(cmd, c, cmdutil.ListSpec[types.IgnoredVulnerability]{
				Resource: "ignored vulnerabilities",
				Endpoint: clitypes.VulnerabilitiesIgnored(c.EnvID()),
				Params:   cmdutil.ListParams{Resource: "vulnerabilities", Limit: opts.limit, FallbackDefault: 20, Start: opts.start, All: opts.all},
				Headers:  []string{"ID", "CVE ID", "IMAGE ID", "PACKAGE", "REASON", "CREATED"},
				Row: func(item types.IgnoredVulnerability) []string {
					imageID := strings.TrimPrefix(item.ImageID, "sha256:")
					imageID = imageID[:min(len(imageID), 12)]
					return []string{
						item.ID,
						item.VulnerabilityID,
						imageID,
						item.PkgName,
						cmp.Or(kit.FromPtr(item.Reason), "-"),
						item.CreatedAt.Format(time.RFC3339),
					}
				},
			})
		},
	}
	cmdutil.SetScope(cmdutil.ScopeRead, command)
	return command
}

func newUnignoreCmd() *cli.Command {
	command := &cli.Command{
		Name:     "unignore",
		Synopsis: "Remove a vulnerability ignore record",
		Usage:    "<ignore-id>",
		Flags: cli.Flags{
			cli.Flag[bool]{Name: "force", Short: "f", Usage: "Skip the confirmation prompt"},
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
				Prompt:         fmt.Sprintf("Are you sure you want to remove ignore record %s?", cmd.Args[0]),
				Path:           clitypes.VulnerabilityIgnored(c.EnvID(), cmd.Args[0]),
				FailureMessage: "failed to remove ignore record",
				SuccessMessage: fmt.Sprintf("Ignore record %s removed", cmd.Args[0]),
			})
		},
	}
	cmdutil.SetResource(ignoreRef, command)
	return command
}

func printSeveritySummary(s *types.VulnerabilitySeveritySummary) {
	if s == nil {
		output.Info("No vulnerability data available")
		return
	}
	output.KeyValue("Critical", s.Critical)
	output.KeyValue("High", s.High)
	output.KeyValue("Medium", s.Medium)
	output.KeyValue("Low", s.Low)
	output.KeyValue("Unknown", s.Unknown)
	output.KeyValue("Total", s.Total)
}

func resolveImageID(ctx context.Context, c *client.Client, identifier string) (string, error) {
	resolved, _, err := images.ImageRef.Resolve(ctx, c, identifier, false)
	if err != nil {
		return "", err
	}
	return resolved.ID, nil
}
