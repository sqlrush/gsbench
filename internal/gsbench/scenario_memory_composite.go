package gsbench

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

type memoryLaneAllocation struct {
	Sort   int
	Hash   int
	Plan   int
	Cursor int
}

func distributeMemoryLanes(total int) (memoryLaneAllocation, error) {
	if total < 4 {
		return memoryLaneAllocation{}, fmt.Errorf("total memory pressure requires at least four sessions")
	}
	counts := [4]int{}
	for index := range counts {
		counts[index] = total / len(counts)
		if index < total%len(counts) {
			counts[index]++
		}
	}
	return memoryLaneAllocation{
		Sort: counts[0], Hash: counts[1], Plan: counts[2], Cursor: counts[3],
	}, nil
}

func (l memoryLaneAllocation) Total() int {
	return l.Sort + l.Hash + l.Plan + l.Cursor
}

type workMemMemoryHolder struct {
	kind        workMemKind
	scenario    string
	workers     int
	targetKB    int64
	calibration workMemCalibration
	ready       chan int
	readyCount  atomic.Int64
	workload    *sqlWorkload
}

func (h *workMemMemoryHolder) Prepare(
	ctx context.Context,
	rt *Runtime,
	start <-chan struct{},
) error {
	if h.workers <= 0 || h.targetKB <= 0 {
		return fmt.Errorf("%s memory holder has invalid workers or work_mem", workMemKindName(h.kind))
	}
	calibrated, err := calibrateWorkMemDatabase(
		ctx, rt, h.scenario, h.kind, h.targetKB,
	)
	if err != nil {
		return err
	}
	h.calibration = calibrated
	h.ready = make(chan int, h.workers)
	operation, cleanup, err := workMemWorkerOperations(
		h.kind, rt.Config.Data.Schema, calibrated.RangeEnd,
		h.targetKB, h.ready,
	)
	if err != nil {
		return err
	}
	h.workload = newSQLWorkloadWithoutOperationTimeoutWithStartGate(
		ctx, rt, h.scenario, h.workers, operation, start,
	)
	h.workload.cleanup = cleanup
	return h.workload.PrepareSessions(ctx, h.workers)
}

func (h *workMemMemoryHolder) Start(ctx context.Context) error {
	if h == nil || h.workload == nil {
		return fmt.Errorf("work_mem memory holder is unavailable")
	}
	if err := h.workload.SetTarget(h.workers); err != nil {
		return err
	}
	return h.workload.WaitReady(ctx, h.workers)
}

func (h *workMemMemoryHolder) WaitAllocated(ctx context.Context) error {
	seen := make(map[int]struct{}, h.workers)
	for len(seen) < h.workers {
		select {
		case workerID := <-h.ready:
			if workerID < 0 || workerID >= h.workers {
				return fmt.Errorf("invalid %s ready worker %d", workMemKindName(h.kind), workerID)
			}
			if _, ok := seen[workerID]; !ok {
				seen[workerID] = struct{}{}
				h.readyCount.Add(1)
			}
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
			if err := workerSnapshotError(h.workload.Snapshot()); err != nil {
				return err
			}
		}
	}
	return nil
}

func (h *workMemMemoryHolder) Stop(ctx context.Context) error {
	if h == nil || h.workload == nil {
		return nil
	}
	return h.workload.Stop(ctx)
}

func (h *workMemMemoryHolder) Snapshot() WorkerSnapshot {
	if h == nil || h.workload == nil {
		return WorkerSnapshot{}
	}
	return h.workload.Snapshot()
}

type totalMemoryVerification struct {
	Lanes                                memoryLaneAllocation
	SortReady, HashReady                 int
	SortCalibrationKB, HashCalibrationKB int64
	Plan, Cursor                         MemoryHolderSnapshot
	TaggedSessions                       int64
	SessionEvidenceAvailable             bool
	DynamicDeltaMB, ProcessDeltaMB       float64
	NodeEvidenceAvailable                bool
	HottestPercent                       float64
	GuardTriggered                       bool
	WorkloadErrors                       int64
	FirstError                           string
}

