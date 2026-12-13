package types

type (
	NotificationProvider string

	NotificationSettings struct {
		Config   JsonObject           `json:"config"`
		Provider NotificationProvider `json:"provider"`
		ID       uint                 `json:"id" readOnly:"true"`
		Enabled  bool                 `json:"enabled"`
	}

	NotificationTestResponse struct {
		Message string `json:"message"`

		Warning string `json:"warning,omitempty"`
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
		ContainerEvent       *NotificationDispatchContainerEvent       `json:"containerEvent,omitempty"`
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
	NotificationDispatchKindContainerEvent       NotificationDispatchKind = "container_event"
)
