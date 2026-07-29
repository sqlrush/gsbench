# gsbench

面向 openGauss/GaussDB 的轻量故障与压力场景模拟工具。

> **支持状态：**当前轻量发布目录覆盖 90 个已编目的场景：65 个已注册可运行，25 个仅编目、刻意延后；它不是完整故障注入平台。

> **安全警告：**仅在非生产实例或经批准的压测窗口执行。所有数据集操作仅作用于配置的 `data.schema`，不删除数据库；删除 schema 前必须完成恢复和只读核验。尤其禁止执行 `cleanup --data --dry-run`。

## 目录

- [第一部分：环境初始化、恢复、清理与删除](#第一部分环境初始化恢复清理与删除)
- [第二部分：90 个故障场景完整参考](#第二部分90-个故障场景完整参考)

## 独立分册（完整正文亦嵌入下方）

- [环境生命周期操作指南](docs/environment-lifecycle.md)
- [90 个故障场景参考](docs/scenario-reference.md)

# 第一部分：环境初始化、恢复、清理与删除

## gsbench 环境生命周期操作指南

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

# 第二部分：90 个故障场景完整参考

## gsbench 场景参考

本页是当前 `gsbench scenarios` 目录与运行时工厂注册的操作参考。`<S>` 表示经
标识符校验的 benchmark schema，`<RUN>` 表示当前运行 ID；所有 SQL 仅作用于
`<S>` 的受控对象。不要把本文中的占位符替换为业务对象或任意命令。

## 阅读方式与状态

- **已实现**：当前运行时已有工厂注册（共 65 项），但仍须通过下列适用范围、能力
  探测和风险许可。
- **暂未实现**：目录已公开故障语义，但当前没有工厂；CLI 不会把它当作可运行负载。
- **依拓扑判定**：适用范围栏中的限定。环境不符合时应得到明确的不适用/能力缺失
  结果，不得用另一种负载冒充成功。

风险 A 通常只使用 benchmark 对象、普通 SQL 或会话参数；B 是管理动作，需
`[safety] allow_admin_mutation=true`；C 是基础设施故障，另需
`allow_infrastructure_fault=true`、已配置 provider 和 `--allow-risk C`。已实现的 B/C
动作均须先完成恢复演练、落盘 journal，并保留控制连接或带外恢复通道。402 的目录风险
仍为 A，但其 `enable_with_restart` 分支会修改实例参数并重启，必须按该条目的额外许可
处理。暂未实现的 B/C 场景没有可运行 factory、provider 或 journal 路径，禁止按本文手工
执行任何系统级故障注入；当前仅可用 `gsbench status [--run-id <RUN>]` 查看状态。

## 完整目录（90 项）

| 编号 | 类别 | 正式名称 | 中文故障说明 | 状态 | 风险 | 适用范围 | 制造方式 | 观测重点 | 恢复 |
|---|---|---|---|---|---|---|---|---|---|
| 101 | CPU | `tp_cpu` | 高并发短事务使交易响应变慢 | 已实现 | A | 全部拓扑 | 点查、更新、插入和提交 | CPU、TPS、TP 延迟、活跃会话 | 停新事务、取消 SQL、回滚未提交事务 |
| 102 | CPU | `ap_cpu` | 分析查询占满 CPU | 已实现 | A | 全部；分布式须多 DN 计划 | 扫描、Hash Join、聚合和排序 | CPU、扫描/聚合耗时、AP 延迟 | 取消查询、关闭 tagged 会话 |
| 103 | CPU | `mixed_cpu` | TP 与 AP 争抢 CPU | 已实现 | A | 全部拓扑 | 101/102 按 80/20 并行 | 总 CPU、两类延迟和吞吐 | 同时停止两组、回滚 TP |
| 201 | 内存 | `memory_workmem_sort` | 并发大排序占用执行内存 | 已实现 | A | 全部；按节点采样 | `work_mem` 大排序 | Sort、动态内存、是否未落盘 | `RESET work_mem`、关闭会话 |
| 202 | 内存 | `memory_workmem_hash` | Hash 运算造成内存压力 | 已实现 | A | 全部；按节点采样 | 高 `work_mem` Hash Join/Aggregate | Hash 算子、动态内存 | 取消、RESET、关闭会话 |
| 203 | 内存 | `memory_sharedbuffer_churn` | 工作集挤出共享缓存 | 已实现 | A | 全部拓扑 | 变化范围反复扫描 | hit rate、物理读、I/O 等待 | 停止扫描，缓存自然回稳 |
| 204 | 内存 | `memory_plancache_growth` | 唯一计划使缓存增长 | 已实现 | A | 全部；GPC 依能力判定 | 长连接唯一 PREPARE | 缓存条目、CachedPlanSource、GPC 占用 | `DEALLOCATE ALL`、关闭会话 |
| 205 | 内存 | `memory_session_context_growth` | cursor/Portal 使会话内存驻留 | 已实现 | A | 全部；会话内存视图依能力判定 | 长事务打开游标 | 目标会话 memory context | `CLOSE ALL; ROLLBACK`、关闭会话 |
| 206 | 内存 | `memory_global_cache_pressure` | 目录/全局缓存受大量对象挤压 | 暂未实现 | A | 全部；缓存视图依能力判定 | 分批建表、索引并访问目录 | syscache/元数据内存 | 按 journal 逆序删除本 run 对象 |
| 207 | 内存 | `memory_total_pressure` | 多类消费者叠加的固定组合负载 | 已实现 | A | 全部拓扑 | 固定四个受限 worker 组合 201/202/204/205 | 四种机制、操作数和错误 | 先关 cursor，再 deallocate/reset/断连 |
| 208 | 内存 | `memory_retention` | 停止 SQL 后会话内存仍驻留 | 已实现 | A | 全部；会话内存视图依能力判定 | 204/205 后保持连接观察 | session context 释放而非 RSS 瞬降 | close/deallocate/rollback/断连 |
| 209 | 内存 | `memory_oom_guarded` | 受控逼近数据库内存保护线 | 暂未实现 | B | 未来须专用测试环境、保护控制器和 journal | 当前不可运行；禁止手工 ramp | 无当前运行观测 | 仅 `gsbench status`；无当前 restore 动作 |
| 301 | I/O 与网络 | `io_sequential_read` | 大范围读取使存储读压力上升 | 已实现 | A | 全部拓扑 | 变化范围顺序扫描 | blks_read、读吞吐、I/O wait | 取消扫描、关闭会话 |
| 302 | I/O 与网络 | `io_random_read` | 随机点查提升随机读延迟 | 已实现 | A | 全部拓扑 | 大缓存集合外的主键点查 | IOPS、buffer miss、读延迟 | 停止点查 |
| 303 | I/O 与网络 | `io_wal_write` | 高频提交使 WAL 成为瓶颈 | 已实现 | A | 全部拓扑 | 小事务更新并提交 | WAL LSN/吞吐、提交等待、TPS | 停新事务、回滚未提交 |
| 304 | I/O 与网络 | `io_temp_spill` | 低内存排序/Hash 落盘 | 已实现 | A | 全部拓扑 | `work_mem='64kB'` 聚合排序 | 临时文件/字节、disk spill | 取消 SQL、RESET、关闭连接 |
| 305 | I/O 与网络 | `io_checkpoint_flush` | checkpoint 集中刷脏页造成抖动 | 暂未实现 | B | 全部；CHECKPOINT 权限依能力判定 | 更新脏页后 CHECKPOINT | checkpoint、写延迟、前台抖动 | 停止更新并等待 checkpoint |
| 321 | I/O 与网络 | `network_client_egress` | 大结果集增加客户端出口压力 | 已实现 | A | 全部拓扑 | 客户端完整读取 payload 结果 | 接收字节、发送吞吐、网络等待 | 取消查询、关闭连接 |
| 322 | I/O 与网络 | `network_client_ingress` | 客户端上传 payload 增加入口压力 | 已实现 | A | 全部拓扑 | PBE 参数化 INSERT | 发送字节、接收吞吐、提交率 | 删除当前 run 的 ingress 行 |
| 331 | I/O 与网络 | `network_cn_dn_stream` | CN/DN 汇聚流拥塞 | 已实现 | A | 分布式 GaussDB（依拓扑判定） | 聚合并要求 GATHER stream | EXPLAIN、stream 字节、节点网络 | 取消 CN 查询、等待 DN 子查询退出 |
| 332 | I/O 与网络 | `network_distributed_shuffle` | 非共置关联触发跨 DN 重分布 | 已实现 | A | 分布式 GaussDB（依拓扑判定） | hint 强制 REDISTRIBUTE | EXPLAIN、redistribute 字节/耗时 | 取消查询 |
| 333 | I/O 与网络 | `network_distributed_broadcast` | 小表广播增加接收端压力 | 已实现 | A | 分布式 GaussDB（依拓扑判定） | hint 强制 BROADCAST | EXPLAIN、broadcast 字节/耗时 | 取消查询 |
| 341 | I/O 与网络 | `network_latency_injection` | 精确链路延迟升高 | 暂未实现 | C | 未来须专用环境、provider、带外恢复和 journal | 当前不可运行；禁止手工故障注入 | 无当前运行观测 | 仅 `gsbench status`；无当前 restore 动作 |
| 342 | I/O 与网络 | `network_packet_loss` | 精确链路丢包造成重传/超时 | 暂未实现 | C | 未来须专用环境、provider、带外恢复和 journal | 当前不可运行；禁止手工故障注入 | 无当前运行观测 | 仅 `gsbench status`；无当前 restore 动作 |
| 343 | I/O 与网络 | `network_partition` | 指定节点链路被隔离 | 暂未实现 | C | 未来须专用环境、provider、带外恢复和 journal | 当前不可运行；禁止手工故障注入 | 无当前运行观测 | 仅 `gsbench status`；无当前 restore 动作 |
| 401 | 连接与线程 | `connection_pool` | 会话占满连接池 | 已实现 | A | 全部拓扑 | idle、idle-in-tx、active tagged 会话 | 会话数、上限、拒绝数、控制连接 | 取消 active、回滚并关闭全部会话 |
| 402 | 连接与线程 | `thread_pool` | 活跃会话超过工作线程 | 已实现 | A | thread pool/管理员许可依能力判定 | `pg_sleep(1)`；可选实例参数启用并重启 | worker 利用率或 fallback 操作数 | 停 SQL；实例变更由 journal 逆向 |
| 403 | 连接与线程 | `connection_churn` | 短连接提高认证和管理开销 | 已实现 | A | 全部拓扑 | 连接—认证—`SELECT 1`—关闭 | 新建连接率、认证延迟、错误 | 停新建并关闭现存连接 |
| 404 | 连接与线程 | `threadpool_queue` | 工作线程不足导致队列等待 | 已实现 | A | thread pool 可用（依能力判定） | 过量 session 执行有界 SQL | 队列、busy/total、tagged waiter | 取消 active、排空队列、断连 |
| 405 | 连接与线程 | `pooler_cn_dn_pressure` | 多 CN 争抢 DN pooler | 暂未实现 | A | 分布式 GaussDB + pooler views | 多 CN 覆盖多 DN 的查询 | `wait pooler get conn` 等指标 | 取消 CN 查询、关闭 tagged 会话 |
| 501 | 锁与并发 | `lock_row_chain` | 行锁等待链逐级传播 | 已实现 | A | 全部；分布式需全局锁证据 | 多事务反向依赖行 | blocker/waiter 图、链深、等待 | 从叶到根取消并回滚 |
| 502 | 锁与并发 | `lock_table_exclusive` | AX 表锁阻塞普通读 | 已实现 | A | 全部拓扑 | AX holder 对 AS waiter | `granted=false`、mode、对象 | 先取消 waiter，再回滚 holder |
| 503 | 锁与并发 | `lock_ddl_wait` | DML 持锁使 DDL 等待 | 已实现 | A | 全部拓扑 | 未提交 UPDATE 后 ALTER TABLE | DDL 全局/本地等待证据 | 取消 DDL；若已完成则删 run 列 |
| 504 | 锁与并发 | `lock_deadlock` | 两事务形成死锁环 | 已实现 | A | 全部拓扑 | 反向更新两行 | deadlock SQLSTATE + 等待环 | 两事务 ROLLBACK、断连 |
| 505 | 锁与并发 | `lock_ddl_blocks_dml` | 未提交 DDL 阻塞 DML | 已实现 | A | 全部拓扑 | 未提交 ALTER 后 UPDATE | DML 等待 AX | 取消/回滚 DML，再回滚 DDL |
| 506 | 锁与并发 | `lock_select_blocks_ddl` | 长 SELECT 事务阻塞 DDL | 已实现 | A | 全部拓扑 | BEGIN SELECT 后 ALTER | DDL 等待 AS | 取消 DDL，回滚双方，必要时删列 |
| 507 | 锁与并发 | `lock_vacuum_blocks_ddl` | VACUUM 与 DDL 争锁 | 暂未实现 | A | 全部；需可靠 VACUUM holder | 运行 VACUUM 后发起 DDL | VACUUM 仍持锁且 DDL 等待 | 取消 DDL，等待/取消 VACUUM |
| 508 | 锁与并发 | `lock_ddl_blocks_vacuum` | AX DDL 锁阻塞 VACUUM | 已实现 | A | 全部拓扑 | AX holder 后 VACUUM | VACUUM relation-lock waiter | 取消 VACUUM，再回滚 holder |
| 509 | 锁与并发 | `lock_createindex_blocks_dml` | 普通建索引阻塞 DML | 已实现 | A | 全部拓扑 | CREATE INDEX 与 UPDATE | DML 等待 Share | 取消 DML，清理 run 索引 |
| 510 | 锁与并发 | `lock_dml_blocks_createindex` | DML 阻塞建索引 | 已实现 | A | 全部拓扑 | 未提交 UPDATE 后 CREATE INDEX | 索引创建等待 DML | 取消建索引，回滚 DML，清理索引 |
| 511 | 锁与并发 | `lock_distributed_ddl_global` | 多 CN DDL 竞争全局锁 | 暂未实现 | A | 分布式 + global lock views | 多 CN CREATE INDEX | LockMgrLock、全局 blocker/waiter | 删除 journal 中已建 run 索引 |
| 512 | 锁与并发 | `lock_distributed_txn_chain` | 跨分片事务形成全局等待链 | 暂未实现 | A | 分布式 + global lock views | 两分片 UPDATE 链 | 合并 CN/DN 等待关系 | 从叶取消，回滚全部事务 |
| 520 | 锁与并发 | `lockmode_accessshare_accessexclusive` | AS 阻塞 AX | 已实现 | A | 全部拓扑 | AS holder、AX waiter | waiter 未授予且 mode/对象匹配 | 取消 waiter，回滚 waiter/holder |
| 521 | 锁与并发 | `lockmode_rowshare_exclusive` | RS 阻塞 X | 已实现 | A | 全部拓扑 | RS holder、X waiter | waiter 未授予且 mode/对象匹配 | 取消 waiter，回滚 waiter/holder |
| 522 | 锁与并发 | `lockmode_rowshare_accessexclusive` | RS 阻塞 AX | 已实现 | A | 全部拓扑 | RS holder、AX waiter | waiter 未授予且 mode/对象匹配 | 取消 waiter，回滚 waiter/holder |
| 523 | 锁与并发 | `lockmode_rowexclusive_share` | RX 阻塞 S | 已实现 | A | 全部拓扑 | RX holder、S waiter | waiter 未授予且 mode/对象匹配 | 取消 waiter，回滚 waiter/holder |
| 524 | 锁与并发 | `lockmode_rowexclusive_sharerowexclusive` | RX 阻塞 SRX | 已实现 | A | 全部拓扑 | RX holder、SRX waiter | waiter 未授予且 mode/对象匹配 | 取消 waiter，回滚 waiter/holder |
| 525 | 锁与并发 | `lockmode_rowexclusive_exclusive` | RX 阻塞 X | 已实现 | A | 全部拓扑 | RX holder、X waiter | waiter 未授予且 mode/对象匹配 | 取消 waiter，回滚 waiter/holder |
| 526 | 锁与并发 | `lockmode_rowexclusive_accessexclusive` | RX 阻塞 AX | 已实现 | A | 全部拓扑 | RX holder、AX waiter | waiter 未授予且 mode/对象匹配 | 取消 waiter，回滚 waiter/holder |
| 527 | 锁与并发 | `lockmode_shareupdateexclusive_self` | SUE 阻塞 SUE | 已实现 | A | 全部拓扑 | SUE holder、SUE waiter | waiter 未授予且 mode/对象匹配 | 取消 waiter，回滚 waiter/holder |
| 528 | 锁与并发 | `lockmode_shareupdateexclusive_share` | SUE 阻塞 S | 已实现 | A | 全部拓扑 | SUE holder、S waiter | waiter 未授予且 mode/对象匹配 | 取消 waiter，回滚 waiter/holder |
| 529 | 锁与并发 | `lockmode_shareupdateexclusive_sharerowexclusive` | SUE 阻塞 SRX | 已实现 | A | 全部拓扑 | SUE holder、SRX waiter | waiter 未授予且 mode/对象匹配 | 取消 waiter，回滚 waiter/holder |
| 530 | 锁与并发 | `lockmode_shareupdateexclusive_exclusive` | SUE 阻塞 X | 已实现 | A | 全部拓扑 | SUE holder、X waiter | waiter 未授予且 mode/对象匹配 | 取消 waiter，回滚 waiter/holder |
| 531 | 锁与并发 | `lockmode_shareupdateexclusive_accessexclusive` | SUE 阻塞 AX | 已实现 | A | 全部拓扑 | SUE holder、AX waiter | waiter 未授予且 mode/对象匹配 | 取消 waiter，回滚 waiter/holder |
| 532 | 锁与并发 | `lockmode_share_sharerowexclusive` | S 阻塞 SRX | 已实现 | A | 全部拓扑 | S holder、SRX waiter | waiter 未授予且 mode/对象匹配 | 取消 waiter，回滚 waiter/holder |
| 533 | 锁与并发 | `lockmode_share_exclusive` | S 阻塞 X | 已实现 | A | 全部拓扑 | S holder、X waiter | waiter 未授予且 mode/对象匹配 | 取消 waiter，回滚 waiter/holder |
| 534 | 锁与并发 | `lockmode_share_accessexclusive` | S 阻塞 AX | 已实现 | A | 全部拓扑 | S holder、AX waiter | waiter 未授予且 mode/对象匹配 | 取消 waiter，回滚 waiter/holder |
| 535 | 锁与并发 | `lockmode_sharerowexclusive_self` | SRX 阻塞 SRX | 已实现 | A | 全部拓扑 | SRX holder、SRX waiter | waiter 未授予且 mode/对象匹配 | 取消 waiter，回滚 waiter/holder |
| 536 | 锁与并发 | `lockmode_sharerowexclusive_exclusive` | SRX 阻塞 X | 已实现 | A | 全部拓扑 | SRX holder、X waiter | waiter 未授予且 mode/对象匹配 | 取消 waiter，回滚 waiter/holder |
| 537 | 锁与并发 | `lockmode_sharerowexclusive_accessexclusive` | SRX 阻塞 AX | 已实现 | A | 全部拓扑 | SRX holder、AX waiter | waiter 未授予且 mode/对象匹配 | 取消 waiter，回滚 waiter/holder |
| 538 | 锁与并发 | `lockmode_exclusive_self` | X 阻塞 X | 已实现 | A | 全部拓扑 | X holder、X waiter | waiter 未授予且 mode/对象匹配 | 取消 waiter，回滚 waiter/holder |
| 539 | 锁与并发 | `lockmode_exclusive_accessexclusive` | X 阻塞 AX | 已实现 | A | 全部拓扑 | X holder、AX waiter | waiter 未授予且 mode/对象匹配 | 取消 waiter，回滚 waiter/holder |
| 540 | 锁与并发 | `lockmode_accessexclusive_self` | AX 阻塞 AX | 已实现 | A | 全部拓扑 | AX holder、AX waiter | waiter 未授予且 mode/对象匹配 | 取消 waiter，回滚 waiter/holder |
| 601 | 执行计划 | `planchange_stats_target` | 低统计目标导致估算/计划跳变 | 已实现 | A | 全部；方言能力依判定 | 降 stats target 后 ANALYZE | plan identity、耗时、结果 fingerprint | 固定恢复 `STATISTICS -1` 并 ANALYZE |
| 602 | 执行计划 | `planchange_index_unusable` | 索引不可用导致路径退化 | 已实现 | A | 支持 UNUSABLE/REBUILD 的环境 | ALTER INDEX UNUSABLE | 目标索引消失、计划/耗时变化 | REBUILD 并验证正常状态 |
| 603 | 执行计划 | `planchange_stats_ndistinct` | 唯一值估算失真导致跳变 | 已实现 | A | 全部；统计选项依能力判定 | 设 target 和 `n_distinct=1` | 估算/计划、耗时、同结果集 | RESET 选项、固定 `STATISTICS -1`、ANALYZE |
| 604 | 执行计划 | `planchange_stats_extended` | 缺失扩展统计导致选择率误判 | 已实现 | A | 扩展统计方言依能力判定 | DELETE STATISTICS 后 ANALYZE | 联接计划、估算、耗时 | ADD STATISTICS 后 ANALYZE |
| 605 | 执行计划 | `planchange_index_drop` | 删除基准索引使访问路径跳变 | 已实现 | A | 全部拓扑 | DROP 受信基准索引 | plan identity、slowdown、同结果 | 从基准定义 CREATE INDEX |
| 606 | 执行计划 | `planchange_index_shape` | 复合索引列序变差 | 已实现 | A | 全部拓扑 | 删除 good，创建 bad 列序 | plan/路径、slowdown、同结果 | 删除 bad，重建 good |
| 621 | 执行计划 | `hardparse_literal_flood` | 唯一字面量 SQL 增加硬解析 | 已实现 | A | hard-parse counters 可用 | simple query 唯一常量 | hard/soft parse、plan time、调用数 | 停 SQL、关闭会话 |
| 622 | 执行计划 | `hardparse_unprepared` | 不预编译导致重复硬解析 | 已实现 | A | hard-parse counters 可用 | 重复 simple query | 计数相对 PREPARE 对照增长 | 停 SQL、关闭连接 |
| 623 | 执行计划 | `hardparse_force_custom` | custom plan 增加优化开销 | 已实现 | A | hard-parse counters 可用 | force_custom + PREPARE/EXECUTE | hard parse、plan time | DEALLOCATE、RESET 参数 |
| 624 | 执行计划 | `hardparse_session_churn` | 短会话无法复用计划 | 已实现 | A | hard-parse counters 可用 | 重连 PREPARE/EXECUTE | hard parse、连接率、plan time | 停建连、关闭会话 |
| 625 | 执行计划 | `hardparse_ddl_invalidation` | DDL 反复使缓存计划失效 | 已实现 | A | hard-parse counters 可用 | PREPARE + 索引 DDL 循环 | invalidation 后 parse/plan 增长 | 清理 run 索引、DEALLOCATE |
| 626 | 执行计划 | `hardparse_gpc_bypass` | 绕过 GPC 降低跨会话复用 | 暂未实现 | A | GPC + counters 可用 | `no_gpc` PREPARE/EXECUTE | GPC 未命中且硬解析增加 | DEALLOCATE；不改全局 GPC |
| 701 | 主备与集群 | `replication_wal_pressure` | WAL 生成快于接收/回放 | 暂未实现 | A | 主备或 DN shard 主备 | 高频 UPDATE/COMMIT | WAL 率、lag、replay 追赶 | 停写并等待 lag 收敛 |
| 702 | 主备与集群 | `replication_sync_commit_block` | 同步提交等待备库确认 | 暂未实现 | A | 有同步备库 | `remote_apply` 高频提交 | commit 延迟、同步等待、LSN 差 | RESET 参数、停写、等待追平 |
| 703 | 主备与集群 | `replication_replay_delay` | 备库回放延迟扩大 | 暂未实现 | B | 可管理 standby（依拓扑判定） | set `recovery_min_apply_delay` 或短暂停回放 | replay lag、可见性差 | 还原 GUC/恢复回放、reload |
| 704 | 主备与集群 | `replication_standby_read_conflict` | 备库长读与清理冲突 | 暂未实现 | A | 主备环境 | standby 快照 + primary DELETE/VACUUM | conflict/cancel、replay 等待 | 取消 standby、回滚、等追平 |
| 705 | 主备与集群 | `replication_network_delay` | 复制链路延迟降低追赶速度 | 暂未实现 | C | 未来须 provider、主备链路、带外恢复和 journal | 当前不可运行；禁止手工故障注入 | 无当前运行观测 | 仅 `gsbench status`；无当前 restore 动作 |
| 706 | 主备与集群 | `replication_network_partition` | 复制链路中断造成备库失联 | 暂未实现 | C | 未来须 provider、主备链路、带外恢复和 journal | 当前不可运行；禁止手工故障注入 | 无当前运行观测 | 仅 `gsbench status`；无当前 restore 动作 |
| 721 | 主备与集群 | `cluster_data_skew` | 数据集中到少数分片 | 暂未实现 | A | 分布式 GaussDB（依拓扑判定） | 95% 写同一 HASH key | DN tuple/耗时/网络 max:min | TRUNCATE 临时 skew 表 |
| 722 | 主备与集群 | `cluster_cn_hotspot` | 客户端集中到一个 CN | 暂未实现 | A | 分布式 GaussDB（依拓扑判定） | 所有 DSN 固定目标 CN | CN tagged 会话、CPU/队列对比 | 停连接、关闭该 CN tagged 会话 |
| 723 | 主备与集群 | `cluster_dn_hotspot` | 请求集中到一个 DN | 暂未实现 | A | 分布式 GaussDB（依拓扑判定） | 同 DN 分布键的读写 | DN CPU/I/O/wait 对比 | 停 SQL、回滚未提交事务 |
| 724 | 主备与集群 | `cluster_cross_shard_txn` | 跨分片事务增加协调开销 | 暂未实现 | A | 分布式 GaussDB（依拓扑判定） | 两 shard UPDATE/COMMIT | 跨节点事务、延迟、DN 数 | 停新事务、回滚未提交 |
| 725 | 主备与集群 | `cluster_gtm_pressure` | 短跨分片事务挤压 GTM | 暂未实现 | A | 分布式 + GTM | 高频极短跨分片事务 | GTM/XID/snapshot 指标 | 停 worker、回滚 in-doubt 事务 |
| 726 | 主备与集群 | `cluster_partial_node_slow` | 单 CN/DN 变慢拖慢全局查询 | 暂未实现 | C | 未来须分布式、provider、带外恢复和 journal | 当前不可运行；禁止手工故障注入 | 无当前运行观测 | 仅 `gsbench status`；无当前 restore 动作 |
| 727 | 主备与集群 | `cluster_node_failure` | 节点故障验证接管/恢复 | 暂未实现 | C | 未来须演练集群、健康副本、provider 和 journal | 当前不可运行；禁止手工故障注入 | 无当前运行观测 | 仅 `gsbench status`；无当前 restore 动作 |
| 728 | 主备与集群 | `cluster_switchover` | 计划内主备切换 | 暂未实现 | C | 未来须同步健康主备、provider 和 journal | 当前不可运行；禁止手工故障注入 | 无当前运行观测 | 仅 `gsbench status`；无当前 restore 动作 |
| 801 | 维护 | `vacuum_pressure` | 清理垃圾元组影响前台业务 | 已实现 | A；FULL 为 B | 全部拓扑 | journal 记录的全表 UPDATE 后 VACUUM | maintenance activity、前台吞吐/延迟 | journal 逆向 UPDATE；必要时有界 VACUUM ANALYZE |

## CPU（101–103）

**共同前置 →** 已初始化 `accounts`、`orders`、`fact_sales` 和 `dim_product`；保留
控制连接。分布式 102 先 `EXPLAIN` 确认计划覆盖多个 DN。**共同停止/恢复 →** 停止
ramp，取消 tagged SQL；TP 的未提交事务回滚，已提交 benchmark 余额变化不反向回放。

- **101**：短事务 `BEGIN; SELECT balance FROM <S>.accounts WHERE id=$1; UPDATE <S>.accounts SET balance=balance+$2,updated_at=current_timestamp WHERE id=$1; COMMIT;` → `accounts/orders` → CPU、TPS、活跃 TP 会话和延迟进入目标区间。
- **102**：`fact_sales` 与 `dim_product` 的大表扫描、Hash Join、`GROUP BY`、排序 → AP CPU/延迟上升；停止时只取消查询和关闭会话。
- **103**：101/102 worker 按默认 TP/AP 80/20，共享 CPU 反馈控制器 → 两类业务互相干扰；按共同恢复顺序同时停止。

## 内存（201–209）

**共同前置 →** 使用内存视图（集中式/openGauss 优先 `pv_total_memory_detail()`、
`gs_session_memory_detail`；分布式优先 `DBE_PERF.GLOBAL_MEMORY_NODE_DETAIL`）采样
进程、动态、共享和会话内存。**共同停止 →** 停止新 SQL 并取消运行 SQL；会话参数仅在
连接生命周期内有效。**共同恢复 →** 关闭 tagged 会话并验证 session memory 消失或
回落，不能把 RSS 未立即归还操作系统误报为恢复失败。

- **201**：`SET work_mem='128MB'; SELECT id,group_id,sort_key,payload FROM <S>.sort_data WHERE id BETWEEN $1 AND $2 ORDER BY payload,sort_key DESC,id;` → `sort_data` → Sort/执行内存增长，目标为内存排序时还须证明未完全落盘 → `RESET work_mem`。
- **202**：高 `work_mem` 的 `sort_data` 自关联 Hash Join/Hash Aggregate → Hash 算子和动态内存连续增长 → 取消、`RESET work_mem`、断连。
- **203**：变化的 `SELECT sum(amount),count(payload) FROM <S>.fact_sales WHERE id BETWEEN $1 AND $2` → 工作集大于 shared buffer，hit rate 降、物理读/I/O wait 升 → 停扫描；不得修改 `shared_buffers`、清缓存或重启。
- **204**：每个 worker 使用自己的 slot 名称 `gsbench_pc_<RUN>_<WORKER>_<SLOT>`，执行双参数 `PREPARE ...(bigint,bigint) AS SELECT sum(amount) FROM <S>.fact_sales WHERE customer_id=$1 AND id>=$2`。每 worker 只保留 512 个 slot；超过后先 `DEALLOCATE` 该 slot 再重建 → plan cache/GPC 条目增长 → `DEALLOCATE ALL` 后断连，不清全局其他会话缓存。
- **205**：`BEGIN; DECLARE gsbench_cur_<N> NO SCROLL CURSOR FOR SELECT id,payload FROM <S>.fact_sales WHERE mod(id,97)=<N>; FETCH 1 FROM gsbench_cur_<N>;` → 目标 session context 增长 → `CLOSE ALL; ROLLBACK` 后断连。
- **206（暂未实现）**：前置为可观测 catalog/global cache；计划在 `<S>` 分批 `CREATE TABLE gcache_<RUN>_<N>`、`CREATE INDEX` 并查 `pg_class/pg_attribute` → 元数据缓存增长 → journal 逆序 `DROP TABLE <S>.gcache_<RUN>_<N> CASCADE`，仅匹配本 run。
- **207**：当前实现只组合 201/202/204/205 四个子 workload，并把总 worker 数固定为四个受限 worker；控制器不采样物理内存，不能用于“受控逼近保护阈值”的承诺 → 验证四种机制、操作数与执行错误 → 先关闭 cursor/事务，再 `DEALLOCATE ALL`、`RESET work_mem`、断连。
- **208**：先运行 204/205，停止新 SQL 但保持连接观察窗口 → session memory 持续驻留；这不证明内核泄漏 → `CLOSE ALL; DEALLOCATE ALL; ROLLBACK`、断连，以 memory context 释放为恢复证据。
- **209（暂未实现，B）**：目录语义是专用实例中受控逼近数据库内存保护线；当前没有保护控制器或 journal，因此不可运行，禁止手工 ramp。未来实现必须把数据库拒绝分配或可验证保护阈值作为证据，绝不以 OS OOM Killer 为目标，并在控制连接可用时由 journal 化的取消/断连路径恢复；当前仅可查 status。

## I/O 与网络（301–343）

**共同前置 →** `fact_sales`、`accounts`、`network_ingress` 已建立；分布式 stream 场景先
验证 EXPLAIN。341–343 当前没有 factory，因此不是操作入口。**共同停止/恢复 →** SQL 场景
取消 tagged SQL/关闭连接；对当前未实现的网络故障只能用 `gsbench status [--run-id <RUN>]`
查看，不存在可供手工调用的恢复步骤。未来只有 factory、provider、journal 与 restore 均完成
后，才应通过 gsbench 的 dry-run、状态检查、运行和恢复路径启用。

- **301**：`SELECT CAST(sum(amount) AS VARCHAR(128)),CAST(avg(quantity) AS VARCHAR(128)),CAST(count(payload) AS VARCHAR(128)) FROM <S>.fact_sales WHERE id BETWEEN $1 AND $2` → 顺序读、`blks_read`、读吞吐/I/O wait 增长 → 取消扫描。
- **302**：`SELECT balance,payload FROM <S>.accounts WHERE id=$1`，key 集合大于有效缓存 → 随机 IOPS、buffer miss、读延迟增长 → 停止点查。
- **303**：`BEGIN; UPDATE <S>.accounts SET balance=balance+0.01,updated_at=current_timestamp WHERE id=$1; COMMIT;` → WAL LSN/吞吐、提交等待和 TPS → 停新事务，回滚未提交事务。
- **304**：`SET work_mem='64kB'; SELECT customer_id,CAST(sum(amount) AS VARCHAR(128)) FROM <S>.fact_sales GROUP BY customer_id ORDER BY sum(amount) DESC;` → 临时文件/字节或 disk spill → 取消、`RESET work_mem`、关闭连接。
- **305（暂未实现，B）**：更新 `<S>.vacuum_targets` 制造脏页后 `CHECKPOINT`；无权限只能观察自然 checkpoint，不能报告已强制执行 → checkpoint 与写延迟/前台抖动 → 停更新、等 checkpoint 结束；不改长期参数。
- **321**：客户端完整读取 `SELECT ... payload FROM <S>.fact_sales WHERE id BETWEEN $1 AND $2` → 实际接收字节、发送吞吐、网络等待 → 取消并断连；`count(*)` 不构成该场景。
- **322**：PBE 发送 `INSERT INTO <S>.network_ingress(run_id,dist_key,seq,payload) VALUES($1,$2,$3,$4)` → 客户端发送字节、接收吞吐、提交率 → 分批 `DELETE FROM <S>.network_ingress WHERE run_id='<RUN>'`。
- **331**：仅分布式；CN 执行 `SELECT store_id,sum(amount),count(*) FROM <S>.fact_sales GROUP BY store_id`，先证明 `Streaming(type: GATHER)` → stream 字节、节点网络 → 取消 CN 查询并等 DN 子查询退出。
- **332**：仅分布式；`SELECT /*+ redistribute(f d) */ ... FROM <S>.fact_sales f JOIN <S>.dist_join_data d ON f.customer_id=d.join_key GROUP BY f.store_id`，必须先有 `Streaming(type: REDISTRIBUTE)` → redistribute 字节/时间、DN 网络 → 取消查询。
- **333**：仅分布式，`dist_small_hash` 必须是 HASH 而非 REPLICATION 表；`SELECT /*+ broadcast(d) */ ...` 必须有 `Streaming(type: BROADCAST)` → broadcast 字节/时间 → 取消查询。
- **341（暂未实现，C）**：目录语义是精确 peer/port 的延迟故障；当前不可运行，禁止手工注入或手工撤销。未来成功证据应为 provider 账本、SQL 延迟/等待，并由 run journal 的逆向动作恢复；当前仅可查 status。
- **342（暂未实现，C）**：目录语义是精确 peer/port 的丢包故障；当前不可运行，禁止手工注入或手工撤销。未来证据应为 provider 账本、重试/错误/吞吐，并由 journal 恢复；当前仅可查 status。
- **343（暂未实现，C）**：目录语义是有带外恢复通道的指定链路隔离；当前不可运行，禁止手工注入或手工撤销。未来 provider job ID 必须进入本地和数据库 journal；当前仅可查 status。

## 连接池与线程池（401–405）

**共同前置 →** 始终预留控制连接，workload 连接都有 run tag；402/404 需 `doctor`
确认 thread pool，405 还需分布式 pooler views。402 在运行前可执行
`gsbench run -s 402 --dry-run`，它只确认场景选择和生命周期；`gsbench status` 只查看
已有 run 及其恢复状态。真正策略在实际 Prepare 时选择，当前 CLI 预检不展示策略或
journal 动作。**共同停止/恢复 →** 先取消 active，
回滚 idle-in-transaction，关闭 tagged 会话，并确认控制连接仍可用。

- **401**：逐步建立 idle、`BEGIN; SELECT 1` 的 idle-in-tx 和循环执行 `SELECT pg_sleep(1)` 的 active tagged 会话 → tagged 会话、连接上限、成功/拒绝建连数 → 按共同恢复顺序。
- **402**：当前有三种策略。`real` 在已启用且可观测的线程池上，以 `SELECT pg_sleep(1)` 建立 active session，观测 busy worker、等待 session、队列时间；`active_backend_fallback` 在没有可用线程池时仍运行同一负载，但样本不可用，不能把它报告为真实线程池饱和；`enable_with_restart` 仅在管理员能力、单独运行 402、`allow_instance_parameter_change`、`allow_database_restart` 与非空 `restart_command` 全部满足时，journal 执行 `ALTER SYSTEM SET enable_thread_pool TO on` 并重启实例。最后一种有实例参数变更和可用性中断风险；策略只能在实际 Prepare 时确定，不能从当前 dry-run/status 预先推断。停止 SQL 后由 journal 逆向该参数变更。
- **403**：每 worker 循环建立连接、认证、`SELECT 1`、关闭，禁止客户端连接池 → 新连接率、认证/建连延迟、错误 → 停止新建并关闭未结束连接。
- **404**：多于线程数的 active session 执行 `SELECT pg_sleep(1) WHERE $1>=0`/有界 SQL → 直接看到队列或 busy/total 阈值及 tagged waiter → 取消 active、排空队列、断连。
- **405（暂未实现）**：仅分布式 + pooler 视图；多 CN session 执行覆盖多 DN 查询 → 必须有 `wait pooler get conn`、`get conn` 或同义 pooler 指标，CN 连接数升高不足 → 取消 CN SQL、关闭 tagged CN 会话，确认 DN 子会话/pooler wait 消失。

## 锁与并发（501–540）

**共同前置 →** 至少两个独立连接，客户端持有事务，context/query/总 duration 三层超时；
本地用 `pg_locks`/`pg_stat_activity`，分布式合并 `DBE_PERF.GLOBAL_LOCKS` 与全局线程等待
并保留 `node_name`。**共同停止/恢复 →** 永远先取消 waiter，再 `ROLLBACK` waiter，最后
`ROLLBACK` holder；验证 run 的活动会话和等待锁为零。

- **501**：事务 1 更新 `lock_targets.id=1`；事务 N 先更新 N 再更新 N-1 → 实际 blocker/waiter 图、链深、等待时间 → 从叶到根取消并回滚。
- **502**：A `BEGIN; LOCK TABLE <S>.lock_table_targets IN ACCESS EXCLUSIVE MODE;`，B `BEGIN; SELECT count(*) ...` → AS waiter 被 AX 阻塞 → 按共同恢复。
- **503**：A `BEGIN; UPDATE <S>.lock_ddl_targets ... WHERE id=1;`，B `ALTER TABLE ... ADD COLUMN ddl_<RUN> integer` → DDL 确实进入等待才成功 → 取消 B；若意外完成，journal `DROP COLUMN ddl_<RUN>`，再回滚 A。
- **504**：A 锁 id 100，B 锁 101，A 请求 101，B 请求 100 → 必须得到 deadlock SQLSTATE 和等待环 → 两边 `ROLLBACK`；不依赖不受支持的 `gs_fault_inject`。
- **505**：A 在事务内 `ALTER TABLE ... ADD COLUMN ddl_<RUN>`，B 更新该表 → DML 等待 AX → 取消/回滚 B，再回滚 A 并查列不存在。
- **506**：A `BEGIN; SELECT count(*) FROM <S>.lock_ddl_targets;`，B ADD COLUMN → DDL 等待 AS → 取消 B、回滚双方；若列存在由 journal 删除。
- **507（暂未实现）**：死元组后启动普通 `VACUUM <S>.vacuum_targets`，确认它仍持 SUE 再发 ADD COLUMN；短非事务 VACUUM 无法可靠证明 holder，故工厂刻意延后 → VACUUM 运行中且 DDL 等待 → 取消 DDL，等待或取消 VACUUM，必要时删已建列。
- **508**：A `BEGIN; LOCK TABLE <S>.vacuum_targets IN ACCESS EXCLUSIVE MODE;`，B `VACUUM <S>.vacuum_targets` → VACUUM relation lock waiter → 取消 VACUUM、回滚 A。
- **509**：普通 `CREATE INDEX lock_ci_<RUN>_idx ON <S>.vacuum_targets(version,id)` 与 UPDATE 并行（不用并发建索引）→ DML RowExclusive 等待 Share → 取消 DML，等/取消 CREATE，删除已建 run 索引。
- **510**：A 未提交 UPDATE，B CREATE INDEX → 创建索引明确等待 A → 取消 B、回滚 A、删除可能已建的 run 索引。
- **511（暂未实现）**：仅分布式 + global lock views；多 CN 在 `ddl_global_<N>` 上 `CREATE INDEX ddl_global_<RUN>_<N>_idx ...` → `LockMgrLock` 和全局 blocker/waiter → 仅删除 journal 记录的成功索引。
- **512（暂未实现）**：仅分布式 + global lock views；每事务按两行不同 DN 执行 `BEGIN; UPDATE <S>.dist_lock_targets ...; UPDATE ...;`，数据准备先证实分片映射 → 合并 CN/DN 等待链 → 从叶取消、回滚全部 tagged 跨分片事务。

### 520–540 锁模式矩阵

共同 SQL 是 holder 的 `BEGIN; LOCK TABLE <S>.lock_mode_targets IN <HOLDER> MODE;`，然后
waiter 的 `BEGIN; LOCK TABLE <S>.lock_mode_targets IN <WAITER> MODE;`。预期症状是
waiter `granted=false` 且 mode/对象完全匹配；停止/恢复严格执行共同锁恢复顺序，21 项
都不留下持久化对象变更。

| 编号 | HOLDER → WAITER | 编号 | HOLDER → WAITER | 编号 | HOLDER → WAITER |
|---|---|---|---|---|---|
| 520 | AS → AX | 521 | RS → X | 522 | RS → AX |
| 523 | RX → S | 524 | RX → SRX | 525 | RX → X |
| 526 | RX → AX | 527 | SUE → SUE | 528 | SUE → S |
| 529 | SUE → SRX | 530 | SUE → X | 531 | SUE → AX |
| 532 | S → SRX | 533 | S → X | 534 | S → AX |
| 535 | SRX → SRX | 536 | SRX → X | 537 | SRX → AX |
| 538 | X → X | 539 | X → AX | 540 | AX → AX |

## 执行计划与硬解析（601–626）

**共同前置 →** 601–606 对固定候选 SQL 先取 baseline；变更后要验证 plan identity 或文本、
原因一致的访问路径/估算、`minimum_slowdown` 与相同结果集 fingerprint。分布式还保存 CN
stream、DN 列表和 remote SQL。注意当前 601/603 的恢复不是捕获原统计目标：两者均固定
恢复为 `STATISTICS -1`。621–626 需 hard-parse counters；缺少它们时 CPU/耗时上升只能是
降级，不能成功。

- **601**：`ALTER TABLE <S>.plan_data ALTER COLUMN stats_target_key SET STATISTICS 1; ANALYZE <S>.plan_data(stats_target_key);` → 基线/变更后计划和耗时 → 当前逆向固定为 `SET STATISTICS -1` 后 ANALYZE；它恢复默认值，不是捕获的原 `attstattarget`。
- **602**：`ALTER INDEX <S>.plan_index_unusable_idx UNUSABLE` → 目标索引路径消失和同结果集的性能跳变 → `ALTER INDEX ... REBUILD`，验证正常索引状态；不更新 `pg_index`。
- **603**：对 `stats_ndistinct_key` 设统计目标 1、`SET (n_distinct=1)`、ANALYZE → 估算/计划跳变 → `RESET (n_distinct)`、固定 `SET STATISTICS -1`、ANALYZE；同样不捕获原统计目标。
- **604**：`ALTER TABLE <S>.plan_data DELETE STATISTICS ((stats_corr_a,stats_corr_b)); ANALYZE ...` → 相关列选择率与联接计划变化 → `ADD STATISTICS`、ANALYZE（方言验证 SQL 由能力适配器选定）。
- **605**：`DROP INDEX <S>.plan_index_drop_idx` → baseline SQL 不再走基准索引 → 从受信的 journal 基准定义 `CREATE INDEX plan_index_drop_idx ON <S>.plan_data(index_drop_key)`。
- **606**：删除 `plan_index_shape_good_idx`，创建 `(index_shape_tail,index_shape_lead)` 的 bad index → 路径/耗时变化但结果不变 → 删除 bad，按 `(index_shape_lead,index_shape_tail)` 重建 good。
- **621**：simple-query 发送带 `gsbench:<RUN>:621:<N>` 注释和有界唯一 literal 的 `fact_sales` 聚合 → `n_hard_parse`、parse/plan time、tagged 调用数增长 → 停 SQL、关闭会话。
- **622**：反复 simple-query `SELECT sum(amount) FROM <S>.fact_sales WHERE customer_id=424242`，不 PREPARE → 相对 PREPARE 对照的硬解析增长 → 停 SQL、断连。
- **623**：`SET plan_cache_mode='force_custom_plan'; PREPARE ...; EXECUTE ...(424242);`，仅能力支持时加入 `/*+ use_cplan */` → hard parse/plan time 随 EXECUTE 增长 → `DEALLOCATE ALL; RESET plan_cache_mode`。
- **624**：每轮连接后 PREPARE/EXECUTE 再断开 → hard parse、新连接率、plan time 同增 → 停新建并关闭连接。
- **625**：长连接 PREPARE `hardparse_targets` 查询，控制连接循环创建/删除 `hardparse_inv_<RUN>_idx` → invalidation 后硬解析/plan time 增长 → 停 DDL，journal 清理残留索引，`DEALLOCATE ALL` 并验证基准索引。
- **626（暂未实现）**：仅 `enable_global_plancache=on` 且 GPC/counters 可读；多 session 以 `/*+ no_gpc */` PREPARE/EXECUTE → 目标 SQL 不进入 GPC 且硬解析高于对照 → `DEALLOCATE ALL`，不改全局 GPC 参数。

## 主备与集群（701–728）

当前 701–728 都没有工厂，故仅是目录语义，不能由 CLI 伪造可运行性。复制证据
至少含 node/shard、local/peer role、sync state、sent/write/flush/replay LSN、lag bytes 与
采样时间。分布式复制要汇总每个 DN shard。

- **701（暂未实现）**：主库/主 DN `BEGIN; UPDATE <S>.replication_targets SET version=version+1,payload=$2 WHERE id=$1; COMMIT;` → WAL 生成率、lag、replay 追赶；无备库不适用 → 停写，等 lag 在超时内收敛。
- **702（暂未实现）**：有同步备库才可 `SET synchronous_commit='remote_apply'` 后高频 UPDATE/COMMIT → commit latency、同步等待、LSN 差与 tagged 会话 → `RESET synchronous_commit`、停写、等追平。
- **703（暂未实现，B）**：目录语义是可管理 standby 的回放延迟；当前不可运行，禁止手工改动 standby 参数或回放状态。未来 factory 必须记录原值和逆向动作到 journal；当前仅可查 status。
- **704（暂未实现）**：目录语义是 standby 长快照与 primary 清理冲突；当前不可运行，禁止依本文手工删除 benchmark 行。未来实现需要记录可恢复的数据变化和回放追平验证；当前仅可查 status。
- **705（暂未实现，C）**：目录语义是指定复制 peer 的网络延迟；当前不可运行，禁止手工故障注入或手工撤销。未来成功证据必须同时有复制 lag 与 commit/replay 延迟，并由 provider/journal 恢复；当前仅可查 status。
- **706（暂未实现，C）**：目录语义是指定复制 peer 的网络隔离；当前不可运行，禁止手工故障注入或手工撤销。未来分布式实现一次只能隔离一个 shard 主备对，并由 provider/journal 恢复；当前仅可查 status。
- **721（暂未实现）**：仅分布式；`INSERT INTO <S>.cluster_skew_data(skew_key,id,payload) SELECT CASE WHEN mod(g,100)<95 THEN 1 ELSE g END,g,repeat('s',128) FROM generate_series($1,$2) g`，再 group → DN tuple/耗时/网络 max:min 比 → `TRUNCATE TABLE <S>.cluster_skew_data`。
- **722（暂未实现）**：仅分布式；连接路由为 `target_cn=<CN_NAME>`、所有 worker DSN 指向该 CN，运行 101/102 公共 SQL → 目标 CN tagged 会话、CPU/队列显著高于其他 CN → 停连接、关闭目标 CN tagged 会话，不改路由配置。
- **723（暂未实现）**：仅分布式；先映射同一 DN 的分布键，再 `UPDATE <S>.fact_sales SET amount=amount+0.01 WHERE dist_key=$1 AND id=$2` → 目标 DN CPU/I/O/wait 高于其他 DN → 停 SQL，等/回滚未提交事务。
- **724（暂未实现）**：仅分布式；确认两个 key 不同 shard 后 `BEGIN; UPDATE <S>.dist_txn_targets ...; UPDATE ...; COMMIT;` → 跨节点事务、提交延迟、涉及 DN 数 → 停新事务、回滚未提交。
- **725（暂未实现）**：仅使用 GTM 的分布式；高并发极短 724 事务 → GTM/XID/snapshot 或全局事务等待；仅 TPS 高是降级 → 停 worker、回滚未完成/in-doubt 事务。
- **726（暂未实现，C）**：目录语义是一个 CN/DN 变慢并拖慢全局查询；当前不可运行，禁止手工故障注入或手工撤销。未来仅在分布式 provider、带外恢复和 journal 完整时才可启用；当前仅可查 status。
- **727（暂未实现，C）**：目录语义是有健康副本的演练节点故障；当前不可运行，禁止手工停止或启动节点。未来应由 provider 和 journal 验证节点重新加入、复制追平和集群健康；当前仅可查 status。
- **728（暂未实现，C）**：目录语义是同步健康前提下的计划内角色切换；当前不可运行，禁止手工切换。未来 restore 应先保证新主可写、节点健康、复制追平，只有安全且明确配置时才尝试恢复原角色；当前仅可查 status。

## 维护（801）

**前置 →** `vacuum_targets` 已准备，前台基准负载和维护观测可用；`VACUUM FULL` 必须显式
开启 B 风险许可。**SQL/对象 →** 当前实现只 journal 一条全表 UPDATE：`UPDATE
<S>.vacuum_targets SET version=version+1,payload=payload||'x',updated_at=current_timestamp`，
随后运行 `VACUUM` 或 `VACUUM ANALYZE`。不执行手工 DELETE。**预期症状 →** 必须同时有
maintenance activity 和前台吞吐/延迟变化，单独的 dead tuples 增长不足。**停止/恢复 →**
取消前台与 VACUUM worker；普通 VACUUM 完成没有反向动作，取消时执行一次有界
`VACUUM ANALYZE <S>.vacuum_targets`。journal 的真实逆向 UPDATE 将现存行复位为
`version=0`、`payload=repeat('v',900)` 并更新 `updated_at`；它不恢复任何已删除行。

## 通用恢复检查

先执行 `gsbench status [--run-id <RUN>]`，再按需要执行 `gsbench restore --dry-run` 和
`gsbench restore`。restore 会先停止新的 workload、取消 tagged SQL、回滚事务并释放锁，
然后按 journal 倒序恢复已记录的 GUC、索引、统计、DDL 和受控数据；它保留 benchmark
数据。默认 `gsbench cleanup` 也保留数据。只有 `gsbench cleanup --data` 会删除
`data.schema`，该操作不可恢复（除非重新运行 init），且不涉及删除数据库。成功最低条件是：
run 无活动会话和等待锁、session-local 参数随断连消失、所有持久 journal 动作已恢复、
索引/统计回到基线，且已实现的 provider 动作、复制和分布式拓扑均健康。数据库暂不可连
时应重试到 `restore_timeout`，不能过早报告恢复成功。
