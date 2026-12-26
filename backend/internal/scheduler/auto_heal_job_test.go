package scheduler

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyClient "github.com/moby/moby/client"

	"getarcane.dev/arcane/v3/internal/common"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/types/v3"
)

func newTestAutoHealJob() *AutoHealJob {
	return &AutoHealJob{
		restarts: make(map[string]*restartRecord),
	}
}

func TestAutoHeal_FilterCandidates_SkipsSelfContainer(t *testing.T) {
	job := newTestAutoHealJob()

	selfFullID := "407163929c492b5c4b01a3981f5de4774c37aa8300bd214b4d62412a3dc56468"
	containers := []mobyContainer.Summary{
		{ID: selfFullID, Names: []string{"/arcane"}},
		{ID: "aaaabbbbccccddddeeeeffff0000111122223333444455556666777788889999", Names: []string{"/other"}},
	}

	// Hostname-based detection yields the short 12-char ID.
	candidates := job.filterCandidates(containers, settingsInternal.ContainerSelection{}, selfFullID[:12])
	require.Len(t, candidates, 1)
	require.Equal(t, "/other", candidates[0].Names[0])

	// cgroup/mountinfo-based detection yields the full ID.
	candidates = job.filterCandidates(containers, settingsInternal.ContainerSelection{}, selfFullID)
	require.Len(t, candidates, 1)
	require.Equal(t, "/other", candidates[0].Names[0])

	// Outside Docker no self ID is detected and the guard is a no-op.
	candidates = job.filterCandidates(containers, settingsInternal.ContainerSelection{}, "")
	require.Len(t, candidates, 2)
}

func TestAutoHeal_ProcessCandidate_SkipsQuadletContainers(t *testing.T) {
	job := &AutoHealJob{
		guardQuadletManaged: func(context.Context, map[string]string) error { return common.ErrContainerQuadletManaged },
		restarts:            make(map[string]*restartRecord),
		inspectContainerFn: func(context.Context, *mobyClient.Client, string) (mobyContainer.InspectResponse, error) {
			t.Fatal("quadlet-managed containers must not be inspected")
			return mobyContainer.InspectResponse{}, nil
		},
		restartContainerFn: func(context.Context, *mobyClient.Client, string) error {
			t.Fatal("quadlet-managed containers must not be restarted")
			return nil
		},
	}

	target, err := job.processCandidate(t.Context(), nil, mobyContainer.Summary{
		ID:     "quadlet-id",
		Names:  []string{"/web"},
		Labels: map[string]string{types.PodmanSystemdUnitLabel: "web.service"},
	}, 5, 30*time.Minute, 30)
	require.NoError(t, err)
	require.Equal(t, types.TargetOutcome{
		ResourceType: "container",
		ID:           "quadlet-id",
		Status:       types.RunStatusSkipped,
		Message:      "managed by systemd unit web.service; its Restart= policy owns recovery",
	}, target)
}

func TestAutoHeal_ReserveRestartSlot_MixedTimestamps(t *testing.T) {
	job := &AutoHealJob{
		restarts: map[string]*restartRecord{
			"container-1": {timestamps: slices.Repeat([]time.Time{time.Now().Add(-31 * time.Minute)}, 3)},
		},
	}

	for range 5 {
		_, reserved := job.reserveRestartSlot("container-1", 5, 30*time.Minute)
		require.True(t, reserved)
	}

	_, reserved := job.reserveRestartSlot("container-1", 5, 30*time.Minute)
	require.False(t, reserved)
}

func TestAutoHeal_ReserveRestartSlot_DifferentContainers(t *testing.T) {
	job := newTestAutoHealJob()

	for range 5 {
		job.reserveRestartSlot("container-1", 5, 30*time.Minute)
	}

	_, reserved := job.reserveRestartSlot("container-1", 5, 30*time.Minute)
	require.False(t, reserved)

	_, reserved = job.reserveRestartSlot("container-2", 5, 30*time.Minute)
	require.True(t, reserved)
}
