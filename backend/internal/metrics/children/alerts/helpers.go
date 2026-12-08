package alerts

import (
	"fmt"
	"time"

	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/pkg/notifications"
	"getarcane.dev/types/v3"
)

type transition int

const (
	transitionFired transition = iota
	transitionResolved
)

// advance moves one metric's state forward and reports whether it started or stopped alerting.
// It fires once the metric has stayed at or above threshold for duration, and resolves once it
// drops recoveryMargin points below threshold.
func advance(state *metricState, value, threshold float64, duration time.Duration, at time.Time) (transition, bool) {
	if value >= threshold {
		if state.breachedSince.IsZero() {
			state.breachedSince = at
		}
		if !state.firing && at.Sub(state.breachedSince) >= duration {
			state.firing = true
			return transitionFired, true
		}
		return transitionFired, false
	}
	state.breachedSince = time.Time{}
	if state.firing && value < threshold-recoveryMargin {
		state.firing = false
		return transitionResolved, true
	}
	return transitionResolved, false
}

func alertTitle(alert types.NotificationDispatchMetricsAlert) string {
	label := notifications.MetricsAlertLabel(alert)
	if alert.Resolved {
		return label + " recovered"
	}
	return label + " above threshold"
}

func alertDescription(alert types.NotificationDispatchMetricsAlert) string {
	return fmt.Sprintf("%s is at %.1f%%. %s", notifications.MetricsAlertLabel(alert), alert.Value, notifications.MetricsAlertStatus(alert))
}

func alertMetadata(alert types.NotificationDispatchMetricsAlert) database.JSON {
	return database.JSON{
		"metric":          string(alert.Metric),
		"target":          alert.Target,
		"value":           alert.Value,
		"threshold":       alert.Threshold,
		"durationMinutes": alert.DurationMinutes,
		"resolved":        alert.Resolved,
	}
}
