package gsbench

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestPlanDataUsesDesignedTwelvePercentBudget(t *testing.T) {
	quick := planDataBatch("gsbench", 5<<30)
	if quick.Rows != 1_006_632 {
		t.Fatalf("quick plan rows=%d want=1006632", quick.Rows)
	}
	stress := planDataBatch("gsbench", 20<<30)
	if stress.Rows != 4_026_531 {
		t.Fatalf("stress plan rows=%d want=4026531", stress.Rows)
	}
	if quick.BatchSize != 104_857 {
		t.Fatalf("quick plan batch size=%d want=104857", quick.BatchSize)
	}
}

func TestPlanDataDDLContainsSixIndependentKeyGroups(t *testing.T) {
	ddl := strings.Join(append(planDataDDL("gsbench"), planDataPostMigrationDDL("gsbench")...), "\n")
	for _, token := range []string{
		"stats_target_key", "stats_ndistinct_key", "stats_corr_a", "stats_corr_b",
		"index_unusable_key", "index_drop_key", "index_shape_lead", "index_shape_tail",
		"plan_stats_target_idx", "plan_stats_ndistinct_idx", "plan_stats_corr_idx",
		"plan_index_unusable_idx", "plan_index_drop_idx", "plan_index_shape_good_idx",
	} {
		if !strings.Contains(ddl, token) {
			t.Errorf("plan DDL missing %s", token)
		}
	}
}

func TestPlanIndexDDLMatchesDistributedRestoreColumnShapes(t *testing.T) {
	want := []string{
		"plan_data_lookup_idxON\"gsbench\".plan_data(lookup_key,dist_key,id)",
		"plan_stats_target_idxON\"gsbench\".plan_data(stats_target_key,dist_key,id)",
		"plan_stats_ndistinct_idxON\"gsbench\".plan_data(stats_ndistinct_key,dist_key,id)",
		"plan_stats_corr_idxON\"gsbench\".plan_data(stats_corr_a,stats_corr_b,dist_key,id)",
		"plan_index_unusable_idxON\"gsbench\".plan_data(index_unusable_key,dist_key,id)",
		"plan_index_drop_idxON\"gsbench\".plan_data(index_drop_key,dist_key,id)",
		"plan_index_shape_good_idxON\"gsbench\".plan_data(index_shape_lead,index_shape_tail,dist_key,id)",
	}
	environments := []Environment{
		{Product: ProductOpenGauss, Topology: TopologyStandalone},
		{Product: ProductGaussDB, Topology: TopologyCentralized},
		{Product: ProductGaussDB, Topology: TopologyDistributed},
	}
	for _, environment := range environments {
		ddl := strings.ReplaceAll(
			strings.Join(DatasetDialectFor(environment).TableDDL("gsbench"), "\n"),
			" ",
			"",
		)
		for _, shape := range want {
			if !strings.Contains(ddl, shape) {
				t.Errorf("%s/%s DDL missing %q", environment.Product, environment.Topology, shape)
			}
		}
	}
	postMigrationDDL := strings.ReplaceAll(
		strings.Join(planDataPostMigrationDDL("gsbench"), "\n"),
		" ",
		"",
	)
	for _, shape := range want {
		if !strings.Contains(postMigrationDDL, shape) {
			t.Errorf("post-migration DDL missing %q", shape)
		}
	}
}

func TestPlanDataSlowWorkloadColumnsAreFilledByInsert(t *testing.T) {
	batch := planDataBatch("gsbench", 5<<30)
	for _, token := range []string{
		"dist_key", "lookup_key", "skew_key", "mod(g,1048576)+1",
		"stats_target_key", "stats_ndistinct_key", "stats_corr_a", "stats_corr_b",
		"index_unusable_key", "index_drop_key", "index_shape_lead", "index_shape_tail",
	} {
		if !strings.Contains(batch.InsertSQL, token) {
			t.Errorf("insert SQL missing %s", token)
		}
	}
}

