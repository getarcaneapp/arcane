package vulnerabilities

import (
	"cmp"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/cmdutil"
	"getarcane.dev/cli/v3/internal/output"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

func newOverviewCmd() *cobra.Command {
	return &cobra.Command{
		Annotations:  map[string]string{"arcane:scope": cmdutil.ScopeMerged},
		Use:          "overview",
		Short:        "Show the risk score and what to fix first",
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cmdutil.ClientFromCommand(cmd)
			if err != nil {
				return err
			}
			return cmdutil.Run(cmd, c, cmdutil.Spec[types.RiskOverview]{
				Method:         http.MethodGet,
				Path:           clitypes.VulnerabilitiesOverview(c.EnvID()),
				FailureMessage: "failed to get the security overview",
				Render:         renderOverview,
			})
		},
	}
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "get <image>",
		Short:        "Show the last scan of an image and which packages to fix",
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
			scanErr := cmdutil.Run(cmd, c, cmdutil.Spec[types.VulnerabilityScanResult]{
				Method:         http.MethodGet,
				Path:           clitypes.ImageVulnerabilities(c.EnvID(), imageID),
				FailureMessage: "failed to get the last scan",
				Render: func(data types.VulnerabilityScanResult) error {
					output.Header("Last Scan")
					output.KeyValue("Image", data.ImageName)
					output.KeyValue("Status", string(data.Status))
					output.KeyValue("Scanned", cmp.Or(data.CompletedAt, &data.ScanTime))
					output.KeyValue("Scanner", data.ScannerVersion)
					output.KeyValue("Phase", strings.ReplaceAll(string(data.ScanPhase), "_", " "))
					output.KeyValue("Error", data.Error)
					if data.Status != types.VulnerabilityScanStatusCompleted && data.CompletedAt == nil {
						return nil
					}
					printSeveritySummary(data.Summary)
					if data.Insights == nil {
						return nil
					}
					output.KeyValue("Fixable", data.Insights.FixableCount)
					output.KeyValue("Known Exploited", data.Insights.KnownExploitedCount)
					output.KeyValue("Risk", riskText(data.Insights.VulnerabilityPatchPriority))
					output.KeyValue("Image Use", string(data.Insights.Exposure))
					if data.Insights.HighestVulnerabilityID != "" {
						output.KeyValue("Most Severe", fmt.Sprintf("%s (CVSS %.1f)", data.Insights.HighestVulnerabilityID, data.Insights.HighestCVSS))
					}
					if len(data.Insights.TopPackages) == 0 {
						return nil
					}
					rows := make([][]string, len(data.Insights.TopPackages))
					for i, pkg := range data.Insights.TopPackages {
						rows[i] = []string{pkg.PkgName, string(pkg.Severity), strconv.Itoa(pkg.Count), pkg.InstalledVersion, pkg.FixedVersion}
					}
					output.Header("Packages to Fix First")
					return output.Table([]string{"PACKAGE", "SEVERITY", "VULNERABILITIES", "VERSION", "FIXED IN"}, rows)
				},
			})
			return scanError(args[0], scanErr)
		},
	}
}

func renderOverview(data types.RiskOverview) error {
	output.Header("Security Overview")
	output.KeyValue("Images Scanned", fmt.Sprintf("%d of %d", data.Drivers.ImagesScanned, data.Drivers.ImagesTotal))
	if data.Drivers.ImagesScanned == 0 {
		output.Info("No scan results yet. Run `arcane-cli images vulnerabilities scan <image>`")
		return nil
	}
	output.KeyValue("Risk", riskText(data.VulnerabilityPatchPriority))
	if data.Delta7d != nil {
		output.KeyValue("Change in 7 Days", kit.Ternary(*data.Delta7d == 0, "none", fmt.Sprintf("%+d", *data.Delta7d)))
	}
	if data.ScoreDriver != nil {
		output.KeyValue("Fix First", fmt.Sprintf("%s in %s (update %s to %s)", data.ScoreDriver.VulnerabilityID, data.ScoreDriver.ImageName, data.ScoreDriver.PkgName, data.ScoreDriver.FixedVersion))
	}
	printSeveritySummary(&data.Summary)
	output.KeyValue("Fixable", data.Drivers.Fixable)
	output.KeyValue("Running Critical/High", data.Drivers.ExposedCriticalHigh)
	switch {
	case !data.ThreatIntel.Enabled:
		output.KeyValue("Threat Data", "off, so known exploits are not counted")
	case data.ThreatIntel.LastSyncedAt == nil:
		output.KeyValue("Threat Data", "not synced yet, so known exploits are not counted")
	default:
		output.KeyValue("Known Exploited", data.Drivers.KnownExploited)
		output.KeyValue("Overdue to Fix", data.Drivers.OverdueKnownExploited)
		output.KeyValue("Likely Exploited", data.Drivers.HighEPSS)
		output.KeyValue("Threat Data", output.Time(*data.ThreatIntel.LastSyncedAt)+kit.Ternary(data.ThreatIntel.Stale, " (out of date)", ""))
	}

	imageHeaders := []string{"IMAGE", "RISK", "USE", "USED BY", "CRITICAL", "HIGH", "FIXABLE", "KNOWN EXPLOITED"}
	if err := cmdutil.PrintAgentTable("Images at Most Risk", imageHeaders, data.RiskiestImages, func(image types.RiskImage) []string {
		usedBy := make([]string, 0, len(image.UsedBy))
		for _, user := range image.UsedBy {
			usedBy = append(usedBy, user.Name)
		}
		return []string{
			image.ImageName,
			riskText(image.VulnerabilityPatchPriority),
			string(image.Exposure),
			strings.Join(usedBy, ", "),
			strconv.Itoa(image.Critical),
			strconv.Itoa(image.High),
			strconv.Itoa(image.Fixable),
			strconv.Itoa(image.KnownExploited),
		}
	}); err != nil {
		return err
	}
	headers := []string{"CVE ID", "SEVERITY", "PACKAGE", "FIXED IN", "IMAGES", "KNOWN EXPLOITED"}
	if err := cmdutil.PrintAgentTable("Vulnerabilities at Most Risk", headers, data.RiskiestFindings, findingRow); err != nil {
		return err
	}
	return cmdutil.PrintAgentTable("Vulnerabilities in Most Images", headers, data.PrevalentFindings, findingRow)
}

func findingRow(finding types.RiskFinding) []string {
	return []string{
		finding.VulnerabilityID,
		string(finding.Severity),
		finding.PkgName,
		finding.FixedVersion,
		strconv.Itoa(finding.ImagesAffected),
		kit.Ternary(finding.KnownExploited, "Yes", "No"),
	}
}

func riskText(priority types.VulnerabilityPatchPriority) string {
	if priority.ScoreStatus == types.VulnerabilityScoreStatusUnavailable {
		return "not scored"
	}
	return fmt.Sprintf("%d of 100 (%s)", priority.RiskScore, priority.RiskBand)
}
