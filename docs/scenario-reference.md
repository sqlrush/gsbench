# gsbench 场景参考

本页是当前 `gsbench scenarios` 目录与运行时工厂注册的操作参考。`<S>` 表示经
标识符校验的 benchmark schema，`<RUN>` 表示当前运行 ID；所有 SQL 仅作用于
`<S>` 的受控对象。不要把本文中的占位符替换为业务对象或任意命令。

## 阅读方式与状态

- **已实现**：当前运行时已有工厂注册（共 65 项），但仍须通过下列适用范围、能力
  探测和风险许可。
- **暂未实现**：目录已公开故障语义，但当前没有工厂；CLI 不会把它当作可运行负载。
- **依拓扑判定**：适用范围栏中的限定。环境不符合时应得到明确的不适用/能力缺失
  结果，不得用另一种负载冒充成功。

风险 A 只使用 benchmark 对象、普通 SQL 或会话参数；B 是管理动作，需
`[safety] allow_admin_mutation=true`；C 是基础设施故障，另需
`allow_infrastructure_fault=true`、已配置 provider 和 `--allow-risk C`。所有 B/C
动作均须先完成恢复演练、落盘 journal，并保留控制连接或带外恢复通道。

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
| 207 | 内存 | `memory_total_pressure` | 多类消费者叠加逼近保护阈值 | 已实现 | A | 全部；按节点采样 | 组合 201/202/204/205 | 总/动态内存持续采样 | 先关 cursor，再 deallocate/reset/断连 |
| 208 | 内存 | `memory_retention` | 停止 SQL 后会话内存仍驻留 | 已实现 | A | 全部；会话内存视图依能力判定 | 204/205 后保持连接观察 | session context 释放而非 RSS 瞬降 | close/deallocate/rollback/断连 |
| 209 | 内存 | `memory_oom_guarded` | 受控逼近数据库内存保护线 | 暂未实现 | B | 专用测试环境 | 高 `work_mem` 受控 ramp | 拒绝分配/保护阈值/健康检查 | 立即取消、断连；不擅自重启 |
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
| 341 | I/O 与网络 | `network_latency_injection` | 精确链路延迟升高 | 暂未实现 | C | provider 可用的专用环境 | `tc netem` 精确 peer/port | provider 规则、SQL 延迟/等待 | 删除本 run qdisc |
| 342 | I/O 与网络 | `network_packet_loss` | 精确链路丢包造成重传/超时 | 暂未实现 | C | provider 可用的专用环境 | `tc netem loss` 精确 peer/port | provider 规则、重试/错误、吞吐 | 删除本 run qdisc |
| 343 | I/O 与网络 | `network_partition` | 指定节点链路被隔离 | 暂未实现 | C | 有带外恢复的 provider 环境 | run 专属 nft 规则 | 规则、连接失败/通信隔离 | 删除本 run nft 表 |
| 401 | 连接与线程 | `connection_pool` | 会话占满连接池 | 已实现 | A | 全部拓扑 | idle、idle-in-tx、active tagged 会话 | 会话数、上限、拒绝数、控制连接 | 取消 active、回滚并关闭全部会话 |
| 402 | 连接与线程 | `thread_pool` | 活跃会话超过工作线程 | 已实现 | A | thread pool 可用（依能力判定） | 过量 active session + CPU SQL | busy worker、等待会话、队列时间 | 取消查询、关闭连接 |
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
| 601 | 执行计划 | `planchange_stats_target` | 低统计目标导致估算/计划跳变 | 已实现 | A | 全部；方言能力依判定 | 降 stats target 后 ANALYZE | plan identity、耗时、结果 fingerprint | 恢复原 target 并 ANALYZE |
| 602 | 执行计划 | `planchange_index_unusable` | 索引不可用导致路径退化 | 已实现 | A | 支持 UNUSABLE/REBUILD 的环境 | ALTER INDEX UNUSABLE | 目标索引消失、计划/耗时变化 | REBUILD 并验证正常状态 |
| 603 | 执行计划 | `planchange_stats_ndistinct` | 唯一值估算失真导致跳变 | 已实现 | A | 全部；统计选项依能力判定 | 设 target 和 `n_distinct=1` | 估算/计划、耗时、同结果集 | RESET 选项、恢复 target、ANALYZE |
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
| 705 | 主备与集群 | `replication_network_delay` | 复制链路延迟降低追赶速度 | 暂未实现 | C | provider + 主备链路 | 精确 replication peer 的 tc delay | lag、commit/replay 延迟 | 删除本 run qdisc、验证重连 |
| 706 | 主备与集群 | `replication_network_partition` | 复制链路中断造成备库失联 | 暂未实现 | C | provider + 带外恢复 | 精确 replication peer 的 nft | 复制状态、lag、同步提交受阻 | 删除本 run nft 表、验证追平 |
| 721 | 主备与集群 | `cluster_data_skew` | 数据集中到少数分片 | 暂未实现 | A | 分布式 GaussDB（依拓扑判定） | 95% 写同一 HASH key | DN tuple/耗时/网络 max:min | TRUNCATE 临时 skew 表 |
| 722 | 主备与集群 | `cluster_cn_hotspot` | 客户端集中到一个 CN | 暂未实现 | A | 分布式 GaussDB（依拓扑判定） | 所有 DSN 固定目标 CN | CN tagged 会话、CPU/队列对比 | 停连接、关闭该 CN tagged 会话 |
| 723 | 主备与集群 | `cluster_dn_hotspot` | 请求集中到一个 DN | 暂未实现 | A | 分布式 GaussDB（依拓扑判定） | 同 DN 分布键的读写 | DN CPU/I/O/wait 对比 | 停 SQL、回滚未提交事务 |
| 724 | 主备与集群 | `cluster_cross_shard_txn` | 跨分片事务增加协调开销 | 暂未实现 | A | 分布式 GaussDB（依拓扑判定） | 两 shard UPDATE/COMMIT | 跨节点事务、延迟、DN 数 | 停新事务、回滚未提交 |
| 725 | 主备与集群 | `cluster_gtm_pressure` | 短跨分片事务挤压 GTM | 暂未实现 | A | 分布式 + GTM | 高频极短跨分片事务 | GTM/XID/snapshot 指标 | 停 worker、回滚 in-doubt 事务 |
| 726 | 主备与集群 | `cluster_partial_node_slow` | 单 CN/DN 变慢拖慢全局查询 | 暂未实现 | C | 分布式 + provider | 精确 node peer 的 tc delay | 节点慢、全局尾延迟、wait | 删除本 run qdisc |
| 727 | 主备与集群 | `cluster_node_failure` | 节点故障验证接管/恢复 | 暂未实现 | C | 专用演练集群 + 健康副本 | provider 或 `gs_ctl stop` | 节点 Down、仲裁、服务连续性 | 启动节点、追平复制、健康检查 |
| 728 | 主备与集群 | `cluster_switchover` | 计划内主备切换 | 暂未实现 | C | 同步健康的可管理主备 | provider 或 `gs_ctl switchover` | 角色变化、连接中断、可写性 | 先保证健康；仅安全时切回原角色 |
| 801 | 维护 | `vacuum_pressure` | 清理垃圾元组影响前台业务 | 已实现 | A；FULL 为 B | 全部拓扑 | 制造 dead tuples 后 VACUUM | maintenance activity、前台吞吐/延迟 | 取消 worker；必要时有界 VACUUM ANALYZE |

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
- **204**：长连接执行唯一的 `PREPARE gsbench_pc_<RUN>_<N>(bigint) AS SELECT sum(amount) FROM <S>.fact_sales WHERE customer_id=$1 AND id>=<N>` → plan cache/GPC 条目增长 → `DEALLOCATE ALL` 后断连，不清全局其他会话缓存。
- **205**：`BEGIN; DECLARE gsbench_cur_<N> NO SCROLL CURSOR FOR SELECT id,payload FROM <S>.fact_sales WHERE mod(id,97)=<N>; FETCH 1 FROM gsbench_cur_<N>;` → 目标 session context 增长 → `CLOSE ALL; ROLLBACK` 后断连。
- **206（暂未实现）**：前置为可观测 catalog/global cache；计划在 `<S>` 分批 `CREATE TABLE gcache_<RUN>_<N>`、`CREATE INDEX` 并查 `pg_class/pg_attribute` → 元数据缓存增长 → journal 逆序 `DROP TABLE <S>.gcache_<RUN>_<N> CASCADE`，仅匹配本 run。
- **207**：共享总内存控制器组合 201/202/204/205，ramp 不得越过目标百分比、profileCapGB、`max_process_memory` margin、最大 worker、首个 allocation error 任一限制 → 总/动态内存连续达标 → 先关闭 cursor/事务，再 `DEALLOCATE ALL`、`RESET work_mem`、断连。
- **208**：先运行 204/205，停止新 SQL 但保持连接观察窗口 → session memory 持续驻留；这不证明内核泄漏 → `CLOSE ALL; DEALLOCATE ALL; ROLLBACK`、断连，以 memory context 释放为恢复证据。
- **209（暂未实现，B）**：专用实例以 `SET work_mem='512MB'` 运行排序/Hash，接近保护线即停止；连接健康失败、主机保留线、swap/OOM 风险、profileCapGB 或首个分配错误都是硬停止条件 → 数据库拒绝内存或达到保护阈值才是症状，绝不以 OS OOM Killer 为目标 → 取消重查询、断开 workload，控制连接重试，不擅自重启数据库。

