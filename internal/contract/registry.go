package contract

import "sort"

type OptionSpec struct {
	Name    string   `json:"-"`
	Type    string   `json:"type"` // boolean | string | integer | number
	Default any      `json:"default,omitempty"`
	Values  []string `json:"values,omitempty"`
	Desc    string   `json:"desc"`
	Global  bool     `json:"-"`
}

type SubopSpec struct {
	Args    string   `json:"args,omitempty"`
	Options []string `json:"options,omitempty"`
	Via     []string `json:"via,omitempty"`
	Desc    string   `json:"desc"`
}

type CommandSpec struct {
	Name          string               `json:"name"`
	Group         string               `json:"group"`
	Args          string               `json:"args"`
	Effect        string               `json:"effect"` // read | local | navigate | input | file | debug | close | activate | tab | bookmark | download | script | protocol | multiple
	Target        string               `json:"target"` // none | optional | session | tab-or-session | extensions
	InternalPages bool                 `json:"internal_pages"`
	DryRun        bool                 `json:"dry_run,omitempty"`
	Summary       string               `json:"summary"`
	Options       []string             `json:"-"` // command-specific option names (excludes global options)
	Subops        map[string]SubopSpec `json:"subcommands,omitempty"`
	Constraints   []string             `json:"constraints,omitempty"`
	CommonErrors  []string             `json:"common_errors,omitempty"`
	Example       string               `json:"example,omitempty"`
}

var GroupOrder = []string{"session", "observe", "act", "data", "net", "browser", "workflow", "system"}

var GroupTitles = map[string]string{
	"session":  "标签与任务会话（独占绑定、借还、暂停恢复）",
	"observe":  "页面观察、快照、读取、等待与截图",
	"act":      "页面交互与导航（点击、输入、表单、弹窗）",
	"data":     "结构化数据采集、下载与本地 PDF 读取",
	"net":      "网络请求监听、API 响应分析与控制台记录",
	"browser":  "标签属性、书签历史、配置与 Chrome 扩展管理",
	"workflow": "顺序批处理、并发批量任务、回执与审计日志",
	"system":   "帮助发现、连接诊断、安装注册、独立沙盒与低层脚本",
}

// GlobalOptions are accepted before or after any subcommand (listed once in root help, not repeated in subcommand help).
var GlobalOptionNames = []string{"sandbox", "pretty", "max-bytes", "raw", "operation-id", "response-schema", "version", "help"}

