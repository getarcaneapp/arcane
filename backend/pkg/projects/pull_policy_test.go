package projects

import (
	"testing"
	"time"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"github.com/go-openapi/testify/v2/assert"
)

func TestResolveServiceImagePullMode(t *testing.T) {
	tests := []struct {
		service  composeTypes.ServiceConfig
		name     string
		expected ImagePullStep
	}{
		{
			name:     "default policy is missing",
			service:  composeTypes.ServiceConfig{},
			expected: ImagePullStep{Mode: ImagePullModeIfMissing},
		},
		{
			name:     "always policy",
			service:  composeTypes.ServiceConfig{PullPolicy: composeTypes.PullPolicyAlways},
			expected: ImagePullStep{Mode: ImagePullModeAlways},
		},
		{
			name:     "bare refresh policy has a zero refresh window",
			service:  composeTypes.ServiceConfig{PullPolicy: composeTypes.PullPolicyRefresh},
			expected: ImagePullStep{Mode: ImagePullModeRefresh, RefreshAfter: 0},
		},
		{
			name:     "weekly policy is a 7d refresh window",
			service:  composeTypes.ServiceConfig{PullPolicy: "weekly"},
			expected: ImagePullStep{Mode: ImagePullModeRefresh, RefreshAfter: 7 * 24 * time.Hour},
		},
		{
			name:     "every_12h policy parses its window",
			service:  composeTypes.ServiceConfig{PullPolicy: "every_12h"},
			expected: ImagePullStep{Mode: ImagePullModeRefresh, RefreshAfter: 12 * time.Hour},
		},
		{
			name:     "every with invalid duration defaults to missing behavior",
			service:  composeTypes.ServiceConfig{PullPolicy: "every_bogus"},
			expected: ImagePullStep{Mode: ImagePullModeIfMissing},
		},
		{
			name:     "if not present policy",
			service:  composeTypes.ServiceConfig{PullPolicy: composeTypes.PullPolicyIfNotPresent},
			expected: ImagePullStep{Mode: ImagePullModeIfMissing},
		},
		{
			name:     "never policy",
			service:  composeTypes.ServiceConfig{PullPolicy: composeTypes.PullPolicyNever},
			expected: ImagePullStep{Mode: ImagePullModeNever},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, ResolveServiceImagePullMode(tt.service))
		})
	}
}

func TestDecideDeployImageAction(t *testing.T) {
	t.Run("build service with explicit build policy", func(t *testing.T) {
		svc := composeTypes.ServiceConfig{
			PullPolicy: "build",
			Build:      &composeTypes.BuildConfig{Context: "."},
		}

		decision := DecideDeployImageAction(svc, "")
		assert.True(t, decision.Build)
		assert.False(t, decision.PullAlways)
	})

	t.Run("build service default policy uses pull then fallback build", func(t *testing.T) {
		svc := composeTypes.ServiceConfig{Build: &composeTypes.BuildConfig{Context: "."}}
		decision := DecideDeployImageAction(svc, "")
		assert.True(t, decision.PullIfMissing)
		assert.True(t, decision.FallbackBuildOnPullFail)
		assert.False(t, decision.Build)
	})

	t.Run("non-build service never policy requires local only", func(t *testing.T) {
		svc := composeTypes.ServiceConfig{PullPolicy: "never"}
		decision := DecideDeployImageAction(svc, "")
		assert.True(t, decision.RequireLocalOnly)
		assert.False(t, decision.PullIfMissing)
	})

	t.Run("compose pull policy wins over deploy override", func(t *testing.T) {
		svc := composeTypes.ServiceConfig{PullPolicy: "never"}
		decision := DecideDeployImageAction(svc, "always")
		assert.True(t, decision.RequireLocalOnly)
		assert.False(t, decision.PullAlways)
	})

	t.Run("refresh policy pulls when stale instead of always", func(t *testing.T) {
		svc := composeTypes.ServiceConfig{PullPolicy: "daily"}
		decision := DecideDeployImageAction(svc, "")
		assert.True(t, decision.PullIfStale)
		assert.Equal(t, 24*time.Hour, decision.StaleAfter)
		assert.False(t, decision.PullAlways)
	})

	t.Run("non-build service never falls back to build", func(t *testing.T) {
		decision := DecideDeployImageAction(composeTypes.ServiceConfig{}, "always")
		assert.True(t, decision.PullAlways)
		assert.False(t, decision.FallbackBuildOnPullFail)
	})
}

func TestShouldPullDeployImage(t *testing.T) {
	refresh := DeployImageDecision{PullIfStale: true, StaleAfter: 24 * time.Hour}

	t.Run("missing image pulls under refresh policy", func(t *testing.T) {
		assert.True(t, ShouldPullDeployImage(refresh, false, time.Time{}))
	})

	t.Run("fresh image within window skips pull", func(t *testing.T) {
		assert.False(t, ShouldPullDeployImage(refresh, true, time.Now().Add(-time.Hour)))
	})

	t.Run("image older than window pulls", func(t *testing.T) {
		assert.True(t, ShouldPullDeployImage(refresh, true, time.Now().Add(-25*time.Hour)))
	})

	t.Run("unknown last-tag time counts as stale", func(t *testing.T) {
		assert.True(t, ShouldPullDeployImage(refresh, true, time.Time{}))
	})
}
