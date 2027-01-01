package backup

import (
	backupInternal "getarcane.dev/arcane/v3/internal/backup"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/types/v3"
)

type (
	DTOOptions struct {
		ActivityID        *string
		RemoteAvailable   *bool
		S3DestinationName string
	}
)

func backupDTO(b *database.ProjectBackup, opts DTOOptions) types.ProjectBackup {
	return types.ProjectBackup{ //exhaustruct:enforce
		ActivityID:        opts.ActivityID,
		RemoteAvailable:   opts.RemoteAvailable,
		S3DestinationName: opts.S3DestinationName,
		CreatedAt:         b.CreatedAt,
		CompletedAt:       b.CompletedAt,
		ID:                b.ID,
		ProjectID:         b.ProjectID,
		ProjectName:       b.ProjectName,
		ComposeName:       b.ComposeName,
		Status:            b.Status,
		Trigger:           b.Trigger,
		Destination:       b.Destination,
		LocalSnapshotID:   b.LocalSnapshotID,
		RemoteSnapshotID:  b.RemoteSnapshotID,
		S3DestinationID:   b.S3DestinationID,
		PolicyID:          b.PolicyID,
		Error:             b.Error,
		Volumes:           b.Volumes,
		Size:              b.Size,
		StoppedContainers: b.StoppedContainers,
		Files:             b.Files,
	}
}

func runSnapshots(b *database.ProjectBackup) backupInternal.RunSnapshots {
	return backupInternal.RunSnapshots{
		LocalID:          &b.LocalSnapshotID,
		RemoteID:         &b.RemoteSnapshotID,
		S3DestinationID:  &b.S3DestinationID,
		Size:             &b.Size,
		RemoteInstanceID: b.RemoteInstanceID,
	}
}
