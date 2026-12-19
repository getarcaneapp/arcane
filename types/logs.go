package types

type (
	LogStreamOptions struct {
		SinceBySource map[string]string
		Tail          string
		Since         string
		Follow        bool
		Timestamps    bool
	}
)
