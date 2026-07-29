package gsbench

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"testing"
)

type fixedPlanExplainer struct{ plan string }

func (e fixedPlanExplainer) Explain(context.Context, string) (string, error) { return e.plan, nil }

func TestPlanBaselinePlanVerificationRequiresExpectedToken(t *testing.T) {
	definitions, err := PlanScenarioDefinitions("gsbench")
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyPlanBaselinePlans(context.Background(), fixedPlanExplainer{plan: "Seq Scan (cost=0.00..1.00)"}, definitions[:1]); err != nil {
		t.Fatal(err)
	}
	if err := verifyPlanBaselinePlans(context.Background(), fixedPlanExplainer{plan: "Seq Scan (cost=0.00..1.00)"}, definitions[1:2]); err == nil || !strings.Contains(err.Error(), "plan_index_unusable_idx") {
		t.Fatalf("expected missing baseline index token, got %v", err)
	}
}

func TestPlanExtendedStatsBaselineAcceptsHashJoin(t *testing.T) {
	definitions, err := PlanScenarioDefinitions("gsbench")
	if err != nil {
		t.Fatal(err)
	}
	err = verifyPlanBaselinePlans(
		context.Background(),
		fixedPlanExplainer{plan: "Hash Join  (cost=2382.82..39915.50 rows=1007 width=404)"},
		definitions[3:4],
	)
	if err != nil {
		t.Fatalf("extended-statistics baseline should accept the pre-mutation hash join: %v", err)
	}
}

func TestPlanBaselineRepairSQLIsScopedAndComplete(t *testing.T) {
	steps, err := PlanBaselineRepairSteps("gsbench")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(steps, "\n")
	for _, token := range []string{
		"gsbench.plan_data", "plan_index_unusable_idx", "plan_index_drop_idx",
		"plan_index_shape_good_idx", "plan_index_shape_bad_idx",
		"SET STATISTICS -1", "RESET (n_distinct)", "ADD STATISTICS",
		"ANALYZE gsbench.plan_data",
	} {
		if !strings.Contains(joined, token) {
			t.Errorf("repair SQL missing %s", token)
		}
	}
	if strings.Contains(joined, "pg_catalog.pg_statistic SET") ||
		strings.Contains(joined, "pg_index SET") {
		t.Fatalf("repair directly updates catalogs: %s", joined)
	}
	for _, statement := range []string{
		"plan_stats_target_idx ON gsbench.plan_data (stats_target_key,dist_key,id)",
		"plan_stats_ndistinct_idx ON gsbench.plan_data (stats_ndistinct_key,dist_key,id)",
		"plan_stats_corr_idx ON gsbench.plan_data (stats_corr_a,stats_corr_b,dist_key,id)",
		"plan_index_unusable_idx ON gsbench.plan_data (index_unusable_key,dist_key,id)",
		"plan_index_drop_idx ON gsbench.plan_data (index_drop_key,dist_key,id)",
		"plan_index_shape_good_idx ON gsbench.plan_data (index_shape_lead,index_shape_tail,dist_key,id)",
	} {
		if !strings.Contains(joined, statement) {
			t.Errorf("repair SQL has the wrong distributed index shape; missing %q", statement)
		}
	}
}

func TestPlanBaselineRepairRejectsUnsafeSchema(t *testing.T) {
	if _, err := PlanBaselineRepairSteps("gsbench;drop schema public"); err == nil {
		t.Fatal("expected unsafe schema error")
	}
}

type planBaselineShapeDriver struct {
	executed *[]string
}

type planBaselineShapeConn struct {
	executed *[]string
}

func (d planBaselineShapeDriver) Open(string) (driver.Conn, error) {
	return &planBaselineShapeConn{executed: d.executed}, nil
}

func (*planBaselineShapeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("prepare is not supported")
}

func (*planBaselineShapeConn) Close() error { return nil }

func (*planBaselineShapeConn) Begin() (driver.Tx, error) {
	return nil, errors.New("transactions are not supported")
}

func (c *planBaselineShapeConn) ExecContext(
	_ context.Context,
	query string,
	_ []driver.NamedValue,
) (driver.Result, error) {
	*c.executed = append(*c.executed, query)
	return driver.RowsAffected(1), nil
}

func (*planBaselineShapeConn) QueryContext(
	_ context.Context,
	query string,
	args []driver.NamedValue,
) (driver.Rows, error) {
	var value driver.Value = int64(1)
	switch {
	case strings.Contains(query, "pg_get_indexdef"):
		if len(args) < 2 {
			return nil, fmt.Errorf("index shape query args=%v", args)
		}
		indexName, _ := args[1].Value.(string)
		definition, ok := planDataIndexDefinitionFor(indexName)
		if !ok {
			return nil, fmt.Errorf("unexpected plan index %q", indexName)
		}
		if indexName == "plan_index_drop_idx" {
			definition.Columns = "index_drop_key"
		}
		value = "CREATE INDEX " + definition.Name +
			" ON gsbench.plan_data USING btree (" + definition.Columns + ")"
	case strings.Contains(query, "plan_index_shape_bad_idx"):
		value = int64(0)
	}
	return &planBaselineShapeRows{value: value}, nil
}

type planBaselineShapeRows struct {
	value driver.Value
	read  bool
}

func (*planBaselineShapeRows) Columns() []string { return []string{"count"} }
func (*planBaselineShapeRows) Close() error      { return nil }
func (r *planBaselineShapeRows) Next(dest []driver.Value) error {
	if r.read {
		return io.EOF
	}
	r.read = true
	dest[0] = r.value
	return nil
}

var planBaselineShapeDriverSequence atomic.Uint64

func TestRepairPlanBaselineRecreatesSameNamedIndexWithWrongColumnShape(t *testing.T) {
	var executed []string
	driverName := fmt.Sprintf(
		"gsbench-plan-baseline-shape-%d",
		planBaselineShapeDriverSequence.Add(1),
	)
	sql.Register(driverName, planBaselineShapeDriver{executed: &executed})
	pool, err := sql.Open(driverName, "")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	dbCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db := &Database{
		ctx:    dbCtx,
		cancel: cancel,
		pool:   pool,
		tagged: map[*TaggedConn]struct{}{},
	}

	results, err := RepairPlanBaseline(context.Background(), db, "gsbench")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(executed, "\n")
	if !strings.Contains(joined, "DROP INDEX gsbench.plan_index_drop_idx") {
		t.Fatalf("wrong-shaped same-name index was not dropped:\n%s", joined)
	}
	if !strings.Contains(
		joined,
		"CREATE INDEX plan_index_drop_idx ON gsbench.plan_data (index_drop_key,dist_key,id)",
	) {
		t.Fatalf("wrong-shaped same-name index was not recreated with baseline columns:\n%s", joined)
	}
	for _, result := range results {
		if result.Target == "plan_index_drop_idx" && result.Status == "ALREADY_OK" {
			t.Fatalf("wrong-shaped index was reported healthy: %+v", results)
		}
	}
}
