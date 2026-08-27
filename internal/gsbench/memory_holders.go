package gsbench

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

type memoryHolderKind uint8

const (
	memoryHolderPlan memoryHolderKind = iota + 1
	memoryHolderCursor
)

type MemoryHolderSnapshot struct {
	Sessions      int
	TargetObjects int64
	Objects       int64
	Operations    int64
	Errors        int64
	FirstError    string
}

type memoryObjectHolder struct {
	kind       memoryHolderKind
	scenario   string
	runID      string
	schema     string
	sessions   int
	perSession int

	connections []*TaggedConn
	objects     atomic.Int64
	operations  atomic.Int64
	errors      atomic.Int64
	errMu       sync.Mutex
	firstError  string
}

func newPlanMemoryHolder(
	scenario, runID, schema string,
	sessions, perSession int,
) *memoryObjectHolder {
	return &memoryObjectHolder{
		kind: memoryHolderPlan, scenario: scenario, runID: runID,
		schema: schema, sessions: sessions, perSession: perSession,
	}
}

func newCursorMemoryHolder(
	scenario, runID, schema string,
	sessions, perSession int,
) *memoryObjectHolder {
	return &memoryObjectHolder{
		kind: memoryHolderCursor, scenario: scenario, runID: runID,
		schema: schema, sessions: sessions, perSession: perSession,
	}
}

func (h *memoryObjectHolder) TargetObjects() int64 {
	if h == nil || h.sessions <= 0 || h.perSession <= 0 {
		return 0
	}
	return int64(h.sessions) * int64(h.perSession)
}

func (h *memoryObjectHolder) Prepare(ctx context.Context, rt *Runtime) error {
	if h == nil || rt == nil || rt.Database == nil {
		return sql.ErrConnDone
	}
	if h.sessions <= 0 || h.perSession <= 0 {
		return fmt.Errorf("memory holder sessions and objects per session must be positive")
	}
	if !identifierRE.MatchString(h.schema) {
		return fmt.Errorf("unsafe memory holder schema %q", h.schema)
	}
	for session := 0; session < h.sessions; session++ {
		conn, err := rt.Database.OpenTagged(
			ctx, h.runID, h.scenario,
			memoryHolderKindName(h.kind)+"-"+strconv.Itoa(session),
		)
		if err != nil {
			h.cleanupPrepareFailure(ctx, rt)
			return fmt.Errorf("open %s holder session %d: %w", memoryHolderKindName(h.kind), session, err)
		}
		h.connections = append(h.connections, conn)
		if h.kind == memoryHolderPlan {
			if err := isolatePlanCacheSession(ctx, conn.Conn); err != nil {
				h.cleanupPrepareFailure(ctx, rt)
				return fmt.Errorf("isolate plan holder session %d: %w", session, err)
			}
		}
	}
	return nil
}

func (h *memoryObjectHolder) cleanupPrepareFailure(parent context.Context, rt *Runtime) {
	if parent.Err() != nil {
		return
	}
	timeout := fixedWorkerStopTimeout(rt)
	cleanupCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	_ = h.Close(cleanupCtx)
}

func isolatePlanCacheSession(ctx context.Context, conn *sql.Conn) error {
	if conn == nil {
		return sql.ErrConnDone
	}
	var enabled string
	err := conn.QueryRowContext(
		ctx,
		"SELECT COALESCE((SELECT setting FROM pg_settings WHERE name='enable_global_plancache'),'off')",
	).Scan(&enabled)
	if err != nil {
		return fmt.Errorf("read enable_global_plancache: %w", err)
	}
	if !settingEnabled(enabled) {
		return nil
	}
	if _, err := conn.ExecContext(ctx, "SET disable_gpc_store=on"); err != nil {
		return fmt.Errorf("global plan cache is enabled and disable_gpc_store cannot be set: %w", err)
	}
	return nil
}

func settingEnabled(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "on", "true", "yes", "1":
		return true
	default:
		return false
	}
}

func (h *memoryObjectHolder) Allocate(ctx context.Context) error {
	if h == nil || len(h.connections) != h.sessions {
		return fmt.Errorf("%s holder sessions are not prepared", memoryHolderKindName(h.kind))
	}
	errs := make(chan error, len(h.connections))
	var wg sync.WaitGroup
	for session, tagged := range h.connections {
		session, tagged := session, tagged
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := h.allocateSession(ctx, tagged.Conn, session); err != nil {
				h.recordError(err)
				errs <- fmt.Errorf("%s holder session %d: %w", memoryHolderKindName(h.kind), session, err)
			}
		}()
	}
	wg.Wait()
	close(errs)
	var result error
	for err := range errs {
		result = errors.Join(result, err)
	}
	return result
}

