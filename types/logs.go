package types

type (
	LogMessage struct {
		Level       string `json:"level,omitempty"`
		Message     string `json:"message"`
		Timestamp   string `json:"timestamp"` // RFC3339(9) string
		Service     string `json:"service,omitempty"`
		ContainerID string `json:"containerId,omitempty"`
		Seq         uint64 `json:"seq"`
	}

	LogStreamOptions struct {
		SinceBySource map[string]string
		Tail          string
		Since         string
		Follow        bool
		Timestamps    bool
	}
)
