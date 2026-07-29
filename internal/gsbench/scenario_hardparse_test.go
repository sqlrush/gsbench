package gsbench

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestHardParseStatementsUseOnlyFixedBenchmarkObjects(t *testing.T) {
	for _, code := range []ScenarioCode{621, 622, 623, 624, 625} {
		statement, err := HardParseStatement(code, "gsbench", 42)
		if err != nil {
			t.Fatalf("code %d: %v", code, err)
		}
		if !strings.Contains(statement, "fact_sales") && !strings.Contains(statement, "hardparse_targets") {
			t.Fatalf("code %d statement=%q", code, statement)
		}
	}
}

func TestHardParseFactoriesRegisterAllImplementedCodes(t *testing.T) {
	factories := LockScenarioFactories()
	for code := ScenarioCode(601); code <= 606; code++ {
		if factories[code] == nil {
			t.Fatalf("missing planchange factory %d", code)
		}
	}
	for code := ScenarioCode(621); code <= 625; code++ {
		if factories[code] == nil {
			t.Fatalf("missing hardparse factory %d", code)
		}
	}
	if factories[626] != nil {
		t.Fatal("626 must stay unregistered until product-specific GPC evidence is available")
	}
}

func TestHardParseSuccessRequiresCounterDelta(t *testing.T) {
	result := EvaluateHardParse("hardparse_literal_flood", hardParseDelta(
		HardParseSample{Available: true, Hard: 1, Soft: 1},
		HardParseSample{Available: true, Hard: 5, Soft: 2},
	))
	if result.Outcome != OutcomeSuccess {
		t.Fatalf("result=%+v", result)
	}
	result = EvaluateHardParse("hardparse_literal_flood", HardParseDelta{})
	if result.Outcome == OutcomeSuccess {
		t.Fatalf("missing counters returned success: %+v", result)
	}
}

func TestHardParseProtocolsKeepDistinctCauses(t *testing.T) {
	literal, err := HardParseProtocolFor(621, "gsbench", "tag621")
	if err != nil {
		t.Fatal(err)
	}
	if literal.MaxLiterals < 2 || literal.SimpleSQL == "" || literal.ControlSQL != "" {
		t.Fatalf("literal protocol=%+v", literal)
	}
	unprepared, err := HardParseProtocolFor(622, "gsbench", "tag622")
	if err != nil {
		t.Fatal(err)
	}
	if unprepared.SimpleSQL == "" || strings.Contains(unprepared.SimpleSQL, "PREPARE") || !strings.Contains(unprepared.ControlSQL, "PREPARE") {
		t.Fatalf("unprepared protocol=%+v", unprepared)
	}
	if unprepared.SimpleSQL == literal.SimpleSQL {
		t.Fatal("622 must not alias the literal-flood SQL")
	}
	custom, err := HardParseProtocolFor(623, "gsbench", "tag623")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(custom.SetupSQL, "force_custom_plan") || !strings.Contains(custom.PrepareSQL, "$1") || !strings.Contains(custom.ExecuteSQL, "EXECUTE") || !strings.Contains(custom.CleanupSQL, "DEALLOCATE") {
		t.Fatalf("custom protocol=%+v", custom)
	}
	invalidation, err := HardParseProtocolFor(625, "gsbench", "tag625")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(invalidation.PrepareSQL, "hardparse_targets") || !strings.Contains(invalidation.ExecuteSQL, "EXECUTE") {
		t.Fatalf("invalidation protocol=%+v", invalidation)
	}
}

func TestHardParseLiteralFloodStopsAtBoundInsteadOfRepeating(t *testing.T) {
	protocol, err := HardParseProtocolFor(621, "gsbench", "tag621")
	if err != nil {
		t.Fatal(err)
	}
	first, err := protocol.LiteralSQL(1)
	if err != nil {
		t.Fatal(err)
	}
	last, err := protocol.LiteralSQL(protocol.MaxLiterals)
	if err != nil || first == last {
		t.Fatalf("first=%q last=%q err=%v", first, last, err)
	}
	if _, err := protocol.LiteralSQL(protocol.MaxLiterals + 1); err == nil {
		t.Fatal("literal flood must stop at its unique bound")
	}
}

type delayedHardParseObserver struct {
	mu      sync.Mutex
	samples []HardParseSample
	calls   int
}

func (o *delayedHardParseObserver) Sample(
	context.Context,
	*Runtime,
	string,
) (HardParseSample, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	index := o.calls
	o.calls++
	if index >= len(o.samples) {
		index = len(o.samples) - 1
	}
	return o.samples[index], nil
}

func (o *delayedHardParseObserver) Calls() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.calls
}

