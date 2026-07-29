# gsbench Linux Release Artifacts Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build and publish gsbench v1.1.0 Linux amd64/arm64 binary archives, a detailed Chinese installation guide, a three-sheet 90-scenario Excel workbook, and checksums under `release/`.

**Architecture:** Build both static binaries from the same Git revision into a temporary staging directory, package each with the same reviewed configuration and documentation, and publish only the final archives. Generate the Excel workbook from the reviewed scenario reference so the workbook cannot invent a second status catalog, then validate all artifacts before committing.

**Tech Stack:** Go cross-compilation, POSIX shell tools, tar/gzip, SHA-256, Excel `.xlsx`, Git.

## Global Constraints

- Version is `v1.1.0`; do not change functional source code or the version constant.
- Targets are exactly `linux/amd64` and `linux/arm64`.
- Builds use `CGO_ENABLED=0`, `-trimpath`, and `-ldflags="-s -w"`.
- Final tracked artifacts live only under `release/`, plus this approved spec/plan.
- Each archive contains `gsbench`, config, install guide, README, scenario reference, and lifecycle guide.
- Excel contains exactly 90 scenario rows, 21 lock-matrix rows, and summary formulas derived from the main sheet.
- No `DROP DATABASE` instruction, actual password, token, customer address, or local absolute path.
- `cleanup --data --dry-run` appears only as a prohibition because v1.1.0 still deletes the schema.
- Do not create a GitHub Release page or tag; publish the repository directory to `main`.

---

### Task 1: Write the standalone installation and usage guide

**Files:**
- Create: `release/INSTALL.md`
- Read: `README.md`
- Read: `docs/environment-lifecycle.md`
- Read: `configs/gsbench.cfg`
- Read: `internal/gsbench/cli.go`

**Interfaces:**
- Consumes: Current v1.1.0 CLI behavior and reviewed lifecycle safety limits.
- Produces: One installation guide copied unchanged into both architecture archives.

- [ ] **Step 1: Create the guide structure**

Write sections in this order:

```text
supported platforms → choose architecture → checksum → extract →
install directory → database config → password env → doctor →
init → run/status/stop → restore/cleanup → background execution →
upgrade/uninstall → troubleshooting
```

- [ ] **Step 2: Add architecture and checksum commands**

Include:

```bash
uname -m
sha256sum -c SHA256SUMS
tar -xzf gsbench-v1.1.0-linux-amd64.tar.gz
tar -xzf gsbench-v1.1.0-linux-arm64.tar.gz
```

Map `x86_64` to amd64 and `aarch64`/`arm64` to arm64.

- [ ] **Step 3: Add non-root and system installation**

Include a non-root `/opt/gsbench` example and an optional `/usr/local/bin/gsbench` symlink/copy example. Configuration remains outside the binary and password is supplied only through:

```bash
export GSBENCH_PASSWORD='replace-with-test-database-password'
```

- [ ] **Step 4: Add the verified lifecycle**

Include:

```bash
./gsbench scenarios
./gsbench doctor -c configs/gsbench.cfg
./gsbench init -c configs/gsbench.cfg --size 5GB --dry-run
./gsbench init -c configs/gsbench.cfg --size 5GB
./gsbench run -c configs/gsbench.cfg -s 101 -d 1m --dry-run
./gsbench run -c configs/gsbench.cfg -s 101 -d 1m
./gsbench status -c configs/gsbench.cfg
./gsbench restore -c configs/gsbench.cfg --dry-run
./gsbench restore -c configs/gsbench.cfg
./gsbench cleanup -c configs/gsbench.cfg --dry-run
./gsbench cleanup -c configs/gsbench.cfg
```

Keep schema deletion separate and require explicit confirmation before:

```bash
./gsbench cleanup -c configs/gsbench.cfg --data
```

- [ ] **Step 5: Document v1.1.0 limits**

State:

- `cleanup --data --dry-run` is forbidden because it still drops `data.schema`.
- CLI `--size` overrides `data.max_size_gb`.
- `safety.profile_cap_gb` is read but not enforced.
- The hard size limit is 2TB plus verified capacity/free-space checks.
- Distributed real init remains unavailable without verified per-primary-DN provider wiring.

