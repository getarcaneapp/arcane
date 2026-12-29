package imageupdate

import (
	"strings"
	"time"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/types/v3"
)

type (
	ImageUpdateRecord struct {
		database.BaseModel

		ProjectID   string `json:"projectId,omitempty" gorm:"column:project_id;not null;default:'';index"`
		ServiceName string `json:"serviceName,omitempty" gorm:"column:service_name;not null;default:''"`
		PolicyKey   string `json:"-" gorm:"column:policy_key;not null;default:''"`

		ContainerID string `json:"containerId,omitempty" gorm:"column:container_id;not null;default:'';index"`
		ImageID     string `json:"imageId,omitempty" gorm:"column:image_id;not null;default:'';index"`

		CheckTime        time.Time  `json:"checkTime" gorm:"column:check_time"`
		LatestSeenAt     *time.Time `json:"latestSeenAt,omitempty" gorm:"column:latest_seen_at"`
		LatestVersion    *string    `json:"latestVersion,omitempty" gorm:"column:latest_version"`
		CurrentDigest    *string    `json:"currentDigest,omitempty" gorm:"column:current_digest"`
		LatestDigest     *string    `json:"latestDigest,omitempty" gorm:"column:latest_digest"`
		CurrentCreated   *time.Time `json:"currentCreated,omitempty" gorm:"column:current_created"`
		LatestCreated    *time.Time `json:"latestCreated,omitempty" gorm:"column:latest_created"`
		LastError        *string    `json:"lastError,omitempty" gorm:"column:last_error"`
		BlockedReason    *string    `json:"blockedReason,omitempty" gorm:"column:blocked_reason"`
		BlockedPolicy    *string    `json:"blockedPolicy,omitempty" gorm:"column:blocked_policy"`
		AuthMethod       *string    `json:"authMethod,omitempty" gorm:"column:auth_method"`
		AuthUsername     *string    `json:"authUsername,omitempty" gorm:"column:auth_username"`
		AuthRegistry     *string    `json:"authRegistry,omitempty" gorm:"column:auth_registry"`
		ID               string     `json:"id" gorm:"primaryKey;type:text"`
		Repository       string     `json:"repository"`
		Tag              string     `json:"tag"`
		UpdateType       string     `json:"updateType" gorm:"column:update_type"`
		CurrentVersion   string     `json:"currentVersion" gorm:"column:current_version"`
		ResponseTimeMs   int        `json:"responseTimeMs" gorm:"column:response_time_ms"`
		HasUpdate        bool       `json:"hasUpdate" gorm:"column:has_update"`
		UsedCredential   bool       `json:"usedCredential,omitempty" gorm:"column:used_credential"`
		NotificationSent bool       `json:"notificationSent" gorm:"column:notification_sent;default:false"`
	}

	ImageUpdate struct {
		UpdateType     string `json:"updateType"`
		CurrentVersion string `json:"currentVersion"`
		LatestVersion  string `json:"latestVersion,omitempty"`
		CheckTime      string `json:"checkTime"`
		HasUpdate      bool   `json:"hasUpdate"`
	}

	UpdateBlock struct {
		Reason string
		Policy string
		Digest string
	}
)

const (
	UpdateTypeDigest    = "digest"
	UpdateTypeTag       = "tag"
	UpdateTypeLocal     = "local"
	UpdateTypeNotPulled = "not_pulled"
	UpdateTypeSource    = "source"
)

func (i *ImageUpdateRecord) TableName() string {
	return "image_updates"
}

func (i *ImageUpdateRecord) NeedsUpdate() bool {
	return i.HasUpdate
}

func (i *ImageUpdateRecord) IsDigestUpdate() bool {
	return i.UpdateType == UpdateTypeDigest
}

func (i *ImageUpdateRecord) IsTagUpdate() bool {
	return i.UpdateType == UpdateTypeTag
}

// UpdateInfo returns the public status of this check.
func (i *ImageUpdateRecord) UpdateInfo() *types.ImageUpdateInfo {
	return &types.ImageUpdateInfo{
		HasUpdate:      i.HasUpdate,
		Blocked:        i.HasUpdate && kit.FromPtr(i.BlockedReason) != "",
		UpdateType:     i.UpdateType,
		CurrentVersion: i.CurrentVersion,
		LatestVersion:  kit.FromPtr(i.LatestVersion),
		CurrentDigest:  kit.FromPtr(i.CurrentDigest),
		LatestDigest:   kit.FromPtr(i.LatestDigest),
		CurrentCreated: i.CurrentCreated,
		LatestCreated:  i.LatestCreated,
		CheckTime:      i.CheckTime,
		ResponseTimeMs: i.ResponseTimeMs,
		Error:          kit.FromPtr(i.LastError),
		BlockedReason:  kit.Ternary(i.HasUpdate, kit.FromPtr(i.BlockedReason), ""),
		AuthMethod:     kit.FromPtr(i.AuthMethod),
		AuthUsername:   kit.FromPtr(i.AuthUsername),
		AuthRegistry:   kit.FromPtr(i.AuthRegistry),
		UsedCredential: i.UsedCredential,
	}
}

// SummarizeUpdateInfo rolls the per-image update records of a project or swarm stack into one status.
func SummarizeUpdateInfo(
	imageRefs []string,
	updateInfoByRef map[string]*types.ImageUpdateInfo,
	serviceUpdates map[string]types.ProjectServiceUpdateInfo,
) *types.ProjectUpdateInfo {
	checkedByRef := make(map[string]types.ImageUpdateInfo)
	var updatedRefs, notPulledRefs []string
	var errorMessages []string
	var latestCheckTime *time.Time
	for _, imageRef := range imageRefs {
		info := updateInfoByRef[imageRef]
		if info == nil {
			continue
		}
		checkedByRef[imageRef] = *info
		if info.HasUpdate {
			updatedRefs = append(updatedRefs, imageRef)
		}
		if info.UpdateType == UpdateTypeNotPulled {
			notPulledRefs = append(notPulledRefs, imageRef)
		}
		if strings.TrimSpace(info.Error) != "" {
			errorMessages = append(errorMessages, strings.TrimSpace(info.Error))
		}
		if !info.CheckTime.IsZero() && (latestCheckTime == nil || info.CheckTime.After(*latestCheckTime)) {
			latestCheckTime = new(info.CheckTime)
		}
	}

	return &types.ProjectUpdateInfo{
		ServiceUpdates: serviceUpdates,
		Status: func() string {
			switch {
			case len(imageRefs) == 0:
				return "unknown"
			case len(updatedRefs) > 0:
				return "has_update"
			case len(errorMessages) > 0:
				return "error"
			case len(notPulledRefs) > 0:
				return "not_pulled"
			case len(checkedByRef) == len(imageRefs):
				return "up_to_date"
			default:
				return "unknown"
			}
		}(),
		HasUpdate:         len(updatedRefs) > 0,
		ImageCount:        len(imageRefs),
		CheckedImageCount: len(checkedByRef),
		ImagesWithUpdates: len(updatedRefs),
		ImagesNotPulled:   len(notPulledRefs),
		ErrorCount:        len(errorMessages),
		ErrorMessage: func() *string {
			if len(errorMessages) == 0 {
				return nil
			}
			return new(errorMessages[0])
		}(),
		ImageRefs:          append([]string(nil), imageRefs...),
		UpdatedImageRefs:   updatedRefs,
		NotPulledImageRefs: notPulledRefs,
		UpdateInfoByRef:    kit.Ternary(len(checkedByRef) > 0, checkedByRef, nil),
		LastCheckedAt:      latestCheckTime,
	}
}
