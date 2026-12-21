package bridge

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Xichun123/browserctl/internal/contract"
	"github.com/Xichun123/browserctl/internal/setup"
	"github.com/Xichun123/browserctl/internal/store"
	"github.com/Xichun123/browserctl/internal/wire"
)

type Peer struct {
	Path                string `json:"-"`
	Browser             string `json:"browser"`
	Profile             string `json:"profile"`
	Label               string `json:"label,omitempty"`
	Mode                string `json:"mode,omitempty"`
	FileAccess          bool   `json:"fileAccess"`
	ExtensionVersion    string `json:"extensionVersion,omitempty"`
	NetworkStreams      bool   `json:"networkStreams"`
	ExtensionManagement bool   `json:"extensionManagement"`
	InternalPages       bool   `json:"internalPages"`
	FastViewport        bool   `json:"fastViewport,omitempty"`
	Multiplex           bool   `json:"multiplex,omitempty"`
	WorkerID            string `json:"workerId,omitempty"`
}

func recoveryHint() string {
	if setup.IsIsolated() {
		return "运行 browserctl sandbox start"
	}
	return "用 browserctl doctor 检查 Browserctl 扩展和本机注册；免登录公开网页可改用 browserctl sandbox start"
}

func errUnavailable() *contract.Failure {
	f := contract.NewFailure("BRIDGE_UNAVAILABLE", "尚未连接 Browserctl 扩展", recoveryHint(), map[string]any{"extension": setup.ExtensionDir()})
	if setup.IsIsolated() {
		f.Next = &contract.NextAction{Op: "sandbox", Args: map[string]any{"sub": "start"}}
	} else {
		f.Next = &contract.NextAction{Op: "doctor"}
	}
	return f
}

// BrowserError translates Chrome/CDP/extension errors into stable domain Failure codes.
func BrowserError(raw map[string]any) *contract.Failure {
	msg, _ := raw["message"].(string)
	if msg == "" {
		msg = "Chrome 操作失败"
	}
	if strings.HasPrefix(msg, "{") {
		var inner struct {
			Message string `json:"message"`
		}
		if json.Unmarshal([]byte(msg), &inner) == nil && inner.Message != "" {
			msg = inner.Message
		}
	}
	if nl := strings.IndexByte(msg, '\n'); nl >= 0 {
		msg = msg[:nl]
	}
	if len(msg) > 400 {
		msg = msg[:400]
	}
	code, _ := raw["code"].(string)
	low := strings.ToLower(msg)
	if code == "" {
		switch {
		case strings.Contains(low, "no tab with id") || strings.Contains(low, "target closed") || strings.Contains(low, "tab was closed"):
			code = "TAB_UNAVAILABLE"
		case strings.Contains(low, "timed out") || strings.Contains(low, "timeout"):
			code = "TIMEOUT"
		case strings.Contains(low, "could not find node") || strings.Contains(low, "no node with") || strings.Contains(low, "could not find object"):
			code = "STALE_REF"
		case strings.Contains(low, "execution context was destroyed") || strings.Contains(low, "cannot find context") || strings.Contains(low, "inspected target navigated"):
			code = "NAVIGATING"
		case strings.Contains(low, "not allowed") || strings.Contains(low, "cannot access") || strings.Contains(low, "permission") || strings.Contains(low, "not permitted") || strings.Contains(low, "denied") || strings.Contains(low, "cannot be scripted"):
			code = "PERMISSION_DENIED"
		case strings.Contains(low, "another debugger") || strings.Contains(low, "already attached"):
			code = "DEBUGGER_BUSY"
		default:
			code = "CHROME_ERROR"
		}
	}
	hints := map[string]string{
		"TIMEOUT":           "先用 read 或 snapshot 核对页面状态，切勿直接重放；如操作或加载本身较慢可加 --timeout SEC",
		"TAB_UNAVAILABLE":   "指定标签已关闭或不可访问；用 browserctl tabs 重新查看可用标签",
		"STALE_REF":         "页面已更新，请重新 snapshot 后使用新引用",
		"NAVIGATING":        "页面正在跳转或刷新，先执行 wait ready 或稍后重新 snapshot",
		"NOT_RECORDING":     "先执行 network start（或 console start）开启监听；network start 幂等且不会清空已有记录",
		"NO_DIALOG":         "当前没有待处理的原生弹窗；可用 snapshot 或 read 核对页面状态",
		"PERMISSION_DENIED": "检查 Chrome 权限、受限内部页或扩展管理策略",
		"DEBUGGER_BUSY":     "目标标签已被 Chrome DevTools 或其他调试器占用，请先关闭该页 DevTools 或用 open 新建独立标签",
		"DIALOG_OPEN":       "页面有未处理的原生弹窗，先用 dialog status 核对，再用 dialog accept 或 dialog dismiss 处理",
	}
	h := hints[code]
	if h == "" {
		h = "用 read 或 snapshot 核对当前页状态；若扩展连接异常请运行 browserctl doctor"
	}
	var details map[string]any
	if dm, ok := raw["details"].(map[string]any); ok && len(dm) > 0 {
		details = make(map[string]any, len(dm))
		for k, v := range dm {
			details[k] = v
		}
	}
	f := contract.NewFailure(code, msg, h, details)
	if code == "STALE_REF" {
		f.Next = &contract.NextAction{Op: "snapshot"}
	} else if code == "TAB_UNAVAILABLE" {
		f.Next = &contract.NextAction{Op: "tabs"}
	} else if code == "NAVIGATING" {
		f.Next = &contract.NextAction{Op: "wait", Args: map[string]any{"kind": "ready"}}
	} else if code == "DIALOG_OPEN" {
		f.Next = &contract.NextAction{Op: "dialog", Args: map[string]any{"action": "status"}}
	}
	return f
}

