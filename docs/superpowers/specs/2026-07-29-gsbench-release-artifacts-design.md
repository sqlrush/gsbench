# gsbench Linux 双架构发布包设计

## 目标

在仓库 `release/` 下提供 gsbench v1.1.0 的 Linux x86_64、Linux ARM64 二进制包、中文安装使用手册、90 场景 Excel 清单和统一 SHA-256 校验文件，并提交公共仓库 `main`。

本任务只生成发布产物和文档，不修改 gsbench 功能代码或版本号。

## 发布目录

```text
release/
├── gsbench-v1.1.0-linux-amd64.tar.gz
├── gsbench-v1.1.0-linux-arm64.tar.gz
├── gsbench-scenarios-v1.1.0.xlsx
├── INSTALL.md
└── SHA256SUMS
```

不提交临时 staging 目录或未压缩的重复二进制。

## 二进制构建

两个二进制都从同一 Git 提交构建：

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
  go build -trimpath -ldflags="-s -w" -o <amd64-output> ./cmd/gsbench

CGO_ENABLED=0 GOOS=linux GOARCH=arm64 \
  go build -trimpath -ldflags="-s -w" -o <arm64-output> ./cmd/gsbench
```

目标：

- `linux/amd64` 对应 x86_64 服务器。
- `linux/arm64` 对应 AArch64/ARM64 服务器。
- `CGO_ENABLED=0`，不依赖目标机 C 运行库。
- `-trimpath` 不记录本机源码绝对路径。
- `-s -w` 去除符号表和 DWARF 调试信息，减小包体。

每个架构包内的顶层目录分别为：

```text
gsbench-v1.1.0-linux-amd64/
gsbench-v1.1.0-linux-arm64/
```

目录内容：

```text
gsbench
configs/gsbench.cfg
INSTALL.md
README.md
docs/scenario-reference.md
docs/environment-lifecycle.md
```

二进制权限必须为 `0755`；配置和文档为 `0644`。归档不能带 macOS 的 `._*`、`.DS_Store` 或扩展属性副文件。

## 安装使用手册

`release/INSTALL.md` 是独立、可复制执行的中文手册，两个压缩包内放同一份文件。内容覆盖：

1. 支持平台、最低前置条件和架构选择。
2. SHA-256 校验和解压。
3. 安装到独立目录或 `/usr/local/bin`。
4. 配置数据库地址、端口、库名、用户和安全的密码环境变量。
5. `scenarios`、`doctor`、`init --dry-run`、`init`、`run`、`status`、`stop`、`restore`。
6. 保留数据的 `cleanup`。
7. 删除 schema 的 `cleanup --data`。
8. 明确禁止 `cleanup --data --dry-run`，因为当前 v1.1.0 仍会实际删除 schema。
9. 5GB、100GB、2TB 示例以及 `--size`、`max_size_gb`、`profile_cap_gb` 当前真实关系。
10. openGauss、集中式 GaussDB、分布式 GaussDB 的适用性差异。
11. 日志位置、常见错误和卸载二进制方法。

手册不提供 `DROP DATABASE`，不包含真实密码、token、本机绝对路径或客户地址。

后台运行只给出通用 `nohup` 示例和可选 systemd 模板说明；故障场景本身仍以有限 `-d` 时长运行，手册不建议在生产实例长期运行。

## Excel 场景清单

文件名：`release/gsbench-scenarios-v1.1.0.xlsx`。

### 工作表：场景清单

必须正好 90 行数据，按三位编号升序。列：

1. 编号
2. 类别
3. 正式名称
4. 中文故障说明
5. 当前状态
6. 风险等级
7. 适用范围
8. 制造方式
9. 观测重点
10. 恢复方式

来源是已经复审通过的 `docs/scenario-reference.md` 主目录，不手工创造第二套状态数据。

格式要求：

- 表头深色底、白色粗体。
- 冻结首行，开启自动筛选。
- 编号显示为三位整数。
- 文本自动换行、顶部对齐，长文本列设置可读列宽。
- `已实现`、`暂未实现` 和风险 A/B/C 使用不同但克制的填充色。
- 不合并数据区域单元格。

### 工作表：锁模式矩阵

列出 520–540：

- 编号
- 正式名称
- Holder 模式
- Waiter 模式
- 冲突说明

锁模式必须与 `internal/gsbench/lock_matrix.go` 一致。

### 工作表：分类统计

包含：

- 八个类别的总场景数、已实现数、延后数。
- 风险 A/B/C 数量。
- 总计 90、已注册 factory 65、延后 25。

统计值使用 Excel 公式或从清单可复核的计数生成，不允许手工填入与主表脱节的数字。

## 校验

发布前必须完成：

1. `go test ./... -count=1` 和 `go vet ./...`。
2. 两个 `go build` 退出码为 0。
3. `file` 显示：
   - amd64：ELF 64-bit x86-64。
   - arm64：ELF 64-bit ARM aarch64。
4. `go version -m` 显示：
   - `GOOS=linux`。
   - 对应 `GOARCH=amd64` 或 `GOARCH=arm64`。
   - `CGO_ENABLED=0`。
5. 二进制中不存在仓库或用户目录绝对路径。
6. 两个 tar.gz 能完整列出和解压，文件权限正确，无 macOS 垃圾文件。
7. Excel 能重新打开，包含三个工作表、90 场景、21 个锁矩阵条目，公式无错误。
8. `SHA256SUMS` 至少覆盖两个 tar.gz、Excel 和 `INSTALL.md`，并能通过 `shasum -a 256 -c`。
9. `git diff --check` 无错误，提交范围只包含批准的设计/计划和 `release/` 产物。

## 发布

将 `release/` 目录及本设计对应的实施计划提交到 `main`，推送 `sqlrush/gsbench` 公共仓库。用户本轮要求的是仓库内发布目录，不额外创建 GitHub Releases 页面或 tag。
