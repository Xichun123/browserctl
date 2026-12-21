package page

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Xichun123/browserctl/internal/bridge"
	"github.com/Xichun123/browserctl/internal/contract"
	"github.com/Xichun123/browserctl/internal/dom"
)

var prepareReasons = map[string]string{
	"STALE_REF":         "目标元素已经移除",
	"FRAME_UNSUPPORTED": "目标位于子框架，请先用 frames 并传 --frame",
	"DISABLED":          "目标已禁用",
	"NOT_VISIBLE":       "目标当前不可见",
	"OBSCURED":          "目标中心被其他元素遮挡",
	"WRONG_CONTROL":     "该控件不支持此操作",
	"OPTION_NOT_FOUND":  "没有该选项或选项已禁用",
	"FOCUS_FAILED":      "目标没有获得焦点",
}

var prepareHints = map[string]string{
	"STALE_REF":         "页面元素已变更，请重新 snapshot 后使用新引用",
	"FRAME_UNSUPPORTED": "先执行 browserctl frames 获取子框架 ID，再加 --frame ID 重试",
	"DISABLED":          "控件当前禁用，先完成前置勾选/输入，再重新 snapshot 核对",
	"NOT_VISIBLE":       "目标不在可见区域或已隐藏，先 scroll 到目标位置或重新 snapshot 核对",
	"OBSCURED":          "目标被 details.blocker 遮挡：先关闭弹窗/遮罩，或 scroll 后重新 snapshot 再操作",
	"WRONG_CONTROL":     "控件类型与命令不匹配：下拉框用 select、按钮/复选框用 click、输入框用 fill、文件框用 upload",
	"OPTION_NOT_FOUND":  "先用 snapshot 查看该 select 的可用 options（优先传 value，其次传可见 label）",
	"FOCUS_FAILED":      "控件未能获焦：检查是否被遮挡，或先 click 目标后再 fill/press",
}

func randomGroupID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "browserctl-" + hex.EncodeToString(b[:])
}

func withElement(chrome *bridge.Chrome, p map[string]any, target string, fn func(run func(kind string, data any) (map[string]any, error), objectID string) (map[string]any, error)) (map[string]any, error) {
	if target == "" && chrome.TextTarget == "" {
		return nil, contract.Usage("缺少元素引用或选择器", "")
	}
	objectGroup := randomGroupID()
	defer func() {
		_, _ = chrome.CDP("Runtime.releaseObjectGroup", map[string]any{"objectGroup": objectGroup})
	}()

	var obj map[string]any
	if strings.HasPrefix(target, "@") {
		backendNodeID, err := VerifyRef(chrome, target, p)
		if err != nil {
			return nil, err
		}
		res, err := chrome.CDP("DOM.resolveNode", map[string]any{"backendNodeId": backendNodeID, "objectGroup": objectGroup})
		if err != nil {
			return nil, err
		}
		obj, _ = res["object"].(map[string]any)
	} else {
		var expr string
		if chrome.TextTarget != "" {
			expr = dom.Call(dom.ExactTextFn, chrome.TextTarget)
		} else {
			expr = dom.Call(dom.LocateFn, target)
		}
		res, err := chrome.CDP("Runtime.evaluate", map[string]any{"expression": expr, "objectGroup": objectGroup})
		if err != nil {
			return nil, err
		}
		obj, err = ResultOf(res)
		if err != nil {
			return nil, err
		}
		if strOf(obj["type"]) == "number" {
			cnt, _ := numOf(obj["value"])
			many := cnt > 1
			code := "NOT_FOUND"
			msg := "找不到目标元素"
			if many {
				code = "AMBIGUOUS_TARGET"
				msg = "选择器匹配了多个元素"
			}
			return nil, contract.NewFailure(code, msg, "用 snapshot 返回的唯一引用", map[string]any{"matches": int(cnt), "dispatched": false})
		}
	}
	objectID := strOf(obj["objectId"])
	if objectID == "" {
		f := contract.NewFailure("STALE_REF", "元素不再可用", "重新 snapshot", map[string]any{"dispatched": false})
		f.Next = &contract.NextAction{Op: "snapshot"}
		return nil, f
	}

	run := func(kind string, data any) (map[string]any, error) {
		args := []map[string]any{
			{"value": kind},
			{"value": data},
			{"value": p["origin"]},
			{"value": strOf(p["url"])},
			{"value": chrome.Frame != ""},
		}
		res, err := chrome.CDP("Runtime.callFunctionOn", map[string]any{
			"objectId":            objectID,
			"functionDeclaration": dom.Method(dom.PrepareFn),
			"returnByValue":       true,
			"arguments":           args,
		})
		if err != nil {
			return nil, err
		}
		ro, err := ResultOf(res)
		if err != nil {
			return nil, err
		}
		val, ok := ro["value"].(map[string]any)
		if !ok || val == nil {
			return nil, contract.NewFailure("PAGE_ERROR", "未取得元素状态", "重新 snapshot")
		}
		if errCode := strOf(val["error"]); errCode != "" {
			details := map[string]any{"dispatched": false}
			if b, ok := val["blocker"]; ok && b != nil {
				details["blocker"] = b
			}
			msg := prepareReasons[errCode]
			if msg == "" {
				msg = errCode
			}
			hint := prepareHints[errCode]
			if hint == "" {
				hint = "请检查页面并重新 snapshot"
			}
			return nil, contract.NewFailure(errCode, msg, hint, details)
		}
		return val, nil
	}

	return fn(run, objectID)
}

