package templates

import (
	"cmp"
	"context"
	"fmt"
	"html"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	shoutrrrTypes "github.com/nicholas-fedor/shoutrrr/pkg/types"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/pkg/notifications"
	"getarcane.dev/types/v3"
)

type (
	Service struct {
		appURL func() string
	}
)

func NewService(appURL func() string) *Service {
	return &Service{appURL: appURL}
}

func (s *Service) emailRenderer(build func(appURL string) emailData) func(context.Context, notifications.EmailRenderOptions) (string, string, error) {
	return func(ctx context.Context, opts notifications.EmailRenderOptions) (string, string, error) {
		return renderEmail(ctx, build(s.appURL()), opts)
	}
}

func (s *Service) ImageUpdate(environmentName, imageRef string, updateInfo *types.ImageUpdateResponse) notifications.Content {
	return notifications.Content{
		Text: notifications.TextByFormat(func(format notifications.MessageFormat) string {
			return notifications.BuildImageUpdateNotificationMessage(format, environmentName, imageRef, updateInfo)
		}),
		Title:        "Container Image Update",
		NtfyTitle:    "📦 Container Image Update",
		DefaultTitle: notifications.BuildEmailSubject(environmentName, "Container Image Update"),
		Level:        shoutrrrTypes.Info,
		RenderEmail: s.emailRenderer(func(appURL string) emailData {
			rows := []emailRow{
				{Label: "Agent", Value: environmentName},
				{Label: "Image", Value: imageRef},
				{Label: "Update Type", Value: updateInfo.UpdateType},
			}
			if updateInfo.CurrentVersion != "" {
				rows = append(rows, emailRow{
					Label: "Current Version",
					Value: updateInfo.CurrentVersion,
				})
			}
			if updateInfo.LatestVersion != "" {
				rows = append(rows, emailRow{
					Label: "Latest Version",
					Value: updateInfo.LatestVersion,
				})
			}
			rows = append(rows,
				emailRow{Label: "Current Digest", Value: updateInfo.CurrentDigest},
				emailRow{Label: "Latest Digest", Value: updateInfo.LatestDigest},
				emailRow{Label: "Checked", Value: updateInfo.CheckTime.Format(time.RFC1123)},
			)
			return emailData{
				Subject:     notifications.BuildEmailSubject(environmentName, "Container Update Available: "+notifications.SanitizeForEmail(imageRef)),
				Title:       "Container Image Update Available",
				Environment: environmentName,
				Event:       string(notifications.NotificationEventImageUpdate),
				Rows:        rows,
				AppURL:      appURL,
			}
		}),
		RequireNtfyTopic:     true,
		ValidatePushoverUser: true,
	}
}

func (s *Service) ContainerUpdate(environmentName, containerName, imageRef, oldDigest, newDigest string) notifications.Content {
	return notifications.Content{
		Text: notifications.TextByFormat(func(format notifications.MessageFormat) string {
			return notifications.BuildContainerUpdateNotificationMessage(format, environmentName, containerName, imageRef, oldDigest, newDigest)
		}),
		Title:        "Container Updated",
		NtfyTitle:    "✅ Container Updated",
		DefaultTitle: notifications.BuildEmailSubject(environmentName, "Container Updated"),
		Level:        shoutrrrTypes.Info,
		RenderEmail: s.emailRenderer(func(appURL string) emailData {
			return emailData{
				Subject:     notifications.BuildEmailSubject(environmentName, "Container Updated: "+notifications.SanitizeForEmail(containerName)),
				Title:       "Container Updated",
				Environment: environmentName,
				Event:       string(notifications.NotificationEventContainerUpdate),
				Rows: []emailRow{
					{Label: "Agent", Value: environmentName},
					{Label: "Container", Value: containerName},
					{Label: "Image", Value: imageRef},
					{Label: "Old Digest", Value: oldDigest},
					{Label: "New Digest", Value: newDigest},
					{Label: "Updated", Value: time.Now().Format(time.RFC1123)},
				},
				AppURL: appURL,
			}
		}),
		RequireNtfyTopic:     true,
		ValidatePushoverUser: true,
	}
}