- [ ] **Step 6: Validate the guide**

Run:

```bash
rg -n 'linux-amd64|linux-arm64|sha256sum|doctor|init|restore|cleanup --data|2TB|profile_cap_gb' release/INSTALL.md
```

Expected: every required topic is present.

Check forbidden executable guidance:

```bash
if rg -n 'DROP DATABASE|/Users/sqlrush|eyJhbGci|BEGIN .*PRIVATE KEY' release/INSTALL.md; then
  exit 1
fi
```

Expected: no output.

### Task 2: Build and package both Linux architectures

**Files:**
- Create: `release/gsbench-v1.1.0-linux-amd64.tar.gz`
- Create: `release/gsbench-v1.1.0-linux-arm64.tar.gz`
- Read: `release/INSTALL.md`
- Read: `configs/gsbench.cfg`
- Read: `README.md`
- Read: `docs/scenario-reference.md`
- Read: `docs/environment-lifecycle.md`

**Interfaces:**
- Consumes: Current source and Task 1 installation guide.
- Produces: Two self-contained release archives.

- [ ] **Step 1: Establish a safe temporary staging root**

Run:

```bash
release_stage_dir=$(mktemp -d)
test -n "$release_stage_dir"
test "$release_stage_dir" != "/"
```

Use explicit subdirectories:

```text
$release_stage_dir/gsbench-v1.1.0-linux-amd64
$release_stage_dir/gsbench-v1.1.0-linux-arm64
```

- [ ] **Step 2: Build amd64**

Run:

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
  go build -trimpath -ldflags="-s -w" \
  -o "$release_stage_dir/gsbench-v1.1.0-linux-amd64/gsbench" \
  ./cmd/gsbench
```

- [ ] **Step 3: Build arm64**

Run:

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 \
  go build -trimpath -ldflags="-s -w" \
  -o "$release_stage_dir/gsbench-v1.1.0-linux-arm64/gsbench" \
  ./cmd/gsbench
```

- [ ] **Step 4: Populate package files**

For each architecture:

```text
configs/gsbench.cfg
INSTALL.md
README.md
docs/scenario-reference.md
docs/environment-lifecycle.md
```

Set the binary to `0755` and all copied text files to `0644`.

- [ ] **Step 5: Verify binary metadata before packaging**

Run `file` and `go version -m` for both outputs. Expected:

```text
amd64: ELF 64-bit LSB executable, x86-64
arm64: ELF 64-bit LSB executable, ARM aarch64
GOOS=linux
GOARCH=amd64 or arm64
CGO_ENABLED=0
```

Scan both binaries:

```bash
strings <binary> | rg '/Users/sqlrush|github-publish-gsbench'
```

Expected: no output.

- [ ] **Step 6: Create final archives**

From the staging root, run with macOS metadata disabled:

```bash
COPYFILE_DISABLE=1 tar -czf <repo>/release/gsbench-v1.1.0-linux-amd64.tar.gz \
  gsbench-v1.1.0-linux-amd64
COPYFILE_DISABLE=1 tar -czf <repo>/release/gsbench-v1.1.0-linux-arm64.tar.gz \
  gsbench-v1.1.0-linux-arm64
```

- [ ] **Step 7: Validate archive inventory**

Run:

```bash
tar -tzf release/gsbench-v1.1.0-linux-amd64.tar.gz
tar -tzf release/gsbench-v1.1.0-linux-arm64.tar.gz
```

Expected: each archive has one top-level version/architecture directory, exactly the six required files, and no `._*` or `.DS_Store`.

### Task 3: Generate the Excel scenario workbook

**Files:**
- Create: `release/gsbench-scenarios-v1.1.0.xlsx`
- Read: `docs/scenario-reference.md`
- Read: `internal/gsbench/lock_matrix.go`

**Interfaces:**
- Consumes: Reviewed 90-row scenario table and 21-row lock matrix.
- Produces: A styled, filterable, three-sheet workbook.

- [ ] **Step 1: Load the spreadsheet skill**

Read the available spreadsheet skill completely and use its required workbook tooling. Do not generate `.xlsx` by hand-written ZIP/XML.

- [ ] **Step 2: Extract authoritative rows**