## I/O 与网络（301–343）

**共同前置 →** `fact_sales`、`accounts`、`network_ingress` 已建立；分布式 stream 场景先
验证 EXPLAIN，网络注入还须 provider、精确 peer/port 和恢复通道。**共同停止/恢复 →**
SQL 场景取消 tagged SQL/关闭连接；外部规则只可删除经 journal 归属当前 run 的对象。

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
- **341（暂未实现，C）**：`tc qdisc add dev <IFACE> root handle 1: prio`，在 `1:3` 加 `netem delay 100ms 20ms distribution normal`，再以 u32 精确匹配 `<PEER_IP>:<PEER_PORT>` → provider 规则、SQL 延迟/等待 → 仅确认属于本 run 时 `tc qdisc del dev <IFACE> root handle 1:`。
- **342（暂未实现，C）**：与 341 同一精确过滤骨架，但 `netem loss 5% 25%` → provider 规则、重传/超时/吞吐下降 → 删除本 run qdisc。
- **343（暂未实现，C）**：带外通道是前置；建立 `nft add table inet gsbench_<RUN>` 及只匹配 peer/port 的 input/output drop 规则 → 规则存在和目标通信隔离 → `nft delete table inet gsbench_<RUN>`；托管环境由 approved provider 并记录 job ID。

