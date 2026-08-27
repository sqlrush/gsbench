# gsbench Memory Scenarios 203–208 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace generic implementations of 203–205, 207, and 208 with bounded scenario-specific workloads that prove their intended memory conditions and pass live Og5 validation.

**Architecture:** Add product-aware read-only memory observers and three focused workload primitives: rotating scans, prepared-plan holders, and cursor holders. Compose those primitives into dedicated scenario types; reuse calibrated 201/202 sort/hash holders for 207, and publish exact scenario guides only after direct verification semantics exist.

**Tech Stack:** Go, `database/sql`, existing gsbench runner/fake SQL drivers, openGauss/GaussDB catalog views.

**Spec:** `docs/superpowers/specs/2026-08-26-gsbench-memory-scenarios-203-208-design.md`

## Global Constraints

- Do not create persistent database objects for this batch.
- Do not clear global caches, restart the database, or modify instance GUCs.
- Preserve unrelated dirty worktree edits and do not make a git commit unless the user asks.
- Missing direct evidence cannot return `SUCCESS`.
- 207 uses a fixed four-lane allocation and an internal 85% dynamic-memory stop guard.
- Ctrl+C closes tagged connections immediately and does not start a background guardian.
- Perform only focused tests, the internal package test, the command build, and required Og5 live validation; no independent review phase.

---

### Task 1: Configuration, CLI, and Publication Boundary

**Files:**
- Modify: `internal/gsbench/config.go`
- Modify: `internal/gsbench/cli.go`
- Modify: `internal/gsbench/scenario_help.go`
- Modify: `configs/gsbench.cfg`
- Test: `internal/gsbench/config_test.go`
- Test: `internal/gsbench/cli_test.go`
- Test: `internal/gsbench/scenario_help_test.go`

**Interfaces:**
- Produces: `MemoryResourceConfig` fields for 203–205, 207, and 208.
- Produces: CLI overrides `PlansPerSession`, `CursorsPerSession`, plus compatibility rules for `Workers`, `Sessions`, and `WorkMemKB`.
- Produces: optimized public set containing exactly 45 scenario codes.

- [ ] Write failing tests proving exact defaults, range validation, command compatibility, and help contents.
- [ ] Run focused tests and confirm they fail because the new fields/flags/guides do not exist.
- [ ] Add configuration structs and defaults:

```go
type MemoryResourceConfig struct {
    ChurnWorkers int
    PlanSessions int
    PlansPerSession int
    CursorSessions int
    CursorsPerSession int
    TotalSessions int
    TotalWorkMemKB int64
    TotalPlansPerSession int
    TotalCursorsPerSession int
    RetentionSessions int
    RetentionPlansPerSession int
    RetentionCursorsPerSession int
}
```

- [ ] Add `--plans-per-session` and `--cursors-per-session`, and route existing flags according to the selected scenario.
- [ ] Expand `ScenarioGuide` only for historical optimized scenarios and this batch; add `help memory` rendering.
- [ ] Run the focused configuration/CLI/help tests and confirm they pass.

### Task 2: Observer Selection and Evidence Math

**Files:**
- Create: `internal/gsbench/memory_observer.go`
- Create: `internal/gsbench/memory_observer_test.go`
- Modify: `internal/gsbench/runner.go`
- Test: `internal/gsbench/runner_test.go`

**Interfaces:**
- Produces: `MemoryObserver`, `NodeMemorySample`, `SessionMemorySample`, `BufferIOSample`, and `PlanCacheSample`.
- Produces: `memoryDelta(before, after)` and `memoryGuardExceeded(samples, 85)`.

- [ ] Write fake-driver tests for local function, global view, session view, plan size/count, buffer deltas, per-node percentage, and unavailable evidence.
- [ ] Write a runner regression test proving warnings cannot overwrite `DEGRADED`/`FAILED`.
- [ ] Run focused tests and confirm the observer types are missing and the runner regression fails.
- [ ] Implement ordered observer probes without mutating database state:

```go
type MemoryObserver interface {
    Node(context.Context) ([]NodeMemorySample, error)
    Sessions(context.Context, []string) (SessionMemorySample, error)
    PlanCache(context.Context, string) (PlanCacheSample, error)
    BufferIO(context.Context, string, []string) (BufferIOSample, error)
}
```

- [ ] Change runner warning aggregation so only `OutcomeSuccess` becomes `OutcomeCompletedWithWarnings`.
- [ ] Run focused observer/runner tests and confirm they pass.

### Task 3: Owned Memory Holders

**Files:**
- Create: `internal/gsbench/memory_holders.go`
- Create: `internal/gsbench/memory_holders_test.go`
- Modify: `internal/gsbench/scenario_workmem.go`

**Interfaces:**
- Produces: `memoryHolder` with `Prepare`, `Allocate`, `Snapshot`, and `Close` operations.
- Produces: `newPlanHolder`, `newCursorHolder`, and calibrated sort/hash holder adapters.

- [ ] Write failing tests for per-session plan/cursor counts, unique run-owned names, GPC isolation, ready barriers, and cleanup order.
- [ ] Run focused tests and confirm holder constructors are absent.
- [ ] Implement exact per-connection holders; retain session IDs read from each workload connection.
- [ ] Extract a narrow adapter from 201/202 so 207 can reuse calibrated sort/hash cursor-hold behavior without duplicating calibration.
- [ ] Run holder and existing work_mem tests and confirm they pass.