type optimizedTotalMemoryScenario struct {
	name      string
	lanes     memoryLaneAllocation
	observer  memoryObserver
	start     chan struct{}
	startOnce sync.Once

	sort   *workMemMemoryHolder
	hash   *workMemMemoryHolder
	plan   *memoryObjectHolder
	cursor *memoryObjectHolder

	baselineNode    []NodeMemorySample
	afterNode       []NodeMemorySample
	afterSession    SessionMemorySample
	hottestNode     string
	hottestPct      float64
	guarded         bool
	runtimeEvidence []Evidence
}

func newOptimizedTotalMemoryScenario(name string) *optimizedTotalMemoryScenario {
	return &optimizedTotalMemoryScenario{name: name}
}

func (*optimizedTotalMemoryScenario) Code() ScenarioCode { return 207 }
func (s *optimizedTotalMemoryScenario) Name() string     { return s.name }
func (*optimizedTotalMemoryScenario) Strategy() string {
	return "fixed_sort_hash_plan_cursor_memory_pressure"
}
func (*optimizedTotalMemoryScenario) OwnsWorkloadDuration() bool { return true }
func (*optimizedTotalMemoryScenario) FastExitOnInterrupt() bool  { return true }

func (s *optimizedTotalMemoryScenario) Prepare(ctx context.Context, rt *Runtime) error {
	if rt == nil || rt.Database == nil {
		return sql.ErrConnDone
	}
	lanes, err := distributeMemoryLanes(rt.Config.MemoryResources.TotalSessions)
	if err != nil {
		return err
	}
	s.lanes = lanes
	if s.observer == nil {
		s.observer, err = newDatabaseMemoryObserver(rt.Database, rt.Config.Data.Schema, rt.RunID)
		if err != nil {
			return err
		}
	}
	s.start = make(chan struct{})
	s.sort = &workMemMemoryHolder{
		kind: workMemSort, scenario: s.Name() + "_sort",
		workers: lanes.Sort, targetKB: rt.Config.MemoryResources.TotalWorkMemKB,
	}
	s.hash = &workMemMemoryHolder{
		kind: workMemHash, scenario: s.Name() + "_hash",
		workers: lanes.Hash, targetKB: rt.Config.MemoryResources.TotalWorkMemKB,
	}
	s.plan = newPlanMemoryHolder(
		s.Name()+"_plan", rt.RunID, rt.Config.Data.Schema,
		lanes.Plan, rt.Config.MemoryResources.TotalPlansPerSession,
	)
	s.cursor = newCursorMemoryHolder(
		s.Name()+"_cursor", rt.RunID, rt.Config.Data.Schema,
		lanes.Cursor, rt.Config.MemoryResources.TotalCursorsPerSession,
	)
	prepared := []func() error{
		func() error { return s.sort.Prepare(ctx, rt, s.start) },
		func() error { return s.hash.Prepare(ctx, rt, s.start) },
		func() error { return s.plan.Prepare(ctx, rt) },
		func() error { return s.cursor.Prepare(ctx, rt) },
	}
	for _, prepare := range prepared {
		if err := prepare(); err != nil {
			if ctx.Err() == nil {
				cleanupCtx, cancel := context.WithTimeout(context.Background(), fixedWorkerStopTimeout(rt))
				_ = s.closeHolders(cleanupCtx)
				cancel()
			}
			return err
		}
	}
	s.baselineNode, err = s.observer.Node(ctx)
	if err != nil {
		return fmt.Errorf("sample total memory baseline: %w", err)
	}
	exceeded, node, percent := memoryGuardExceeded(s.baselineNode, totalMemoryGuardPercent)
	if node == "" {
		return fmt.Errorf("node memory evidence does not expose max_dynamic_memory for the 85%% guard")
	}
	if exceeded {
		return fmt.Errorf("memory safety guard already exceeded on %s: %.2f%% >= %.2f%%", node, percent, totalMemoryGuardPercent)
	}
	return nil
}

