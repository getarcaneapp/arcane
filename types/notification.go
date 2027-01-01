package types

type (
	NotificationProvider string

	NotificationSettings struct {
		Config   JsonObject           `json:"config"`
		Provider NotificationProvider `json:"provider" enum:"discord,email,telegram,signal,slack,ntfy,pushover,gotify,matrix,googlechat,generic"`
		ID       uint                 `json:"id" readOnly:"true"`
		Enabled  bool                 `json:"enabled"`
	}

	NotificationTestResponse struct {
		Message string `json:"message"`

		Warning string `json:"warning,omitempty"`
	}

	// EmailTemplate is the email provider's custom subject and HTML body; empty parts use Arcane's own.
	EmailTemplate struct {
		SubjectTemplate string `json:"subjectTemplate,omitempty" doc:"Go text/template for the subject; {{.Subject}} is Arcane's own subject"`
		BodyTemplate    string `json:"bodyTemplate,omitempty" doc:"Go html/template for the HTML body"`
	}

	EmailTemplatePreviewRequest struct {
		EmailTemplate

		Type string `json:"type,omitempty" doc:"Notification test type whose sample data fills the preview" default:"simple"`
	}

	EmailTemplatePreview struct {
		Subject string `json:"subject"`
		HTML    string `json:"html"`
	}

	NotificationDispatchKind string

	NotificationDispatchImageUpdate struct {
		ImageRef   string              `json:"imageRef"`
		UpdateInfo ImageUpdateResponse `json:"updateInfo"`
	}

	NotificationDispatchBatchImageUpdate struct {
		Updates map[string]*ImageUpdateResponse `json:"updates"`
	}

	NotificationDispatchContainerUpdate struct {
		ContainerName string `json:"containerName"`
		ImageRef      string `json:"imageRef"`
		OldDigest     string `json:"oldDigest,omitempty"`
		NewDigest     string `json:"newDigest,omitempty"`
	}

	NotificationDispatchBatchContainerUpdate struct {
		Updates []NotificationDispatchContainerUpdate `json:"updates"`
	}

	NotificationDispatchVulnerabilityFound struct {
		CVEID            string `json:"cveId"`
		CVELink          string `json:"cveLink"`
		Severity         string `json:"severity"`
		ImageName        string `json:"imageName"`
		FixedVersion     string `json:"fixedVersion,omitempty"`
		PkgName          string `json:"pkgName,omitempty"`
		InstalledVersion string `json:"installedVersion,omitempty"`
	}

	NotificationDispatchPruneReport struct {
		Result PruneAllResult `json:"result"`
	}

	NotificationDispatchAutoHeal struct {
		ContainerName string `json:"containerName"`
		ContainerID   string `json:"containerId"`
	}

	// NotificationDispatchMetricsAlert reports a host metric crossing its threshold, or recovering below it.
	NotificationDispatchMetricsAlert struct {
		Metric          MetricsAlertMetric `json:"metric" enum:"cpu,memory,disk,cpu_temperature"`
		Target          string             `json:"target,omitempty" doc:"Mountpoint of the disk that crossed the threshold"`
		Value           float64            `json:"value"`
		Threshold       float64            `json:"threshold"`
		DurationMinutes int                `json:"durationMinutes"`
		Resolved        bool               `json:"resolved"`
	}

	// NotificationDispatchRiskAlert reports an environment's risk score reaching its threshold.
	NotificationDispatchRiskAlert struct {
		VulnerabilityID string `json:"vulnerabilityId,omitempty" doc:"Vulnerability driving the score"`
		ImageName       string `json:"imageName,omitempty" doc:"Image carrying the vulnerability that drives the score"`
		Score           int    `json:"score"`
		Threshold       int    `json:"threshold"`
	}

	DeploymentRevision struct {
		Repository     string `json:"repository"`
		Branch         string `json:"branch"`
		PreviousCommit string `json:"previousCommit,omitempty"`
		Commit         string `json:"commit"`
		Message        string `json:"message,omitempty"`
		Link           string `json:"link,omitempty"`
	}

	NotificationDispatchDeployment struct {
		Revision        *DeploymentRevision `json:"revision,omitempty"`
		Project         string              `json:"project"`
		Source          string              `json:"source"`
		Elapsed         string              `json:"elapsed"`
		Failure         string              `json:"failure,omitempty"`
		ChangedServices []string            `json:"changedServices,omitempty"`
	}

	NotificationDispatchContainerEvent struct {
		EventType     string `json:"eventType"`
		ContainerName string `json:"containerName"`
		ContainerID   string `json:"containerId"`
		ExitCode      string `json:"exitCode,omitempty"`
	}

	NotificationDispatchRequest struct {
		ImageUpdate          *NotificationDispatchImageUpdate          `json:"imageUpdate,omitempty"`
		BatchImageUpdate     *NotificationDispatchBatchImageUpdate     `json:"batchImageUpdate,omitempty"`
		ContainerUpdate      *NotificationDispatchContainerUpdate      `json:"containerUpdate,omitempty"`
		BatchContainerUpdate *NotificationDispatchBatchContainerUpdate `json:"batchContainerUpdate,omitempty"`
		VulnerabilityFound   *NotificationDispatchVulnerabilityFound   `json:"vulnerabilityFound,omitempty"`
		PruneReport          *NotificationDispatchPruneReport          `json:"pruneReport,omitempty"`
		AutoHeal             *NotificationDispatchAutoHeal             `json:"autoHeal,omitempty"`
		MetricsAlert         *NotificationDispatchMetricsAlert         `json:"metricsAlert,omitempty"`
		RiskAlert            *NotificationDispatchRiskAlert            `json:"riskAlert,omitempty"`
		ContainerEvent       *NotificationDispatchContainerEvent       `json:"containerEvent,omitempty"`
		Deployment           *NotificationDispatchDeployment           `json:"deployment,omitempty"`
		Kind                 NotificationDispatchKind                  `json:"kind"`
	}

	NotificationDispatchResponse struct {
		Message   string `json:"message"`
		Delivered int    `json:"delivered"`
	}
)

