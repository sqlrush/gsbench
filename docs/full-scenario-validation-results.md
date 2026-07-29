# gsbench 90 场景自测结果

## 结论

2026-07-29 在本机 openGauss 集中式测试库完成了目录中 90 个编号的逐项调用：

- `SUCCESS`：59 个。
- `NOT_APPLICABLE`：14 个，均为当前集中式环境不适用的分布式/集群场景。
- `NOT_IMPLEMENTED`：14 个，均为已编目但当前刻意延后的复杂场景。
- `FAILED`：3 个（601、603、604）。三项均已完成源码修复和定向测试，其中 603/604 已用等价 SQL 手工验证计划变化；由于测试规则明确禁止自动恢复前一轮残留，本轮没有执行 `restore`，因此没有把它们改写成 live PASS。

这里的统计只记录最后一次真实 `gsbench run` 结果，不用单元测试或人工推断冒充 live 成功。运行日志、数据库采样和 gstop 采样保存在开发机 `.codex-tmp/gsbench-validation/evidence/`，包含本机连接信息，未提交到公共仓库；每行的 `run_id` 可用于定位原始证据。

## 验证环境

- 产品：openGauss，集中式单实例。
- 连接：本机容器端口 5433。
- 数据 schema：`gsbench_v4`，约 8.2 GB。
- 监控：独立运行 gstop 后台采集，并辅以数据库底层查询。
- 约束：整个自测过程不自动执行 `gsbench restore`；每个场景只发起自己的流量。

## 已修复的公共问题

- 参数化工作 SQL 与无绑定标记的 EXPLAIN 预检 SQL 分离。
- 内存、连接和 SQL worker 加入有界并发、退避、停止超时和首错保留。
- 数值聚合统一转为驱动安全的字符串类型。
- 网络、WAL、硬解析、锁和 VACUUM 场景补齐真实执行结果与停止语义。
- 601/603/604 修复计划候选、统计恢复顺序和扩展统计同会话 ANALYZE。
- 605/606 统一索引列形状，并在恢复/验证时检查真实目录定义。
- 801 不再吞掉异步 VACUUM 的真实执行错误。

## 逐场景结果