func (s *optimizedTotalMemoryScenario) Ramp(ctx context.Context, rt *Runtime) error {
	if s.sort == nil || s.hash == nil || s.plan == nil || s.cursor == nil {
		return fmt.Errorf("total memory holders are unavailable")
	}
	if err := s.plan.Allocate(ctx); err != nil {
		return err
	}
	if err := s.cursor.Allocate(ctx); err != nil {
		return err
	}
	if err := s.sort.Start(ctx); err != nil {
		return err
	}
	if err := s.hash.Start(ctx); err != nil {
		return err
	}
	s.startOnce.Do(func() { close(s.start) })
	if err := s.sort.WaitAllocated(ctx); err != nil {
		return err
	}
	if err := s.hash.WaitAllocated(ctx); err != nil {
		return err
	}
	samples, err := s.sampleGuard(ctx)
	if err != nil {
		return err
	}
	s.afterNode = samples
	s.afterSession = s.sampleSession(ctx, rt, "allocated")
	return nil
}

func (s *optimizedTotalMemoryScenario) sampleGuard(ctx context.Context) ([]NodeMemorySample, error) {
	samples, err := s.observer.Node(ctx)
	if err != nil {
		return nil, err
	}
	exceeded, node, percent := memoryGuardExceeded(samples, totalMemoryGuardPercent)
	if node == "" {
		return samples, fmt.Errorf("node memory evidence does not expose max_dynamic_memory for the 85%% guard")
	}
	if s.hottestNode == "" || percent > s.hottestPct {
		s.hottestNode, s.hottestPct = node, percent
	}
	if exceeded {
		s.guarded = true
		return samples, fmt.Errorf("memory safety guard exceeded on %s: %.2f%% >= %.2f%%", node, percent, totalMemoryGuardPercent)
	}
	return samples, nil
}

func (s *optimizedTotalMemoryScenario) Hold(ctx context.Context, rt *Runtime) error {
	interval := rt.Config.Run.RampInterval
	if interval <= 0 || interval > time.Second {
		interval = time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	timer := time.NewTimer(rt.Config.Run.Duration)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		case <-ticker.C:
			if err := s.workloadError(); err != nil {
				return err
			}
			samples, err := s.sampleGuard(ctx)
			if err != nil {
				return err
			}
			s.afterNode = samples
		}
	}
}

func (s *optimizedTotalMemoryScenario) Verify(ctx context.Context, rt *Runtime) (Result, error) {
	if samples, err := s.sampleGuard(ctx); err != nil {
		return Result{}, err
	} else {
		s.afterNode = samples
	}
	s.afterSession = s.sampleSession(ctx, rt, "verify")
	dynamicDelta, processDelta, nodeAvailable := nodeMemoryGrowth(s.baselineNode, s.afterNode)
	sortSnapshot, hashSnapshot := s.sort.Snapshot(), s.hash.Snapshot()
	state := totalMemoryVerification{
		Lanes:     s.lanes,
		SortReady: int(s.sort.readyCount.Load()), HashReady: int(s.hash.readyCount.Load()),
		SortCalibrationKB: s.sort.calibration.Observation.UsedKB,
		HashCalibrationKB: s.hash.calibration.Observation.UsedKB,
		Plan:              s.plan.Snapshot(), Cursor: s.cursor.Snapshot(),
		TaggedSessions:           s.afterSession.Sessions,
		SessionEvidenceAvailable: s.afterSession.Available,
		DynamicDeltaMB:           dynamicDelta, ProcessDeltaMB: processDelta,
		NodeEvidenceAvailable: nodeAvailable,
		HottestPercent:        s.hottestPct, GuardTriggered: s.guarded,
		WorkloadErrors: sortSnapshot.Errors + hashSnapshot.Errors + s.plan.Snapshot().Errors + s.cursor.Snapshot().Errors,
		FirstError:     firstNonEmpty(sortSnapshot.FirstError, hashSnapshot.FirstError, s.plan.Snapshot().FirstError, s.cursor.Snapshot().FirstError),
	}
	return verifyTotalMemory(s.Name(), state), nil
}

func (s *optimizedTotalMemoryScenario) sampleSession(ctx context.Context, rt *Runtime, phase string) SessionMemorySample {
	sample, err := s.observer.Sessions(ctx)
	if err == nil {
		return sample
	}
	runtimeWarn(rt, PrecheckWarning{
		ScenarioCode: s.Code(), Scenario: s.Name(), Check: "session_memory_" + phase,
		Object: "total_memory_sessions", Actual: err.Error(), Expected: "readable_session_memory",
		Impact: "session_liveness_cannot_be_confirmed",
	})
	return SessionMemorySample{}
}

