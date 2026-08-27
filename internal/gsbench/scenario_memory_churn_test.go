package gsbench

import (
	"context"
	"strings"
	"testing"
	"time"
)

type memoryChurnTestWorkload struct {
	stopped bool
}

func (*memoryChurnTestWorkload) SetTarget(int) error                  { return nil }
func (*memoryChurnTestWorkload) WaitReady(context.Context, int) error { return nil }
func (*memoryChurnTestWorkload) SetRunDeadline(time.Time) error       { return nil }
func (*memoryChurnTestWorkload) Snapshot() WorkerSnapshot {
	return WorkerSnapshot{Operations: 1, PeakActive: 1}
}
func (w *memoryChurnTestWorkload) Stop(context.Context) error {
	w.stopped = true
	return nil
}

func TestMemoryChurnRunStopsWorkersAtDurationBeforeVerification(t *testing.T) {
	workload := &memoryChurnTestWorkload{}
	start := make(chan struct{})
	run := newMemoryChurnRun(time.Millisecond, start, 1, workload)
	if err := run.Ramp(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := run.Hold(context.Background(), time.Second); err != nil {
		t.Fatal(err)
	}
	if !workload.stopped {
		t.Fatal("memory churn worker was still alive when verification began")
	}
	if got := run.Snapshot().Operations; got != 1 {
		t.Fatalf("operations=%d", got)
	}
}

func TestMemoryChurnUsesThreeFullPayloadScans(t *testing.T) {
	statements, err := memoryChurnStatements("gsbench")
	if err != nil {
		t.Fatal(err)
	}
	if len(statements) != 3 {
		t.Fatalf("statements=%v", statements)
	}
	for index, table := range []string{"fact_sales", "sort_data", "plan_data"} {
		statement := statements[index]
		if !strings.Contains(statement, `"gsbench".`+table) ||
			!strings.Contains(statement, "payload") ||
			strings.Contains(strings.ToUpper(statement), " WHERE ") {
			t.Fatalf("scan %d is not a full payload scan: %s", index, statement)
		}
	}
	if !strings.Contains(statements[1], "group_id") ||
		!strings.Contains(statements[2], "lookup_key") ||
		!strings.Contains(statements[2], "skew_key") {
		t.Fatalf("churn scans do not match initialized table columns: %v", statements)
	}
	if _, err := memoryChurnStatements("bad-schema"); err == nil {
		t.Fatal("unsafe schema was accepted")
	}
}

func TestMemoryChurnExecutionCollectsStatementLocalBufferEvidence(t *testing.T) {
	statement := `SELECT sum(amount) FROM "gsbench".fact_sales`
	got := memoryChurnExecutionSQL(statement)
	if got != "EXPLAIN (ANALYZE, BUFFERS) "+statement {
		t.Fatalf("execution SQL=%s", got)
	}
}

func TestMemoryChurnDisablesParallelQueryForAttributableBufferEvidence(t *testing.T) {
	settings := strings.Join(memoryChurnSessionSettings(), ";")
	if !strings.Contains(settings, "SET query_dop=1") {
		t.Fatalf("memory churn can hide buffer reads in stream workers: %s", settings)
	}
}

func TestParseExplainSharedBuffersUsesTopLevelTotalOnce(t *testing.T) {
	plan := "Aggregate\n" +
		"  (Buffers: shared hit=5 read=550976)\n" +
		"  -> Seq Scan\n" +
		"       (Buffers: shared hit=5 read=550976)"
	reads, hits, ok := parseExplainSharedBuffers(plan)
	if !ok || reads != 550976 || hits != 5 {
		t.Fatalf("reads=%d hits=%d ok=%t", reads, hits, ok)
	}
	if _, _, ok := parseExplainSharedBuffers("Seq Scan without buffer details"); ok {
		t.Fatal("plan without direct buffer evidence was accepted")
	}
}

func TestVerifyMemoryChurnRequiresWorkingSetAndPhysicalReads(t *testing.T) {
	baseline := BufferIOSample{
		Reads: 10, Hits: 20, TableBytes: 3 << 30,
		SharedBufferBytes: 1 << 30, Available: true,
	}
	after := baseline
	after.Reads += 100
	after.Hits += 200
	snapshot := WorkerSnapshot{Target: 2, Active: 2, PeakActive: 2, Operations: 3}

	result := verifyMemoryChurn("memory_sharedbuffer_churn", 2, snapshot, baseline, after, true)
	if result.Outcome != OutcomeSuccess {
		t.Fatalf("verified churn=%+v", result)
	}

	after.Reads = baseline.Reads
	result = verifyMemoryChurn("memory_sharedbuffer_churn", 2, snapshot, baseline, after, true)
	if result.Outcome == OutcomeSuccess {
		t.Fatalf("churn succeeded without physical reads: %+v", result)
	}

	baseline.TableBytes = baseline.SharedBufferBytes
	after.TableBytes = baseline.TableBytes
	after.Reads = baseline.Reads + 1
	result = verifyMemoryChurn("memory_sharedbuffer_churn", 2, snapshot, baseline, after, true)
	if result.Outcome == OutcomeSuccess {
		t.Fatalf("churn succeeded with a working set that fits shared buffers: %+v", result)
	}
}

func TestMemoryChurnRecognizesOpenGaussSequentialPlans(t *testing.T) {
	for _, plan := range []string{
		"Seq Scan on fact_sales",
		"CStore Scan on sort_data",
		"Partitioned Seq Scan on plan_data",
	} {
		if !memoryChurnPlanIsSequential(plan) {
			t.Fatalf("plan not recognized: %s", plan)
		}
	}
	if memoryChurnPlanIsSequential("Index Scan using fact_sales_pkey") {
		t.Fatal("index scan was accepted as sequential")
	}
}
