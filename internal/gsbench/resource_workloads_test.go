package gsbench

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestResourceWorkloadSQLUsesQuotedAllowlistedSchema(t *testing.T) {
	workload, err := ResourceWorkloadFor(201, "select", centralizedFixture())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(workload.Statement, `"select".sort_data`) {
		t.Fatalf("sort workload did not quote its schema: %s", workload.Statement)
	}
	if _, err := ResourceWorkloadFor(201, "unsafe-name", centralizedFixture()); err == nil {
		t.Fatal("unsafe schema was accepted")
	}
}

func TestDistributedStreamScenariosRetainOptionalNamedStreamEvidence(t *testing.T) {
	missing := verifyResourceWorkload(332, WorkerSnapshot{Operations: 1}, resourceEvidence{})
	if missing.Outcome != OutcomeSuccess {
		t.Fatalf("successful shuffle traffic was downgraded without optional REDISTRIBUTE evidence: %+v", missing)
	}
	var missingStream *Evidence
	for index := range missing.Evidence {
		if missing.Evidence[index].Metric == "required_redistribute_stream" {
			missingStream = &missing.Evidence[index]
			break
		}
	}
	if missingStream == nil || missingStream.Available {
		t.Fatalf("missing REDISTRIBUTE evidence was not retained as unavailable: %+v", missing.Evidence)
	}
	verified := verifyResourceWorkload(332, WorkerSnapshot{Operations: 1}, resourceEvidence{
		plan: "Streaming(type: REDISTRIBUTE)", node: "dn_1", streamBytes: 1024,
	})
	if verified.Outcome != OutcomeSuccess {
		t.Fatalf("shuffle with direct stream evidence failed: %+v", verified)
	}
}

func TestSuccessfulResourceTrafficDoesNotDegradeWithoutResourceMetric(t *testing.T) {
	result := verifyResourceWorkload(201, WorkerSnapshot{
		Operations: 169,
		Errors:     0,
		Active:     8,
	}, resourceEvidence{})
	if result.Outcome != OutcomeSuccess {
		t.Fatalf("successful resource traffic outcome=%s, want SUCCESS: %+v", result.Outcome, result)
	}
	if !strings.Contains(result.Message, "169 operations") {
		t.Fatalf("successful resource traffic message does not report operations: %q", result.Message)
	}
}

func TestResourceTrafficWithNoOperationsDoesNotSucceed(t *testing.T) {
	result := verifyResourceWorkload(201, WorkerSnapshot{}, resourceEvidence{})
	if result.Outcome == OutcomeSuccess {
		t.Fatalf("zero-operation resource workload succeeded: %+v", result)
	}
}

