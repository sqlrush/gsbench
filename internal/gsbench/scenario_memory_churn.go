package gsbench

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type memoryChurnScenario struct {
	name            string
	workers         int
	statements      []string
	observer        memoryObserver
	baseline        BufferIOSample
	after           BufferIOSample
	plansOK         bool
	workload        *sqlWorkload
	run             *fixedWorkerRun
	start           chan struct{}
	sequence        atomic.Uint64
	observedReads   atomic.Int64
	observedHits    atomic.Int64
	setupMu         sync.Mutex
	setup           map[int]bool
	runtimeEvidence []Evidence
}

func newMemoryChurnScenario(name string) *memoryChurnScenario {
	return &memoryChurnScenario{name: name}
}

func (*memoryChurnScenario) Code() ScenarioCode { return 203 }
func (s *memoryChurnScenario) Name() string     { return s.name }
func (*memoryChurnScenario) Strategy() string {
	return "shared_buffer_rotating_payload_scans"
}
func (*memoryChurnScenario) OwnsWorkloadDuration() bool { return true }
func (*memoryChurnScenario) FastExitOnInterrupt() bool  { return true }

func (s *memoryChurnScenario) Prepare(ctx context.Context, rt *Runtime) error {
	if rt == nil || rt.Database == nil {
		return sql.ErrConnDone
	}
	s.workers = rt.Config.MemoryResources.ChurnWorkers
	if s.workers <= 0 {
		return fmt.Errorf("shared buffer churn workers must be positive")
	}
	statements, err := memoryChurnStatements(rt.Config.Data.Schema)
	if err != nil {
		return err
	}
	s.statements = statements
	if s.observer == nil {
		s.observer, err = newDatabaseMemoryObserver(
			rt.Database, rt.Config.Data.Schema, rt.RunID,
		)
		if err != nil {
			return err
		}
	}
	s.baseline, err = s.observer.BufferIO(ctx)
	if err != nil {
		return fmt.Errorf("sample shared buffer baseline: %w", err)
	}
	s.plansOK = true
	for _, statement := range s.statements {
		rows, queryErr := rt.Database.Query(ctx, "EXPLAIN "+statement)
		if queryErr != nil {
			return fmt.Errorf("explain shared buffer scan: %w", queryErr)
		}
		plan, scanErr := scanExplainRows(rows.Rows)
		closeErr := rows.Close()
		if scanErr != nil || closeErr != nil {
			return fmt.Errorf("read shared buffer scan plan: %w", errors.Join(scanErr, closeErr))
		}
		if !memoryChurnPlanIsSequential(plan) {
			s.plansOK = false
		}
	}
	s.start = make(chan struct{})
	s.setup = make(map[int]bool, s.workers)
	s.workload = newSQLWorkloadWithoutOperationTimeoutWithStartGate(
		ctx, rt, s.Name(), s.workers, s.operation(), s.start,
	)
	if err := s.workload.PrepareSessions(ctx, s.workers); err != nil {
		return err
	}
	s.run = newMemoryChurnRun(
		rt.Config.Run.Duration, s.start, s.workers, s.workload,
	)
	return nil
}

func newMemoryChurnRun(
	duration time.Duration,
	start chan struct{},
	workers int,
	workload fixedWorkerWorkload,
) *fixedWorkerRun {
	return newFixedWorkerRun(duration, start, fixedWorkerLane{
		Name: "churn", Workers: workers, Workload: workload,
	})
}

func (s *memoryChurnScenario) operation() SQLWorkerOp {
	return func(ctx context.Context, conn *sql.Conn, workerID int) error {
		if conn == nil {
			return sql.ErrConnDone
		}
		s.setupMu.Lock()
		configured := s.setup[workerID]
		if !configured {
			s.setup[workerID] = true
		}
		s.setupMu.Unlock()
		if !configured {
			for _, statement := range memoryChurnSessionSettings() {
				if _, err := conn.ExecContext(ctx, statement); err != nil {
					return err
				}
			}
		}
		sequence := s.sequence.Add(1) - 1
		index := (int(sequence) + workerID) % len(s.statements)
		rows, err := conn.QueryContext(
			ctx, memoryChurnExecutionSQL(s.statements[index]),
		)
		if err != nil {
			return err
		}
		defer rows.Close()
		plan, err := scanExplainRows(rows)
		if err != nil {
			return err
		}
		reads, hits, ok := parseExplainSharedBuffers(plan)
		if !ok {
			return fmt.Errorf("shared buffer scan returned no statement-local buffer evidence")
		}
		s.observedReads.Add(reads)
		s.observedHits.Add(hits)
		return nil
	}
}

func memoryChurnSessionSettings() []string {
	return []string{
		"SET enable_indexscan=off",
		"SET enable_bitmapscan=off",
		"SET enable_seqscan=on",
		"SET query_dop=1",
	}
}

func (s *memoryChurnScenario) Ramp(ctx context.Context, _ *Runtime) error {
	if s.run == nil {
		return fmt.Errorf("shared buffer churn workload is unavailable")
	}
	return s.run.Ramp(ctx)
}

func (s *memoryChurnScenario) Hold(ctx context.Context, rt *Runtime) error {
	if s.run == nil {
		return fmt.Errorf("shared buffer churn workload is unavailable")
	}
	return s.run.Hold(ctx, fixedWorkerStopTimeout(rt))
}

func (s *memoryChurnScenario) Verify(ctx context.Context, _ *Runtime) (Result, error) {
	if s.observer == nil || s.run == nil {
		return Result{}, fmt.Errorf("shared buffer churn evidence is unavailable")
	}
	after, err := s.observer.BufferIO(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("sample shared buffer result: %w", err)
	}
	s.after = after
	s.after.Reads = s.baseline.Reads + s.observedReads.Load()
	s.after.Hits = s.baseline.Hits + s.observedHits.Load()
	return verifyMemoryChurn(
		s.Name(), s.workers, s.run.Snapshot(),
		s.baseline, s.after, s.plansOK,
	), nil
}

