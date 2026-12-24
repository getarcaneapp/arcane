package ws

import (
	"testing"

	"github.com/go-openapi/testify/v2/assert"
)

func TestNormalizeContainerLine(t *testing.T) {
	tests := []struct {
		name          string
		raw           string
		expectedLevel string
		expectedMsg   string
		expectedTS    string
	}{
		{
			name:          "stderr colon prefix is application content",
			raw:           "stderr:error message",
			expectedLevel: "stdout",
			expectedMsg:   "stderr:error message",
			expectedTS:    "",
		},
		{
			name:          "repeated stderr marker keeps content",
			raw:           "[STDERR] [STDERR] error occurred",
			expectedLevel: "stderr",
			expectedMsg:   "[STDERR] error occurred",
			expectedTS:    "",
		},
		{
			name:          "trailing carriage return and newline",
			raw:           "message with crlf\r\n",
			expectedLevel: "stdout",
			expectedMsg:   "message with crlf",
			expectedTS:    "",
		},
		{
			name:          "Docker timestamp RFC3339Nano",
			raw:           "2024-01-15T10:30:45.123456789Z hello from container",
			expectedLevel: "stdout",
			expectedMsg:   "hello from container",
			expectedTS:    "2024-01-15T10:30:45.123456789Z",
		},
		{
			name:          "Docker timestamp before stderr marker",
			raw:           "2024-06-01T12:00:00.000Z [STDERR] late failure",
			expectedLevel: "stderr",
			expectedMsg:   "late failure",
			expectedTS:    "2024-06-01T12:00:00Z",
		},
		{
			name:          "stderr with negative timezone offset",
			raw:           "[STDERR] 2024-01-15T05:30:45-05:00 failed",
			expectedLevel: "stderr",
			expectedMsg:   "failed",
			expectedTS:    "2024-01-15T10:30:45Z",
		},
		{
			name:          "timestamp-only blank log line",
			raw:           "2024-01-15T10:30:45Z\n",
			expectedLevel: "stdout",
			expectedMsg:   "",
			expectedTS:    "2024-01-15T10:30:45Z",
		},
		{
			name:          "timestamp immediately followed by non-space stays content",
			raw:           "2024-01-15T10:30:45Zfoo",
			expectedLevel: "stdout",
			expectedMsg:   "2024-01-15T10:30:45Zfoo",
			expectedTS:    "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			level, msg, ts := NormalizeContainerLine(tt.raw)
			assert.Equal(t, tt.expectedLevel, level, "level mismatch")
			assert.Equal(t, tt.expectedMsg, msg, "message mismatch")
			assert.Equal(t, tt.expectedTS, ts, "timestamp mismatch")
		})
	}
}

func TestNormalizeProjectLine(t *testing.T) {
	tests := []struct {
		name            string
		raw             string
		expectedLevel   string
		expectedService string
		expectedMsg     string
		expectedTS      string
	}{
		{
			name:            "no service pattern",
			raw:             "plain log line without service",
			expectedLevel:   "stdout",
			expectedService: "",
			expectedMsg:     "plain log line without service",
			expectedTS:      "",
		},
		{
			name:            "pipe in message without service format",
			raw:             "this | has | multiple | pipes",
			expectedLevel:   "stdout",
			expectedService: "this",
			expectedMsg:     "has | multiple | pipes",
			expectedTS:      "",
		},
		{
			name:            "Docker timestamp before service prefix",
			raw:             "2024-06-01T12:00:00.500Z web | booted",
			expectedLevel:   "stdout",
			expectedService: "web",
			expectedMsg:     "booted",
			expectedTS:      "2024-06-01T12:00:00.5Z",
		},
		{
			name:            "stderr marker and Docker timestamp after service prefix",
			raw:             "web | [STDERR] 2024-06-01T12:00:00.250Z bind failed",
			expectedLevel:   "stderr",
			expectedService: "web",
			expectedMsg:     "bind failed",
			expectedTS:      "2024-06-01T12:00:00.25Z",
		},
		{
			name:            "application timestamp inside message is preserved",
			raw:             "2024-06-01T09:00:00Z web | retried at 09:05:00.000 again",
			expectedLevel:   "stdout",
			expectedService: "web",
			expectedMsg:     "retried at 09:05:00.000 again",
			expectedTS:      "2024-06-01T09:00:00Z",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			level, service, msg, ts := NormalizeProjectLine(tt.raw)
			assert.Equal(t, tt.expectedLevel, level, "level mismatch")
			assert.Equal(t, tt.expectedService, service, "service mismatch")
			assert.Equal(t, tt.expectedMsg, msg, "message mismatch")
			assert.Equal(t, tt.expectedTS, ts, "timestamp mismatch")
		})
	}
}
