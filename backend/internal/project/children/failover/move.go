package failover

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/italypaleale/francis/builtin/workflow"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/internal/project/children/transfer"
	"getarcane.dev/arcane/v3/internal/scheduler/flow"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/types/v3"
)

type host struct {
	id         string
	projects   []types.Project
	containers []types.ContainerSummary
	rows       []database.FailoverWorkload
	running    int
}

const (
	workflowName = "host-failover"
	moveAttempts = 4
	movesAtOnce  = 4

	restoreCheckInterval = 2 * time.Second
)

func (s *Service) RegisterWorkflows(engine *flow.Engine) error {
	var err error
	s.flow = engine
	s.workflow, err = engine.Define(flow.Definition{
		Name:        workflowName,
		Version:     1,
		Fingerprint: "72608283ea840848c3eb4e1ca48210f98f8c7f7cf22650e4b481d5d6a5896e4c",
		Concurrency: movesAtOnce,
		Timeout:     24 * time.Hour,
		Activity:    activity.StartRequest{Type: types.ActivityTypeResourceAction},
		Steps: []workflow.StepSpec{
			workflow.Step("claim", engine.Handler(s.claim)),
			workflow.ForEach("move", engine.Handler(s.move),
				workflow.WithItemsFrom("claim"),
				workflow.WithMaxParallel(movesAtOnce),
				workflow.WithMaxAttempts(moveAttempts),
				workflow.WithRetryBackoff(10*time.Second, time.Minute),
				workflow.WithFailurePolicy(workflow.TolerateFailures)),
			workflow.Step("finish", engine.Handler(s.finish), workflow.WithInputFrom("claim", "move")),
		},
	})
	return err
}

func (s *Service) start(ctx context.Context, environment database.Environment) error {
	rows, err := s.deps.DB.ListFailoverWorkloads(ctx, environment.ID)
	if err != nil {
		return fmt.Errorf("load stored workloads: %w", err)
	}
	if !slices.ContainsFunc(rows, func(row database.FailoverWorkload) bool {
		return row.Status == statusProtected || row.Status == statusFailed || row.Status == statusMoving
	}) {
		return nil
	}
	inFlight, err := s.flow.Standalone(ctx)
	if err != nil {
		return fmt.Errorf("list running moves: %w", err)
	}
	if slices.ContainsFunc(inFlight, func(run types.SchedulerRun) bool {
		return run.JobID == workflowName && slices.ContainsFunc(run.Outcome.Targets, func(target types.TargetOutcome) bool { return target.ID == environment.ID })
	}) {
		return nil
	}
	agents, err := s.deps.Environments.ListActiveRemoteEnvironments(ctx)
	if err != nil {
		return fmt.Errorf("list agents: %w", err)
	}
	if !slices.ContainsFunc(agents, func(other database.Environment) bool {
		return other.ID != environment.ID && other.Failover && s.deps.Tunnels.Active(other.ID).IsPresent()
	}) {
		return errors.New("no other agent with failover is online")
	}
	_, err = s.flow.Submit(ctx, s.workflow, environment.ID, activity.StartRequest{
		EnvironmentID: environment.ID,
		ResourceType:  new("environment"),
		ResourceID:    &environment.ID,
		ResourceName:  &environment.Name,
		StartedBy:     &types.SystemUser,
		Step:          "Moving workloads",
		LatestMessage: fmt.Sprintf("Agent %s is offline; starting its protected workloads on other agents", environment.Name),
		Metadata:      database.JSON{"action": "host_failover"},
	}, types.TargetOutcome{
		ResourceType: "environment",
		ID:           environment.ID,
		Status:       types.RunStatusRunning,
	})
	return err
}

