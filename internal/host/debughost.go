package host

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Xichun123/browserctl/internal/contract"
	"github.com/Xichun123/browserctl/internal/setup"
	"github.com/Xichun123/browserctl/internal/wire"
)

// DebugCall invokes a Chrome DevTools Protocol method on the shared browser WebSocket.
type DebugCall func(method string, params map[string]any, sessionID string) (map[string]any, error)

// DebugHandlers lets higher packages register page and extensions handlers without import cycles.
type DebugHandlers struct {
	RunExtensions func(req map[string]any, call DebugCall) (map[string]any, error)
	RunPage       func(req map[string]any, call DebugCall, deadline time.Time) (map[string]any, error)
}

var devToolsRe = regexp.MustCompile(`^(\d{1,5})\r?\n(/devtools/browser(?:/[a-f0-9-]{36})?)\r?\n?$`)

func DebugHint() string {
	if setup.IsIsolated() {
		return "独立浏览器需先用 browserctl sandbox start --extensions 启动"
	}
	return "在 chrome://inspect/#remote-debugging 开启远程调试，运行 browserctl debug connect 并在 Chrome 中允许连接"
}

func DebugUnavailable() *contract.Failure {
	return contract.NewFailure("CDP_UNAVAILABLE", "未连接到本机 Chrome 调试接口", DebugHint())
}

func DebugSocketPath() (string, error) {
	ud, err := setup.UserDataDir()
	if err != nil {
		return "", err
	}
	b, _ := json.Marshal([]any{setup.IsIsolated(), ud})
	sum := sha256.Sum256(b)
	p := filepath.Join(setup.RuntimeDir(), "debug-"+hex.EncodeToString(sum[:])[:10]+".sock")
	if len(p) > 102 {
		return "", contract.NewFailure("PATH_TOO_LONG", "调试连接目录路径过长", "")
	}
	return p, nil
}

func ReadDebugEndpoint() (string, error) {
	ud, err := setup.UserDataDir()
	if err != nil {
		return "", err
	}
	file := filepath.Join(ud, "DevToolsActivePort")
	info, err := setup.CheckOwnedFile(file)
	if err != nil || info.Size() > 256 {
		return "", DebugUnavailable()
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return "", DebugUnavailable()
	}
	m := devToolsRe.FindStringSubmatch(string(raw))
	if m == nil {
		return "", DebugUnavailable()
	}
	port, err := strconv.Atoi(m[1])
	if err != nil || port < 1 || port > 65535 {
		return "", DebugUnavailable()
	}
	return "ws://127.0.0.1:" + strconv.Itoa(port) + m[2], nil
}

