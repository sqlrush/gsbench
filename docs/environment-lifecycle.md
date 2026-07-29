# gsbench 环境生命周期操作指南

本文是 `gsbench` 数据集、运行、恢复和清理的可复制操作手册。默认 schema 为 `gsbench`；配置中的 `data.schema` 必须是安全 SQL 标识符（字母或下划线开头，后续仅字母、数字或下划线）。所有数据集操作只作用于这个 schema，**不删除数据库**。

先在非生产实例或经批准的压测窗口中执行。`doctor` 会探测产品、拓扑、节点和场景适用性；它不会替代数据库管理员的容量与变更审批。

## 1. 安装与配置

```bash
git clone https://github.com/sqlrush/gsbench.git
cd gsbench
go build -o gsbench ./cmd/gsbench
cp configs/gsbench.cfg gsbench.cfg
chmod 600 gsbench.cfg
export GSBENCH_PASSWORD='replace-me'
./gsbench doctor -c gsbench.cfg
```

将 `gsbench.cfg` 中的 `[database]` 主机、端口、数据库和用户改为目标环境。密码默认从 `database.password_env`（发布配置默认是 `GSBENCH_PASSWORD`）读取；不要把密码写入版本库。也可以在同一发布目录的可信配置中通过 `database.password_config` 复用 `main.db_password`。

配置文件的选择优先级为：`-c`（或 `--config`）→ `GSBENCH_CONFIG` → `./gsbench.cfg` → `./configs/gsbench.cfg`。因此上面的复制步骤后，不带 `-c` 的命令会使用当前目录的 `gsbench.cfg`；若使用别处的配置，请每条命令都加 `-c /path/to/gsbench.cfg`。

发布配置的关键默认值如下：

```ini
[data]
schema = gsbench
max_size_gb = 5
min_free_disk_percent = 20
reuse_existing = true
capacity_provider = auto
physical_size_provider = auto

[safety]
profile_cap_gb = 256
restore_timeout = 10m
```

`min_free_disk_percent` 必须在 10–90 之间。`capacity_provider=auto` 对本地回环或 Unix socket 端点检查服务器实际 `data_directory`；对远程集中式端点要求默认 tablespace 有有限的 `spcmaxsize` 配额。它不会以客户端路径代替服务器路径。`physical_size_provider=auto` 在集中式目标使用目录中每个普通表的 heap 加索引大小。

运行 `./gsbench doctor` 成功只表示所探测目标受支持、场景的适用性已报告；初始化仍会执行容量和物理大小检查。分布式环境的每个 primary DN 容量与物理大小 provider 在当前构建中尚未接线：dry-run 可报告计划和不可用状态，真实 `init` 会拒绝继续，直到提供经验证的 provider。

## 2. 初始化、目标大小和容量闸门

`init` 接受 `--size`，格式为 `1GB` 到 `2TB`（最多两位小数）；其中 `GB` 和 `TB` 分别按 2^30 与 2^40 字节解析。没有 `--size` 时，目标是 `data.max_size_gb`；若配置没有此项，`quick` 默认 5GB、`stress` 默认 20GB。

实现中的有效检查顺序是：

```text
1GB ≤ requested --size ≤ 2TB hard CLI limit
或（未指定 --size）target = data.max_size_gb，且 data.max_size_gb ≤ 2TB
target ≤ verified available capacity after free-space reserve
```

其中可用容量为已验证目标存储的 `free_bytes - total_bytes × data.min_free_disk_percent`；分布式目标还要求每个 primary DN 都能容纳按 primary DN 数量向上取整后的份额。每个写入批次前会再次检查预留空间，物理测量超过目标会报错。

请注意，以下常被写成“`requested --size ≤ data.max_size_gb ≤ safety.profile_cap_gb ≤ 2TB`”的链条**不是当前实现**：`--size` 会覆盖 `data.max_size_gb`，`safety.profile_cap_gb` 会被读取但当前不参与 `BenchConfig.Validate` 或 `PlanDataset` 的数据集限额判断。为便于审计，下面的示例仍将 `data.max_size_gb`、`profile_cap_gb` 和请求值设为一致；不要把 `profile_cap_gb` 当作实际防线。