func (s *optimizedTotalMemoryScenario) workloadError() error {
	for _, snapshot := range []WorkerSnapshot{s.sort.Snapshot(), s.hash.Snapshot()} {
		if err := workerSnapshotError(snapshot); err != nil {
			return err
		}
	}
	return nil
}

func (s *optimizedTotalMemoryScenario) Stop(ctx context.Context, _ *Runtime) error {
	err := s.closeHolders(ctx)
	if s.observer != nil {
		released, sampleErr := s.observer.TaggedSessions(ctx)
		s.runtimeEvidence = append(s.runtimeEvidence, Evidence{
			Metric: "tagged_sessions_after_release", Actual: float64(released),
			Available: sampleErr == nil,
			Details:   map[string]any{"error": errorText(sampleErr)},
		})
		if sampleErr == nil && released != 0 {
			err = errors.Join(err, fmt.Errorf("%d tagged sessions remained after total memory cleanup", released))
		}
	}
	return err
}

func (s *optimizedTotalMemoryScenario) closeHolders(ctx context.Context) error {
	var result error
	if s.sort != nil {
		result = errors.Join(result, s.sort.Stop(ctx))
	}
	if s.hash != nil {
		result = errors.Join(result, s.hash.Stop(ctx))
	}
	if s.plan != nil {
		result = errors.Join(result, s.plan.Close(ctx))
	}
	if s.cursor != nil {
		result = errors.Join(result, s.cursor.Close(ctx))
	}
	return result
}

func (*optimizedTotalMemoryScenario) Restore(context.Context, *Runtime) error { return nil }

func (s *optimizedTotalMemoryScenario) ExecutionSnapshot() WorkerSnapshot {
	var result WorkerSnapshot
	if s.sort != nil {
		result = combineWorkerSnapshots(result, s.sort.Snapshot())
	}
	if s.hash != nil {
		result = combineWorkerSnapshots(result, s.hash.Snapshot())
	}
	for _, holder := range []*memoryObjectHolder{s.plan, s.cursor} {
		if holder == nil {
			continue
		}
		snapshot := holder.Snapshot()
		result.Operations += snapshot.Operations
		result.Errors += snapshot.Errors
		result.FirstError = firstNonEmpty(result.FirstError, snapshot.FirstError)
	}
	return result
}

func (s *optimizedTotalMemoryScenario) RuntimeEvidence() []Evidence {
	return append([]Evidence(nil), s.runtimeEvidence...)
}

