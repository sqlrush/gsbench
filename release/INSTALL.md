# gsbench v1.1.0 Linux 安装与使用手册

`gsbench` 用于 openGauss/GaussDB 的受控故障与压力场景演练。仅在非生产实例或已批准的压测窗口执行；执行前确认目标的容量、变更窗口和恢复责任人。数据集操作只针对配置中的 `data.schema`，不操作整个数据库。

## 1. 支持的平台

发布包只支持 64 位 Linux：

- `linux/amd64`：x86_64；
- `linux/arm64`：AArch64/ARM64。

目标数据库必须是受支持的 openGauss 或 GaussDB。需要能连接目标数据库的网络、账户和相应权限；`doctor` 会报告探测到的产品、拓扑、节点、能力和场景适用性。不要以 `doctor` 代替容量审批或变更审批。

本版本支持本地或远程集中式目标的已验证容量检查：本地端点检查服务器的 `data_directory`，远程集中式端点要求默认 tablespace 有有限的 `spcmaxsize` 配额。分布式 GaussDB 的真实初始化仍不可用，直到接入经过验证的每个 primary DN 容量与物理大小 provider；分布式 `init --dry-run` 可以显示计划和不可用状态，但不能证明可实际写入。

## 2. 选择架构

在目标 Linux 主机上确认机器架构：

```bash
uname -m
```

选择对应归档：

| `uname -m` 输出 | 归档 |
| --- | --- |
| `x86_64` | `gsbench-v1.1.0-linux-amd64.tar.gz` |
| `aarch64` 或 `arm64` | `gsbench-v1.1.0-linux-arm64.tar.gz` |

其他值不在此发布包的支持范围内。

## 3. 校验 SHA-256

将所选归档和随发布提供的 `SHA256SUMS` 放在同一目录。只下载一个架构归档时，仅校验该归档对应的一行；不要对缺少其他发布文件的目录执行全量校验。

amd64 归档：

```bash
grep '  gsbench-v1.1.0-linux-amd64.tar.gz$' SHA256SUMS > gsbench-selected.sha256 && \
  sha256sum -c gsbench-selected.sha256 && \
  rm -f gsbench-selected.sha256
```

arm64 归档：

```bash
grep '  gsbench-v1.1.0-linux-arm64.tar.gz$' SHA256SUMS > gsbench-selected.sha256 && \
  sha256sum -c gsbench-selected.sha256 && \
  rm -f gsbench-selected.sha256
```

两种情况都必须只输出所选归档的 `OK`。`&&` 确保 `SHA256SUMS` 中缺少相应摘要行时不会继续校验；若校验失败，临时文件会保留供检查，可在确认后手动删除。只有在已下载 `SHA256SUMS` 列出的**全部**发布文件时，才执行全量校验：

```bash
sha256sum -c SHA256SUMS
```

每个文件都必须输出 `OK` 才继续。若系统没有 `sha256sum`，请使用操作系统提供的等效 SHA-256 校验工具比较发布的摘要。

## 4. 解压

在下载目录执行与架构匹配的一条命令：

```bash
tar -xzf gsbench-v1.1.0-linux-amd64.tar.gz
```

```bash
tar -xzf gsbench-v1.1.0-linux-arm64.tar.gz
```

归档会解出一个以版本和架构命名的顶层目录，内含 `gsbench`、`configs/gsbench.cfg`、本手册、README 和完整场景/生命周期说明。下面的命令在该解压目录中执行。

## 5. 安装目录

不要以 root 身份运行基准或把配置、日志与二进制混在系统目录中。下面示例假定管理员已创建并交给当前操作者维护 `/opt/gsbench`；仅此准备动作可能需要管理员执行：

```bash
sudo install -d -o "$USER" -g "$(id -g)" /opt/gsbench
```

随后由普通用户安装二进制和发布配置：

```bash
install -m 0755 gsbench /opt/gsbench/gsbench
install -d /opt/gsbench/configs
install -m 0644 configs/gsbench.cfg /opt/gsbench/configs/gsbench.cfg
cd /opt/gsbench
```

配置不编入二进制。保留配置文件在受控目录中，并限制其权限；例如配置中若启用了其他本地凭据来源，先自行检查其内容：

```bash
chmod 600 configs/gsbench.cfg
```