func ReadTarget(chrome *bridge.Chrome, p map[string]any, target string, opts map[string]any) (map[string]any, error) {
	offset := intOpt(opts, "offset", 0)
	limit := intOpt(opts, "limit", 8000)
	res, err := withElement(chrome, p, target, func(run func(string, any) (map[string]any, error), _ string) (map[string]any, error) {
		return run("read", map[string]any{"offset": offset, "limit": limit})
	})
	if err != nil {
		return nil, err
	}
	txt := strOf(res["text"])
	totF, _ := numOf(res["total"])
	out := map[string]any{"external_data": true, "text": txt}
	for k, v := range SliceInfo(offset, len([]rune(txt)), int(totF)) {
		out[k] = v
	}
	return out, nil
}

func ClipTarget(chrome *bridge.Chrome, p map[string]any, target string) (map[string]any, error) {
	return withElement(chrome, p, target, func(run func(string, any) (map[string]any, error), _ string) (map[string]any, error) {
		return run("clip", nil)
	})
}

func mouseStep(kind string, x, y float64, button string, clickCount int) []any {
	buttons := 0
	if button == "left" && kind != "mouseReleased" {
		buttons = 1
	}
	return []any{"Input.dispatchMouseEvent", map[string]any{
		"type":       kind,
		"x":          x,
		"y":          y,
		"button":     button,
		"clickCount": clickCount,
		"buttons":    buttons,
	}}
}

// WakeBackgroundFrame forces a single lightweight 1x1 compositor frame on background tabs
// so Chromium runs rAF, IntersectionObserver, and virtualized infinite-scroll feeds
// without activating or stealing focus from the user's current tab.
func WakeBackgroundFrame(chrome *bridge.Chrome, p map[string]any) {
	if chrome == nil {
		return
	}
	if p != nil {
		if focused, _ := p["focused"].(bool); focused {
			return
		}
		if strings.HasPrefix(strings.ToLower(strOf(p["url"])), "chrome:") {
			return
		}
	}
	_, _ = chrome.CDP("Page.captureScreenshot", map[string]any{
		"format":      "jpeg",
		"quality":     1,
		"fromSurface": true,
		"clip":        map[string]any{"x": 0, "y": 0, "width": 1, "height": 1, "scale": 1},
	})
}