## 连接池与线程池（401–405）

**共同前置 →** 始终预留控制连接，workload 连接都有 run tag；402/404 需 `doctor`
确认 thread pool，405 还需分布式 pooler views。**共同停止/恢复 →** 先取消 active，
回滚 idle-in-transaction，关闭 tagged 会话，并确认控制连接仍可用。

- **401**：逐步建立 idle、`BEGIN; SELECT balance FROM <S>.accounts WHERE id=$1` 的 idle-in-tx 和有界 active `SELECT count(*) FROM <S>.fact_sales WHERE mod(id,97)=$1` → tagged 会话、连接上限、成功/拒绝建连数 → 按共同恢复顺序。
- **402**：创建多于工作线程数的 active session，执行 `fact_sales`/`dim_product` 有界 CPU Join → busy worker、等待 session、排队时间；无线程池时是明确不适用或降级，而非普通 backend 并发成功 → 取消并断连。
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

**共同前置 →** 601–606 对固定候选 SQL 先取 baseline、记录原始结构/统计；变更后要
验证 plan identity 或文本、原因一致的访问路径/估算、`minimum_slowdown`、相同结果集
fingerprint，并在恢复后重建基线。分布式还保存 CN stream、DN 列表和 remote SQL。
621–626 需 hard-parse counters；缺少它们时 CPU/耗时上升只能是降级，不能成功。

- **601**：`ALTER TABLE <S>.plan_data ALTER COLUMN stats_target_key SET STATISTICS 1; ANALYZE <S>.plan_data(stats_target_key);` → 基线/变更后计划和耗时 → 用记录的原 `attstattarget` 恢复并 ANALYZE。
- **602**：`ALTER INDEX <S>.plan_index_unusable_idx UNUSABLE` → 目标索引路径消失和同结果集的性能跳变 → `ALTER INDEX ... REBUILD`，验证正常索引状态；不更新 `pg_index`。
- **603**：对 `stats_ndistinct_key` 设统计目标 1、`SET (n_distinct=1)`、ANALYZE → 估算/计划跳变 → `RESET (n_distinct)`、恢复原目标、ANALYZE。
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

当前 701–728 都没有工厂，故仅是目录和恢复契约；不能由 CLI 伪造可运行性。复制证据
至少含 node/shard、local/peer role、sync state、sent/write/flush/replay LSN、lag bytes 与
采样时间。分布式复制要汇总每个 DN shard。