### 5GB 基线

在 `gsbench.cfg` 的相应节设置（或保留发布默认）：

```ini
[data]
max_size_gb = 5
min_free_disk_percent = 20

[safety]
profile_cap_gb = 5
```

先只显示计划和已有批次的高水位：

```bash
./gsbench init --size 5GB --dry-run
```

确认输出中的 `available_for_data_bytes` 至少覆盖目标后，执行实际初始化并检查：

```bash
./gsbench init --size 5GB
./gsbench status
psql "host=127.0.0.1 port=5432 dbname=postgres user=gaussdb" -v schema=gsbench <<'SQL'
SELECT to_regnamespace(:'schema') AS schema_exists;
SQL
```

增量重跑（目标仍为 5GB）不会缩容或重插已提交批次：

```bash
./gsbench init --size 5GB --dry-run
./gsbench init --size 5GB
```

dry-run 对每个批量表输出 `current_high_water`、`remaining_rows`；它只是逻辑计划行数与已提交高水位的差值，不是成功判据。真实初始化成功应结合 `init SUCCESS`、无错误，以及日志中的 `dataset final_size_bytes` 已进入期望物理目标区间来判断。物理大小达到目标约 95% 后，带权重的 optional 表可以正常停止，即使这些表仍有 `remaining_rows>0`。只有物理大小尚未达到目标区间时，正的 `remaining_rows` 才表示可以继续追加；此前中断也会从 `high_water + 1` 继续。要从 5GB 扩到 100GB，先将配置改成下一节的 `max_size_gb = 100`（`profile_cap_gb = 100` 仅供审计），然后执行：

```bash
./gsbench init --size 100GB --dry-run
./gsbench init --size 100GB
```

预期输出会将可扩展表的 `target_rows` 提高到 100GB 计划值，并从既有高水位追加；不会重建 schema，也不会缩小固定表。实际目标由 `--size 100GB` 决定，而不是 `max_size_gb` 或 `profile_cap_gb`。

### 100GB 初始化

先在配置中提高可审计的默认目标和文档性 profile 值：

```ini
[data]
max_size_gb = 100
min_free_disk_percent = 20

[safety]
profile_cap_gb = 100
```

然后按以下顺序执行：

```bash
./gsbench doctor
./gsbench init --size 100GB --dry-run
./gsbench init --size 100GB
./gsbench status
psql "host=127.0.0.1 port=5432 dbname=postgres user=gaussdb" -v schema=gsbench <<'SQL'
SELECT count(*) AS tables
FROM pg_catalog.pg_tables
WHERE schemaname = :'schema';
SQL
```

100GB 的同目标重跑与 5GB 相同；dry-run 只查看计划差值和高水位，不能单独判定初始化是否完成：

```bash
./gsbench init --size 100GB --dry-run
./gsbench init --size 100GB
```

100GB 的完成判定同样不要求每张表的 `remaining_rows` 为零：检查真实命令的 `init SUCCESS`、无错误和 `dataset final_size_bytes` 的期望物理目标区间。达到约 95% 物理目标后，optional weighted 表留下正的 `remaining_rows` 是正常的；只有物理大小尚未到达该区间时，正数才提示可从各自 `high_water + 1` 继续追加。要由 100GB 扩到 2TB，先把 `[data] max_size_gb` 改为 `2048`（并可将未强制执行的 `profile_cap_gb` 改为 `2048` 以留下审计记录），确认 2TB 的真实容量条件后执行：

```bash
./gsbench init --size 2TB --dry-run
./gsbench init --size 2TB
```

预期为只追加可扩展表，不缩容、不重复已经提交的批次。这里 `--size 2TB` 覆盖 `max_size_gb`；`profile_cap_gb` 不限制请求，不能用它替代容量核验。

### 2TB 初始化

