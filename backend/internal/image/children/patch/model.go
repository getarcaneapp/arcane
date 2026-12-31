package patch

import (
	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/types/v3"
)

func patchToDTO(r database.ImagePatch) types.PatchRecord {
	return types.PatchRecord{ //exhaustruct:enforce
		ID:              r.ID,
		EnvironmentID:   r.EnvironmentID,
		OriginalImageID: r.OriginalImageID,
		OriginalRef:     r.OriginalRef,
		OriginalDigest:  kit.FromPtr(r.OriginalDigest),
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