如需让二进制在 `PATH` 中可用，可由管理员选择建立符号链接或复制；配置仍应显式通过 `-c` 指定：

```bash
sudo ln -sf /opt/gsbench/gsbench /usr/local/bin/gsbench
```

或：

```bash
sudo install -m 0755 /opt/gsbench/gsbench /usr/local/bin/gsbench
```

如果不希望使用系统路径，也可以保留解压目录并始终从其中运行 `./gsbench`。本手册后续示例使用 `./gsbench`，以便配置路径清晰且可复制。

## 6. 数据库配置

编辑 `configs/gsbench.cfg` 的 `[database]` 节，设置目标的 `host`、`port`、`database`、`user` 和所需的 `sslmode`。同时检查：

- `[data] schema` 是专用于基准的安全 SQL 标识符；默认值为 `gsbench`。
- `max_size_gb` 是**未传 `--size` 时**的默认数据集大小；发布默认值是 5。
- `min_free_disk_percent` 必须为 10–90，并保留目标存储的可用空间。
- `capacity_provider = auto` 与 `physical_size_provider = auto` 保持默认，除非已有经过验证的提供方实现。

配置选择优先级是 `-c`/`--config`、`GSBENCH_CONFIG`、当前目录的 `gsbench.cfg`、`./configs/gsbench.cfg`。为避免误用配置，以下操作均明确使用 `-c configs/gsbench.cfg`。

`--size` 仅可用于 `init`，格式为 `1GB` 到 `2TB`（最多两位小数），并且会覆盖 `data.max_size_gb`。`safety.profile_cap_gb` 虽然会被读取，但 v1.1.0 **不会强制执行**它；不要把它当作实际容量限制。硬上限是 2TB，且仍必须通过目标数据库的已验证容量和预留空闲空间检查。

## 7. 密码环境变量

发布配置默认从 `database.password_env` 指定的 `GSBENCH_PASSWORD` 读取。密码只通过环境变量提供，不要把真实密码写入配置、命令历史、版本库或服务单元：

```bash
export GSBENCH_PASSWORD='replace-with-test-database-password'
```

仅在当前受控 shell 会话中导出该变量；完成操作后可用 `unset GSBENCH_PASSWORD` 清除它。

## 8. Doctor 预检

先列出可用场景，再进行只读预检：

```bash
./gsbench scenarios
./gsbench doctor -c configs/gsbench.cfg
```

确认目标受支持、预期拓扑和节点正确，且所选场景显示为可用或符合预期的受限状态。`doctor` 成功不表示初始化已经满足容量条件；真实 `init` 会再次检查容量与物理大小。

## 9. 初始化数据集

从发布默认的 5GB 开始，先只显示计划：

```bash
./gsbench init -c configs/gsbench.cfg --size 5GB --dry-run
```

查看 `available_for_data_bytes` 和 `capacity_status`；容量不可用的 dry-run 只生成计划，不能作为可写入证明。确认后执行真实初始化：

```bash
./gsbench init -c configs/gsbench.cfg --size 5GB
```

`init` 会创建或验证基准 schema、表和索引；重跑同一或更大目标会从已提交批次的高水位继续，不会缩小现有数据。实际完成应以真实命令的 `init SUCCESS`、无错误和日志中的最终物理大小为准。

需要更大规模时，先完成容量审批和验证，再使用明确目标。例如：

```bash
./gsbench init -c configs/gsbench.cfg --size 100GB --dry-run
./gsbench init -c configs/gsbench.cfg --size 100GB
```

2TB 是 CLI 硬上限，不是容量保证：

```bash
./gsbench init -c configs/gsbench.cfg --size 2TB --dry-run
./gsbench init -c configs/gsbench.cfg --size 2TB
```

对于分布式目标，当前版本没有经验证的 per-primary-DN provider 接线，因此不要尝试真实 `init`；等待提供方接入后再执行。无论规模大小，都不要用 `profile_cap_gb` 替代外部审批和已验证容量/空闲空间检查。

## 10. 运行、状态与停止

初始化完成后，先对场景 101 做预演，再开始有限时长的真实运行：

```bash
./gsbench run -c configs/gsbench.cfg -s 101 -d 1m --dry-run
./gsbench run -c configs/gsbench.cfg -s 101 -d 1m
./gsbench status -c configs/gsbench.cfg
```

