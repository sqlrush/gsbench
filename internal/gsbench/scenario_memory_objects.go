package gsbench

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

type memoryObjectGrowthScenario struct {
	code     ScenarioCode
	name     string
	holder   *memoryObjectHolder
	observer memoryObserver

	baselineSession SessionMemorySample
	afterSession    SessionMemorySample
	afterPlan       PlanCacheSample
	quietOperations int64
	runtimeEvidence []Evidence
}

func newPlanCacheGrowthScenario(name string) *memoryObjectGrowthScenario {
	return &memoryObjectGrowthScenario{code: 204, name: name}
}

func newSessionContextGrowthScenario(name string) *memoryObjectGrowthScenario {
	return &memoryObjectGrowthScenario{code: 205, name: name}
}

func (s *memoryObjectGrowthScenario) Code() ScenarioCode { return s.code }
func (s *memoryObjectGrowthScenario) Name() string       { return s.name }
func (s *memoryObjectGrowthScenario) Strategy() string {
	if s.code == 204 {
		return "session_local_prepared_plan_growth"
	}
	return "transaction_cursor_session_context_growth"
}
func (*memoryObjectGrowthScenario) OwnsWorkloadDuration() bool { return true }
func (*memoryObjectGrowthScenario) FastExitOnInterrupt() bool  { return true }

func (s *memoryObjectGrowthScenario) Prepare(ctx context.Context, rt *Runtime) error {
	if rt == nil || rt.Database == nil {
		return sql.ErrConnDone
	}
	var err error
	if s.observer == nil {
		s.observer, err = newDatabaseMemoryObserver(
			rt.Database, rt.Config.Data.Schema, rt.RunID,
		)
		if err != nil {
			return err
		}
	}
	switch s.code {
	case 204:
		s.holder = newPlanMemoryHolder(
			s.Name(), rt.RunID, rt.Config.Data.Schema,
			rt.Config.MemoryResources.PlanSessions,
			rt.Config.MemoryResources.PlansPerSession,
		)
	case 205:
		s.holder = newCursorMemoryHolder(
			s.Name(), rt.RunID, rt.Config.Data.Schema,
			rt.Config.MemoryResources.CursorSessions,
			rt.Config.MemoryResources.CursorsPerSession,
		)
	default:
		return fmt.Errorf("scenario %d is not a memory object growth scenario", s.code)
	}
	if err := s.holder.Prepare(ctx, rt); err != nil {
		return err
	}
	s.baselineSession = s.sampleSession(ctx, rt, "baseline")
	return nil
}

func (s *memoryObjectGrowthScenario) Ramp(ctx context.Context, rt *Runtime) error {
	if s.holder == nil {
		return fmt.Errorf("memory object holder is unavailable")
	}
	if err := s.holder.Allocate(ctx); err != nil {
		return err
	}
	s.quietOperations = s.holder.Snapshot().Operations
	s.afterSession = s.sampleSession(ctx, rt, "allocated")
	if s.code == 204 {
		s.afterPlan = s.samplePlan(ctx, rt, "allocated")
	}
	return nil
}

func (s *memoryObjectGrowthScenario) Hold(ctx context.Context, rt *Runtime) error {
	if s.holder == nil {
		return fmt.Errorf("memory object holder is unavailable")
	}
	if err := waitContext(ctx, rt.Config.Run.Duration); err != nil {
		return err
	}
	if got := s.holder.Snapshot().Operations; got != s.quietOperations {
		return fmt.Errorf("memory object allocation continued during hold: before=%d after=%d", s.quietOperations, got)
	}
	return nil
}

func (s *memoryObjectGrowthScenario) Verify(ctx context.Context, rt *Runtime) (Result, error) {
	if s.holder == nil {
		return Result{}, fmt.Errorf("memory object holder is unavailable")
	}
	s.afterSession = s.sampleSession(ctx, rt, "verify")
	if s.code == 204 {
		s.afterPlan = s.samplePlan(ctx, rt, "verify")
	}
	return verifyMemoryObjectGrowth(
		s.code, s.Name(), s.holder.Snapshot(),
		s.baselineSession, s.afterSession, s.afterPlan,
	), nil
}

func (s *memoryObjectGrowthScenario) Stop(ctx context.Context, rt *Runtime) error {
	if s.holder == nil {
		return nil
	}
	err := s.holder.Close(ctx)
	if s.observer != nil {
		released, sampleErr := s.observer.TaggedSessions(ctx)
		s.runtimeEvidence = append(s.runtimeEvidence, Evidence{
			Metric: "tagged_sessions_after_release", Actual: float64(released),
			Available: sampleErr == nil,
			Details:   map[string]any{"error": errorText(sampleErr)},
		})
		if sampleErr == nil && released != 0 {
			err = errors.Join(err, fmt.Errorf("%d tagged sessions remained after memory object cleanup", released))
		}
	}
	return err
}

