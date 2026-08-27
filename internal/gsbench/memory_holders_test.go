package gsbench

import (
	"strings"
	"testing"
)

func TestMemoryObjectNamesAreRunSessionAndSlotOwned(t *testing.T) {
	plan := memoryObjectName(memoryHolderPlan, "run-1", 2, 17)
	cursor := memoryObjectName(memoryHolderCursor, "run-1", 2, 17)
	for _, name := range []string{plan, cursor} {
		if !strings.Contains(name, "run1_2_17") {
			t.Fatalf("object name %q is not uniquely run/session/slot owned", name)
		}
	}
	if !strings.HasPrefix(plan, "gsbench_pc_") {
		t.Fatalf("plan name=%q", plan)
	}
	if !strings.HasPrefix(cursor, "gsbench_cur_") {
		t.Fatalf("cursor name=%q", cursor)
	}
}

func TestMemoryHolderCountsTargetsPerSession(t *testing.T) {
	plan := newPlanMemoryHolder("scenario", "run-1", "gsbench", 3, 7)
	cursor := newCursorMemoryHolder("scenario", "run-1", "gsbench", 2, 11)
	if got := plan.TargetObjects(); got != 21 {
		t.Fatalf("plan target=%d want=21", got)
	}
	if got := cursor.TargetObjects(); got != 22 {
		t.Fatalf("cursor target=%d want=22", got)
	}
	if got := memoryHolderCleanupStatements(memoryHolderPlan); len(got) != 1 || got[0] != "DEALLOCATE ALL" {
		t.Fatalf("plan cleanup=%v", got)
	}
	if got := memoryHolderCleanupStatements(memoryHolderCursor); len(got) != 2 || got[0] != "CLOSE ALL" || got[1] != "ROLLBACK" {
		t.Fatalf("cursor cleanup=%v", got)
	}
}

func TestPlanHolderSQLCarriesRunMarkerAndDeclaredParameters(t *testing.T) {
	statement, execute, err := planHolderSQL("gsbench", "run-1", 1, 9)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(statement, "/*gsbench_pc_run1_1_9*/") ||
		!strings.Contains(statement, "(bigint,bigint) AS") {
		t.Fatalf("prepare SQL=%s", statement)
	}
	if execute != "EXECUTE gsbench_pc_run1_1_9(0,0)" {
		t.Fatalf("execute SQL=%s", execute)
	}
}

func TestCursorHolderSQLUsesLiteralPredicateAndNoScroll(t *testing.T) {
	declare, fetch, err := cursorHolderSQL("gsbench", "run-1", 3, 98)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(declare, "DECLARE gsbench_cur_run1_3_98 NO SCROLL CURSOR") ||
		!strings.Contains(declare, "mod(id,97)=1") || strings.Contains(declare, "$1") {
		t.Fatalf("declare SQL=%s", declare)
	}
	if fetch != "FETCH 1 FROM gsbench_cur_run1_3_98" {
		t.Fatalf("fetch SQL=%s", fetch)
	}
}
