package extensions

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Xichun123/browserctl/internal/bridge"
	"github.com/Xichun123/browserctl/internal/contract"
	"github.com/Xichun123/browserctl/internal/dom"
	"github.com/Xichun123/browserctl/internal/host"
	"github.com/Xichun123/browserctl/internal/setup"
)

func strVal(v any) string {
	s, _ := v.(string)
	return s
}

func isSelf(value, extID string) bool {
	low := strings.ToLower(strings.TrimSpace(value))
	return low == "" || low == extID || low == "browserctl"
}

func ChooseRoute(args []string, opts map[string]any, extID string) string {
	if via := strVal(opts["via"]); via != "" {
		return via
	}
	if opts["profile"] != nil || opts["browser"] != nil {
		return "native"
	}
	op := args[0]
	val := ""
	if len(args) > 1 {
		val = args[1]
	}
	isolated := setup.IsIsolated()
	if op == "load-unpacked" {
		if val != "" {
			return "cdp"
		}
		return "ui"
	}
	if op == "reload" && isolated {
		return "cdp"
	}
	if (op == "reload" && !isSelf(val, extID)) || op == "settings" || op == "developer" || op == "pin-new" {
		if isolated || runtime.GOOS != "darwin" {
			return "cdp"
		}
		return "ui"
	}
	if op == "disable" && isSelf(val, extID) && !isolated && runtime.GOOS == "darwin" {
		return "ui"
	}
	return contract.ExtensionSubops[op].Via[0]
}

func runMacUI(req map[string]any, timeoutSec int) (map[string]any, error) {
	if setup.IsIsolated() {
		return nil, contract.Usage("独立浏览器不操作日常 Chrome 的界面", "extensions")
	}
	if runtime.GOOS != "darwin" {
		return nil, contract.NewFailure("UNSUPPORTED_PLATFORM", "界面操作只支持 macOS 的 Google Chrome", "")
	}
	if timeoutSec <= 0 {
		timeoutSec = 10
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutSec)*time.Second)
	defer cancel()
	payload, _ := json.Marshal(req)
	cmd := exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", dom.MacExtensionsScript(), string(payload))
	out, err := cmd.Output()
	if err != nil {
		op := strVal(req["operation"])
		dry, _ := req["dryRun"].(bool)
		mayHaveActed := op != "list" && op != "settings" && !dry
		code := "ACCESSIBILITY_ERROR"
		if ctx.Err() == context.DeadlineExceeded {
			code = "TIMEOUT"
		}
		if mayHaveActed {
			return nil, contract.NewFailure(code, "未能取得 macOS 辅助功能的响应", "先核对扩展管理页，勿自动重复操作", map[string]any{"outcome": "unknown"})
		}
		return nil, contract.NewFailure(code, "未能取得 macOS 辅助功能的响应", "检查辅助功能权限以及 Chrome 窗口", map[string]any{"dispatched": false})
	}
	var res map[string]any
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, contract.NewFailure("ACCESSIBILITY_ERROR", "辅助功能返回格式无效", "")
	}
	if errObj, ok := res["error"].(map[string]any); ok && errObj != nil {
		details := map[string]any{}
		for k, v := range errObj {
			if k != "code" && k != "message" && k != "hint" {
				details[k] = v
			}
		}
		return nil, contract.NewFailure(strVal(errObj["code"]), strVal(errObj["message"]), strVal(errObj["hint"]), details)
	}
	return res, nil
}

func waitReconnected(prev bridge.Peer, extID string, timeoutSec int) (map[string]any, error) {
	if timeoutSec <= 0 {
		timeoutSec = 10
	}
	deadline := time.Now().Add(time.Duration(timeoutSec) * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
		all, err := bridge.Peers("")
		if err != nil {
			continue
		}
		var matches []bridge.Peer
		for _, p := range all {
			if p.Profile == prev.Profile && p.Mode == prev.Mode && p.ExtensionManagement && p.WorkerID != "" && p.WorkerID != prev.WorkerID {
				matches = append(matches, p)
			}
		}
		if len(matches) == 1 {
			peer := matches[0]
			raw, err := bridge.SendToPeer(peer, "extensions", map[string]any{"operation": "info", "value": extID}, timeoutSec)
			if err == nil {
				if m, ok := raw.(map[string]any); ok {
					if item, ok := m["item"].(map[string]any); ok && item["self"] == true && item["enabled"] == true {
						return map[string]any{
							"profile":         peer.Profile,
							"browser":         peer.Browser,
							"previousBrowser": prev.Browser,
							"item":            item,
							"dispatched":      true,
							"outcome":         "observed",
							"reconnected":     true,
						}, nil
					}
				}
			}
		}
	}
	return nil, contract.NewFailure("TIMEOUT", "等待 Browserctl 重载后重新连接超时", "先用 browserctl doctor 核对结果，勿自动重复操作", map[string]any{"outcome": "unknown"})
}

