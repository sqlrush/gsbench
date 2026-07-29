package gsbench

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

func VacuumCommand(schema, mode string, allowFull bool) (string, error) {
	if !identifierRE.MatchString(schema) {
		return "", fmt.Errorf("unsafe schema %q", schema)
	}
	switch strings.ToLower(mode) {
	case "vacuum":
		return "VACUUM " + schema + ".vacuum_targets", nil
	case "analyze":
		return "VACUUM ANALYZE " + schema + ".vacuum_targets", nil
	case "full":
		if !allowFull {
			return "", fmt.Errorf("VACUUM FULL requires allow_vacuum_full=true")
		}
		return "VACUUM FULL " + schema + ".vacuum_targets", nil
	default:
		return "", fmt.Errorf("unknown vacuum mode %q", mode)
	}
}

func EvaluateVacuumRegression(baseline, foreground time.Duration, minimum float64, started bool) Result {
	result := Result{Scenario: "vacuum_pressure", Outcome: OutcomeFailed}
	if !started || baseline <= 0 || foreground <= 0 {
		result.Message = "vacuum did not start or foreground probes are unavailable"
		return result
	}
	factor := float64(foreground) / float64(baseline)
	result.Evidence = []Evidence{{Metric: "foreground_slowdown", Target: minimum, Actual: factor, Available: true}}
	result.Outcome = OutcomeSuccess
	if factor >= minimum {
		result.Message = fmt.Sprintf("foreground median regressed %.2fx during vacuum", factor)
	} else {
		result.Message = fmt.Sprintf(
			"vacuum pressure completed; foreground slowdown %.2fx was below the optional %.2fx target",
			factor,
			minimum,
		)
	}
	return result
}

type VacuumScenario struct {
	baseline   time.Duration
	foreground []time.Duration
	command    string
	conn       *TaggedConn
	cancel     context.CancelFunc
	done       chan error
	started    bool
	minimum    float64

	resultMu   sync.Mutex
	resultRead bool
	resultErr  error
}

func NewVacuumScenario() *VacuumScenario { return &VacuumScenario{} }
func (s *VacuumScenario) Code() ScenarioCode {
	return 801
}
func (s *VacuumScenario) Name() string { return "vacuum_pressure" }
func (s *VacuumScenario) Strategy() string {
	return "vacuum_foreground_slowdown"
}
func (s *VacuumScenario) Prepare(ctx context.Context, rt *Runtime) error {
	mode := runtimeString(rt, "scenario.vacuum_pressure.mode", "vacuum")
	cmd, err := VacuumCommand(rt.Config.Data.Schema, mode, runtimeBool(rt, "scenario.vacuum_pressure.allow_vacuum_full", false))
	if err != nil {
		return err
	}
	s.command = cmd
	s.minimum = runtimeFloat(rt, "scenario.vacuum_pressure.minimum_slowdown", 1.5)
	s.baseline, err = measureVacuumForeground(ctx, rt.Database, rt.Config.Data.Schema)
	if err != nil {
		return err
	}
	if rt.Journal == nil {
		return fmt.Errorf("mutation journal is unavailable")
	}
	mutation := Mutation{RunID: rt.RunID, ScenarioCode: s.Code(), Kind: "vacuum_churn", Target: rt.Config.Data.Schema + ".vacuum_targets", ForwardSQL: "UPDATE " + rt.Config.Data.Schema + ".vacuum_targets SET version=version+1,payload=payload||'x',updated_at=current_timestamp", InverseSQL: "UPDATE " + rt.Config.Data.Schema + ".vacuum_targets SET version=0,payload=repeat('v',900),updated_at=current_timestamp", VerifySQL: "SELECT count(*) FROM " + rt.Config.Data.Schema + ".vacuum_targets WHERE version<>0", VerifyValue: "0"}
	return rt.Journal.Apply(ctx, mutation)
}
func (s *VacuumScenario) Ramp(ctx context.Context, rt *Runtime) error {
	conn, err := rt.Database.OpenTagged(ctx, rt.RunID, s.Name(), "vacuum")
	if err != nil {
		return err
	}
	s.conn = conn
	vacCtx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.done = make(chan error, 1)
	s.started = true
	done := s.done
	go func() {
		_, err := conn.Conn.ExecContext(vacCtx, s.command)
		done <- err
	}()
	return nil
}
func (s *VacuumScenario) Hold(ctx context.Context, rt *Runtime) error {
	deadline := time.NewTimer(rt.Config.Run.Duration)
	defer deadline.Stop()
	for {
		completed, commandErr, _ := s.commandResult(ctx, false)
		if completed && commandErr != nil &&
			!isSQLCancellationError(commandErr) {
			return fmt.Errorf("vacuum command: %w", commandErr)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return nil
		default:
			elapsed, err := measureVacuumForeground(ctx, rt.Database, rt.Config.Data.Schema)
			if err != nil {
				return normalizeVacuumHoldMeasurementError(ctx, err)
			}
			s.foreground = append(s.foreground, elapsed)
		}
	}
}