// Persistent multiplexed socket pool per socket path (eliminates 10-140 socket dials per CLI invocation!).
type muxConn struct {
	path    string
	conn    net.Conn
	wmu     sync.Mutex
	mu      sync.Mutex
	pending map[string]chan muxReply
	closed  bool
}

type muxReply struct {
	data any
	err  error
}

var (
	poolMu sync.Mutex
	pool   = map[string]*muxConn{}
)

func ClosePool() {
	poolMu.Lock()
	defer poolMu.Unlock()
	for k, mc := range pool {
		_ = mc.conn.Close()
		delete(pool, k)
	}
}

func getMuxConn(path string) (*muxConn, error) {
	poolMu.Lock()
	if mc, ok := pool[path]; ok && !mc.isClosed() {
		poolMu.Unlock()
		return mc, nil
	}
	poolMu.Unlock()

	c, err := net.DialTimeout("unix", path, 2*time.Second)
	if err != nil {
		return nil, err
	}
	mc := &muxConn{
		path:    path,
		conn:    c,
		pending: map[string]chan muxReply{},
	}
	go mc.readLoop()
	poolMu.Lock()
	if old, ok := pool[path]; ok && !old.isClosed() {
		poolMu.Unlock()
		_ = c.Close()
		return old, nil
	}
	pool[path] = mc
	poolMu.Unlock()
	return mc, nil
}

func (m *muxConn) isClosed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed
}

func (m *muxConn) readLoop() {
	br := bufio.NewReaderSize(m.conn, 256*1024)
	for {
		raw, err := wire.ReadFrame(br, wire.ResponseLimit)
		if err != nil {
			m.failAll(contract.NewFailure("DISCONNECTED", "连接在返回结果前断开", "先确认操作结果，避免重复执行"))
			return
		}
		var reply map[string]any
		if json.Unmarshal(raw, &reply) != nil {
			m.failAll(contract.NewFailure("BAD_FRAME", "无效的本机响应", recoveryHint()))
			return
		}
		cid, _ := reply["_cid"].(string)
		m.mu.Lock()
		ch, ok := m.pending[cid]
		if ok {
			delete(m.pending, cid)
		}
		m.mu.Unlock()
		if !ok {
			continue
		}
		if reply["ok"] == true {
			ch <- muxReply{data: reply["data"]}
		} else {
			errMap, _ := reply["error"].(map[string]any)
			ch <- muxReply{err: BrowserError(errMap)}
		}
	}
}

func (m *muxConn) failAll(err error) {
	m.mu.Lock()
	m.closed = true
	for id, ch := range m.pending {
		ch <- muxReply{err: err}
		delete(m.pending, id)
	}
	m.mu.Unlock()
	_ = m.conn.Close()
	poolMu.Lock()
	if pool[m.path] == m {
		delete(pool, m.path)
	}
	poolMu.Unlock()
}