func TestOptionalDistributedStreamObservationDoesNotBlockTrafficPreparation(t *testing.T) {
	cfg, err := LoadConfig(writeTestConfig(t, minimalConfig()), Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := sql.Open(benchDriverName, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.Close(); err != nil {
		t.Fatal(err)
	}
	dbContext, cancel := context.WithCancel(context.Background())
	defer cancel()
	scenario := newResourceScenario(332, "network_distributed_shuffle")
	err = scenario.Prepare(context.Background(), &Runtime{
		RunID:  "run-1",
		Config: cfg,
		Environment: Environment{
			Product:   ProductGaussDB,
			Topology:  TopologyDistributed,
			Supported: true,
			Nodes: []Node{{
				Name: "dn-1",
				Role: NodeRoleDNPrimary,
			}},
		},
		Database: &Database{
			cfg:    cfg,
			ctx:    dbContext,
			pool:   pool,
			tagged: map[*TaggedConn]struct{}{},
		},
	})
	if err != nil {
		t.Fatalf("optional stream observation blocked workload preparation: %v", err)
	}
	if scenario.workers == nil {
		t.Fatal("workload was not prepared after optional stream observation failed")
	}
	if err := scenario.Stop(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
}

func TestResourceFactoriesBuildApprovedCodesAndKeepDeferredCodesAbsent(t *testing.T) {
	factories := ResourceScenarioFactories()
	for _, code := range []ScenarioCode{
		201, 202, 203, 204, 205, 207, 208,
		301, 302, 303, 304, 321, 322, 331, 332, 333,
		403, 404,
	} {
		factory := factories[code]
		if factory == nil {
			t.Fatalf("missing resource factory %d", code)
		}
		scenario, err := factory(DefaultScenarioCatalog().MustCode(code), distributedFixture())
		if err != nil {
			t.Fatalf("factory %d: %v", code, err)
		}
		if scenario.Code() != code {
			t.Fatalf("factory %d built code %d", code, scenario.Code())
		}
	}
	for _, code := range []ScenarioCode{206, 209, 305, 341, 342, 343, 405} {
		if factories[code] != nil {
			t.Fatalf("deferred resource factory %d was registered", code)
		}
	}
}

func TestComplexPoolerScenarioStaysCataloguedButUnregistered(t *testing.T) {
	definition := DefaultScenarioCatalog().MustCode(405)
	if len(definition.AppliesTo) != 1 || definition.AppliesTo[0] != EnvironmentDistributedGaussDB {
		t.Fatalf("405 applicability=%v", definition.AppliesTo)
	}
	if len(definition.Requires) != 1 || definition.Requires[0] != RequirementPoolerViews {
		t.Fatalf("405 requirements=%v", definition.Requires)
	}
	if ResourceScenarioFactories()[405] != nil {
		t.Fatal("complex pooler scenario is registered in resource factories")
	}
	if DefaultScenarioFactories()[405] != nil {
		t.Fatal("complex pooler scenario is registered in default factories")
	}
}

func TestPlanCachePrepareDeclaresEveryBoundParameter(t *testing.T) {
	statement, err := ResourceWorkloadFor(204, "gsbench", centralizedFixture())
	if err != nil {
		t.Fatal(err)
	}
	prepared := resourcePrepareStatement("run-1", 7, statement.Statement)
	if !strings.Contains(prepared, "(bigint,bigint)") {
		t.Fatalf("prepared statement does not declare its two bind parameters: %s", prepared)
	}
}

func TestAggregateWorkloadsCastNumericResultsAwayFromDriverBinaryNumeric(t *testing.T) {
	for _, code := range []ScenarioCode{203, 301, 304, 331, 332, 333} {
		workload, err := ResourceWorkloadFor(code, "gsbench", centralizedFixture())
		if err != nil {
			t.Fatal(err)
		}
		for _, statement := range []string{workload.Statement, workload.PlanStatement} {
			upper := strings.ToUpper(statement)
			if !strings.Contains(
				upper,
				"CAST(SUM(",
			) || !strings.Contains(
				upper,
				" AS VARCHAR(128))",
			) {
				t.Fatalf(
					"workload %03d leaves a driver-unsafe numeric sum:\n%s",
					code,
					statement,
				)
			}
			if (code == 203 || code == 301) && !strings.Contains(
				upper,
				"CAST(AVG(QUANTITY) AS VARCHAR(128))",
			) {
				t.Fatalf(
					"workload %03d leaves a driver-unsafe numeric average:\n%s",
					code,
					statement,
				)
			}
			if (code == 203 || code == 301 || code == 331 || code == 332) &&
				!strings.Contains(
					upper,
					"CAST(COUNT(",
				) {
				t.Fatalf(
					"workload %03d leaves a driver-unsafe count:\n%s",
					code,
					statement,
				)
			}
		}
	}
}

func TestPlanCacheAllocationRotatesWithinPerSessionLimit(t *testing.T) {
	statement, err := ResourceWorkloadFor(204, "gsbench", centralizedFixture())
	if err != nil {
		t.Fatal(err)
	}
	initial := resourcePlanCacheStatements(
		"run-1",
		3,
		resourcePreparedStatementLimit,
		statement.Statement,
	)
	if len(initial) != 1 || strings.Contains(initial[0], "DEALLOCATE") {
		t.Fatalf("last initial allocation=%v", initial)
	}
	rotated := resourcePlanCacheStatements(
		"run-1",
		3,
		resourcePreparedStatementLimit+1,
		statement.Statement,
	)
	if len(rotated) != 2 ||
		!strings.HasPrefix(rotated[0], "DEALLOCATE ") ||
		!strings.HasPrefix(rotated[1], "PREPARE ") {
		t.Fatalf("rotated allocation=%v", rotated)
	}
	wantName := resourcePreparedStatementName("run-1", 3, 1)
	if !strings.Contains(rotated[0], wantName) ||
		!strings.Contains(rotated[1], wantName) {
		t.Fatalf("rotated allocation does not reuse bounded slot %q: %v", wantName, rotated)
	}
}

func TestCursorAllocationStopsDeclaringAfterPerSessionLimit(t *testing.T) {
	statement, err := ResourceWorkloadFor(205, "gsbench", centralizedFixture())
	if err != nil {
		t.Fatal(err)
	}
	initial := resourceCursorStatements(
		4,
		resourceCursorLimit,
		statement.Statement,
	)
	if len(initial) != 2 ||
		!strings.HasPrefix(initial[0], "DECLARE ") ||
		!strings.HasPrefix(initial[1], "FETCH 1 FROM ") {
		t.Fatalf("last initial cursor allocation=%v", initial)
	}
	reused := resourceCursorStatements(
		4,
		resourceCursorLimit+1,
		statement.Statement,
	)
	if len(reused) != 1 || !strings.HasPrefix(reused[0], "FETCH 1 FROM ") {
		t.Fatalf("bounded cursor reuse=%v", reused)
	}
	wantName := resourceCursorName(4, 1)
	if !strings.Contains(reused[0], wantName) {
		t.Fatalf("bounded cursor reuse does not target slot %q: %v", wantName, reused)
	}
}

func TestApprovedResourceWorkloadsHaveBoundedSQLAndOwnedSessionCleanup(t *testing.T) {
	for _, code := range []ScenarioCode{201, 202, 203, 204, 205, 207, 208, 301, 302, 303, 304, 321, 322, 331, 332, 333, 403, 404} {
		workload, err := ResourceWorkloadFor(code, "gsbench", distributedFixture())
		if err != nil || workload.Statement == "" {
			t.Fatalf("workload %03d: %+v err=%v", code, workload, err)
		}
	}
	spill, _ := ResourceWorkloadFor(304, "gsbench", centralizedFixture())
	if spill.Setup != "SET work_mem='64kB'" || spill.Cleanup != "RESET work_mem" {
		t.Fatalf("spill session ownership=%+v", spill)
	}
	ingress, _ := ResourceWorkloadFor(322, "gsbench", centralizedFixture())
	if !strings.Contains(ingress.Statement, "network_ingress(run_id,dist_key,seq,payload)") {
		t.Fatalf("ingress is not a client parameterized insert: %s", ingress.Statement)
	}
}

func TestThreadPoolQueueUsesCancellableSleepInsteadOfUnboundedJoin(t *testing.T) {
	workload, err := ResourceWorkloadFor(
		404,
		"gsbench",
		centralizedFixture(),
	)
	if err != nil {
		t.Fatal(err)
	}
	upper := strings.ToUpper(workload.Statement)
	if !strings.Contains(upper, "PG_SLEEP(1)") ||
		!strings.Contains(workload.Statement, "$1") {
		t.Fatalf("404 is not a bounded parameterized sleep: %s", workload.Statement)
	}
	if strings.Contains(upper, " JOIN ") ||
		strings.Contains(upper, "FACT_SALES") {
		t.Fatalf("404 retained the unbounded fact-table join: %s", workload.Statement)
	}
}

func TestNetworkEgressCastsNumericColumnsForOpenGaussRowDecoding(t *testing.T) {
	workload, err := ResourceWorkloadFor(
		321,
		"gsbench",
		centralizedFixture(),
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, column := range []string{
		"id", "customer_id", "product_id", "store_id", "amount",
	} {
		want := "CAST(" + column + " AS VARCHAR(128))"
		if !strings.Contains(workload.Statement, want) {
			t.Fatalf("321 does not cast %s for connector-safe decoding: %s", column, workload.Statement)
		}
		if !strings.Contains(workload.PlanStatement, want) {
			t.Fatalf("321 plan SQL does not mirror %s cast: %s", column, workload.PlanStatement)
		}
	}
	if !strings.Contains(workload.Statement, ",payload FROM") {
		t.Fatalf("321 dropped the payload needed to generate egress traffic: %s", workload.Statement)
	}
}

func TestRegisteredResourceWorkloadsSeparateBoundExecutionSQLFromLiteralPlanSQL(t *testing.T) {
	registered := []ScenarioCode{
		201, 202, 203, 204, 205, 207, 208,
		301, 302, 303, 304, 321, 322, 331, 332, 333, 403, 404,
	}
	for _, code := range registered {
		workload, err := ResourceWorkloadFor(code, "gsbench", distributedFixture())
		if err != nil {
			t.Fatalf("workload %03d: %v", code, err)
		}
		planField := reflect.ValueOf(workload).FieldByName("PlanStatement")
		if !planField.IsValid() || planField.Kind() != reflect.String {
			t.Fatalf("workload %03d has no PlanStatement contract", code)
		}
		planStatement := planField.String()
		if strings.TrimSpace(planStatement) == "" {
			t.Fatalf("workload %03d has an empty PlanStatement", code)
		}
		if workloadBindMarkerRE.MatchString(planStatement) {
			t.Fatalf("workload %03d plan SQL contains a bind marker: %s", code, planStatement)
		}
	}

	for _, code := range []ScenarioCode{
		201, 203, 204, 205, 208,
		301, 302, 303, 321, 322, 404,
	} {
		workload, err := ResourceWorkloadFor(code, "gsbench", centralizedFixture())
		if err != nil {
			t.Fatalf("workload %03d: %v", code, err)
		}
		if !workloadBindMarkerRE.MatchString(workload.Statement) {
			t.Fatalf("workload %03d execution SQL lost its bind marker: %s", code, workload.Statement)
		}
	}
}

func TestMemoryWorkloadsUseBoundedSortDataWorkingSets(t *testing.T) {
	sortWorkload, err := ResourceWorkloadFor(201, "gsbench", centralizedFixture())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sortWorkload.Statement, `"gsbench".sort_data`) ||
		!strings.Contains(sortWorkload.Statement, "BETWEEN $1 AND $2") ||
		!strings.Contains(strings.ToUpper(sortWorkload.Statement), "ORDER BY") {
		t.Fatalf("201 is not a bounded sort_data sort: %s", sortWorkload.Statement)
	}

	hashWorkload, err := ResourceWorkloadFor(202, "gsbench", centralizedFixture())
	if err != nil {
		t.Fatal(err)
	}
	hashSQL := strings.ToUpper(hashWorkload.Statement)
	if !strings.Contains(hashWorkload.Statement, `"gsbench".sort_data`) ||
		strings.Count(hashWorkload.Statement, "BETWEEN $1 AND $2") < 2 ||
		!strings.Contains(hashSQL, " JOIN ") ||
		!strings.Contains(hashSQL, " GROUP BY ") {
		t.Fatalf("202 is not a bounded sort_data hash working set: %s", hashWorkload.Statement)
	}
	if strings.Contains(hashSQL, "FACT_SALES F1 JOIN") ||
		strings.Contains(hashSQL, "FACT_SALES F2") {
		t.Fatalf("202 retained the unbounded fact_sales self-join: %s", hashWorkload.Statement)
	}

	for _, workload := range []ResourceWorkload{sortWorkload, hashWorkload} {
		value := reflect.ValueOf(workload)
		workers := value.FieldByName("Workers")
		rows := value.FieldByName("Rows")
		if !workers.IsValid() || workers.Kind() != reflect.Int || workers.Int() != 8 {
			t.Fatalf("workload %03d default workers=%v, want 8", workload.Code, workers)
		}
		if !rows.IsValid() || rows.Kind() != reflect.Int || rows.Int() != 100000 {
			t.Fatalf("workload %03d default rows=%v, want 100000", workload.Code, rows)
		}
		if workload.Setup != "SET work_mem='128MB'" {
			t.Fatalf("workload %03d setup=%q, want 128MB work_mem", workload.Code, workload.Setup)
		}
	}
}

func TestResourceEvidenceIncludesWorkerCountsAndFailsOnExecutionErrors(t *testing.T) {
	result := verifyResourceWorkload(201, WorkerSnapshot{
		Operations: 7,
		Errors:     2,
		Active:     3,
	}, resourceEvidence{})
	metrics := map[string]float64{}
	for _, evidence := range result.Evidence {
		metrics[evidence.Metric] = evidence.Actual
	}
	for metric, want := range map[string]float64{
		"operations":     7,
		"errors":         2,
		"active_workers": 3,
	} {
		if got, ok := metrics[metric]; !ok || got != want {
			t.Fatalf("%s evidence=%v, want %.0f; all=%+v", metric, got, want, result.Evidence)
		}
	}
	if result.Outcome != OutcomeFailed {
		t.Fatalf("resource errors were masked by outcome %s: %+v", result.Outcome, result)
	}
}

func TestConfiguredMemoryWorkloadControlsRowsWorkMemAndRampWorkers(t *testing.T) {
	cfg, err := LoadConfig(writeTestConfig(t, minimalConfig()+`
[scenario.memory_workmem_sort]
workers = 3
rows = 50000
work_mem = 96MB
`), Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	runtime := &Runtime{
		Config:      cfg,
		Environment: centralizedFixture(),
	}
	workload, err := configuredResourceWorkloadFor(runtime, 201)
	if err != nil {
		t.Fatal(err)
	}
	if workload.Workers != 3 || workload.Rows != 50000 ||
		workload.Setup != "SET work_mem='96MB'" {
		t.Fatalf("configured workload=%+v", workload)
	}
	if !strings.Contains(workload.PlanStatement, "BETWEEN 1 AND 50000") {
		t.Fatalf("configured plan does not use the bounded row count: %s", workload.PlanStatement)
	}

	groupContext, cancel := context.WithCancel(context.Background())
	defer cancel()
	scenario := newResourceScenario(201, "memory_workmem_sort")
	scenario.workload = workload
	scenario.workers = &sqlWorkload{group: NewWorkerGroup(
		groupContext,
		cfg.Safety.MaxWorkers,
		func(ctx context.Context, _ int) error {
			<-ctx.Done()
			return ctx.Err()
		},
	)}
	if err := scenario.Ramp(context.Background(), runtime); err != nil {
		t.Fatal(err)
	}
	if got := scenario.workers.Target(); got != 3 {
		t.Fatalf("configured ramp workers=%d, want 3", got)
	}
	if err := scenario.workers.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestResourceWorkloadPreservesFirstExecutionErrorInEvidenceAndStopResult(t *testing.T) {
	first := errors.New("relation sort_data does not exist")
	second := errors.New("connection reset after execution failure")
	recorded := preserveFirstResourceExecutionError(nil, context.Canceled)
	recorded = preserveFirstResourceExecutionError(recorded, first)
	recorded = preserveFirstResourceExecutionError(recorded, second)
	recorded = preserveFirstResourceExecutionError(recorded, context.Canceled)
	if !errors.Is(recorded, first) {
		t.Fatalf("preserved error=%v, want first execution error %v", recorded, first)
	}

	evidence := resourceEvidenceWithExecutionError(resourceEvidence{}, recorded)
	result := verifyResourceWorkload(201, WorkerSnapshot{
		Operations: 1,
		Errors:     2,
		Active:     1,
	}, evidence)
	var errorEvidence *Evidence
	for index := range result.Evidence {
		if result.Evidence[index].Metric == "errors" {
			errorEvidence = &result.Evidence[index]
			break
		}
	}
	if errorEvidence == nil ||
		errorEvidence.Details["first_execution_error"] != first.Error() {
		t.Fatalf("first execution error evidence=%+v", errorEvidence)
	}
	if got := preferResourceExecutionError(recorded, context.Canceled); !errors.Is(got, first) {
		t.Fatalf("stop result=%v, want first execution error %v", got, first)
	}
}

func TestCanceledOperationContextDoesNotRecordDriverCancellationAsExecutionError(t *testing.T) {
	operationContext, cancel := context.WithCancel(context.Background())
	cancel()
	for _, shutdownError := range []error{
		errors.New("pq: canceling statement due to user request"),
		driver.ErrBadConn,
		sql.ErrConnDone,
		errors.New("pq: unexpected message 'E'; expected ReadyForQuery"),
	} {
		if got := preserveFirstResourceExecutionErrorForContext(
			nil,
			operationContext,
			shutdownError,
		); got != nil {
			t.Fatalf(
				"normal stop error %v was recorded as an execution error: %v",
				shutdownError,
				got,
			)
		}
	}
	realExecutionError := errors.New("relation sort_data does not exist")
	if got := preserveFirstResourceExecutionErrorForContext(
		nil,
		operationContext,
		realExecutionError,
	); !errors.Is(got, realExecutionError) {
		t.Fatalf("real execution error was lost during concurrent Stop: %v", got)
	}
}

func TestExpiredRunContextDoesNotRecordDriverCancellationAsExecutionError(t *testing.T) {
	runContext, cancel := context.WithTimeout(
		context.Background(),
		time.Nanosecond,
	)
	defer cancel()
	<-runContext.Done()
	driverCancellation := errors.New(
		"pq: canceling statement due to user request",
	)
	if got := preserveFirstResourceExecutionErrorForContext(
		nil,
		runContext,
		driverCancellation,
	); got != nil {
		t.Fatalf(
			"normal run deadline cancellation was recorded as an execution error: %v",
			got,
		)
	}
	deadlineError := fmt.Errorf(
		"connect tagged session: %w",
		context.DeadlineExceeded,
	)
	if got := preserveFirstResourceExecutionErrorForContext(
		nil,
		runContext,
		deadlineError,
	); got != nil {
		t.Fatalf(
			"normal run deadline connection error was recorded as an execution error: %v",
			got,
		)
	}

	liveWorkerContext := context.Background()
	if got := preserveFirstResourceExecutionErrorForContext(
		nil,
		liveWorkerContext,
		driverCancellation,
	); !errors.Is(got, driverCancellation) {
		t.Fatalf(
			"query-timeout cancellation with a live worker context was lost: %v",
			got,
		)
	}
	if got := preserveFirstResourceExecutionErrorForContext(
		nil,
		liveWorkerContext,
		deadlineError,
	); !errors.Is(got, context.DeadlineExceeded) {
		t.Fatalf(
			"connection timeout with a live worker context was lost: %v",
			got,
		)
	}
	liveProtocolError := errors.New(
		"pq: unexpected message 'E'; expected ReadyForQuery",
	)
	if got := preserveFirstResourceExecutionErrorForContext(
		nil,
		liveWorkerContext,
		liveProtocolError,
	); !errors.Is(got, liveProtocolError) {
		t.Fatalf(
			"live driver protocol error was lost: %v",
			got,
		)
	}
	if got := preserveFirstResourceExecutionErrorForContext(
		nil,
		liveWorkerContext,
		driver.ErrBadConn,
	); !errors.Is(got, driver.ErrBadConn) {
		t.Fatalf(
			"live bad-connection error was lost: %v",
			got,
		)
	}
}

func TestResourceWorkerTracksErrorsBeforeTheSQLOperationStarts(t *testing.T) {
	scenario := newResourceScenario(207, "memory_total_pressure")
	connectionError := errors.New("connect tagged session: too many clients")
	work := scenario.trackWorkerErrors(
		func(context.Context, int) error {
			return connectionError
		},
	)
	if got := work(context.Background(), 0); !errors.Is(got, connectionError) {
		t.Fatalf("tracked worker error=%v, want %v", got, connectionError)
	}
	if got := scenario.firstExecutionError(); !errors.Is(got, connectionError) {
		t.Fatalf(
			"connection failure before SQL operation was not preserved: %v",
			got,
		)
	}
}

func TestCompositeResourceSnapshotIncludesChildErrorsActiveWorkersAndFirstError(t *testing.T) {
	firstError := errors.New("child sort failed")
	first := newResourceScenario(201, "sort")
	first.workers = &sqlWorkload{group: NewWorkerGroup(
		context.Background(),
		8,
		func(context.Context, int) error { return nil },
	)}
	first.workers.group.operations.Store(4)
	first.workers.group.errors.Store(2)
	first.workers.group.active.Store(3)
	first.executionError = firstError

	second := newResourceScenario(202, "hash")
	second.workers = &sqlWorkload{group: NewWorkerGroup(
		context.Background(),
		8,
		func(context.Context, int) error { return nil },
	)}
	second.workers.group.operations.Store(5)
	second.workers.group.errors.Store(1)
	second.workers.group.active.Store(2)
	second.executionError = errors.New("later child hash failed")

	snapshot, evidence := aggregateResourceScenarios(
		[]*resourceScenario{first, second},
	)
	if snapshot.Operations != 9 || snapshot.Errors != 3 || snapshot.Active != 5 {
		t.Fatalf("aggregate snapshot=%+v", snapshot)
	}
	if evidence.firstExecutionError != firstError.Error() {
		t.Fatalf("aggregate first execution error=%q, want %q", evidence.firstExecutionError, firstError)
	}
}