func Run(args []string, opts map[string]any) (map[string]any, error) {
	extID, err := setup.ExtensionID()
	if err != nil {
		return nil, err
	}
	op := args[0]
	val := ""
	if len(args) > 1 {
		val = args[1]
	}
	if op == "reload" && val == "" {
		val = extID
	}
	dryRun, _ := opts["dry-run"].(bool)
	timeoutSec := 0
	if t, ok := opts["timeout"].(int); ok {
		timeoutSec = t
	}
	req := map[string]any{"operation": op, "value": val, "filter": strVal(opts["filter"]), "dryRun": dryRun}
	via := ChooseRoute(args, opts, extID)

	attachMeta := func(err error) error {
		f := contract.AsFailure(err)
		f.Details["operation"] = op
		f.Details["via"] = via
		return f
	}

	if via == "native" {
		scope := bridge.Scope{Browser: strVal(opts["browser"]), Profile: strVal(opts["profile"]), Timeout: timeoutSec}
		peer, err := bridge.SelectPeer(scope, !dryRun)
		if err != nil {
			f := contract.AsFailure(err)
			if f.Code != "BRIDGE_UNAVAILABLE" || f.Details["dispatched"] == false {
				return nil, attachMeta(f)
			}
		}
		if err == nil && peer.ExtensionManagement {
			reload := op == "reload" && !dryRun
			if setup.IsIsolated() && op == "reload" {
				st, serr := bridge.DebugConnection("extensions", timeoutSec, map[string]any{"operation": "settings"})
				if serr == nil && st["developer"] != true {
					return nil, attachMeta(contract.NewFailure("DEVELOPER_MODE_OFF", "开发者模式关闭时原生重载可能使独立扩展停用",
						"使用 browserctl sandbox extensions reload 通过目录重载", map[string]any{"dispatched": false}))
				}
			}
			raw, rerr := bridge.SendToPeer(peer, "extensions", req, timeoutSec)
			if rerr != nil {
				f := contract.AsFailure(rerr)
				if !(reload && f.Code == "DISCONNECTED") {
					if !dryRun && op != "list" && op != "info" && op != "permissions" &&
						(f.Code == "RESULT_UNKNOWN" || f.Code == "DISCONNECTED" || f.Code == "BAD_FRAME" || f.Code == "TIMEOUT" || f.Code == "BRIDGE_UNAVAILABLE") {
						f.Details["outcome"] = "unknown"
						f.Hint = "先用 browserctl doctor 和 extensions list 核对结果，勿自动重复操作"
					}
					return nil, attachMeta(f)
				}
			}
			if reload {
				res, err := waitReconnected(peer, extID, timeoutSec)
				if err != nil {
					return nil, attachMeta(err)
				}
				res["operation"] = op
				res["via"] = via
				return res, nil
			}
			res, _ := raw.(map[string]any)
			if res == nil {
				res = map[string]any{}
			}
			res["operation"] = op
			res["via"] = via
			res["profile"] = peer.Profile
			res["browser"] = peer.Browser
			return res, nil
		}
		// Fallback to UI before dispatch if eligible.
		canUI := false
		for _, v := range contract.ExtensionSubops[op].Via {
			if v == "ui" {
				canUI = true
			}
		}
		if !setup.IsIsolated() && opts["via"] == nil && opts["browser"] == nil && opts["profile"] == nil && runtime.GOOS == "darwin" && canUI {
			via = "ui"
		} else {
			hint := "在 chrome://extensions/ 重新加载 Browserctl，再用 browserctl doctor 核对"
			if setup.IsIsolated() {
				hint = "请启动或重启独立浏览器"
			}
			return nil, attachMeta(contract.NewFailure("BRIDGE_UNAVAILABLE", "未连接到支持扩展管理的 Browserctl", hint))
		}
	}

	if via == "cdp" && !setup.IsIsolated() && !dryRun && op != "list" && op != "info" && op != "settings" {
		if ps, _ := bridge.Peers(""); len(ps) > 1 {
			return nil, attachMeta(contract.NewFailure("AMBIGUOUS_PROFILE", "多个配置已连接，Chrome 调试接口不能锁定其中的一个",
				"改用带 --profile 的原生操作、指定窗口的界面操作或独立浏览器", map[string]any{"dispatched": false}))
		}
	}

	var prevPeer *bridge.Peer
	if setup.IsIsolated() && op == "reload" && isSelf(val, extID) && !dryRun {
		if p, err := bridge.SelectPeer(bridge.Scope{}, false); err == nil {
			prevPeer = &p
		}
	}

	var res map[string]any
	if via == "ui" {
		res, err = runMacUI(req, timeoutSec)
	} else {
		res, err = bridge.DebugConnection("extensions", timeoutSec, req)
	}
	if err != nil {
		return nil, attachMeta(err)
	}
	if prevPeer != nil {
		if item, ok := res["item"].(map[string]any); ok && strVal(item["id"]) == extID {
			if rec, rerr := waitReconnected(*prevPeer, extID, timeoutSec); rerr == nil {
				for k, v := range rec {
					res[k] = v
				}
			}
		}
	}
	res["operation"] = op
	res["via"] = via
	return res, nil
}