func sendInput(chrome *bridge.Chrome, p map[string]any, events [][]any) error {
	chrome.InputSent = true
	if focused, _ := p["focused"].(bool); focused {
		_, err := chrome.Sequence(events)
		return err
	}
	focus := "Emulation.setFocusEmulationEnabled"
	seq := make([][]any, 0, len(events)+2)
	seq = append(seq, []any{focus, map[string]any{"enabled": true}})
	seq = append(seq, events...)
	seq = append(seq, []any{focus, map[string]any{"enabled": false}})
	if _, err := chrome.Sequence(seq); err != nil {
		_, _ = chrome.CDP(focus, map[string]any{"enabled": false})
		return err
	}
	return nil
}

var coordRe = regexp.MustCompile(`^xy:(\d+(?:\.\d+)?),(\d+(?:\.\d+)?)$`)

func ParseCoordinates(target string, viewport map[string]any) (float64, float64, bool, error) {
	if !strings.HasPrefix(target, "xy:") {
		return 0, 0, false, nil
	}
	m := coordRe.FindStringSubmatch(target)
	if m == nil {
		return 0, 0, false, contract.UsageField("click", "target", "xy:<x>,<y>", "坐标示例 xy:120,80", nil)
	}
	x, _ := strconv.ParseFloat(m[1], 64)
	y, _ := strconv.ParseFloat(m[2], 64)
	w, _ := numOf(viewport["width"])
	h, _ := numOf(viewport["height"])
	if x >= w || y >= h {
		return 0, 0, false, contract.NewFailure("OUTSIDE_VIEWPORT", "坐标超出可见区域", "重新 snapshot 查看 viewport", map[string]any{"viewport": viewport, "dispatched": false})
	}
	return x, y, true, nil
}

func pointerAction(chrome *bridge.Chrome, p map[string]any, cmd, from, to string, double bool) (map[string]any, error) {
	vp, _ := p["viewport"].(map[string]any)
	locatePt := func(t string) (float64, float64, error) {
		if x, y, ok, err := ParseCoordinates(t, vp); err != nil {
			return 0, 0, err
		} else if ok {
			if chrome.ToRootFunc != nil {
				return chrome.ToRootFunc(x, y)
			}
			return x, y, nil
		}
		res, err := withElement(chrome, p, t, func(run func(string, any) (map[string]any, error), _ string) (map[string]any, error) {
			return run(cmd, nil)
		})
		if err != nil {
			return 0, 0, err
		}
		x, _ := numOf(res["x"])
		y, _ := numOf(res["y"])
		if chrome.ToRootFunc != nil {
			return chrome.ToRootFunc(x, y)
		}
		return x, y, nil
	}

	px, py, err := locatePt(from)
	if err != nil {
		return nil, err
	}
	var steps [][]any
	if cmd == "click" && (strings.HasPrefix(from, "@") || chrome.TextTarget != "") {
		if err := sendInput(chrome, p, [][]any{mouseStep("mouseMoved", px, py, "none", 0)}); err != nil {
			return nil, err
		}
		if chrome.OpenedDialog != nil {
			chrome.ActionSent = true
			return map[string]any{"point": map[string]any{"x": px, "y": py}}, nil
		}
		nx, ny, err := locatePt(from)
		if err != nil {
			return nil, err
		}
		if px != nx || py != ny {
			return nil, contract.NewFailure("STALE_REF", "鼠标移入后目标位置改变", "请重新 snapshot 并核对目标", map[string]any{"dispatched": false})
		}
	} else {
		steps = append(steps, mouseStep("mouseMoved", px, py, "none", 0))
	}

	switch cmd {
	case "click":
		clicks := 1
		if double {
			clicks = 2
		}
		for i := 1; i <= clicks; i++ {
			steps = append(steps,
				mouseStep("mousePressed", px, py, "left", i),
				mouseStep("mouseReleased", px, py, "left", i),
			)
		}
	case "drag":
		ex, ey, err := locatePt(to)
		if err != nil {
			return nil, err
		}
		steps = append(steps, mouseStep("mousePressed", px, py, "left", 1))
		for i := 1; i <= 8; i++ {
			f := float64(i) / 8.0
			steps = append(steps, mouseStep("mouseMoved", px+(ex-px)*f, py+(ey-py)*f, "left", 0))
		}
		steps = append(steps, mouseStep("mouseReleased", ex, ey, "left", 1))
	}
	chrome.ActionSent = true
	if err := sendInput(chrome, p, steps); err != nil {
		return nil, err
	}
	return map[string]any{"point": map[string]any{"x": px, "y": py}}, nil
}