| 编号 | 类别 | 场景名 | 最后一次 live 结果 | run_id | 说明 |
|---:|---|---|---|---|---|
| 101 | CPU | `tp_cpu` | SUCCESS | `20260729T131448-3zotu` | 已完成 live 证据采集 |
| 102 | CPU | `ap_cpu` | SUCCESS | `20260729T131609-3t4cl` | 已完成 live 证据采集 |
| 103 | CPU | `mixed_cpu` | SUCCESS | `20260729T131655-7xli` | 已完成 live 证据采集 |
| 201 | 内存 | `memory_workmem_sort` | SUCCESS | `20260729T131401-54953` | 已完成 live 证据采集 |
| 202 | 内存 | `memory_workmem_hash` | SUCCESS | `20260729T131413-23kal` | 已完成 live 证据采集 |
| 203 | 内存 | `memory_sharedbuffer_churn` | SUCCESS | `20260729T134827-4lgpw` | 已完成 live 证据采集 |
| 204 | 内存 | `memory_plancache_growth` | SUCCESS | `20260729T134848-3ovrw` | 已完成 live 证据采集 |
| 205 | 内存 | `memory_session_context_growth` | SUCCESS | `20260729T134858-9eqp7` | 已完成 live 证据采集 |
| 206 | 内存 | `memory_global_cache_pressure` | NOT_IMPLEMENTED | `20260729T124054-25ni3` | 轻量版已编目、暂未实现 |
| 207 | 内存 | `memory_total_pressure` | SUCCESS | `20260729T143907-64jfo` | 已完成 live 证据采集 |
| 208 | 内存 | `memory_retention` | SUCCESS | `20260729T141527-3vsz4` | 已完成 live 证据采集 |
| 209 | 内存 | `memory_oom_guarded` | NOT_IMPLEMENTED | `20260729T124116-499mq` | 轻量版已编目、暂未实现 |
| 301 | I/O 与网络 | `io_sequential_read` | SUCCESS | `20260729T142211-8tnqt` | 已完成 live 证据采集 |
| 302 | I/O 与网络 | `io_random_read` | SUCCESS | `20260729T142231-984i7` | 已完成 live 证据采集 |
| 303 | I/O 与网络 | `io_wal_write` | SUCCESS | `20260729T143934-59zpm` | 已完成 live 证据采集 |
| 304 | I/O 与网络 | `io_temp_spill` | SUCCESS | `20260729T142320-sk35` | 已完成 live 证据采集 |
| 305 | I/O 与网络 | `io_checkpoint_flush` | NOT_IMPLEMENTED | `20260729T124117-5u2r1` | 轻量版已编目、暂未实现 |
| 321 | I/O 与网络 | `network_client_egress` | SUCCESS | `20260729T143951-3ggsl` | 已完成 live 证据采集 |
| 322 | I/O 与网络 | `network_client_ingress` | SUCCESS | `20260729T144006-531vh` | 已完成 live 证据采集 |
| 331 | I/O 与网络 | `network_cn_dn_stream` | NOT_APPLICABLE | `20260729T124118-3b7jq` | 当前集中式环境不适用 |
| 332 | I/O 与网络 | `network_distributed_shuffle` | NOT_APPLICABLE | `20260729T124119-9nxuq` | 当前集中式环境不适用 |
| 333 | I/O 与网络 | `network_distributed_broadcast` | NOT_APPLICABLE | `20260729T124120-7czws` | 当前集中式环境不适用 |
| 341 | I/O 与网络 | `network_latency_injection` | NOT_IMPLEMENTED | `20260729T124122-8mmah` | 轻量版已编目、暂未实现 |
| 342 | I/O 与网络 | `network_packet_loss` | NOT_IMPLEMENTED | `20260729T124123-8hhd7` | 轻量版已编目、暂未实现 |
| 343 | I/O 与网络 | `network_partition` | NOT_IMPLEMENTED | `20260729T124124-698k3` | 轻量版已编目、暂未实现 |
| 401 | 连接池与线程池 | `connection_pool` | SUCCESS | `20260729T132728-9ak1c` | 已完成 live 证据采集 |
| 402 | 连接池与线程池 | `thread_pool` | SUCCESS | `20260729T133008-352v0` | 已完成 live 证据采集 |
| 403 | 连接池与线程池 | `connection_churn` | SUCCESS | `20260729T133204-60wd5` | 已完成 live 证据采集 |
| 404 | 连接池与线程池 | `threadpool_queue` | SUCCESS | `20260729T142059-9wajf` | 已完成 live 证据采集 |
| 405 | 连接池与线程池 | `pooler_cn_dn_pressure` | NOT_APPLICABLE | `20260729T124125-3lp4u` | 当前集中式环境不适用 |
| 501 | 锁与并发 | `lock_row_chain` | SUCCESS | `20260729T130618-twul` | 已完成 live 证据采集 |
| 502 | 锁与并发 | `lock_table_exclusive` | SUCCESS | `20260729T130955-3euqx` | 已完成 live 证据采集 |
| 503 | 锁与并发 | `lock_ddl_wait` | SUCCESS | `20260729T131000-4yer3` | 已完成 live 证据采集 |
| 504 | 锁与并发 | `lock_deadlock` | SUCCESS | `20260729T131004-50pc2` | 已完成 live 证据采集 |
| 505 | 锁与并发 | `lock_ddl_blocks_dml` | SUCCESS | `20260729T131006-5abp3` | 已完成 live 证据采集 |
| 506 | 锁与并发 | `lock_select_blocks_ddl` | SUCCESS | `20260729T131011-3ylep` | 已完成 live 证据采集 |
| 507 | 锁与并发 | `lock_vacuum_blocks_ddl` | NOT_IMPLEMENTED | `20260729T124126-55dz` | 轻量版已编目、暂未实现 |
| 508 | 锁与并发 | `lock_ddl_blocks_vacuum` | SUCCESS | `20260729T131357-677ei` | 已完成 live 证据采集 |
| 509 | 锁与并发 | `lock_createindex_blocks_dml` | SUCCESS | `20260729T131016-751a0` | 已完成 live 证据采集 |
| 510 | 锁与并发 | `lock_dml_blocks_createindex` | SUCCESS | `20260729T131021-2heo0` | 已完成 live 证据采集 |
| 511 | 锁与并发 | `lock_distributed_ddl_global` | NOT_APPLICABLE | `20260729T124127-952mb` | 当前集中式环境不适用 |
| 512 | 锁与并发 | `lock_distributed_txn_chain` | NOT_APPLICABLE | `20260729T124128-41ll2` | 当前集中式环境不适用 |
| 520 | 锁与并发 | `lockmode_accessshare_accessexclusive` | SUCCESS | `20260729T132135-19c94` | 已完成 live 证据采集 |
| 521 | 锁与并发 | `lockmode_rowshare_exclusive` | SUCCESS | `20260729T132138-7duz` | 已完成 live 证据采集 |
| 522 | 锁与并发 | `lockmode_rowshare_accessexclusive` | SUCCESS | `20260729T132141-4uvvf` | 已完成 live 证据采集 |
| 523 | 锁与并发 | `lockmode_rowexclusive_share` | SUCCESS | `20260729T132145-5u4x7` | 已完成 live 证据采集 |
| 524 | 锁与并发 | `lockmode_rowexclusive_sharerowexclusive` | SUCCESS | `20260729T132148-56wbf` | 已完成 live 证据采集 |
| 525 | 锁与并发 | `lockmode_rowexclusive_exclusive` | SUCCESS | `20260729T132151-7fttd` | 已完成 live 证据采集 |
| 526 | 锁与并发 | `lockmode_rowexclusive_accessexclusive` | SUCCESS | `20260729T132154-2s6vh` | 已完成 live 证据采集 |
| 527 | 锁与并发 | `lockmode_shareupdateexclusive_self` | SUCCESS | `20260729T132158-6axbg` | 已完成 live 证据采集 |
| 528 | 锁与并发 | `lockmode_shareupdateexclusive_share` | SUCCESS | `20260729T132201-5qn6k` | 已完成 live 证据采集 |
| 529 | 锁与并发 | `lockmode_shareupdateexclusive_sharerowexclusive` | SUCCESS | `20260729T132204-vg7c` | 已完成 live 证据采集 |
| 530 | 锁与并发 | `lockmode_shareupdateexclusive_exclusive` | SUCCESS | `20260729T132207-27n5s` | 已完成 live 证据采集 |
| 531 | 锁与并发 | `lockmode_shareupdateexclusive_accessexclusive` | SUCCESS | `20260729T132210-7i5on` | 已完成 live 证据采集 |
| 532 | 锁与并发 | `lockmode_share_sharerowexclusive` | SUCCESS | `20260729T132214-4b5uj` | 已完成 live 证据采集 |
| 533 | 锁与并发 | `lockmode_share_exclusive` | SUCCESS | `20260729T132217-4xdpm` | 已完成 live 证据采集 |
| 534 | 锁与并发 | `lockmode_share_accessexclusive` | SUCCESS | `20260729T132220-26ted` | 已完成 live 证据采集 |
| 535 | 锁与并发 | `lockmode_sharerowexclusive_self` | SUCCESS | `20260729T132223-5o594` | 已完成 live 证据采集 |
| 536 | 锁与并发 | `lockmode_sharerowexclusive_exclusive` | SUCCESS | `20260729T132227-61rir` | 已完成 live 证据采集 |
| 537 | 锁与并发 | `lockmode_sharerowexclusive_accessexclusive` | SUCCESS | `20260729T132230-9xoer` | 已完成 live 证据采集 |
| 538 | 锁与并发 | `lockmode_exclusive_self` | SUCCESS | `20260729T132233-oy3h` | 已完成 live 证据采集 |
| 539 | 锁与并发 | `lockmode_exclusive_accessexclusive` | SUCCESS | `20260729T132236-6droi` | 已完成 live 证据采集 |
| 540 | 锁与并发 | `lockmode_accessexclusive_self` | SUCCESS | `20260729T132240-9te18` | 已完成 live 证据采集 |
| 601 | 执行计划 | `planchange_stats_target` | FAILED | `20260729T144252-7kxiu` | 源码已修复，待用户显式 restore 后复测 |
| 602 | 执行计划 | `planchange_index_unusable` | SUCCESS | `20260729T144413-3zxgd` | 已完成 live 证据采集 |
| 603 | 执行计划 | `planchange_stats_ndistinct` | FAILED | `20260729T144430-5zoo2` | 源码已修复，待用户显式 restore 后复测 |
| 604 | 执行计划 | `planchange_stats_extended` | FAILED | `20260729T144704-3rt6k` | 源码已修复，待用户显式 restore 后复测 |
| 605 | 执行计划 | `planchange_index_drop` | SUCCESS | `20260729T144754-27ca3` | 已完成 live 证据采集 |
| 606 | 执行计划 | `planchange_index_shape` | SUCCESS | `20260729T144813-62cu2` | 已完成 live 证据采集 |
| 621 | 执行计划 | `hardparse_literal_flood` | SUCCESS | `20260729T142554-qgpk` | 已完成 live 证据采集 |
| 622 | 执行计划 | `hardparse_unprepared` | SUCCESS | `20260729T142626-1unh7` | 已完成 live 证据采集 |
| 623 | 执行计划 | `hardparse_force_custom` | SUCCESS | `20260729T142641-1r9rv` | 已完成 live 证据采集 |
| 624 | 执行计划 | `hardparse_session_churn` | SUCCESS | `20260729T150223-1g9ez` | 已完成 live 证据采集 |
| 625 | 执行计划 | `hardparse_ddl_invalidation` | SUCCESS | `20260729T144137-7s4xx` | 已完成 live 证据采集 |
| 626 | 执行计划 | `hardparse_gpc_bypass` | NOT_IMPLEMENTED | `20260729T124129-1h307` | 轻量版已编目、暂未实现 |
| 701 | 主备/集群架构 | `replication_wal_pressure` | NOT_IMPLEMENTED | `20260729T124130-7h99z` | 轻量版已编目、暂未实现 |
| 702 | 主备/集群架构 | `replication_sync_commit_block` | NOT_IMPLEMENTED | `20260729T124132-59z8p` | 轻量版已编目、暂未实现 |
| 703 | 主备/集群架构 | `replication_replay_delay` | NOT_IMPLEMENTED | `20260729T124133-9hk2r` | 轻量版已编目、暂未实现 |
| 704 | 主备/集群架构 | `replication_standby_read_conflict` | NOT_IMPLEMENTED | `20260729T124134-4agz5` | 轻量版已编目、暂未实现 |
| 705 | 主备/集群架构 | `replication_network_delay` | NOT_IMPLEMENTED | `20260729T124135-3ys4m` | 轻量版已编目、暂未实现 |
| 706 | 主备/集群架构 | `replication_network_partition` | NOT_IMPLEMENTED | `20260729T124136-2jkwv` | 轻量版已编目、暂未实现 |
| 721 | 主备/集群架构 | `cluster_data_skew` | NOT_APPLICABLE | `20260729T124137-9yjwn` | 当前集中式环境不适用 |
| 722 | 主备/集群架构 | `cluster_cn_hotspot` | NOT_APPLICABLE | `20260729T124138-32t2n` | 当前集中式环境不适用 |
| 723 | 主备/集群架构 | `cluster_dn_hotspot` | NOT_APPLICABLE | `20260729T124139-8irhi` | 当前集中式环境不适用 |
| 724 | 主备/集群架构 | `cluster_cross_shard_txn` | NOT_APPLICABLE | `20260729T124140-b5vo` | 当前集中式环境不适用 |
| 725 | 主备/集群架构 | `cluster_gtm_pressure` | NOT_APPLICABLE | `20260729T124142-8w61i` | 当前集中式环境不适用 |
| 726 | 主备/集群架构 | `cluster_partial_node_slow` | NOT_APPLICABLE | `20260729T124143-6o0fs` | 当前集中式环境不适用 |
| 727 | 主备/集群架构 | `cluster_node_failure` | NOT_APPLICABLE | `20260729T124144-6yno7` | 当前集中式环境不适用 |
| 728 | 主备/集群架构 | `cluster_switchover` | NOT_APPLICABLE | `20260729T124145-4tlmh` | 当前集中式环境不适用 |
| 801 | 维护操作 | `vacuum_pressure` | SUCCESS | `20260729T150832-nqcd` | 已完成 live 证据采集 |

## 结果口径

- `SUCCESS`：最后一次 live 运行返回成功，且保存了场景证据。
- `NOT_APPLICABLE`：当前集中式环境不符合场景适用拓扑。
- `NOT_IMPLEMENTED`：编号和定义存在，但轻量版本没有注册 factory。
- `FAILED（源码已修复，待显式恢复后复测）`：最后一次 live 结果仍失败；源码修复通过单元、race 和 vet，但没有违反规则自动清理数据库残留后重跑。