func (s *Service) hosts(ctx context.Context, sourceID string) ([]*host, error) {
	environments, err := s.deps.Environments.ListActiveRemoteEnvironments(ctx)
	if err != nil {
		return nil, fmt.Errorf("list agents: %w", err)
	}
	var hosts []*host
	for _, environment := range environments {
		target := s.deps.Environment(environment.ID)
		if environment.ID == sourceID || !environment.Failover || target.Availability(ctx) != transfer.AvailabilityReady {
			continue
		}
		rows, rowsErr := s.deps.DB.ListFailoverWorkloads(ctx, environment.ID)
		containers, containersErr := s.containers(ctx, environment.ID)
		managed, projectsErr := target.Projects(ctx, "")
		if listErr := cmp.Or(rowsErr, containersErr, projectsErr); listErr != nil {
			slog.WarnContext(ctx, "Skipped an agent as a failover target", "environmentId", environment.ID, "error", listErr)
			continue
		}
		running := 0
		for _, container := range containers {
			running += kit.Ternary(container.State == "running", 1, 0)
		}
		hosts = append(hosts, &host{
			id:         environment.ID,
			projects:   managed,
			containers: containers,
			rows:       rows,
			running:    running,
		})
	}
	return hosts, nil
}

func (s *Service) claim(ctx context.Context, t flow.Task) (any, error) {
	var environmentID string
	if err := t.Payload(&environmentID); err != nil {
		return nil, err
	}
	rows, err := s.deps.DB.ListFailoverWorkloads(ctx, environmentID)
	if err != nil {
		return nil, fmt.Errorf("load stored workloads: %w", err)
	}
	hosts, err := s.hosts(ctx, environmentID)
	if err != nil {
		return nil, err
	}
	claimed := []string{}
	for _, row := range rows {
		if (row.Status == statusProtected || row.Status == statusFailed) && !s.deps.Tunnels.Active(environmentID).IsPresent() && len(hosts) > 0 {
			target := choose(row, hosts)
			if target == nil {
				if failErr := s.fail(ctx, row, fmt.Sprintf("Every online agent with failover already has a %s named %s.", row.Kind, row.Name)); failErr != nil {
					return nil, failErr
				}
				continue
			}
			claims, claimErr := s.deps.DB.ClaimFailoverWorkload(ctx, database.ClaimFailoverWorkloadParams{
				TargetEnvironmentID: target.id,
				EnvironmentID:       environmentID,
				ResourceID:          row.ResourceID,
			})
			if claimErr != nil {
				return nil, fmt.Errorf("claim workload %s: %w", row.Name, claimErr)
			}
			if claims > 0 {
				row.Status = statusMoving
				target.running++
			}
		}
		if row.Status == statusMoving {
			claimed = append(claimed, row.ResourceID)
		}
	}
	s.deps.Events.PublishChange(environmentID, "failover")
	return claimed, nil
}

func choose(row database.FailoverWorkload, hosts []*host) *host {
	eligible := slices.DeleteFunc(slices.Clone(hosts), func(candidate *host) bool {
		placed := candidate.id == row.TargetEnvironmentID || slices.ContainsFunc(candidate.rows, func(old database.FailoverWorkload) bool {
			return old.ResourceID == row.ResourceID && old.Status == statusMoved
		})
		return slices.ContainsFunc(group(candidate.id, candidate.containers, candidate.projects), func(existing workload) bool {
			return existing.id == row.ResourceID && !placed ||
				existing.kind == row.Kind && existing.name == row.Name && existing.id != row.ResourceID
		}) || slices.ContainsFunc(candidate.projects, func(project types.Project) bool {
			return project.ID == row.ResourceID && !placed ||
				row.Kind == kindProject && composeName(project) == row.Name && project.ID != row.ResourceID
		})
	})
	if len(eligible) == 0 {
		return nil
	}
	if row.Status == statusFailed {
		next := slices.IndexFunc(eligible, func(candidate *host) bool { return candidate.id > row.TargetEnvironmentID })
		return eligible[max(next, 0)]
	}
	return slices.MinFunc(eligible, func(a, b *host) int { return cmp.Compare(a.running, b.running) })
}

