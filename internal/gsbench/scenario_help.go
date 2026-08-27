package gsbench

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

// ScenarioGuide is the explicit publication boundary for operator-facing
// help. Cataloged or runnable does not mean individually optimized.
type ScenarioGuide struct {
	Code       ScenarioCode
	Name       string
	Summary    string
	Usage      string
	Sessions   string
	Duration   string
	Method     string
	Success    string
	Interrupt  string
	ConfigKey  string
	HolderMode string
	WaiterMode string
}

func optimizedScenarioCodes() []ScenarioCode {
	codes := []ScenarioCode{
		101, 102, 103,
		201, 202, 203, 204, 205, 207, 208,
		401, 402,
	}
	for code := ScenarioCode(501); code <= 510; code++ {
		codes = append(codes, code)
	}
	for code := ScenarioCode(520); code <= 540; code++ {
		codes = append(codes, code)
	}
	codes = append(codes, 601, 602)
	return codes
}

func optimizedLockScenarioCodes() []ScenarioCode {
	codes := make([]ScenarioCode, 0, 31)
	for _, code := range optimizedScenarioCodes() {
		if isOptimizedLockScenario(code) {
			codes = append(codes, code)
		}
	}
	return codes
}

func optimizedScenarioDefinitions() []ScenarioDefinition {
	catalog := DefaultScenarioCatalog()
	definitions := make([]ScenarioDefinition, 0, 45)
	for _, code := range optimizedScenarioCodes() {
		definition, err := catalog.LookupCode(code)
		if err == nil {
			definitions = append(definitions, definition)
		}
	}
	return definitions
}

