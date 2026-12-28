package types

import (
	"time"
)

type (
	CreateUploadSessionRequest struct {
		Filename  string `json:"filename" required:"true" doc:"Original filename; validated per kind"`
		Target    string `json:"target,omitempty" doc:"Volume name a volume-backup upload will be restored into; lets volume-scoped grants create the session"`
		Size      int64  `json:"size" required:"true" minimum:"1" doc:"Total file size in bytes"`
		ChunkSize int64  `json:"chunkSize,omitempty" doc:"Chunk size in bytes; server default and bounds apply"`
	}

	UploadSession struct {
		CreatedAt      time.Time `json:"createdAt"`
		ID             string    `json:"id"`
		Kind           string    `json:"kind" enum:"image,volume-backup,build-workspace,project-archive"`
		Filename       string    `json:"filename"`
		Target         string    `json:"target,omitempty"`
		Source         string    `json:"source,omitempty" doc:"Volume a volume export was taken from; only sessions with a source can be downloaded as a volume-backup"`
		ReceivedChunks []int     `json:"receivedChunks"`
		Size           int64     `json:"size"`
		ChunkSize      int64     `json:"chunkSize"`
		TotalChunks    int       `json:"totalChunks"`
		Complete       bool      `json:"complete"`
	}

	UploadConsumeRequest struct {
		UploadID string `json:"uploadId" required:"true" doc:"ID of a complete upload session"`
	}
)

const (
	UploadKindImage          = "image"
	UploadKindVolumeBackup   = "volume-backup"
	UploadKindBuildWorkspace = "build-workspace"
	UploadKindProjectArchive = "project-archive"

	// Chunk size bounds keep every chunk request safely under common reverse-proxy
	// and WAF body limits (~100 MB).

	UploadDefaultChunkSize int64 = 10 * 1024 * 1024
	UploadMinChunkSize     int64 = 1 * 1024 * 1024
	UploadMaxChunkSize     int64 = 50 * 1024 * 1024
)
