# gsbench Complete Homepage Documentation Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Publish a detailed GitHub homepage that contains the complete 90-scenario reference and the complete environment initialization, recovery, cleanup, and schema-deletion guide.

**Architecture:** Keep two independently readable canonical documents under `docs/`, then embed their complete content into the repository `README.md`. Derive scenario facts from the current catalog and design document, and derive every lifecycle command from the current CLI/help and implementation so documentation cannot advertise unsupported behavior.

**Tech Stack:** GitHub-flavored Markdown, Go CLI source inspection, shell-based documentation validation, Git.

## Global Constraints

- README must contain the complete body of both documents, not only links or summaries.
- The scenario reference must cover all 90 unique three-digit codes.
- Current status must remain 65 registered factories and 25 deferred catalog entries.
- `restore` keeps benchmark data; `cleanup` keeps benchmark data; `cleanup --data` drops only `data.schema`.
- No instruction may issue or recommend `DROP DATABASE`.
- Destructive examples use the default schema `gsbench` and require dry-run/status checks first.
- Commands and flags must match `gsbench help` and current implementation.
- Do not include passwords, tokens, customer addresses, or local absolute paths.

---

### Task 1: Build the complete scenario reference

**Files:**
- Create: `docs/scenario-reference.md`
- Read: `internal/gsbench/scenario_catalog.go`
- Read: `internal/gsbench/register_lock_plan.go`
- Read: `internal/gsbench/resource_workloads.go`
- Read: `internal/gsbench/plan_definitions.go`
- Read: `docs/scenario-catalog-and-data-design.md`

**Interfaces:**
- Consumes: Current 90-code catalog, 65 factory registrations, scenario SQL/commands, applicability and risk metadata.
- Produces: A standalone scenario reference with one primary table row per scenario and detailed category sections.

- [ ] **Step 1: Capture the authoritative catalog**

Run:

```bash
./gsbench scenarios > /tmp/gsbench-scenarios.txt
awk '$1 ~ /^[0-9][0-9][0-9]$/ {print $1}' /tmp/gsbench-scenarios.txt | sort -u | wc -l
```

Expected: `90`.

- [ ] **Step 2: Write the catalog columns**

Create `docs/scenario-reference.md` with these columns for every code:

```markdown
| 编号 | 类别 | 正式名称 | 中文故障说明 | 状态 | 风险 | 适用范围 | 制造方式 | 观测重点 | 恢复 |
```

Use only `已实现`, `暂未实现`, and `依拓扑判定` descriptions consistent with the runtime catalog. Do not call a deferred factory runnable.

- [ ] **Step 3: Add category-level execution details**

For CPU, memory, I/O/network, connection/thread, lock/concurrency, plan/hard-parse, HA/cluster, and maintenance, document:

```text
preconditions → SQL/command → object → expected symptom → stop behavior → restore action
```

Include the holder/waiter modes for 520–540, statistics/index mutations for 601–606, and why 206/209/305/341–343/405/507/511–512/626/701–706/721–728 are deferred or topology dependent.

- [ ] **Step 4: Validate catalog completeness**

Run:

```bash
rg '^\| [0-9]{3} \|' docs/scenario-reference.md |
  sed -E 's/^\| ([0-9]{3}) .*/\1/' |
  sort -u |
  wc -l
```

Expected: `90`.

- [ ] **Step 5: Check unsafe or contradictory wording**

Run:

```bash
rg -n 'TBD|TODO|均已实现|自动恢复上一场景|DROP DATABASE' docs/scenario-reference.md
```

Expected: no output.

### Task 2: Build the complete environment lifecycle guide

**Files:**
- Create: `docs/environment-lifecycle.md`
- Read: `configs/gsbench.cfg`
- Read: `internal/gsbench/cli.go`
- Read: `internal/gsbench/app.go`
- Read: `internal/gsbench/status.go`
- Read: `internal/gsbench/dataset.go`
- Read: `internal/gsbench/dataset_dialect.go`
- Read: `internal/gsbench/dataset_capacity.go`

**Interfaces:**
- Consumes: CLI flags, capacity guards, dataset schema/DDL, cleanup plan, configuration defaults.
- Produces: A standalone copy/paste operations guide.

- [ ] **Step 1: Document installation and configuration**

Include:

```bash
git clone https://github.com/sqlrush/gsbench.git
cd gsbench
go build -o gsbench ./cmd/gsbench
cp configs/gsbench.cfg gsbench.cfg
chmod 600 gsbench.cfg
export GSBENCH_PASSWORD='replace-me'
./gsbench doctor -c gsbench.cfg
```

Explain the config priority: `-c` → `GSBENCH_CONFIG` → `./gsbench.cfg` → `./configs/gsbench.cfg`.

- [ ] **Step 2: Document initialization and capacity controls**

Explain the effective limit:

```text
requested --size
≤ data.max_size_gb
≤ safety.profile_cap_gb
≤ 2TB hard CLI limit
≤ verified available capacity after free-space reserve
```

Provide complete 5GB, 100GB, and 2TB examples, each with config changes, dry-run, real init, status/object verification, and incremental rerun behavior.

- [ ] **Step 3: Document centralized and distributed DDL**

List every initialized object and distribution rule. At minimum include:

```text
fact_sales       HASH(sale_date,customer_id)
orders           HASH(customer_id)
order_items      HASH(order_id)
plan_data        HASH(dist_key)
lock targets     HASH(dist_key)
dimension tables REPLICATION
metadata tables  HASH(primary identity) or REPLICATION as implemented
```