func (s *Service) Vulnerability(environmentName string, payload types.NotificationDispatchVulnerabilityFound) notifications.Content {
	defaultTitle := notifications.BuildEmailSubject(environmentName, "Daily Vulnerability Summary")
	return notifications.Content{
		Text: notifications.TextByFormat(func(format notifications.MessageFormat) string {
			return notifications.BuildVulnerabilitySummaryNotificationMessage(
				format,
				environmentName,
				payload.CVEID,
				payload.ImageName,
				payload.FixedVersion,
				payload.Severity,
				payload.PkgName,
			)
		}),
		Title:        defaultTitle,
		NtfyTitle:    "🛡️ Daily Vulnerability Summary",
		DefaultTitle: defaultTitle,
		Level:        shoutrrrTypes.Warning,
		RenderEmail: s.emailRenderer(func(appURL string) emailData {
			return emailData{
				Subject:     notifications.BuildEmailSubject(environmentName, "Daily Vulnerability Summary: "+notifications.SanitizeForEmail(payload.CVEID)),
				Title:       "Daily Vulnerability Summary",
				Intro:       payload.CVEID,
				Environment: environmentName,
				Event:       string(notifications.NotificationEventVulnerabilityFound),
				Rows: []emailRow{
					{Label: "Agent", Value: environmentName},
					{Label: "Overview", Value: payload.ImageName},
					{Label: "Fixable Vulnerabilities", Value: payload.FixedVersion},
					{Label: "Severity Breakdown", Value: payload.Severity},
					{Label: "Sample CVEs", Value: payload.PkgName},
				},
				AppURL: appURL,
			}
		}),
		RequireNtfyTopic:     true,
		ValidatePushoverUser: true,
	}
}

func (s *Service) BatchImageUpdate(environmentName string, updates map[string]*types.ImageUpdateResponse, includeReleaseLinks bool) notifications.Content {
	ntfyTitle := fmt.Sprintf("📦 %d Container Image Updates", len(updates))
	if len(updates) == 1 {
		ntfyTitle = "📦 1 Container Image Update"
	}

	return notifications.Content{
		Text: notifications.TextByFormat(func(format notifications.MessageFormat) string {
			return notifications.BuildBatchImageUpdateNotificationMessage(format, environmentName, updates, includeReleaseLinks)
		}),
		Title:        "Container Image Updates Available",
		NtfyTitle:    ntfyTitle,
		DefaultTitle: notifications.BuildEmailSubject(environmentName, "Container Image Updates Available"),
		Level:        shoutrrrTypes.Info,
		RenderEmail: s.emailRenderer(func(appURL string) emailData {
			rows := []emailRow{{Label: "Agent", Value: environmentName}}
			for _, imageRef := range slices.Sorted(maps.Keys(updates)) {
				current, latest := notifications.UpdateVersions(updates[imageRef])
				rows = append(rows, emailRow{
					Label: imageRef,
					Value: kit.Ternary(
						current == "" && latest == "",
						updates[imageRef].UpdateType,
						fmt.Sprintf("%s: %s → %s", updates[imageRef].UpdateType, cmp.Or(current, "-"), cmp.Or(latest, "-")),
					),
				})
				if includeReleaseLinks && updates[imageRef].ReleaseURL != "" {
					rows = append(rows, emailRow{
						Label: imageRef + " release notes",
						Value: updates[imageRef].ReleaseURL,
					})
				}
			}
			updateCount := len(updates)
			plural := kit.Ternary(updateCount > 1, "s", "")
			title := fmt.Sprintf("%d Image Update%s Available", updateCount, plural)
			return emailData{
				Subject:     notifications.BuildEmailSubject(environmentName, title),
				Title:       title,
				Intro:       "Checked " + time.Now().Format(time.RFC1123),
				Environment: environmentName,
				Event:       string(notifications.NotificationEventImageUpdate),
				Rows:        rows,
				AppURL:      appURL,
			}
		}),
	}
}

func (s *Service) BatchContainerUpdate(environmentName string, entries []notifications.ContainerUpdateBatchEntry) notifications.Content {
	ntfyTitle := fmt.Sprintf("✅ %d Containers Updated", len(entries))
	if len(entries) == 1 {
		ntfyTitle = "✅ 1 Container Updated"
	}

	return notifications.Content{
		Text: notifications.TextByFormat(func(format notifications.MessageFormat) string {
			return notifications.BuildBatchContainerUpdateNotificationMessage(format, environmentName, entries)
		}),
		Title:        "Containers Updated",
		NtfyTitle:    ntfyTitle,
		DefaultTitle: notifications.BuildEmailSubject(environmentName, "Containers Updated"),
		Level:        shoutrrrTypes.Info,
		RenderEmail: s.emailRenderer(func(appURL string) emailData {
			sorted := slices.SortedFunc(slices.Values(entries), func(a, b notifications.ContainerUpdateBatchEntry) int {
				return cmp.Compare(a.ContainerName, b.ContainerName)
			})
			rows := []emailRow{{Label: "Agent", Value: environmentName}}
			for _, entry := range sorted {
				rows = append(rows, emailRow{
					Label: entry.ContainerName,
					Value: fmt.Sprintf("%s (%s → %s)", entry.ImageRef, entry.OldDigest, entry.NewDigest),
				})
			}
			updateCount := len(entries)
			plural := kit.Ternary(updateCount > 1, "s", "")
			title := fmt.Sprintf("%d Container%s Updated", updateCount, plural)
			return emailData{
				Subject:     notifications.BuildEmailSubject(environmentName, title),
				Title:       title,
				Intro:       "Completed " + time.Now().Format(time.RFC1123),
				Environment: environmentName,
				Event:       string(notifications.NotificationEventContainerUpdate),
				Rows:        rows,
				AppURL:      appURL,
			}
		}),
		RequireNtfyTopic:     true,
		ValidatePushoverUser: true,
	}
}