func (s *Service) move(ctx context.Context, t flow.Task) (any, error) {
	var environmentID, resourceID string
	if err := cmp.Or(t.Payload(&environmentID), t.DecodeItem(&resourceID)); err != nil {
		return nil, err
	}
	rows, err := s.deps.DB.ListFailoverWorkloads(ctx, environmentID)
	if err != nil {
		return nil, fmt.Errorf("load stored workloads: %w", err)
	}
	index := slices.IndexFunc(rows, func(row database.FailoverWorkload) bool {
		return row.ResourceID == resourceID && row.Status == statusMoving
	})
	if index < 0 {
		return nil, nil
	}
	row := rows[index]
	if s.deps.Tunnels.Active(environmentID).IsPresent() {
		return nil, errors.New("the agent is back online")
	}
	for _, id := range []string{environmentID, row.TargetEnvironmentID} {
		environment, loadErr := s.deps.DB.GetEnvironment(ctx, id)
		if loadErr != nil {
			return nil, fmt.Errorf("load agent %s: %w", id, loadErr)
		}
		if !environment.Enabled || !environment.Failover {
			return nil, fmt.Errorf("failover was turned off for agent %s", environment.Name)
		}
	}
	stored, err := decode(row.Definition)
	if err != nil {
		return nil, fmt.Errorf("read the stored definition of %s: %w", row.Name, err)
	}
	ctx, cancel := context.WithTimeout(agent.AwaitUntilDeadline(ctx), s.deps.Timeout())
	defer cancel()
	if err = s.place(ctx, row, stored); err != nil {
		return nil, common.Classify(common.ErrUnavailable, err)
	}
	err = s.deps.DB.InTx(ctx, func(tx *database.Queries) error {
		return errors.Join(
			tx.DeleteMovedFailoverWorkload(ctx, database.DeleteMovedFailoverWorkloadParams{EnvironmentID: row.TargetEnvironmentID, ResourceID: resourceID}),
			tx.CompleteFailoverWorkload(ctx, database.CompleteFailoverWorkloadParams{
				TargetEnvironmentID: row.TargetEnvironmentID,
				ResourceID:          resourceID,
				EnvironmentID:       environmentID,
			}),
		)
	})
	s.deps.Events.PublishChange(environmentID, "failover")
	return nil, err
}

func (s *Service) place(ctx context.Context, row database.FailoverWorkload, stored definition) error {
	target := s.deps.Environment(row.TargetEnvironmentID)
	for _, network := range stored.Networks {
		_, exists, err := target.Network(ctx, network.Name)
		if err == nil && !exists {
			err = target.CreateNetwork(ctx, network, types.SystemUser)
		}
		if err != nil {
			return fmt.Errorf("create network %s: %w", network.Name, err)
		}
	}
	copies, err := s.deps.DB.ListFailoverWorkloads(ctx, row.TargetEnvironmentID)
	if err != nil {
		return fmt.Errorf("load the workloads of the target: %w", err)
	}
	id, running, err := s.find(ctx, row.TargetEnvironmentID, row)
	if err != nil {
		return fmt.Errorf("check the target: %w", err)
	}
	obsolete := slices.IndexFunc(copies, func(old database.FailoverWorkload) bool {
		return old.ResourceID == row.ResourceID && old.Status == statusMoved
	})
	switch {
	case id == "":
	case obsolete >= 0 && copies[obsolete].BackupAt != nil && stored.Backup != nil:
		return s.restoreOver(ctx, row, *stored.Backup)
	case obsolete >= 0, row.Kind == kindContainer && !running:
		if err = s.remove(ctx, row.TargetEnvironmentID, row, false); err != nil {
			return fmt.Errorf("remove the old copy of %s: %w", row.Name, err)
		}
		if err = s.deps.DB.DeleteMovedFailoverWorkload(ctx, database.DeleteMovedFailoverWorkloadParams{EnvironmentID: row.TargetEnvironmentID, ResourceID: row.ResourceID}); err != nil {
			return fmt.Errorf("forget the old copy of %s: %w", row.Name, err)
		}
	case row.Kind == kindProject:
		return target.DeployProject(ctx, id, types.SystemUser)
	default:
		return nil
	}
	switch {
	case stored.Container != nil:
		mark, markErr := crypto.Encrypt(row.TargetEnvironmentID + "/" + row.ResourceID)
		if markErr != nil {
			return fmt.Errorf("mark container %s: %w", row.Name, markErr)
		}
		labels := map[string]string{}
		maps.Copy(labels, stored.Container.Labels)
		labels[failoverLabel] = mark
		stored.Container.Labels = labels
		err = s.request(ctx, row.TargetEnvironmentID, http.MethodPost, agentPrefix+"/containers", stored.Container)
	case stored.Backup != nil:
		err = s.restoreProject(ctx, row, *stored.Backup)
	default:
		err = s.importProject(ctx, row, stored)
	}
	if err != nil {
		return fmt.Errorf("start %s %s: %w", row.Kind, row.Name, err)
	}
	return nil
}