func verifyTotalMemory(name string, state totalMemoryVerification) Result {
	result := Result{Scenario: name, Outcome: OutcomeFailed, Evidence: []Evidence{
		{Metric: "sort_sessions", Target: float64(state.Lanes.Sort), Actual: float64(state.SortReady), Available: true},
		{Metric: "hash_sessions", Target: float64(state.Lanes.Hash), Actual: float64(state.HashReady), Available: true},
		{Metric: "plan_sessions", Target: float64(state.Lanes.Plan), Actual: float64(state.Plan.Sessions), Available: true},
		{Metric: "cursor_sessions", Target: float64(state.Lanes.Cursor), Actual: float64(state.Cursor.Sessions), Available: true},
		{Metric: "sort_operator_memory_kb", Actual: float64(state.SortCalibrationKB), Available: state.SortCalibrationKB > 0},
		{Metric: "hash_operator_memory_kb", Actual: float64(state.HashCalibrationKB), Available: state.HashCalibrationKB > 0},
		{Metric: "plan_objects", Target: float64(state.Plan.TargetObjects), Actual: float64(state.Plan.Objects), Available: true},
		{Metric: "cursor_objects", Target: float64(state.Cursor.TargetObjects), Actual: float64(state.Cursor.Objects), Available: true},
		{Metric: "tagged_sessions", Target: float64(state.Lanes.Total()), Actual: float64(state.TaggedSessions), Available: state.SessionEvidenceAvailable},
		{Metric: "dynamic_memory_delta_mb", Actual: state.DynamicDeltaMB, Available: state.NodeEvidenceAvailable},
		{Metric: "process_memory_delta_mb", Actual: state.ProcessDeltaMB, Available: state.NodeEvidenceAvailable},
		{Metric: "hottest_dynamic_memory_percent", Target: totalMemoryGuardPercent, Actual: state.HottestPercent, Available: state.NodeEvidenceAvailable},
	}}
	switch {
	case state.GuardTriggered:
		result.Message = "85% dynamic-memory safety guard was triggered"
	case state.WorkloadErrors > 0:
		result.Message = fmt.Sprintf("memory lane errors=%d first_error=%s", state.WorkloadErrors, state.FirstError)
	case state.SortReady != state.Lanes.Sort || state.HashReady != state.Lanes.Hash ||
		state.Plan.Sessions != state.Lanes.Plan || state.Cursor.Sessions != state.Lanes.Cursor:
		result.Message = "one or more memory lanes did not establish their exact session count"
	case state.SortCalibrationKB <= 0 || state.HashCalibrationKB <= 0:
		result.Message = "sort or hash memory operator was not calibrated"
	case state.Plan.Objects != state.Plan.TargetObjects || state.Cursor.Objects != state.Cursor.TargetObjects:
		result.Message = "plan or cursor lane did not allocate its exact object target"
	case !state.SessionEvidenceAvailable:
		result.Outcome = OutcomeDegraded
		result.Message = "tagged session memory evidence is unavailable"
	case state.TaggedSessions < int64(state.Lanes.Total()):
		result.Message = "not all memory pressure sessions remained connected"
	case !state.NodeEvidenceAvailable:
		result.Outcome = OutcomeDegraded
		result.Message = "node memory evidence is unavailable"
	case state.DynamicDeltaMB <= 0 && state.ProcessDeltaMB <= 0:
		result.Message = "node dynamic/process memory did not grow above baseline"
	default:
		result.Outcome = OutcomeSuccess
		result.Message = "all four memory lanes and positive node memory growth were observed below the safety guard"
	}
	return result
}

func nodeMemoryGrowth(before, after []NodeMemorySample) (dynamicMB, processMB float64, available bool) {
	byNode := make(map[string]NodeMemorySample, len(before))
	for _, sample := range before {
		byNode[sample.Node] = sample
	}
	for _, sample := range after {
		baseline, ok := byNode[sample.Node]
		if !ok {
			continue
		}
		available = true
		if delta := sample.DynamicUsedMB - baseline.DynamicUsedMB; delta > dynamicMB {
			dynamicMB = delta
		}
		if delta := sample.ProcessUsedMB - baseline.ProcessUsedMB; delta > processMB {
			processMB = delta
		}
	}
	return dynamicMB, processMB, available
}

type memoryRetentionVerification struct {
	Sessions, TaggedSessions          int
	Plan, Cursor                      MemoryHolderSnapshot
	BaselineBytes, AllocatedBytes     int64
	RetainedBytes                     int64
	OperationsBefore, OperationsAfter int64
	EvidenceAvailable                 bool
}

type optimizedMemoryRetentionScenario struct {
	name             string
	sessions         int
	observer         memoryObserver
	plan             *memoryObjectHolder
	cursor           *memoryObjectHolder
	baseline         SessionMemorySample
	allocated        SessionMemorySample
	retained         SessionMemorySample
	operationsBefore int64
	operationsAfter  int64
	runtimeEvidence  []Evidence
}

func newOptimizedMemoryRetentionScenario(name string) *optimizedMemoryRetentionScenario {
	return &optimizedMemoryRetentionScenario{name: name}
}

func (*optimizedMemoryRetentionScenario) Code() ScenarioCode { return 208 }
func (s *optimizedMemoryRetentionScenario) Name() string     { return s.name }
func (*optimizedMemoryRetentionScenario) Strategy() string {
	return "owned_session_allocate_quiet_retain_release"
}
func (*optimizedMemoryRetentionScenario) OwnsWorkloadDuration() bool { return true }
func (*optimizedMemoryRetentionScenario) FastExitOnInterrupt() bool  { return true }

