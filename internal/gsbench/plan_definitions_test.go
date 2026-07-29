package gsbench

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestPlanDefinitionsCoverSixScenariosWithLiteralSQL(t *testing.T) {
	defs, err := PlanScenarioDefinitions("gsbench")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{
		"planchange_stats_target": false, "planchange_index_unusable": false,
		"planchange_stats_ndistinct": false, "planchange_stats_extended": false,
		"planchange_index_drop": false, "planchange_index_shape": false,
	}
	bind := regexp.MustCompile(`\$[0-9]+|\?`)
	for _, def := range defs {
		if _, ok := want[def.Name]; !ok {
			t.Fatalf("unexpected definition %s", def.Name)
		}
		want[def.Name] = true
		if len(def.Candidates) < 2 {
			t.Fatalf("%s candidates=%d", def.Name, len(def.Candidates))
		}
		for _, query := range def.Candidates {
			if bind.MatchString(query) {
				t.Fatalf("%s uses bind placeholder: %s", def.Name, query)
			}
		}
	}
	for name, found := range want {
		if !found {
			t.Errorf("missing definition %s", name)
		}
	}
}

func TestStatsTargetCandidatesUseNonCoveringHeavyHitterCombinations(t *testing.T) {
	defs, err := PlanScenarioDefinitions("gsbench")
	if err != nil {
		t.Fatal(err)
	}
	def := defs[0]
	if def.Code != 601 || def.ExpectedBaselineToken != "Seq Scan" {
		t.Fatalf("definition=%+v", def)
	}
	if len(def.Candidates) != 10 {
		t.Fatalf("601 candidates=%d want four triples and six pairs", len(def.Candidates))
	}
	for _, want := range []string{
		"stats_target_key IN (1,2,3)",
		"stats_target_key IN (1,2,4)",
		"stats_target_key IN (1,3,4)",
		"stats_target_key IN (2,3,4)",
		"stats_target_key IN (1,2)",
		"stats_target_key IN (1,3)",
		"stats_target_key IN (1,4)",
		"stats_target_key IN (2,3)",
		"stats_target_key IN (2,4)",
		"stats_target_key IN (3,4)",
	} {
		found := false
		for _, query := range def.Candidates {
			if strings.Contains(query, want) &&
				strings.Contains(query, "sum(length(payload))") {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("601 candidates have no non-covering combination %q: %v",
				want, def.Candidates)
		}
	}
}

func TestNDistinctCandidatesRequireHeapPayloadAfterEstimateCollapse(t *testing.T) {
	defs, err := PlanScenarioDefinitions("gsbench")
	if err != nil {
		t.Fatal(err)
	}
	def := defs[2]
	if def.Code != 603 ||
		def.ExpectedBaselineToken != "plan_stats_ndistinct_idx" {
		t.Fatalf("definition=%+v", def)
	}
	for _, query := range def.Candidates {
		if !strings.Contains(query, "stats_ndistinct_key=") ||
			!strings.Contains(query, "sum(length(payload))") {
			t.Fatalf("603 candidate can remain a covering index scan: %s", query)
		}
		if strings.Contains(query, "sum(id)") {
			t.Fatalf("603 candidate retained covering index aggregate: %s", query)
		}
	}
}

func TestExtendedStatsCandidatesUseBoundedSelfJoin(t *testing.T) {
	defs, err := PlanScenarioDefinitions("gsbench")
	if err != nil {
		t.Fatal(err)
	}
	def := defs[3]
	if def.Code != 604 || def.ExpectedBaselineToken != "Hash Join" {
		t.Fatalf("definition=%+v", def)
	}
	if len(def.Candidates) < 3 {
		t.Fatalf("604 candidates=%d want at least 3", len(def.Candidates))
	}
	for i, query := range def.Candidates {
		value := i + 1
		for _, token := range []string{
			"FROM gsbench.plan_data p JOIN gsbench.plan_data q ON p.id=q.id",
			fmt.Sprintf("p.stats_corr_a=%d", value),
			fmt.Sprintf("p.stats_corr_b=%d", value),
			"p.id BETWEEN 1 AND 50000",
			"q.lookup_key BETWEEN 1 AND 50000",
			"q.dist_key BETWEEN 2 AND 50001",
			"sum(length(p.payload))",
		} {
			if !strings.Contains(query, token) {
				t.Errorf("604 candidate %d missing %q: %s", i, token, query)
			}
		}
	}
}

func TestPlanchangeDefinitionsUseApprovedIdentities(t *testing.T) {
	want := map[ScenarioCode]string{
		601: "planchange_stats_target", 602: "planchange_index_unusable",
		603: "planchange_stats_ndistinct", 604: "planchange_stats_extended",
		605: "planchange_index_drop", 606: "planchange_index_shape",
	}
	defs, err := PlanScenarioDefinitions("gsbench")
	if err != nil {
		t.Fatal(err)
	}
	for _, def := range defs {
		if got := want[def.Code]; got != def.Name {
			t.Fatalf("definition=%+v want name=%q", def, got)
		}
	}
}

func TestEveryPlanMutationHasInverseAndRestoreVerification(t *testing.T) {
	for _, name := range []string{
		"planchange_stats_target", "planchange_index_unusable", "planchange_stats_ndistinct",
		"planchange_stats_extended", "planchange_index_drop", "planchange_index_shape",
	} {
		mutations, err := PlanMutationSet("run-1", "gsbench", name)
		if err != nil {
			t.Fatal(err)
		}
		if name == "planchange_index_shape" && len(mutations) != 2 {
			t.Fatalf("shape mutations=%d want=2", len(mutations))
		}
		for _, mutation := range mutations {
			if mutation.Scenario != name || mutation.ForwardSQL == "" ||
				mutation.InverseSQL == "" || mutation.VerifySQL == "" {
				t.Fatalf("%s mutation=%+v", name, mutation)
			}
			if strings.Contains(mutation.ForwardSQL, ";") || strings.Contains(mutation.InverseSQL, ";") {
				t.Fatalf("%s uses a multi-command mutation unsupported by openGauss: %+v", name, mutation)
			}
		}
	}

	shape, _ := PlanMutationSet("run-1", "gsbench", "planchange_index_shape")
	if !strings.Contains(shape[0].ForwardSQL, "DROP INDEX") ||
		!strings.Contains(shape[1].ForwardSQL, "index_shape_tail,index_shape_lead") {
		t.Fatalf("shape mutations=%+v", shape)
	}
	unusable, _ := PlanMutationSet("run-1", "gsbench", "planchange_index_unusable")
	if !strings.Contains(unusable[0].ForwardSQL, "UNUSABLE") ||
		!strings.Contains(unusable[0].InverseSQL, "REBUILD") {
		t.Fatalf("unusable mutation=%+v", unusable)
	}
}

func TestPlanIndexMutationsPreserveDistributedRoutingColumns(t *testing.T) {
	drop, err := PlanMutationSet("run-1", "gsbench", "planchange_index_drop")
	if err != nil {
		t.Fatal(err)
	}
	if got := drop[0].InverseSQL; got !=
		"CREATE INDEX plan_index_drop_idx ON gsbench.plan_data (index_drop_key,dist_key,id)" {
		t.Fatalf("605 inverse index shape=%q", got)
	}

	shape, err := PlanMutationSet("run-1", "gsbench", "planchange_index_shape")
	if err != nil {
		t.Fatal(err)
	}
	if got := shape[0].InverseSQL; got !=
		"CREATE INDEX plan_index_shape_good_idx ON gsbench.plan_data (index_shape_lead,index_shape_tail,dist_key,id)" {
		t.Fatalf("606 inverse good-index shape=%q", got)
	}
	if got := shape[1].ForwardSQL; got !=
		"CREATE INDEX plan_index_shape_bad_idx ON gsbench.plan_data (index_shape_tail,index_shape_lead,dist_key,id)" {
		t.Fatalf("606 forward bad-index shape=%q", got)
	}
}

func TestPlanChangeMutationsAreIndependentlyRestorable(t *testing.T) {
	for _, scenario := range []string{"planchange_stats_target", "planchange_stats_ndistinct", "planchange_stats_extended"} {
		mutations, err := PlanMutationSet("run-1", "gsbench", scenario)
		if err != nil {
			t.Fatal(err)
		}
		for _, mutation := range mutations {
			if strings.Contains(mutation.InverseSQL, ";") || mutation.InverseSQL == "" || mutation.VerifySQL == "" {
				t.Fatalf("%s mutation is not independently recoverable: %+v", scenario, mutation)
			}
		}
	}
	stats, _ := PlanMutationSet("run-1", "gsbench", "planchange_stats_target")
	if !strings.Contains(stats[0].InverseSQL, "SET STATISTICS -1") {
		t.Fatalf("stats target inverse=%q", stats[0].InverseSQL)
	}
	extended, _ := PlanMutationSet("run-1", "gsbench", "planchange_stats_extended")
	if !strings.Contains(extended[0].InverseSQL, "ADD STATISTICS") {
		t.Fatalf("extended statistics inverse=%q", extended[0].InverseSQL)
	}
}

func TestEveryPlanMutationRestoresAfterAnInterruptedAction(t *testing.T) {
	for _, scenario := range []string{"planchange_stats_target", "planchange_stats_ndistinct", "planchange_stats_extended"} {
		mutations, err := PlanMutationSet("run-1", "gsbench", scenario)
		if err != nil {
			t.Fatal(err)
		}
		for _, mutation := range mutations {
			store := &memoryActionStore{}
			executor := &memoryActionExecutor{}
			journal := NewJournal(store, executor, ProductOpenGauss)
			if err := journal.Apply(context.Background(), mutation); err != nil {
				t.Fatalf("%s apply %s: %v", scenario, mutation.Kind, err)
			}
			action := store.entries[0]
			action.State = MutationApplied
			if err := journal.restoreCoordinatorActions(context.Background(), []Action{action}); err != nil {
				t.Fatalf("%s interrupted restore %s: %v", scenario, mutation.Kind, err)
			}
			if len(executor.verifyActions) != 1 {
				t.Fatalf("%s %s inverse verification=%d", scenario, mutation.Kind, len(executor.verifyActions))
			}
		}
	}
}

type planStatisticsRestoreDatabase struct {
	events []string
}

func (d *planStatisticsRestoreDatabase) Exec(
	_ context.Context,
	query string,
	_ ...any,
) (sql.Result, error) {
	d.events = append(d.events, query)
	return nil, nil
}

func (d *planStatisticsRestoreDatabase) ExecSession(
	_ context.Context,
	statements ...string,
) error {
	d.events = append(d.events, "SESSION: "+strings.Join(statements, " | "))
	return nil
}

func (d *planStatisticsRestoreDatabase) Scan(
	context.Context,
	string,
	[]any,
	...any,
) error {
	return nil
}

func TestPlanStatisticsRestoreExecutesPrerequisitesBeforeAnalyze(t *testing.T) {
	tests := []struct {
		scenario string
		want     []string
	}{
		{
			scenario: "planchange_stats_target",
			want: []string{
				"ALTER TABLE gsbench.plan_data ALTER COLUMN stats_target_key SET STATISTICS -1",
				"ANALYZE gsbench.plan_data(stats_target_key)",
			},
		},
		{
			scenario: "planchange_stats_ndistinct",
			want: []string{
				"ALTER TABLE gsbench.plan_data ALTER COLUMN stats_ndistinct_key RESET (n_distinct)",
				"ALTER TABLE gsbench.plan_data ALTER COLUMN stats_ndistinct_key SET STATISTICS -1",
				"ANALYZE gsbench.plan_data(stats_ndistinct_key)",
			},
		},
		{
			scenario: "planchange_stats_extended",
			want: []string{
				"ALTER TABLE gsbench.plan_data ADD STATISTICS ((stats_corr_a,stats_corr_b))",
				"SESSION: SET default_statistics_target=-2 | ANALYZE gsbench.plan_data ((stats_corr_a,stats_corr_b)) | RESET default_statistics_target",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.scenario, func(t *testing.T) {
			mutations, err := PlanMutationSet("run-1", "gsbench", test.scenario)
			if err != nil {
				t.Fatal(err)
			}
			actions := make([]Action, len(mutations))
			for index, mutation := range mutations {
				action := SQLAction(mutation)
				action.Sequence = int64(index + 1)
				action.State = MutationApplied
				actions[index] = action
			}
			_, ordered, err := prepareRestorePlan(
				RestoreDiscovery{DatabaseActions: actions},
				"run-1",
			)
			if err != nil {
				t.Fatal(err)
			}

			database := &planStatisticsRestoreDatabase{}
			executor := dbActionExecutor{db: database}
			for _, action := range ordered {
				if err := executor.Preflight(context.Background(), action); err != nil {
					t.Fatal(err)
				}
				if err := executor.Restore(context.Background(), action); err != nil {
					t.Fatal(err)
				}
			}
			if !reflect.DeepEqual(database.events, test.want) {
				t.Fatalf("restore events=%q want=%q", database.events, test.want)
			}
		})
	}
}
