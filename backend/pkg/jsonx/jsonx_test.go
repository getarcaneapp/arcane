package jsonx

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"
	"github.com/labstack/echo/v5"
)

func TestSerializer_Serialize(t *testing.T) {
	type response struct {
		Items           []string      `json:"items"`
		Count           int           `json:"count,omitempty"`
		HeartbeatPeriod time.Duration `json:"heartbeatPeriod"`
	}

	tests := []struct {
		name   string
		indent string
		want   string
	}{
		{name: "compact", want: `{"items":[],"count":0,"heartbeatPeriod":5000000000}`},
		{name: "indented", indent: "  ", want: "{\n  \"items\": [],\n  \"count\": 0,\n  \"heartbeatPeriod\": 5000000000\n}"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx := echo.New().NewContext(httptest.NewRequest(http.MethodGet, "/", http.NoBody), recorder)

			require.NoError(t, Serializer{}.Serialize(ctx, response{HeartbeatPeriod: 5 * time.Second}, tc.indent))
			require.Equal(t, tc.want, recorder.Body.String())
		})
	}
}
