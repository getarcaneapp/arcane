package diagnostics

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime"
	"runtime/debug"
	"runtime/pprof"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/database"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	"getarcane.dev/arcane/v3/internal/scheduler/runs"
	"getarcane.dev/arcane/v3/pkg/francis"
	"getarcane.dev/types/v3"
)

type (
	DiagnosticsService struct {
		startedAt    time.Time
		db           *database.DB
		actors       *francis.Runtime
		coordinator  *runs.Coordinator
		environments *environmentInternal.EnvironmentService

		leakReport types.GoroutineLeakReport

		leakMu sync.Mutex
	}
)

const (
	recentGCPauseSamples     = 16
	goroutineLeakProfileName = "goroutineleak"
	leakScanCacheTTL         = 30 * time.Second
	maxActorDetailRows       = 10

	actorHostsQuery        = "SELECT host_id, host_address, host_last_health_check FROM " + francis.TablePrefix + "_hosts ORDER BY host_id"
	actorTypesQuery        = "SELECT actor_type, MAX(actor_concurrency_limit) FROM " + francis.TablePrefix + "_host_actor_types GROUP BY actor_type ORDER BY actor_type"
	activeActorCountsQuery = "SELECT actor_type, '', COUNT(*), NULL FROM " + francis.TablePrefix + "_active_actors GROUP BY actor_type"
	actorStateCountsQuery  = "SELECT actor_type, '', COUNT(*), NULL FROM " + francis.TablePrefix + "_actor_state GROUP BY actor_type"
	alarmCountsQuery       = "SELECT actor_type, alarm_kind, COUNT(*), MIN(alarm_due_time) FROM " + francis.TablePrefix + "_alarms GROUP BY actor_type, alarm_kind"
	leasedAlarmCountsQuery = "SELECT actor_type, '', COUNT(*), NULL FROM " + francis.TablePrefix + "_alarms WHERE alarm_lease_id IS NOT NULL GROUP BY actor_type"
	terminalJobCountsQuery = "SELECT actor_type, job_status, COUNT(*), NULL FROM " + francis.TablePrefix + "_terminal_jobs GROUP BY actor_type, job_status"
	activeActorsQuery      = "SELECT actor_type, actor_id, host_id, actor_activation FROM " + francis.TablePrefix + "_active_actors ORDER BY actor_activation DESC LIMIT 500"
	deadJobsQuery          = "SELECT job_id, actor_type, actor_id, job_method, attempts, last_error, ended_at FROM " + francis.TablePrefix + "_terminal_jobs " +
		"WHERE job_status = 'dead' ORDER BY ended_at DESC LIMIT 100"
)

func NewDiagnosticsService(db *database.DB, actors *francis.Runtime, coordinator *runs.Coordinator, environments *environmentInternal.EnvironmentService) *DiagnosticsService {
	return &DiagnosticsService{
		startedAt:    time.Now(),
		db:           db,
		actors:       actors,
		coordinator:  coordinator,
		environments: environments,
	}
}