func optimizedScenarioGuides() map[ScenarioCode]ScenarioGuide {
	direct := func(
		code ScenarioCode,
		name, summary, method, holder, waiter, config string,
	) ScenarioGuide {
		return ScenarioGuide{
			Code: code, Name: name, Summary: summary,
			Usage: fmt.Sprintf(
				"gsbench run %03d --sessions 3 --duration 30s",
				code,
			),
			Sessions:   "1 holder + sessions-1 waiters; control and evidence connections are not counted",
			Duration:   "hold time after every expected direct waiter edge is observed",
			Method:     method,
			Success:    "every waiter has a direct run-owned relation-lock edge with the exact holder and waiter modes",
			Interrupt:  "Ctrl+C exits immediately; disconnect rolls back uncommitted transactions and releases locks; no background cleanup",
			ConfigKey:  config,
			HolderMode: holder, WaiterMode: waiter,
		}
	}
	guides := map[ScenarioCode]ScenarioGuide{
		101: {
			Code: 101, Name: "tp_cpu", Summary: "fixed-concurrency transactional CPU workload",
			Usage: "gsbench run 101 --workers 8 --duration 1m", Sessions: "--workers tagged sessions execute TP transactions after one start barrier",
			Duration: "starts after every worker session is ready", Method: "point reads, committed balance updates, and periodic benchmark order inserts",
			Success: "started and peak-active workers equal the target, operations are positive, and errors are zero", Interrupt: "Ctrl+C cancels workers and closes tagged sessions",
			ConfigKey: "scenario.tp_cpu.workers",
		},
		102: {
			Code: 102, Name: "ap_cpu", Summary: "fixed-concurrency analytical CPU workload",
			Usage: "gsbench run 102 --workers 4 --duration 1m", Sessions: "--workers tagged sessions execute the calibrated AP scan workload",
			Duration: "starts after every worker session is ready", Method: "large scan, join, aggregate, and sort queries over benchmark data",
			Success: "all requested AP workers remain active, operations are positive, and errors are zero", Interrupt: "Ctrl+C cancels queries and closes tagged sessions",
			ConfigKey: "scenario.ap_cpu.workers and scenario.ap_cpu.scan_rows",
		},
		103: {
			Code: 103, Name: "mixed_cpu", Summary: "synchronized TP and AP CPU workload",
			Usage: "gsbench run 103 --tp-workers 8 --ap-workers 2 --duration 1m", Sessions: "TP and AP worker counts are independent and their sum is total workload sessions",
			Duration: "starts after both lanes are fully ready", Method: "the optimized 101 and 102 lanes share one start barrier",
			Success: "both lane targets are reached with positive operations and zero errors", Interrupt: "Ctrl+C cancels both lanes and closes tagged sessions",
			ConfigKey: "scenario.mixed_cpu.tp_workers, ap_workers, and scan_rows",
		},
		201: {
			Code: 201, Name: "memory_workmem_sort", Summary: "calibrated in-memory Sort allocation",
			Usage: "gsbench run 201 --workers 2 --work-mem 256MB --duration 1m", Sessions: "--workers is the exact number of Sort-holding tagged sessions",
			Duration: "starts after every calibrated Sort cursor has allocated memory", Method: "EXPLAIN ANALYZE calibrates a non-spilling Sort to 70%..97% of work_mem, then cursors hold it",
			Success: "the Sort plan, memory range, exact workers, duration, operations, and zero errors are proven", Interrupt: "Ctrl+C closes cursors, rolls back transactions, and disconnects sessions",
			ConfigKey: "scenario.memory_workmem_sort.workers and work_mem",
		},
		202: {
			Code: 202, Name: "memory_workmem_hash", Summary: "calibrated single-batch Hash allocation",
			Usage: "gsbench run 202 --workers 2 --work-mem 256MB --duration 1m", Sessions: "--workers is the exact number of Hash-holding tagged sessions",
			Duration: "starts after every calibrated Hash cursor has allocated memory", Method: "a forced Hash plan is calibrated without multi-batch spill, then cursors hold it",
			Success: "the Hash plan, single-batch memory, exact workers, duration, operations, and zero errors are proven", Interrupt: "Ctrl+C closes cursors, rolls back transactions, and disconnects sessions",
			ConfigKey: "scenario.memory_workmem_hash.workers and work_mem",
		},
		203: {
			Code: 203, Name: "memory_sharedbuffer_churn", Summary: "working-set churn in shared buffers",
			Usage: "gsbench run 203 --workers 1 --duration 2m", Sessions: "--workers is the number of concurrent rotating scan sessions; control and evidence connections are not counted",
			Duration: "starts after all scan workers are ready", Method: "query_dop=1 EXPLAIN ANALYZE BUFFERS rotates payload-touch sequential scans over fact_sales, sort_data, and plan_data beyond shared_buffers",
			Success: "working-set size, sequential plans, exact workers, positive statement-local shared reads, operations, and zero errors are proven", Interrupt: "Ctrl+C immediately cancels scans and disconnects; buffer contents recover naturally",
			ConfigKey: "scenario.memory_sharedbuffer_churn.workers",
		},
		204: {
			Code: 204, Name: "memory_plancache_growth", Summary: "run-owned session plan-cache growth",
			Usage: "gsbench run 204 --sessions 2 --plans-per-session 256 --duration 2m", Sessions: "long-lived plan-owner sessions; plans-per-session applies independently to each session",
			Duration: "hold time after every prepared plan has been created and executed", Method: "unique prepared plans are retained in isolated session caches and never globally cleared",
			Success: "exact plan count and a positive run-owned plan/session memory delta are proven", Interrupt: "Ctrl+C immediately disconnects sessions and releases their prepared plans",
			ConfigKey: "scenario.memory_plancache_growth.sessions and plans_per_session",
		},
		205: {
			Code: 205, Name: "memory_session_context_growth", Summary: "Portal and session-context growth",
			Usage: "gsbench run 205 --sessions 2 --cursors-per-session 256 --duration 2m", Sessions: "long-lived transaction sessions; cursors-per-session applies independently to each session",
			Duration: "hold time after every cursor has fetched one row and allocated its Portal context", Method: "each session retains one transaction and an exact set of NO SCROLL cursors",
			Success: "exact cursor count and a positive run-owned session-memory delta are proven", Interrupt: "Ctrl+C immediately disconnects; the database rolls back transactions and releases cursors",
			ConfigKey: "scenario.memory_session_context_growth.sessions and cursors_per_session",
		},
		207: {
			Code: 207, Name: "memory_total_pressure", Summary: "fixed four-consumer total memory pressure",
			Usage: "gsbench run 207 --sessions 4 --work-mem 64MB --plans-per-session 64 --cursors-per-session 64 --duration 2m", Sessions: "total sessions are distributed across Sort, Hash, Plan, and Cursor lanes; minimum 4",
			Duration: "starts after all four memory consumers are allocated and ready", Method: "four memory consumers hold calibrated operator, prepared-plan, and Portal memory with an 85% node guard",
			Success: "all lanes and their direct evidence exist and node dynamic/process memory grows below the guard", Interrupt: "Ctrl+C immediately disconnects all four lane types and releases run-owned memory",
			ConfigKey: "scenario.memory_total_pressure.sessions, work_mem, plans_per_session, and cursors_per_session",
		},
		208: {
			Code: 208, Name: "memory_retention", Summary: "quiet run-owned session-memory retention",
			Usage: "gsbench run 208 --sessions 2 --plans-per-session 256 --cursors-per-session 256 --duration 1m", Sessions: "sessions are split between plan and cursor holders and stay connected throughout the observation",
			Duration: "quiet observation window after allocation SQL stops; it is not allocation time", Method: "owned sessions retain prepared plans and cursors without issuing new allocation SQL",
			Success: "operations stay unchanged, sessions remain, and at least 80% of the attributable memory delta is retained", Interrupt: "Ctrl+C immediately disconnects sessions and releases retained contexts",
			ConfigKey: "scenario.memory_retention.sessions, plans_per_session, and cursors_per_session",
		},
		401: {
			Code: 401, Name: "connection_pool", Summary: "connection-capacity percentage hold",
			Usage: "gsbench run 401 --percent 80 --duration 1m", Sessions: "target sessions are calculated from detected available connection capacity",
			Duration: "starts after the requested connection target is established", Method: "tagged active, idle, and idle-in-transaction sessions are established in configured proportions",
			Success: "the exact target session count and requested state mix are observed", Interrupt: "Ctrl+C disconnects all tagged pool sessions",
			ConfigKey: "scenario.connection_pool.target_percent, idle_percent, and idle_in_transaction_percent",
		},
		402: {
			Code: 402, Name: "thread_pool", Summary: "real thread-pool utilization pressure",
			Usage: "gsbench run 402 --percent 80 --duration 1m", Sessions: "sessions are increased against detected thread-pool capacity; control connections are excluded",
			Duration: "starts after the observed thread-pool target is reached", Method: "tagged work is ramped using the real thread-pool status view",
			Success: "the requested utilization is observed from database thread-pool metrics", Interrupt: "Ctrl+C cancels workload and closes tagged sessions",
			ConfigKey: "scenario.thread_pool.target_percent",
		},
		501: {
			Code: 501, Name: "lock_row_chain", Summary: "independent row-lock wait chains",
			Usage:      "gsbench run 501 --sessions 10 --chain-depth 3 --duration 30s",
			Sessions:   "total workload sessions: 1 root holder + sessions-1 waiter nodes; nodes are split into branches whose maximum depth is chain-depth",
			Duration:   "hold time after every expected direct transaction-id wait edge and the requested maximum chain depth are observed",
			Method:     "each branch uses private lock_targets rows; every waiter first locks its own row and then requests its parent's row",
			Success:    "all sessions, all direct blocker-to-waiter edges, every branch length, and the requested chain depth are proven",
			Interrupt:  "Ctrl+C exits immediately; disconnect rolls back every chain transaction; no data cleanup",
			ConfigKey:  "scenario.lock_row_chain.sessions and scenario.lock_row_chain.chain_depth",
			HolderMode: "Exclusive", WaiterMode: "Share",
		},
		502: direct(502, "lock_table_exclusive", "AX blocks table readers", "transactional LOCK TABLE holder and SELECT waiters", "AccessExclusive", "AccessShare", "scenario.lock_table_exclusive.sessions"),
		503: direct(503, "lock_ddl_wait", "DML blocks DDL", "the first unique ALTER waits directly; each additional DDL transaction first requests the same AccessExclusive relation lock, then executes its unique ALTER after grant", "RowExclusive", "AccessExclusive", "scenario.lock_ddl_wait.sessions"),
		504: {
			Code: 504, Name: "lock_deadlock", Summary: "independent deterministic deadlock pairs",
			Usage:      "gsbench run 504 --sessions 2 --duration 10s",
			Sessions:   "total deadlock participants; even 2..10; pair count = sessions / 2",
			Duration:   "maximum time to establish every cycle and receive deadlock detection; exits early after proof",
			Method:     "each pair locks two private rows in opposite order and forms a two-edge cycle",
			Success:    "each pair has a two-edge cycle and exactly one SQLSTATE 40P01 victim",
			Interrupt:  "Ctrl+C exits immediately; disconnect rolls back every participant; no data cleanup",
			ConfigKey:  "scenario.lock_deadlock.sessions",
			HolderMode: "Exclusive", WaiterMode: "Share",
		},
		505: direct(505, "lock_ddl_blocks_dml", "uncommitted DDL blocks DML", "one uncommitted ALTER TABLE ADD COLUMN and UPDATE waiters", "AccessExclusive", "RowExclusive", "scenario.lock_ddl_blocks_dml.sessions"),
		506: direct(506, "lock_select_blocks_ddl", "SELECT transaction blocks DDL", "the first unique ALTER waits directly; each additional DDL transaction first requests the same AccessExclusive relation lock, then executes its unique ALTER after grant", "AccessShare", "AccessExclusive", "scenario.lock_select_blocks_ddl.sessions"),
		507: {
			Code: 507, Name: "lock_vacuum_blocks_ddl", Summary: "real ordinary VACUUM blocks DDL",
			Usage:      "gsbench run 507 --sessions 2 --duration 30s",
			Sessions:   "1 VACUUM + sessions-1 DDL waiters; the temporary gate is not counted",
			Duration:   "hold time for the proven VACUUM SUE -> DDL AX wait; early VACUUM completion fails",
			Method:     "rearm vacuum_hold_targets, set session-local vacuum_cost_delay/vacuum_cost_limit, then use a temporary Share gate so VACUUM queues at SUE before DDL requests AX",
			Success:    "VACUUM owns ShareUpdateExclusive and every DDL waiter directly waits for it with AccessExclusive",
			Interrupt:  "Ctrl+C exits immediately; connections disappear, DDL rolls back, and the next run rearms vacuum_hold_targets",
			ConfigKey:  "scenario.lock_vacuum_blocks_ddl.sessions",
			HolderMode: "ShareUpdateExclusive", WaiterMode: "AccessExclusive",
		},
		508: direct(508, "lock_ddl_blocks_vacuum", "real uncommitted DDL blocks ordinary VACUUM", "one real uncommitted ALTER holder blocks each ordinary VACUUM at its relation-open AccessShare request before it can request ShareUpdateExclusive", "AccessExclusive", "AccessShare", "scenario.lock_ddl_blocks_vacuum.sessions"),
		509: direct(509, "lock_createindex_blocks_dml", "CREATE INDEX transaction blocks DML", "one uncommitted CREATE INDEX holder and UPDATE waiters", "Share", "RowExclusive", "scenario.lock_createindex_blocks_dml.sessions"),
		510: direct(510, "lock_dml_blocks_createindex", "DML blocks CREATE INDEX", "one uncommitted UPDATE holder and unique uncommitted CREATE INDEX waiters", "RowExclusive", "Share", "scenario.lock_dml_blocks_createindex.sessions"),
		601: {
			Code: 601, Name: "planchange_stats_target", Summary: "index-path fault and manual recovery plan",
			Usage: "gsbench run 601 init --worker 4 --duration 2m; gsbench run 601 fault; gsbench run 601 recover", Sessions: "init owns the exact fixed worker count; fault and recover use control sessions only",
			Duration: "init workload duration; fault and recover have no hold duration", Method: "three-phase workload, run-owned index fault, live-catalog state, and non-mutating recovery display",
			Success: "init workers run, fault state is proven from catalogs, and recover prints the exact inverse SQL", Interrupt: "Ctrl+C stops workload; after fault interruption run recover and verify live state",
			ConfigKey: "run duration plus --worker for init",
		},
		602: {
			Code: 602, Name: "planchange_stats_lookup", Summary: "stale lookup statistics and manual ANALYZE recovery",
			Usage: "gsbench run 602 init --worker 4 --duration 2m; gsbench run 602 fault; gsbench run 602 recover", Sessions: "init owns the exact fixed worker count; fault and recover use control sessions only",
			Duration: "init workload duration; fault and recover have no hold duration", Method: "three-phase workload creates stale low-cardinality statistics without retaining an n_distinct override",
			Success: "init runs, stale statistics are proven, and recover prints ANALYZE (plus RESET only after interrupted injection)", Interrupt: "Ctrl+C stops workload; after fault interruption run recover and verify live state",
			ConfigKey: "run duration plus --worker for init",
		},
	}
	for _, conflict := range TableLockConflictDefinitions() {
		guides[conflict.Code] = direct(
			conflict.Code,
			conflict.Name,
			fmt.Sprintf("%s holder blocks %s waiter", fullLockMode(conflict.Holder), fullLockMode(conflict.Waiter)),
			fmt.Sprintf("transactional LOCK TABLE in %s followed by %s waiters", fullLockMode(conflict.Holder), fullLockMode(conflict.Waiter)),
			fullLockMode(conflict.Holder),
			fullLockMode(conflict.Waiter),
			"scenario.lock_mode_matrix.sessions",
		)
	}
	return guides
}