func (s *optimizedMemoryRetentionScenario) Prepare(ctx context.Context, rt *Runtime) error {
	if rt == nil || rt.Database == nil {
		return sql.ErrConnDone
	}
	s.sessions = rt.Config.MemoryResources.RetentionSessions
	if s.sessions < 2 {
		return fmt.Errorf("memory retention requires at least two sessions")
	}
	var err error
	if s.observer == nil {
		s.observer, err = newDatabaseMemoryObserver(rt.Database, rt.Config.Data.Schema, rt.RunID)
		if err != nil {
			return err
		}
	}
	planSessions := (s.sessions + 1) / 2
	cursorSessions := s.sessions - planSessions
	s.plan = newPlanMemoryHolder(
		s.Name()+"_plan", rt.RunID, rt.Config.Data.Schema,
		planSessions, rt.Config.MemoryResources.RetentionPlansPerSession,
	)
	s.cursor = newCursorMemoryHolder(
		s.Name()+"_cursor", rt.RunID, rt.Config.Data.Schema,
		cursorSessions, rt.Config.MemoryResources.RetentionCursorsPerSession,
	)
	if err := s.plan.Prepare(ctx, rt); err != nil {
		return err
	}
	if err := s.cursor.Prepare(ctx, rt); err != nil {
		if ctx.Err() == nil {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), fixedWorkerStopTimeout(rt))
			_ = s.plan.Close(cleanupCtx)
			cancel()
		}
		return err
	}
	s.baseline = s.sampleSession(ctx, rt, "baseline")
	return nil
}

func (s *optimizedMemoryRetentionScenario) Ramp(ctx context.Context, rt *Runtime) error {
	if err := s.plan.Allocate(ctx); err != nil {
		return err
	}
	if err := s.cursor.Allocate(ctx); err != nil {
		return err
	}
	s.allocated = s.sampleSession(ctx, rt, "allocated")
	s.operationsBefore = s.operations()
	return nil
}

func (s *optimizedMemoryRetentionScenario) Hold(ctx context.Context, rt *Runtime) error {
	if err := waitContext(ctx, rt.Config.Run.Duration); err != nil {
		return err
	}
	s.operationsAfter = s.operations()
	s.retained = s.sampleSession(ctx, rt, "retained")
	return nil
}

func (s *optimizedMemoryRetentionScenario) Verify(ctx context.Context, rt *Runtime) (Result, error) {
	if !s.retained.Available {
		s.retained = s.sampleSession(ctx, rt, "verify")
	}
	state := memoryRetentionVerification{
		Sessions: s.sessions, TaggedSessions: int(s.retained.Sessions),
		Plan: s.plan.Snapshot(), Cursor: s.cursor.Snapshot(),
		BaselineBytes: s.baseline.Bytes, AllocatedBytes: s.allocated.Bytes,
		RetainedBytes:    s.retained.Bytes,
		OperationsBefore: s.operationsBefore, OperationsAfter: s.operationsAfter,
		EvidenceAvailable: s.baseline.Available && s.allocated.Available && s.retained.Available,
	}
	return verifyMemoryRetention(s.Name(), state), nil
}

func (s *optimizedMemoryRetentionScenario) sampleSession(ctx context.Context, rt *Runtime, phase string) SessionMemorySample {
	sample, err := s.observer.Sessions(ctx)
	if err == nil {
		return sample
	}
	runtimeWarn(rt, PrecheckWarning{
		ScenarioCode: s.Code(), Scenario: s.Name(), Check: "session_memory_" + phase,
		Object: "retained_sessions", Actual: err.Error(), Expected: "readable_session_memory",
		Impact: "retention_cannot_be_confirmed",
	})
	return SessionMemorySample{}
}

func (s *optimizedMemoryRetentionScenario) operations() int64 {
	var total int64
	if s.plan != nil {
		total += s.plan.Snapshot().Operations
	}
	if s.cursor != nil {
		total += s.cursor.Snapshot().Operations
	}
	return total
}