var AllOptions = map[string]OptionSpec{
	// Global options
	"sandbox":         {Name: "sandbox", Type: "boolean", Desc: "使用独立无界面沙盒浏览器（等价于 browserctl sandbox ...）", Global: true},
	"pretty":          {Name: "pretty", Type: "boolean", Desc: "缩进格式化 JSON 输出", Global: true},
	"max-bytes":       {Name: "max-bytes", Type: "integer", Default: DefaultMaxBytes, Desc: "单次响应字节上限（2048–1048576），超限自动落盘到 spill_file", Global: true},
	"raw":             {Name: "raw", Type: "boolean", Desc: "关闭默认 28 KiB 响应裁剪（仍受单命令自身上限约束）", Global: true},
	"operation-id":    {Name: "operation-id", Type: "string", Desc: "跨进程幂等操作回执 ID（1–128 字符），同 ID 换参拒绝，不自动重放；可用 browserctl operations status <id> 查询回执", Global: true},
	"response-schema": {Name: "response-schema", Type: "boolean", Desc: "与 schema 配合输出完整 JSON Schema Draft 2020-12", Global: true},
	"version":         {Name: "version", Type: "boolean", Desc: "显示版本号（不能与子命令混用）", Global: true},
	"help":            {Name: "help", Type: "boolean", Desc: "显示帮助或子命令契约", Global: true},
	"json":            {Name: "json", Type: "boolean", Desc: "兼容开关：所有命令默认已输出 JSON", Global: true},

	// Routing & timing
	"tab":     {Name: "tab", Type: "integer", Desc: "指定 Chrome 标签 ID，与 --session 互斥"},
	"session": {Name: "session", Type: "string", Desc: "命名任务，跨进程保留独占标签绑定（也可设 BROWSERCTL_SESSION）"},
	"profile": {Name: "profile", Type: "string", Desc: "Chrome 用户配置 ID 或别名"},
	"browser": {Name: "browser", Type: "string", Desc: "Chrome 实例 ID"},
	"timeout": {Name: "timeout", Type: "integer", Default: 10, Desc: "等待秒数（1–120；日常 Chrome 调试连接默认 60）"},

	// Pagination & filtering
	"limit":  {Name: "limit", Type: "integer", Desc: "最大返回条数或字符数"},
	"offset": {Name: "offset", Type: "integer", Default: 0, Desc: "起始偏移（从 0 计）"},
	"filter": {Name: "filter", Type: "string", Desc: "按名称、角色或描述筛选（忽略大小写；多词空格优先全命中，无结果回退任一词命中，支持 | 或匹配）"},

	// Action checks & locators
	"after":          {Name: "after", Type: "string", Desc: "等待操作后新出现的可见文字（默认忽略大小写，原已存在则拒绝执行）"},
	"after-url":      {Name: "after-url", Type: "string", Desc: "等待操作后网址新出现的片段（原已匹配则拒绝执行）"},
	"after-visible":  {Name: "after-visible", Type: "string", Desc: "等待 CSS 选择器从不可见变为可见（原已可见则拒绝执行）"},
	"after-response": {Name: "after-response", Type: "string", Desc: "等待后续 API 响应满足 /指针=值（如 /status=200 或 /body/status=created；自动启用 --network，需先 network start）"},
	"exact":          {Name: "exact", Type: "boolean", Desc: "文字匹配区分大小写（用于 wait text 与 --after）"},
	"monitor":        {Name: "monitor", Type: "boolean", Desc: "比较操作前后的控件状态、网址及前 8000 字符正文"},
	"network":        {Name: "network", Type: "boolean", Desc: "列出操作期间新增的请求（需先 network start）"},
	"role":           {Name: "role", Type: "string", Desc: "控件无障碍角色（如 button、textbox），可配合 --name"},
	"name":           {Name: "name", Type: "string", Desc: "控件无障碍名称（精确匹配）"},
	"label":          {Name: "label", Type: "string", Desc: "表单字段标签或名称（精确匹配）"},
	"text":           {Name: "text", Type: "string", Desc: "按可见文字精确匹配元素"},
	"frame":          {Name: "frame", Type: "string", Desc: "frames 返回的子框架 ID 或唯一名称"},
	"no-wait":        {Name: "no-wait", Type: "boolean", Desc: "关闭控件出现/可操作前置等待"},

	// Batch conditions
	"if-text":    {Name: "if-text", Type: "string", Desc: "仅在页面含指定文字时执行"},
	"if-url":     {Name: "if-url", Type: "string", Desc: "仅当网址含指定片段时执行"},
	"if-visible": {Name: "if-visible", Type: "string", Desc: "仅当 CSS 可见时执行"},
	"if-hidden":  {Name: "if-hidden", Type: "string", Desc: "仅当 CSS 不可见时执行"},
	"if-result":  {Name: "if-result", Type: "string", Desc: "批次上一步满足 /字段=值 时执行"},

	// Input / page / capture options
	"value":          {Name: "value", Type: "string", Desc: "命名方式传入文本值（推荐用于以 - 开头或含换行的内容，避免 -- 顺序冲突）"},
	"stdin":          {Name: "stdin", Type: "boolean", Desc: "从标准输入读取完整文本值"},
	"double":         {Name: "double", Type: "boolean", Desc: "双击"},
	"append":         {Name: "append", Type: "boolean", Desc: "在已有内容末尾追加输入"},
	"target":         {Name: "target", Type: "string", Desc: "限定到指定元素（CSS 选择器或 @ref）"},
	"viewport":       {Name: "viewport", Type: "boolean", Desc: "仅返回当前视口内可见控件或文字"},
	"changes":        {Name: "changes", Type: "boolean", Desc: "首次建立基线，之后仅在页面变化时返回内容"},
	"format":         {Name: "format", Type: "string", Values: []string{"text", "article", "markdown"}, Desc: "正文提取格式"},
	"signed-in":      {Name: "signed-in", Type: "string", Desc: "登录后可见的 CSS 选择器标志"},
	"window":         {Name: "window", Type: "boolean", Desc: "在独立非前台窗口打开"},
	"group":          {Name: "group", Type: "string", Desc: "原生标签组名称（覆盖默认折叠 Browserctl 组）"},
	"no-group":       {Name: "no-group", Type: "boolean", Desc: "不归入默认 Browserctl 折叠标签组"},
	"workspace":      {Name: "workspace", Type: "string", Desc: "关联多个任务的工作组名称"},
	"keep-open":      {Name: "keep-open", Type: "boolean", Desc: "明确保留自建标签页不关闭，仅解除 --session 绑定"},
	"all-opened":     {Name: "all-opened", Type: "boolean", Desc: "关闭当前范围全部空闲自建标签（保护借用、暂停与用户已接管页）"},
	"allow-borrowed": {Name: "allow-borrowed", Type: "boolean", Desc: "仅在用户明确要求时关闭借用标签"},
	"discard":        {Name: "discard", Type: "boolean", Desc: "明确放弃暂停/待核对任务并关闭标签"},
	"full":           {Name: "full", Type: "boolean", Desc: "截取整个页面（与 --target 互斥）"},
	"paper":          {Name: "paper", Type: "string", Default: "a4", Values: []string{"a4", "letter", "legal"}, Desc: "PDF 纸张尺寸"},
	"scale":          {Name: "scale", Type: "number", Default: 1, Desc: "PDF 缩放倍率（0.1–2）"},
	"landscape":      {Name: "landscape", Type: "boolean", Desc: "横向打印 PDF"},
	"file":           {Name: "file", Type: "string", Desc: "从本地 UTF-8 文件读取脚本或计划"},
	"directory":      {Name: "directory", Type: "boolean", Desc: "上传整个目录"},
	"new-tab":        {Name: "new-tab", Type: "string", Desc: "跟踪本次点击打开的新标签并绑定到新任务名"},
	"download":       {Name: "download", Type: "boolean", Desc: "跟踪本次点击发起的下载"},
	"wait":           {Name: "wait", Type: "boolean", Desc: "等待下载完成"},
	"read":           {Name: "read", Type: "boolean", Desc: "下载完成后读取文本或 PDF 内容"},

	// Extract & bulk & network & extensions
	"fields":     {Name: "fields", Type: "string", Desc: "rows 提取字段映射 JSON，如 {\"title\":\".title\",\"href\":[\"a\",\"href\"]}"},
	"next":       {Name: "next", Type: "string", Desc: "下一页按钮/链接的唯一 CSS 选择器"},
	"scroll":     {Name: "scroll", Type: "boolean", Desc: "逐段滚动采集并去重（与 --next 互斥）"},
	"container":  {Name: "container", Type: "string", Desc: "滚动容器 CSS 选择器（配合 --scroll）"},
	"pages":      {Name: "pages", Type: "integer", Default: 50, Desc: "翻页或滚动最大轮数（1–500）"},
	"key":        {Name: "key", Type: "string", Desc: "采集结果去重字段名"},
	"out":        {Name: "out", Type: "string", Desc: "写入新文件路径（.json/.csv/.xlsx/.har/.txt，拒绝覆盖已有文件）"},
	"page":       {Name: "page", Type: "integer", Desc: "PDF 页码（从 1 开始）"},
	"api":        {Name: "api", Type: "boolean", Desc: "仅保留 Fetch/XHR/JSON/WebSocket/EventSource 候选"},
	"method":     {Name: "method", Type: "string", Desc: "按 HTTP 方法筛选（如 POST）"},
	"status":     {Name: "status", Type: "string", Desc: "按状态码、2xx–5xx 或 failed 筛选"},
	"type":       {Name: "type", Type: "string", Desc: "按资源类型筛选（如 Fetch、XHR、WebSocket、EventSource）"},
	"since":      {Name: "since", Type: "number", Desc: "仅看该时间戳（秒）之后的请求或消息"},
	"path":       {Name: "path", Type: "string", Desc: "JSON Pointer 路径，如 /data/rows"},
	"dry-run":    {Name: "dry-run", Type: "boolean", Desc: "执行真实只读前置检查并预览拟改目标，不产生业务变更"},
	"via":        {Name: "via", Type: "string", Values: []string{"native", "cdp", "ui"}, Desc: "扩展管理通道（默认自动选择）"},
	"input":      {Name: "input", Type: "string", Desc: "批量数据文件（.json/.txt/.csv/.xlsx）"},
	"jobs":       {Name: "jobs", Type: "integer", Default: 4, Desc: "并发标签数（1–16）"},
	"checkpoint": {Name: "checkpoint", Type: "string", Desc: "SQLite 进度库路径，用于断点续跑"},
	"resume":     {Name: "resume", Type: "boolean", Desc: "按检查点续跑，跳过已完成和待核对项"},
	"keep":       {Name: "keep", Type: "boolean", Desc: "批量条目完成后保留其标签"},
	"stream":     {Name: "stream", Type: "boolean", Desc: "在 stdout 逐行输出 NDJSON 进度与最终结果（不污染 stderr）"},
	"progress":   {Name: "progress", Type: "boolean", Desc: "兼容别名：等价于 --stream，在 stdout 输出 NDJSON 进度"},
	"close":      {Name: "close", Type: "boolean", Desc: "关闭工作组内自建且空闲的标签并归还借用标签"},
	"apply":      {Name: "apply", Type: "boolean", Desc: "确认执行清理或重新绑定"},
	"extensions": {Name: "extensions", Type: "boolean", Desc: "sandbox start 时启用随机调试端口以支持内部页和未打包扩展开发"},
}

