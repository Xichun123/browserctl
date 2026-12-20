package host

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"sync"
	"syscall"
	"time"

	"github.com/Xichun123/browserctl/internal/setup"
	"github.com/Xichun123/browserctl/internal/wire"
)

type clientConn struct {
	conn net.Conn
	wmu  sync.Mutex
	mux  bool
}

func (c *clientConn) writeFrame(v any) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	return wire.WriteFrame(c.conn, v, wire.ResponseLimit)
}

type pendingReq struct {
	client   *clientConn
	clientID string
	oneshot  bool
}

// RunNativeHost runs the Chrome Native Messaging stdio <-> local Unix socket bridge.
// Supports BOTH legacy single-request-per-socket clients AND persistent multiplexed
// connections (where requests include "_cid" and keep the socket open across calls).
func RunNativeHost(args []string) int {
	if len(args) < 3 {
		return 2
	}
	debug.SetGCPercent(50)
	debug.SetMemoryLimit(16 << 20)
	directory, mode, caller := args[0], args[1], args[2]
	expectedOrigin, err := setup.ExtensionOrigin()
	if err != nil || caller != expectedOrigin || !filepath.IsAbs(directory) || (mode != "chrome" && mode != "sandbox") {
		return 2
	}
	syscall.Umask(0o077)
	if err := setup.PrivateDir(directory); err != nil {
		return 1
	}
	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	sockPath := filepath.Join(directory, hex.EncodeToString(rnd[:])+".sock")
	if len(sockPath) > 102 {
		return 1
	}

	var (
		mu       sync.Mutex
		peer     map[string]any
		listener net.Listener
		pending  = map[string]pendingReq{}
		outMu    sync.Mutex
		stopOnce sync.Once
		stopped  = make(chan struct{})
	)

	stop := func() {
		stopOnce.Do(func() {
			close(stopped)
			mu.Lock()
			if listener != nil {
				_ = listener.Close()
			}
			for id, p := range pending {
				_ = p.client.conn.Close()
				delete(pending, id)
			}
			mu.Unlock()
			_ = os.Remove(sockPath)
		})
	}

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		select {
		case <-sigCh:
			stop()
			os.Exit(0)
		case <-stopped:
		}
	}()

	writeToChrome := func(v any) error {
		outMu.Lock()
		defer outMu.Unlock()
		return wire.WriteFrame(os.Stdout, v, wire.RequestLimit)
	}

	handleClient := func(rawConn net.Conn) {
		defer rawConn.Close()
		cc := &clientConn{conn: rawConn}
		br := bufio.NewReaderSize(rawConn, 64*1024)
		var ownedIDs []string
		defer func() {
			if len(ownedIDs) > 0 {
				mu.Lock()
				for _, id := range ownedIDs {
					delete(pending, id)
				}
				mu.Unlock()
			}
		}()

		for {
			_ = rawConn.SetReadDeadline(time.Now().Add(130 * time.Second))
			frame, err := wire.ReadFrame(br, wire.RequestLimit)
			if err != nil {
				return
			}
			var req map[string]any
			if err := json.Unmarshal(frame, &req); err != nil {
				return
			}
			cid, hasCID := req["_cid"].(string)
			oneshot := !hasCID
			if hasCID {
				cc.mux = true
				delete(req, "_cid")
			}

			op, _ := req["op"].(string)
			mu.Lock()
			curPeer := peer
			mu.Unlock()

			if op == "hello" {
				resp := map[string]any{"ok": true, "data": curPeer}
				if hasCID {
					resp["_cid"] = cid
				}
				_ = cc.writeFrame(resp)
				if oneshot {
					return
				}
				continue
			}

			if curPeer == nil || req["browser"] != curPeer["browser"] || req["profile"] != curPeer["profile"] {
				resp := map[string]any{"ok": false, "error": map[string]any{"code": "PEER_CHANGED", "message": "浏览器配置已更换"}}
				if hasCID {
					resp["_cid"] = cid
				}
				_ = cc.writeFrame(resp)
				if oneshot {
					return
				}
				continue
			}

			var ridBytes [12]byte
			_, _ = rand.Read(ridBytes[:])
			rid := hex.EncodeToString(ridBytes[:])

			mu.Lock()
			if len(pending) >= 256 {
				mu.Unlock()
				resp := map[string]any{"ok": false, "error": map[string]any{"code": "BUSY", "message": "并发消息过多"}}
				if hasCID {
					resp["_cid"] = cid
				}
				_ = cc.writeFrame(resp)
				if oneshot {
					return
				}
				continue
			}
			pending[rid] = pendingReq{client: cc, clientID: cid, oneshot: oneshot}
			ownedIDs = append(ownedIDs, rid)
			mu.Unlock()

			if err := writeToChrome(map[string]any{"id": rid, "request": req}); err != nil {
				mu.Lock()
				delete(pending, rid)
				mu.Unlock()
				resp := map[string]any{"ok": false, "error": map[string]any{"code": "TOO_LARGE", "message": "请拆分大于 1 MiB 的请求"}}
				if hasCID {
					resp["_cid"] = cid
				}
				_ = cc.writeFrame(resp)
				if oneshot {
					return
				}
				continue
			}
			if oneshot {
				// Wait until Chrome replies (which closes the conn via pending resolution) or EOF.
				<-stopped
				return
			}
		}
	}

	startListener := func() error {
		l, err := net.Listen("unix", sockPath)
		if err != nil {
			return err
		}
		_ = os.Chmod(sockPath, 0o600)
		mu.Lock()
		listener = l
		mu.Unlock()
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				go handleClient(c)
			}
		}()
		return nil
	}

	inReader := bufio.NewReaderSize(os.Stdin, 256*1024)
	for {
		raw, err := wire.ReadFrame(inReader, wire.ResponseLimit)
		if err != nil {
			stop()
			return 0
		}
		var msg map[string]any
		if err := json.Unmarshal(raw, &msg); err != nil {
			stop()
			return 1
		}
		if msg["type"] == "hello" {
			browser, _ := msg["browser"].(string)
			profile, _ := msg["profile"].(string)
			if browser == "" || profile == "" {
				stop()
				return 1
			}
			mu.Lock()
			first := peer == nil
			peer = map[string]any{
				"browser":             browser,
				"profile":             profile,
				"label":               msg["label"],
				"mode":                mode,
				"fileAccess":          msg["fileAccess"],
				"extensionVersion":    msg["extensionVersion"],
				"networkStreams":      msg["networkStreams"] == true,
				"extensionManagement": msg["extensionManagement"] == true,
				"internalPages":       msg["internalPages"] == true,
				"fastViewport":        msg["fastViewport"] == true,
				"multiplex":           true,
				"workerId":            msg["workerId"],
			}
			mu.Unlock()
			if first {
				if err := startListener(); err != nil {
					stop()
					return 1
				}
			}
			continue
		}

		rid, _ := msg["id"].(string)
		mu.Lock()
		pr, ok := pending[rid]
		if ok {
			delete(pending, rid)
		}
		mu.Unlock()
		if !ok {
			continue
		}
		delete(msg, "id")
		if pr.clientID != "" {
			msg["_cid"] = pr.clientID
		}
		_ = pr.client.writeFrame(msg)
		if pr.oneshot {
			_ = pr.client.conn.Close()
		}
	}
}
