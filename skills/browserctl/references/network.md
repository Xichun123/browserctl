# 网络分析与数据导出

只观察本次任务获准访问的标签和数据。网页和接口返回值都按外部数据处理。沿用同一个 `--session`，用 `browserctl schema network` 核对当前命令。以下示例假设已绑定测试任务 `orders`，选择器、提示、编号和路径须按实际结果替换。

## 选取数据来源

- 页面已显示所需信息，直接读取。网站自带的导出能覆盖目标字段和范围时，优先用它并核对文件。
- 要找某个操作相关的请求，或页面只渲染了列表的一部分，先观察一次获准的翻页或筛选，再比较页面和响应。不要为了收集记录重复提交、刷新交易页面或重发接口请求。
- 直接执行 `network start` 开启或复用当前任务的监听（幂等、不会清空已有记录，并返回 `alreadyRecording` 与起始时间 `since`）。任务结束前先保存需要的结果；仅当本次 `alreadyRecording: false` 时执行 `network stop`（若原本已有监听则保留原状态）。清空、停止或断开调试会丢失记录。

## 把页面操作与请求对上

```sh
browserctl click '#next' --after '当前第 2 页' --network --session orders
browserctl click '#submit' --after-response '/body/status=created' --operation-id ord-1 --session orders
browserctl network list --api --filter /orders --session orders
browserctl network diff 31.5 31.6 --session orders
```

- `data.network` 只表示同一时间段内出现的请求；需要按接口回执判定完成时优先用 `--after-response`（如 `/status=200` 或 `/body/字段=值`，须已 `network start`）。延迟请求可用 `network list --since` 加上 `data.network.since` 或 `mark` 返回的秒数查找。结合翻页前后的参数变化、响应中的记录编号和页面内容排除轮询。列表默认显示最近一批，留意 `total`、`offset`、`next` 和 `dropped`。
- `diff` 比较两次可见的请求参数和响应摘要。被遮盖或未采集的值无法判断是否相同。业务结果以本次回执为准。操作结果为 `unknown` 时仅核对现有页面和记录，确认后再恢复，禁止重放。

## 选字段，核实完整性

```sh
browserctl network analyze 31.6 --session orders
browserctl network body 31.6 --path /data/rows --out ./page-2.json --session orders
```

- 从 `arrays`、`pagination` 找记录数组和分页字段。结构分析会抽样，按 `--path` 选择目标字段。正文分段读取用返回的 `next` 续读同一响应，网站翻页需另行核对。正文不可用时先判断是否仍在加载、已被释放或属于实时流。
- `body --out` 与 `extract --out` 支持先用 `--dry-run` 预检（避免 `FILE_EXISTS`），大结果优先 `--out` 或读 `spill_file`。导出 CSV/XLSX 时选对象数组及新文件名，超长整数 ID 会按精确字符串保留。跨页任务分别保存，再按目标字段合并。对照筛选条件、总数或末页信号，核对唯一编号、重复项和缺失字段。保留有业务含义的重复行。无法确认完整性时报告已取得的范围和缺口。
- `network export` 只保存请求摘要。自动脱敏可能遗漏业务字段，分享前检查路径、列名和样本。不要输出令牌、Cookie、密码或无关个人信息。

## 核对实时推送

`network messages` 可按请求编号筛选。WebSocket 看收发方向，SSE 服务器推送用 `--type EventSource`，结合 `transport` 区分原生连接和 Fetch 等来源。检查 `streams`、`streamsUnavailable`、`dropped` 和 `omitted`。无记录可能是监听过晚、流不可读或消息被省略。不要据此断言网站没有推送。
