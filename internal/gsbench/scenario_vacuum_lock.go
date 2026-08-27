package gsbench

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

const vacuumHoldFixtureRows = 512

// VacuumBlocksDDLScenario uses a short-lived Share gate only to make the wait
// queue deterministic: VACUUM's preliminary AccessShare can pass, then its
// ShareUpdateExclusive request queues. Success is based exclusively on
// evidence collected after the gate is gone: the real VACUUM must own
// ShareUpdateExclusive and every DDL transaction must wait directly for it.
type VacuumBlocksDDLScenario struct {
	definition LockDefinition

	rearm       func(context.Context, *Runtime, string) error
	openSession func(
		context.Context,
		*Runtime,
		LockWaiterRole,
	) (*lockWaiterSession, error)
	observe func(
		context.Context,
		*Runtime,
		LockDefinition,
	) ([]LockEvidence, error)

	gate    *lockWaiterSession
	vacuum  *lockWaiterSession
	waiters []*lockWaiterSession

	vacuumCancel context.CancelFunc
	waiterCancel context.CancelFunc
	vacuumWG     sync.WaitGroup
	waiterWG     sync.WaitGroup
	vacuumDone   chan error

	mu             sync.Mutex
	evidence       []LockEvidence
	vacuumFinished bool
	vacuumErr      error
	waiterFinished map[string]bool
	waiterErrors   map[string]error
}

func NewVacuumBlocksDDLScenario() Scenario {
	return &VacuumBlocksDDLScenario{}
}

func (s *VacuumBlocksDDLScenario) Code() ScenarioCode { return 507 }
func (s *VacuumBlocksDDLScenario) Name() string {
	return "lock_vacuum_blocks_ddl"
}
func (s *VacuumBlocksDDLScenario) Strategy() string {
	return "ordinary_vacuum_direct_ddl_wait"
}
func (s *VacuumBlocksDDLScenario) OwnsWorkloadDuration() bool { return true }
func (s *VacuumBlocksDDLScenario) FastExitOnInterrupt() bool  { return true }

func vacuumHoldFixtureRearmSQL(schema string) ([]string, error) {
	if !identifierRE.MatchString(schema) {
		return nil, fmt.Errorf("unsafe lock schema %q", schema)
	}
	table := schema + ".vacuum_hold_targets"
	return []string{
		"BEGIN",
		"TRUNCATE TABLE " + table,
		fmt.Sprintf(
			"INSERT INTO %s (dist_key,id,version,payload,updated_at) "+
				"SELECT g,g,0,repeat('q',1800),current_timestamp "+
				"FROM generate_series(1,%d) AS g",
			table,
			vacuumHoldFixtureRows,
		),
		"UPDATE " + table + " SET version=1,payload=repeat('r',1800),updated_at=current_timestamp",
		"UPDATE " + table + " SET version=2,payload=repeat('q',1800),updated_at=current_timestamp",
		"COMMIT",
	}, nil
}

func rearmVacuumHoldFixture(
	ctx context.Context,
	rt *Runtime,
	schema string,
) error {
	if rt == nil || rt.Database == nil {
		return fmt.Errorf("lock runtime database is unavailable")
	}
	statements, err := vacuumHoldFixtureRearmSQL(schema)
	if err != nil {
		return err
	}
	if err := rt.Database.ExecMaintenanceSession(ctx, statements...); err != nil {
		return fmt.Errorf("rearm vacuum_hold_targets: %w", err)
	}
	return nil
}

func (s *VacuumBlocksDDLScenario) Prepare(
	ctx context.Context,
	rt *Runtime,
) error {
	if rt == nil || rt.Database == nil {
		return fmt.Errorf("lock runtime database is unavailable")
	}
	definition, ok := lockDefinitionForCode(
		s.Code(), rt.Config.Data.Schema, rt.RunID,
	)
	if !ok {
		return errLockDefinitionUnavailable(s.Code())
	}
	definition, err := configureLockDefinition(
		definition,
		rt.Config.LockWorkloads,
		rt.Config.Data.Schema,
		rt.RunID,
	)
	if err != nil {
		return fmt.Errorf("configure lock workload: %w", err)
	}
	s.definition = definition
	s.waiterFinished = make(map[string]bool, len(definition.Waiters))
	s.waiterErrors = make(map[string]error, len(definition.Waiters))

	rearm := s.rearm
	if rearm == nil {
		rearm = rearmVacuumHoldFixture
	}
	if err := rearm(ctx, rt, rt.Config.Data.Schema); err != nil {
		return err
	}

	gateRole := LockWaiterRole{Tag: "gate", Transactional: true}
	gate, err := s.open(ctx, rt, gateRole)
	if err != nil {
		return fmt.Errorf("open VACUUM queue gate: %w", err)
	}
	s.gate = gate
	gateSQL := lockTableSQL(
		rt.Config.Data.Schema,
		s.definition.Object,
		string(LockModeShare),
	)
	if err := executeLockSQL(ctx, gate.executor, []string{gateSQL}); err != nil {
		_ = s.closeGate()
		return fmt.Errorf("acquire VACUUM queue gate: %w", err)
	}

	vacuumRole := LockWaiterRole{Tag: s.definition.HolderTag}
	vacuum, err := s.open(ctx, rt, vacuumRole)
	if err != nil {
		_ = s.closeGate()
		return fmt.Errorf("open ordinary VACUUM session: %w", err)
	}
	s.vacuum = vacuum
	if err := executeLockSQL(ctx, vacuum.executor, []string{
		"SET vacuum_cost_delay = 100",
		"SET vacuum_cost_limit = 1",
	}); err != nil {
		_ = vacuum.conn.Close()
		s.vacuum = nil
		_ = s.closeGate()
		return fmt.Errorf("configure ordinary VACUUM session: %w", err)
	}
	return nil
}