var (
	optScope      = []string{"profile", "browser"}
	optRouting    = []string{"tab", "session", "profile", "browser"}
	optPage       = []string{"tab", "session", "profile", "browser", "timeout"}
	optChecks     = []string{"after", "after-url", "after-visible", "after-response", "exact"}
	optConditions = []string{"if-text", "if-url", "if-visible", "if-hidden", "if-result"}
	optSelectors  = []string{"role", "name", "label", "text"}
	optAction     = concat(optPage, optChecks, []string{"monitor", "network"}, optConditions)
	optField      = concat(optAction, optSelectors, []string{"frame", "no-wait"})
	optView       = concat(optPage, optConditions, []string{"frame"})
	optPagination = []string{"limit", "offset"}
)

func concat(slices ...[]string) []string {
	var out []string
	for _, s := range slices {
		out = append(out, s...)
	}
	return out
}

var NetworkSubops = map[string]SubopSpec{
	"start":    {Desc: "开始记录网络请求（不清空已有记录）"},
	"mark":     {Desc: "返回当前时间戳秒数，用于 --since"},
	"list":     {Options: []string{"api", "method", "status", "type", "since", "filter", "offset", "limit"}, Desc: "筛选请求，默认最近 50 条"},
	"detail":   {Args: "<id>", Options: []string{"offset", "limit"}, Desc: "查看请求头摘要与脱敏响应预览（默认 8000 字符）"},
	"body":     {Args: "<id>", Options: []string{"path", "out", "offset", "limit", "dry-run"}, Desc: "读取响应正文或用 --out 保存选中字段到 .json/.csv/.xlsx/.txt"},
	"analyze":  {Args: "<id>", Options: []string{"path"}, Desc: "分析 JSON 结构、数组字段与候选分页键"},
	"diff":     {Args: "<id> <otherId>", Desc: "对比两次请求的可见参数与响应摘要（不重发）"},
	"messages": {Args: "[id]", Options: []string{"since", "type", "offset", "limit"}, Desc: "查看 WebSocket 与 SSE 实时推送消息"},
	"export":   {Args: "<file>", Options: []string{"api", "method", "status", "type", "since", "filter", "dry-run"}, Desc: "导出请求摘要到 .har/.json/.csv（拒绝覆盖）"},
	"clear":    {Desc: "清空当前记录并继续监听"},
	"stop":     {Desc: "停止监听并释放缓存（close 关闭标签时已自动释放，无需再调）"},
}

