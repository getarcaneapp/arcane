package listing

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/docker/compose/v5/pkg/api"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"

	mobyContainer "github.com/moby/moby/api/types/container"

	"kit.getarcane.app/updater/labels"

	"getarcane.dev/arcane/v3/pkg/iconcatalog"
	"getarcane.dev/types/v3"
)

func TestCalculateProjectStatus(t *testing.T) {
	tests := []struct {
		name     string
		want     string
		services []types.ProjectRuntimeService
	}{
		{
			name:     "empty",
			services: []types.ProjectRuntimeService{},
			want:     types.ProjectStatusUnknown,
		},
		{
			name: "all running",
			services: []types.ProjectRuntimeService{
				{Status: "running"},
				{Status: "up"},
			},
			want: types.ProjectStatusRunning,
		},
		{
			name: "all stopped",
			services: []types.ProjectRuntimeService{
				{Status: "exited"},
				{Status: "stopped"},
			},
			want: types.ProjectStatusStopped,
		},
		{
			name: "partial",
			services: []types.ProjectRuntimeService{
				{Status: "running"},
				{Status: "exited"},
			},
			want: types.ProjectStatusPartiallyRunning,
		},
		{
			name: "completed one-shot with running dependent",
			services: []types.ProjectRuntimeService{
				{
					Name:          "bootstrap",
					Status:        "exited",
					ExitedCleanly: true,
				},
				{
					Name:            "app",
					Status:          "running",
					ContainerLabels: map[string]string{api.DependenciesLabel: "bootstrap:service_completed_successfully:false"},
				},
			},
			want: types.ProjectStatusRunning,
		},
		{
			name: "failed one-shot with running dependent",
			services: []types.ProjectRuntimeService{
				{Name: "bootstrap", Status: "exited"},
				{
					Name:            "app",
					Status:          "running",
					ContainerLabels: map[string]string{api.DependenciesLabel: "bootstrap:service_completed_successfully:false"},
				},
			},
			want: types.ProjectStatusPartiallyRunning,
		},
		{
			name: "clean exit without a completion dependent",
			services: []types.ProjectRuntimeService{
				{
					Name:          "web",
					Status:        "exited",
					ExitedCleanly: true,
				},
				{
					Name:            "app",
					Status:          "running",
					ContainerLabels: map[string]string{api.DependenciesLabel: "web:service_started:false"},
				},
			},
			want: types.ProjectStatusPartiallyRunning,
		},
		{
			name: "completed one-shot with nothing running",
			services: []types.ProjectRuntimeService{
				{
					Name:          "bootstrap",
					Status:        "exited",
					ExitedCleanly: true,
				},
				{
					Name:            "app",
					Status:          "exited",
					ContainerLabels: map[string]string{api.DependenciesLabel: "bootstrap:service_completed_successfully:false"},
				},
			},
			want: types.ProjectStatusStopped,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ProjectStatus(tt.services)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestMapProjectToDto_SetsRedeployDisabledFromRuntimeServices(t *testing.T) {
	projectPath := filepath.Join(t.TempDir(), "arcane")
	now := time.Now()
	proj := types.ProjectRecord{
		Name:         "arcane-directory",
		Path:         projectPath,
		ServiceCount: 1,
		ID:           "project-arcane",
		CreatedAt:    now,
		UpdatedAt:    &now,
	}

	tests := []struct {
		currentErr         error
		labels             map[string]string
		name               string
		containerID        string
		currentContainerID string
		wantProject        bool
		wantService        bool
	}{
		{
			name:               "current Arcane server container disables project redeploy",
			containerID:        "arcane1234567890",
			currentContainerID: "arcane1234567890",
			labels: map[string]string{
				"com.docker.compose.project": "arcane",
				"com.docker.compose.service": "server",
				labels.LabelArcane:           "true",
			},
			wantProject: true,
			wantService: true,
		},
		{
			name:               "current legacy Arcane server container disables project redeploy",
			containerID:        "arcane1234567890",
			currentContainerID: "arcane1234567890",
			labels: map[string]string{
				"com.docker.compose.project":   "arcane",
				"com.docker.compose.service":   "server",
				labels.LabelArcaneLegacyServer: "true",
			},
			wantProject: true,
			wantService: true,
		},
		{
			name:        "Arcane server container fails closed when current container is unavailable",
			containerID: "arcane1234567890",
			currentErr:  errors.New("not running in docker"),
			labels: map[string]string{
				"com.docker.compose.project": "arcane",
				"com.docker.compose.service": "server",
				labels.LabelArcane:           "true",
			},
			wantProject: true,
			wantService: true,
		},
		{
			name:               "current Arcane agent container disables project redeploy",
			containerID:        "agent1234567890",
			currentContainerID: "agent1234567890",
			labels: map[string]string{
				"com.docker.compose.project": "arcane",
				"com.docker.compose.service": "agent",
				labels.LabelArcane:           "true",
				labels.LabelArcaneAgent:      "true",
			},
			wantProject: true,
			wantService: true,
		},
		{
			name:               "non Arcane container stays redeployable",
			containerID:        "regular1234567890",
			currentContainerID: "regular1234567890",
			labels: map[string]string{
				"com.docker.compose.project": "arcane",
				"com.docker.compose.service": "postgres",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.labels[api.WorkingDirLabel] = projectPath
			directories := []types.ProjectsDirectoryStatus{{ContainerPath: filepath.Dir(projectPath)}}
			details := row(directories, iconcatalog.DefaultCatalog, proj, Snapshot{ContainerIndex: IndexComposeContainers([]mobyContainer.Summary{
				{
					ID:     tt.containerID,
					Image:  "ghcr.io/getarcaneapp/arcane:latest",
					State:  "running",
					Status: "Up",
					Names:  []string{"/arcane-server"},
					Labels: tt.labels,
				},
				{
					ID: "unrelated-container",
					Labels: map[string]string{
						api.ProjectLabel:    "arcane",
						api.WorkingDirLabel: filepath.Join(filepath.Dir(projectPath), "unrelated"),
						api.ServiceLabel:    "other",
					},
				},
			}), currentContainerID: tt.currentContainerID, currentContainerErr: tt.currentErr}, nil)

			require.Equal(t, tt.wantProject, details.RedeployDisabled)
			require.Len(t, details.RuntimeServices, 1)
			require.Equal(t, tt.containerID, details.RuntimeServices[0].ContainerID)
			require.Equal(t, tt.wantService, details.RuntimeServices[0].RedeployDisabled)
		})
	}
}

func TestRows_ResolvesProjectsRootPerProject(t *testing.T) {
	roots := []types.ProjectsDirectoryStatus{
		{ContainerPath: "/app/data/projects", Primary: true, Enabled: true},
		{ContainerPath: "/srv/compose", Enabled: true},
		{ContainerPath: "/srv/compose/team", Enabled: false},
	}
	tests := []struct {
		name         string
		path         string
		relativePath string
		root         string
	}{
		{name: "primary", path: "/app/data/projects/web", relativePath: "web", root: "/app/data/projects"},
		{name: "extra nested", path: "/srv/compose/apps/api", relativePath: "apps/api", root: "/srv/compose"},
		{name: "longest root wins", path: "/srv/compose/team/db", relativePath: "db", root: "/srv/compose/team"},
		{name: "outside every root", path: "/opt/other/app"},
		{name: "root itself", path: "/srv/compose", root: "/srv/compose"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rows, _ := Rows(roots, iconcatalog.DefaultCatalog, []types.ProjectRecord{{
				ID:        tt.name,
				Path:      tt.path,
				UpdatedAt: new(time.Now()),
			}}, Snapshot{}, nil)
			require.Len(t, rows, 1)
			assert.Equal(t, tt.relativePath, rows[0].RelativePath)
			assert.Equal(t, tt.root, rows[0].ProjectsRoot)
		})
	}
}