func (s *DiagnosticsService) Collect() (types.RuntimeInfo, types.MemoryInfo, types.GCInfo) {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)

	var gc debug.GCStats
	debug.ReadGCStats(&gc)

	s.leakMu.Lock()
	leakScannedAt := s.leakReport.ScannedAt
	s.leakMu.Unlock()

	// Read last-known leak count without triggering a leak-detection GC.
	leakedGoroutines := 0
	if p := pprof.Lookup(goroutineLeakProfileName); p != nil {
		leakedGoroutines = p.Count()
	}

	rt := types.RuntimeInfo{
		Goroutines:       runtime.NumGoroutine(),
		LeakedGoroutines: leakedGoroutines,
		LeakScannedAt:    leakScannedAt,
		GOMAXPROCS:       runtime.GOMAXPROCS(0),
		NumCPU:           runtime.NumCPU(),
		GoVersion:        runtime.Version(),
		OS:               runtime.GOOS,
		Arch:             runtime.GOARCH,
		NumCgoCall:       runtime.NumCgoCall(),
		UptimeSeconds:    int64(time.Since(s.startedAt).Seconds()),
	}

	mi := types.MemoryInfo{
		Alloc:         mem.Alloc,
		TotalAlloc:    mem.TotalAlloc,
		Sys:           mem.Sys,
		HeapAlloc:     mem.HeapAlloc,
		HeapSys:       mem.HeapSys,
		HeapInuse:     mem.HeapInuse,
		HeapIdle:      mem.HeapIdle,
		HeapReleased:  mem.HeapReleased,
		HeapObjects:   mem.HeapObjects,
		StackInuse:    mem.StackInuse,
		StackSys:      mem.StackSys,
		MSpanInuse:    mem.MSpanInuse,
		MCacheInuse:   mem.MCacheInuse,
		NextGC:        mem.NextGC,
		NumGC:         mem.NumGC,
		NumForcedGC:   mem.NumForcedGC,
		GCCPUFraction: mem.GCCPUFraction,
	}

	// gc.Pause is ordered most-recent-first; cap the slice we expose.
	pauses := gc.Pause
	if len(pauses) > recentGCPauseSamples {
		pauses = pauses[:recentGCPauseSamples]
	}
	recent := make([]int64, len(pauses))
	for i, p := range pauses {
		recent[i] = p.Nanoseconds()
	}

	gi := types.GCInfo{
		LastGC:         gc.LastGC,
		NumGC:          gc.NumGC,
		PauseTotalNs:   gc.PauseTotal.Nanoseconds(),
		RecentPausesNs: recent,
	}

	return rt, mi, gi
}

func (s *DiagnosticsService) ScanGoroutineLeaks() (types.GoroutineLeakReport, error) {
	s.leakMu.Lock()
	defer s.leakMu.Unlock()
	if time.Since(s.leakReport.ScannedAt) < leakScanCacheTTL {
		return s.leakReport, nil
	}

	p := pprof.Lookup(goroutineLeakProfileName)
	if p == nil {
		return types.GoroutineLeakReport{}, errors.New("goroutineleak profile is not available")
	}

	var buf bytes.Buffer
	if err := p.WriteTo(&buf, 1); err != nil {
		return types.GoroutineLeakReport{}, fmt.Errorf("write goroutineleak profile: %w", err)
	}

	s.leakReport = types.GoroutineLeakReport{
		Count:     p.Count(),
		Profile:   buf.String(),
		ScannedAt: time.Now().UTC(),
	}
	return s.leakReport, nil
}

// Records that differ only by pprof labels share a stack and merge into one group.
func (s *DiagnosticsService) Goroutines() (types.GoroutineProfile, error) {
	var buf bytes.Buffer
	if err := pprof.Lookup("goroutine").WriteTo(&buf, 1); err != nil {
		return types.GoroutineProfile{}, fmt.Errorf("write goroutine profile: %w", err)
	}

	profile := types.GoroutineProfile{CapturedAt: time.Now().UTC()}
	index := map[string]int{}
	for record := range strings.SplitSeq(buf.String(), "\n\n") {
		var group types.GoroutineGroup
		for line := range strings.Lines(record) {
			fields := strings.FieldsFunc(line, func(r rune) bool { return r == '\t' || r == '\n' })
			if len(fields) == 0 {
				continue
			}
			switch head, _, isHead := strings.Cut(fields[0], " @"); {
			case isHead && !strings.HasPrefix(head, "#"):
				group.Count, _ = strconv.Atoi(head)
			case len(fields) == 4 && fields[0] == "#":
				function, _, _ := strings.Cut(fields[2], "+0x")
				sep := strings.LastIndexByte(fields[3], ':')
				lineNo, err := strconv.Atoi(fields[3][sep+1:])
				hasLine := sep >= 0 && err == nil
				group.Frames = append(group.Frames, types.GoroutineFrame{
					Function: function,
					File:     kit.Ternary(hasLine, fields[3][:max(sep, 0)], fields[3]),
					Line:     kit.Ternary(hasLine, lineNo, 0),
				})
				// Frames run innermost first, so the last non-runtime frame is the entry point.
				group.Label = kit.Ternary(group.Label == "" || !strings.HasPrefix(function, "runtime."), function, group.Label)
			}
		}
		if group.Count == 0 {
			continue
		}
		profile.Total += group.Count
		key := fmt.Sprint(group.Frames)
		if i, ok := index[key]; ok {
			profile.Groups[i].Count += group.Count
			continue
		}
		index[key] = len(profile.Groups)
		profile.Groups = append(profile.Groups, group)
	}
	slices.SortStableFunc(profile.Groups, func(a, b types.GoroutineGroup) int { return cmp.Compare(b.Count, a.Count) })
	return profile, nil
}

