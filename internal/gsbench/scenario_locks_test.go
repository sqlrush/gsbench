package gsbench

import (
	"context"
	"testing"
)

func TestNewLockScenarioUsesDefinitionIdentity(t *testing.T) {
	scenario := NewLockScenario(LockDefinition{Code: 502, Name: "lock_table_exclusive"})
	if scenario.Code() != 502 || scenario.Name() != "lock_table_exclusive" {
		t.Fatalf("scenario=%d/%s", scenario.Code(), scenario.Name())
	}
}

func TestLockScenarioStopBeforePrepareIsSafe(t *testing.T) {
	scenario := NewLockScenario(
		LockDefinition{Code: 501, Name: "lock_row_chain"},
	)
	if err := scenario.Stop(context.Background(), nil); err != nil {
		t.Fatalf("stop before prepare: %v", err)
	}
}

func TestLockScenariosDoNotRequireWorkloadPlanPreflight(t *testing.T) {
	runtime := &Runtime{
		Config: BenchConfig{Data: DataConfig{Schema: "gsbench"}},
	}
	for code, factory := range LockScenarioFactories() {
		if code < 501 || code > 540 {
			continue
		}
		definition := DefaultScenarioCatalog().MustCode(code)
		if _, err := factory(definition, Environment{}); err != nil {
			t.Fatalf("factory %03d: %v", code, err)
		}
		statements, err := ScenarioWorkloadStatements(runtime, definition.Name)
		if err != nil {
			t.Fatalf("scenario %03d plan preflight: %v", code, err)
		}
		if len(statements) != 0 {
			t.Fatalf("scenario %03d has non-plannable lock SQL: %v", code, statements)
		}
	}
}