func TestHardParseSessionChurnWaitsForAsynchronousHistoryVisibility(t *testing.T) {
	observer := &delayedHardParseObserver{samples: []HardParseSample{
		{Node: "cn-1", Available: true},
		{Node: "cn-1", Available: true},
		{Node: "cn-1", Available: true, Hard: 8, ParseUS: 800},
	}}
	after, err := waitForHardParseVisibility(
		context.Background(),
		nil,
		observer,
		"hardparse_session_churn",
		HardParseSample{Node: "cn-1", Available: true},
		50*time.Millisecond,
		time.Millisecond,
	)
	if err != nil {
		t.Fatal(err)
	}
	if delta := hardParseDelta(
		HardParseSample{Node: "cn-1", Available: true},
		after,
	); !delta.Available || delta.Hard != 8 {
		t.Fatalf("delayed hard-parse sample was not observed: %+v", after)
	}
	if observer.Calls() < 3 {
		t.Fatalf("observer calls=%d, want bounded polling", observer.Calls())
	}
}

func TestHardParseSessionChurnVisibilityWaitFailsClosedAtBound(t *testing.T) {
	observer := &delayedHardParseObserver{samples: []HardParseSample{
		{Node: "cn-1", Available: true},
	}}
	started := time.Now()
	after, err := waitForHardParseVisibility(
		context.Background(),
		nil,
		observer,
		"hardparse_session_churn",
		HardParseSample{Node: "cn-1", Available: true},
		10*time.Millisecond,
		time.Millisecond,
	)
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed > 250*time.Millisecond {
		t.Fatalf("visibility wait was not bounded: %s", elapsed)
	}
	if got := EvaluateHardParse(
		"hardparse_session_churn",
		hardParseDelta(
			HardParseSample{Node: "cn-1", Available: true},
			after,
		),
	); got.Outcome == OutcomeSuccess {
		t.Fatalf("missing delayed evidence returned success: %+v", got)
	}
}

type retainedHardParseDriver struct {
	closed *atomic.Int64
}

func (d retainedHardParseDriver) Open(string) (driver.Conn, error) {
	return retainedHardParseConn{closed: d.closed}, nil
}

type retainedHardParseConn struct {
	closed *atomic.Int64
}

func (c retainedHardParseConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("prepare is not supported")
}
func (c retainedHardParseConn) Close() error {
	c.closed.Add(1)
	return nil
}
func (retainedHardParseConn) Begin() (driver.Tx, error) {
	return nil, errors.New("begin is not supported")
}

var registerRetainedHardParseDriver sync.Once
var retainedHardParseClosed atomic.Int64

func retainedHardParseTaggedConn(t *testing.T) *TaggedConn {
	t.Helper()
	const driverName = "gsbench-hardparse-retained-session-test"
	registerRetainedHardParseDriver.Do(func() {
		sql.Register(driverName, retainedHardParseDriver{
			closed: &retainedHardParseClosed,
		})
	})
	pool, err := sql.Open(driverName, "")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pool.Conn(context.Background())
	if err != nil {
		_ = pool.Close()
		t.Fatal(err)
	}
	return &TaggedConn{Conn: conn, pool: pool}
}

func TestHardParseSessionChurnRetainsFreshSessionsThroughVerifyAndClosesAtStop(t *testing.T) {
	retainedHardParseClosed.Store(0)
	observer := &delayedHardParseObserver{samples: []HardParseSample{
		{Node: "cn-1", Available: true, Hard: 8, ParseUS: 800},
	}}
	scenario := NewHardParseScenario(
		624,
		"hardparse_session_churn",
		observer,
	)
	scenario.before = HardParseSample{Node: "cn-1", Available: true}
	scenario.retainFreshSession(retainedHardParseTaggedConn(t))

	result, err := scenario.Verify(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != OutcomeSuccess {
		t.Fatalf("retained-session evidence was not accepted: %+v", result)
	}
	if got := retainedHardParseClosed.Load(); got != 0 {
		t.Fatalf("fresh session closed before Verify completed: %d", got)
	}
	if len(scenario.freshSessions) != 1 {
		t.Fatalf("retained sessions=%d, want 1 through Verify", len(scenario.freshSessions))
	}

	if err := scenario.Stop(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if got := retainedHardParseClosed.Load(); got != 1 {
		t.Fatalf("fresh sessions closed=%d, want 1", got)
	}
	if len(scenario.freshSessions) != 0 {
		t.Fatalf("Stop retained %d fresh sessions", len(scenario.freshSessions))
	}
}

func TestHardParseInvalidationUsesJournaledFixedIndexActions(t *testing.T) {
	mutations, err := HardParseInvalidationMutations("run-1", "gsbench")
	if err != nil {
		t.Fatal(err)
	}
	if len(mutations) != 2 {
		t.Fatalf("mutations=%+v", mutations)
	}
	for _, mutation := range mutations {
		if mutation.ScenarioCode != 625 || mutation.ForwardSQL == "" || mutation.InverseSQL == "" || mutation.VerifySQL == "" {
			t.Fatalf("incomplete journal mutation=%+v", mutation)
		}
		if !strings.Contains(mutation.Target, "hardparse_invalidation_idx") || strings.Contains(mutation.ForwardSQL, "plan_") {
			t.Fatalf("mutation escapes fixed invalidation index=%+v", mutation)
		}
	}
}