Parse the main Markdown table header:

```text
编号 | 类别 | 正式名称 | 中文故障说明 | 状态 | 风险 | 适用范围 | 制造方式 | 观测重点 | 恢复
```

Assert 90 unique codes and sort numerically.

- [ ] **Step 3: Create `场景清单`**

Write the ten columns and 90 rows. Apply:

- dark header fill, white bold text;
- frozen first row and auto-filter;
- three-digit number format `000`;
- wrap text/top alignment;
- readable widths;
- restrained status and risk colors.

- [ ] **Step 4: Create `锁模式矩阵`**

Write 520–540 with:

```text
编号 | 正式名称 | Holder 模式 | Waiter 模式 | 冲突说明
```

Assert 21 rows and compare holder/waiter values to `lock_matrix.go`.

- [ ] **Step 5: Create `分类统计`**

Write eight category rows plus totals. Use formulas referencing `场景清单` for:

- total scenarios;
- implemented count;
- deferred count;
- risk A/B/C counts.

The total row must calculate 90, 65, and 25 from formulas.

- [ ] **Step 6: Reopen and validate workbook**

Reopen the saved file with the spreadsheet tool and verify:

- sheet names exactly `场景清单`, `锁模式矩阵`, `分类统计`;
- data rows 90 and 21;
- no duplicate scenario code;
- formulas are present and have no error values;
- freeze panes/filter/number format/column widths persisted.

Render or inspect a preview of all three sheets for readability.

### Task 4: Generate checksums and perform release acceptance

**Files:**
- Create: `release/SHA256SUMS`
- Verify: all `release/` artifacts

**Interfaces:**
- Consumes: Task 1–3 deliverables.
- Produces: Verifiable, complete release directory.

- [ ] **Step 1: Generate checksums**

From `release/`, run:

```bash
shasum -a 256 \
  gsbench-v1.1.0-linux-amd64.tar.gz \
  gsbench-v1.1.0-linux-arm64.tar.gz \
  gsbench-scenarios-v1.1.0.xlsx \
  INSTALL.md > SHA256SUMS
```

- [ ] **Step 2: Verify checksums**

Run:

```bash
shasum -a 256 -c SHA256SUMS
```

Expected: all four files report `OK`.

- [ ] **Step 3: Run repository checks**

Run:

```bash
go test ./... -count=1
go vet ./...
git diff --check
```

Expected: exit code `0`.

- [ ] **Step 4: Verify exact release inventory**

Run:

```bash
find release -maxdepth 1 -type f -print | sort
```

Expected: exactly:

```text
release/INSTALL.md
release/SHA256SUMS
release/gsbench-scenarios-v1.1.0.xlsx
release/gsbench-v1.1.0-linux-amd64.tar.gz
release/gsbench-v1.1.0-linux-arm64.tar.gz
```

- [ ] **Step 5: Review tracked scope**

Run:

```bash
git status -sb
git diff --stat
git diff --check
```

Expected: release files and the approved design/plan only; no functional source changes.

### Task 5: Commit and publish

**Files:**
- Add: `release/`
- Add: `docs/superpowers/specs/2026-07-29-gsbench-release-artifacts-design.md`
- Add: `docs/superpowers/plans/2026-07-29-gsbench-release-artifacts.md`

**Interfaces:**
- Consumes: Fully verified release directory.
- Produces: Public repository `main` containing the release artifacts.

- [ ] **Step 1: Stage explicit paths**

Run:

```bash
git add release \
  docs/superpowers/specs/2026-07-29-gsbench-release-artifacts-design.md \
  docs/superpowers/plans/2026-07-29-gsbench-release-artifacts.md
git diff --cached --check
```

- [ ] **Step 2: Commit**

Run:

```bash
git commit -m "release: add gsbench v1.1.0 linux packages"
```

- [ ] **Step 3: Push main**

Run:

```bash
git push origin main
```

- [ ] **Step 4: Verify remote**

Run:

```bash
gh repo view sqlrush/gsbench --json visibility,defaultBranchRef,url
gh api repos/sqlrush/gsbench/commits/main --jq '{sha:.sha,message:.commit.message}'
```

Expected: public repository, default branch `main`, and the release commit at the branch head.
