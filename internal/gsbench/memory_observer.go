package gsbench

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

const totalMemoryGuardPercent = 85.0

type MemoryTotals struct {
	Bytes   int64
	Objects int64
}

type NodeMemorySample struct {
	Node          string
	MaxProcessMB  float64
	ProcessUsedMB float64
	MaxDynamicMB  float64
	DynamicUsedMB float64
}

type SessionMemorySample struct {
	MemoryTotals
	Sessions  int64
	Available bool
}

type PlanCacheSample struct {
	MemoryTotals
	Available bool
}

type BufferIOSample struct {
	Reads             int64
	Hits              int64
	TableBytes        int64
	SharedBufferBytes int64
	Available         bool
}

type memoryObserver interface {
	Node(context.Context) ([]NodeMemorySample, error)
	Sessions(context.Context) (SessionMemorySample, error)
	TaggedSessions(context.Context) (int64, error)
	PlanCache(context.Context) (PlanCacheSample, error)
	BufferIO(context.Context) (BufferIOSample, error)
}

type databaseMemoryObserver struct {
	database *Database
	schema   string
	runID    string
}

func newDatabaseMemoryObserver(
	database *Database,
	schema string,
	runID string,
) (*databaseMemoryObserver, error) {
	if database == nil {
		return nil, fmt.Errorf("memory observer database is required")
	}
	if !identifierRE.MatchString(schema) {
		return nil, fmt.Errorf("unsafe memory observer schema %q", schema)
	}
	if _, _, err := TaggedSessionPredicate(runID); err != nil {
		return nil, err
	}
	return &databaseMemoryObserver{database: database, schema: schema, runID: runID}, nil
}

func memoryDelta(before, after MemoryTotals) MemoryTotals {
	result := MemoryTotals{
		Bytes:   after.Bytes - before.Bytes,
		Objects: after.Objects - before.Objects,
	}
	if result.Bytes < 0 {
		result.Bytes = 0
	}
	if result.Objects < 0 {
		result.Objects = 0
	}
	return result
}

func retainedMemoryPercent(baseline, allocated, retained int64) (float64, bool) {
	allocationDelta := allocated - baseline
	if allocationDelta <= 0 {
		return 0, false
	}
	retainedDelta := retained - baseline
	if retainedDelta < 0 {
		retainedDelta = 0
	}
	return float64(retainedDelta) * 100 / float64(allocationDelta), true
}

func memoryGuardExceeded(
	samples []NodeMemorySample,
	limit float64,
) (exceeded bool, hottestNode string, hottestPercent float64) {
	for _, sample := range samples {
		if sample.MaxDynamicMB <= 0 {
			continue
		}
		percent := sample.DynamicUsedMB * 100 / sample.MaxDynamicMB
		if hottestNode == "" || percent > hottestPercent {
			hottestNode = sample.Node
			hottestPercent = percent
		}
	}
	return hottestNode != "" && hottestPercent >= limit,
		hottestNode,
		hottestPercent
}

func (o *databaseMemoryObserver) Node(
	ctx context.Context,
) ([]NodeMemorySample, error) {
	queries := []string{
		"SELECT nodename,memorytype,memorymbytes FROM dbe_perf.global_memory_node_detail " +
			"WHERE memorytype IN ('max_process_memory','process_used_memory','max_dynamic_memory','dynamic_used_memory')",
		"SELECT nodename,memorytype,memorymbytes FROM dbe_perf.memory_node_detail " +
			"WHERE memorytype IN ('max_process_memory','process_used_memory','max_dynamic_memory','dynamic_used_memory')",
		"SELECT current_database()::text,memorytype,memorymbytes FROM pg_catalog.pv_total_memory_detail() " +
			"WHERE memorytype IN ('max_process_memory','process_used_memory','max_dynamic_memory','dynamic_used_memory')",
	}
	var attempts []error
	for _, query := range queries {
		rows, err := o.database.Query(ctx, query)
		if err != nil {
			attempts = append(attempts, err)
			continue
		}
		byNode := make(map[string]*NodeMemorySample)
		for rows.Next() {
			var node, kind string
			var value float64
			if err := rows.Scan(&node, &kind, &value); err != nil {
				_ = rows.Close()
				return nil, err
			}
			sample := byNode[node]
			if sample == nil {
				sample = &NodeMemorySample{Node: node}
				byNode[node] = sample
			}
			switch strings.ToLower(kind) {
			case "max_process_memory":
				sample.MaxProcessMB = value
			case "process_used_memory":
				sample.ProcessUsedMB = value
			case "max_dynamic_memory":
				sample.MaxDynamicMB = value
			case "dynamic_used_memory":
				sample.DynamicUsedMB = value
			}
		}
		readErr := rows.Err()
		closeErr := rows.Close()
		if readErr != nil || closeErr != nil {
			return nil, errors.Join(readErr, closeErr)
		}
		result := make([]NodeMemorySample, 0, len(byNode))
		for _, sample := range byNode {
			result = append(result, *sample)
		}
		if len(result) > 0 {
			return result, nil
		}
		attempts = append(attempts, fmt.Errorf("memory view returned no rows"))
	}
	return nil, fmt.Errorf("node memory evidence is unavailable: %w", errors.Join(attempts...))
}