func (s *DiagnosticsService) CollectActors(ctx context.Context) (types.ActorDiagnostics, error) {
	d := types.ActorDiagnostics{EnvironmentID: environmentInternal.LocalEnvironmentID, Runs: map[string]int{}, CheckedAt: time.Now().UTC()}
	select {
	case <-s.actors.Ready():
		d.Ready = true
	default:
		return d, nil
	}

	store, err := s.actors.Store()
	if err != nil {
		return d, err
	}
	if err = scanRows(ctx, store, &d.Hosts, func(host *types.ActorHostInfo) []any {
		return []any{&host.HostID, &host.Address, (*actorTime)(&host.LastHealthCheck)}
	}, actorHostsQuery); err != nil {
		return d, fmt.Errorf("list actor hosts: %w", err)
	}

	// Records names coordinator actors, so load it before resolving instance names.
	records, err := s.coordinator.Records(ctx)
	if err != nil {
		return d, err
	}
	for _, record := range records {
		for _, run := range record.Runs {
			d.Runs[string(run.Status)]++
		}
	}

	d.ActorTypes, err = s.collectActorTypes(ctx, store)
	return d, err
}

func (s *DiagnosticsService) collectActorTypes(ctx context.Context, db *sql.DB) ([]types.ActorTypeInfo, error) {
	var actorTypes []actorTypeModel
	err := scanRows(ctx, db, &actorTypes, func(row *actorTypeModel) []any {
		return []any{&row.ActorType, &row.ConcurrencyLimit}
	}, actorTypesQuery)
	if err != nil {
		return nil, fmt.Errorf("list actor types: %w", err)
	}
	var active, states, alarms, leased, terminal []actorCountModel
	var instances []activeActorModel
	var failures []terminalJobModel
	countFields := func(row *actorCountModel) []any {
		return []any{&row.ActorType, &row.Kind, &row.Count, &row.NextDue}
	}
	err = errors.Join(
		scanRows(ctx, db, &active, countFields, activeActorCountsQuery),
		scanRows(ctx, db, &states, countFields, actorStateCountsQuery),
		scanRows(ctx, db, &alarms, countFields, alarmCountsQuery),
		scanRows(ctx, db, &leased, countFields, leasedAlarmCountsQuery),
		scanRows(ctx, db, &terminal, countFields, terminalJobCountsQuery),
		scanRows(ctx, db, &instances, func(row *activeActorModel) []any {
			return []any{&row.ActorType, &row.ActorID, &row.HostID, &row.Activation}
		}, activeActorsQuery),
		scanRows(ctx, db, &failures, func(row *terminalJobModel) []any {
			return []any{&row.JobID, &row.ActorType, &row.ActorID, &row.JobMethod, &row.Attempts, &row.LastError, &row.EndedAt}
		}, deadJobsQuery),
	)
	if err != nil {
		return nil, fmt.Errorf("collect actor activity: %w", err)
	}

	out := make([]types.ActorTypeInfo, len(actorTypes))
	byType := make(map[string]*types.ActorTypeInfo, len(actorTypes))
	for i, actorType := range actorTypes {
		out[i] = types.ActorTypeInfo{ActorType: actorType.ActorType, ConcurrencyLimit: actorType.ConcurrencyLimit, Instances: []types.ActorInstance{}, RecentFailures: []types.ActorJobFailure{}}
		byType[actorType.ActorType] = &out[i]
	}
	addCounts(byType, active, func(info *types.ActorTypeInfo, row actorCountModel) { info.ActiveActors = row.Count })
	addCounts(byType, states, func(info *types.ActorTypeInfo, row actorCountModel) { info.StoredStates = row.Count })
	addCounts(byType, leased, func(info *types.ActorTypeInfo, row actorCountModel) { info.LeasedAlarms = row.Count })
	addCounts(byType, alarms, func(info *types.ActorTypeInfo, row actorCountModel) {
		if row.Kind == "job" {
			info.PendingJobs += row.Count
		} else {
			info.PendingAlarms += row.Count
		}
		if due := time.Time(row.NextDue); !due.IsZero() && (info.NextAlarmAt.IsZero() || due.Before(info.NextAlarmAt)) {
			info.NextAlarmAt = due
		}
	})
	addCounts(byType, terminal, func(info *types.ActorTypeInfo, row actorCountModel) {
		switch row.Kind {
		case "dead":
			info.DeadJobs += row.Count
		case "completed":
			info.CompletedJobs += row.Count
		}
	})
	for _, row := range instances {
		if info := byType[row.ActorType]; info != nil && len(info.Instances) < maxActorDetailRows {
			info.Instances = append(info.Instances, types.ActorInstance{ActorID: row.ActorID, Name: s.actors.ActorName(row.ActorID), HostID: row.HostID, ActivatedAt: time.Time(row.Activation)})
		}
	}
	for _, row := range failures {
		if info := byType[row.ActorType]; info != nil && len(info.RecentFailures) < maxActorDetailRows {
			info.RecentFailures = append(info.RecentFailures, types.ActorJobFailure{
				JobID: row.JobID, ActorID: row.ActorID, Name: s.actors.ActorName(row.ActorID), Method: row.JobMethod,
				Attempts: row.Attempts, LastError: kit.FromPtr(row.LastError), FailedAt: time.Time(row.EndedAt),
			})
		}
	}
	return out, nil
}

