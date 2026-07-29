package gsbench

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	pq "gitcode.com/opengauss/openGauss-connector-go-pq"
)

type sqlWorkloadStopTestDriver struct {
	state *sqlWorkloadStopTestState
}

type sqlWorkloadStopTestState struct {
	started     chan struct{}
	release     chan struct{}
	closed      chan struct{}
	startedOnce sync.Once
	closedOnce  sync.Once
}

type sqlWorkloadStopTestConn struct {
	state *sqlWorkloadStopTestState
}

func (d sqlWorkloadStopTestDriver) Open(string) (driver.Conn, error) {
	return &sqlWorkloadStopTestConn{state: d.state}, nil
}

func (c *sqlWorkloadStopTestConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("prepare is not supported")
}

func (c *sqlWorkloadStopTestConn) Close() error {
	c.state.closedOnce.Do(func() {
		close(c.state.closed)
	})
	return nil
}

func (c *sqlWorkloadStopTestConn) Begin() (driver.Tx, error) {
	return nil, errors.New("transactions are not supported")
}

func (c *sqlWorkloadStopTestConn) ExecContext(
	context.Context,
	string,
	[]driver.NamedValue,
) (driver.Result, error) {
	c.state.startedOnce.Do(func() {
		if c.state.started != nil {
			close(c.state.started)
		}
	})
	if c.state.release != nil {
		<-c.state.release
	}
	return driver.RowsAffected(1), nil
}

var sqlWorkloadStopDriverSequence atomic.Uint64

func newSQLWorkloadStopTestSession(
	t *testing.T,
	state *sqlWorkloadStopTestState,
) (*Database, *TaggedConn) {
	t.Helper()
	name := fmt.Sprintf(
		"gsbench-sql-workload-stop-%d",
		sqlWorkloadStopDriverSequence.Add(1),
	)
	sql.Register(name, sqlWorkloadStopTestDriver{state: state})
	pool, err := sql.Open(name, "")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pool.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	database := &Database{
		ctx:    context.Background(),
		cancel: func() {},
		pool:   pool,
		tagged: map[*TaggedConn]struct{}{},
	}
	tagged := &TaggedConn{Conn: conn, pool: pool, db: database}
	database.tagged[tagged] = struct{}{}
	return database, tagged
}

func TestSQLWorkloadStopAndFinalDatabaseCloseStayBoundedWhenQueryIgnoresCancel(
	t *testing.T,
) {
	state := &sqlWorkloadStopTestState{
		started: make(chan struct{}),
		release: make(chan struct{}),
		closed:  make(chan struct{}),
	}
	database, tagged := newSQLWorkloadStopTestSession(t, state)
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(state.release) }) }
	defer release()

	group := NewWorkerGroup(
		context.Background(),
		1,
		func(ctx context.Context, _ int) error {
			_, err := tagged.Conn.ExecContext(ctx, "BLOCK")
			return err
		},
	)
	workload := &sqlWorkload{
		group:    group,
		sessions: map[int]*TaggedConn{0: tagged},
	}
	if err := group.SetTarget(1); err != nil {
		t.Fatal(err)
	}
	select {
	case <-state.started:
	case <-time.After(time.Second):
		t.Fatal("blocking query did not start")
	}

	stopContext, cancelStop := context.WithTimeout(
		context.Background(),
		20*time.Millisecond,
	)
	defer cancelStop()
	stopDone := make(chan error, 1)
	go func() { stopDone <- workload.Stop(stopContext) }()

	var stopErr error
	stopReturned := false
	select {
	case stopErr = <-stopDone:
		stopReturned = true
	case <-time.After(100 * time.Millisecond):
		t.Error("sqlWorkload.Stop exceeded its context deadline")
	}

	databaseCloseDone := make(chan error, 1)
	go func() { databaseCloseDone <- database.Close() }()
	databaseCloseReturned := false
	select {
	case err := <-databaseCloseDone:
		databaseCloseReturned = true
		if err != nil {
			t.Errorf("Database.Close returned error: %v", err)
		}
	case <-time.After(100 * time.Millisecond):
		t.Error("final Database.Close waited for the abandoned query")
	}

	release()
	if !stopReturned {
		select {
		case stopErr = <-stopDone:
		case <-time.After(time.Second):
			t.Fatal("sqlWorkload.Stop did not finish after query release")
		}
	}
	if !databaseCloseReturned {
		select {
		case err := <-databaseCloseDone:
			if err != nil {
				t.Errorf("Database.Close returned error: %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("Database.Close did not finish after query release")
		}
	}
	if !errors.Is(stopErr, context.DeadlineExceeded) {
		t.Fatalf("Stop error=%v, want cleanup deadline", stopErr)
	}
	select {
	case <-state.closed:
	case <-time.After(time.Second):
		t.Fatal("abandoned driver connection was not eventually closed")
	}
}

func TestSQLWorkloadStopNormallyClosesSessionAndPreservesCleanupError(
	t *testing.T,
) {
	state := &sqlWorkloadStopTestState{closed: make(chan struct{})}
	database, tagged := newSQLWorkloadStopTestSession(t, state)
	cleanupError := errors.New("permission denied resetting work_mem")
	workload := &sqlWorkload{
		group: NewWorkerGroup(
			context.Background(),
			1,
			func(context.Context, int) error { return nil },
		),
		cleanup: func(context.Context, *sql.Conn, int) error {
			return cleanupError
		},
		sessions: map[int]*TaggedConn{0: tagged},
	}

	if got := workload.Stop(context.Background()); !errors.Is(got, cleanupError) {
		t.Fatalf("Stop error=%v, want cleanup error %v", got, cleanupError)
	}
	select {
	case <-state.closed:
	case <-time.After(time.Second):
		t.Fatal("normal Stop did not close the driver connection")
	}
	database.mu.Lock()
	taggedCount := len(database.tagged)
	database.mu.Unlock()
	if taggedCount != 0 {
		t.Fatalf("normal Stop left %d tagged connections registered", taggedCount)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSQLWorkloadStopIgnoresOnlyRecognizedConnectionShutdownErrors(t *testing.T) {
	for _, stopError := range []error{
		sql.ErrConnDone,
		driver.ErrBadConn,
		context.Canceled,
		errors.New("pq: canceling statement due to user request"),
		&pq.Error{
			Code:    pq.ErrorCode("57014"),
			Message: "canceling statement due to user request",
		},
	} {
		if got := preserveSQLWorkloadStopError(nil, stopError); got != nil {
			t.Fatalf("recognized shutdown error %v was returned: %v", stopError, got)
		}
	}

	statementTimeout := &pq.Error{
		Code:    pq.ErrorCode("57014"),
		Message: "canceling statement due to statement timeout",
	}
	if got := preserveSQLWorkloadStopError(nil, statementTimeout); !errors.Is(got, statementTimeout) {
		t.Fatalf("statement-timeout cleanup error was swallowed: %v", got)
	}

	realCleanupError := errors.New("permission denied resetting work_mem")
	if got := preserveSQLWorkloadStopError(nil, realCleanupError); !errors.Is(got, realCleanupError) {
		t.Fatalf("real cleanup error was swallowed: %v", got)
	}
	if got := preserveSQLWorkloadStopError(realCleanupError, driver.ErrBadConn); !errors.Is(got, realCleanupError) {
		t.Fatalf("first real stop error was lost to bad connection: %v", got)
	}
}
