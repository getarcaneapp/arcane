package updater

import (
	"context"
	"encoding/json/v2"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyClient "github.com/moby/moby/client"

	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/types/v3"
)

const (
	admissionTestContainers = `[
	{"Id": "aaa111", "Names": ["/web-1"], "Labels": {"com.docker.compose.project": "Shop"}},
	{"Id": "bbb222", "Names": ["/db-1"], "Labels": {"com.docker.compose.project": "shop"}},
	{"Id": "ccc333", "Names": ["/blog-1"], "Labels": {"com.docker.compose.project": "blog"}},
	{"Id": "ddd444", "Names": ["/vpn"]},
	{"Id": "eee555", "Names": ["/torrent"], "HostConfig": {"NetworkMode": "container:vpn"}},
	{"Id": "fff666", "Names": ["/indexer"], "HostConfig": {"NetworkMode": "container:ddd4"}},
	{"Id": "ggg777", "Names": ["/worker"], "Labels": {"com.getarcaneapp.arcane.depends-on": "queue"}},
	{"Id": "hhh888", "Names": ["/queue"]},
	{"Id": "iii999", "Names": ["/solo"]},
	{"Id": "jjj000", "Names": ["/app/cache", "/cache"]},
	{"Id": "kkk111", "Names": ["/app"]}
]`
)

func admissionTestSummaries(t *testing.T) []mobyContainer.Summary {
	t.Helper()
	var containers []mobyContainer.Summary
	require.NoError(t, json.Unmarshal([]byte(admissionTestContainers), &containers))
	return containers
}

func TestUpdateAdmissionKeys(t *testing.T) {
	containers := admissionTestSummaries(t)
	keys := func(ids ...string) []types.SchedulerAdmissionKey {
		out := make([]types.SchedulerAdmissionKey, 0, len(ids))
		for _, id := range ids {
			out = append(out, types.SchedulerAdmissionKey{Scope: "updater", ID: id})
		}
		return out
	}
	tests := []struct {
		name    string
		targets []string
		want    []types.SchedulerAdmissionKey
	}{
		{name: "compose project members share the project key", targets: []string{"aaa111"}, want: keys("project:shop")},
		{
			name:    "network owner covers dependents by name and id prefix",
			targets: []string{"ddd444"},
			want:    keys("container:indexer", "container:torrent", "container:vpn", "id:ddd444", "id:eee555", "id:fff666"),
		},
		{name: "depends-on label is unioned", targets: []string{"hhh888"}, want: keys("container:queue", "container:worker", "id:ggg777", "id:hhh888")},
		{name: "legacy link target joins the linking container", targets: []string{"jjj000"}, want: keys("container:app", "container:cache", "id:jjj000", "id:kkk111")},
		{name: "standalone container has its own key", targets: []string{"iii999"}, want: keys("container:solo", "id:iii999")},
		{name: "compose ref locks a project with no containers", targets: []string{"compose:Gone"}, want: keys("project:gone")},
		{name: "multiple targets are sorted and deduplicated", targets: []string{"bbb222", "iii999", "aaa111"}, want: keys("container:solo", "id:iii999", "project:shop")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, updateAdmissionKeys(containers)(tt.targets))
		})
	}
}

func newSettingsDockerService(t *testing.T, dockerClient *mobyClient.Client) *dockerInternal.DockerClientService {
	t.Helper()

	gormDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := gormDB.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, gormDB.AutoMigrate(&settingsInternal.SettingVariable{}))
	db := &database.DB{DB: gormDB}
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(t.Context()))) })
	return dockerInternal.NewDockerClientService(t.Context(), db, settingsService, dockerInternal.ClientServiceOptions{}).WithClient(dockerClient)
}