var labelRoles = map[string]bool{
	"textbox": true, "searchbox": true, "combobox": true, "listbox": true, "spinbutton": true,
	"radio": true, "checkbox": true, "switch": true, "slider": true, "date": true,
	"datetime": true, "inputtime": true, "button": true,
}

func SemanticTarget(chrome *bridge.Chrome, p map[string]any, opts map[string]any) (string, error) {
	res, err := chrome.CDP("Accessibility.getFullAXTree", nil)
	if err != nil {
		return "", err
	}
	nodes, _ := res["nodes"].([]any)
	docKey := DocumentKey(chrome.Target, chrome.Frame, p)
	internal := contract.NormalizeInternalURL(strOf(p["url"])) != ""
	all := ExtractElements(nodes, docKey, internal, nil)
	wantRole := strings.ToLower(strOf(opts["role"]))
	wantLabel := strOf(opts["label"])
	wantName := strOf(opts["name"])
	targetName := wantLabel
	if targetName == "" {
		targetName = wantName
	}
	normTarget := normalizeSpace(targetName)

	var matches []map[string]any
	for _, el := range all {
		role := strOf(el["role"])
		if wantRole != "" && role != wantRole {
			continue
		}
		if wantLabel != "" && !labelRoles[role] {
			continue
		}
		if normTarget != "" && normalizeSpace(strOf(el["name"])) != normTarget {
			continue
		}
		matches = append(matches, el)
	}
	if len(matches) != 1 {
		code := "NOT_FOUND"
		msg := "尚未找到匹配的控件"
		if len(matches) > 1 {
			code = "AMBIGUOUS_TARGET"
			msg = "存在同名控件，请指定唯一目标"
		}
		cands := make([]map[string]any, 0, min(5, len(matches)))
		for i := 0; i < len(matches) && i < 5; i++ {
			cands = append(cands, map[string]any{"ref": matches[i]["ref"], "role": matches[i]["role"], "name": matches[i]["name"]})
		}
		return "", contract.NewFailure(code, msg, "用 snapshot 查看控件角色和名称", map[string]any{
			"matches": len(matches), "candidates": cands, "dispatched": false,
		})
	}
	return strOf(matches[0]["ref"]), nil
}

func LoginState(chrome *bridge.Chrome, signedIn string) (map[string]any, error) {
	v, err := Evaluate(chrome, dom.Call(dom.LoginStateFn, signedIn))
	if err != nil {
		return nil, err
	}
	m, _ := v.(map[string]any)
	return m, nil
}

var retryableLookup = map[string]bool{
	"NOT_FOUND": true, "NOT_VISIBLE": true, "OBSCURED": true, "DISABLED": true, "OPTION_NOT_FOUND": true,
}