Use the exact rules from `dataset_dialect.go`; correct this illustrative list wherever the implementation differs.

- [ ] **Step 4: Document the runtime lifecycle**

Provide copy/paste sequences for:

```bash
./gsbench scenarios
./gsbench doctor
./gsbench run -s 101 -d 1m --dry-run
./gsbench run -s 101 -d 1m
./gsbench status
./gsbench stop --run-id RUN_ID
./gsbench restore --run-id RUN_ID --dry-run
./gsbench restore --run-id RUN_ID
```

State that a new run never waits for or automatically restores previous residual state.

- [ ] **Step 5: Document recovery, cleanup, and schema deletion**

Use the exact safe sequence:

```bash
./gsbench status
./gsbench restore --dry-run
./gsbench restore
./gsbench cleanup --dry-run
./gsbench cleanup
./gsbench cleanup --data --dry-run
./gsbench cleanup --data
```

Explain that `cleanup --data` executes `DROP SCHEMA "<data.schema>" CASCADE` after recovery, does not drop the database, and requires `init` before another run.

- [ ] **Step 6: Add SQL verification**

Include read-only SQL for schema existence, table/index inventory, relation sizes, row estimates, journal/runs, tagged sessions, locks, and final schema deletion verification. Every SQL example must use a replaceable schema variable or the safe default `gsbench`.

- [ ] **Step 7: Validate lifecycle semantics**

Run:

```bash
rg -n 'restore --dry-run|cleanup --dry-run|cleanup --data --dry-run|DROP SCHEMA|不删除数据库|100GB|2TB' docs/environment-lifecycle.md
```

Expected: every required concept appears.

### Task 3: Embed both complete documents into the GitHub homepage

**Files:**
- Modify: `README.md`
- Read: `docs/scenario-reference.md`
- Read: `docs/environment-lifecycle.md`

**Interfaces:**
- Consumes: The two completed standalone documents.
- Produces: A repository homepage containing both full bodies and a usable table of contents.

- [ ] **Step 1: Preserve a short homepage header**

README starts with:

```markdown
# gsbench

面向 openGauss/GaussDB 的轻量故障与压力场景模拟工具。
```

Follow with support status, safety warning, table of contents, and links to the standalone documents.

- [ ] **Step 2: Embed the complete lifecycle guide**

Copy every substantive section from `docs/environment-lifecycle.md` into README under:

```markdown
# 第一部分：环境初始化、恢复、清理与删除
```

- [ ] **Step 3: Embed the complete scenario reference**

Copy every substantive section from `docs/scenario-reference.md` into README under:

```markdown
# 第二部分：90 个故障场景完整参考
```

- [ ] **Step 4: Validate homepage completeness**

Run:

```bash
test "$(rg '^\| [0-9]{3} \|' README.md | sed -E 's/^\| ([0-9]{3}) .*/\1/' | sort -u | wc -l | tr -d ' ')" = 90
rg -n 'cleanup --data|DROP SCHEMA|不删除数据库|100GB|2TB' README.md
```

Expected: 90 unique codes and every lifecycle keyword present.

- [ ] **Step 5: Compare the standalone and embedded content**

Check every heading from each standalone document is represented on the homepage:

```bash
for file in docs/environment-lifecycle.md docs/scenario-reference.md; do
  while IFS= read -r heading; do
    title=${heading#*\# }
    rg -F -- \"$title\" README.md >/dev/null
  done < <(rg '^#{1,6} ' \"$file\")
done
```

Expected: exit code `0`.

### Task 4: Review, verify, commit, and publish

**Files:**
- Modify: `README.md`
- Create: `docs/scenario-reference.md`
- Create: `docs/environment-lifecycle.md`

**Interfaces:**
- Consumes: Completed documentation.
- Produces: Reviewed Git commit published to `sqlrush/gsbench` `main`.

- [ ] **Step 1: Review the exact scope**

Run:

```bash
git status -sb
git diff --stat
git diff --check
```

Expected: only README, the two guides, and approved design/plan documentation are changed.

- [ ] **Step 2: Run documentation and repository validation**

Run:

```bash
go test ./... -count=1
go vet ./...
test "$(./gsbench scenarios | awk '$1 ~ /^[0-9][0-9][0-9]$/ {n++} END {print n+0}')" = 90
```

Expected: exit code `0`.

- [ ] **Step 3: Review for destructive-command safety and secrets**

Run:

```bash
if rg -n 'DROP DATABASE|/Users/sqlrush|eyJhbGci|BEGIN .*PRIVATE KEY' README.md docs; then
  exit 1
fi
```

Expected: no output and exit code `0`.

- [ ] **Step 4: Commit explicitly scoped files**

Run:

```bash
git add README.md docs/scenario-reference.md docs/environment-lifecycle.md \
  docs/superpowers/specs/2026-07-29-gsbench-homepage-documentation-design.md \
  docs/superpowers/plans/2026-07-29-gsbench-homepage-documentation.md
git commit -m "docs: publish complete gsbench operations guide"
```

- [ ] **Step 5: Push and verify GitHub main**

Run:

```bash
git push origin main
gh repo view sqlrush/gsbench --json visibility,defaultBranchRef,url
gh api repos/sqlrush/gsbench/commits/main --jq '{sha:.sha,message:.commit.message}'
```

Expected: public repository, default branch `main`, and the new documentation commit at its head.