func (s *Service) importProject(ctx context.Context, row database.FailoverWorkload, stored definition) error {
	target := s.deps.Environment(row.TargetEnvironmentID)
	upload, err := target.CreateUpload(ctx, types.UploadKindProjectArchive, types.CreateUploadSessionRequest{
		Filename:  row.Name + ".tar.gz",
		Size:      int64(len(stored.Archive)),
		ChunkSize: types.UploadDefaultChunkSize,
	})
	if err != nil {
		return fmt.Errorf("create the upload: %w", err)
	}
	if err = target.WriteChunk(ctx, upload.Kind, upload.ID, 0, stored.Archive); err == nil {
		_, err = target.ImportProject(ctx, types.ImportProjectArchive{
			UploadID:  upload.ID,
			Name:      stored.Project,
			ProjectID: row.ResourceID,
			Start:     true,
		}, types.SystemUser)
	}
	if err != nil {
		return errors.Join(err, target.DeleteUpload(context.WithoutCancel(ctx), upload.Kind, upload.ID))
	}
	return nil
}

func (s *Service) discover(ctx context.Context, row database.FailoverWorkload, backup types.ProjectBackup) (path string, volumes []string, err error) {
	if err = s.request(ctx, row.TargetEnvironmentID, http.MethodPost, "/api/backups/projects/discover", types.DiscoverBackupsRequest{
		Destination:     types.VolumeBackupDestinationS3,
		S3DestinationID: backup.S3DestinationID,
	}); err != nil {
		return "", nil, fmt.Errorf("find the backup: %w", err)
	}
	volumes = make([]string, 0, len(backup.Volumes))
	for _, volume := range backup.Volumes {
		volumes = append(volumes, volume.Key)
	}
	return agentPrefix + "/projects/" + url.PathEscape(row.ResourceID) + "/backups/" + url.PathEscape(backup.ID), volumes, nil
}

func (s *Service) restoreProject(ctx context.Context, row database.FailoverWorkload, backup types.ProjectBackup) error {
	path, volumes, err := s.discover(ctx, row, backup)
	if err != nil {
		return err
	}
	return s.request(ctx, row.TargetEnvironmentID, http.MethodPost, path+"/restore-as-new", types.RestoreProjectBackupAsNewRequest{
		Name:                 row.Name,
		ProjectID:            row.ResourceID,
		Volumes:              volumes,
		Start:                true,
		ShareExternalVolumes: true,
	})
}

func (s *Service) restoreOver(ctx context.Context, row database.FailoverWorkload, backup types.ProjectBackup) error {
	path, volumes, err := s.discover(ctx, row, backup)
	if err != nil {
		return err
	}
	body, err := json.Marshal(types.RestoreProjectBackupRequest{
		Files:    new(true),
		Redeploy: new(true),
		Volumes:  volumes,
	})
	if err != nil {
		return err
	}
	var started types.ApiResponse[types.MessageResponse]
	if err = s.deps.Environments.ProxyJSONRequest(ctx, row.TargetEnvironmentID, http.MethodPost, path+"/restore", body, &started); err != nil {
		return fmt.Errorf("restore the backup over the old copy: %w", err)
	}
	progress := agentPrefix + "/activities/" + url.PathEscape(kit.FromPtr(started.Data.ActivityID)) + "?limit=1"
	for {
		var detail types.ApiResponse[types.ActivityDetail]
		if err = s.deps.Environments.ProxyJSONRequest(ctx, row.TargetEnvironmentID, http.MethodGet, progress, nil, &detail); err != nil {
			return fmt.Errorf("check the restore: %w", err)
		}
		switch detail.Data.Activity.Status {
		case types.ActivityStatusSuccess:
			return nil
		case types.ActivityStatusFailed, types.ActivityStatusCancelled:
			return errors.New(cmp.Or(kit.FromPtr(detail.Data.Activity.Error), detail.Data.Activity.LatestMessage, "the restore failed"))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(restoreCheckInterval):
		}
	}
}