const (
	NotificationProviderDiscord                  NotificationProvider     = "discord"
	NotificationProviderEmail                    NotificationProvider     = "email"
	NotificationProviderTelegram                 NotificationProvider     = "telegram"
	NotificationProviderSignal                   NotificationProvider     = "signal"
	NotificationProviderSlack                    NotificationProvider     = "slack"
	NotificationProviderNtfy                     NotificationProvider     = "ntfy"
	NotificationProviderPushover                 NotificationProvider     = "pushover"
	NotificationProviderGotify                   NotificationProvider     = "gotify"
	NotificationProviderMatrix                   NotificationProvider     = "matrix"
	NotificationProviderGoogleChat               NotificationProvider     = "googlechat"
	NotificationProviderGeneric                  NotificationProvider     = "generic"
	NotificationDispatchKindImageUpdate          NotificationDispatchKind = "image_update"
	NotificationDispatchKindBatchImageUpdate     NotificationDispatchKind = "batch_image_update"
	NotificationDispatchKindContainerUpdate      NotificationDispatchKind = "container_update"
	NotificationDispatchKindBatchContainerUpdate NotificationDispatchKind = "batch_container_update"
	NotificationDispatchKindVulnerabilityFound   NotificationDispatchKind = "vulnerability_found"
	NotificationDispatchKindPruneReport          NotificationDispatchKind = "prune_report"
	NotificationDispatchKindAutoHeal             NotificationDispatchKind = "auto_heal"
	NotificationDispatchKindMetricsAlert         NotificationDispatchKind = "metrics_alert"
	NotificationDispatchKindRiskAlert            NotificationDispatchKind = "risk_alert"
	NotificationDispatchKindContainerEvent       NotificationDispatchKind = "container_event"
	NotificationDispatchKindDeployment           NotificationDispatchKind = "deployment"
)
