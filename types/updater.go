package types

import (
	"time"
)

type (
	AutoUpdateRecord struct {
		CreatedAt        time.Time      `json:"createdAt" sortable:"true"`
		StartTime        time.Time      `json:"startTime"`
		UpdatedAt        *time.Time     `json:"updatedAt,omitempty"`
		EndTime          *time.Time     `json:"endTime,omitempty"`
		OldImageVersions map[string]any `json:"oldImageVersions,omitempty"`
		NewImageVersions map[string]any `json:"newImageVersions,omitempty"`
		Error            *string        `json:"error,omitempty"`
		Details          map[string]any `json:"details,omitempty"`
		EnvironmentTag

		ID              string `json:"id"`
		ResourceID      string `json:"resourceId"`
		ResourceType    string `json:"resourceType"`
		ResourceName    string `json:"resourceName"`
		Status          string `json:"status"`
		UpdateAvailable bool   `json:"updateAvailable"`
		UpdateApplied   bool   `json:"updateApplied"`
	}

	UpdaterOptions struct {
		Type        string   `json:"type,omitempty"`
		ResourceIds []string `json:"resourceIds,omitempty"`
		ForceUpdate bool     `json:"forceUpdate,omitempty"`
		DryRun      bool     `json:"dryRun,omitempty"`

		IgnoreSettingsExclusions bool `json:"-"`
	}

	UpdaterResourceResult struct {
		OldImages       map[string]string `json:"oldImages,omitempty"`
		NewImages       map[string]string `json:"newImages,omitempty"`
		Details         map[string]any    `json:"details,omitempty"`
		ResourceID      string            `json:"resourceId"`
		ResourceName    string            `json:"resourceName,omitempty"`
		ResourceType    string            `json:"resourceType" enum:"project,container,image"`
		Status          string            `json:"status" enum:"failed,up_to_date,skipped,updated,checked,update_available,restarted,blocked"`
		Error           string            `json:"error,omitempty"`
		UpdateAvailable bool              `json:"updateAvailable,omitempty"`
		UpdateApplied   bool              `json:"updateApplied,omitempty"`
	}

	UpdaterResult struct {
		ActivityID *string                 `json:"activityId,omitempty"`
		StartTime  string                  `json:"startTime,omitempty"`
		EndTime    string                  `json:"endTime,omitempty"`
		Duration   string                  `json:"duration"`
		Items      []UpdaterResourceResult `json:"items"`
		Checked    int                     `json:"checked"`
		Updated    int                     `json:"updated"`
		Restarted  int                     `json:"restarted,omitempty"`
		Skipped    int                     `json:"skipped"`
		Failed     int                     `json:"failed"`
		Success    bool                    `json:"success,omitempty"`
	}

	UpdaterStatus struct {
		ContainerIds       []string `json:"containerIds"`
		ProjectIds         []string `json:"projectIds"`
		UpdatingContainers int      `json:"updatingContainers"`
		UpdatingProjects   int      `json:"updatingProjects"`
	}

	UpdaterOverviewTotals struct {
		Updated    int `json:"updated" doc:"Container updates applied"`
		Failed     int `json:"failed" doc:"Container updates that failed"`
		Blocked    int `json:"blocked" doc:"Container updates blocked by the vulnerability gate"`
		Containers int `json:"containers" doc:"Distinct containers updated"`
		Projects   int `json:"projects" doc:"Distinct projects with an updated container"`
	}

	UpdaterTrendPoint struct {
		Date    string `json:"date" doc:"UTC day, YYYY-MM-DD"`
		Updated int    `json:"updated"`
		Failed  int    `json:"failed"`
		Blocked int    `json:"blocked"`
	}

	UpdatedResource struct {
		LastUpdatedAt time.Time `json:"lastUpdatedAt"`
		EnvironmentTag

		Name    string `json:"name"`
		Project string `json:"project,omitempty" doc:"Compose project of a container, when it still exists"`
		Updates int    `json:"updates"`
	}

	RecentUpdate struct {
		UpdatedAt time.Time `json:"updatedAt"`
		EnvironmentTag

		Name    string `json:"name"`
		Project string `json:"project,omitempty"`
		Image   string `json:"image,omitempty" doc:"Image the container was updated to"`
	}

	FailedUpdate struct {
		FailedAt time.Time `json:"failedAt"`
		EnvironmentTag

		Name  string `json:"name"`
		Error string `json:"error,omitempty"`
	}

	UpdaterOverview struct {
		Trend         []UpdaterTrendPoint   `json:"trend" doc:"Days with update activity, oldest first"`
		TopContainers []UpdatedResource     `json:"topContainers"`
		TopProjects   []UpdatedResource     `json:"topProjects"`
		Recent        []RecentUpdate        `json:"recent"`
		Failures      []FailedUpdate        `json:"failures"`
		Totals        UpdaterOverviewTotals `json:"totals"`

		ProjectsUnavailable bool `json:"projectsUnavailable,omitempty" doc:"Containers could not be listed, so project totals and rankings are missing"`
	}

	UpdaterCheckProjectInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ProjectID     string `path:"projectId" doc:"Project ID"`
	}

	FrozenUpdateTarget struct {
		ContainerID          string
		ContainerName        string
		ComposeProject       string
		ComposeService       string
		ComposeNumber        string
		BaselineImageID      string
		BaselineStartedAt    string
		DesiredImageRef      string
		DesiredDigest        string
		BaselineRestartCount int
		BaselineRunning      bool
	}
)

const (
	UpdaterStatusChecked         = "checked"
	UpdaterStatusUpdated         = "updated"
	UpdaterStatusRestarted       = "restarted"
	UpdaterStatusSkipped         = "skipped"
	UpdaterStatusFailed          = "failed"
	UpdaterStatusBlocked         = "blocked"
	UpdaterStatusUpToDate        = "up_to_date"
	UpdaterStatusUpdateAvailable = "update_available"
)