func (s *Service) find(ctx context.Context, environmentID string, row database.FailoverWorkload) (id string, running bool, err error) {
	if row.Kind == kindProject {
		project, projectErr := s.deps.Environment(environmentID).Project(ctx, row.ResourceID)
		if errors.Is(projectErr, common.ErrNotFound) {
			return "", false, nil
		}
		return project.ID, project.RunningCount > 0, projectErr
	}
	containers, err := s.containers(ctx, environmentID)
	index := slices.IndexFunc(containers, func(container types.ContainerSummary) bool {
		return (container.ID == row.ResourceID || identity(environmentID, container) == row.ResourceID) && docker.ComposeProjectLabel(container.Labels) == ""
	})
	if err != nil || index < 0 {
		return "", false, err
	}
	return containers[index].ID, containers[index].State == "running", nil
}

func (s *Service) remove(ctx context.Context, environmentID string, row database.FailoverWorkload, keepData bool) error {
	id, _, err := s.find(ctx, environmentID, row)
	switch {
	case err != nil || id == "":
		return err
	case row.Kind == kindContainer:
		return s.request(ctx, environmentID, http.MethodDelete, agentPrefix+"/containers/"+url.PathEscape(id)+"?force=true", nil)
	case keepData:
		return s.deps.Environment(environmentID).DownProject(ctx, id, types.SystemUser)
	}
	return s.request(ctx, environmentID, http.MethodDelete, agentPrefix+"/projects/"+url.PathEscape(id), types.ProjectDestroy{RemoveFiles: new(false)})
}

func (s *Service) removeMoved(ctx context.Context, environment database.Environment) (waiting bool, err error) {
	rows, err := s.deps.DB.ListFailoverWorkloads(ctx, environment.ID)
	if err != nil {
		return false, fmt.Errorf("load stored workloads: %w", err)
	}
	if slices.ContainsFunc(rows, func(row database.FailoverWorkload) bool { return row.Status == statusMoving }) {
		return false, cmp.Or(s.start(ctx, environment), errors.New("workloads of this agent are still moving"))
	}
	for _, row := range rows {
		if row.Status != statusMoved {
			continue
		}
		_, loadErr := s.deps.DB.GetEnvironment(ctx, row.TargetEnvironmentID)
		deleted := errors.Is(loadErr, sql.ErrNoRows)
		if !deleted && !s.deps.Tunnels.Active(row.TargetEnvironmentID).IsPresent() {
			waiting = true
			continue
		}
		id := ""
		if !deleted {
			if id, _, err = s.find(ctx, row.TargetEnvironmentID, row); err != nil {
				return waiting, fmt.Errorf("check %s on its new agent: %w", row.Name, err)
			}
		}
		if id != "" {
			foreign, foreignErr := s.foreign(ctx, environment.ID, row)
			if foreignErr != nil {
				return waiting, fmt.Errorf("check the old copy of %s: %w", row.Name, foreignErr)
			}
			if foreign {
				slog.WarnContext(ctx, "Kept the containers of another Compose project with the name of a moved one", "environmentId", environment.ID, "workload", row.Name)
				continue
			}
			if err = s.remove(ctx, environment.ID, row, row.BackupAt != nil); err != nil {
				return waiting, fmt.Errorf("remove the old copy of %s: %w", row.Name, err)
			}
			if row.BackupAt != nil {
				continue
			}
		}
		if err = s.deps.DB.DeleteMovedFailoverWorkload(ctx, database.DeleteMovedFailoverWorkloadParams{EnvironmentID: environment.ID, ResourceID: row.ResourceID}); err != nil {
			return waiting, fmt.Errorf("forget the old copy of %s: %w", row.Name, err)
		}
		slog.InfoContext(ctx, "Reconciled a moved workload", "environmentId", environment.ID, "workload", row.Name, "runsOn", row.TargetEnvironmentID, "oldCopyRemoved", id != "")
	}
	return waiting, nil
}

