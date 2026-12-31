package imageupdate

type (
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
