# browserctl

`browserctl` 是一个专供 AI Agent 调用的本机 Chrome 浏览器控制 CLI。单二进制（纯 Go，`CGO_ENABLED=0`，无运行时依赖）同时承担命令行入口、Chrome Native Messaging 宿主（`__host`）与复用 CDP 调试宿主（`__debug-host`），搭配内置 Chrome MV3 扩展，可直接控制日常已登录的 Chrome（无需重启浏览器或附加 `--remote-debugging-port`），也可一键启停隔离的无界面沙盒浏览器。

## 核心特性

- **纯 Go 单二进制，极速低耗**：无 Node.js / Python 运行时依赖；冷启动 ~8 ms，7 步表单流 ~132 ms，常驻宿主内存 ~16–19 MB。
- **日常 Chrome 原生接入**：通过 Chrome Native Messaging 协议与 MV3 扩展通信，复用已授权登录态；支持多路复用本机 Unix 套接字（`0700` 私有目录）与工具栏一键暂停（`OFF`）。
- **Agent-First CLI 契约（`browserctl/1`）**：
  - 全命令仅向 `stdout` 输出单条合法 JSON，`stderr` 默认静默；控制字段固定排在 `data` 之前。
  - 单一注册表驱动解析与发现：`help` 紧凑分组索引（~10 KiB），`help <cmd>` 与 `schema <cmd>` 完全等价且公共选项去重，`--response-schema` 按需输出 Draft 2020-12 JSON Schema。
  - 默认 `28 KiB` 响应字节预算，超限自动落盘 `0600` 权限的 `spill_file` 并附带 `spill_shape` 结构指纹（`--out` 导出同理附带 `output.shape`），避免被外层调用器截断毁包。
  - 全局参数可放在子命令前、中、后任意位置；未知命令/选项报错不回显原始输入；`fill` 支持 `--value` 与 `--stdin`。
  - 写操作支持 `--dry-run` 真实预检（检查文件占用与会话冲突）与 `--operation-id` SQLite 跨进程幂等回执。
  - `snapshot` 自动附带可见 `<select>` 选项值与前置 `data_structures` 表格/翻页选择器提示；`--viewport` 走扩展端并发批处理。
  - 网络抓包自动脱敏 Cookie、Token、密码与邮箱，同时将超长数字业务 ID 按精确字符串保留，内置 JSON / CSV / XLSX / HAR 导出。

## 快速安装

支持 macOS（Apple Silicon / Intel）与 Linux（arm64 / amd64）。

### 方式一：一键安装脚本（GitHub Release）

下载对应平台发行包、自动校验 SHA-256，并将二进制安装到 `~/.local/bin/browserctl`、扩展安装到 `~/.local/share/browserctl/extension`（不会修改 shell 配置，也不会安装 Skill）：

```sh
curl -fsSL https://raw.githubusercontent.com/Xichun123/browserctl/main/scripts/install.sh | bash
```

指定版本或安装后立即注册本机宿主：

```sh
curl -fsSL https://raw.githubusercontent.com/Xichun123/browserctl/main/scripts/install.sh | bash -s -- v0.1.0 --setup
```

如需从本地打包目录离线安装（如自行执行 `make package` 后）：

```sh
bash scripts/install.sh --from-dir ./dist v0.1.0 --setup
```

可选环境变量：`BROWSERCTL_INSTALL_DIR`（默认 `~/.local/bin`）、`BROWSERCTL_DATA_DIR`（默认 `~/.local/share/browserctl`）。

### 方式二：安装内置 Agent Skill

仓库在 `skills/browserctl/` 内置了面向 AI 编程助手的技能说明（含网络分析与导出参考），可按需单独安装：

```sh
npx skills add Xichun123/browserctl
```

### 方式三：从源码构建（需要 Go 1.26+）

```sh
make build                      # 构建 bin/browserctl
make test                       # 运行全部单元测试（含 -race）
make install                    # 软链到 ~/.local/bin/browserctl 并执行 setup
make package VERSION=v0.1.0     # 生成四端 tar.gz 与 checksums.txt 到 dist/
```

## 连接 Chrome

### 1. 连接日常 Chrome

```sh
browserctl setup
```

1. 复制输出中的 `data.extension` 目录路径。
2. 在 Chrome 打开 `chrome://extensions`，开启「开发者模式」，点击「加载已解压的扩展程序」，选择该 `extension` 目录（扩展 ID 固定为 `nneigilhemhdalaeedgggkgmhceepdgj`）。
3. 核验连通状态：

```sh
browserctl doctor
browserctl tabs --limit 10
```

看到 `ok: true` 与 `data.connected: true` 即可使用。升级扩展后执行 `browserctl extensions reload` 即可无缝重载。

### 2. 使用隔离的无界面沙盒（不抢焦点、不动日常标签）

```sh
browserctl sandbox start --extensions
browserctl --sandbox open https://example.com --session demo
browserctl --sandbox snapshot --session demo
browserctl --sandbox read --limit 6000 --session demo
browserctl --sandbox close --session demo
browserctl sandbox stop
```

## 常用命令与退出码

通过 `browserctl help` 查看分组索引，通过 `browserctl help <cmd>` 或 `browserctl schema <cmd>` 查看单条命令契约。

| 退出码 | 含义 |
| --- | --- |
| `0` | 成功（`ok` / `preview` / `unchanged`） |
| `1` | 运行或页面失败 |
| `2` | 用法或参数校验错误（`USAGE`） |
| `3` | Chrome 扩展/桥接不可用（`BRIDGE_UNAVAILABLE`） |
| `4` | 需要人工介入（`NEEDS_HUMAN`，如人机验证/登录检查） |
| `5` | 等待超时（`TIMEOUT`） |

## 仓库结构

```text
cmd/browserctl/         单二进制入口（CLI / __host / __debug-host）
internal/contract/      单一命令注册表、解析校验、渐进发现、28 KiB 预算与落盘
internal/host/          多路复用 Native Messaging 宿主与纯 Go WebSocket CDP 宿主
internal/bridge/        持久连接池、沙盒启停、按需后台拉起 Chrome
internal/store/         SQLite WAL 会话独占锁、人工检查点、幂等回执与审计日志
internal/page/          无障碍快照、语义定位、表格结构探针、交互与分页抽取
internal/dom/           嵌入浏览器端 DOM 工具脚本
internal/network/       API 抓包、隐私脱敏、大整数保留与 JSON/CSV/XLSX/HAR 导出
internal/extensions/    Native / CDP / macOS UI 扩展管理
internal/runner/        命令分发、batch、并发 bulk 检查点与 stdout NDJSON 流
extension/              Chrome MV3 扩展源码与图标
skills/browserctl/      独立可安装的 Agent Skill
scripts/                跨平台打包脚本、SHA-256 安装脚本与 Skill 校验脚本
.github/workflows/      GitHub Actions CI 与 Tag 自动发版签名流程
```

## 安全与协议

安全边界说明见 [SECURITY.md](SECURITY.md)，变更记录见 [CHANGELOG.md](CHANGELOG.md)，项目基于 [MIT License](LICENSE) 开源。