func (m *muxConn) call(req map[string]any, timeout time.Duration) (any, error) {
	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	cid := hex.EncodeToString(rnd[:])

	copied := make(map[string]any, len(req)+1)
	for k, v := range req {
		copied[k] = v
	}
	copied["_cid"] = cid

	ch := make(chan muxReply, 1)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, contract.NewFailure("DISCONNECTED", "连接已断开", "先确认操作结果，避免重复执行")
	}
	m.pending[cid] = ch
	m.mu.Unlock()

	m.wmu.Lock()
	err := wire.WriteFrame(m.conn, copied, wire.RequestLimit-128)
	m.wmu.Unlock()
	if err != nil {
		m.mu.Lock()
		delete(m.pending, cid)
		m.mu.Unlock()
		return nil, contract.NewFailure("BRIDGE_UNAVAILABLE", "本机连接发送失败", recoveryHint(), map[string]any{"reason": err.Error()})
	}

	select {
	case rep := <-ch:
		return rep.data, rep.err
	case <-time.After(timeout):
		m.mu.Lock()
		delete(m.pending, cid)
		m.mu.Unlock()
		return nil, contract.NewFailure("TIMEOUT", "Chrome 连接超时", "先用 sessions 与 snapshot 核对结果后再决定是否 resume；如脚本或加载本身较慢，确认安全后可加 --timeout SEC")
	}
}

// RPC sends one request to a Unix socket. If mux is true, reuses a persistent multiplexed connection.
// Never replays a sent command on disconnect.
func RPC(path string, req map[string]any, timeoutSec int, mux bool, decodeErr func(map[string]any) *contract.Failure) (any, error) {
	if timeoutSec <= 0 {
		timeoutSec = 10
	}
	if decodeErr == nil {
		decodeErr = BrowserError
	}
	timeout := time.Duration(timeoutSec) * time.Second
	if mux {
		mc, err := getMuxConn(path)
		if err == nil {
			return mc.call(req, timeout)
		}
		// Only dial failure before write falls through to error mapping.
		return nil, contract.NewFailure("BRIDGE_UNAVAILABLE", "本机连接失败", recoveryHint(), map[string]any{"reason": classifyDialErr(err)})
	}

	// Legacy single-request-per-socket path (compatible with older Node host.js and debug-host).
	pkt, err := wire.Encode(req, wire.RequestLimit-128)
	if err != nil {
		return nil, err
	}
	conn, err := net.DialTimeout("unix", path, min(timeout, 2*time.Second))
	if err != nil {
		return nil, contract.NewFailure("BRIDGE_UNAVAILABLE", "本机连接失败", recoveryHint(), map[string]any{"reason": classifyDialErr(err)})
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := conn.Write(pkt); err != nil {
		return nil, contract.NewFailure("BRIDGE_UNAVAILABLE", "本机连接写入失败", recoveryHint(), map[string]any{"reason": err.Error()})
	}
	br := bufio.NewReader(conn)
	raw, err := wire.ReadFrame(br, wire.ResponseLimit)
	if err != nil {
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			return nil, contract.NewFailure("TIMEOUT", "Chrome 连接超时", "先用 sessions 与 snapshot 核对结果后再决定是否 resume；如脚本或加载本身较慢，确认安全后可加 --timeout SEC")
		}
		if f, ok := err.(*contract.Failure); ok {
			return nil, f
		}
		return nil, contract.NewFailure("DISCONNECTED", "连接在返回结果前断开", "先确认操作结果，避免重复执行")
	}
	var reply map[string]any
	if json.Unmarshal(raw, &reply) != nil {
		return nil, contract.NewFailure("BAD_FRAME", "无效的本机响应", recoveryHint())
	}
	if reply["ok"] != true {
		em, _ := reply["error"].(map[string]any)
		return nil, decodeErr(em)
	}
	return reply["data"], nil
}

func classifyDialErr(err error) string {
	s := strings.ToLower(err.Error())
	switch {
	case strings.Contains(s, "connection refused"):
		return "ECONNREFUSED"
	case strings.Contains(s, "no such file"):
		return "ENOENT"
	default:
		return err.Error()
	}
}

var sockNameRe = regexp.MustCompile(`^[a-f\d-]{16}\.sock$`)