func (s *VacuumBlocksDDLScenario) open(
	ctx context.Context,
	rt *Runtime,
	role LockWaiterRole,
) (*lockWaiterSession, error) {
	if s.openSession != nil {
		return s.openSession(ctx, rt, role)
	}
	return openConfiguredLockWaiter(ctx, rt, s.Name(), role)
}

func (s *VacuumBlocksDDLScenario) Ramp(
	ctx context.Context,
	rt *Runtime,
) error {
	if s.gate == nil || s.vacuum == nil {
		return fmt.Errorf("VACUUM lock scenario is not prepared")
	}
	vacuumCtx, cancelVacuum := context.WithCancel(ctx)
	waiterCtx, cancelWaiters := context.WithCancel(ctx)
	s.vacuumCancel = cancelVacuum
	s.waiterCancel = cancelWaiters
	s.vacuumDone = make(chan error, 1)
	s.vacuumWG.Add(1)
	go func() {
		defer s.vacuumWG.Done()
		err := executeLockSQL(vacuumCtx, s.vacuum.executor, s.definition.HolderSQL)
		s.mu.Lock()
		s.vacuumFinished = true
		s.vacuumErr = err
		s.mu.Unlock()
		s.vacuumDone <- err
	}()

	if err := s.waitForEvidence(
		ctx,
		rt,
		"ordinary VACUUM did not queue behind the gate",
		func(evidence []LockEvidence) bool {
			return containsExactLockEdge(
				evidence,
				s.definition.Object,
				"Share",
				"ShareUpdateExclusive",
				"gate",
				s.definition.HolderTag,
			)
		},
	); err != nil {
		return err
	}

	for _, role := range s.definition.Waiters {
		session, err := s.open(waiterCtx, rt, role)
		if err != nil {
			return fmt.Errorf("open DDL waiter %s: %w", role.Tag, err)
		}
		s.waiters = append(s.waiters, session)
		s.waiterWG.Add(1)
		go func(session *lockWaiterSession) {
			defer s.waiterWG.Done()
			err := executeLockSQL(
				waiterCtx,
				session.executor,
				session.role.WaitSQL,
			)
			s.mu.Lock()
			s.waiterFinished[session.role.Tag] = true
			s.waiterErrors[session.role.Tag] = err
			s.mu.Unlock()
		}(session)
	}

	if err := s.waitForEvidence(
		ctx,
		rt,
		"DDL waiters did not queue behind the gate",
		func(evidence []LockEvidence) bool {
			for _, waiter := range s.definition.Waiters {
				if !containsExactLockEdge(
					evidence,
					s.definition.Object,
					"Share",
					"AccessExclusive",
					"gate",
					waiter.Tag,
				) {
					return false
				}
			}
			return true
		},
	); err != nil {
		return err
	}

	if err := s.closeGate(); err != nil {
		return fmt.Errorf("release VACUUM queue gate: %w", err)
	}
	s.mu.Lock()
	s.evidence = nil
	s.mu.Unlock()

	return s.waitForEvidence(
		ctx,
		rt,
		"VACUUM did not acquire ShareUpdateExclusive before DDL",
		func(evidence []LockEvidence) bool {
			s.mu.Lock()
			s.evidence = appendExpectedLockEvidence(
				s.definition,
				s.evidence,
				evidence,
			)
			retained := append([]LockEvidence(nil), s.evidence...)
			s.mu.Unlock()
			return verifyLock(s.definition, retained).Outcome == OutcomeSuccess
		},
	)
}