func Interact(chrome *bridge.Chrome, p map[string]any, req *contract.Request) (map[string]any, error) {
	chrome.InputSent = false
	chrome.ActionSent = false
	chrome.OpenedDialog = nil
	chrome.TextTarget = strOf(req.Opts["text"])
	defer func() { chrome.TextTarget = "" }()

	start := time.Now()
	waitSec := min(3, chrome.Timeout)
	if t, ok := req.Opts["timeout"].(int); ok && t > 0 {
		waitSec = t
	}
	if boolOpt(req.Opts, "no-wait") {
		waitSec = 0
	}
	deadline := start.Add(time.Duration(waitSec) * time.Second)
	tries := 0

	for {
		tries++
		target := ""
		if len(req.Args) > 0 {
			target = req.Args[0]
		}
		var err error
		if req.Opts["role"] != nil || req.Opts["name"] != nil || req.Opts["label"] != nil {
			target, err = SemanticTarget(chrome, p, req.Opts)
		}
		var out map[string]any
		if err == nil {
			args := append([]string{target}, req.Args[1:]...)
			out, err = performInput(chrome, p, req.Name, args, req.Opts)
		}
		if err == nil {
			return out, nil
		}
		f := contract.AsFailure(err)
		if !retryableLookup[f.Code] || chrome.InputSent || f.Details["dispatched"] == true {
			return nil, f
		}
		if time.Now().After(deadline) || waitSec == 0 {
			f.Details["dispatched"] = false
			f.Details["attempts"] = tries
			f.Details["waitedMs"] = time.Since(start).Milliseconds()
			if auth, aerr := LoginState(chrome, ""); aerr == nil && strOf(auth["status"]) == "login_required" {
				f.Details["login"] = "login_required"
				f.Hint = "检测到登录表单，请先核实登录状态"
			}
			return nil, f
		}
		rem := time.Until(deadline)
		time.Sleep(nextPollDelay(tries-1, rem))
		cur, err2 := Inspect(chrome, "ready", "", 0, 0, false, false)
		if err2 != nil {
			return nil, err2
		}
		if cur["origin"] != p["origin"] || strOf(cur["url"]) != strOf(p["url"]) {
			return nil, contract.NewFailure("STALE_PAGE", "等待控件期间页面改变", "重新 snapshot 核对", map[string]any{"dispatched": false})
		}
	}
}