// RunDebugHost runs the long-lived browser-level CDP debug daemon.
func RunDebugHost(handlers DebugHandlers) int {
	syscall.Umask(0o077)
	if err := setup.PrivateDir(setup.RuntimeDir()); err != nil {
		return 1
	}
	sockPath, err := DebugSocketPath()
	if err != nil {
		return 1
	}
	_ = os.Remove(sockPath)
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return 1
	}
	_ = os.Chmod(sockPath, 0o600)

	var rnd [16]byte
	_, _ = rand.Read(rnd[:])
	connID := hex.EncodeToString(rnd[:])

	var (
		mu          sync.Mutex
		ws          *WSClient
		wsURL       string
		connectedAt string
		stopping    bool
		seq         int
		queued      int
		pendingCh   = map[int]chan wsReply{}
		execMu      sync.Mutex
		stopOnce    sync.Once
	)

	statusObj := func() map[string]any {
		mu.Lock()
		defer mu.Unlock()
		conn := !stopping && connectedAt != "" && ws != nil
		st := "connecting"
		if stopping {
			st = "disconnected"
		} else if conn {
			st = "connected"
		}
		out := map[string]any{"connected": conn, "internalPages": true, "state": st}
		if conn {
			out["connectionId"] = connID
			out["connectedAt"] = connectedAt
		}
		return out
	}

	stop := func() {
		stopOnce.Do(func() {
			mu.Lock()
			stopping = true
			w := ws
			ws = nil
			for id, ch := range pendingCh {
				select {
				case ch <- wsReply{err: DebugUnavailable()}:
				default:
				}
				delete(pendingCh, id)
			}
			mu.Unlock()
			_ = ln.Close()
			if w != nil {
				_ = w.Close()
			}
			_ = os.Remove(sockPath)
			go func() {
				time.Sleep(800 * time.Millisecond)
				os.Exit(0)
			}()
		})
	}

	startupTimer := time.AfterFunc(8*time.Second, stop)

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-sigCh
		stop()
	}()

	isCleanup := func(m string) bool {
		return m == "Target.closeTarget" || m == "Target.detachFromTarget"
	}

	sendCDP := func(method string, params map[string]any, sessionID string, deadline time.Time) (map[string]any, error) {
		mu.Lock()
		if stopping || ws == nil {
			mu.Unlock()
			return nil, DebugUnavailable()
		}
		seq++
		id := seq
		ch := make(chan wsReply, 1)
		pendingCh[id] = ch
		w := ws
		mu.Unlock()

		rem := time.Until(deadline)
		if isCleanup(method) && rem < time.Second {
			rem = time.Second
		}
		if rem <= 0 {
			mu.Lock()
			delete(pendingCh, id)
			mu.Unlock()
			return nil, contract.NewFailure("TIMEOUT", "等待 Chrome 调试接口超时", DebugHint())
		}
		payload := map[string]any{"id": id, "method": method}
		if params != nil {
			payload["params"] = params
		}
		if sessionID != "" {
			payload["sessionId"] = sessionID
		}
		b, _ := json.Marshal(payload)
		if err := w.WriteText(b); err != nil {
			mu.Lock()
			delete(pendingCh, id)
			mu.Unlock()
			stop()
			return nil, DebugUnavailable()
		}
		select {
		case rep := <-ch:
			return rep.result, rep.err
		case <-time.After(rem):
			mu.Lock()
			delete(pendingCh, id)
			mu.Unlock()
			return nil, contract.NewFailure("TIMEOUT", "等待 Chrome 调试接口超时", DebugHint())
		}
	}

	ensureConnected := func(deadline time.Time) (bool, error) {
		cur, err := ReadDebugEndpoint()
		if err != nil {
			stop()
			return false, err
		}
		mu.Lock()
		if stopping {
			mu.Unlock()
			return false, DebugUnavailable()
		}
		if ws != nil {
			ok := wsURL == cur
			mu.Unlock()
			if !ok {
				stop()
				return false, DebugUnavailable()
			}
			return true, nil
		}
		mu.Unlock()

		w, err := DialWS(cur, deadline)
		if err != nil {
			stop()
			f := contract.NewFailure("CDP_UNAVAILABLE", "无法建立本机调试连接: "+err.Error(), DebugHint(), map[string]any{"dispatched": false})
			return false, f
		}
		mu.Lock()
		ws = w
		wsURL = cur
		mu.Unlock()

		go func() {
			for {
				data, err := w.ReadText()
				if err != nil {
					stop()
					return
				}
				var msg struct {
					ID     int            `json:"id"`
					Result map[string]any `json:"result"`
					Error  *struct {
						Message string `json:"message"`
					} `json:"error"`
				}
				if json.Unmarshal(data, &msg) != nil || msg.ID == 0 {
					continue
				}
				mu.Lock()
				ch, ok := pendingCh[msg.ID]
				if ok {
					delete(pendingCh, msg.ID)
				}
				mu.Unlock()
				if !ok {
					continue
				}
				if msg.Error != nil {
					m := msg.Error.Message
					if len(m) > 400 {
						m = m[:400]
					}
					ch <- wsReply{err: contract.NewFailure("CDP_ERROR", m, "核对本地扩展目录和 Chrome 的扩展开发支持")}
				} else {
					if msg.Result == nil {
						msg.Result = map[string]any{}
					}
					ch <- wsReply{result: msg.Result}
				}
			}
		}()

		if _, err := sendCDP("Browser.getVersion", map[string]any{}, "", deadline); err != nil {
			stop()
			f := contract.AsFailure(err)
			f.Details["dispatched"] = false
			return false, f
		}
		mu.Lock()
		connectedAt = time.Now().UTC().Format(time.RFC3339Nano)
		mu.Unlock()
		return false, nil
	}

	replyErr := func(c net.Conn, err error) {
		f := contract.AsFailure(err)
		_ = wire.WriteFrame(c, map[string]any{"ok": false, "error": f.ToMap()}, wire.ResponseLimit)
	}

	for {
		c, err := ln.Accept()
		if err != nil {
			return 0
		}
		go func(conn net.Conn) {
			defer conn.Close()
			_ = conn.SetReadDeadline(time.Now().Add(125 * time.Second))
			br := bufio.NewReader(conn)
			raw, err := wire.ReadFrame(br, wire.RequestLimit)
			if err != nil {
				return
			}
			var msg struct {
				Op       string         `json:"op"`
				Deadline int64          `json:"deadline"`
				Request  map[string]any `json:"request"`
			}
			if json.Unmarshal(raw, &msg) != nil {
				return
			}
			if msg.Op == "status" {
				_ = wire.WriteFrame(conn, map[string]any{"ok": true, "data": statusObj()}, wire.ResponseLimit)
				return
			}
			if msg.Op == "disconnect" {
				mu.Lock()
				busy := connectedAt != "" && queued > 0
				mu.Unlock()
				if busy {
					replyErr(conn, contract.NewFailure("BUSY", "尚有调试操作正在执行", "等待完成后再断开连接"))
					return
				}
				mu.Lock()
				stopping = true
				mu.Unlock()
				_ = wire.WriteFrame(conn, map[string]any{"ok": true, "data": statusObj()}, wire.ResponseLimit)
				_ = conn.Close()
				stop()
				return
			}
			if msg.Op != "connect" && msg.Op != "extensions" && msg.Op != "page" {
				replyErr(conn, contract.Usage("无效的调试连接请求", "debug"))
				return
			}
			deadline := time.UnixMilli(msg.Deadline)
			if msg.Deadline <= 0 || time.Until(deadline) > 125*time.Second {
				replyErr(conn, contract.Usage("无效的调试连接截止时间", "debug"))
				return
			}
			startupTimer.Stop()
			mu.Lock()
			if queued >= 64 {
				mu.Unlock()
				replyErr(conn, contract.NewFailure("BUSY", "调试操作排队过多", "稍后重试", map[string]any{"dispatched": false}))
				return
			}
			queued++
			mu.Unlock()
			defer func() {
				mu.Lock()
				queued--
				noConn := queued == 0 && connectedAt == ""
				mu.Unlock()
				if noConn {
					stop()
				}
			}()

			execMu.Lock()
			defer execMu.Unlock()
			if time.Now().After(deadline) {
				replyErr(conn, contract.NewFailure("TIMEOUT", "等待其他调试操作超时", "本次未执行", map[string]any{"dispatched": false}))
				return
			}
			reused, err := ensureConnected(deadline)
			if err != nil {
				replyErr(conn, err)
				return
			}
			if msg.Op == "connect" {
				st := statusObj()
				st["reused"] = reused
				_ = wire.WriteFrame(conn, map[string]any{"ok": true, "data": st}, wire.ResponseLimit)
				return
			}
			call := func(method string, params map[string]any, sessionID string) (map[string]any, error) {
				return sendCDP(method, params, sessionID, deadline)
			}
			var res map[string]any
			if msg.Op == "page" && handlers.RunPage != nil {
				res, err = handlers.RunPage(msg.Request, call, deadline)
			} else if msg.Op == "extensions" && handlers.RunExtensions != nil {
				res, err = handlers.RunExtensions(msg.Request, call)
			} else {
				err = contract.NewFailure("UNSUPPORTED_OPERATION", "调试操作处理器未就绪", "")
			}
			if err != nil {
				replyErr(conn, err)
				return
			}
			res["connectionId"] = connID
			res["reused"] = reused
			_ = wire.WriteFrame(conn, map[string]any{"ok": true, "data": res}, wire.ResponseLimit)
		}(c)
	}
}

type wsReply struct {
	result map[string]any
	err    error
}

// Helper for checking strings without extra imports elsewhere.
func TrimPrefixLower(s, prefix string) bool {
	return strings.HasPrefix(strings.ToLower(s), prefix)
}