2TB 是 CLI 的硬上限，而不是容量保证。集中式目标必须有经过验证的可用空间，且保留空间之后仍可容纳 2TB；远程集中式目标还必须配置有限的默认 tablespace `spcmaxsize`。分布式目标在本构建没有已接线的 per-primary-DN provider，不能做真实的 2TB 初始化。

```ini
[data]
max_size_gb = 2048
min_free_disk_percent = 20

[safety]
profile_cap_gb = 2048
```

```bash
./gsbench doctor
./gsbench init --size 2TB --dry-run
./gsbench init --size 2TB
./gsbench status
psql "host=127.0.0.1 port=5432 dbname=postgres user=gaussdb" -v schema=gsbench <<'SQL'
SELECT pg_size_pretty(sum(pg_total_relation_size(c.oid))) AS dataset_size
FROM pg_catalog.pg_class AS c
JOIN pg_catalog.pg_namespace AS n ON n.oid = c.relnamespace
WHERE n.nspname = :'schema' AND c.relkind = 'r';
SQL
```

不要把 dry-run 的容量回退值当成真实容量证明：当 provider 不可用时，dry-run 以合成容量生成计划并记录 `capacity_status=unavailable`；非 dry-run 会失败。

2TB 同目标的增量重跑可恢复中断，但不会增加已完成目标或缩容：

```bash
./gsbench init --size 2TB --dry-run
./gsbench init --size 2TB
```

期待 dry-run 显示每表的 `current_high_water` 与 `remaining_rows`。2TB 的成功验收看真实 `init SUCCESS`、无错误和 `dataset final_size_bytes` 的期望物理目标区间；达到约 95% 后 optional weighted 表仍有正的 `remaining_rows` 也属正常，不表示失败或必须继续。只有尚未达到物理目标区间时，正数才提示可从未提交位置继续追加。2TB 已是硬 CLI 上限，**不能再扩容**：不要尝试更大的 `--size` 或提高 `max_size_gb` 到 2048 以上，解析/配置校验会拒绝它们。若需要不同的全新数据集，先遵循第 5 节的恢复、核验和已批准 schema 删除流程，再以所需但不超过 2TB 的目标重新 `init`。

### 增量（可恢复）初始化

初始化创建缺失 schema、表和索引，验证既有对象，并在 `meta_batches` 中为每个填充表记录提交的 `high_water`。重跑同一或更大目标会从高水位后的下一行继续，不重复已提交批次；中断后先执行 `init --dry-run` 可查看 `current_high_water`、`remaining_rows` 和批次数。`remaining_rows` 仅表示计划差值：达到约 95% 物理目标后 optional weighted 表仍可能为正；只有实际物理大小尚未达到目标区间时，它才表示应继续追加。目标变小不会删除行（输出会报告 `action=no_shrink`）。

`data.reuse_existing` 会被读取，但当前初始化路径并未据此分支；不要把设为 `false` 当作“重新建库”或“清空数据”。需要从零开始时，完成恢复后使用本指南的 `cleanup --data`，再执行 `init`。

## 3. 初始化对象与集中/分布式 DDL

集中式 openGauss 和非分布式目标会创建同一组表和索引，DDL **不含** `DISTRIBUTE BY`。只有 `ProductGaussDB + TopologyDistributed` 使用以下明确的分布策略；这里的键来自实际 `dataset_dialect.go`，不是示意键。

