package gsbench

import (
	"strings"
	"testing"
)

func TestSessionMemoryQueryMatchesThreadPoolSessionID(t *testing.T) {
	query := sessionMemoryQuery(
		"pg_catalog.gs_session_memory_detail",
		"a.application_name LIKE $1",
	)
	for _, fragment := range []string{
		"m.sessid=t.sessionid",
		"right(m.sessid,length(t.sessionid)+1)='.'||t.sessionid",
		"right(m.sessid,length(t.pid)+1)='.'||t.pid",
	} {
		if !strings.Contains(query, fragment) {
			t.Fatalf("session memory query lacks %q: %s", fragment, query)
		}
	}
}

func TestBufferIOCounterQueryClearsCachedStatisticsSnapshot(t *testing.T) {
	query := bufferIOCounterQuery()
	if !strings.Contains(query, "pg_stat_clear_snapshot()") {
		t.Fatalf("buffer I/O query can reuse a stale statistics snapshot: %s", query)
	}
	if !strings.Contains(query, "pg_statio_user_tables") {
		t.Fatalf("buffer I/O query lost table attribution: %s", query)
	}
}

func TestMemoryGuardUsesHottestNodeWithoutSummingPercentages(t *testing.T) {
	samples := []NodeMemorySample{
		{Node: "dn_1", MaxDynamicMB: 1000, DynamicUsedMB: 400},
		{Node: "dn_2", MaxDynamicMB: 2000, DynamicUsedMB: 1700},
	}
	exceeded, node, percent := memoryGuardExceeded(samples, 85)
	if !exceeded || node != "dn_2" || percent != 85 {
		t.Fatalf("exceeded=%t node=%q percent=%.2f", exceeded, node, percent)
	}

	exceeded, node, percent = memoryGuardExceeded(samples, 86)
	if exceeded || node != "dn_2" || percent != 85 {
		t.Fatalf("exceeded=%t node=%q percent=%.2f", exceeded, node, percent)
	}
}

func TestMemoryDeltasNeverTurnCounterResetIntoGrowth(t *testing.T) {
	before := MemoryTotals{Bytes: 4096, Objects: 8}
	after := MemoryTotals{Bytes: 1024, Objects: 3}
	delta := memoryDelta(before, after)
	if delta.Bytes != 0 || delta.Objects != 0 {
		t.Fatalf("delta=%+v", delta)
	}
}

func TestRetentionPercentUsesOnlyAttributableBaselineDelta(t *testing.T) {
	percent, available := retainedMemoryPercent(1000, 5000, 4200)
	if !available || percent != 80 {
		t.Fatalf("percent=%.2f available=%t", percent, available)
	}
	if _, available := retainedMemoryPercent(1000, 1000, 1000); available {
		t.Fatal("zero allocation delta was treated as retention evidence")
	}
}