func Peers(dir string) ([]Peer, error) {
	if dir == "" {
		dir = setup.RuntimeDir()
	}
	if err := setup.CheckPrivateDir(dir); err != nil {
		if os.IsNotExist(err) {
			return []Peer{}, nil
		}
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var sockPaths []string
	for _, e := range entries {
		if !sockNameRe.MatchString(e.Name()) {
			continue
		}
		full := filepath.Join(dir, e.Name())
		if st, err := os.Lstat(full); err == nil && (st.Mode()&os.ModeSocket) != 0 {
			sockPaths = append(sockPaths, full)
		}
	}
	if len(sockPaths) == 0 {
		return []Peer{}, nil
	}
	results := make([]*Peer, len(sockPaths))
	var wg sync.WaitGroup
	for i, sp := range sockPaths {
		wg.Add(1)
		go func(idx int, p string) {
			defer wg.Done()
			data, err := RPC(p, map[string]any{"op": "hello"}, 1, false, BrowserError)
			if err != nil {
				if f, ok := err.(*contract.Failure); ok && f.Details["reason"] == "ECONNREFUSED" {
					_ = os.Remove(p)
				}
				return
			}
			b, _ := json.Marshal(data)
			var peer Peer
			if json.Unmarshal(b, &peer) == nil && peer.Browser != "" && peer.Profile != "" {
				peer.Path = p
				results[idx] = &peer
			}
		}(i, sp)
	}
	wg.Wait()
	out := make([]Peer, 0, len(results))
	for _, p := range results {
		if p != nil {
			out = append(out, *p)
		}
	}
	return out, nil
}

func Profiles() ([]Peer, error) {
	return Peers("")
}

type Scope struct {
	Browser string
	Profile string
	Timeout int
}

func AvailablePeers(scope Scope, wake bool, debug bool) ([]Peer, error) {
	all, err := Peers("")
	if err != nil {
		return nil, err
	}
	if len(all) > 0 || !wake || setup.IsIsolated() || scope.Browser != "" || os.Getenv("BROWSERCTL_AUTO_START") == "0" {
		return all, nil
	}
	return StartChrome(scope, debug)
}

func MatchingPeers(scope Scope, wake bool, debug bool) ([]Peer, error) {
	all, err := AvailablePeers(scope, wake, debug)
	if err != nil {
		return nil, err
	}
	if len(all) == 0 {
		return nil, errUnavailable()
	}
	var sel []Peer
	for _, p := range all {
		if scope.Browser != "" && p.Browser != scope.Browser {
			continue
		}
		if scope.Profile != "" && p.Profile != scope.Profile && p.Label != scope.Profile {
			continue
		}
		sel = append(sel, p)
	}
	if len(sel) == 0 {
		f := contract.NewFailure("PROFILE_UNAVAILABLE", "原来的 Chrome 实例或配置已断开", "用 profiles 和 tabs 重新定位，已失效的任务可用 browserctl cleanup --apply 清理")
		f.Next = &contract.NextAction{Op: "cleanup", Args: map[string]any{"apply": true}}
		return nil, f
	}
	if scope.Profile != "" && len(sel) > 1 {
		return nil, contract.NewFailure("AMBIGUOUS_PROFILE", "多个配置使用了相同名称", "browserctl profiles")
	}
	return sel, nil
}

func SelectPeer(scope Scope, wake bool) (Peer, error) {
	matches, err := MatchingPeers(scope, wake, false)
	if err != nil {
		return Peer{}, err
	}
	if len(matches) != 1 {
		return Peer{}, contract.NewFailure("AMBIGUOUS_PROFILE", "已连接多个配置，请用 --profile 明确指定", "browserctl profiles")
	}
	return matches[0], nil
}

func SendToPeer(peer Peer, op string, params map[string]any, timeoutSec int) (any, error) {
	req := make(map[string]any, len(params)+3)
	for k, v := range params {
		req[k] = v
	}
	req["op"] = op
	req["browser"] = peer.Browser
	req["profile"] = peer.Profile
	return RPC(peer.Path, req, timeoutSec, peer.Multiplex, BrowserError)
}

func ProfileCommand(scope Scope, op string, params map[string]any) (any, error) {
	peer, err := SelectPeer(scope, true)
	if err != nil {
		return nil, err
	}
	return SendToPeer(peer, op, params, scope.Timeout)
}

func ListTabs(scope Scope, wake bool) ([]map[string]any, error) {
	list, err := MatchingPeers(scope, wake, false)
	if err != nil {
		return nil, err
	}
	groups := make([][]map[string]any, len(list))
	errs := make([]error, len(list))
	var wg sync.WaitGroup
	for i, p := range list {
		wg.Add(1)
		go func(idx int, peer Peer) {
			defer wg.Done()
			raw, err := SendToPeer(peer, "tabs", nil, scope.Timeout)
			if err != nil {
				errs[idx] = err
				return
			}
			b, _ := json.Marshal(raw)
			var rows []map[string]any
			_ = json.Unmarshal(b, &rows)
			for _, r := range rows {
				r["browser"] = peer.Browser
				r["profile"] = peer.Profile
				if peer.Label != "" {
					r["label"] = peer.Label
				}
			}
			groups[idx] = rows
		}(i, p)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	out := []map[string]any{}
	for _, g := range groups {
		out = append(out, g...)
	}
	return out, nil
}

func ValidateIdentity(browser, profile, tab string) (store.Target, error) {
	n, err := strconv.Atoi(tab)
	if err != nil || n < 1 || n > 2147483647 || browser == "" || profile == "" {
		return store.Target{}, contract.NewFailure("BRIDGE_ERROR", "缺少标签标识", "browserctl tabs")
	}
	return store.Target{Browser: browser, Profile: profile, Tab: strconv.Itoa(n)}, nil
}

func ResolveTab(id string, scope Scope) (store.Target, error) {
	rows, err := ListTabs(scope, false)
	if err != nil {
		return store.Target{}, err
	}
	var hits []map[string]any
	for _, r := range rows {
		if s, _ := r["tab"].(string); s == id {
			hits = append(hits, r)
		}
	}
	if len(hits) > 1 {
		return store.Target{}, contract.NewFailure("AMBIGUOUS_TAB", "多个浏览器中有相同标签编号", "用 --profile 或 --browser 限定")
	}
	if len(hits) == 0 {
		return store.Target{}, contract.NewFailure("TAB_UNAVAILABLE", "指定标签已关闭或不可访问", "browserctl tabs")
	}
	b, _ := hits[0]["browser"].(string)
	p, _ := hits[0]["profile"].(string)
	t, _ := hits[0]["tab"].(string)
	return ValidateIdentity(b, p, t)
}

func OpenTab(url string, window bool, group string, autoGroup string, scope Scope, peer *Peer) (store.Target, error) {
	var p Peer
	var err error
	if peer != nil {
		p = *peer
	} else {
		p, err = SelectPeer(scope, true)
		if err != nil {
			return store.Target{}, err
		}
	}
	create := func(win bool) (any, error) {
		params := map[string]any{"url": url, "window": win}
		if group != "" {
			params["group"] = group
		} else if !win && autoGroup != "" {
			params["autoGroup"] = autoGroup
		}
		return SendToPeer(p, "open", params, scope.Timeout)
	}
	res, err := create(window)
	if err != nil {
		f := contract.AsFailure(err)
		if !window && f.Code == "CHROME_ERROR" && f.Message == "No current window" {
			res, err = create(true)
		}
	}
	if err != nil {
		f := contract.AsFailure(err)
		if f.Code == "TIMEOUT" || f.Code == "BAD_FRAME" || f.Code == "DISCONNECTED" || f.Code == "BRIDGE_ERROR" {
			f.Details["outcome"] = "unknown"
			f.Hint = "未能确认新标签，先用 browserctl tabs 核对，勿自动重放"
			f.Next = &contract.NextAction{Op: "tabs"}
		}
		return store.Target{}, f
	}
	m, _ := res.(map[string]any)
	tabStr, _ := m["tab"].(string)
	tgt, err := ValidateIdentity(p.Browser, p.Profile, tabStr)
	if err != nil {
		return store.Target{}, err
	}
	if w, _ := m["warning"].(string); w != "" {
		tgt.Warning = w
	}
	return tgt, nil
}

var utilVerRe = regexp.MustCompile(`(?i)(?:version\s+)?(\d+(?:\.\d+){1,3})`)

func checkUtility(name string) map[string]any {
	candidates := []string{name, "/opt/homebrew/bin/" + name, "/usr/local/bin/" + name, "/usr/bin/" + name}
	for _, cand := range candidates {
		path, err := exec.LookPath(cand)
		if err != nil {
			continue
		}
		out, _ := exec.Command(path, "--version").CombinedOutput()
		res := map[string]any{"available": true, "path": cand}
		if m := utilVerRe.FindStringSubmatch(string(out)); m != nil {
			res["version"] = m[1]
		}
		return res
	}
	return map[string]any{"available": false}
}

func Doctor() (map[string]any, error) {
	profs, err := Profiles()
	if err != nil {
		return nil, err
	}
	installed := setup.IsInstalled()
	deps := map[string]any{}
	var wg sync.WaitGroup
	var dmu sync.Mutex
	for _, u := range []string{"pdftotext", "pdftoppm", "unzip"} {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			r := checkUtility(name)
			dmu.Lock()
			deps[name] = r
			dmu.Unlock()
		}(u)
	}
	wg.Wait()
	data := map[string]any{
		"transport":    "nativeMessaging",
		"extension":    setup.ExtensionDir(),
		"installed":    installed,
		"connected":    len(profs) > 0,
		"profiles":     profs,
		"dependencies": deps,
	}
	if len(profs) == 0 {
		hint := recoveryHint()
		if !setup.IsIsolated() {
			if installed {
				hint = "在 chrome://extensions 加载或重新加载 Browserctl，若显示 OFF 则点击扩展恢复；若仅访问免登录公开网页，可用 browserctl sandbox start"
			} else {
				hint = "运行 browserctl setup"
			}
		}
		return nil, contract.NewFailure("BRIDGE_UNAVAILABLE", "当前没有已连接的 Chrome 配置", hint, data)
	}
	tabs, err := ListTabs(Scope{}, false)
	if err != nil {
		return nil, err
	}
	data["tabs"] = len(tabs)
	return data, nil
}

// Chrome represents a tab-scoped handle supporting CDP calls, command sequences, and frame routing.
type Chrome struct {
	Target         store.Target
	Timeout        int
	Check          func() error
	Peer           *Peer
	OperationToken string
	Frame          string
	FrameOwner     string
	TextTarget     string
	InputSent      bool
	ActionSent     bool
	MayHaveWritten bool
	OpenedDialog   map[string]any
	CheckPage      func(map[string]any) error
	FailedPage     map[string]any
	HistoryTarget  map[string]any

	// Optional override for frames or internal-page debugger routing.
	CustomCDP      func(method string, params map[string]any) (map[string]any, error)
	CustomSequence func(steps [][]any) ([]map[string]any, error)
	ToRootFunc     func(x, y float64) (float64, float64, error)
}

func NewChrome(target store.Target, timeout int, check func() error) *Chrome {
	if timeout <= 0 {
		timeout = 10
	}
	return &Chrome{Target: target, Timeout: timeout, Check: check}
}

func (c *Chrome) EnsurePeer() (Peer, error) {
	if c.Peer != nil {
		return *c.Peer, nil
	}
	p, err := SelectPeer(Scope{Browser: c.Target.Browser, Profile: c.Target.Profile, Timeout: c.Timeout}, false)
	if err != nil {
		return Peer{}, err
	}
	c.Peer = &p
	return p, nil
}

func (c *Chrome) Command(op string, params map[string]any) (any, error) {
	p, err := c.EnsurePeer()
	if err != nil {
		return nil, err
	}
	if op != "detach" && c.Check != nil {
		if err := c.Check(); err != nil {
			return nil, err
		}
	}
	req := make(map[string]any, len(params)+2)
	for k, v := range params {
		req[k] = v
	}
	req["tab"] = c.Target.Tab
	if c.OperationToken != "" {
		req["operationToken"] = c.OperationToken
	}
	return SendToPeer(p, op, req, c.Timeout)
}

func (c *Chrome) CDP(method string, params map[string]any) (map[string]any, error) {
	if params == nil {
		params = map[string]any{}
	}
	if c.CustomCDP != nil {
		return c.CustomCDP(method, params)
	}
	raw, err := c.Command("cdp", map[string]any{"method": method, "params": params})
	if err != nil {
		return nil, err
	}
	if m, ok := raw.(map[string]any); ok {
		return m, nil
	}
	return map[string]any{}, nil
}

func (c *Chrome) Sequence(steps [][]any) ([]map[string]any, error) {
	if c.CustomSequence != nil {
		return c.CustomSequence(steps)
	}
	raw, err := c.Command("sequence", map[string]any{"steps": steps})
	if err != nil {
		return nil, err
	}
	if m, ok := raw.(map[string]any); ok {
		if dlg, ok := m["dialog"].(map[string]any); ok && dlg != nil {
			c.OpenedDialog = dlg
			arr, _ := m["results"].([]any)
			out := make([]map[string]any, len(arr))
			for i, item := range arr {
				if rm, ok := item.(map[string]any); ok {
					out[i] = rm
				} else {
					out[i] = map[string]any{}
				}
			}
			return out, nil
		}
	}
	arr, ok := raw.([]any)
	if !ok || len(arr) != len(steps) {
		return nil, contract.NewFailure("BRIDGE_ERROR", "未收到完整的调试结果", "先检查当前页面，避免重复操作")
	}
	out := make([]map[string]any, len(arr))
	for i, item := range arr {
		if m, ok := item.(map[string]any); ok {
			out[i] = m
		} else {
			out[i] = map[string]any{}
		}
	}
	return out, nil
}