func printHelp(w io.Writer, topic string) error {
	topic = strings.ToLower(strings.TrimSpace(topic))
	switch topic {
	case "", "help":
		printUsage(w)
		return nil
	case "run":
		_, _ = io.WriteString(w, "Run optimized lock scenarios:\n  gsbench run SCENARIO[,SCENARIO...] --sessions N --duration DURATION\n  --sessions is applied independently to each selected scenario.\n  Use gsbench help SCENARIO for its exact session layout and duration meaning.\n")
		return nil
	case "lock", "locks":
		return printLockHelp(w)
	case "memory", "mem":
		return printMemoryHelp(w)
	}
	guides := optimizedScenarioGuides()
	var guide ScenarioGuide
	found := false
	if number, err := strconv.ParseUint(topic, 10, 16); err == nil {
		guide, found = guides[ScenarioCode(number)]
	} else {
		for _, candidate := range guides {
			if candidate.Name == topic {
				guide, found = candidate, true
				break
			}
		}
	}
	if !found {
		return fmt.Errorf("no optimized help is published for scenario %q", topic)
	}
	printScenarioGuide(w, guide)
	return nil
}

func printLockHelp(w io.Writer) error {
	guides := optimizedScenarioGuides()
	codes := optimizedLockScenarioCodes()
	sort.Slice(codes, func(i, j int) bool { return codes[i] < codes[j] })
	_, _ = io.WriteString(w, "Individually optimized lock scenarios:\n")
	for index, code := range codes {
		guide := guides[code]
		if index != 0 {
			_, _ = io.WriteString(w, "\n")
		}
		printScenarioGuide(w, guide)
	}
	_, _ = io.WriteString(w, "\nThe same details are available with gsbench help SCENARIO.\n")
	return nil
}

