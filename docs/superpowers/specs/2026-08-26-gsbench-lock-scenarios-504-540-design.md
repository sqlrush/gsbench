# gsbench 锁场景 504–540 深化设计

## 范围

本批次逐一优化并公开 504–510、520–540。511/512 继续保持未实现，也不进入帮助、说明或可运行场景列表。

已逐一优化的锁场景集合为 501–510、520–540。只有这个集合可以出现在 `gsbench help`、`gsbench help locks`、`gsbench help <code>`、`gsbench run <code> --help` 和 `gsbench scenarios`。内部总目录仍保留其他场景身份，未优化场景也仍可按原有工厂直接运行，但不通过发现型帮助接口宣传。

## 用户接口

- `--sessions` 对 504 表示全部死锁参与会话，必须是 2–10 的偶数，产生 `sessions/2` 个使用独立数据行的死锁对。
- `--sessions` 对 505–510、520–540 表示一个 holder 加 `sessions-1` 个 waiters，最小为 2。
- `--sessions` 对 507 不包含临时 gate：`sessions=2` 表示一个普通 VACUUM 和一个 DDL waiter，峰值另有一个短暂 gate 会话。
- 多场景并行运行时，`--sessions` 分别应用到每个场景，不是全命令共享总数。
- 504 的 `--duration` 是死锁建立及检测上限，全部 pair 获得 `40P01` 后立即结束。
- 505–510、520–540 的 `--duration` 是直接等待边建立后的保持时间。
- 507 的 `--duration` 是 VACUUM 持有 SUE 且 DDL 等待 AX 的保持时间；VACUUM 提前完成必须失败，不能消费 gate 阶段的旧证据。

场景级配置键为：

- `scenario.lock_deadlock.sessions`
- `scenario.lock_ddl_blocks_dml.sessions`
- `scenario.lock_select_blocks_ddl.sessions`
- `scenario.lock_vacuum_blocks_ddl.sessions`
- `scenario.lock_ddl_blocks_vacuum.sessions`
- `scenario.lock_createindex_blocks_dml.sessions`
- `scenario.lock_dml_blocks_createindex.sessions`
- `scenario.lock_mode_matrix.sessions`

这些配置默认都是 2。CLI `--sessions` 覆盖所有选中的、支持 sessions 的已优化锁场景。

## 场景实现

504 为一次性确定性死锁。每对事务使用不同的两行；先建立 A→B 的第一条等待边，再发起 B→A，要求两边等待证据和恰好一个 `40P01` victim。所有事务最后回滚。

505 使用一个未提交 `ALTER TABLE ADD COLUMN` holder 阻塞多个 UPDATE。506 使用一个显式 SELECT 事务阻塞多个使用唯一列名的 ALTER；第一个 waiter 直接执行 ALTER，后续同表 DDL 事务先请求 ALTER 所需的 AX，再在获锁后执行自己的唯一 ALTER，避免前一个已排队 AX 把后续 ALTER 卡在关系打开阶段的 AS。508 使用真实未提交 ALTER 持有 AX，阻塞多个普通 VACUUM，不用 `LOCK TABLE` 冒充 DDL；Og5 上真实 VACUUM 先在关系打开阶段请求 AS，因此场景验证实际的 AX→AS 直接边，抽象的 AX↔SUE 冲突由 531 覆盖。509 将普通 CREATE INDEX 放入显式未提交事务，使用其 Share 锁阻塞 UPDATE。510 使用未提交 UPDATE 阻塞多个显式事务中的、名字唯一的 CREATE INDEX。所有 DDL 都不提交，断连即由数据库回滚。

520–540 继续以事务内 `LOCK TABLE` 准确制造八级表锁冲突；一个 holder 对多个同模式 waiter，每个 waiter 都必须出现直接等待边。

## 507

`gsbench init` 创建固定小表 `vacuum_hold_targets`，不复用面向 801 的可扩展 `vacuum_targets`。每次 507 Prepare 在单个事务中 TRUNCATE、装载固定数量宽行并执行两轮 UPDATE，提交后得到确定的 dead tuples。中断 Prepare 会自动回滚；下一次运行无条件重建，因此 Ctrl+C 后不做后台数据清理。

507 使用三个角色：gate、vacuum、DDL waiter。gate 先在事务中持有 Share；它允许 VACUUM 的关系打开 AS 通过，但会把随后的 SUE 排队。VACUUM 会话设置 session-local `vacuum_cost_delay` 与 `vacuum_cost_limit` 后排队；DDL 随后排队。确认顺序后释放 gate，清空 gate 阶段证据，只接受 VACUUM 已获 SUE 且 DDL 的 AX 直接等待 VACUUM 的证据。成本参数只作用于 VACUUM 会话，不暴露为用户参数。

## Ctrl+C

本批次不引入 guardian。所有持久 DDL/DML 都位于未提交事务；普通 VACUUM 的维护结果无需逆向。收到 Ctrl+C 后不等待常规 Stop/Restore，运行快速返回，让进程退出关闭所有测试连接。正常 duration 结束仍执行 waiter-first 的 Stop，并验证本 run 的 tagged sessions 和 locks 为零。

## 验证

- CLI 测试覆盖帮助路由、优化场景可见性、511/512 隐藏、sessions 的逐场景含义和非法组合。
- 配置测试覆盖新键、默认值、504 偶数及上限。
- 锁拓扑单元测试覆盖每个场景产生的 holder、waiter、唯一 DDL 名和请求会话计数。
- 507 单元测试覆盖小表 SQL、gate 顺序、session-local VACUUM 参数和 gate 证据隔离；数据库实测作为后续现场验证，不伪造成功。
- 最小完成验证为 `go test ./internal/gsbench` 和 `go test ./cmd/gsbench`；沙箱禁止本地监听时记录对应既有测试限制。
