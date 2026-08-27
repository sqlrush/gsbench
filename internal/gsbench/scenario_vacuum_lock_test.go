package gsbench

import (
	"context"
	"database/sql"
	"strings"
	"sync"
	"testing"
	"time"
)

type vacuumLockTestSession struct {
	tag      string
	trace    *[]string
	traceMu  *sync.Mutex
	released *bool
}

func (s *vacuumLockTestSession) record(value string) {
	s.traceMu.Lock()
	defer s.traceMu.Unlock()
	*s.trace = append(*s.trace, value)
}

func (s *vacuumLockTestSession) ExecContext(
	ctx context.Context,
	query string,
	_ ...any,
) (sql.Result, error) {
	s.record(s.tag + ":" + query)
	if strings.HasPrefix(query, "VACUUM ") ||
		strings.HasPrefix(query, "ALTER TABLE ") {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return nil, nil
}

func (s *vacuumLockTestSession) Rollback() error {
	s.record(s.tag + ":rollback")
	if s.tag == "gate" && s.released != nil {
		*s.released = true
	}
	return nil
}

func (s *vacuumLockTestSession) Close() error {
	s.record(s.tag + ":close")
	return nil
}

func TestVacuumHoldFixtureRearmUsesOneTransactionalSmallFixture(t *testing.T) {
	statements, err := vacuumHoldFixtureRearmSQL("gsbench")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(statements, "\n")
	for _, required := range []string{
		"BEGIN",
		"TRUNCATE TABLE gsbench.vacuum_hold_targets",
		"generate_series(1,512)",
		"repeat('q',1800)",
		"UPDATE gsbench.vacuum_hold_targets",
		"COMMIT",
	} {
		if !strings.Contains(joined, required) {
			t.Fatalf("rearm SQL missing %q:\n%s", required, joined)
		}
	}
	if strings.Count(joined, "UPDATE gsbench.vacuum_hold_targets") != 2 {
		t.Fatalf("rearm SQL must create exactly two dead-tuple generations:\n%s", joined)
	}
	if _, err := vacuumHoldFixtureRearmSQL("bad-schema"); err == nil {
		t.Fatal("unsafe schema accepted")
	}
}

func TestVacuumBlocksDDLUsesGateOnlyForQueueOrder(t *testing.T) {
	var (
		trace        []string
		traceMu      sync.Mutex
		gateReleased bool
	)
	scenario := NewVacuumBlocksDDLScenario().(*VacuumBlocksDDLScenario)
	scenario.rearm = func(context.Context, *Runtime, string) error {
		traceMu.Lock()
		trace = append(trace, "rearm")
		traceMu.Unlock()
		return nil
	}
	scenario.openSession = func(
		_ context.Context,
		_ *Runtime,
		role LockWaiterRole,
	) (*lockWaiterSession, error) {
		testSession := &vacuumLockTestSession{
			tag: role.Tag, trace: &trace, traceMu: &traceMu,
			released: &gateReleased,
		}
		return &lockWaiterSession{
			role: role, conn: testSession, tx: testSession,
			executor: testSession,
		}, nil
	}
	scenario.observe = func(
		_ context.Context,
		_ *Runtime,
		definition LockDefinition,
	) ([]LockEvidence, error) {
		traceMu.Lock()
		defer traceMu.Unlock()
		vacuumStarted := traceContainsPrefix(trace, "blocker:VACUUM ")
		waiterStarted := traceContainsPrefix(trace, "waiter-1:ALTER TABLE ")
		if !gateReleased {
			var evidence []LockEvidence
			if vacuumStarted {
				evidence = append(evidence, LockEvidence{
					Object: definition.Object, LockType: "relation",
					HolderMode: "Share",
					WaiterMode: "ShareUpdateExclusive",
					BlockerTag: "gate", WaiterTag: "blocker",
				})
			}
			if waiterStarted {
				evidence = append(evidence, LockEvidence{
					Object: definition.Object, LockType: "relation",
					HolderMode: "Share",
					WaiterMode: "AccessExclusive",
					BlockerTag: "gate", WaiterTag: "waiter-1",
				})
			}
			return evidence, nil
		}
		return []LockEvidence{{
			Object: definition.Object, LockType: "relation",
			HolderMode: "ShareUpdateExclusive",
			WaiterMode: "AccessExclusive",
			BlockerTag: "blocker", WaiterTag: "waiter-1",
		}}, nil
	}
	rt := &Runtime{
		Config: BenchConfig{
			Data: DataConfig{Schema: "gsbench"},
			Run:  RunConfig{Duration: 5 * time.Millisecond},
			LockWorkloads: LockWorkloadConfig{
				VacuumBlocksDDLSessions: 2,
			},
			Safety: SafetyConfig{QueryTimeout: time.Second},
		},
		RunID:    "run-507",
		Database: &Database{},
	}
	if err := scenario.Prepare(context.Background(), rt); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if err := scenario.Ramp(context.Background(), rt); err != nil {
		t.Fatalf("ramp: %v", err)
	}
	if !gateReleased {
		t.Fatal("gate was not released after queue order was proven")
	}
	if err := scenario.Hold(context.Background(), rt); err != nil {
		t.Fatalf("hold: %v", err)
	}
	result, err := scenario.Verify(context.Background(), rt)
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != OutcomeSuccess {
		t.Fatalf("verify=%s message=%s evidence=%+v", result.Outcome, result.Message, result.Evidence)
	}
	if err := scenario.Stop(context.Background(), rt); err != nil {
		t.Fatalf("stop: %v", err)
	}

	traceMu.Lock()
	defer traceMu.Unlock()
	joined := strings.Join(trace, "\n")
	for _, required := range []string{
		"rearm",
		"gate:LOCK TABLE gsbench.vacuum_hold_targets IN SHARE MODE",
		"blocker:SET vacuum_cost_delay = 100",
		"blocker:SET vacuum_cost_limit = 1",
		"blocker:VACUUM gsbench.vacuum_hold_targets",
		"waiter-1:ALTER TABLE gsbench.vacuum_hold_targets",
		"gate:rollback",
		"waiter-1:rollback",
		"blocker:close",
	} {
		if !strings.Contains(joined, required) {
			t.Fatalf("trace missing %q:\n%s", required, joined)
		}
	}
	if strings.Index(joined, "blocker:VACUUM ") >
		strings.Index(joined, "waiter-1:ALTER TABLE ") {
		t.Fatalf("VACUUM must queue before DDL:\n%s", joined)
	}
	if strings.Index(joined, "waiter-1:rollback") >
		strings.Index(joined, "blocker:close") {
		t.Fatalf("normal Stop must clean DDL waiters before VACUUM:\n%s", joined)
	}
}

func TestVacuumBlocksDDLRejectsEarlyVacuumCompletion(t *testing.T) {
	scenario := &VacuumBlocksDDLScenario{
		vacuumDone: make(chan error, 1),
	}
	scenario.vacuumDone <- nil
	err := scenario.Hold(context.Background(), &Runtime{
		Config: BenchConfig{Run: RunConfig{Duration: time.Second}},
	})
	if err == nil || !strings.Contains(err.Error(), "completed before duration") {
		t.Fatalf("hold error=%v", err)
	}
}

func TestLockScenarioFactoriesRegister507ButNotDeferred511And512(t *testing.T) {
	factories := LockScenarioFactories()
	definition := DefaultScenarioCatalog().MustCode(507)
	scenario, err := factories[507](definition, Environment{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := scenario.(*VacuumBlocksDDLScenario); !ok {
		t.Fatalf("507 factory returned %T", scenario)
	}
	for _, code := range []ScenarioCode{511, 512} {
		if factories[code] != nil {
			t.Fatalf("deferred code %d is registered", code)
		}
	}
}

func traceContainsPrefix(trace []string, prefix string) bool {
	for _, item := range trace {
		if strings.HasPrefix(item, prefix) {
			return true
		}
	}
	return false
}

var _ lockRollback = (*vacuumLockTestSession)(nil)
var _ lockClose = (*vacuumLockTestSession)(nil)
var _ lockSQLExecutor = (*vacuumLockTestSession)(nil)