func TestStatsTargetDataHasSeveralHeavyHittersForLowTargetPlanJump(t *testing.T) {
	values := planDataValues()
	for _, token := range []string{
		"mod(g,100)<85",
		"mod(g,100)<90",
		"mod(g,100)<95",
		"ELSE mod(g,1000)+2",
	} {
		if !strings.Contains(values, token) {
			t.Fatalf("plan data distribution missing %q:\n%s", token, values)
		}
	}
}

func TestPlanDataV3MigrationOnlyChangesRowsOutsideFreshDistribution(t *testing.T) {
	migrations := planDataMigrations("gsbench")
	if len(migrations) != 2 ||
		migrations[0].Name != "plan_data_v2_columns" ||
		migrations[1].Name != "plan_data_v3_stats_target" {
		t.Fatalf("plan migrations=%v; want bounded v2 and v3 migrations", migrations)
	}
	v3 := migrations[1].UpdateSQL
	for _, token := range []string{
		"WHERE id BETWEEN $1 AND $2",
		"AND stats_target_key<>CASE",
		"WHEN mod(id,100)<85 THEN 1",
		"WHEN mod(id,100)<90 THEN 2",
		"WHEN mod(id,100)<95 THEN 3",
		"ELSE stats_target_key",
	} {
		if !strings.Contains(v3, token) {
			t.Fatalf("bounded v3 migration missing %q:\n%s", token, v3)
		}
	}
}

func TestDatasetPlanDataMigrationResumesFromItsOwnHighWater(t *testing.T) {
	plan, err := PlanDataset(datasetConfig("quick", 5), Capacity{TotalBytes: 30 << 30, FreeBytes: 30 << 30}, testDatasetEnvironment())
	if err != nil {
		t.Fatal(err)
	}
	exec := &recordingDatasetExecutor{completed: map[string]int64{
		"plan_data":            250_000,
		"plan_data_v2_columns": 100_000,
	}}
	if err := NewDatasetManager(exec).Init(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	var v2Updates int
	for _, query := range exec.statements {
		if !strings.HasPrefix(query, `UPDATE "gsbench".plan_data SET`) {
			continue
		}
		if strings.Contains(query, "stats_ndistinct_key=") {
			v2Updates++
		}
	}
	if v2Updates != 2 {
		t.Fatalf("migration updates v2=%d want=2", v2Updates)
	}
}

type openGaussColumnExecutor struct {
	recordingDatasetExecutor
	existing map[string]bool
}

func (e *openGaussColumnExecutor) Exec(ctx context.Context, query string, args ...any) error {
	if strings.Contains(query, "ADD COLUMN IF NOT EXISTS") {
		return fmt.Errorf(`syntax error at or near "NOT EXISTS"`)
	}
	return e.recordingDatasetExecutor.Exec(ctx, query, args...)
}

func (e *openGaussColumnExecutor) ColumnExists(_ context.Context, _, _, column string) (bool, error) {
	return e.existing[column], nil
}

func TestDatasetInitAddsOnlyMissingPlanColumnsWithoutIfNotExists(t *testing.T) {
	plan, err := PlanDataset(datasetConfig("quick", 5), Capacity{TotalBytes: 30 << 30, FreeBytes: 30 << 30}, testDatasetEnvironment())
	if err != nil {
		t.Fatal(err)
	}
	completed := map[string]int64{}
	for _, batch := range plan.Batches {
		completed[batch.Table] = batch.Rows
	}
	exec := &openGaussColumnExecutor{
		recordingDatasetExecutor: recordingDatasetExecutor{completed: completed},
		existing:                 map[string]bool{"stats_target_key": true},
	}
	if err := NewDatasetManager(exec).Init(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(exec.statements, "\n")
	if strings.Contains(joined, "ADD COLUMN IF NOT EXISTS") {
		t.Fatalf("unsupported openGauss syntax was executed:\n%s", joined)
	}
	if strings.Contains(joined, "ADD COLUMN stats_target_key") {
		t.Fatalf("existing column was added again:\n%s", joined)
	}
	if !strings.Contains(joined, "ADD COLUMN stats_ndistinct_key bigint") {
		t.Fatalf("missing column was not added:\n%s", joined)
	}
}