func memoryChurnExecutionSQL(statement string) string {
	return "EXPLAIN (ANALYZE, BUFFERS) " + statement
}

func parseExplainSharedBuffers(plan string) (reads, hits int64, ok bool) {
	for _, line := range strings.Split(plan, "\n") {
		normalized := strings.ToLower(line)
		bufferIndex := strings.Index(normalized, "buffers:")
		if bufferIndex < 0 {
			continue
		}
		fields := strings.Fields(normalized[bufferIndex+len("buffers:"):])
		shared := false
		found := false
		for _, field := range fields {
			field = strings.Trim(field, "(),")
			if field == "shared" {
				shared = true
				continue
			}
			if !shared {
				continue
			}
			parts := strings.SplitN(field, "=", 2)
			if len(parts) != 2 {
				if found {
					break
				}
				continue
			}
			value, err := strconv.ParseInt(strings.Trim(parts[1], "(),"), 10, 64)
			if err != nil {
				return 0, 0, false
			}
			switch parts[0] {
			case "read":
				reads = value
				found = true
			case "hit":
				hits = value
				found = true
			default:
				if found {
					return reads, hits, true
				}
			}
		}
		if found {
			return reads, hits, true
		}
	}
	return 0, 0, false
}

func (s *memoryChurnScenario) ExecutionSnapshot() WorkerSnapshot {
	if s.run == nil {
		return WorkerSnapshot{}
	}
	return s.run.Snapshot()
}

func (s *memoryChurnScenario) Stop(ctx context.Context, _ *Runtime) error {
	if s.run == nil {
		return nil
	}
	err := s.run.Stop(ctx)
	if s.observer != nil {
		remaining, sampleErr := s.observer.TaggedSessions(ctx)
		s.runtimeEvidence = append(s.runtimeEvidence, Evidence{
			Metric: "tagged_sessions_after_release", Actual: float64(remaining),
			Available: sampleErr == nil,
			Details:   map[string]any{"error": errorText(sampleErr)},
		})
		if sampleErr == nil && remaining != 0 {
			err = errors.Join(err, fmt.Errorf("%d tagged sessions remained after shared buffer churn cleanup", remaining))
		}
	}
	return err
}

func (*memoryChurnScenario) Restore(context.Context, *Runtime) error { return nil }

func (s *memoryChurnScenario) RuntimeEvidence() []Evidence {
	return append([]Evidence(nil), s.runtimeEvidence...)
}

func memoryChurnStatements(schema string) ([]string, error) {
	quoted, ok := quoteDatasetSchema(schema)
	if !ok {
		return nil, fmt.Errorf("unsafe shared buffer churn schema %q", schema)
	}
	return []string{
		"SELECT sum(amount),sum(quantity),sum(length(payload)) FROM " + quoted + ".fact_sales",
		"SELECT sum(sort_key),sum(group_id),sum(length(payload)) FROM " + quoted + ".sort_data",
		"SELECT sum(lookup_key),sum(skew_key),sum(length(payload)) FROM " + quoted + ".plan_data",
	}, nil
}

func memoryChurnPlanIsSequential(plan string) bool {
	normalized := strings.ToLower(plan)
	return strings.Contains(normalized, "seq scan") ||
		strings.Contains(normalized, "cstore scan")
}

func verifyMemoryChurn(
	name string,
	workers int,
	snapshot WorkerSnapshot,
	baseline, after BufferIOSample,
	plansOK bool,
) Result {
	reads := after.Reads - baseline.Reads
	hits := after.Hits - baseline.Hits
	if reads < 0 {
		reads = 0
	}
	if hits < 0 {
		hits = 0
	}
	result := Result{Scenario: name, Outcome: OutcomeFailed, Evidence: []Evidence{
		{Metric: "working_set_bytes", Target: float64(after.SharedBufferBytes), Actual: float64(after.TableBytes), Available: after.Available},
		{Metric: "shared_buffer_reads", Actual: float64(reads), Available: after.Available},
		{Metric: "shared_buffer_hits", Actual: float64(hits), Available: after.Available},
		{Metric: "sequential_scan_plans", Target: 3, Actual: boolFloat(plansOK) * 3, Available: true},
		{Metric: "churn_workers", Target: float64(workers), Actual: float64(snapshot.PeakActive), Available: true},
		{Metric: "operations", Actual: float64(snapshot.Operations), Available: true},
	}}
	switch {
	case !baseline.Available || !after.Available:
		result.Outcome = OutcomeDegraded
		result.Message = "shared buffer I/O evidence is unavailable"
	case after.TableBytes <= after.SharedBufferBytes:
		result.Message = "benchmark working set does not exceed shared_buffers; enlarge gsbench init --size"
	case !plansOK:
		result.Message = "one or more churn statements did not use a sequential scan"
	case snapshot.Errors > 0:
		result.Message = workerSnapshotError(snapshot).Error()
	case snapshot.PeakActive < workers:
		result.Message = fmt.Sprintf("only %d of %d churn workers became active", snapshot.PeakActive, workers)
	case snapshot.Operations <= 0:
		result.Message = "shared buffer churn completed no full scan operation"
	case reads <= 0:
		result.Message = "shared buffer churn observed no physical benchmark-table reads"
	default:
		result.Outcome = OutcomeSuccess
		result.Message = "rotating sequential scans exceeded shared_buffers and produced physical buffer reads"
	}
	return result
}

func boolFloat(value bool) float64 {
	if value {
		return 1
	}
	return 0
}