func (s *Service) PruneReport(environmentName string, result *types.PruneAllResult) notifications.Content {
	defaultTitle := notifications.BuildEmailSubject(environmentName, "System Prune Report")
	return notifications.Content{
		Text: notifications.TextByFormat(func(format notifications.MessageFormat) string {
			return notifications.BuildPruneReportNotificationMessage(format, environmentName, result)
		}),
		Title:        defaultTitle,
		NtfyTitle:    kit.Ternary(len(result.Errors) > 0, "⚠️ System Prune Finished with Errors", "🧹 System Prune Complete"),
		DefaultTitle: defaultTitle,
		Level:        kit.Ternary(len(result.Errors) > 0, shoutrrrTypes.Warning, shoutrrrTypes.Info),
		RenderEmail: s.emailRenderer(func(appURL string) emailData {
			return emailData{
				Subject: notifications.BuildEmailSubject(environmentName, fmt.Sprintf(
					"System Prune Report: %s Reclaimed%s",
					notifications.FormatBytes(result.SpaceReclaimed),
					kit.Ternary(len(result.Errors) > 0, fmt.Sprintf(", %d Error(s)", len(result.Errors)), ""),
				)),
				Title:       "System Prune Report",
				Environment: environmentName,
				Event:       string(notifications.NotificationEventPruneReport),
				Rows: []emailRow{
					{Label: "Agent", Value: environmentName},
					{Label: "Status", Value: kit.Ternary(len(result.Errors) > 0, "Finished with errors: "+strings.Join(result.Errors, "; "), "Completed")},
					{Label: "Total Reclaimed", Value: notifications.FormatBytes(result.SpaceReclaimed)},
					{Label: "Containers", Value: notifications.FormatBytes(result.ContainerSpaceReclaimed)},
					{Label: "Images", Value: notifications.FormatBytes(result.ImageSpaceReclaimed)},
					{Label: "Volumes", Value: notifications.FormatBytes(result.VolumeSpaceReclaimed)},
					{Label: "Build Cache", Value: notifications.FormatBytes(result.BuildCacheSpaceReclaimed)},
					{Label: "Time", Value: time.Now().Format(time.RFC1123)},
				},
				AppURL: appURL,
			}
		}),
	}
}

func (s *Service) AutoHeal(environmentName, containerName string) notifications.Content {
	defaultTitle := notifications.BuildEmailSubject(environmentName, "Auto Heal")
	return notifications.Content{
		Text: notifications.TextByFormat(func(format notifications.MessageFormat) string {
			return notifications.BuildAutoHealNotificationMessage(format, environmentName, containerName)
		}),
		Title:        defaultTitle,
		NtfyTitle:    "❤️‍🩹 Container Auto-Healed",
		DefaultTitle: defaultTitle,
		Level:        shoutrrrTypes.Warning,
		RenderEmail: s.emailRenderer(func(appURL string) emailData {
			return emailData{
				Subject:     notifications.BuildEmailSubject(environmentName, fmt.Sprintf("Auto Heal: Container '%s' Restarted", containerName)),
				Title:       "Container Auto-Healed",
				Intro:       "Automatically restarted because it was unhealthy.",
				Environment: environmentName,
				Event:       string(notifications.NotificationEventAutoHeal),
				Rows: []emailRow{
					{Label: "Agent", Value: environmentName},
					{Label: "Container", Value: containerName},
				},
				AppURL: appURL,
			}
		}),
	}
}