### Task 4: Scenario 203 Shared Buffer Churn

**Files:**
- Create: `internal/gsbench/scenario_memory_churn.go`
- Create: `internal/gsbench/scenario_memory_churn_test.go`
- Modify: `internal/gsbench/resource_workloads.go`
- Modify: `internal/gsbench/workload_catalog.go`

**Interfaces:**
- Consumes: `MemoryObserver.BufferIO`.
- Produces: `memoryChurnScenario` for code 203.

- [ ] Write failing tests for safe schema quoting, the three rotating payload-touch scans, worker offsets, plan requirement, working-set comparison, buffer deltas, and cleanup.
- [ ] Run focused tests and confirm the dedicated scenario is missing.
- [ ] Implement baseline metadata collection, exact worker startup, rotating scans, periodic error checks, and verification evidence.
- [ ] Register 203 to its dedicated factory and remove its runtime dependence on the generic resource worker.
- [ ] Run focused 203 tests and confirm they pass.

### Task 5: Scenarios 204 and 205

**Files:**
- Create: `internal/gsbench/scenario_memory_objects.go`
- Create: `internal/gsbench/scenario_memory_objects_test.go`
- Modify: `internal/gsbench/resource_workloads.go`

**Interfaces:**
- Consumes: plan and cursor holders plus session/plan observer samples.
- Produces: `planCacheGrowthScenario` and `sessionContextGrowthScenario`.

- [ ] Write failing lifecycle tests for baseline, allocation, hold, direct evidence, normal release, and fast interrupt declarations.
- [ ] Run focused tests and confirm both dedicated types are missing.
- [ ] Implement 204 with per-session prepared-plan targets and session-local GPC-store isolation.
- [ ] Implement 205 with per-session long transactions, cursors, Portal creation, and exact cleanup.
- [ ] Register 204/205 dedicated factories and run their focused tests.

### Task 6: Scenarios 207 and 208

**Files:**
- Create: `internal/gsbench/scenario_memory_composite.go`
- Create: `internal/gsbench/scenario_memory_composite_test.go`
- Modify: `internal/gsbench/resource_workloads.go`

**Interfaces:**
- Consumes: all holder types and node/session observers.
- Produces: `totalMemoryPressureScenario`, `memoryRetentionScenario`, and `distributeMemoryLanes(total int)`.

- [ ] Write failing tests for minimum session counts, deterministic lane distribution, all-ready barrier, node deltas, 85% guard, quiet operations, 80% retention, and release.
- [ ] Run focused tests and confirm they fail.
- [ ] Implement 207 fixed four-lane orchestration and periodic node guard sampling.
- [ ] Implement 208 allocate/quiet/release phases using owned connections that remain open throughout `duration`.
- [ ] Register both factories, remove obsolete generic composite code, and run focused tests.

### Task 7: Interrupt, Documentation, and Local Verification

**Files:**
- Modify: `internal/gsbench/runner_test.go`
- Modify: `README.md`
- Modify: `docs/gsbench/README.md`
- Modify: `docs/gsbench/CONFIG.md`
- Modify: `docs/scenario-reference.md`
- Modify: `docs/scenario-catalog-and-data-design.md`

**Interfaces:**
- Produces: complete operator-facing semantics and verified fast-exit behavior.

- [ ] Add tests proving all five scenarios implement `FastExitOnInterrupt()` and normal Stop releases tagged sessions.
- [ ] Update help/config/reference documentation with exact commands and scenario-specific duration semantics.
- [ ] Run `gofmt` on changed Go files.
- [ ] Run `GOCACHE=/Users/sqlrush/gstop/.codex-tmp/go-build-cache GOPROXY=off go test ./internal/gsbench -count=1` and fix failures.
- [ ] Run `GOCACHE=/Users/sqlrush/gstop/.codex-tmp/go-build-cache GOPROXY=off go build -buildvcs=false ./cmd/gsbench` and fix failures.

### Task 8: Og5 Live Proof Loop

**Files:**
- Modify as failures require: scenario, observer, configuration, and documentation files above.
- Record: `progress.md` and `findings.md`.

**Interfaces:**
- Consumes: built gsbench binary and existing Og5 access/configuration.
- Produces: live evidence that every scenario starts, reproduces its intended condition, and cleans up.

- [ ] Discover Og5 access and inspect capabilities without printing credentials.
- [ ] Run `doctor`, `status`, and safe dataset checks.
- [ ] Run 203 and require sequential scans, sufficient working set, buffer-read delta, zero errors, and zero tagged sessions after stop.
- [ ] Run 204 and require exact plan count, plan/session-memory delta, GPC isolation, and release.
- [ ] Run 205 and require exact cursor count, session-memory delta, and release.
- [ ] Run 207 and require four lanes, node-memory delta below the guard, and release.
- [ ] Run 208 and require no quiet-phase operations, tagged sessions retained, at least 80% retained session-memory delta, and release.
- [ ] For each failed criterion, record the exact evidence, diagnose the root cause, add a failing regression test, implement the smallest correction, rerun local focused tests, and rerun that Og5 scenario.
- [ ] Finish only when all five meet their direct success criteria or an external Og5 limitation has been demonstrated with exact database evidence.