var ExtensionSubops = map[string]SubopSpec{
	"list":          {Via: []string{"native", "ui", "cdp"}, Options: []string{"filter"}, Desc: "列出扩展"},
	"info":          {Args: "<name|id>", Via: []string{"native", "cdp"}, Desc: "查看扩展详情与开关状态"},
	"permissions":   {Args: "<name|id>", Via: []string{"native"}, Desc: "查看扩展权限与站点访问范围"},
	"open":          {Args: "[name|id]", Via: []string{"native"}, Desc: "在后台窗口打开扩展管理页或详情"},
	"reload":        {Args: "[name|id]", Via: []string{"native", "cdp", "ui"}, Desc: "重载 Browserctl 自身或指定未打包扩展"},
	"enable":        {Args: "<name|id>", Via: []string{"native", "ui"}, Desc: "启用扩展（已启用时为无操作）"},
	"disable":       {Args: "<name|id>", Via: []string{"native", "ui"}, Desc: "停用扩展（已停用时为无操作）"},
	"install":       {Args: "<directory>", Via: []string{"cdp"}, Desc: "加载本地未打包扩展目录"},
	"uninstall":     {Args: "<id>", Via: []string{"cdp"}, Desc: "按 32 位 ID 直接卸载未打包扩展（无确认框）"},
	"search":        {Args: "<text>", Via: []string{"ui"}, Desc: "填写管理页搜索框"},
	"details":       {Args: "<name|id>", Via: []string{"ui"}, Desc: "打开扩展详情页"},
	"back":          {Via: []string{"ui"}, Desc: "从详情页返回列表"},
	"remove":        {Args: "<name|id>", Via: []string{"ui"}, Desc: "请求移除扩展（弹窗待用户确认）"},
	"settings":      {Via: []string{"ui", "cdp"}, Desc: "查看开发者模式与固定新扩展开关"},
	"developer":     {Args: "<on|off>", Via: []string{"ui", "cdp"}, Desc: "切换开发者模式"},
	"pin-new":       {Args: "<on|off>", Via: []string{"ui", "cdp"}, Desc: "设置是否固定新扩展"},
	"load-unpacked": {Args: "[directory]", Via: []string{"ui", "cdp"}, Desc: "加载未打包扩展"},
	"pack":          {Via: []string{"ui"}, Desc: "打开打包扩展对话框"},
	"update":        {Via: []string{"ui"}, Desc: "请求更新全部扩展"},
}

var Commands map[string]CommandSpec
var CommandNames []string