func (s *optimizedMemoryRetentionScenario) Stop(ctx context.Context, _ *Runtime) error {
	var result error
	if s.plan != nil {
		result = errors.Join(result, s.plan.Close(ctx))
	}
	if s.cursor != nil {
		result = errors.Join(result, s.cursor.Close(ctx))
	}
	if s.observer != nil {
		released, sampleErr := s.observer.TaggedSessions(ctx)
		s.runtimeEvidence = append(s.runtimeEvidence, Evidence{
			Metric: "tagged_sessions_after_release", Actual: float64(released),
			Available: sampleErr == nil,
			Details:   map[string]any{"error": errorText(sampleErr)},
		})
		if sampleErr == nil && released != 0 {
			result = errors.Join(result, fmt.Errorf("%d tagged sessions remained after retention cleanup", released))
		}
	}
	return result
}

func (*optimizedMemoryRetentionScenario) Restore(context.Context, *Runtime) error { return nil }

func (s *optimizedMemoryRetentionScenario) ExecutionSnapshot() WorkerSnapshot {
	var result WorkerSnapshot
	for _, holder := range []*memoryObjectHolder{s.plan, s.cursor} {
		if holder == nil {
			continue
		}
		snapshot := holder.Snapshot()
		result.Operations += snapshot.Operations
		result.Errors += snapshot.Errors
		result.FirstError = firstNonEmpty(result.FirstError, snapshot.FirstError)
	}
	return result
}

func (s *optimizedMemoryRetentionScenario) RuntimeEvidence() []Evidence {
	return append([]Evidence(nil), s.runtimeEvidence...)
}

func verifyMemoryRetention(name string, state memoryRetentionVerification) Result {
	retainedPercent, percentAvailable := retainedMemoryPercent(
		state.BaselineBytes, state.AllocatedBytes, state.RetainedBytes,
	)
	result := Result{Scenario: name, Outcome: OutcomeFailed, Evidence: []Evidence{
		{Metric: "plan_objects", Target: float64(state.Plan.TargetObjects), Actual: float64(state.Plan.Objects), Available: true},
		{Metric: "cursor_objects", Target: float64(state.Cursor.TargetObjects), Actual: float64(state.Cursor.Objects), Available: true},
		{Metric: "tagged_sessions", Target: float64(state.Sessions), Actual: float64(state.TaggedSessions), Available: state.EvidenceAvailable},
		{Metric: "allocated_session_memory_bytes", Actual: float64(state.AllocatedBytes - state.BaselineBytes), Available: state.EvidenceAvailable},
		{Metric: "retained_session_memory_percent", Target: 80, Actual: retainedPercent, Available: state.EvidenceAvailable && percentAvailable},
		{Metric: "quiet_phase_operations", Target: 0, Actual: float64(state.OperationsAfter - state.OperationsBefore), Available: true},
	}}
	switch {
	case state.Plan.Errors > 0 || state.Cursor.Errors > 0:
		result.Message = "plan or cursor holder reported allocation errors"
	case state.Plan.Objects != state.Plan.TargetObjects || state.Cursor.Objects != state.Cursor.TargetObjects:
		result.Message = "plan or cursor holder did not allocate its exact target"
	case state.OperationsAfter != state.OperationsBefore:
		result.Message = "allocation operations continued during the quiet retention window"
	case !state.EvidenceAvailable:
		result.Outcome = OutcomeDegraded
		result.Message = "run-owned session memory evidence is unavailable"
	case state.TaggedSessions < state.Sessions:
		result.Message = "not all retained sessions remained connected"
	case !percentAvailable:
		result.Message = "session memory did not grow during allocation"
	case retainedPercent < 80:
		result.Message = fmt.Sprintf("only %.2f%% of allocated session-memory growth remained", retainedPercent)
	default:
		result.Outcome = OutcomeSuccess
		result.Message = fmt.Sprintf("quiet owned sessions retained %.2f%% of their attributable memory growth", retainedPercent)
	}
	return result
}

func combineWorkerSnapshots(left, right WorkerSnapshot) WorkerSnapshot {
	left.Target += right.Target
	left.Active += right.Active
	left.Started += right.Started
	left.PeakActive += right.PeakActive
	left.Operations += right.Operations
	left.Errors += right.Errors
	left.TotalLatency += right.TotalLatency
	left.FirstError = firstNonEmpty(left.FirstError, right.FirstError)
	return left
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
