# gsbench Lock Scenarios 504–540 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Deeply optimize and document lock scenarios 504–510 and 520–540 while exposing only individually optimized scenarios through discovery help.

**Architecture:** Extend the declarative lock topology for all transaction-safe direct conflicts, give 504 and 507 focused orchestration paths, and drive CLI help from an explicit reviewed-guide registry rather than the internal catalog. Ctrl+C uses process disconnect and transaction rollback; no cleanup guardian is introduced.

**Tech Stack:** Go, `database/sql`, openGauss connector, table-driven unit tests.

**Spec:** `docs/superpowers/specs/2026-08-26-gsbench-lock-scenarios-504-540-design.md`

## Global Constraints

- Implement and publish 504–510 and 520–540; do not implement or publish 511/512.
- Only individually optimized scenarios 501–510 and 520–540 appear in help, descriptions, and `scenarios` discovery.
- No background guardian or post-Ctrl+C data cleanup for this batch.
- All DDL/DML except ordinary VACUUM remains in explicit uncommitted transactions.
- 507 uses a dedicated small persistent fixture and session-local cost delay.
- Preserve all pre-existing uncommitted user changes; do not commit without an explicit request.

---

### Task 1: Reviewed scenario help registry

**Files:**
- Create: `internal/gsbench/scenario_help.go`
- Modify: `internal/gsbench/cli.go`
- Test: `internal/gsbench/cli_test.go`

**Interfaces:**
- Produces: `ScenarioGuide`, `optimizedScenarioGuides()`, `printHelp(io.Writer, string) error`, and help parsing for `help <topic>` / `run <scenario> --help`.

- [ ] Add failing tests proving global and lock help list exactly 501–510 and 520–540, that 511/512 and an unoptimized runnable code are absent, and that scenario help explains sessions/duration/Ctrl+C.
- [ ] Run `GOCACHE=... go test ./internal/gsbench -run 'Help|Scenario'` and confirm the new assertions fail because scenario help routing does not exist.
- [ ] Implement the typed guide registry and CLI routing; make `printScenarios` consume the reviewed registry without changing the internal execution catalog.
- [ ] Re-run the focused tests and keep all existing CLI tests green.

### Task 2: Per-scenario sessions configuration

**Files:**
- Modify: `internal/gsbench/config.go`
- Modify: `configs/gsbench.cfg`
- Test: `internal/gsbench/config_test.go`
- Test: `internal/gsbench/cli_test.go`

**Interfaces:**
- Extends: `LockWorkloadConfig.For(ScenarioCode) (sessions, depth int, ok bool)` for 504–510 and 520–540.
- Validates: 504 sessions are even and in 2–10; all other published locks require at least 2.

- [ ] Add failing config and CLI tests for defaults, overrides, multi-scenario application, invalid 504 odd counts, and 511/512 rejection.
- [ ] Run the focused tests and confirm failures come from the existing 501–503-only compatibility gate.
- [ ] Extend config loading, validation, override dispatch, and sample config with exact canonical keys.
- [ ] Re-run focused tests.

### Task 3: Direct lock topologies and deterministic deadlock pairs

**Files:**
- Modify: `internal/gsbench/lock_definitions.go`
- Modify: `internal/gsbench/lock_topology.go`
- Modify: `internal/gsbench/lock_engine.go`
- Modify: `internal/gsbench/scenario_locks.go`
- Test: `internal/gsbench/lock_topology_test.go`
- Test: `internal/gsbench/lock_engine_test.go`
- Test: `internal/gsbench/scenario_locks_test.go`

**Interfaces:**
- Produces configured holder/waiter roles for 505/506/508/509/510 and 520–540.
- Produces independent deadlock pair definitions for 504 and aggregates exact `40P01` outcomes.

- [ ] Add failing table-driven tests for requested sessions, unique DDL/index names, real ALTER in 508, and matrix waiter counts.
- [ ] Add failing tests for 504 pair count, unique row allocation, two-edge evidence, and exactly one victim per pair.
- [ ] Implement the minimal topology builders and engine orchestration.
- [ ] Run all lock tests and refactor only after green.

### Task 4: Dedicated 507 VACUUM orchestration

**Files:**
- Modify: `internal/gsbench/dataset_dialect.go`
- Modify: `internal/gsbench/dataset.go`
- Create: `internal/gsbench/scenario_vacuum_lock.go`
- Modify: `internal/gsbench/register_lock_plan.go`
- Test: `internal/gsbench/dataset_dialect_test.go`
- Test: `internal/gsbench/dataset_test.go`
- Create: `internal/gsbench/scenario_vacuum_lock_test.go`

**Interfaces:**
- Creates/rearms: `<schema>.vacuum_hold_targets` using fixed trusted SQL.
- Registers: scenario 507 factory only after its gate/VACUUM/DDL evidence path exists.

- [ ] Add failing dataset tests for the dedicated table and fixed small seed.
- [ ] Add failing orchestration tests proving gate→VACUUM→DDL order, session-local cost settings, gate evidence discard, and transactional DDL rollback ownership.
- [ ] Implement the fixture and focused 507 scenario without exposing cost settings as flags.
- [ ] Run the focused 507 and dataset tests.

### Task 5: Fast interrupt and operator documentation

**Files:**
- Modify: `internal/gsbench/runner.go`
- Modify: `internal/gsbench/app.go`
- Modify: `cmd/gsbench/main_test.go`
- Modify: `README.md`
- Modify: `docs/gsbench/README.md`
- Modify: `docs/gsbench/CONFIG.md`
- Modify: `docs/scenario-reference.md`

**Interfaces:**
- On parent cancellation: return without synchronous lock Stop/Restore and exit with an interrupted status while process teardown closes tagged sessions.
- On normal completion: retain waiter-first Stop and zero-session/zero-lock verification.

- [ ] Add a failing runner/command test that a canceled lock run does not enter blocking Stop and returns promptly.
- [ ] Implement the cancellation fast path without changing normal cleanup semantics.
- [ ] Update operator docs with the approved commands, per-scenario sessions meanings, 507 fixture behavior, and 511/512 exclusion.
- [ ] Run `gofmt` on changed Go files.
- [ ] Run `GOCACHE=/Users/sqlrush/gstop/.codex-tmp/go-build-cache go test ./internal/gsbench`.
- [ ] Run `GOCACHE=/Users/sqlrush/gstop/.codex-tmp/go-build-cache go test ./cmd/gsbench`; if the sandbox blocks its listener test, report that known environmental limitation separately.
