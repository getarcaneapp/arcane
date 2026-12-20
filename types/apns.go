package types

import (
	"time"
)

type (
	ApnsDevice struct {
		CreatedAt      time.Time       `json:"createdAt" readOnly:"true"`
		Events         map[string]bool `json:"events" required:"false"`
		LastSeenAt     *time.Time      `json:"lastSeenAt,omitempty" readOnly:"true"`
		ID             string          `json:"id" readOnly:"true"`
		Label          string          `json:"label" required:"false" maxLength:"100" unorm:"nfc" trim:"true"`
		EnvironmentIDs []string        `json:"environmentIds" required:"false"`
	}

	ApnsStatus struct {
		ChannelID string       `json:"channelId,omitempty"`
		RelayURL  string       `json:"relayUrl"`
		Devices   []ApnsDevice `json:"devices"`
		Enabled   bool         `json:"enabled"`
		// RepairRequired is set while a legacy key blocks delivery until devices pair again.
		RepairRequired bool `json:"repairRequired"`
	}

	ApnsPairingToken struct {
		ExpiresAt time.Time `json:"expiresAt"`
		Token     string    `json:"token"`
		ChannelID string    `json:"channelId"`
	}

	ApnsRegisterDeviceRequest struct {
		RecipientID    string          `json:"recipientId" minLength:"1" maxLength:"128"`
		Label          string          `json:"label" maxLength:"100" unorm:"nfc" trim:"true"`
		Events         map[string]bool `json:"events,omitzero"`
		EnvironmentIDs []string        `json:"environmentIds,omitzero"`
	}

	ApnsResource struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
		Name string `json:"name,omitempty"`
	}

	ApnsRoute struct {
		Kind          string `json:"kind"`
		Tab           string `json:"tab,omitempty"`
		EnvironmentID string `json:"environmentId,omitempty"`
		ID            string `json:"id,omitempty"`
	}

	ApnsLiveActivity struct {
		Attributes     *ApnsActivityAttributes `json:"attributes,omitempty"`
		Event          string                  `json:"event"`
		ActivityID     string                  `json:"activityId,omitempty"`
		AttributesType string                  `json:"attributesType,omitempty"`
		ContentState   ApnsActivityState       `json:"contentState"`
		DismissalDate  int64                   `json:"dismissalDate,omitzero"`
	}

	ApnsActivityAttributes struct {
		ActivityID      string `json:"activityId"`
		Title           string `json:"title"`
		SymbolName      string `json:"symbolName"`
		EnvironmentName string `json:"environmentName"`
	}

	ApnsActivityState struct {
		Progress *float64 `json:"progress,omitempty"`
		Phase    string   `json:"phase"`
		State    string   `json:"state"`
	}

	ApnsEnvelope struct {
		OccurredAt      time.Time         `json:"occurredAt"`
		LiveActivity    *ApnsLiveActivity `json:"liveActivity,omitempty"`
		Resource        *ApnsResource     `json:"resource,omitempty"`
		Route           ApnsRoute         `json:"route"`
		EventID         string            `json:"eventId"`
		Type            string            `json:"type"`
		Severity        string            `json:"severity"`
		EnvironmentID   string            `json:"environmentId"`
		EnvironmentName string            `json:"environmentName"`
		Title           string            `json:"title"`
		Body            string            `json:"body"`
		ChannelID       string            `json:"channelId"`
		RecipientIDs    []string          `json:"recipientIds"`
		Version         int               `json:"v"`
	}
)