func (s *VacuumBlocksDDLScenario) waitForEvidence(
	ctx context.Context,
	rt *Runtime,
	timeoutMessage string,
	ready func([]LockEvidence) bool,
) error {
	timer := time.NewTimer(configuredLockEvidenceTimeout(rt))
	defer timer.Stop()
	for {
		if err := s.runningError(); err != nil {
			return err
		}
		observer := s.observe
		if observer == nil {
			observer = observeLockEvidence
		}
		evidence, err := observer(ctx, rt, s.definition)
		if err != nil {
			return fmt.Errorf("capture direct lock evidence: %w", err)
		}
		if ready(evidence) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return fmt.Errorf("%s", timeoutMessage)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func containsExactLockEdge(
	evidence []LockEvidence,
	object, holderMode, waiterMode, blocker, waiter string,
) bool {
	for _, item := range evidence {
		if !item.Granted &&
			item.Object == object &&
			item.LockType == "relation" &&
			lockModeMatches(item.HolderMode, holderMode) &&
			lockModeMatches(item.WaiterMode, waiterMode) &&
			lockRoleMatches(item.BlockerTag, blocker) &&
			lockRoleMatches(item.WaiterTag, waiter) {
			return true
		}
	}
	return false
}

func (s *VacuumBlocksDDLScenario) runningError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.vacuumFinished {
		if s.vacuumErr != nil {
			return fmt.Errorf("ordinary VACUUM ended before topology proof: %w", s.vacuumErr)
		}
		return fmt.Errorf("ordinary VACUUM completed before topology proof")
	}
	for tag, finished := range s.waiterFinished {
		if !finished {
			continue
		}
		if err := s.waiterErrors[tag]; err != nil {
			return fmt.Errorf("DDL waiter %s ended before topology proof: %w", tag, err)
		}
		return fmt.Errorf("DDL waiter %s completed before topology proof", tag)
	}
	return nil
}

func (s *VacuumBlocksDDLScenario) Hold(
	ctx context.Context,
	rt *Runtime,
) error {
	duration := rt.Config.Run.Duration
	if duration <= 0 {
		return fmt.Errorf("VACUUM lock duration must be positive")
	}
	timer := time.NewTimer(duration)
	defer timer.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-s.vacuumDone:
			if err != nil {
				return fmt.Errorf("ordinary VACUUM ended before duration: %w", err)
			}
			return fmt.Errorf("ordinary VACUUM completed before duration")
		case <-ticker.C:
			if err := s.runningError(); err != nil {
				return err
			}
		case <-timer.C:
			return s.runningError()
		}
	}
}

func (s *VacuumBlocksDDLScenario) Verify(
	_ context.Context,
	_ *Runtime,
) (Result, error) {
	if err := s.runningError(); err != nil {
		return Result{
			ScenarioCode: s.Code(),
			Scenario:     s.Name(),
			Outcome:      OutcomeFailed,
			Message:      err.Error(),
		}, nil
	}
	s.mu.Lock()
	evidence := append([]LockEvidence(nil), s.evidence...)
	s.mu.Unlock()
	return verifyLock(s.definition, evidence), nil
}

func (s *VacuumBlocksDDLScenario) RuntimeEvidence() []Evidence {
	s.mu.Lock()
	evidence := append([]LockEvidence(nil), s.evidence...)
	s.mu.Unlock()
	return verifyLock(s.definition, evidence).Evidence
}

func (s *VacuumBlocksDDLScenario) Stop(
	ctx context.Context,
	rt *Runtime,
) error {
	if s.waiterCancel != nil {
		s.waiterCancel()
	}
	s.waiterWG.Wait()
	var errs []error
	for index := len(s.waiters) - 1; index >= 0; index-- {
		session := s.waiters[index]
		if session.tx != nil {
			errs = append(errs, rollbackLock(session.tx))
		}
		if session.conn != nil {
			errs = append(errs, session.conn.Close())
		}
	}
	if s.vacuumCancel != nil {
		s.vacuumCancel()
	}
	s.vacuumWG.Wait()
	if s.vacuum != nil && s.vacuum.conn != nil {
		errs = append(errs, s.vacuum.conn.Close())
	}
	errs = append(
		errs,
		s.closeGate(),
		verifyClosedLockSessions(ctx, rt),
	)
	return errors.Join(errs...)
}

func (s *VacuumBlocksDDLScenario) closeGate() error {
	if s.gate == nil {
		return nil
	}
	gate := s.gate
	s.gate = nil
	var errs []error
	if gate.tx != nil {
		errs = append(errs, rollbackLock(gate.tx))
	}
	if gate.conn != nil {
		errs = append(errs, gate.conn.Close())
	}
	return errors.Join(errs...)
}

func (s *VacuumBlocksDDLScenario) Restore(
	ctx context.Context,
	rt *Runtime,
) error {
	if rt == nil || rt.Database == nil {
		return fmt.Errorf("lock runtime database is unavailable")
	}
	sessions, locks, err := rt.Database.TaggedSessionState(ctx, rt.RunID)
	if err != nil {
		return err
	}
	if sessions != 0 || locks != 0 {
		return fmt.Errorf(
			"owned lock sessions remain: sessions=%d locks=%d",
			sessions,
			locks,
		)
	}
	return nil
}

var _ Scenario = (*VacuumBlocksDDLScenario)(nil)
var _ workloadDurationOwner = (*VacuumBlocksDDLScenario)(nil)
var _ runtimeEvidenceReporter = (*VacuumBlocksDDLScenario)(nil)
var _ fastInterruptExiter = (*VacuumBlocksDDLScenario)(nil)
