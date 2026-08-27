package gsbench

import "testing"

func TestVerifyPlanGrowthRequiresExactObjectsAndSessionMemory(t *testing.T) {
	snapshot := MemoryHolderSnapshot{
		Sessions: 2, TargetObjects: 16, Objects: 16, Operations: 16,
	}
	baseline := SessionMemorySample{MemoryTotals: MemoryTotals{Bytes: 1000, Objects: 10}, Available: true}
	after := SessionMemorySample{MemoryTotals: MemoryTotals{Bytes: 9000, Objects: 30}, Sessions: 2, Available: true}
	plan := PlanCacheSample{MemoryTotals: MemoryTotals{Bytes: 4096, Objects: 16}, Available: true}

	result := verifyMemoryObjectGrowth(204, "memory_plancache_growth", snapshot, baseline, after, plan)
	if result.Outcome != OutcomeSuccess {
		t.Fatalf("verified plan growth=%+v", result)
	}

	snapshot.Objects--
	result = verifyMemoryObjectGrowth(204, "memory_plancache_growth", snapshot, baseline, after, plan)
	if result.Outcome == OutcomeSuccess {
		t.Fatalf("plan growth succeeded with an inexact object count: %+v", result)
	}
}

func TestVerifyCursorGrowthRequiresTaggedSessionMemoryDelta(t *testing.T) {
	snapshot := MemoryHolderSnapshot{
		Sessions: 3, TargetObjects: 21, Objects: 21, Operations: 21,
	}
	baseline := SessionMemorySample{MemoryTotals: MemoryTotals{Bytes: 5000}, Available: true}
	after := SessionMemorySample{MemoryTotals: MemoryTotals{Bytes: 5000}, Sessions: 3, Available: true}

	result := verifyMemoryObjectGrowth(205, "memory_session_context_growth", snapshot, baseline, after, PlanCacheSample{})
	if result.Outcome == OutcomeSuccess {
		t.Fatalf("cursor growth succeeded without a session-memory delta: %+v", result)
	}

	after.Bytes++
	result = verifyMemoryObjectGrowth(205, "memory_session_context_growth", snapshot, baseline, after, PlanCacheSample{})
	if result.Outcome != OutcomeSuccess {
		t.Fatalf("verified cursor growth=%+v", result)
	}
}

func TestOptimizedMemoryScenariosOwnDurationAndFastInterrupt(t *testing.T) {
	for _, scenario := range []interface {
		workloadDurationOwner
		fastInterruptExiter
	}{
		newMemoryChurnScenario("memory_sharedbuffer_churn"),
		newPlanCacheGrowthScenario("memory_plancache_growth"),
		newSessionContextGrowthScenario("memory_session_context_growth"),
		newOptimizedTotalMemoryScenario("memory_total_pressure"),
		newOptimizedMemoryRetentionScenario("memory_retention"),
	} {
		if !scenario.OwnsWorkloadDuration() || !scenario.FastExitOnInterrupt() {
			t.Fatalf("scenario does not own duration and fast interrupt: %#v", scenario)
		}
	}
}