func (h *memoryObjectHolder) allocateSession(
	ctx context.Context,
	conn *sql.Conn,
	session int,
) error {
	if h.kind == memoryHolderCursor {
		if _, err := conn.ExecContext(ctx, "BEGIN"); err != nil {
			return err
		}
	}
	for slot := 0; slot < h.perSession; slot++ {
		var statements []string
		switch h.kind {
		case memoryHolderPlan:
			prepare, execute, err := planHolderSQL(h.schema, h.runID, session, slot)
			if err != nil {
				return err
			}
			statements = []string{prepare, execute}
		case memoryHolderCursor:
			declare, fetch, err := cursorHolderSQL(h.schema, h.runID, session, slot)
			if err != nil {
				return err
			}
			statements = []string{declare, fetch}
		default:
			return fmt.Errorf("unknown memory holder kind %d", h.kind)
		}
		for _, statement := range statements {
			if _, err := conn.ExecContext(ctx, statement); err != nil {
				return fmt.Errorf("allocate slot %d: %w", slot, err)
			}
		}
		h.objects.Add(1)
		h.operations.Add(1)
	}
	return nil
}

func (h *memoryObjectHolder) Snapshot() MemoryHolderSnapshot {
	if h == nil {
		return MemoryHolderSnapshot{}
	}
	h.errMu.Lock()
	firstError := h.firstError
	h.errMu.Unlock()
	return MemoryHolderSnapshot{
		Sessions: len(h.connections), TargetObjects: h.TargetObjects(),
		Objects: h.objects.Load(), Operations: h.operations.Load(),
		Errors: h.errors.Load(), FirstError: firstError,
	}
}

func (h *memoryObjectHolder) recordError(err error) {
	h.errors.Add(1)
	h.errMu.Lock()
	if h.firstError == "" && err != nil {
		h.firstError = journalSafeErrorText(err.Error())
	}
	h.errMu.Unlock()
}

func (h *memoryObjectHolder) Close(ctx context.Context) error {
	if h == nil {
		return nil
	}
	connections := h.connections
	h.connections = nil
	var result error
	for _, tagged := range connections {
		for _, statement := range memoryHolderCleanupStatements(h.kind) {
			if _, err := tagged.Conn.ExecContext(ctx, statement); err != nil &&
				!errors.Is(err, sql.ErrTxDone) && !isCanceledConnectionErrorTree(err) {
				result = errors.Join(result, err)
			}
		}
		result = errors.Join(result, tagged.Close())
	}
	return result
}

func memoryHolderCleanupStatements(kind memoryHolderKind) []string {
	switch kind {
	case memoryHolderPlan:
		return []string{"DEALLOCATE ALL"}
	case memoryHolderCursor:
		return []string{"CLOSE ALL", "ROLLBACK"}
	default:
		return nil
	}
}

func memoryHolderKindName(kind memoryHolderKind) string {
	if kind == memoryHolderPlan {
		return "plan"
	}
	if kind == memoryHolderCursor {
		return "cursor"
	}
	return "unknown"
}

func memoryObjectName(kind memoryHolderKind, runID string, session, slot int) string {
	prefix := "gsbench_pc_"
	if kind == memoryHolderCursor {
		prefix = "gsbench_cur_"
	}
	return prefix + resourceIdentifier(runID) + "_" + strconv.Itoa(session) + "_" + strconv.Itoa(slot)
}

func planHolderSQL(
	schema, runID string,
	session, slot int,
) (prepare, execute string, err error) {
	quoted, ok := quoteDatasetSchema(schema)
	if !ok {
		return "", "", fmt.Errorf("unsafe memory holder schema %q", schema)
	}
	name := memoryObjectName(memoryHolderPlan, runID, session, slot)
	marker := "/*" + name + "*/"
	prepare = "PREPARE " + name + "(bigint,bigint) AS SELECT " + marker +
		" sum(amount) FROM " + quoted + ".fact_sales WHERE customer_id=$1 AND id >= $2"
	execute = "EXECUTE " + name + "(0,0)"
	return prepare, execute, nil
}

func cursorHolderSQL(
	schema, runID string,
	session, slot int,
) (declare, fetch string, err error) {
	quoted, ok := quoteDatasetSchema(schema)
	if !ok {
		return "", "", fmt.Errorf("unsafe memory holder schema %q", schema)
	}
	name := memoryObjectName(memoryHolderCursor, runID, session, slot)
	declare = "DECLARE " + name + " NO SCROLL CURSOR FOR SELECT /*" + name +
		"*/ id,payload FROM " + quoted + ".fact_sales WHERE mod(id,97)=" + strconv.Itoa(slot%97)
	fetch = "FETCH 1 FROM " + name
	return declare, fetch, nil
}