| 表 | 分布式 DDL |
| --- | --- |
| `meta_dataset` | `DISTRIBUTE BY REPLICATION` |
| `meta_runs`, `meta_journal` | `DISTRIBUTE BY HASH (run_id)` |
| `meta_batches` | `DISTRIBUTE BY HASH (table_name)` |
| `meta_plan_cache` | `DISTRIBUTE BY HASH (signature)` |
| `customers`, `accounts`, `orders`, `order_items` | `DISTRIBUTE BY HASH (dist_key)` |
| `dim_product`, `dim_store` | `DISTRIBUTE BY REPLICATION` |
| `fact_sales`, `sort_data`, `network_ingress`, `global_cache_targets`, `plan_data` | `DISTRIBUTE BY HASH (dist_key)` |
| `hardparse_targets` | `DISTRIBUTE BY HASH (lookup_key)` |
| `lock_targets`, `lock_table_targets`, `lock_ddl_targets`, `lock_mode_targets` | `DISTRIBUTE BY HASH (dist_key)` |
| `ddl_global_1`, `ddl_global_2`, `ddl_global_3`, `ddl_global_4` | `DISTRIBUTE BY HASH (dist_key)` |
| `dist_lock_targets`, `replication_targets`, `replication_conflict_targets` | `DISTRIBUTE BY HASH (dist_key)` |
| `cluster_skew_data` | `DISTRIBUTE BY HASH (skew_key)` |
| `dist_join_data`, `dist_small_hash`, `dist_txn_targets`, `vacuum_targets` | `DISTRIBUTE BY HASH (dist_key)` |

这共 33 个表。特别地，`fact_sales` 不是 `HASH(sale_date,customer_id)`，`orders` 不是 `HASH(customer_id)`，`order_items` 不是 `HASH(order_id)`；它们在分布式 DDL 中均为 `HASH(dist_key)`。所有 metadata 表也不是笼统地“按主键或复制”：`meta_dataset` 复制，`meta_runs`/`meta_journal` 按 `run_id`，`meta_batches` 按 `table_name`，`meta_plan_cache` 按 `signature`。

创建的 16 个索引为：

```text
accounts_customer_idx                 orders_customer_idx
order_items_order_idx                 fact_sales_product_idx
fact_sales_customer_idx               sort_data_sort_idx
plan_data_lookup_idx                  plan_stats_target_idx
plan_stats_ndistinct_idx              plan_stats_corr_idx
plan_index_unusable_idx               plan_index_drop_idx
plan_index_shape_good_idx             hardparse_targets_lookup_idx
replication_conflict_run_idx          vacuum_targets_group_idx
```

索引没有独立的 `DISTRIBUTE BY` 子句；它们建在上述表上。`init` 还会补齐 `plan_data` 的迁移列与迁移数据、在迁移后创建 plan-data 索引、`ANALYZE` 每个批量表，并验证对象契约与（集中式）物理大小。

## 4. 运行、查看与停止

以下是在已完成 `init` 的默认配置目录中可直接执行的最小运行周期：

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

`scenarios` 列出代码、类别、名称、风险和适用拓扑；运行前用 `doctor` 确认目标和场景。`-d` 是整个工作负载时长（ramp 加 hold），不是只计算 hold。真实运行会生成 run ID，在 `meta_runs` 中以 `preflight` 开始并记录阶段，结束时日志会输出该 ID；可用 `status --run-id RUN_ID` 精确查询，未指定时显示最近 50 条并报告 stale recovery 状态。

`run --dry-run` 只显示每个场景的 `preflight,prepare,ramp,hold,verify,stop` 生命周期，不执行工作负载；它仍要求 benchmark schema 已初始化。`stop` 与 `restore` 共用恢复协调器，`--run-id` 可限定一个运行，省略时针对所有可恢复运行。先用 `restore --dry-run` 检查计划动作。

新运行**不会**等待此前残留状态，也**不会**自动恢复此前残留状态。运行完成后的恢复也是显式、可选操作；在启动另一次运行或人工变更前，请先看 `status`，并在发现 stale run 或待恢复动作时执行 `restore`。

## 5. 恢复、清理与 schema 删除

先终止带标签的工作负载会话，再恢复未解决的 mutation journal；不带 `--data` 的 `cleanup` 不会删除基准数据。

### 保留 benchmark 数据的 cleanup

需要停止/恢复残留状态但保留 benchmark schema、表和数据时，执行：

```bash
./gsbench status
./gsbench cleanup --dry-run
./gsbench cleanup
```