func printMemoryHelp(w io.Writer) error {
	guides := optimizedScenarioGuides()
	codes := []ScenarioCode{201, 202, 203, 204, 205, 207, 208}
	_, _ = io.WriteString(w, "Individually optimized memory scenarios:\n")
	for index, code := range codes {
		if index != 0 {
			_, _ = io.WriteString(w, "\n")
		}
		printScenarioGuide(w, guides[code])
	}
	_, _ = io.WriteString(w, "\nThe same details are available with gsbench help SCENARIO.\n")
	return nil
}

func printScenarioGuide(w io.Writer, guide ScenarioGuide) {
	_, _ = fmt.Fprintf(w, "Scenario %03d: %s\nSummary: %s\nUsage: %s\nSessions: %s\nDuration: %s\nMethod: %s\nSuccess: %s\nCtrl+C: %s\nConfig: %s\n", guide.Code, guide.Name, guide.Summary, guide.Usage, guide.Sessions, guide.Duration, guide.Method, guide.Success, guide.Interrupt, guide.ConfigKey)
	if guide.HolderMode != "" || guide.WaiterMode != "" {
		_, _ = fmt.Fprintf(
			w,
			"Lock modes: holder=%s waiter=%s\n",
			guide.HolderMode,
			guide.WaiterMode,
		)
	}
}
