# gsbench 内存场景 203–205、207–208 逐一优化设计

## 1. 范围

本批次逐一优化并公开 203、204、205、207、208。201、202 保持现有校准实现；206、209 继续未实现且不进入公开帮助。完成后公开优化集合共 45 个场景：101–103、201–205、207–208、401–402、501–510、520–540、601–602。

成功的共同原则是：SQL 操作数只能证明负载执行，不能证明内存现象。每个场景必须取得与其名称直接对应的数据库证据；证据缺失时不得报告 `SUCCESS`。

## 2. 公共执行语义

所有场景在加压前采 baseline，在全部 workload session 或内存对象就绪后开始计算 `duration`。正常结束先验证运行态，再按场景顺序释放对象和连接，并确认 run-owned tagged session 为零。

第一次 Ctrl+C 走快速退出：取消 SQL、关闭数据库连接并立即返回，不等待同步逐对象清理。五个场景不创建持久对象；事务、cursor、prepared statement 和 session GUC 均由断连释放，因此不引入后台 guardian。

警告只能把成功变为 `COMPLETED_WITH_WARNINGS`，不得覆盖 `DEGRADED` 或 `FAILED`。

## 3. 统一观测器

`MemoryObserver` 只读选择当前产品可用的观测源：

- 节点总内存：`pv_total_memory_detail()`、`DBE_PERF.MEMORY_NODE_DETAIL`、`DBE_PERF.GLOBAL_MEMORY_NODE_DETAIL`；
- 会话内存：`GS_SESSION_MEMORY_DETAIL`、`SESSION_MEMORY_DETAIL`；
- 计划缓存：prepared-statement/plancache 视图；
- Shared Buffer：表工作集与 `shared_buffers` 用目录/配置采样；每次扫描的直接 read/hit 用语句级 `EXPLAIN (ANALYZE, BUFFERS)`。

分布式结果保留逐节点数值，以最高使用率节点执行 207 安全判断；禁止先求和再计算百分比。tagged session 的数据库 session id 在连接建立后由会话自身读取并保存，观测器只聚合本 run 的 session。

## 4. 203 Shared Buffer Churn

命令：

```bash
gsbench run 203 --workers 1 --duration 2m
```

`workers` 是并发扫描会话数。Prepare 读取 `shared_buffers`、block size 以及 `fact_sales`、`sort_data`、`plan_data` 的实际表数据大小。可扫描工作集不大于 shared buffer 时不允许误报成功，并给出扩大 `init --size` 的明确原因。

worker 在 session 范围禁止 index/bitmap scan并固定 `query_dop=1`，轮换全表扫描三张表并强制读取 payload。每个 worker 从不同表开始，避免所有会话长期同步。实际执行使用 `EXPLAIN (ANALYZE, BUFFERS)`，从每条完成语句顶层 Buffers 读取 shared read/hit，避免 Og5 线程池和 Stream worker 的统计延迟。成功要求顺序扫描计划、完整 worker 数、零执行错误、正的 run operations，以及正的语句级 shared read 证明真实 buffer miss/churn。

停止只取消扫描和关闭连接；不修改 `shared_buffers`、不清主机 page cache、不重启数据库。

## 5. 204 Plan Cache Growth

命令：

```bash
gsbench run 204 --sessions 2 --plans-per-session 256 --duration 2m
```

每个长连接建立准确的 run/session/slot prepared statement 集合并至少执行一次。名称与 SQL 文本都可归属到当前 run。对象上限按会话计算，不再使用进程级共享计数。`duration` 从所有计划就绪后开始。

启用 GPC 时，支持 `disable_gpc_store` 的产品在 workload session 设置为 `on`，防止测试计划进入共享 GPC。若 GPC 已启用且无法进行 session 隔离，计划分配不得启动。

成功要求目标计划数准确、plan/CachedPlan 内存相对 baseline 增长、零创建/执行错误。正常停止执行 `DEALLOCATE ALL` 并关闭连接。

## 6. 205 Session Context Growth

命令：

```bash
gsbench run 205 --sessions 2 --cursors-per-session 256 --duration 2m
```

每个长连接开启一个事务，创建准确数量的 NO SCROLL cursor 并 FETCH 一行，使 Portal/Executor context 实际建立。`duration` 从所有 cursor 就绪后开始。

成功要求 cursor 数准确、run-owned session memory 相对 baseline 增长、持续窗口中 session 与 cursor 均存活且无错误。正常停止按 `CLOSE ALL`、`ROLLBACK`、断连清理。

## 7. 207 Total Memory Pressure

命令：

```bash
gsbench run 207 --sessions 4 --work-mem 64MB --plans-per-session 64 --cursors-per-session 64 --duration 2m
```

207 是固定、可复现的 Sort、Hash、Plan、Cursor 四类组合压力，不自动追逐目标百分比。`sessions` 至少为 4，按 Sort、Hash、Plan、Cursor 顺序均匀分配，余数依次补给前面的 lane。Sort/Hash 复用 201/202 的校准和 cursor-hold 方法。

四类 lane 全部 ready 后开始 `duration`。成功要求四类 lane 均存在、各自直接证据成立、节点 `dynamic_used_memory` 或 `process_used_memory` 相对 baseline 增长、全部会话保持且没有错误。

207 必须具备节点内存观测。任一节点 `dynamic_used_memory / max_dynamic_memory >= 85%` 时立即停止并失败；触发保护线不是成功。该边界使 207 与未来 Risk B 的 209 OOM 场景保持区别。

## 8. 208 Memory Retention

命令：

```bash
gsbench run 208 --sessions 2 --plans-per-session 256 --cursors-per-session 256 --duration 1m
```

208 使用专用 owned connection，不通过把普通 worker target 设为零来进入静默期。session 至少为 2，一部分建立 plan，一部分建立 cursor。Allocate 完成后不再执行分配 SQL，但连接、事务和对象继续存活；`duration` 仅表示静默观察窗口。

成功要求 Allocate 后 session memory 明确增长、静默期 operations 不再变化、tagged session 全程存在，静默末端仍保留至少 80% 的可归属增量。该结果只能称为 session memory retention，不能称为内核内存泄漏。

正常停止释放 plan、cursor 和事务后关闭连接；恢复证明以对象/session 消失和数据库 memory context 释放为准，不要求 OS RSS 立即回到 baseline。

## 9. 配置与帮助

新增配置段分别提供：203 `workers`；204 `sessions/plans_per_session`；205 `sessions/cursors_per_session`；207 `sessions/work_mem/plans_per_session/cursors_per_session`；208 `sessions/plans_per_session/cursors_per_session`。

`help memory` 展开 201–205、207–208。单场景帮助必须包含完整命令、参数在该场景中的含义、duration 起点、方法、成功/降级/失败条件、Ctrl+C、正常清理和配置键。

## 10. 验证

单元测试覆盖配置、命令兼容性、帮助白名单、视图选择、证据计算、逐会话对象边界、lane 分配、85% guard、80% retention、Ctrl+C 和清理。最低本地验证为 `go test ./internal/gsbench -count=1` 与 `go build -buildvcs=false ./cmd/gsbench`。

随后在 Og5 执行五个真实场景。每个场景必须实际启动、取得直接证据、正常停止为零 tagged session；203 还必须满足工作集条件。任何不复现项必须定位、修改并重跑，直到满足设计成功条件或发现无法由代码消除的数据库环境硬限制。