// RunCDPExtensions runs inside __debug-host using the shared browser CDP WebSocket.
func RunCDPExtensions(req map[string]any, call host.DebugCall) (map[string]any, error) {
	op := strVal(req["operation"])
	val := strVal(req["value"])
	filter := strings.ToLower(strVal(req["filter"]))
	dryRun, _ := req["dryRun"].(bool)

	if op == "install" || op == "load-unpacked" {
		abs, err := filepath.EvalSymlinks(val)
		if err != nil {
			return nil, contract.NewFailure("NOT_FOUND", "扩展目录不存在", "检查目录路径", map[string]any{"dispatched": false})
		}
		abs, _ = filepath.Abs(abs)
		if st, err := os.Stat(filepath.Join(abs, "manifest.json")); err != nil || st.IsDir() {
			return nil, contract.NewFailure("INVALID_EXTENSION", "目录缺少 manifest.json", "指定包含 manifest.json 的扩展目录", map[string]any{"dispatched": false})
		}
		if dryRun {
			return map[string]any{"path": abs, "dispatched": false, "outcome": "preview"}, nil
		}
		res, err := call("Extensions.loadUnpacked", map[string]any{"path": abs}, "")
		if err != nil {
			return nil, err
		}
		return map[string]any{"id": res["id"], "path": abs, "dispatched": true, "outcome": "observed"}, nil
	}

	if op == "uninstall" {
		if dryRun {
			return map[string]any{"id": val, "dispatched": false, "outcome": "preview"}, nil
		}
		if _, err := call("Extensions.uninstall", map[string]any{"id": val}, ""); err != nil {
			return nil, err
		}
		return map[string]any{"id": val, "dispatched": true, "outcome": "observed"}, nil
	}

	// List unpacked extensions via Extensions.getExtensions or targets fallback.
	if op == "list" || op == "info" || op == "reload" {
		res, err := call("Extensions.getExtensions", map[string]any{}, "")
		if err != nil {
			return nil, err
		}
		rawItems, _ := res["extensions"].([]any)
		var items []map[string]any
		for _, it := range rawItems {
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			name := strVal(m["name"])
			id := strVal(m["id"])
			if op == "list" && filter != "" && !strings.Contains(strings.ToLower(name), filter) && !strings.Contains(id, filter) {
				continue
			}
			items = append(items, m)
		}
		if op == "list" {
			return map[string]any{"items": items}, nil
		}
		key := strings.ToLower(val)
		var hits []map[string]any
		for _, it := range items {
			if strVal(it["id"]) == key || strings.ToLower(strVal(it["name"])) == key {
				hits = append(hits, it)
			}
		}
		if len(hits) == 0 {
			return nil, contract.NewFailure("NOT_FOUND", "没有匹配的未打包扩展", "先用 extensions list --via cdp 核对", map[string]any{"dispatched": false})
		}
		if len(hits) > 1 {
			return nil, contract.NewFailure("AMBIGUOUS_TARGET", "同名扩展不止一个，请指定唯一 ID", "", map[string]any{"dispatched": false})
		}
		hit := hits[0]
		if op == "info" {
			return map[string]any{"item": hit}, nil
		}
		extPath := strVal(hit["path"])
		if extPath == "" {
			return nil, contract.NewFailure("UNSUPPORTED_OPERATION", "该扩展没有本地路径，无法按目录重载", "", map[string]any{"dispatched": false})
		}
		if dryRun {
			return map[string]any{"item": hit, "path": extPath, "dispatched": false, "outcome": "preview"}, nil
		}
		reloaded, err := call("Extensions.loadUnpacked", map[string]any{"path": extPath}, "")
		if err != nil {
			return nil, err
		}
		return map[string]any{"item": hit, "id": reloaded["id"], "path": extPath, "dispatched": true, "outcome": "observed"}, nil
	}

	return nil, contract.NewFailure("UNSUPPORTED_OPERATION", "CDP 暂不支持此扩展操作", "用 schema extensions 查看可用方式", map[string]any{"dispatched": false})
}
