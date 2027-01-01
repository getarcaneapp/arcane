package diagnostics

import (
	"fmt"
	"time"
)

type (
	actorTypeModel struct {
		ActorType        string
		ConcurrencyLimit int
	}

	actorCountModel struct {
		NextDue   actorTime
		ActorType string
		Kind      string
		Count     int
	}

	activeActorModel struct {
		Activation actorTime
		ActorType  string
		ActorID    string
		HostID     string
	}

	terminalJobModel struct {
		EndedAt   actorTime
		LastError *string
		JobID     string
		ActorType string
		ActorID   string
		JobMethod string
		Attempts  int
	}

	tableRowCount struct {
		position int
		total    int64
	}

	// actorTime scans Francis timestamps: SQLite stores epoch milliseconds, Postgres a timestamp.
	actorTime time.Time
)

func (t *actorTime) Scan(value any) error {
	switch v := value.(type) {
	case int64:
		*t = actorTime(time.UnixMilli(v).UTC())
	case time.Time:
		*t = actorTime(v.UTC())
	case nil:
		*t = actorTime{}
	default:
		return fmt.Errorf("unsupported actor timestamp %T", value)
	}
	return nil
}