func (s *Service) MetricsAlert(environmentName string, alert types.NotificationDispatchMetricsAlert) notifications.Content {
	label := notifications.MetricsAlertLabel(alert)
	heading := kit.Ternary(alert.Resolved, "Metrics Recovered", "Metrics Alert")
	defaultTitle := notifications.BuildEmailSubject(environmentName, heading)
	return notifications.Content{
		Text: notifications.TextByFormat(func(format notifications.MessageFormat) string {
			return notifications.BuildMetricsAlertNotificationMessage(format, environmentName, alert)
		}),
		Title:        defaultTitle,
		NtfyTitle:    kit.Ternary(alert.Resolved, "✅ ", "⚠️ ") + heading,
		DefaultTitle: defaultTitle,
		Level:        kit.Ternary(alert.Resolved, shoutrrrTypes.Info, shoutrrrTypes.Warning),
		RenderEmail: s.emailRenderer(func(appURL string) emailData {
			unit := kit.Ternary(alert.Metric == types.MetricsAlertMetricCPUTemperature, "°C", "%")
			return emailData{
				Subject:     notifications.BuildEmailSubject(environmentName, fmt.Sprintf("%s: %s %.1f%s", heading, label, alert.Value, unit)),
				Title:       heading,
				Intro:       notifications.MetricsAlertStatus(alert),
				Environment: environmentName,
				Event:       string(notifications.NotificationEventMetricsAlert),
				Rows: []emailRow{
					{Label: "Agent", Value: environmentName},
					{Label: "Metric", Value: label},
					{Label: "Value", Value: fmt.Sprintf("%.1f%s", alert.Value, unit)},
					{Label: "Threshold", Value: fmt.Sprintf("%.0f%s", alert.Threshold, unit)},
				},
				AppURL: appURL,
			}
		}),
	}
}

func (s *Service) RiskAlert(environmentName string, alert types.NotificationDispatchRiskAlert) notifications.Content {
	defaultTitle := notifications.BuildEmailSubject(environmentName, "Risk Score Alert")
	return notifications.Content{
		Text: notifications.TextByFormat(func(format notifications.MessageFormat) string {
			return notifications.BuildRiskAlertNotificationMessage(format, environmentName, alert)
		}),
		Title:        defaultTitle,
		NtfyTitle:    "🛡️ Risk Score Alert",
		DefaultTitle: defaultTitle,
		Level:        shoutrrrTypes.Warning,
		RenderEmail: s.emailRenderer(func(appURL string) emailData {
			rows := []emailRow{
				{Label: "Agent", Value: environmentName},
				{Label: "Risk Score", Value: fmt.Sprintf("%d of 100", alert.Score)},
				{Label: "Threshold", Value: strconv.Itoa(alert.Threshold)},
			}
			if alert.VulnerabilityID != "" {
				rows = append(rows,
					emailRow{Label: "Image", Value: alert.ImageName},
					emailRow{Label: "Vulnerability", Value: alert.VulnerabilityID},
				)
			}
			return emailData{
				Subject:     notifications.BuildEmailSubject(environmentName, fmt.Sprintf("Risk Score Alert: %d of 100", alert.Score)),
				Title:       "Risk Score Alert",
				Intro:       fmt.Sprintf("Reached the threshold of %d.", alert.Threshold),
				Environment: environmentName,
				Event:       string(notifications.NotificationEventRiskAlert),
				Rows:        rows,
				AppURL:      appURL,
			}
		}),
	}
}