func (*memoryObjectGrowthScenario) Restore(context.Context, *Runtime) error { return nil }

func (s *memoryObjectGrowthScenario) ExecutionSnapshot() WorkerSnapshot {
	if s.holder == nil {
		return WorkerSnapshot{}
	}
	snapshot := s.holder.Snapshot()
	return WorkerSnapshot{
		Operations: snapshot.Operations,
		Errors:     snapshot.Errors, FirstError: snapshot.FirstError,
	}
}

func (s *memoryObjectGrowthScenario) RuntimeEvidence() []Evidence {
	return append([]Evidence(nil), s.runtimeEvidence...)
}

func (s *memoryObjectGrowthScenario) sampleSession(
	ctx context.Context,
	rt *Runtime,
	phase string,
) SessionMemorySample {
	sample, err := s.observer.Sessions(ctx)
	if err == nil {
		return sample
	}
	runtimeWarn(rt, PrecheckWarning{
		ScenarioCode: s.Code(), Scenario: s.Name(),
		Check: "session_memory_" + phase, Object: "run_owned_sessions",
		Actual: err.Error(), Expected: "readable_session_memory",
		Impact: "direct_memory_growth_cannot_be_confirmed",
	})
	return SessionMemorySample{}
}

func (s *memoryObjectGrowthScenario) samplePlan(
	ctx context.Context,
	rt *Runtime,
	phase string,
) PlanCacheSample {
	sample, err := s.observer.PlanCache(ctx)
	if err == nil {
		return sample
	}
	runtimeWarn(rt, PrecheckWarning{
		ScenarioCode: s.Code(), Scenario: s.Name(),
		Check: "plan_cache_" + phase, Object: "run_owned_prepared_plans",
		Actual: err.Error(), Expected: "readable_plan_cache",
		Impact: "plan_cache_view_evidence_will_be_unavailable",
	})
	return PlanCacheSample{}
}

func verifyMemoryObjectGrowth(
	code ScenarioCode,
	name string,
	snapshot MemoryHolderSnapshot,
	baseline, after SessionMemorySample,
	plan PlanCacheSample,
) Result {
	delta := memoryDelta(baseline.MemoryTotals, after.MemoryTotals)
	result := Result{Scenario: name, Outcome: OutcomeFailed, Evidence: []Evidence{
		{Metric: "memory_objects", Target: float64(snapshot.TargetObjects), Actual: float64(snapshot.Objects), Available: true},
		{Metric: "holder_sessions", Target: float64(snapshot.Sessions), Actual: float64(after.Sessions), Available: after.Available},
		{Metric: "session_memory_bytes", Actual: float64(delta.Bytes), Available: baseline.Available && after.Available},
		{Metric: "session_memory_contexts", Actual: float64(delta.Objects), Available: baseline.Available && after.Available},
		{Metric: "plan_cache_objects", Actual: float64(plan.Objects), Available: plan.Available},
		{Metric: "plan_cache_bytes", Actual: float64(plan.Bytes), Available: plan.Available},
		{Metric: "operations", Actual: float64(snapshot.Operations), Available: true},
	}}
	switch {
	case snapshot.Errors > 0:
		result.Message = fmt.Sprintf("memory object allocation errors=%d first_error=%s", snapshot.Errors, snapshot.FirstError)
	case snapshot.Objects != snapshot.TargetObjects || snapshot.Operations != snapshot.TargetObjects:
		result.Message = fmt.Sprintf("allocated %d of %d required memory objects", snapshot.Objects, snapshot.TargetObjects)
	case !baseline.Available || !after.Available:
		result.Outcome = OutcomeDegraded
		result.Message = "run-owned session memory evidence is unavailable"
	case after.Sessions < int64(snapshot.Sessions):
		result.Message = fmt.Sprintf("only %d of %d holder sessions remained", after.Sessions, snapshot.Sessions)
	case delta.Bytes <= 0:
		result.Message = "run-owned session memory did not grow above baseline"
	default:
		result.Outcome = OutcomeSuccess
		if code == 204 {
			result.Message = "exact prepared-plan allocation and run-owned session memory growth observed"
		} else {
			result.Message = "exact cursor allocation and run-owned session memory growth observed"
		}
	}
	return result
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