func (o *databaseMemoryObserver) Sessions(
	ctx context.Context,
) (SessionMemorySample, error) {
	predicate, args, err := taggedSessionPredicate(o.runID, "a")
	if err != nil {
		return SessionMemorySample{}, err
	}
	views := []string{
		"pg_catalog.gs_session_memory_detail",
		"pg_catalog.gs_session_memory_context",
		"dbe_perf.session_memory_detail",
		"pg_catalog.session_memory_detail",
	}
	var attempts []error
	for _, view := range views {
		query := sessionMemoryQuery(view, predicate)
		var totalBytes, usedBytes, contexts, sessions int64
		if err := o.database.Scan(
			ctx, query, args,
			&totalBytes, &usedBytes, &contexts, &sessions,
		); err != nil {
			attempts = append(attempts, err)
			continue
		}
		return SessionMemorySample{
			MemoryTotals: MemoryTotals{Bytes: usedBytes, Objects: contexts},
			Sessions:     sessions, Available: true,
		}, nil
	}
	return SessionMemorySample{}, fmt.Errorf("session memory evidence is unavailable: %w", errors.Join(attempts...))
}

func sessionMemoryQuery(view, predicate string) string {
	return "WITH targets AS (SELECT pid::text AS pid,COALESCE(sessionid,0)::text AS sessionid " +
		"FROM pg_stat_activity a WHERE " + predicate + ") " +
		"SELECT COALESCE(sum(m.totalsize),0),COALESCE(sum(m.usedsize),0),count(*),count(DISTINCT m.sessid) " +
		"FROM " + view + " m JOIN targets t ON m.sessid=t.sessionid " +
		"OR right(m.sessid,length(t.sessionid)+1)='.'||t.sessionid " +
		"OR right(m.sessid,length(t.pid)+1)='.'||t.pid"
}

func (o *databaseMemoryObserver) TaggedSessions(ctx context.Context) (int64, error) {
	predicate, args, err := taggedSessionPredicate(o.runID, "a")
	if err != nil {
		return 0, err
	}
	var sessions int64
	if err := o.database.Scan(
		ctx,
		"SELECT count(*) FROM pg_stat_activity a WHERE "+predicate,
		args,
		&sessions,
	); err != nil {
		return 0, err
	}
	return sessions, nil
}

func (o *databaseMemoryObserver) PlanCache(
	ctx context.Context,
) (PlanCacheSample, error) {
	marker := "%gsbench_pc_" + resourceIdentifier(o.runID) + "%"
	queries := []string{
		"SELECT count(*),0::bigint FROM pg_catalog.gs_all_prepared_statements WHERE statement LIKE $1",
		"SELECT count(*),COALESCE(sum(size),0) FROM dbe_perf.global_plancache_status WHERE query LIKE $1",
		"SELECT count(*),COALESCE(sum(size),0) FROM dbe_perf.local_plancache_status WHERE query LIKE $1",
		"SELECT count(*),0::bigint FROM dbe_perf.global_plancache_status WHERE query LIKE $1",
		"SELECT count(*),0::bigint FROM dbe_perf.local_plancache_status WHERE query LIKE $1",
	}
	var attempts []error
	for _, query := range queries {
		var objects, bytes int64
		if err := o.database.Scan(ctx, query, []any{marker}, &objects, &bytes); err != nil {
			attempts = append(attempts, err)
			continue
		}
		return PlanCacheSample{
			MemoryTotals: MemoryTotals{Bytes: bytes, Objects: objects},
			Available:    true,
		}, nil
	}
	return PlanCacheSample{}, fmt.Errorf("plan cache evidence is unavailable: %w", errors.Join(attempts...))
}

func (o *databaseMemoryObserver) BufferIO(
	ctx context.Context,
) (BufferIOSample, error) {
	var reads, hits int64
	if err := o.database.Scan(
		ctx,
		bufferIOCounterQuery(),
		[]any{o.schema}, &reads, &hits,
	); err != nil {
		return BufferIOSample{}, err
	}
	quoted, _ := quoteDatasetSchema(o.schema)
	var tableBytes int64
	if err := o.database.Scan(
		ctx,
		"SELECT pg_table_size('"+quoted+".fact_sales'::regclass)+"+
			"pg_table_size('"+quoted+".sort_data'::regclass)+"+
			"pg_table_size('"+quoted+".plan_data'::regclass)",
		nil, &tableBytes,
	); err != nil {
		return BufferIOSample{}, err
	}
	var sharedBuffers string
	if err := o.database.Scan(
		ctx, "SELECT current_setting('shared_buffers')", nil,
		&sharedBuffers,
	); err != nil {
		return BufferIOSample{}, err
	}
	sharedBufferKB, err := ParseWorkMemKB(sharedBuffers)
	if err != nil {
		return BufferIOSample{}, fmt.Errorf("parse shared_buffers %q: %w", sharedBuffers, err)
	}
	return BufferIOSample{
		Reads: reads, Hits: hits, TableBytes: tableBytes,
		SharedBufferBytes: sharedBufferKB * 1024, Available: true,
	}, nil
}

func bufferIOCounterQuery() string {
	return "WITH cleared AS (SELECT pg_stat_clear_snapshot()) " +
		"SELECT COALESCE(sum(heap_blks_read+toast_blks_read),0)," +
		"COALESCE(sum(heap_blks_hit+toast_blks_hit),0) " +
		"FROM pg_statio_user_tables,cleared WHERE schemaname=$1 " +
		"AND relname IN ('fact_sales','sort_data','plan_data')"
}