func normalizeVacuumHoldMeasurementError(
	ctx context.Context,
	measurementError error,
) error {
	if ctx != nil && ctx.Err() != nil &&
		isSQLCancellationError(measurementError) {
		return ctx.Err()
	}
	return measurementError
}

func (s *VacuumScenario) Verify(
	ctx context.Context,
	_ *Runtime,
) (Result, error) {
	completed, commandErr, waitErr := s.commandResult(ctx, false)
	if waitErr != nil {
		return Result{
			Scenario: s.Name(),
			Outcome:  OutcomeFailed,
			Message:  waitErr.Error(),
		}, waitErr
	}
	if completed && commandErr != nil &&
		!isSQLCancellationError(commandErr) {
		err := fmt.Errorf("vacuum command: %w", commandErr)
		return Result{
			Scenario: s.Name(),
			Outcome:  OutcomeFailed,
			Message:  err.Error(),
		}, err
	}
	if len(s.foreground) == 0 {
		return EvaluateVacuumRegression(s.baseline, 0, s.minimum, s.started), nil
	}
	sort.Slice(s.foreground, func(i, j int) bool { return s.foreground[i] < s.foreground[j] })
	return EvaluateVacuumRegression(s.baseline, s.foreground[len(s.foreground)/2], s.minimum, s.started), nil
}
func (s *VacuumScenario) Stop(ctx context.Context, _ *Runtime) error {
	cancelled := s.cancel != nil
	if s.cancel != nil {
		s.cancel()
	}
	completed, commandErr, waitErr := s.commandResult(ctx, true)
	if waitErr != nil {
		if s.conn != nil {
			s.conn.abandon()
			s.conn = nil
		}
		return waitErr
	}
	var result error
	if completed && commandErr != nil &&
		!(cancelled && isSQLCancellationError(commandErr)) {
		result = fmt.Errorf("vacuum command: %w", commandErr)
	}
	if s.conn != nil {
		conn := s.conn
		s.conn = nil
		done := make(chan error, 1)
		go func() { done <- conn.Close() }()
		select {
		case err := <-done:
			if result == nil {
				result = err
			}
		case <-ctx.Done():
			conn.abandon()
			if result == nil {
				result = ctx.Err()
			}
		}
	}
	return result
}

// commandResult is the only consumer of done. It caches the received result so
// Verify and Stop can both observe a command failure without a second receive
// blocking forever.
func (s *VacuumScenario) commandResult(
	ctx context.Context,
	wait bool,
) (completed bool, commandErr error, waitErr error) {
	s.resultMu.Lock()
	defer s.resultMu.Unlock()
	if s.resultRead {
		return true, s.resultErr, nil
	}
	if s.done == nil {
		return false, nil, nil
	}
	if wait {
		select {
		case commandErr = <-s.done:
		case <-ctx.Done():
			return false, nil, ctx.Err()
		}
	} else {
		select {
		case commandErr = <-s.done:
		default:
			return false, nil, nil
		}
	}
	s.resultRead = true
	s.resultErr = commandErr
	s.done = nil
	return true, commandErr, nil
}

func (s *VacuumScenario) Restore(context.Context, *Runtime) error { return nil }
func measureVacuumForeground(ctx context.Context, db *Database, schema string) (time.Duration, error) {
	started := time.Now()
	var value string
	err := db.Scan(ctx, vacuumForegroundSQL(schema), nil, &value)
	return time.Since(started), err
}

func vacuumForegroundSQL(schema string) string {
	return "SELECT sum(length(payload)) FROM " + schema + ".vacuum_targets"
}
