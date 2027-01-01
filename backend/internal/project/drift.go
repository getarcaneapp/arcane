package project

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	composeTypes "github.com/compose-spec/compose-go/v2/types"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/updater/refs"

	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/types/v3"
)

// Record the resolved deploy model, not a later parse of the potentially edited files.
func (s *ProjectService) recordGitOpsDeployment(ctx context.Context, project *database.Project, model *composeTypes.Project) {
	id := kit.FromPtr(project.GitOpsManagedBy)
	if id == "" {
		return
	}
	services, err := json.Marshal(NewGitOpsDeployment(model))
	if err == nil {
		err = s.db.RecordGitOpsDeployment(ctx, database.RecordGitOpsDeploymentParams{ //exhaustruct:enforce
			DeployedServices: new(string(services)),
			UpdatedAt:        new(time.Now().UTC()),
			ID:               id,
			ProjectID:        &project.ID,
		})
	}
	if err != nil {
		slog.WarnContext(ctx, "Failed to record GitOps deployment", "syncId", id, "error", err)
	}
}

func NewGitOpsDeployment(model *composeTypes.Project) *GitOpsDeployment {
	// An explicit down leaves no expected services until the next deployment.
	if model == nil {
		return &GitOpsDeployment{}
	}
	jobs := make(map[string]bool)
	for _, service := range model.Services {
		for dependency, condition := range service.DependsOn {
			if condition.Condition == composeTypes.ServiceConditionCompletedSuccessfully {
				jobs[dependency] = true
			}
		}
	}
	services := make(map[string]GitOpsService, len(model.Services))
	for name, service := range model.Services {
		services[name] = GitOpsService{ //exhaustruct:enforce
			Image:    service.Image,
			Mode:     kit.FromPtr(service.Deploy).Mode,
			Replicas: service.GetScale(),
			Job:      jobs[name],
		}
	}
	return &GitOpsDeployment{ //exhaustruct:enforce
		Name:     model.Name,
		Services: services,
		Disabled: model.DisabledServiceNames(),
	}
}

func (s *ProjectService) GitOpsRuntimeDrift(ctx context.Context, sync *GitOpsSync) ([]string, bool) {
	expected := sync.DeployedServices
	policy := sync.EffectiveRedeployPolicy()
	if policy == types.GitOpsRedeployPolicyNever || sync.Project.IsArchived {
		return nil, true
	}
	if expected == nil {
		return nil, policy == types.GitOpsRedeployPolicyRunning && sync.Project.Status == ProjectStatusStopped
	}
	containers, err := s.projectContainers(ctx, types.ProjectRecord{Name: cmp.Or(expected.Name, sync.Project.Name), Path: sync.Project.Path})
	if err != nil {
		return nil, false
	}
	var changes []string
	counts := make(map[string]int)
	known := true
	for _, c := range containers {
		name := docker.ComposeServiceLabel(c.Labels)
		if name == "" {
			known = false
			continue
		}
		if expected.Name == "" {
			if c.State == "running" {
				changes = append(changes, name+": running after project stop")
			}
			continue
		}
		if slices.Contains(expected.Disabled, name) {
			continue
		}
		counts[name]++
		service, exists := expected.Services[name]
		if !exists {
			changes = append(changes, name+": unexpected service")
			continue
		}
		switch {
		case c.Image == "" || service.Image == "":
			known = false
		case c.Image != service.Image && cmp.Or(refs.NormalizeImageUpdateRef(c.Image), c.Image) != cmp.Or(refs.NormalizeImageUpdateRef(service.Image), service.Image):
			changes = append(changes, name+": image changed")
		}
		switch {
		case c.State == "running":
		case c.State == "exited" && service.Job && strings.HasPrefix(c.Status, "Exited (0)"):
		case c.State == "" || c.State == "unknown":
			known = false
		default:
			changes = append(changes, name+": "+string(c.State))
		}
	}
	for name, service := range expected.Services {
		switch counts[name] {
		case service.Replicas:
		case 0:
			changes = append(changes, name+": missing service")
		default:
			changes = append(changes, fmt.Sprintf("%s: %d replicas, expected %d", name, counts[name], service.Replicas))
		}
	}
	slices.Sort(changes)
	return slices.Compact(changes), known
}