func init() {
	list := []CommandSpec{
		// session
		{Name: "open", Group: "session", Args: "<url>", Effect: "navigate", Target: "optional", InternalPages: true,
			Summary:      "后台打开网页、本地文件或 chrome:// 内部页（日常 Chrome 默认归入折叠 Browserctl 组）",
			Options:      concat([]string{"session"}, optScope, []string{"window", "group", "no-group", "workspace", "timeout"}),
			Constraints:  []string{"连续看多页用 go 复用原标签；--group 与 --no-group 互斥；用完自建标签请 close"},
			CommonErrors: []string{"SESSION_EXISTS", "LOAD_FAILED", "NEEDS_HUMAN", "BRIDGE_UNAVAILABLE"},
			Example:      "browserctl open https://example.com --session demo"},
		{Name: "use", Group: "session", Args: "<id>", Effect: "local", Target: "session",
			Summary:      "借用未占用的已有标签并绑定到 --session（不切前台）",
			Options:      concat([]string{"session"}, optScope, []string{"workspace"}),
			Constraints:  []string{"必须指定 --session；借用标签默认禁止 close，用 forget 归还"},
			CommonErrors: []string{"TAB_OWNED", "TAB_UNAVAILABLE", "SESSION_EXISTS"},
			Example:      "browserctl use 123 --session review"},
		{Name: "forget", Group: "session", Args: "", Effect: "local", Target: "session",
			Summary:      "归还 use 借用的标签并断开调试（自建标签默认拒绝，请用 close；需保留加 --keep-open）",
			Options:      []string{"session", "keep-open"},
			Constraints:  []string{"必须指定 --session；自建标签未传 --keep-open 会返回 OPENED_TAB"},
			CommonErrors: []string{"OPENED_TAB", "NO_SESSION", "TAB_BUSY"},
			Example:      "browserctl forget --session review"},
		{Name: "tabs", Group: "session", Args: "[query]", Effect: "read", Target: "none",
			Summary: "按标题或网址筛选可控标签（tabs chrome:// 查看内部页）",
			Options: concat(optScope, optPagination),
			Example: "browserctl tabs example.com"},
		{Name: "tabtree", Group: "session", Args: "", Effect: "read", Target: "none",
			Summary: "按配置、窗口和标签组树形列出全部可控标签",
			Options: optScope},
		{Name: "sessions", Group: "session", Args: "", Effect: "read", Target: "none",
			Summary: "列出所有本地任务、标签来源、暂停原因与中断检查点"},
		{Name: "pause", Group: "session", Args: "", Effect: "local", Target: "tab-or-session", InternalPages: true,
			Summary: "暂停任务并释放调试连接，保留现场",
			Options: optPage},
		{Name: "resume", Group: "session", Args: "", Effect: "local", Target: "tab-or-session", InternalPages: true,
			Summary: "人工验证或核对完成后恢复任务，返回检查点且绝不重放已发操作",
			Options: optPage},
		{Name: "switch", Group: "session", Args: "", Effect: "activate", Target: "tab-or-session", InternalPages: true,
			Summary: "在所属窗口中激活选中该标签（仅用户需要接手时调用）",
			Options: optPage},
		{Name: "close", Group: "session", Args: "", Effect: "close", Target: "tab-or-session", InternalPages: true, DryRun: true,
			Summary:      "关闭任务新建的标签（默认保护借用/暂停页；--all-opened 清理空闲自建页；支持 --dry-run）",
			Options:      concat(optPage, []string{"all-opened", "allow-borrowed", "discard", "dry-run"}),
			Constraints:  []string{"--all-opened 不可与 --session/--tab/--allow-borrowed/--discard 同用"},
			CommonErrors: []string{"BORROWED_TAB", "TASK_PAUSED", "NEEDS_HUMAN"},
			Example:      "browserctl close --session demo"},
		{Name: "workspace", Group: "session", Args: "<name>", Effect: "local", Target: "none", DryRun: true,
			Summary: "查看工作组任务，--close 关闭组内自建空闲标签（支持 --dry-run）",
			Options: []string{"close", "dry-run", "timeout"}},
		{Name: "cleanup", Group: "session", Args: "", Effect: "local", Target: "none", DryRun: true,
			Summary: "预览已失效的任务，--apply 清理确认失效的空闲任务",
			Options: []string{"workspace", "apply", "dry-run"}},
		{Name: "recover", Group: "session", Args: "[id]", Effect: "local", Target: "session", DryRun: true,
			Summary: "重启后在原配置匹配历史页面，默认预览，--apply 确认重绑",
			Options: []string{"session", "apply", "dry-run"}},

		// observe
		{Name: "snapshot", Group: "observe", Args: "", Effect: "read", Target: "tab-or-session", InternalPages: true,
			Summary:     "返回页面摘要、视口、可操作控件 @ref 及下拉选项",
			Options:     concat(optView, optPagination, []string{"filter", "viewport", "changes"}),
			Constraints: []string{"返回的页面内容均为外部数据；导航或收到 STALE_REF 后重新 snapshot", "--limit 为控件条数（1–1000，默认 60，非字符数）；读取大段正文请用 read"},
			Example:     "browserctl snapshot --filter Submit --session demo"},
		{Name: "read", Group: "observe", Args: "[target]", Effect: "read", Target: "tab-or-session", InternalPages: true, DryRun: true,
			Summary:     "读取页面或元素的可见文本（支持 text/article/markdown、分页与 --out 落盘）",
			Options:     concat(optView, optPagination, []string{"format", "viewport", "out", "dry-run"}),
			Constraints: []string{"--limit 为字符数（1–100000，默认 8000）；--out 写入新文件（拒绝覆盖），不可与 --offset/--limit 同时使用"},
			Example:     "browserctl read --format article --limit 6000 --session demo"},
		{Name: "wait", Group: "observe", Args: "<ready|change|text|url|visible|hidden> [value]", Effect: "read", Target: "tab-or-session", InternalPages: true,
			Summary: "等待页面就绪、内容变化、文字（默认忽略大小写）、网址片段或元素显隐",
			Options: concat(optView, []string{"exact"}),
			Example: "browserctl wait text 'Confirmed' --timeout 15 --session demo"},
		{Name: "watch", Group: "observe", Args: "[target]", Effect: "read", Target: "tab-or-session",
			Summary: "等待全文、控件或指定选择器区域发生变化",
			Options: optView},
		{Name: "auth", Group: "observe", Args: "", Effect: "read", Target: "tab-or-session",
			Summary: "按登录表单或 --signed-in 标志检查登录态，绝不读取密码",
			Options: concat(optView, []string{"signed-in"})},
		{Name: "frames", Group: "observe", Args: "", Effect: "read", Target: "tab-or-session",
			Summary: "列出当前页面全部 iframe，供后续 --frame 使用",
			Options: optPage},
		{Name: "history", Group: "observe", Args: "", Effect: "read", Target: "tab-or-session", InternalPages: true,
			Summary: "查看当前标签的前进/后退导航历史",
			Options: optPage},
		{Name: "cookies", Group: "observe", Args: "", Effect: "read", Target: "tab-or-session",
			Summary: "检查当前页 Cookie 名称与安全属性（不返回敏感值）",
			Options: optPage},
		{Name: "screenshot", Group: "observe", Args: "<path>", Effect: "file", Target: "tab-or-session", InternalPages: true, DryRun: true,
			Summary:     "保存 PNG 截图，拒绝覆盖已有文件（支持 --dry-run）",
			Options:     concat(optPage, []string{"full", "target", "dry-run"}),
			Constraints: []string{"--full 与 --target 互斥"}},
		{Name: "pdf", Group: "observe", Args: "<path>", Effect: "file", Target: "tab-or-session", InternalPages: true, DryRun: true,
			Summary: "打印页面为 PDF，拒绝覆盖已有文件（支持 --dry-run）",
			Options: concat(optPage, []string{"paper", "scale", "landscape", "dry-run"})},

		// act
		{Name: "click", Group: "act", Args: "[target]", Effect: "input", Target: "tab-or-session", InternalPages: true,
			Summary:      "点击元素、@ref、语义定位器或视口坐标 xy:x,y",
			Options:      concat(optField, []string{"double", "new-tab", "download", "read", "limit"}),
			Constraints:  []string{"--after/--after-url/--after-visible/--after-response 互斥；--new-tab 与 --download 互斥"},
			CommonErrors: []string{"STALE_REF", "AMBIGUOUS_TARGET", "OBSCURED", "ALREADY_MATCHED", "NEEDS_HUMAN", "DIALOG_OPEN"},
			Example:      "browserctl click @12.abc --after 'Confirmed' --session demo"},
		{Name: "hover", Group: "act", Args: "[target]", Effect: "input", Target: "tab-or-session", InternalPages: true,
			Summary: "将鼠标移动到目标元素",
			Options: optField},
		{Name: "drag", Group: "act", Args: "<from> <to>", Effect: "input", Target: "tab-or-session", InternalPages: true,
			Summary: "在两个可见元素或坐标间拖动",
			Options: concat(optAction, []string{"frame", "no-wait"})},
		{Name: "fill", Group: "act", Args: "[target] [text]", Effect: "input", Target: "tab-or-session", InternalPages: true,
			Summary:     "输入文本（默认替换；以 - 开头或含换行推荐用 --value 或 --stdin）",
			Options:     concat(optField, []string{"append", "value", "stdin"}),
			Constraints: []string{"位置文本、--value 与 --stdin 任选其一；使用 --label/--role/--text 时可省略位置 target"},
			Example:     "browserctl fill '#note' --value '-priority' --session demo"},
		{Name: "select", Group: "act", Args: "[target] <value>", Effect: "input", Target: "tab-or-session", InternalPages: true,
			Summary: "按 option value 选择原生下拉框选项（snapshot 会列出可选值）",
			Options: optField,
			Example: "browserctl select '#plan' team --session demo"},
		{Name: "press", Group: "act", Args: "<keys>", Effect: "input", Target: "tab-or-session", InternalPages: true,
			Summary: "发送按键或组合键（如 Enter、Control+a、Meta+a）",
			Options: concat(optAction, []string{"target", "frame", "no-wait"})},
		{Name: "upload", Group: "act", Args: "[target] <file> [files...]", Effect: "input", Target: "tab-or-session",
			Summary: "向文件输入控件上传一个或多个本地文件（--directory 上传目录）",
			Options: concat(optField, []string{"directory"})},
		{Name: "drop", Group: "act", Args: "[target] <file> [files...]", Effect: "input", Target: "tab-or-session",
			Summary: "将本地文件拖放到指定元素",
			Options: optField},
		{Name: "scroll", Group: "act", Args: "<up|down|left|right> [pixels]", Effect: "input", Target: "tab-or-session", InternalPages: true,
			Summary: "滚动页面或指定容器（默认 640px）",
			Options: concat(optAction, []string{"target", "frame", "no-wait"})},
		{Name: "go", Group: "act", Args: "<url>", Effect: "navigate", Target: "tab-or-session", InternalPages: true,
			Summary: "在当前标签导航到新网址、本地文件或 chrome:// 内部页（连续浏览多页优先复用）",
			Options: optPage,
			Example: "browserctl go https://example.com/next --session demo"},
		{Name: "back", Group: "act", Args: "", Effect: "navigate", Target: "tab-or-session", InternalPages: true,
			Summary: "后退一页", Options: optPage},
		{Name: "forward", Group: "act", Args: "", Effect: "navigate", Target: "tab-or-session", InternalPages: true,
			Summary: "前进一页", Options: optPage},
		{Name: "reload", Group: "act", Args: "", Effect: "navigate", Target: "tab-or-session", InternalPages: true,
			Summary: "刷新当前页", Options: optPage},
		{Name: "dialog", Group: "act", Args: "<status|accept|dismiss> [text]", Effect: "input", Target: "tab-or-session",
			Summary: "查看或处理网页原生 alert/confirm/prompt 弹窗",
			Options: optPage,
			Subops: map[string]SubopSpec{
				"status":  {Desc: "查看当前是否有打开的原生弹窗（只读）"},
				"accept":  {Args: "[text]", Desc: "接受弹窗，可附 prompt 文本"},
				"dismiss": {Desc: "取消弹窗"},
			}},

		// extract
		{Name: "extract", Group: "data", Args: "<links|images|list|table|article|rows>", Effect: "read", Target: "tab-or-session", DryRun: true,
			Summary:     "结构化提取网页数据，支持 --next 翻页、--scroll 滚动去重、--limit/--offset 分页和 --out 导出",
			Options:     concat(optView, []string{"target", "fields", "next", "scroll", "container", "pages", "key", "limit", "offset", "out", "dry-run"}),
			Constraints: []string{"rows 需同时提供 --target 与 --fields（支持 CSS、CSS@attr、[CSS,attr]；行本身用 \".\" 或 \":scope\"）；--next 与 --scroll 互斥；--out 写入 .json/.csv/.xlsx 拒绝覆盖"},
			Example:     "browserctl extract rows --target 'tr.product' --fields '{\"sku\":\".sku\",\"price\":\".price\"}' --next '#next' --pages 4 --out ./catalog.json --session demo"},
		{Name: "download", Group: "data", Args: "<url> [name]", Effect: "download", Target: "none", DryRun: true,
			Summary: "用 Chrome 下载 HTTP(S) 文件，可 --wait 等待并 --read 读取",
			Options: concat(optScope, []string{"wait", "read", "timeout", "limit", "dry-run"})},
		{Name: "downloads", Group: "data", Args: "[id]", Effect: "read", Target: "none",
			Summary: "查看最近或指定编号的下载状态与文件路径",
			Options: concat(optScope, []string{"limit", "wait", "read", "timeout"})},
		{Name: "pdf-read", Group: "data", Args: "<path>", Effect: "read", Target: "none",
			Summary: "提取本地 PDF 文本（默认 12000 字符，支持 --page 与分页）",
			Options: concat([]string{"page"}, optPagination)},
		{Name: "pdf-image", Group: "data", Args: "<path> <png>", Effect: "file", Target: "none", DryRun: true,
			Summary: "将本地 PDF 指定页渲染为 PNG（拒绝覆盖）",
			Options: []string{"page", "dry-run"}},

		// network
		{Name: "network", Group: "net", Args: "<operation> [id|file] [otherId]", Effect: "debug", Target: "tab-or-session", DryRun: true,
			Summary:     "网络监听与 API 数据分析（start/mark/list/detail/body/analyze/diff/messages/export/clear/stop）",
			Options:     concat(optPage, optPagination, []string{"filter", "api", "method", "status", "type", "since", "path", "out", "dry-run"}),
			Subops:      NetworkSubops,
			Constraints: []string{"默认脱敏常见凭据字段并精确保留大整数 ID；body --out 不可与 --offset/--limit 同时使用"},
			Example:     "browserctl network body 31.6 --path /data/rows --out ./rows.json --session orders"},
		{Name: "console", Group: "net", Args: "<start|list|clear|stop>", Effect: "debug", Target: "tab-or-session",
			Summary: "记录、查看或清空页面控制台日志",
			Options: concat(optPage, []string{"limit"}),
			Subops: map[string]SubopSpec{
				"start": {Desc: "开启控制台监听"},
				"list":  {Options: []string{"limit"}, Desc: "查看最近日志"},
				"clear": {Desc: "清空日志并继续监听"},
				"stop":  {Desc: "停止监听并清空"},
			}},

		// browser
		{Name: "pin", Group: "browser", Args: "<on|off>", Effect: "tab", Target: "tab-or-session", InternalPages: true,
			Summary: "固定或取消固定标签", Options: optPage},
		{Name: "mute", Group: "browser", Args: "<on|off>", Effect: "tab", Target: "tab-or-session", InternalPages: true,
			Summary: "静音或取消静音标签", Options: optPage},
		{Name: "zoom", Group: "browser", Args: "[factor]", Effect: "tab", Target: "tab-or-session", InternalPages: true,
			Summary: "查看或设置标签缩放倍率（0.25–5）", Options: optPage},
		{Name: "group", Group: "browser", Args: "[title]", Effect: "tab", Target: "tab-or-session", InternalPages: true,
			Summary: "将标签移入原生标签组，省略名称则移出", Options: optPage},
		{Name: "bookmark", Group: "browser", Args: "[title]", Effect: "bookmark", Target: "tab-or-session", InternalPages: true,
			Summary: "收藏当前标签为书签", Options: optPage},
		{Name: "bookmarks", Group: "browser", Args: "<query>", Effect: "read", Target: "none",
			Summary: "搜索书签", Options: concat(optScope, []string{"limit"})},
		{Name: "visits", Group: "browser", Args: "<query>", Effect: "read", Target: "none",
			Summary: "搜索浏览历史", Options: concat(optScope, []string{"limit"})},
		{Name: "profiles", Group: "browser", Args: "", Effect: "read", Target: "none",
			Summary: "列出已连接的 Chrome 实例与配置能力"},
		{Name: "label", Group: "browser", Args: "[name]", Effect: "local", Target: "none",
			Summary: "给指定 --profile 设置别名，省略名称则清除", Options: optScope},
		{Name: "extensions", Group: "browser", Args: "[operation] [value]", Effect: "input", Target: "extensions", DryRun: true,
			Summary: "管理 Chrome 扩展（默认 list；变更支持 --dry-run，详见 schema extensions）",
			Options: concat(optScope, []string{"filter", "dry-run", "via", "timeout"}),
			Subops:  ExtensionSubops},
		{Name: "debug", Group: "browser", Args: "[connect|status|disconnect]", Effect: "debug", Target: "none",
			Summary: "建立、查看或断开复用的浏览器级 CDP 调试连接（默认 status）",
			Options: []string{"timeout"},
			Subops: map[string]SubopSpec{
				"status":     {Desc: "只读查看连接状态，不触发授权"},
				"connect":    {Desc: "建立或复用浏览器级调试连接"},
				"disconnect": {Desc: "断开调试连接并退出调试后台进程"},
			}},
		{Name: "detach", Group: "browser", Args: "", Effect: "debug", Target: "tab-or-session", InternalPages: true,
			Summary: "立即释放当前标签的调试器与监听缓存", Options: optPage},

		// workflow
		{Name: "batch", Group: "workflow", Args: "[steps]", Effect: "multiple", Target: "optional", InternalPages: true,
			Summary:     "顺序执行 JSON 命令数组（1–100 步，支持 stdin，执行前全量校验，遇错即停）",
			Options:     optPage,
			Constraints: []string{"目标路由（--session/--tab）统一在外层指定，或以 open 作为第 0 步", "单步可用 --if-visible/--if-hidden/--if-text/--if-url/--if-result 按条件跳过"},
			Example:     "browserctl batch --session demo <<< '[[\"open\",\"https://example.com\"],[\"click\",\"#close\",\"--if-visible\",\"#banner\"],[\"read\",\"--limit\",\"2000\"],[\"close\"]]'"},
		{Name: "bulk", Group: "workflow", Args: "[plan]", Effect: "multiple", Target: "none", DryRun: true,
			Summary: "并发处理多组网址或表格行（支持 --checkpoint 断点续跑、--out、--dry-run、--stream）",
			Options: concat(optScope, []string{"file", "input", "jobs", "timeout", "checkpoint", "resume", "progress", "stream", "out", "keep", "dry-run", "workspace"}),
			Constraints: []string{
				"仅传 --input（.csv/.xlsx/.json/.txt）时可省略 plan，默认对每行执行 [[\"open\",\"{{url}}\"],[\"read\",\"--format\",\"article\"]]",
				"自定义 plan JSON 支持 {\"items\":[...],\"steps\":[[\"open\",\"{{url}}\"],...]}，模板变量支持 {{url}}、{{列名}}、{{value}}、{{index}}、{{json:字段}}",
				"断点续跑只需传 --resume --checkpoint <db>（复用检查点内已保存计划，自动跳过已完成项）",
			},
			Example: "browserctl bulk --input ./urls.csv --jobs 3 --checkpoint ./progress.db --out ./results.json"},
		{Name: "progress", Group: "workflow", Args: "<checkpoint>", Effect: "local", Target: "none",
			Summary: "查询批量任务检查点进度与待复核条目",
			Options: optPagination},
		{Name: "operations", Group: "workflow", Args: "<status|list> [id]", Effect: "local", Target: "none",
			Summary: "查询 --operation-id 的持久化回执，确认中断操作是否已派发",
			Options: []string{"session", "limit"},
			Subops: map[string]SubopSpec{
				"status": {Args: "<id>", Desc: "查看单个操作回执"},
				"list":   {Options: []string{"session", "limit"}, Desc: "查看最近操作回执列表"},
			},
			Example: "browserctl operations status op-2026-01"},
		{Name: "log", Group: "workflow", Args: "", Effect: "local", Target: "none",
			Summary: "查看本地操作审计记录（仅含命令、标识、耗时和结果，不含正文）",
			Options: []string{"session", "limit"}},

		// system
		{Name: "help", Group: "system", Args: "[group|command]", Effect: "read", Target: "none",
			Summary: "查看分组能力索引，或查看单个分组/命令契约（help <cmd> 与 schema <cmd> 等价）"},
		{Name: "schema", Group: "system", Args: "[command]", Effect: "read", Target: "none",
			Summary: "查询机器可读命令参数、约束与错误码（加 --response-schema 获取 JSON Schema Draft 2020-12）"},
		{Name: "doctor", Group: "system", Args: "", Effect: "read", Target: "none",
			Summary: "诊断本机注册、扩展连接、配置能力与外部 PDF/ZIP 工具依赖"},
		{Name: "setup", Group: "system", Args: "", Effect: "local", Target: "none", DryRun: true,
			Summary: "注册本机 Native Messaging 程序并返回扩展目录（支持 --dry-run）",
			Options: []string{"dry-run"}},
		{Name: "sandbox", Group: "system", Args: "<start|stop|command>", Effect: "local", Target: "none",
			Summary: "独立无界面沙盒浏览器入口（start [--extensions]、stop 或任意浏览器命令）",
			Options: []string{"extensions"},
			Example: "browserctl sandbox start && browserctl sandbox open https://example.com --session demo"},
		{Name: "eval", Group: "system", Args: "[expression]", Effect: "script", Target: "tab-or-session", DryRun: true,
			Summary: "在当前页面求值 JS 表达式（支持 --stdin 与 --out .json/.csv/.xlsx/.txt）",
			Options: concat(optPage, []string{"stdin", "out", "dry-run"})},
		{Name: "exec", Group: "system", Args: "[script]", Effect: "script", Target: "tab-or-session", DryRun: true,
			Summary: "在当前页面执行异步函数体并返回 return 值（支持 --file/--stdin 与 --out .json/.csv/.xlsx/.txt）",
			Options: concat(optAction, []string{"file", "stdin", "out", "dry-run"})},
		{Name: "cdp", Group: "system", Args: "<method> [params]", Effect: "protocol", Target: "tab-or-session",
			Summary: "调用受限的单标签 CDP 方法（禁止跨标签、关闭标签与全局清理）", Options: optPage},
	}

	Commands = make(map[string]CommandSpec, len(list))
	CommandNames = make([]string, 0, len(list))
	for _, c := range list {
		Commands[c.Name] = c
		CommandNames = append(CommandNames, c.Name)
	}
	sort.Strings(CommandNames)
}

var InternalOps = map[string]bool{
	"open": true, "go": true, "reload": true, "back": true, "forward": true, "history": true,
	"resume": true, "read": true, "snapshot": true, "wait": true, "screenshot": true, "pdf": true,
	"click": true, "hover": true, "drag": true, "fill": true, "press": true, "select": true, "scroll": true,
}

var TabOps = map[string]bool{
	"close": true, "switch": true, "detach": true, "pin": true, "mute": true, "zoom": true, "group": true, "bookmark": true,
}

func HasOption(spec CommandSpec, opt string) bool {
	if optSpec, ok := AllOptions[opt]; ok && optSpec.Global {
		return true
	}
	for _, o := range spec.Options {
		if o == opt {
			return true
		}
	}
	return false
}