`cleanup --dry-run` 只预览其 stop/restore 动作；`cleanup` 实际停止带标签会话并恢复未解决 journal，但没有 `--data`，因此保留 `data.schema` 和 benchmark 数据。之后可通过 `status`、只读 SQL 或新的已初始化运行继续使用数据。

### 删除 benchmark schema

若目标是删除 benchmark schema，使用且仅使用下列删除前安全序列：

```bash
./gsbench status
./gsbench restore --dry-run
./gsbench restore
```

接着执行第 6 节的只读 schema、表/索引、`meta_runs`、`meta_journal`、带标签会话和锁核验，确认 `data.schema` 的实际值就是允许删除的 schema。只有在该确认完成后，才执行**一次**以下命令：

```bash
./gsbench cleanup --data
```

> **⛔ 禁止执行 `cleanup --data --dry-run`。** 当前版本会让 stop/restore 以 dry-run 运行，但随后 `commandCleanup` 仍执行 `DROP SCHEMA "<data.schema>" CASCADE`。它不是预演、不是安全序列的一步；不要在任何仍需保留的数据上运行它。

`cleanup --data` 在恢复之后执行 `DROP SCHEMA "<data.schema>" CASCADE`，只删除配置的 benchmark schema 及其对象，**不删除数据库**。删除后日志会提示只能通过 `gsbench init` 恢复；下一次 `run` 前必须重新 `init`。本指南故意不提供、也绝不建议任何删除数据库的命令。

## 6. 只读 SQL 核验

下面命令均以 `psql` 变量提供可替换 schema；默认安全值是 `gsbench`。将连接字符串改成你的只读或受控管理连接。`RUN_ID` 仅用于筛选；不要用 shell 字符串拼接未验证的标识符。

```bash
psql "host=127.0.0.1 port=5432 dbname=postgres user=gaussdb" -v schema=gsbench <<'SQL'
SELECT nspname AS schema_name
FROM pg_catalog.pg_namespace
WHERE nspname = :'schema';
SQL
```

表和索引清单：

```bash
psql "host=127.0.0.1 port=5432 dbname=postgres user=gaussdb" -v schema=gsbench <<'SQL'
SELECT tablename
FROM pg_catalog.pg_tables
WHERE schemaname = :'schema'
ORDER BY tablename;

SELECT indexname, tablename, indexdef
FROM pg_catalog.pg_indexes
WHERE schemaname = :'schema'
ORDER BY tablename, indexname;
SQL
```

关系大小与目录行数估算（`reltuples` 是估算值，不是精确计数）：

```bash
psql "host=127.0.0.1 port=5432 dbname=postgres user=gaussdb" -v schema=gsbench <<'SQL'
SELECT c.relname,
       pg_size_pretty(pg_catalog.pg_relation_size(c.oid)) AS heap_size,
       pg_size_pretty(pg_catalog.pg_indexes_size(c.oid)) AS index_size,
       pg_size_pretty(pg_catalog.pg_total_relation_size(c.oid)) AS total_size,
       c.reltuples::bigint AS estimated_rows
FROM pg_catalog.pg_class AS c
JOIN pg_catalog.pg_namespace AS n ON n.oid = c.relnamespace
WHERE n.nspname = :'schema' AND c.relkind = 'r'
ORDER BY pg_catalog.pg_total_relation_size(c.oid) DESC, c.relname;
SQL
```

运行记录、恢复 journal 和增量初始化高水位：

```bash
psql "host=127.0.0.1 port=5432 dbname=postgres user=gaussdb" -v schema=gsbench <<'SQL'
SELECT run_id, scenarios, phase, status, owner_name, started_at, updated_at, detail
FROM :"schema".meta_runs
ORDER BY started_at DESC
LIMIT 50;

SELECT run_id, action_id, scenario_code, action_kind, state, last_error, updated_at
FROM :"schema".meta_journal
ORDER BY updated_at DESC, run_id, action_id
LIMIT 100;

SELECT table_name, high_water, target_rows, estimated_row_bytes, dataset_version, updated_at
FROM :"schema".meta_batches
ORDER BY table_name;
SQL
```