func (s *Service) Deployment(environmentName string, deployment types.NotificationDispatchDeployment) notifications.Content {
	title := kit.Ternary(deployment.Failure == "", "Deployment successful", "Deployment failed")
	rows := []emailRow{
		{Label: "Project", Value: deployment.Project},
		{Label: "Agent", Value: environmentName},
		{Label: "Source", Value: deployment.Source},
		{Label: "Elapsed", Value: deployment.Elapsed},
		{Label: "Failure", Value: deployment.Failure},
	}
	if revision := deployment.Revision; revision != nil {
		commit := revision.Commit
		if revision.PreviousCommit != "" && revision.PreviousCommit != commit {
			commit = revision.PreviousCommit + " → " + commit
		}
		rows = append(rows,
			emailRow{Label: "Repository", Value: revision.Repository},
			emailRow{Label: "Branch", Value: revision.Branch},
			emailRow{Label: "Commit", Value: commit},
			emailRow{Label: "Message", Value: revision.Message},
			emailRow{Label: "Link", Value: revision.Link},
		)
	}
	for _, change := range deployment.ChangedServices {
		rows = append(rows, emailRow{Label: "Changed service", Value: change})
	}
	rows = slices.DeleteFunc(rows, func(row emailRow) bool { return row.Value == "" })
	var text, markdown strings.Builder
	text.WriteString(title)
	fmt.Fprintf(&markdown, "**%s**\n", title)
	for _, row := range rows {
		fmt.Fprintf(&text, "\n%s: %s", row.Label, row.Value)
		fmt.Fprintf(&markdown, "\n**%s:** %s", row.Label, kit.Ternary(
			row.Label == "Link",
			"<"+row.Value+">",
			notifications.EscapeNotificationText(notifications.MessageFormatMarkdown, row.Value),
		))
	}
	subject := notifications.BuildEmailSubject(environmentName, title+": "+deployment.Project)
	return notifications.Content{
		Text: notifications.TextByFormat(func(format notifications.MessageFormat) string {
			switch format {
			case notifications.MessageFormatHTML:
				return html.EscapeString(text.String())
			case notifications.MessageFormatMarkdown:
				return markdown.String()
			default:
				return text.String()
			}
		}),
		Title:        subject,
		NtfyTitle:    title,
		DefaultTitle: subject,
		Level:        kit.Ternary(deployment.Failure == "", shoutrrrTypes.Info, shoutrrrTypes.Error),
		RenderEmail: s.emailRenderer(func(appURL string) emailData {
			return emailData{
				Subject:     subject,
				Title:       title,
				Environment: environmentName,
				Event:       string(kit.Ternary(deployment.Failure == "", notifications.NotificationEventDeploymentSuccessful, notifications.NotificationEventDeploymentFailed)),
				Rows:        rows,
				AppURL:      appURL,
			}
		}),
	}
}

func (s *Service) ContainerEvent(environmentName, containerName string, eventType notifications.NotificationEventType, exitCode string) notifications.Content {
	var title, ntfyTitle, status string
	switch eventType {
	case notifications.NotificationEventContainerOOM:
		title, ntfyTitle, status = "Container Out of Memory", "💥 Container Out of Memory", "Killed after reaching its memory limit."
	case notifications.NotificationEventContainerUnhealthy:
		title, ntfyTitle, status = "Container Unhealthy", "🩺 Container Unhealthy", "Its health check is failing."
	default:
		title, ntfyTitle, status = "Container Crashed", "🛑 Container Crashed", fmt.Sprintf("Exited unexpectedly with code %s.", exitCode)
	}
	defaultTitle := notifications.BuildEmailSubject(environmentName, title)
	return notifications.Content{
		Text: notifications.TextByFormat(func(format notifications.MessageFormat) string {
			return notifications.BuildContainerEventNotificationMessage(format, environmentName, containerName, title, status)
		}),
		Title:        defaultTitle,
		NtfyTitle:    ntfyTitle,
		DefaultTitle: defaultTitle,
		Level:        shoutrrrTypes.Error,
		RenderEmail: s.emailRenderer(func(appURL string) emailData {
			return emailData{
				Subject:     notifications.BuildEmailSubject(environmentName, fmt.Sprintf("%s: %s", title, containerName)),
				Title:       title,
				Intro:       status,
				Environment: environmentName,
				Event:       string(eventType),
				Rows: []emailRow{
					{Label: "Agent", Value: environmentName},
					{Label: "Container", Value: containerName},
				},
				AppURL: appURL,
			}
		}),
	}
}

func (s *Service) TestEmail(environmentName string) notifications.Content {
	return notifications.Content{
		RenderEmail: s.emailRenderer(func(appURL string) emailData {
			return emailData{
				Subject:     notifications.BuildEmailSubject(environmentName, "Test Email from Arcane"),
				Title:       "Test Email",
				Intro:       "Your email setup is working correctly!",
				Environment: environmentName,
				Event:       testEmailEvent,
				Rows:        []emailRow{{Label: "Agent", Value: environmentName}},
				AppURL:      appURL,
			}
		}),
	}
}

// DefaultEmailTemplate is Arcane's own subject and layout, as a starting point for a custom template.
func DefaultEmailTemplate() types.EmailTemplate {
	//exhaustruct:enforce
	return types.EmailTemplate{SubjectTemplate: defaultSubjectTemplate, BodyTemplate: emailLayout}
}

// ValidateEmailTemplate parses and runs a custom template against sample data, without falling back.
// A part may render empty for the sample: it can target other events, which then use the default.
func (s *Service) ValidateEmailTemplate(custom types.EmailTemplate) error {
	if _, err := renderSubject(custom.SubjectTemplate, sampleEmailData); err != nil {
		return err
	}
	_, err := renderBody(custom.BodyTemplate, sampleEmailData)
	return err
}