func performInput(chrome *bridge.Chrome, p map[string]any, cmd string, args []string, opts map[string]any) (map[string]any, error) {
	target := ""
	if cmd == "press" || cmd == "scroll" {
		target = strOf(opts["target"])
	} else if len(args) > 0 {
		target = args[0]
	}

	switch cmd {
	case "scroll":
		px := intOpt(opts, "_pixels", 640)
		dx, dy := 0, 0
		switch args[0] {
		case "left":
			dx = -px
		case "right":
			dx = px
		case "up":
			dy = -px
		case "down":
			dy = px
		}
		delta := map[string]any{"left": dx, "top": dy}
		if target != "" {
			res, err := withElement(chrome, p, target, func(run func(string, any) (map[string]any, error), _ string) (map[string]any, error) {
				chrome.ActionSent = true
				return run("scroll", delta)
			})
			if err != nil {
				return nil, err
			}
			if !boolOpt(opts, "no-wait") {
				WakeBackgroundFrame(chrome, p)
			}
			return res, nil
		}
		chrome.ActionSent = true
		v, err := Evaluate(chrome, dom.Call(`function(dom, d){ return dom.scroll(d); }`, delta))
		if err != nil {
			return nil, err
		}
		if !boolOpt(opts, "no-wait") {
			WakeBackgroundFrame(chrome, p)
		}
		m, _ := v.(map[string]any)
		return m, nil

	case "press":
		events, err := KeyEvents(args[0])
		if err != nil {
			return nil, err
		}
		if target != "" {
			if _, err := withElement(chrome, p, target, func(run func(string, any) (map[string]any, error), _ string) (map[string]any, error) {
				return run("press", nil)
			}); err != nil {
				return nil, err
			}
		}
		chrome.ActionSent = true
		if err := sendInput(chrome, p, events); err != nil {
			return nil, err
		}
		return map[string]any{}, nil

	case "click", "hover", "drag":
		to := ""
		if len(args) > 1 {
			to = args[1]
		}
		return pointerAction(chrome, p, cmd, args[0], to, boolOpt(opts, "double"))
	}

	return withElement(chrome, p, target, func(run func(string, any) (map[string]any, error), objectID string) (map[string]any, error) {
		switch cmd {
		case "upload", "drop":
			dirMode := boolOpt(opts, "directory")
			rawPaths := args[1:]
			resolved := make([]string, 0, len(rawPaths))
			for _, rp := range rawPaths {
				abs, err := filepath.EvalSymlinks(rp)
				if err != nil {
					return nil, contract.UsageField(cmd, "file", "existing file or directory", "文件或目录不存在", nil)
				}
				abs, _ = filepath.Abs(abs)
				st, err := os.Stat(abs)
				if err != nil || (dirMode && !st.IsDir()) || (!dirMode && !st.Mode().IsRegular()) {
					return nil, contract.UsageField(cmd, "file", "matching file/directory type", "文件或目录类型不匹配", nil)
				}
				resolved = append(resolved, abs)
			}
			if cmd == "drop" {
				loc, err := run("drop", nil)
				if err != nil {
					return nil, err
				}
				x, _ := numOf(loc["x"])
				y, _ := numOf(loc["y"])
				if chrome.ToRootFunc != nil {
					x, y, err = chrome.ToRootFunc(x, y)
					if err != nil {
						return nil, err
					}
				}
				data := map[string]any{"items": []any{}, "files": resolved, "dragOperationsMask": 1}
				chrome.InputSent = true
				chrome.ActionSent = true
				_, err = chrome.Sequence([][]any{
					{"Input.dispatchDragEvent", map[string]any{"x": x, "y": y, "type": "dragEnter", "data": data}},
					{"Input.dispatchDragEvent", map[string]any{"x": x, "y": y, "type": "dragOver", "data": data}},
					{"Input.dispatchDragEvent", map[string]any{"x": x, "y": y, "type": "drop", "data": data}},
				})
				if err != nil {
					return nil, err
				}
				return map[string]any{"dropped": len(resolved)}, nil
			}
			if _, err := run("upload", map[string]any{"directory": dirMode, "count": len(resolved)}); err != nil {
				return nil, err
			}
			chrome.InputSent = true
			chrome.ActionSent = true
			if _, err := chrome.CDP("DOM.setFileInputFiles", map[string]any{"objectId": objectID, "files": resolved}); err != nil {
				return nil, err
			}
			up, err := run("uploaded", nil)
			if err != nil {
				return nil, err
			}
			cnt, _ := numOf(up["files"])
			if int(cnt) == 0 || (!dirMode && int(cnt) != len(resolved)) {
				return nil, contract.NewFailure("UPLOAD_FAILED", "文件数量与预期不一致", "检查文件访问权限及控件状态", map[string]any{"dispatched": true})
			}
			return map[string]any{"files": int(cnt)}, nil

		case "select":
			val := args[1]
			if _, err := run("option", val); err != nil {
				return nil, err
			}
			chrome.InputSent = true
			chrome.ActionSent = true
			res, err := run("select", val)
			if err != nil {
				return nil, err
			}
			if ok, _ := res["selected"].(bool); !ok {
				return nil, contract.NewFailure("SELECTION_FAILED", "页面未保留该选项", "用 snapshot 查看该 select 的可用 options（优先传 value，其次可见 label），并确认页面脚本未重置选项")
			}
			return res, nil

		case "fill":
			text := args[1]
			appendMode := boolOpt(opts, "append")
			prep, err := run("fill", appendMode)
			if err != nil {
				return nil, err
			}
			prior, _ := prep["prior"].(bool)
			chrome.InputSent = true
			if text != "" {
				chrome.ActionSent = true
				if _, err := chrome.CDP("Input.insertText", map[string]any{"text": text}); err != nil {
					return nil, err
				}
			} else if prior && !appendMode {
				chrome.ActionSent = true
				if _, err := run("clear", nil); err != nil {
					return nil, err
				}
			}
			chk, err := run("filled", map[string]any{"text": text, "append": appendMode})
			if err != nil {
				return nil, err
			}
			if ok, _ := chk["matched"].(bool); !ok {
				return nil, contract.NewFailure("VALUE_MISMATCH", "输入内容与页面保留的值不一致", "检查网站的格式要求，避免重复输入", map[string]any{"dispatched": true})
			}
			out := map[string]any{"filled": true}
			if v, ok := chk["value"]; ok {
				out["value"] = v
			}
			return out, nil
		}
		return nil, contract.Usage("不支持的输入命令", cmd)
	})
}