运行标签会话和等待锁。对普通未压缩 run ID，第二个查询可缩小到该 ID；长 run ID 可能被实现压缩，届时以 `gsbench/%` 查询和 `gsbench status --run-id`/`stop --run-id` 为准。

```bash
psql "host=127.0.0.1 port=5432 dbname=postgres user=gaussdb" -v schema=gsbench -v run_id=RUN_ID <<'SQL'
SELECT pid, sessionid, usename, application_name, state, wait_event_type, wait_event,
       backend_start, query_start, left(query, 300) AS query
FROM pg_catalog.pg_stat_activity
WHERE application_name LIKE 'gsbench/%' ESCAPE E'\\'
ORDER BY query_start NULLS LAST;

SELECT pid, sessionid, application_name, state, left(query, 300) AS query
FROM pg_catalog.pg_stat_activity
WHERE application_name LIKE ('gsbench/' || :'run_id' || '/%') ESCAPE E'\\'
ORDER BY query_start NULLS LAST;

SELECT a.pid, a.application_name, l.locktype, l.mode, l.granted,
       COALESCE(n.nspname || '.' || c.relname, l.relation::regclass::text) AS relation,
       a.wait_event_type, a.wait_event, left(a.query, 300) AS query
FROM pg_catalog.pg_locks AS l
JOIN pg_catalog.pg_stat_activity AS a ON a.pid = l.pid
LEFT JOIN pg_catalog.pg_class AS c ON c.oid = l.relation
LEFT JOIN pg_catalog.pg_namespace AS n ON n.oid = c.relnamespace
WHERE (n.nspname = :'schema' OR a.application_name LIKE 'gsbench/%' ESCAPE E'\\')
ORDER BY l.granted, a.query_start NULLS LAST;
SQL
```

在批准并执行 `cleanup --data` 后，验证 schema 已消失：

```bash
psql "host=127.0.0.1 port=5432 dbname=postgres user=gaussdb" -v schema=gsbench <<'SQL'
SELECT NOT EXISTS (
  SELECT 1 FROM pg_catalog.pg_namespace WHERE nspname = :'schema'
) AS schema_deleted;
SQL
```

## 7. 常见问题

| 现象 | 原因与处理 |
| --- | --- |
| `benchmark schema is not initialized; run gsbench init first` | `run`、`status` 和 `cleanup`（`restore`/`stop` 除外）需要 `meta_runs` 存在。执行 `init --dry-run` 后再执行真实 `init`。 |
| 容量 provider 不可用 | 本地端点检查服务器 `data_directory`；远程集中式需要有限 tablespace 配额；分布式真实初始化当前缺少 provider 接线。不要绕过；修复目标端容量事实或改为受支持的集中式配置。 |
| 容量被拒绝或批次中断 | 保留空间不足或刷新检查发现空间跌破 reserve。释放空间/降低目标后重跑 `init`；它从 `meta_batches` 高水位继续，不会缩小已有数据。 |
| 以为 `profile_cap_gb` 会限制 `--size` | 当前不是这样。配置审计中将它设为期望值，但用外部审批和已验证容量控制实际风险。 |
| `init --dry-run` 显示容量 unavailable | dry-run 可以生成计划，但不能证明真实可写入。真实 `init` 仍要求 provider 可用。 |
| 有 stale recovery run 或 tagged session | 先 `status`，然后 `restore --dry-run`、`restore`；必要时 `stop --run-id RUN_ID`。新 run 不会自动为你恢复旧状态。 |
| 想预演数据删除 | **禁止运行** `cleanup --data --dry-run`：它仍会删除 schema。先执行 `status`、`restore --dry-run`、`restore`，完成第 6 节只读核验并明确确认 `data.schema`，取得批准后仅运行一次 `cleanup --data`。 |
| schema 已删除 | 这是 `cleanup --data` 的预期结果。它不删除数据库；重新执行 `init` 后才能 `run`。 |