`-d` 是整个工作负载的时长（ramp 加 hold），不是仅 hold 时长。真实运行会输出 run ID；可用它精确查询或停止指定运行：

```bash
./gsbench status -c configs/gsbench.cfg --run-id RUN_ID
./gsbench stop -c configs/gsbench.cfg --run-id RUN_ID
```

省略 `--run-id` 时，`stop` 和 `restore` 面向所有可恢复运行。新运行不会自动恢复先前残留状态：开始新的运行或进行人工变更前，先检查 `status`，必要时先恢复。

## 11. 恢复与清理

运行后先预览恢复，再实际恢复。恢复会处理带标签会话和未解决的恢复 journal，同时保留 benchmark 数据：

```bash
./gsbench restore -c configs/gsbench.cfg --dry-run
./gsbench restore -c configs/gsbench.cfg
```

若要停止/恢复残留状态但保留 schema、表和数据，使用不带 `--data` 的 cleanup：

```bash
./gsbench cleanup -c configs/gsbench.cfg --dry-run
./gsbench cleanup -c configs/gsbench.cfg
```

### 删除 benchmark schema：需单独确认

只在已完成 `status`、`restore --dry-run`、真实 `restore`，并已通过只读核验确认 `data.schema` 正是允许删除的基准 schema 后，才能获得明确批准并执行一次：

```bash
./gsbench cleanup -c configs/gsbench.cfg --data
```

**禁止执行 `cleanup --data --dry-run`。** v1.1.0 即使为 stop/restore 使用 dry-run，仍会实际删除 `data.schema`；它不是安全预演。`cleanup --data` 只删除配置的 benchmark schema 及其对象，之后必须重新 `init` 才能再次运行。

## 12. 后台执行

仅对已有批准窗口内的有限 `-d` 时长运行使用后台方式；不要在生产实例长期运行故障场景。以下示例将 shell 输出单独保存，程序对会产生文件日志的命令还会在当前工作目录创建 `logs/gsbench_<run-id>.log`：

```bash
nohup ./gsbench run -c configs/gsbench.cfg -s 101 -d 10m \
  > gsbench-run.out 2>&1 &
```

记录后台进程 ID 和 gsbench 输出的 run ID。完成后先执行 `status`，再按第 11 节执行恢复。需要由 systemd 管理时，使用组织已审核的服务单元，并将其 `ExecStart` 限定为明确的 `-c`、场景和有限 `-d`；不要将密码写进单元文件。

## 13. 升级与卸载

升级前先确认没有活动或待恢复运行：执行 `status`，必要时执行第 11 节的恢复。解压新版本、校验摘要，并以新二进制替换 `/opt/gsbench/gsbench`；保留并审查现有配置，不要直接覆盖已经为目标环境修改过的 `configs/gsbench.cfg`。随后重新执行 `scenarios`、`doctor` 和一次 `init --dry-run`。

卸载只移除二进制、发布文档和本地日志；如果仍保留基准数据，则保留数据库中的 schema。若要移除基准 schema，只能遵循第 11 节的独立确认步骤。删除系统路径中的可选链接或复制二进制时，请由拥有相应权限的管理员操作。

## 14. 故障排查

| 现象 | 处理 |
| --- | --- |
| `benchmark schema is not initialized` | 先执行 `init --dry-run`，确认计划与容量后执行真实 `init`。 |
| `doctor` 显示不支持或场景不可用 | 核对目标产品、拓扑、节点和场景要求；不要以其他场景替代预期场景。 |
| 容量 provider 不可用或真实 init 被拒绝 | 本地端点应能读取服务器 `data_directory`；远程集中式目标需要有限 tablespace 配额。分布式真实 init 目前缺少每个 primary DN 的已验证 provider 接线。 |
| 容量检查失败或初始化中断 | 保留空间不足。释放空间或降低目标后重跑 `init`；它会从已提交高水位继续。 |
| 误以为 `profile_cap_gb` 能限制 `--size` | 它在 v1.1.0 中不强制执行。用外部审批、2TB 上限和已验证容量/空闲空间检查控制风险。 |
| 有 stale run、带标签会话或等待锁 | 先运行 `status`，再运行 `restore --dry-run` 和 `restore`；必要时针对 run ID 执行 `stop`。 |
| 需要查看执行记录 | 检查当前目录下的 `logs/` 和 shell 输出文件；敏感信息不应写入命令行、配置或日志。 |
