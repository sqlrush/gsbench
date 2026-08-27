package gsbench

import "testing"

func TestDistributeMemoryLanesKeepsEveryLaneAndAssignsRemainderInOrder(t *testing.T) {
	for _, test := range []struct {
		total int
		want  memoryLaneAllocation
	}{
		{4, memoryLaneAllocation{Sort: 1, Hash: 1, Plan: 1, Cursor: 1}},
		{6, memoryLaneAllocation{Sort: 2, Hash: 2, Plan: 1, Cursor: 1}},
		{9, memoryLaneAllocation{Sort: 3, Hash: 2, Plan: 2, Cursor: 2}},
	} {
		got, err := distributeMemoryLanes(test.total)
		if err != nil || got != test.want {
			t.Fatalf("total=%d got=%+v want=%+v err=%v", test.total, got, test.want, err)
		}
	}
	if _, err := distributeMemoryLanes(3); err == nil {
		t.Fatal("fewer than four total-memory sessions was accepted")
	}
}

func TestNodeMemoryGrowthMatchesNodesWithoutSummingPercentages(t *testing.T) {
	baseline := []NodeMemorySample{
		{Node: "dn1", ProcessUsedMB: 100, DynamicUsedMB: 50},
		{Node: "dn2", ProcessUsedMB: 200, DynamicUsedMB: 80},
	}
	after := []NodeMemorySample{
		{Node: "dn2", ProcessUsedMB: 230, DynamicUsedMB: 100},
		{Node: "dn1", ProcessUsedMB: 110, DynamicUsedMB: 55},
	}
	dynamic, process, available := nodeMemoryGrowth(baseline, after)
	if !available || dynamic != 20 || process != 30 {
		t.Fatalf("dynamic=%v process=%v available=%v", dynamic, process, available)
	}
}

func TestVerifyTotalMemoryRequiresAllFourLanesAndNodeGrowth(t *testing.T) {
	state := totalMemoryVerification{
		Lanes:     memoryLaneAllocation{Sort: 1, Hash: 1, Plan: 1, Cursor: 1},
		SortReady: 1, HashReady: 1,
		SortCalibrationKB: 48 * 1024, HashCalibrationKB: 48 * 1024,
		Plan:           MemoryHolderSnapshot{Sessions: 1, TargetObjects: 4, Objects: 4, Operations: 4},
		Cursor:         MemoryHolderSnapshot{Sessions: 1, TargetObjects: 4, Objects: 4, Operations: 4},
		TaggedSessions: 4, SessionEvidenceAvailable: true,
		DynamicDeltaMB: 96, ProcessDeltaMB: 100, NodeEvidenceAvailable: true,
	}
	result := verifyTotalMemory("memory_total_pressure", state)
	if result.Outcome != OutcomeSuccess {
		t.Fatalf("verified total memory=%+v", result)
	}
	state.DynamicDeltaMB = 0
	state.ProcessDeltaMB = 0
	result = verifyTotalMemory("memory_total_pressure", state)
	if result.Outcome == OutcomeSuccess {
		t.Fatalf("total memory succeeded without node growth: %+v", result)
	}
}

func TestVerifyMemoryRetentionRequiresQuietEightyPercentRetention(t *testing.T) {
	state := memoryRetentionVerification{
		Sessions: 2, TaggedSessions: 2,
		Plan:          MemoryHolderSnapshot{Sessions: 1, TargetObjects: 8, Objects: 8, Operations: 8},
		Cursor:        MemoryHolderSnapshot{Sessions: 1, TargetObjects: 8, Objects: 8, Operations: 8},
		BaselineBytes: 1000, AllocatedBytes: 11000, RetainedBytes: 9500,
		OperationsBefore: 16, OperationsAfter: 16,
		EvidenceAvailable: true,
	}
	result := verifyMemoryRetention("memory_retention", state)
	if result.Outcome != OutcomeSuccess {
		t.Fatalf("verified retention=%+v", result)
	}
	state.RetainedBytes = 8500
	result = verifyMemoryRetention("memory_retention", state)
	if result.Outcome == OutcomeSuccess {
		t.Fatalf("retention below 80%% succeeded: %+v", result)
	}
	state.RetainedBytes = 9500
	state.OperationsAfter++
	result = verifyMemoryRetention("memory_retention", state)
	if result.Outcome == OutcomeSuccess {
		t.Fatalf("non-quiet retention succeeded: %+v", result)
	}
}