func addCounts(byType map[string]*types.ActorTypeInfo, rows []actorCountModel, apply func(*types.ActorTypeInfo, actorCountModel)) {
	for _, row := range rows {
		if info := byType[row.ActorType]; info != nil {
			apply(info, row)
		}
	}
}

func (s *DiagnosticsService) CollectAllActors(ctx context.Context) []types.ActorDiagnostics {
	local, err := s.CollectActors(ctx)
	if err != nil {
		local.Error = err.Error()
	}
	if env, envErr := s.environments.GetEnvironmentByIDCached(ctx, environmentInternal.LocalEnvironmentID); envErr == nil {
		local.EnvironmentName = env.Name
	}

	remotes, err := s.environments.ListActiveRemoteEnvironments(ctx)
	if err != nil {
		slog.WarnContext(ctx, "Failed to list environments for actor diagnostics", "error", err)
	}
	out := make([]types.ActorDiagnostics, len(remotes)+1)
	out[0] = local
	var wg sync.WaitGroup
	for i, env := range remotes {
		wg.Go(func() {
			var d types.ActorDiagnostics
			if proxyErr := s.environments.ProxyJSONRequestForEnvironment(ctx, env, http.MethodGet, "/api/agents/0/diagnostics/actors", nil, &d); proxyErr != nil {
				d = types.ActorDiagnostics{Error: proxyErr.Error(), CheckedAt: time.Now().UTC()}
			}
			d.EnvironmentID, d.EnvironmentName = env.ID, env.Name
			out[i+1] = d
		})
	}
	wg.Wait()
	return out
}