func (s *Service) foreign(ctx context.Context, environmentID string, row database.FailoverWorkload) (bool, error) {
	stored, err := decode(row.Definition)
	if err != nil || stored.Directory == "" {
		return false, err
	}
	containers, err := s.containers(ctx, environmentID)
	return slices.ContainsFunc(containers, func(container types.ContainerSummary) bool {
		return docker.ComposeProjectLabel(container.Labels) == row.Name && container.Labels[composeDirectoryLabel] != stored.Directory
	}), err
}

func (s *Service) request(ctx context.Context, environmentID, method, path string, body any) error {
	var encoded []byte
	if body != nil {
		var err error
		if encoded, err = json.Marshal(body); err != nil {
			return err
		}
	}
	response, err := s.deps.Environments.ExecuteRemoteRequest(ctx, environmentID, method, path, encoded)
	if err != nil {
		return err
	}
	return response.RequireSuccess()
}

func (s *Service) fail(ctx context.Context, row database.FailoverWorkload, message string) error {
	if err := s.deps.DB.FailFailoverWorkload(ctx, database.FailFailoverWorkloadParams{
		Detail:        message,
		EnvironmentID: row.EnvironmentID,
		ResourceID:    row.ResourceID,
	}); err != nil {
		return fmt.Errorf("record the failed move of %s: %w", row.Name, err)
	}
	return nil
}

func (s *Service) finish(ctx context.Context, t flow.Task) (any, error) {
	var environmentID string
	var claimed []string
	if err := cmp.Or(t.Payload(&environmentID), t.DecodeOutput("claim", &claimed)); err != nil {
		return nil, err
	}
	results, err := flow.Results[any](t, "move")
	if err != nil {
		return nil, err
	}
	rows, err := s.deps.DB.ListFailoverWorkloads(ctx, environmentID)
	if err != nil {
		return nil, fmt.Errorf("load stored workloads: %w", err)
	}
	failures := 0
	for _, row := range rows {
		index := slices.Index(claimed, row.ResourceID)
		if index < 0 || row.Status != statusMoving {
			continue
		}
		failures++
		if removeErr := s.remove(ctx, row.TargetEnvironmentID, row, row.BackupAt != nil); removeErr != nil {
			slog.WarnContext(ctx, "Failed to remove a workload that could not be moved", "environmentId", row.TargetEnvironmentID, "workload", row.Name, "error", removeErr)
			if createErr := errors.Join(s.deps.DB.CompleteFailoverWorkload(ctx, database.CompleteFailoverWorkloadParams{
				TargetEnvironmentID: environmentID,
				ResourceID:          row.ResourceID,
				EnvironmentID:       row.TargetEnvironmentID,
			}), s.deps.DB.CreateFailoverWorkload(ctx, database.CreateFailoverWorkloadParams{ //exhaustruct:enforce
				EnvironmentID:       row.TargetEnvironmentID,
				ResourceID:          row.ResourceID,
				Kind:                row.Kind,
				Name:                row.Name,
				Status:              statusMoved,
				Reason:              "",
				Detail:              "",
				Definition:          "",
				BackupAt:            row.BackupAt,
				TargetEnvironmentID: environmentID,
			})); createErr != nil {
				slog.WarnContext(ctx, "Failed to remember the leftover copy of a workload", "environmentId", row.TargetEnvironmentID, "workload", row.Name, "error", createErr)
			}
		}
		if failErr := s.fail(ctx, row, strings.TrimSpace(results[index].Err)); failErr != nil {
			return nil, failErr
		}
	}
	s.deps.Events.PublishChange(environmentID, "failover")
	return types.SchedulerOutcome{
		Status:     kit.Ternary(failures > 0, types.RunStatusPartial, types.RunStatusSucceeded),
		Message:    fmt.Sprintf("Moved %d of %d workloads", len(claimed)-failures, len(claimed)),
		ActivityID: t.ActivityID(),
	}, nil
}
