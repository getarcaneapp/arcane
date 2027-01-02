package types

import (
	"time"
)

type (
	ImageUpdateResponse struct {
		CheckTime        time.Time                       `json:"checkTime"`
		ImageUpdate      *ImageUpdateResponse            `json:"imageUpdate,omitempty"`
		ContainerUpdates map[string]*ImageUpdateResponse `json:"containerUpdates,omitempty"`
		ActivityID       *string                         `json:"activityId,omitempty"`
		ImageRef         string                          `json:"imageRef,omitempty"`
		UpdateType       string                          `json:"updateType"`
		CurrentVersion   string                          `json:"currentVersion"`
		LatestVersion    string                          `json:"latestVersion,omitempty"`
		CurrentDigest    string                          `json:"currentDigest,omitempty"`
		LatestDigest     string                          `json:"latestDigest,omitempty"`

		CurrentCreated *time.Time `json:"currentCreated,omitempty"`

		LatestCreated *time.Time `json:"latestCreated,omitempty"`
		Error         string     `json:"error,omitempty"`
		BlockedReason string     `json:"blockedReason,omitempty"`
		AuthMethod    string     `json:"authMethod,omitempty"`
		AuthUsername  string     `json:"authUsername,omitempty"`
		AuthRegistry  string     `json:"authRegistry,omitempty"`
		ReleaseURL    string     `json:"releaseUrl,omitempty"`

		ResponseTimeMs int  `json:"responseTimeMs"`
		HasUpdate      bool `json:"hasUpdate"`
		Blocked        bool `json:"blocked,omitempty"`
		Skipped        bool `json:"skipped,omitempty" doc:"Whether the latest version was skipped until a newer one appears"`
		UsedCredential bool `json:"usedCredential,omitempty"`
	}

	ImageUpdateSummary struct {
		TotalImages       int `json:"totalImages"`
		ImagesWithUpdates int `json:"imagesWithUpdates"`
		DigestUpdates     int `json:"digestUpdates"`
		ErrorsCount       int `json:"errorsCount"`
	}

	BatchImageUpdateRequest struct {
		ImageRefs   []string                      `json:"imageRefs,omitempty"`
		Credentials []ContainerRegistryCredential `json:"credentials,omitempty"`
	}

	ImageUpdateCheckRequest struct {
		ImageRefs []string `json:"imageRefs,omitempty"`
		All       bool     `json:"all,omitempty"`
	}

	ImageUpdateSkipRequest struct {
		ImageRef string `json:"imageRef" minLength:"1" doc:"Image reference the update belongs to"`
		Target   string `json:"target" minLength:"1" doc:"Latest digest of a digest update, or latest version of any other update"`
		Skipped  bool   `json:"skipped" doc:"Skip the target until a newer one appears, or offer it again"`
	}

	ImageUpdateBatchResponse map[string]*ImageUpdateResponse
)
