package gsbench

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type fakeChurnConnection struct {
	executed bool
	closed   bool
}

func (c *fakeChurnConnection) ExecContext(_ context.Context, statement string, _ ...any) error {
	if statement != "SELECT 1" {
		return errUnexpectedChurnStatement{statement: statement}
	}
	c.executed = true
	return nil
}

func (c *fakeChurnConnection) Close() error {
	c.closed = true
	return nil
}

type errUnexpectedChurnStatement struct{ statement string }

func (e errUnexpectedChurnStatement) Error() string { return e.statement }

func TestConnectionChurnOpensUsesAndClosesEveryOperation(t *testing.T) {
	var connections []*fakeChurnConnection
	op := newConnectionChurnOperation("SELECT 1", func(context.Context, int64) (churnConnection, error) {
		connection := &fakeChurnConnection{}
		connections = append(connections, connection)
		return connection, nil
	})
	for range 3 {
		if err := op.Run(context.Background(), 0); err != nil {
			t.Fatal(err)
		}
	}
	metrics := op.Metrics()
	if metrics.Created != 3 || metrics.Closed != 3 || metrics.Operations != 3 {
		t.Fatalf("metrics=%+v", metrics)
	}
	for index, connection := range connections {
		if !connection.executed || !connection.closed {
			t.Fatalf("connection %d executed=%v closed=%v", index, connection.executed, connection.closed)
		}
	}
}

type failingCloseChurnConnection struct{ fakeChurnConnection }

func (c *failingCloseChurnConnection) Close() error { return errors.New("close failed") }

func TestConnectionChurnReportsCloseFailure(t *testing.T) {
	op := newConnectionChurnOperation("SELECT 1", func(context.Context, int64) (churnConnection, error) {
		return &failingCloseChurnConnection{}, nil
	})
	if err := op.Run(context.Background(), 0); err == nil {
		t.Fatal("close failure was not returned")
	}
	if op.Metrics().Failures != 1 {
		t.Fatalf("metrics=%+v", op.Metrics())
	}
}

func TestPressureTargetsExceedConfiguredCapacityWithinSafetyCap(t *testing.T) {
	target, err := resourcePressureTarget(404, 4, 8)
	if err != nil || target != 5 {
		t.Fatalf("thread target=%d err=%v", target, err)
	}
	if _, err := resourcePressureTarget(404, 4, 4); err == nil {
		t.Fatal("thread queue accepted a safety cap that cannot exceed capacity")
	}
	if _, err := resourcePressureTarget(405, 2, 6); err == nil {
		t.Fatal("deferred pooler scenario still has a reachable pressure target")
	}
}

func TestTotalMemoryAndRetentionHaveDifferentLifecyclePlans(t *testing.T) {
	total, err := memoryLifecycleFor(207)
	if err != nil {
		t.Fatal(err)
	}
	if !total.Composite || total.RetainSessions || len(total.AllocationCodes) != 4 {
		t.Fatalf("total-memory lifecycle=%+v", total)
	}
	retention, err := memoryLifecycleFor(208)
	if err != nil {
		t.Fatal(err)
	}
	if retention.Composite || !retention.RetainSessions || len(retention.AllocationCodes) != 2 {
		t.Fatalf("retention lifecycle=%+v", retention)
	}
	if retention.AllocationCodes[0] != 204 || retention.AllocationCodes[1] != 205 {
		t.Fatalf("retention allocations=%v", retention.AllocationCodes)
	}
}

func TestMemorySpecialScenarioPlansCoverTheirLifecycleMechanisms(t *testing.T) {
	runtime := &Runtime{Config: BenchConfig{Data: DataConfig{Schema: "gsbench"}}}
	total, err := ScenarioWorkloadStatements(runtime, "memory_total_pressure")
	if err != nil {
		t.Fatal(err)
	}
	if len(total) != 4 {
		t.Fatalf("total-memory plans=%d want=4", len(total))
	}
	joined := strings.Join(total, "\n")
	for _, want := range []string{"ORDER BY payload", "JOIN", "customer_id=1", "mod(id,97)"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("total-memory plans missing %q:\n%s", want, joined)
		}
	}
	retention, err := ScenarioWorkloadStatements(runtime, "memory_retention")
	if err != nil {
		t.Fatal(err)
	}
	if len(retention) != 2 {
		t.Fatalf("retention plans=%d want=2", len(retention))
	}
}

func TestMemoryRetentionRampWaitsUntilAllocationWorkersAreIdle(t *testing.T) {
	scenario := newMemoryRetentionScenario("memory_retention")
	for _, code := range []ScenarioCode{204, 205} {
		child := newResourceScenario(code, "child")
		child.workers = &sqlWorkload{group: NewWorkerGroup(
			context.Background(),
			1,
			func(ctx context.Context, _ int) error {
				<-ctx.Done()
				time.Sleep(20 * time.Millisecond)
				return ctx.Err()
			},
		)}
		scenario.scenarios = append(scenario.scenarios, child)
	}
	runtime := &Runtime{Config: BenchConfig{
		Run: RunConfig{RampInterval: time.Millisecond},
	}}

	started := time.Now()
	if err := scenario.Ramp(context.Background(), runtime); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed < 20*time.Millisecond {
		t.Fatalf("Ramp returned before allocation workers exited: %s", elapsed)
	}
	for index, child := range scenario.scenarios {
		if active := child.workers.Snapshot().Active; active != 0 {
			t.Fatalf("child %d still has %d active allocation workers", index, active)
		}
	}
}

func TestMemoryRetentionHoldRecordsAfterCountWhenRunDeadlineExpires(t *testing.T) {
	scenario := newMemoryRetentionScenario("memory_retention")
	child := newResourceScenario(204, "child")
	child.workers = &sqlWorkload{group: NewWorkerGroup(
		context.Background(),
		1,
		func(context.Context, int) error { return nil },
	)}
	child.workers.group.operations.Store(11)
	scenario.scenarios = []*resourceScenario{child}
	scenario.allocationStopped = true

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	err := scenario.Hold(ctx, &Runtime{Config: BenchConfig{
		Run: RunConfig{Duration: time.Second},
	}})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Hold error=%v, want deadline exceeded", err)
	}
	if scenario.operationsBeforeHold != 11 ||
		scenario.operationsAfterHold != 11 {
		t.Fatalf(
			"retention operation counts before=%d after=%d, want 11/11",
			scenario.operationsBeforeHold,
			scenario.operationsAfterHold,
		)
	}
	result, err := scenario.Verify(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != OutcomeSuccess {
		t.Fatalf("stable retention observation failed after normal run deadline: %+v", result)
	}
}