- **701（暂未实现）**：主库/主 DN `BEGIN; UPDATE <S>.replication_targets SET version=version+1,payload=$2 WHERE id=$1; COMMIT;` → WAL 生成率、lag、replay 追赶；无备库不适用 → 停写，等 lag 在超时内收敛。
- **702（暂未实现）**：有同步备库才可 `SET synchronous_commit='remote_apply'` 后高频 UPDATE/COMMIT → commit latency、同步等待、LSN 差与 tagged 会话 → `RESET synchronous_commit`、停写、等追平。
- **703（暂未实现，B）**：可管理 standby 记录原值后 `gs_guc set -D <STANDBY_DATA_DIR> -c "recovery_min_apply_delay=5000"; gs_ctl reload -D <STANDBY_DATA_DIR>`，主库运行 701 写入 → replay lag 增大 → 还原原 GUC 并 reload；若暂停回放，恢复第一步必须 resume。
- **704（暂未实现）**：standby `BEGIN TRANSACTION READ ONLY; SELECT count(*),sum(id) FROM <S>.replication_conflict_targets;` 保持快照，primary `DELETE ... WHERE run_id='<RUN>'; VACUUM ...` → standby conflict/cancel 或 replay wait → 取消/回滚 standby、停 primary 变更、等追平，之后 baseline repair 补数。
- **705（暂未实现，C）**：沿用 341 的精确 `tc` 骨架，只匹配 replication peer，`delay 200ms 50ms distribution normal` → 复制 lag 与 commit/replay 延迟（规则本身不够）→ 删除当前 run qdisc，验证重连追赶。
- **706（暂未实现，C）**：沿用 343 的 nft，但只匹配 replication peer/port；分布式一次仅隔离一个 shard 主备对 → 复制断连、lag/同步提交症状 → 删除当前 run nft 表并验复制正常、lag 收敛。
- **721（暂未实现）**：仅分布式；`INSERT INTO <S>.cluster_skew_data(skew_key,id,payload) SELECT CASE WHEN mod(g,100)<95 THEN 1 ELSE g END,g,repeat('s',128) FROM generate_series($1,$2) g`，再 group → DN tuple/耗时/网络 max:min 比 → `TRUNCATE TABLE <S>.cluster_skew_data`。
- **722（暂未实现）**：仅分布式；连接路由为 `target_cn=<CN_NAME>`、所有 worker DSN 指向该 CN，运行 101/102 公共 SQL → 目标 CN tagged 会话、CPU/队列显著高于其他 CN → 停连接、关闭目标 CN tagged 会话，不改路由配置。
- **723（暂未实现）**：仅分布式；先映射同一 DN 的分布键，再 `UPDATE <S>.fact_sales SET amount=amount+0.01 WHERE dist_key=$1 AND id=$2` → 目标 DN CPU/I/O/wait 高于其他 DN → 停 SQL，等/回滚未提交事务。
- **724（暂未实现）**：仅分布式；确认两个 key 不同 shard 后 `BEGIN; UPDATE <S>.dist_txn_targets ...; UPDATE ...; COMMIT;` → 跨节点事务、提交延迟、涉及 DN 数 → 停新事务、回滚未提交。
- **725（暂未实现）**：仅使用 GTM 的分布式；高并发极短 724 事务 → GTM/XID/snapshot 或全局事务等待；仅 TPS 高是降级 → 停 worker、回滚未完成/in-doubt 事务。
- **726（暂未实现，C）**：仅分布式 + provider；341 精确过滤一个 CN/DN peer，`delay 150ms 30ms`，不使用任意 `kill -STOP`/cgroup → 该节点变慢、全局尾延迟与节点 wait/network → 删除当前 run qdisc。
- **727（暂未实现，C）**：仅演练集群且目标有健康副本；provider 或 `gs_ctl stop -D <TARGET_DATA_DIR> -m fast` → 节点 Down、仲裁/服务连续性、告警 → `gs_ctl start -D <TARGET_DATA_DIR>` 或 provider 恢复，待节点加入、复制追平、集群健康。
- **728（暂未实现，C）**：同步健康、角色已记录才可 provider 或 `gs_ctl switchover -D <STANDBY_DATA_DIR>` → 连接中断、角色变化、新主可写 → 先保证所有节点健康和复制追平；仅 `restore_original_role=true` 且再次切换安全时才切回，不把健康但角色改变当作遗留故障。

## 维护（801）

**前置 →** `vacuum_targets` 已准备，前台基准负载和维护观测可用；`VACUUM FULL` 必须显式
开启 B 风险许可。**SQL/对象 →** 先对 `<S>.vacuum_targets` UPDATE payload/version 并 DELETE
范围制造 dead tuples，随后运行 `VACUUM` 或 `VACUUM ANALYZE`。**预期症状 →** 必须同时有
maintenance activity 和前台吞吐/延迟变化，单独的 dead tuples 增长不足。**停止/恢复 →**
取消前台与 VACUUM worker；普通 VACUUM 完成没有反向动作，取消时执行一次有界
`VACUUM ANALYZE <S>.vacuum_targets`，最后由 baseline repair 补齐已删除 benchmark 数据。

## 通用恢复检查

`gsbench restore` 应先停止新的 workload、取消 tagged SQL、回滚事务并释放锁；随后先
撤销会阻断控制面的外部网络/节点动作，再按 journal 倒序恢复 GUC、索引、统计、DDL 和
受控数据，最后重新探测拓扑。成功最低条件是：run 无活动会话和等待锁、session-local
参数随断连消失、所有持久 journal 动作已恢复、索引/统计回到基线、provider 无该 run
任务、复制重连并收敛，且分布式 CN/DN/GTM 健康。数据库暂不可连时应重试到
`restore_timeout`，不能过早报告恢复成功。
