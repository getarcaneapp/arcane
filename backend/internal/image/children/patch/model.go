package patch

import (
	"time"

	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/types/v3"
)

type (
	ImagePatchRecord struct {
		database.BaseModel

		PackagesUpdated *int    `json:"packagesUpdated,omitempty" gorm:"column:packages_updated"`
		Error           *string `json:"error,omitempty" gorm:"column:error"`
		ActivityID      *string `json:"activityId,omitempty" gorm:"column:activity_id"`
		DurationMs      *int64  `json:"durationMs,omitempty" gorm:"column:duration_ms"`

		EnvironmentID   string `json:"environmentId" gorm:"column:environment_id;index:idx_image_patches_env_image;index:idx_image_patches_env_patched_ref"`
		OriginalImageID string `json:"originalImageId" gorm:"column:original_image_id;index:idx_image_patches_env_image"`
		OriginalRef     string `json:"originalRef" gorm:"column:original_ref"`
		OriginalDigest  string `json:"originalDigest,omitempty" gorm:"column:original_digest"`
		PatchedImageID  string `json:"patchedImageId,omitempty" gorm:"column:patched_image_id"`
		PatchedRef      string `json:"patchedRef" gorm:"column:patched_ref;index:idx_image_patches_env_patched_ref"`
		Mode            string `json:"mode" gorm:"column:mode"`
		Status          string `json:"status" gorm:"column:status;index:idx_image_patches_env_patched_ref" sortable:"true"`
	}

	patchScan struct {
		CreatedAt    time.Time `json:"createdAt" sortable:"true"`
		ScanTime     time.Time `json:"scanTime" sortable:"true"`
		FixableCount *int      `json:"fixableCount" sortable:"true"`
		ID           string    `json:"id"`
		ImageName    string    `json:"imageName" sortable:"true"`
		Status       string    `json:"status"`
		TotalCount   int       `json:"totalCount"`
	}
)

func (r *ImagePatchRecord) TableName() string {
	return "image_patches"
}

func (r *ImagePatchRecord) ToDto() types.PatchRecord {
	return types.PatchRecord{ //exhaustruct:enforce
		ID:              r.ID,
		EnvironmentID:   r.EnvironmentID,
		OriginalImageID: r.OriginalImageID,
		OriginalRef:     r.OriginalRef,
		OriginalDigest:  r.OriginalDigest,
		PatchedRef:      r.PatchedRef,
		PatchedImageID:  r.PatchedImageID,
		Mode:            types.PatchMode(r.Mode),
		Status:          types.PatchStatus(r.Status),
		PackagesUpdated: r.PackagesUpdated,
		Error:           r.Error,
		ActivityID:      r.ActivityID,
		DurationMs:      r.DurationMs,
		CreatedAt:       r.CreatedAt,
		UpdatedAt:       r.UpdatedAt,
	}
}
