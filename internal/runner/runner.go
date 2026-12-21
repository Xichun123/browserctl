package runner

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Xichun123/browserctl/internal/bridge"
	"github.com/Xichun123/browserctl/internal/contract"
	"github.com/Xichun123/browserctl/internal/extensions"
	"github.com/Xichun123/browserctl/internal/host"
	"github.com/Xichun123/browserctl/internal/network"
	"github.com/Xichun123/browserctl/internal/page"
	"github.com/Xichun123/browserctl/internal/setup"
	"github.com/Xichun123/browserctl/internal/store"
)

func strOpt(opts map[string]any, key string) string {
	s, _ := opts[key].(string)
	return s
}

func intOpt(opts map[string]any, key string, def int) int {
	if v, ok := opts[key]; ok && v != nil {
		if i, ok := v.(int); ok {
			return i
		}
		if f, ok := v.(float64); ok {
			return int(f)
		}
	}
	return def
}

func boolOpt(opts map[string]any, key string) bool {
	b, _ := opts[key].(bool)
	return b
}

func randomToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func externalUtility(name string, args []string) ([]byte, error) {
	candidates := []string{name, "/opt/homebrew/bin/" + name, "/usr/local/bin/" + name, "/usr/bin/" + name}
	var lastErr error
	for _, c := range candidates {
		path, err := exec.LookPath(c)
		if err != nil {
			lastErr = err
			continue
		}
		return exec.Command(path, args...).Output()
	}
	return nil, lastErr
}

func localRegularFile(input string) (string, error) {
	abs, err := filepath.Abs(input)
	if err != nil {
		return "", contract.NewFailure("NOT_FOUND", "本地文件不存在", "请确认文件路径")
	}
	realPath, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", contract.NewFailure("NOT_FOUND", "本地文件不存在或不是普通文件", "请确认文件路径")
	}
	st, err := os.Stat(realPath)
	if err != nil || !st.Mode().IsRegular() {
		return "", contract.NewFailure("NOT_FOUND", "本地文件不存在或不是普通文件", "请确认文件路径")
	}
	return realPath, nil
}

func readPDF(input string, opts map[string]any) (map[string]any, error) {
	p, err := localRegularFile(input)
	if err != nil {
		return nil, err
	}
	args := []string{"-layout"}
	pageNum := intOpt(opts, "page", 0)
	if pageNum > 0 {
		args = append(args, "-f", strconv.Itoa(pageNum), "-l", strconv.Itoa(pageNum))
	}
	args = append(args, p, "-")
	out, err := externalUtility("pdftotext", args)
	if err != nil {
		return nil, contract.NewFailure("FILE_READ_FAILED", "无法提取 PDF 文本", "检查本机是否安装 pdftotext，或文件是否损坏")
	}
	runes := []rune(string(out))
	offset := intOpt(opts, "offset", 0)
	// Conservative default 12000 chars (was 100000 -> exceeded pi 50 KiB cap!).
	limit := intOpt(opts, "limit", 12000)
	start := min(offset, len(runes))
	end := min(len(runes), start+limit)
	res := map[string]any{
		"external_data": true,
		"path":          p,
		"page":          nil,
		"text":          string(runes[start:end]),
	}
	if pageNum > 0 {
		res["page"] = pageNum
	}
	for k, v := range page.SliceInfo(start, end-start, len(runes)) {
		res[k] = v
	}
	return res, nil
}

func renderPDF(input, output string, opts map[string]any) (map[string]any, error) {
	inPath, err := localRegularFile(input)
	if err != nil {
		return nil, err
	}
	outPath, err := network.CheckExclusivePath(output)
	if err != nil {
		return nil, err
	}
	pg := intOpt(opts, "page", 1)
	if boolOpt(opts, "dry-run") {
		return map[string]any{"input": inPath, "path": outPath, "page": pg, "dispatched": false, "outcome": "preview"}, nil
	}
	tmpDir, err := os.MkdirTemp(filepath.Dir(outPath), ".browserctl-pdf-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)
	base := filepath.Join(tmpDir, "page")
	if _, err := externalUtility("pdftoppm", []string{"-png", "-f", strconv.Itoa(pg), "-l", strconv.Itoa(pg), "-singlefile", inPath, base}); err != nil {
		return nil, contract.NewFailure("FILE_READ_FAILED", "无法把 PDF 页面渲染为图片", "检查本机是否安装 pdftoppm，或文件是否损坏")
	}
	if err := os.Rename(base+".png", outPath); err != nil {
		return nil, err
	}
	st, err := os.Stat(outPath)
	if err != nil {
		return nil, err
	}
	return map[string]any{"path": outPath, "page": pg, "bytes": st.Size()}, nil
}

func readDownloadedFile(path string, limit int) (map[string]any, error) {
	if path == "" {
		return nil, nil
	}
	if limit <= 0 {
		// Conservative default 12000 chars (was 200000 -> exceeded pi 50 KiB cap!).
		limit = 12000
	}
	if strings.EqualFold(filepath.Ext(path), ".pdf") {
		out, err := externalUtility("pdftotext", []string{"-layout", path, "-"})
		if err != nil {
			return nil, contract.NewFailure("FILE_READ_FAILED", "无法提取 PDF 文本", "检查本机是否安装 pdftotext")
		}
		runes := []rune(string(out))
		end := min(limit, len(runes))
		return map[string]any{"format": "pdf", "text": string(runes[:end]), "has_more": end < len(runes), "total": len(runes)}, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, contract.NewFailure("FILE_READ_FAILED", "无法读取下载文件", "检查文件是否存在和权限")
	}
	runes := []rune(string(raw))
	end := min(limit, len(runes))
	return map[string]any{"format": "text", "text": string(runes[:end]), "has_more": end < len(runes), "total": len(runes), "bytes": len(raw)}, nil
}

func capturePage(chrome *bridge.Chrome, cmd string, opts map[string]any) (map[string]any, error) {
	var dataB64 string
	if cmd == "pdf" {
		paper := strOpt(opts, "paper")
		if paper == "" {
			paper = "a4"
		}
		dims := map[string][2]float64{"a4": {8.2677, 11.6929}, "letter": {8.5, 11}, "legal": {8.5, 14}}[paper]
		params := map[string]any{"printBackground": true, "paperWidth": dims[0], "paperHeight": dims[1], "landscape": boolOpt(opts, "landscape")}
		if sc, ok := opts["scale"].(float64); ok {
			params["scale"] = sc
		}
		res, err := chrome.CDP("Page.printToPDF", params)
		if err != nil {
			return nil, err
		}
		dataB64, _ = res["data"].(string)
	} else {
		var clip map[string]any
		if tgt := strOpt(opts, "target"); tgt != "" {
			p, err := page.Inspect(chrome, "ready", "", 0, 0, false, false)
			if err != nil {
				return nil, err
			}
			clip, err = page.ClipTarget(chrome, p, tgt)
			if err != nil {
				return nil, err
			}
		}
		if boolOpt(opts, "full") {
			metrics, err := chrome.CDP("Page.getLayoutMetrics", nil)
			if err != nil {
				return nil, err
			}
			cs, _ := metrics["cssContentSize"].(map[string]any)
			w, _ := cs["width"].(float64)
			h, _ := cs["height"].(float64)
			if w*h > 120000000 {
				return nil, contract.NewFailure("TOO_LARGE", "页面太大，请截取可见区域", "去掉 --full 截取当前可见视口，或用 --target <CSS> 仅截取目标区域")
			}
			clip = map[string]any{"x": 0, "y": 0, "width": w, "height": h, "scale": 1}
		}
		params := map[string]any{"format": "png", "fromSurface": true, "captureBeyondViewport": clip != nil}
		if clip != nil {
			params["clip"] = clip
		}
		res, err := chrome.CDP("Page.captureScreenshot", params)
		if err != nil {
			return nil, err
		}
		dataB64, _ = res["data"].(string)
	}
	return map[string]any{"base64": dataB64}, nil
}

func saveExport(cmd, path string, data map[string]any) (map[string]any, error) {
	b64, _ := data["base64"].(string)
	content, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, contract.NewFailure("EXPORT_FAILED", "Chrome 未生成有效文件", "先用 read 或 snapshot 确认页面已就绪（非空白页或受限内部页），再重试导出")
	}
	var sig []byte
	if cmd == "screenshot" {
		sig = []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}
	} else {
		sig = []byte("%PDF-")
	}
	if len(content) < len(sig) || !bytes.Equal(content[:len(sig)], sig) {
		return nil, contract.NewFailure("EXPORT_FAILED", "Chrome 未生成有效文件", "先用 read 或 snapshot 确认页面已就绪（非空白页或受限内部页），再重试导出")
	}
	return network.WriteExclusive(path, content)
}

func waitForDownload(chrome *bridge.Chrome, opts map[string]any) (map[string]any, error) {
	deadline := time.Now().Add(time.Duration(chrome.Timeout) * time.Second)
	var latest map[string]any
	for {
		raw, err := chrome.Command("operationEvents", map[string]any{"type": "download"})
		if err != nil {
			return nil, err
		}
		arr, _ := raw.([]any)
		if len(arr) > 1 {
			return nil, contract.NewFailure("AMBIGUOUS_DOWNLOAD", "点击后发起了多个下载", "用 downloads 核对下载编号，再单独读取目标文件", map[string]any{"dispatched": true, "downloads": arr})
		}
		if len(arr) == 1 {
			latest, _ = arr[0].(map[string]any)
			st, _ := latest["state"].(string)
			if boolOpt(opts, "no-wait") || st == "complete" || st == "interrupted" {
				break
			}
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			break
		}
		if rem > 150*time.Millisecond {
			rem = 150 * time.Millisecond
		}
		time.Sleep(rem)
	}
	if latest == nil {
		return nil, contract.NewFailure("DOWNLOAD_NOT_FOUND", "点击后没有发现归属于本次操作的下载", "先用 browserctl downloads 检查是否已异步触发下载，或用 snapshot 确认点击是否生效", map[string]any{"dispatched": true})
	}
	st, _ := latest["state"].(string)
	if st != "complete" && !boolOpt(opts, "no-wait") {
		return nil, contract.NewFailure("DOWNLOAD_FAILED", "下载未完成", "用 browserctl downloads 核对状态", map[string]any{"dispatched": true, "download": latest})
	}
	if boolOpt(opts, "read") && st == "complete" {
		fn, _ := latest["filename"].(string)
		content, err := readDownloadedFile(fn, intOpt(opts, "limit", 12000))
		if err != nil {
			return nil, err
		}
		latest["content"] = content
	}
	return latest, nil
}

func findNewTab(chrome *bridge.Chrome, opts map[string]any) (map[string]any, error) {
	deadline := time.Now().Add(time.Duration(chrome.Timeout) * time.Second)
	for {
		raw, err := chrome.Command("operationEvents", map[string]any{"type": "tab"})
		if err != nil {
			return nil, err
		}
		arr, _ := raw.([]any)
		if len(arr) == 1 {
			m, _ := arr[0].(map[string]any)
			tabStr, _ := m["tab"].(string)
			tgt := store.Target{Tab: tabStr, Browser: chrome.Target.Browser, Profile: chrome.Target.Profile}
			nt := strOpt(opts, "new-tab")
			if err := store.BindSession(nt, tgt, true, strOpt(opts, "workspace")); err != nil {
				return nil, err
			}
			return map[string]any{
				"tab": tabStr, "browser": tgt.Browser, "profile": tgt.Profile,
				"url": m["url"], "title": m["title"], "session": nt, "bound": true, "windowType": m["windowType"],
			}, nil
		}
		if len(arr) > 1 {
			return nil, contract.NewFailure("AMBIGUOUS_TAB", "点击后打开了多个归属于本次操作的新标签", "用 tabs 核对并手动 use 目标标签", map[string]any{"dispatched": true, "tabs": arr})
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			break
		}
		if rem > 150*time.Millisecond {
			rem = 150 * time.Millisecond
		}
		time.Sleep(rem)
	}
	return nil, contract.NewFailure("NEW_TAB_NOT_FOUND", "点击后没有发现归属于本次操作的新标签", "用 read 或 snapshot 检查是否改为当前标签跳转，或用 browserctl tabs 查看是否已异步打开新标签", map[string]any{"dispatched": true})
}

func OnTab(chrome *bridge.Chrome, req *contract.Request) (map[string]any, error) {
	name := req.Name
	opts := req.Opts
	first := ""
	second := ""
	if len(req.Args) > 0 {
		first = req.Args[0]
	}
	if len(req.Args) > 1 {
		second = req.Args[1]
	}
	chrome.OperationToken = req.OperationToken

	switch name {
	case "open":
		p, err := page.WaitForNavigation(chrome, nil)
		if err != nil {
			return nil, err
		}
		return page.Summary(p), nil
	case "resume":
		p, err := page.Inspect(chrome, "ready", "", 0, 0, false, false)
		if err != nil {
			return nil, err
		}
		return page.Summary(p), nil
	case "close":
		chrome.MayHaveWritten = true
		if _, err := chrome.Command("close", nil); err != nil {
			return nil, err
		}
		return map[string]any{"closed": true}, nil
	case "switch", "detach", "cookies":
		raw, err := chrome.Command(name, nil)
		if err != nil {
			return nil, err
		}
		m, _ := raw.(map[string]any)
		return m, nil
	case "group", "bookmark":
		params := map[string]any{}
		if first != "" {
			params["title"] = first
		}
		raw, err := chrome.Command(name, params)
		if err != nil {
			return nil, err
		}
		m, _ := raw.(map[string]any)
		return m, nil
	case "pin", "mute":
		raw, err := chrome.Command(name, map[string]any{"enabled": first == "on"})
		if err != nil {
			return nil, err
		}
		m, _ := raw.(map[string]any)
		return m, nil
	case "zoom":
		params := map[string]any{}
		if f, ok := opts["_zoomFactor"].(float64); ok {
			params["factor"] = f
		}
		raw, err := chrome.Command(name, params)
		if err != nil {
			return nil, err
		}
		m, _ := raw.(map[string]any)
		return m, nil
	case "snapshot":
		return page.Snapshot(chrome, opts)
	case "frames":
		raw, err := chrome.Command("frames", nil)
		if err != nil {
			return nil, err
		}
		return map[string]any{"frames": raw}, nil
	case "auth":
		return page.LoginState(chrome, strOpt(opts, "signed-in"))
	case "watch":
		if first != "" && !strings.HasPrefix(first, "@") {
			st, err := page.WaitForTargetChange(chrome, first)
			if err != nil {
				return nil, err
			}
			return map[string]any{"changed": true, "target": first, "state": st}, nil
		}
		base, err := page.Inspect(chrome, "ready", "", 0, 8000, true, false)
		if err != nil {
			return nil, err
		}
		cur, err := page.WaitForChange(chrome, base)
		if err != nil {
			return nil, err
		}
		out := page.Summary(cur)
		out["changed"] = true
		out["change"] = map[string]any{"text": cur["text"] != base["text"], "controls": cur["controls"] != base["controls"]}
		return out, nil
	case "wait":
		if first == "change" {
			base, err := page.Inspect(chrome, "ready", "", 0, 8000, true, false)
			if err != nil {
				return nil, err
			}
			cur, err := page.WaitForChange(chrome, base)
			if err != nil {
				return nil, err
			}
			out := page.Summary(cur)
			out["matched"] = true
			out["condition"] = "change"
			return out, nil
		}
		p, err := page.WaitFor(chrome, first, second, boolOpt(opts, "exact"), nil)
		if err != nil {
			return nil, err
		}
		out := page.Summary(p)
		out["matched"] = true
		return out, nil
	case "history":
		res, err := chrome.CDP("Page.getNavigationHistory", nil)
		if err != nil {
			return nil, err
		}
		rawEntries, _ := res["entries"].([]any)
		entries := make([]map[string]any, 0, len(rawEntries))
		for _, e := range rawEntries {
			if m, ok := e.(map[string]any); ok {
				entries = append(entries, map[string]any{"title": m["title"], "url": m["url"]})
			}
		}
		return map[string]any{"currentIndex": res["currentIndex"], "entries": entries}, nil
	case "read":
		offset := intOpt(opts, "offset", 0)
		limit := intOpt(opts, "limit", 8000)
		outPath := strOpt(opts, "out")
		if outPath != "" {
			if _, err := network.CheckExclusivePath(outPath); err != nil {
				return nil, err
			}
		}
		writeReadOut := func(p map[string]any, fullText, format string, vp bool) (map[string]any, error) {
			info, err := network.WriteExclusive(outPath, []byte(fullText))
			if err != nil {
				return nil, err
			}
			runes := []rune(fullText)
			preview := fullText
			if len(runes) > 300 {
				preview = string(runes[:300])
			}
			out := page.Summary(p)
			out["external_data"] = true
			if format != "" {
				out["format"] = format
			}
			if vp {
				out["viewport"] = true
			}
			out["output"] = info
			out["chars"] = len(runes)
			out["preview"] = preview
			return out, nil
		}
		if first != "" {
			p, err := page.Inspect(chrome, "ready", "", 0, 0, false, false)
			if err != nil {
				return nil, err
			}
			readOpts := opts
			if outPath != "" {
				readOpts = map[string]any{"offset": 0, "limit": 10000000}
			}
			rt, err := page.ReadTarget(chrome, p, first, readOpts)
			if err != nil {
				return nil, err
			}
			if outPath != "" {
				txt, _ := rt["text"].(string)
				return writeReadOut(p, txt, "", false)
			}
			out := page.Summary(p)
			for k, v := range rt {
				out[k] = v
			}
			return out, nil
		}
		format := strOpt(opts, "format")
		if format == "article" || format == "markdown" {
			art, err := page.ExtractOnce(chrome, "article", opts)
			if err != nil {
				return nil, err
			}
			p, err := page.Inspect(chrome, "ready", "", 0, 0, false, false)
			if err != nil {
				return nil, err
			}
			item, _ := art["items"].(map[string]any)
			key := "text"
			if format == "markdown" {
				key = "markdown"
			}
			full, _ := item[key].(string)
			if outPath != "" {
				return writeReadOut(p, full, format, false)
			}
			runes := []rune(full)
			start := min(offset, len(runes))
			end := min(len(runes), start+limit)
			out := page.Summary(p)
			out["external_data"] = true
			out["format"] = format
			out["text"] = string(runes[start:end])
			for k, v := range page.SliceInfo(start, end-start, len(runes)) {
				out[k] = v
			}
			return out, nil
		}
		vp := boolOpt(opts, "viewport")
		reqLim := limit
		reqOff := offset
		if vp {
			reqLim = 0
		} else if outPath != "" {
			reqOff = 0
			reqLim = 10000000
		}
		p, err := page.Inspect(chrome, "ready", "", reqOff, reqLim, false, false)
		if err != nil {
			return nil, err
		}
		if vp {
			txt, err := page.ViewportText(chrome)
			if err != nil {
				return nil, err
			}
			if outPath != "" {
				return writeReadOut(p, txt, "", true)
			}
			runes := []rune(txt)
			start := min(offset, len(runes))
			end := min(len(runes), start+limit)
			out := page.Summary(p)
			out["external_data"] = true
			out["viewport"] = true
			out["text"] = string(runes[start:end])
			for k, v := range page.SliceInfo(start, end-start, len(runes)) {
				out[k] = v
			}
			return out, nil
		}
		txt, _ := p["text"].(string)
		if outPath != "" {
			return writeReadOut(p, txt, "", false)
		}
		out := page.Summary(p)
		out["external_data"] = true
		totF, _ := p["total"].(float64)
		out["text"] = txt
		for k, v := range page.SliceInfo(offset, len([]rune(txt)), int(totF)) {
			out[k] = v
		}
		return out, nil
	case "extract":
		return page.ExtractOnce(chrome, first, opts)
	case "screenshot", "pdf":
		return capturePage(chrome, name, opts)
	case "network":
		return network.Command(chrome, req)
	case "console":
		params := map[string]any{"action": first}
		if lim := intOpt(opts, "limit", 0); lim > 0 {
			params["limit"] = lim
		}
		raw, err := chrome.Command("console", params)
		if err != nil {
			return nil, err
		}
		m, _ := raw.(map[string]any)
		return m, nil
	case "dialog":
		params := map[string]any{"action": first}
		if second != "" {
			params["promptText"] = second
		}
		raw, err := chrome.Command("dialog", params)
		if err != nil {
			return nil, err
		}
		m, _ := raw.(map[string]any)
		return m, nil
	case "drop":
		p, err := page.Inspect(chrome, "ready", "", 0, 0, false, false)
		if err != nil {
			return nil, err
		}
		res, err := page.Interact(chrome, p, req)
		if err != nil {
			return nil, err
		}
		if chrome.OpenedDialog != nil {
			res["dispatched"] = true
			res["outcome"] = "dialog_opened"
			res["dialog"] = chrome.OpenedDialog
			res["hint"] = "操作触发了原生弹窗，先核对弹窗内容，再用 dialog accept 或 dialog dismiss 处理"
		}
		return res, nil
	case "go", "back", "forward", "reload":
		before := chrome.FailedPage
		if before == nil {
			var err error
			before, err = page.Inspect(chrome, "ready", "", 0, 0, false, false)
			if err != nil {
				if contract.AsFailure(err).Code == "LOAD_FAILED" {
					// Recover cleanly when the tab is currently parked on chrome-error:// after a prior failed load.
					raw, _ := page.InspectRaw(chrome, "ready", "", 0, 0, false, false)
					before = raw
				} else {
					return nil, err
				}
			}
		}
		if chrome.CheckPage != nil && before != nil {
			if err := chrome.CheckPage(before); err != nil {
				return nil, err
			}
		}
		chrome.MayHaveWritten = true
		return page.Navigate(chrome, name, first, before)
	case "eval":
		if _, err := page.Inspect(chrome, "ready", "", 0, 0, false, false); err != nil {
			return nil, err
		}
		chrome.MayHaveWritten = true
		val, err := page.Evaluate(chrome, "("+first+"\n)")
		if err != nil {
			return nil, err
		}
		if outPath := strOpt(opts, "out"); outPath != "" {
			saved, err := network.SaveBody(outPath, val, true)
			if err != nil {
				return nil, err
			}
			return map[string]any{"output": saved}, nil
		}
		return map[string]any{"value": val}, nil
	case "cdp":
		if _, err := page.Inspect(chrome, "ready", "", 0, 0, false, false); err != nil {
			return nil, err
		}
		chrome.MayHaveWritten = true
		params, _ := opts["_cdpParams"].(map[string]any)
		res, err := chrome.CDP(first, params)
		if err != nil {
			return nil, err
		}
		return map[string]any{"result": res}, nil
	}

	// Interactive actions (`click`, `hover`, `drag`, `fill`, `press`, `select`, `upload`, `scroll`, `exec`).
	condition := "text"
	expected := strOpt(opts, "after")
	if v := strOpt(opts, "after-url"); v != "" {
		condition = "url"
		expected = v
	} else if v := strOpt(opts, "after-visible"); v != "" {
		condition = "visible"
		expected = v
	}
	exact := boolOpt(opts, "exact")
	inspectCond := "ready"
	if expected != "" {
		inspectCond = condition
	}
	monLim := 0
	mon := boolOpt(opts, "monitor")
	if mon {
		monLim = 8000
	}
	p, err := page.Inspect(chrome, inspectCond, expected, 0, monLim, mon, exact)
	if err != nil {
		return nil, err
	}
	if chrome.CheckPage != nil {
		if err := chrome.CheckPage(p); err != nil {
			return nil, err
		}
	}
	if expected != "" && p["matched"] == true {
		return nil, contract.NewFailure("ALREADY_MATCHED", "操作前已满足结果条件，未执行操作",
			"核对已有结果，选择能识别本次操作的新回执", map[string]any{"dispatched": false, "condition": condition})
	}
	tracked := strOpt(opts, "new-tab") != "" || boolOpt(opts, "download")
	if tracked {
		if _, err := chrome.Command("operationBegin", map[string]any{"timeout": chrome.Timeout}); err != nil {
			return nil, err
		}
		defer func() { _, _ = chrome.Command("operationEnd", nil) }()
	}

	var base *network.ActionBaseline
	if boolOpt(opts, "network") || strOpt(opts, "after-response") != "" {
		base, err = network.BeforeAction(chrome)
		if err != nil {
			return nil, err
		}
	}

	chrome.MayHaveWritten = true
	var res map[string]any
	if name == "exec" {
		src := first
		if fPath := strOpt(opts, "file"); fPath != "" {
			b, err := os.ReadFile(fPath)
			if err != nil {
				return nil, contract.NewFailure("NOT_FOUND", "无法读取脚本文件", "检查 --file 路径")
			}
			src = string(b)
		}
		val, err := page.Evaluate(chrome, "(async () => {\n"+src+"\n})()")
		if err != nil {
			return nil, wrapActionErr(err, base, chrome.ActionSent)
		}
		if outPath := strOpt(opts, "out"); outPath != "" {
			saved, err := network.SaveBody(outPath, val, true)
			if err != nil {
				return nil, wrapActionErr(err, base, chrome.ActionSent)
			}
			res = map[string]any{"output": saved}
		} else {
			res = map[string]any{"value": val}
		}
	} else {
		res, err = page.Interact(chrome, p, req)
		if err != nil {
			return nil, wrapActionErr(err, base, chrome.ActionSent)
		}
	}

	output := map[string]any{"dispatched": true, "outcome": "dispatched"}
	for k, v := range res {
		output[k] = v
	}
	if chrome.OpenedDialog != nil {
		needsPost := expected != "" || mon || boolOpt(opts, "download") || strOpt(opts, "new-tab") != "" || strOpt(opts, "after-response") != ""
		if needsPost {
			return nil, wrapActionErr(contract.NewFailure(
				"DIALOG_OPEN",
				"操作触发了原生弹窗，后续状态检查被弹窗阻塞",
				"先用 dialog status 核对，再用 dialog accept 或 dialog dismiss 处理后再确认结果",
				map[string]any{"dialog": chrome.OpenedDialog},
			), base, true)
		}
		output["outcome"] = "dialog_opened"
		output["dialog"] = chrome.OpenedDialog
		output["hint"] = "操作触发了原生弹窗，先核对弹窗内容，再用 dialog accept 或 dialog dismiss 处理"
	}
	if expected != "" {
		afterP, err := page.WaitFor(chrome, condition, expected, exact, nil)
		if err != nil {
			return nil, wrapActionErr(err, base, true)
		}
		output["matched"] = true
		output["condition"] = condition
		output["outcome"] = "observed"
		if ex, ok := afterP["excerpt"].(string); ok && ex != "" {
			output["excerpt"] = ex
		}
		for k, v := range page.Summary(afterP) {
			output[k] = v
		}
	}
	if mon {
		afterP, err := page.Inspect(chrome, "ready", "", 0, 8000, true, false)
		if err != nil {
			return nil, wrapActionErr(err, base, true)
		}
		beforeT, _ := p["text"].(string)
		afterT, _ := afterP["text"].(string)
		idx := 0
		for idx < len(beforeT) && idx < len(afterT) && beforeT[idx] == afterT[idx] {
			idx++
		}
		excerpt := ""
		if beforeT != afterT {
			end := min(len(afterT), idx+300)
			excerpt = afterT[idx:end]
		}
		output["change"] = map[string]any{
			"navigated":       p["url"] != afterP["url"] || p["origin"] != afterP["origin"],
			"controlsChanged": p["controls"] != afterP["controls"],
			"textChanged":     beforeT != afterT,
			"excerpt":         excerpt,
		}
	}
	if boolOpt(opts, "download") {
		dl, err := waitForDownload(chrome, opts)
		if err != nil {
			return nil, wrapActionErr(err, base, true)
		}
		output["download"] = dl
	}
	if strOpt(opts, "new-tab") != "" {
		nt, err := findNewTab(chrome, opts)
		if err != nil {
			return nil, wrapActionErr(err, base, true)
		}
		output["newTab"] = nt
	}
	if ar := strOpt(opts, "after-response"); ar != "" {
		resp, err := network.WaitForResponse(chrome, base, ar, chrome.Timeout)
		if err != nil {
			return nil, wrapActionErr(err, base, true)
		}
		output["response"] = resp
		output["outcome"] = "observed"
	}
	if base != nil {
		netRes, err := network.AfterAction(chrome, base)
		if err != nil {
			f := contract.AsFailure(err)
			if f.Code == "TASK_PAUSED" {
				return nil, f
			}
			output["network"] = map[string]any{"since": base.Since, "unavailable": true, "reason": f.Code, "hint": "监听中断，先核对实际结果，不要重复操作"}
		} else {
			output["network"] = netRes
		}
	}
	return output, nil
}

func wrapActionErr(err error, base *network.ActionBaseline, actionSent bool) error {
	f := contract.AsFailure(err)
	if base != nil {
		f.Details["network"] = map[string]any{"since": base.Since}
	}
	if actionSent {
		f.Details["dispatched"] = true
	}
	return f
}

func checkInternalOperation(req *contract.Request) error {
	if !contract.InternalOps[req.Name] || boolOpt(req.Opts, "network") {
		return contract.NewFailure("UNSUPPORTED_OPERATION", "Chrome 内部页不支持此命令或 --network",
			"用 snapshot、read 和控件操作命令，详见 browserctl schema", map[string]any{"dispatched": false})
	}
	return nil
}

func createTab(rawURL string, opts map[string]any) (store.Target, error) {
	scope := bridge.Scope{Browser: strOpt(opts, "browser"), Profile: strOpt(opts, "profile"), Timeout: intOpt(opts, "timeout", 10)}
	peer, err := bridge.SelectPeer(scope, true)
	if err != nil {
		return store.Target{}, err
	}
	if contract.NormalizeInternalURL(rawURL) != "" {
		if !peer.InternalPages {
			return store.Target{}, contract.NewFailure("EXTENSION_UPDATE_REQUIRED", "请重新加载 Browserctl 扩展以支持内部页", "收好任务后执行 browserctl extensions reload", map[string]any{"dispatched": false})
		}
		st, err := bridge.DebugConnection("connect", intOpt(opts, "timeout", 0), nil)
		if err != nil {
			return store.Target{}, err
		}
		if st["internalPages"] != true {
			return store.Target{}, contract.NewFailure("DEBUG_UPDATE_REQUIRED", "当前调试进程不支持内部页", "空闲时执行 browserctl debug disconnect，再用 debug connect 重新授权", map[string]any{"dispatched": false})
		}
	}
	autoGroup := ""
	if !setup.IsIsolated() && !boolOpt(opts, "window") && !boolOpt(opts, "no-group") && strOpt(opts, "group") == "" {
		autoGroup = "Browserctl"
	}
	return bridge.OpenTab(rawURL, boolOpt(opts, "window"), strOpt(opts, "group"), autoGroup, scope, &peer)
}

func sameURLIgnoringTrailingSlash(a, b string) bool {
	return strings.TrimRight(a, "/") == strings.TrimRight(b, "/")
}

func closeAllOpened(opts map[string]any, readStdin func() (string, error)) (map[string]any, error) {
	all, err := store.ListSessions()
	if err != nil {
		return nil, err
	}
	scope := bridge.Scope{
		Browser: strOpt(opts, "browser"),
		Profile: strOpt(opts, "profile"),
		Timeout: intOpt(opts, "timeout", 10),
	}
	peers, err := bridge.MatchingPeers(scope, false, false)
	if err != nil {
		return nil, err
	}
	liveRows, err := bridge.ListTabs(scope, false)
	if err != nil {
		return nil, err
	}
	peerSet := make(map[string]bool, len(peers))
	for _, p := range peers {
		peerSet[p.Browser+":"+p.Profile] = true
	}
	liveByKey := make(map[string]map[string]any, len(liveRows))
	for _, row := range liveRows {
		k := fmt.Sprintf("%s:%s:%s", strOpt(row, "browser"), strOpt(row, "profile"), strOpt(row, "tab"))
		liveByKey[k] = row
	}

	scoped := scope.Browser != "" || scope.Profile != ""
	var candidates []store.SessionInfo
	var stale []store.SessionInfo
	skipped := []map[string]any{}

	for _, s := range all {
		if scoped && !peerSet[s.Browser+":"+s.Profile] && s.Browser != scope.Browser && s.Profile != scope.Profile {
			continue
		}
		if s.Origin != "opened" {
			skipped = append(skipped, map[string]any{"session": s.Session, "tab": s.Tab, "reason": "borrowed"})
			continue
		}
		if s.State != "ready" {
			skipped = append(skipped, map[string]any{"session": s.Session, "tab": s.Tab, "reason": s.State})
			continue
		}
		if s.Tab == "" {
			stale = append(stale, s)
			continue
		}
		live, found := liveByKey[s.Browser+":"+s.Profile+":"+s.Tab]
		if !found {
			stale = append(stale, s)
			continue
		}
		curURL := strOpt(live, "url")
		isActive, _ := live["active"].(bool)
		if isActive && s.LastURL != "" && curURL != "" && !sameURLIgnoringTrailingSlash(curURL, s.LastURL) {
			skipped = append(skipped, map[string]any{
				"session":    s.Session,
				"tab":        s.Tab,
				"reason":     "active_navigated_by_user",
				"lastUrl":    s.LastURL,
				"currentUrl": curURL,
			})
			continue
		}
		candidates = append(candidates, s)
	}

	if boolOpt(opts, "dry-run") {
		wouldClose := make([]map[string]any, 0, len(candidates))
		for _, s := range candidates {
			item := map[string]any{"session": s.Session, "tab": s.Tab}
			if live := liveByKey[s.Browser+":"+s.Profile+":"+s.Tab]; live != nil {
				item["url"] = strOpt(live, "url")
				item["title"] = strOpt(live, "title")
			}
			wouldClose = append(wouldClose, item)
		}
		wouldRemoveStale := make([]map[string]any, 0, len(stale))
		for _, s := range stale {
			wouldRemoveStale = append(wouldRemoveStale, map[string]any{"session": s.Session, "tab": s.Tab, "lastUrl": s.LastURL})
		}
		return map[string]any{
			"dispatched":         false,
			"outcome":            "preview",
			"would_close":        wouldClose,
			"would_remove_stale": wouldRemoveStale,
			"skipped":            skipped,
		}, nil
	}

	closed := []string{}
	removedStale := []string{}
	failed := []map[string]any{}

	for _, s := range candidates {
		child := &store.Task{}
		creq, _ := contract.Parse([]string{"close", "--session", s.Session}, map[string]any{"timeout": intOpt(opts, "timeout", 10)}, "")
		_, err := runOne(creq, child, nil, readStdin)
		child.Release()
		if err != nil {
			f := contract.AsFailure(err)
			failed = append(failed, map[string]any{"session": s.Session, "tab": s.Tab, "code": f.Code, "message": f.Message})
		} else {
			closed = append(closed, s.Session)
		}
	}
	for _, s := range stale {
		if err := store.RemoveSession(s.Session); err != nil {
			f := contract.AsFailure(err)
			failed = append(failed, map[string]any{"session": s.Session, "tab": s.Tab, "code": f.Code, "message": f.Message})
		} else {
			removedStale = append(removedStale, s.Session)
		}
	}
	return map[string]any{
		"closed":        closed,
		"removed_stale": removedStale,
		"skipped":       skipped,
		"failed":        failed,
	}, nil
}

func pageCommand(chrome *bridge.Chrome, req *contract.Request) (map[string]any, error) {
	name := req.Name
	opts := req.Opts
	if contract.TabOps[name] {
		return OnTab(chrome, req)
	}
	destInternal := (name == "open" || name == "go") && len(req.Args) > 0 && contract.NormalizeInternalURL(req.Args[0]) != ""
	if name == "open" && !destInternal {
		return OnTab(chrome, req)
	}
	peer, err := chrome.EnsurePeer()
	if err != nil {
		return nil, err
	}
	if destInternal && !peer.InternalPages {
		return nil, contract.NewFailure("EXTENSION_UPDATE_REQUIRED", "请重新加载 Browserctl 扩展以支持内部页", "收好任务后执行 browserctl extensions reload", map[string]any{"dispatched": false})
	}

	var entryID any
	if !destInternal {
		if !peer.InternalPages {
			if fr := strOpt(opts, "frame"); fr != "" {
				fc, err := page.SelectFrame(chrome, fr)
				if err != nil {
					return nil, err
				}
				return OnTab(fc, req)
			}
			return OnTab(chrome, req)
		}
		// Fast path optimization: skip extra `pageKind` roundtrip on normal web pages when extension supports INTERNAL_PAGE error!
		// Only query `pageKind` eagerly for back/forward (which can navigate to chrome://) or older extensions.
		if name != "back" && name != "forward" && peer.FastViewport {
			targetChrome := chrome
			if fr := strOpt(opts, "frame"); fr != "" {
				var err error
				targetChrome, err = page.SelectFrame(chrome, fr)
				if err != nil {
					return nil, err
				}
			}
			res, err := OnTab(targetChrome, req)
			if err == nil || contract.AsFailure(err).Code != "INTERNAL_PAGE" {
				return res, err
			}
			// Tab IS an internal chrome:// page -> fall through to debug-host below!
		} else {
			pk, err := chrome.Command("pageKind", nil)
			if err != nil {
				return nil, err
			}
			pkm, _ := pk.(map[string]any)
			if pkm["internal"] != true {
				if name != "back" && name != "forward" {
					if fr := strOpt(opts, "frame"); fr != "" {
						fc, err := page.SelectFrame(chrome, fr)
						if err != nil {
							return nil, err
						}
						return OnTab(fc, req)
					}
					return OnTab(chrome, req)
				}
				he, err := page.HistoryEntry(chrome, name)
				if err != nil {
					return nil, err
				}
				chrome.HistoryTarget = he
				u, _ := he["url"].(string)
				if contract.NormalizeInternalURL(u) == "" {
					return OnTab(chrome, req)
				}
				entryID = he["id"]
			}
		}
	}

	if err := checkInternalOperation(req); err != nil {
		return nil, err
	}
	if chrome.Check != nil {
		if err := chrome.Check(); err != nil {
			return nil, err
		}
	}
	if strOpt(opts, "frame") != "" {
		return nil, contract.NewFailure("FRAME_UNSUPPORTED", "当前页面不是可操作的网页框架", "用 frames 检查页面，或去掉 --frame", map[string]any{"dispatched": false})
	}
	writing := (req.Effect == "navigate" || req.Effect == "input") && name != "open"
	var expectedPage any
	if writing {
		expectedPage, err = chrome.Command("pageTarget", nil)
		if err != nil {
			return nil, err
		}
	}
	fwdArgs := req.Args
	if req.Effect == "file" {
		fwdArgs = []string{}
	}
	return bridge.DebugConnection("page", intOpt(opts, "timeout", 0), map[string]any{
		"target":         chrome.Target,
		"pid":            os.Getpid(),
		"writing":        writing,
		"name":           name,
		"args":           fwdArgs,
		"opts":           opts,
		"entryId":        entryID,
		"expectedPage":   expectedPage,
		"operationToken": req.OperationToken,
	})
}

// RunDebugPage executes an internal chrome:// page operation inside __debug-host.
func RunDebugPage(req map[string]any, call host.DebugCall, deadline time.Time) (map[string]any, error) {
	tgtRaw, _ := req["target"].(map[string]any)
	target := store.Target{
		Browser: strOpt(tgtRaw, "browser"),
		Profile: strOpt(tgtRaw, "profile"),
		Tab:     strOpt(tgtRaw, "tab"),
	}
	pidF, _ := req["pid"].(float64)
	watcher, err := store.NewOwnerWatcher(target, int(pidF))
	if err != nil {
		return nil, err
	}
	defer watcher.Close()
	if err := watcher.Check(); err != nil {
		return nil, err
	}

	tabChrome := bridge.NewChrome(target, max(1, int(time.Until(deadline).Seconds())), watcher.Check)
	ptRaw, err := tabChrome.Command("pageTarget", nil)
	if err != nil {
		return nil, err
	}
	pt, _ := ptRaw.(map[string]any)
	targetID := strOpt(pt, "targetId")
	curURL := strOpt(pt, "url")
	if exp, ok := req["expectedPage"].(map[string]any); ok && exp != nil {
		if strOpt(exp, "targetId") != targetID || strOpt(exp, "url") != curURL {
			return nil, contract.NewFailure("STALE_PAGE", "等待期间标签或页面已切换，未执行操作", "重新 snapshot 确认当前页面和目标", map[string]any{"dispatched": false})
		}
	}

	att, err := call("Target.attachToTarget", map[string]any{"targetId": targetID, "flatten": true}, "")
	if err != nil {
		return nil, err
	}
	sid := strOpt(att, "sessionId")
	defer func() {
		_, _ = call("Target.detachFromTarget", map[string]any{"sessionId": sid}, "")
	}()
	_, _ = call("Page.enable", map[string]any{}, sid)

	ic := bridge.NewChrome(target, max(1, int(time.Until(deadline).Seconds())), watcher.Check)
	ic.OperationToken = strOpt(req, "operationToken")
	ic.CustomCDP = func(method string, params map[string]any) (map[string]any, error) {
		if err := watcher.Check(); err != nil {
			return nil, err
		}
		return call(method, params, sid)
	}
	ic.CustomSequence = func(steps [][]any) ([]map[string]any, error) {
		out := make([]map[string]any, 0, len(steps))
		for _, st := range steps {
			mName, _ := st[0].(string)
			mParams, _ := st[1].(map[string]any)
			r, err := ic.CustomCDP(mName, mParams)
			if err != nil {
				return nil, err
			}
			out = append(out, r)
		}
		return out, nil
	}
	if req["entryId"] != nil {
		ic.HistoryTarget = map[string]any{"id": req["entryId"]}
	}

	rawArgs, _ := req["args"].([]any)
	strArgs := make([]string, len(rawArgs))
	for i, a := range rawArgs {
		strArgs[i], _ = a.(string)
	}
	opts, _ := req["opts"].(map[string]any)
	if opts == nil {
		opts = map[string]any{}
	}
	parsedReq := &contract.Request{
		Name:           strOpt(req, "name"),
		Args:           strArgs,
		Opts:           opts,
		OperationToken: ic.OperationToken,
	}
	return OnTab(ic, parsedReq)
}

func pathValue(v any, ptr string) any {
	cur := v
	for _, k := range strings.Split(ptr, "/") {
		if k == "" {
			continue
		}
		if m, ok := cur.(map[string]any); ok {
			cur = m[k]
		} else {
			return nil
		}
	}
	return cur
}

func hasPageCondition(opts map[string]any) bool {
	for _, cond := range []string{"if-text", "if-url", "if-visible", "if-hidden"} {
		if strOpt(opts, cond) != "" {
			return true
		}
	}
	return false
}

func shouldRunBatchStep(req *contract.Request, task *store.Task, previous map[string]any) (bool, error) {
	opts := req.Opts
	for _, cond := range []string{"if-text", "if-url", "if-visible", "if-hidden"} {
		if val := strOpt(opts, cond); val != "" {
			if task.Target == nil {
				session := strOpt(opts, "session")
				tabArg := strOpt(opts, "tab")
				if (session == "" && tabArg == "") || req.Name == "open" || req.Name == "use" {
					return false, nil
				}
				if _, err := task.Acquire(req.Name, session, strOpt(opts, "workspace"), strOpt(opts, "browser"), func() (store.Target, error) {
					return bridge.ResolveTab(tabArg, bridge.Scope{
						Browser: strOpt(opts, "browser"),
						Profile: strOpt(opts, "profile"),
						Timeout: intOpt(opts, "timeout", 10),
					})
				}); err != nil {
					return false, err
				}
			}
			chrome := bridge.NewChrome(*task.Target, intOpt(opts, "timeout", 10), task.Check)
			pk, err := chrome.Command("pageKind", nil)
			if err != nil {
				return false, err
			}
			if m, ok := pk.(map[string]any); ok && m["internal"] == true {
				return false, contract.NewFailure("UNSUPPORTED_OPERATION", "批处理条件暂不支持 Chrome 内部页", "去掉条件或在普通网页上执行", map[string]any{"dispatched": false})
			}
			kind := strings.TrimPrefix(cond, "if-")
			p, err := page.Inspect(chrome, kind, val, 0, 0, false, boolOpt(opts, "exact"))
			if err != nil {
				return false, err
			}
			return p["matched"] == true, nil
		}
	}
	if cond := strOpt(opts, "if-result"); cond != "" {
		eq := strings.IndexByte(cond, '=')
		if eq <= 1 {
			return false, nil
		}
		actual := pathValue(previous, cond[1:eq])
		exp := cond[eq+1:]
		b, _ := json.Marshal(actual)
		return fmt.Sprint(actual) == exp || string(b) == exp, nil
	}
	return true, nil
}

func releaseControl(chrome *bridge.Chrome) bool {
	_, err := chrome.Command("detach", nil)
	return err == nil
}

func runOne(req *contract.Request, task *store.Task, stepIdx *int, readStdin func() (string, error)) (map[string]any, error) {
	if req.OperationToken == "" {
		if opID := strOpt(req.Opts, "operation-id"); opID != "" {
			req.OperationToken = opID
		} else {
			req.OperationToken = randomToken()
		}
	}
	name := req.Name
	args := req.Args
	opts := req.Opts

	switch name {
	case "version":
		return map[string]any{"data": map[string]any{"version": contract.CLIVersion, "schema": contract.SchemaVersion}}, nil
	case "help", "schema":
		d, err := contract.Discover(req)
		if err != nil {
			return nil, err
		}
		return map[string]any{"data": d}, nil
	case "sandbox-start":
		d, err := bridge.Sandbox("start", boolOpt(opts, "extensions"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"data": d}, nil
	case "sandbox-stop":
		d, err := bridge.Sandbox("stop", false)
		if err != nil {
			return nil, err
		}
		return map[string]any{"data": d}, nil
	case "setup":
		d, err := setup.Register(boolOpt(opts, "dry-run"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"data": d}, nil
	case "doctor":
		d, err := bridge.Doctor()
		if err != nil {
			return nil, err
		}
		return map[string]any{"data": d}, nil
	case "debug":
		sub := "status"
		if len(args) > 0 {
			sub = args[0]
		}
		d, err := bridge.DebugConnection(sub, intOpt(opts, "timeout", 0), nil)
		if err != nil {
			return nil, err
		}
		return map[string]any{"data": d}, nil
	case "extensions":
		d, err := extensions.Run(args, opts)
		if err != nil {
			return nil, err
		}
		return map[string]any{"data": d}, nil
	case "profiles":
		p, err := bridge.Profiles()
		if err != nil {
			return nil, err
		}
		return map[string]any{"data": map[string]any{"profiles": p}}, nil
	case "label":
		lbl := ""
		if len(args) > 0 {
			lbl = args[0]
		}
		d, err := bridge.ProfileCommand(bridge.Scope{Browser: strOpt(opts, "browser"), Profile: strOpt(opts, "profile")}, "label", map[string]any{"label": lbl})
		if err != nil {
			return nil, err
		}
		return map[string]any{"data": d}, nil
	case "sessions":
		s, err := store.ListSessions()
		if err != nil {
			return nil, err
		}
		peers, _ := bridge.AvailablePeers(bridge.Scope{}, false, false)
		if len(peers) == 0 {
			return map[string]any{"data": map[string]any{"sessions": s}}, nil
		}
		liveBrowsers := make(map[string]bool, len(peers))
		for _, p := range peers {
			liveBrowsers[p.Browser] = true
		}
		rows := make([]map[string]any, 0, len(s))
		staleCount := 0
		for _, si := range s {
			b, _ := json.Marshal(si)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			if si.Browser != "" && !liveBrowsers[si.Browser] {
				m["stale"] = true
				staleCount++
			}
			rows = append(rows, m)
		}
		d := map[string]any{"sessions": rows}
		if staleCount > 0 {
			d["stale_count"] = staleCount
			d["cleanup_hint"] = "存在已断开实例的失效会话，可用 browserctl cleanup --apply 清理"
		}
		return map[string]any{"data": d}, nil
	case "forget":
		sess := strOpt(opts, "session")
		keepOpen := boolOpt(opts, "keep-open")
		info, err := store.ForgetSession(sess, keepOpen)
		staleForgotten := false
		if err != nil {
			f := contract.AsFailure(err)
			if f.Code == "OPENED_TAB" && !keepOpen {
				// Allow forgetting an opened session if its browser is already disconnected or tab is gone
				// (so stale sessions never deadlock between PROFILE_UNAVAILABLE and OPENED_TAB).
				if si, ierr := store.InspectSession(sess); ierr == nil && si != nil {
					isStale := false
					if peers, perr := bridge.AvailablePeers(bridge.Scope{}, false, false); perr == nil && len(peers) > 0 {
						browserLive := false
						for _, p := range peers {
							if p.Browser == si.Browser && p.Profile == si.Profile {
								browserLive = true
								break
							}
						}
						if !browserLive {
							isStale = true
						} else if tabs, terr := bridge.ListTabs(bridge.Scope{Browser: si.Browser, Profile: si.Profile}, false); terr == nil {
							found := false
							for _, tb := range tabs {
								if strOpt(tb, "tab") == si.Tab {
									found = true
									break
								}
							}
							if !found {
								isStale = true
							}
						}
					}
					if isStale {
						info, err = store.ForgetSession(sess, true)
						staleForgotten = err == nil
					}
				}
			}
			if err != nil {
				return nil, err
			}
		}
		detached := false
		if !staleForgotten && info != nil && info.Browser != "" && info.Profile != "" && info.Tab != "" {
			tgt := store.Target{Browser: info.Browser, Profile: info.Profile, Tab: info.Tab}
			detached = releaseControl(bridge.NewChrome(tgt, 5, nil))
		}
		d := map[string]any{"forgotten": true, "detached": detached}
		if staleForgotten {
			d["stale"] = true
		}
		if info != nil && info.Origin != "" {
			d["origin"] = info.Origin
			if info.Origin == "opened" && !staleForgotten {
				d["kept_open"] = true
			}
		}
		out := map[string]any{"session": sess, "data": d}
		if info != nil {
			if info.Browser != "" {
				out["browser"] = info.Browser
			}
			if info.Profile != "" {
				out["profile"] = info.Profile
			}
			if info.Tab != "" {
				out["tab"] = info.Tab
			}
		}
		return out, nil
	case "log":
		rows, err := store.ReadAudit(intOpt(opts, "limit", 100), strOpt(opts, "session"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"data": map[string]any{"items": rows}}, nil
	case "operations":
		if args[0] == "status" {
			op, err := store.GetOperationStatus(args[1])
			if err != nil {
				return nil, err
			}
			return map[string]any{"data": op}, nil
		}
		ops, err := store.ListOperations(strOpt(opts, "session"), intOpt(opts, "limit", 100))
		if err != nil {
			return nil, err
		}
		return map[string]any{"data": map[string]any{"items": ops}}, nil
	case "bulk":
		d, err := runBulk(req, readStdin)
		if err != nil {
			return nil, err
		}
		return map[string]any{"data": d}, nil
	case "progress":
		db, abs, err := openExistingCheckpoint(args[0])
		if err != nil {
			return nil, err
		}
		defer db.Close()
		rows, err := readCheckpointRows(db)
		if err != nil {
			return nil, err
		}
		off := intOpt(opts, "offset", 0)
		lim := intOpt(opts, "limit", 100)
		start := min(off, len(rows))
		end := min(len(rows), start+lim)
		d := map[string]any{"checkpoint": abs, "items": rows[start:end]}
		for k, v := range page.SliceInfo(start, end-start, len(rows)) {
			d[k] = v
		}
		return map[string]any{"data": d}, nil
	case "workspace":
		all, err := store.ListSessions()
		if err != nil {
			return nil, err
		}
		ws := args[0]
		prefix := ws + "-"
		var rows []store.SessionInfo
		for _, r := range all {
			if r.Workspace == ws || r.Session == ws || strings.HasPrefix(r.Session, prefix) {
				rows = append(rows, r)
			}
		}
		if rows == nil {
			rows = []store.SessionInfo{}
		}
		if !boolOpt(opts, "close") || boolOpt(opts, "dry-run") {
			d := map[string]any{"workspace": ws, "sessions": rows}
			if boolOpt(opts, "close") {
				d["close"] = "preview"
				d["dispatched"] = false
				d["outcome"] = "preview"
			}
			return map[string]any{"data": d}, nil
		}
		closed := []string{}
		failed := []map[string]any{}
		for _, r := range rows {
			child := &store.Task{}
			creq, _ := contract.Parse([]string{"close", "--discard", "--session", r.Session}, map[string]any{"timeout": intOpt(opts, "timeout", 10)}, "")
			_, err := runOne(creq, child, nil, readStdin)
			child.Release()
			if err != nil {
				f := contract.AsFailure(err)
				failed = append(failed, map[string]any{"session": r.Session, "code": f.Code, "message": f.Message})
			} else {
				closed = append(closed, r.Session)
			}
		}
		return map[string]any{"data": map[string]any{"workspace": ws, "closed": closed, "failed": failed}}, nil
	case "cleanup":
		all, err := store.ListSessions()
		if err != nil {
			return nil, err
		}
		ws := strOpt(opts, "workspace")
		var rows []store.SessionInfo
		for _, r := range all {
			if ws == "" || r.Workspace == ws || r.Session == ws || strings.HasPrefix(r.Session, ws+"-") {
				rows = append(rows, r)
			}
		}
		stale := []store.SessionInfo{}
		unavailable := []store.SessionInfo{}
		for _, r := range rows {
			if r.Tab == "" {
				stale = append(stale, r)
				continue
			}
			tabs, err := bridge.ListTabs(bridge.Scope{Browser: r.Browser, Profile: r.Profile}, false)
			if err != nil {
				unavailable = append(unavailable, r)
				continue
			}
			found := false
			for _, tb := range tabs {
				if tb["tab"] == r.Tab {
					found = true
					break
				}
			}
			if !found {
				stale = append(stale, r)
			}
		}
		apply := boolOpt(opts, "apply") && !boolOpt(opts, "dry-run")
		removed := []string{}
		if apply {
			for _, r := range stale {
				if err := store.RemoveSession(r.Session); err == nil {
					removed = append(removed, r.Session)
				}
			}
		}
		d := map[string]any{"stale": stale, "unavailable": unavailable, "applied": apply, "removed": removed}
		if !apply {
			d["dispatched"] = false
			d["outcome"] = "preview"
		}
		return map[string]any{"data": d}, nil
	case "recover":
		sess := strOpt(opts, "session")
		row, err := store.InspectSession(sess)
		if err != nil {
			return nil, err
		}
		if row == nil {
			return nil, contract.NewFailure("NO_SESSION", "没有这个任务", "用 sessions 查看现有任务")
		}
		if row.LastURL == "" {
			return nil, contract.NewFailure("NO_RECOVERY_POINT", "任务没有可用于恢复的网址", "先让任务完成一次导航或读取")
		}
		tabs, err := bridge.ListTabs(bridge.Scope{Browser: row.Browser, Profile: row.Profile}, false)
		if err != nil {
			return nil, err
		}
		reqTab := ""
		if len(args) > 0 {
			reqTab = args[0]
		}
		var cands []map[string]any
		for _, tb := range tabs {
			if reqTab != "" && tb["tab"] != reqTab {
				continue
			}
			if tb["url"] == row.LastURL || (row.LastTitle != "" && tb["title"] == row.LastTitle) {
				cands = append(cands, tb)
			}
		}
		if len(cands) != 1 {
			code := "TAB_UNAVAILABLE"
			msg := "没有找到匹配的恢复标签"
			if len(cands) > 1 {
				code = "AMBIGUOUS_TAB"
				msg = "找到多个可能的恢复标签"
			}
			return nil, contract.NewFailure(code, msg, "用 tabs 核对后指定标签，再用 use 绑定", map[string]any{"candidates": cands})
		}
		tgt := store.Target{Tab: cands[0]["tab"].(string), Browser: cands[0]["browser"].(string), Profile: cands[0]["profile"].(string)}
		apply := boolOpt(opts, "apply") && !boolOpt(opts, "dry-run")
		if !apply {
			return map[string]any{"data": map[string]any{"session": sess, "preview": true, "dispatched": false, "outcome": "preview", "target": tgt}}, nil
		}
		if err := store.RecoverSession(sess, tgt); err != nil {
			return nil, err
		}
		return map[string]any{"data": map[string]any{"session": sess, "recovered": tgt, "applied": true}}, nil
	case "download":
		scope := bridge.Scope{Browser: strOpt(opts, "browser"), Profile: strOpt(opts, "profile"), Timeout: intOpt(opts, "timeout", 10)}
		fn := ""
		if len(args) > 1 {
			fn = args[1]
		}
		if boolOpt(opts, "dry-run") {
			peer, err := bridge.SelectPeer(scope, false)
			if err != nil {
				return nil, err
			}
			return map[string]any{"data": map[string]any{"url": args[0], "filename": fn, "profile": peer.Profile, "browser": peer.Browser, "dispatched": false, "outcome": "preview"}}, nil
		}
		params := map[string]any{"url": args[0]}
		if fn != "" {
			params["filename"] = fn
		}
		startedRaw, err := bridge.ProfileCommand(scope, "download", params)
		if err != nil {
			return nil, err
		}
		started, _ := startedRaw.(map[string]any)
		if !boolOpt(opts, "wait") && !boolOpt(opts, "read") {
			return map[string]any{"data": started}, nil
		}
		deadline := time.Now().Add(time.Duration(intOpt(opts, "timeout", 10)) * time.Second)
		var row map[string]any
		for {
			rowsRaw, err := bridge.ProfileCommand(scope, "downloads", map[string]any{"id": started["id"], "limit": 1})
			if err != nil {
				return nil, err
			}
			arr, _ := rowsRaw.([]any)
			if len(arr) > 0 {
				row, _ = arr[0].(map[string]any)
				st, _ := row["state"].(string)
				if st == "complete" || st == "interrupted" {
					break
				}
			}
			if time.Now().After(deadline) {
				break
			}
			time.Sleep(150 * time.Millisecond)
		}
		if row == nil || (row["state"] != "complete" && !boolOpt(opts, "no-wait")) {
			return nil, contract.NewFailure("DOWNLOAD_FAILED", "下载未完成", "用 browserctl downloads 核对状态", map[string]any{"download": row})
		}
		out := map[string]any{"id": started["id"], "started": started["started"], "download": row}
		if boolOpt(opts, "read") && row["state"] == "complete" {
			c, err := readDownloadedFile(strOpt(row, "filename"), intOpt(opts, "limit", 12000))
			if err != nil {
				return nil, err
			}
			out["content"] = c
		}
		return map[string]any{"data": out}, nil
	case "bookmarks", "visits", "downloads":
		scope := bridge.Scope{Browser: strOpt(opts, "browser"), Profile: strOpt(opts, "profile"), Timeout: intOpt(opts, "timeout", 10)}
		lim := intOpt(opts, "limit", 25)
		params := map[string]any{"limit": lim}
		if name == "downloads" {
			if len(args) > 0 {
				idN, _ := strconv.Atoi(args[0])
				params["id"] = idN
			}
			if boolOpt(opts, "wait") || boolOpt(opts, "read") {
				deadline := time.Now().Add(time.Duration(scope.Timeout) * time.Second)
				var arr []any
				for {
					raw, err := bridge.ProfileCommand(scope, "downloads", params)
					if err != nil {
						return nil, err
					}
					arr, _ = raw.([]any)
					active := false
					for _, it := range arr {
						if m, ok := it.(map[string]any); ok && m["state"] == "in_progress" {
							active = true
						}
					}
					if !active || time.Now().After(deadline) {
						break
					}
					time.Sleep(150 * time.Millisecond)
				}
				if boolOpt(opts, "read") {
					for _, it := range arr {
						if m, ok := it.(map[string]any); ok && m["state"] == "complete" {
							c, err := readDownloadedFile(strOpt(m, "filename"), intOpt(opts, "limit", 12000))
							if err != nil {
								return nil, err
							}
							m["content"] = c
						}
					}
				}
				return map[string]any{"data": map[string]any{"items": arr}}, nil
			}
		} else {
			q := ""
			if len(args) > 0 {
				q = args[0]
			}
			params["query"] = q
		}
		raw, err := bridge.ProfileCommand(scope, name, params)
		if err != nil {
			return nil, err
		}
		return map[string]any{"data": map[string]any{"items": raw}}, nil
	case "tabtree":
		rows, err := bridge.ListTabs(bridge.Scope{Browser: strOpt(opts, "browser"), Profile: strOpt(opts, "profile")}, true)
		if err != nil {
			return nil, err
		}
		// Group by browser:profile -> window -> group
		type grp struct {
			profile string
			label   string
			browser string
			tabs    []map[string]any
		}
		byKey := map[string]*grp{}
		var order []string
		for _, r := range rows {
			k := fmt.Sprintf("%v:%v", r["browser"], r["profile"])
			g, ok := byKey[k]
			if !ok {
				g = &grp{profile: strOpt(r, "profile"), label: strOpt(r, "label"), browser: strOpt(r, "browser")}
				byKey[k] = g
				order = append(order, k)
			}
			g.tabs = append(g.tabs, r)
		}
		tree := make([]map[string]any, 0, len(order))
		for _, k := range order {
			g := byKey[k]
			winMap := map[any][]map[string]any{}
			var winOrder []any
			for _, tb := range g.tabs {
				w := tb["window"]
				if _, ok := winMap[w]; !ok {
					winOrder = append(winOrder, w)
				}
				winMap[w] = append(winMap[w], tb)
			}
			wins := make([]map[string]any, 0, len(winOrder))
			for _, wid := range winOrder {
				grpMap := map[any][]map[string]any{}
				var grpOrder []any
				for _, tb := range winMap[wid] {
					gid := tb["group"]
					if _, ok := grpMap[gid]; !ok {
						grpOrder = append(grpOrder, gid)
					}
					grpMap[gid] = append(grpMap[gid], map[string]any{"tab": tb["tab"], "title": tb["title"], "url": tb["url"], "active": tb["active"]})
				}
				grps := make([]map[string]any, 0, len(grpOrder))
				for _, gid := range grpOrder {
					grps = append(grps, map[string]any{"group": gid, "tabs": grpMap[gid]})
				}
				wins = append(wins, map[string]any{"id": wid, "groups": grps})
			}
			entry := map[string]any{"profile": g.profile, "browser": g.browser, "windows": wins}
			if g.label != "" {
				entry["label"] = g.label
			}
			tree = append(tree, entry)
		}
		return map[string]any{"data": map[string]any{"profiles": tree}}, nil
	case "tabs":
		rows, err := bridge.ListTabs(bridge.Scope{Browser: strOpt(opts, "browser"), Profile: strOpt(opts, "profile")}, true)
		if err != nil {
			return nil, err
		}
		q := ""
		if len(args) > 0 {
			q = strings.ToLower(args[0])
		}
		matches := make([]map[string]any, 0, len(rows))
		for _, r := range rows {
			hay := strings.ToLower(strOpt(r, "title") + " " + strOpt(r, "url"))
			if q == "" || strings.Contains(hay, q) {
				matches = append(matches, r)
			}
		}
		off := intOpt(opts, "offset", 0)
		lim := intOpt(opts, "limit", 50)
		start := min(off, len(matches))
		end := min(len(matches), start+lim)
		d := map[string]any{"tabs": matches[start:end]}
		for k, v := range page.SliceInfo(start, end-start, len(matches)) {
			d[k] = v
		}
		return map[string]any{"data": d}, nil
	case "pdf-read":
		d, err := readPDF(args[0], opts)
		if err != nil {
			return nil, err
		}
		return map[string]any{"data": d}, nil
	case "pdf-image":
		d, err := renderPDF(args[0], args[1], opts)
		if err != nil {
			return nil, err
		}
		return map[string]any{"data": d}, nil
	}

	if name == "close" && boolOpt(opts, "all-opened") {
		d, err := closeAllOpened(opts, readStdin)
		if err != nil {
			return nil, err
		}
		return map[string]any{"data": d}, nil
	}

	// Read stdin for `fill --stdin`, `eval --stdin`, or `exec --stdin`.
	if boolOpt(opts, "stdin") && (name == "fill" || name == "eval" || name == "exec") && !boolOpt(opts, "dry-run") {
		txt, err := readStdin()
		if err != nil {
			return nil, err
		}
		if name == "fill" {
			if len(req.Args) >= 2 {
				req.Args[1] = txt
			}
		} else {
			if strings.TrimSpace(txt) == "" {
				return nil, contract.UsageField(name, "--stdin", "non-empty JavaScript input", "标准输入脚本不能为空", nil)
			}
			req.Args = []string{txt}
			args = req.Args
		}
	}

	// Validate local file URL on open/go before touching Chrome.
	if (name == "open" || name == "go") && strings.HasPrefix(args[0], "file:") {
		u, err := url.Parse(args[0])
		if err != nil {
			return nil, contract.NewFailure("NOT_FOUND", "本地文件路径无效", "请确认文件路径")
		}
		st, err := os.Stat(u.Path)
		if err != nil || !st.Mode().IsRegular() {
			return nil, contract.NewFailure("NOT_FOUND", "本地文件不存在或不是普通文件", "请确认文件路径")
		}
	}

	session := strOpt(opts, "session")
	tabArg := strOpt(opts, "tab")
	if task.Target == nil && name != "open" && name != "use" && session == "" && tabArg == "" {
		return nil, contract.UsageField(name, "--session/--tab", "must specify --session or --tab", "请用 --session 或 --tab 指定标签，先运行 browserctl tabs", nil)
	}

	// Real read-only --dry-run preflight for close / screenshot / pdf / extract / read / eval / exec!
	if boolOpt(opts, "dry-run") && (name == "close" || name == "screenshot" || name == "pdf" || name == "extract" || name == "read" || name == "eval" || name == "exec") {
		return dryRunTabPreflight(req, session, tabArg)
	}

	var chrome *bridge.Chrome
	started := false
	if task.Target == nil {
		_, err := task.Acquire(name, session, strOpt(opts, "workspace"), strOpt(opts, "browser"), func() (store.Target, error) {
			if name == "open" {
				return createTab(args[0], opts)
			}
			id := tabArg
			if name == "use" {
				id = args[0]
			}
			return bridge.ResolveTab(id, bridge.Scope{Browser: strOpt(opts, "browser"), Profile: strOpt(opts, "profile"), Timeout: intOpt(opts, "timeout", 10)})
		})
		if err != nil {
			if name == "open" && len(args) > 0 {
				f := contract.AsFailure(err)
				if f.Code == "SESSION_EXISTS" && f.Next != nil && f.Next.Op == "go" {
					f.Next.Args["url"] = args[0]
				}
				return nil, f
			}
			return nil, err
		}
	}
	target := *task.Target
	if task.Stopping {
		detached := releaseControl(bridge.NewChrome(target, intOpt(opts, "timeout", 10), nil))
		out := map[string]any{"browser": target.Browser, "profile": target.Profile, "tab": target.Tab, "data": map[string]any{"paused": true, "pending": true, "detached": detached}}
		if session != "" {
			out["session"] = session
		}
		return out, nil
	}

	subArg := ""
	if len(args) > 0 {
		subArg = args[0]
	}
	prior, err := task.Begin(name, req.Effect, subArg, boolOpt(opts, "allow-borrowed"), boolOpt(opts, "discard"), strOpt(opts, "out") != "", stepIdx)
	if err != nil {
		f := contract.AsFailure(err)
		attachTargetDetails(f, session, target)
		return nil, f
	}
	chrome = bridge.NewChrome(target, intOpt(opts, "timeout", 10), task.Check)
	started = true

	var data map[string]any
	switch name {
	case "pause":
		cp := task.Stop("paused", name, stepIdx)
		detached := releaseControl(chrome)
		data = map[string]any{"paused": true, "detached": detached, "checkpoint": cp}
	case "resume":
		if prior["state"] == "ready" {
			f := contract.NewFailure("NOT_PAUSED", "该任务未暂停", "用 sessions 查看任务")
			attachTargetDetails(f, session, target)
			return nil, f
		}
		res, err := pageCommand(chrome, req)
		if err != nil {
			return nil, handleTabError(err, task, chrome, name, stepIdx, started, session, target)
		}
		data = map[string]any{"resumed": true, "checkpoint": prior, "replayed": false}
		for k, v := range res {
			data[k] = v
		}
	case "use":
		data = map[string]any{"bound": true}
		for k, v := range prior {
			data[k] = v
		}
	default:
		res, err := pageCommand(chrome, req)
		if err != nil {
			return nil, handleTabError(err, task, chrome, name, stepIdx, started, session, target)
		}
		if name == "extract" {
			res, err = page.CollectExtract(chrome, req, res, network.WriteDataFile)
			if err != nil {
				return nil, handleTabError(err, task, chrome, name, stepIdx, started, session, target)
			}
		}
		if name == "screenshot" || name == "pdf" {
			res, err = saveExport(name, args[0], res)
			if err != nil {
				return nil, handleTabError(err, task, chrome, name, stepIdx, started, session, target)
			}
		}
		if res != nil {
			u, _ := res["url"].(string)
			ti, _ := res["title"].(string)
			if u != "" || ti != "" {
				task.Remember(u, ti)
			}
		}
		data = res
	}

	if err := task.Finish(name); err != nil {
		return nil, handleTabError(err, task, chrome, name, stepIdx, started, session, target)
	}
	if name == "open" && data != nil {
		if all, err := store.ListSessions(); err == nil {
			liveBrowsers := map[string]bool{target.Browser: true}
			if peers, perr := bridge.AvailablePeers(bridge.Scope{}, false, false); perr == nil {
				for _, p := range peers {
					liveBrowsers[p.Browser] = true
				}
			}
			var others []string
			totalOpened := 0
			for _, s := range all {
				if s.Origin == "opened" && liveBrowsers[s.Browser] {
					totalOpened++
					if s.Session != session && len(others) < 10 {
						others = append(others, s.Session)
					}
				}
			}
			if totalOpened >= 2 {
				data["opened_sessions"] = totalOpened
			}
			if totalOpened >= 3 {
				data["other_opened_sessions"] = others
				data["tip"] = fmt.Sprintf("当前已有 %d 个未关闭的活跃自建会话，连续看多页请优先用 go 复用原标签，用完请及时 close（或用 close --all-opened 清理空闲自建标签）", totalOpened)
			}
		}
	}
	out := map[string]any{"browser": target.Browser, "profile": target.Profile, "tab": target.Tab, "data": data}
	if session != "" {
		out["session"] = session
	}
	return out, nil
}

func dryRunTabPreflight(req *contract.Request, session, tabArg string) (map[string]any, error) {
	preview := map[string]any{"dispatched": false, "outcome": "preview", "command": req.Name}
	if session != "" {
		si, err := store.InspectSession(session)
		if err != nil {
			return nil, err
		}
		if si == nil {
			return nil, contract.NewFailure("NO_SESSION", "没有这个任务", "用 sessions 查看现有任务", map[string]any{"dispatched": false})
		}
		preview["session"] = si.Session
		preview["tab"] = si.Tab
		preview["origin"] = si.Origin
		preview["state"] = si.State
		if req.Name == "close" && si.Origin == "borrowed" && !boolOpt(req.Opts, "allow-borrowed") {
			f := contract.NewFailure("BORROWED_TAB", "该标签由用户借出，默认保留", "用 forget 归还，或显式传 --allow-borrowed", map[string]any{"dispatched": false})
			f.Next = &contract.NextAction{Op: "forget", Args: map[string]any{"session": session}}
			return nil, f
		}
		if req.Name == "close" && si.State != "ready" && !boolOpt(req.Opts, "discard") {
			return nil, contract.NewFailure("TASK_PAUSED", "该任务处于暂停/待核对状态，关闭需传 --discard", "先用 read 或 snapshot 核对原页面；确认无需保留请传 close --discard，或先 resume 再继续", map[string]any{"dispatched": false, "state": si.State})
		}
	} else if tabArg != "" {
		tgt, err := bridge.ResolveTab(tabArg, bridge.Scope{Browser: strOpt(req.Opts, "browser"), Profile: strOpt(req.Opts, "profile")})
		if err != nil {
			return nil, err
		}
		preview["tab"] = tgt.Tab
		preview["browser"] = tgt.Browser
		preview["profile"] = tgt.Profile
	}
	if req.Name == "screenshot" || req.Name == "pdf" {
		abs, err := network.CheckExclusivePath(req.Args[0])
		if err != nil {
			return nil, err
		}
		preview["path"] = abs
		preview["unchecked"] = []string{"live DOM rendering size and Chrome capture permissions"}
	} else if req.Name == "extract" {
		if out := strOpt(req.Opts, "out"); out != "" {
			abs, err := network.CheckExclusivePath(out)
			if err != nil {
				return nil, err
			}
			preview["out"] = abs
		}
		preview["kind"] = req.Args[0]
		preview["unchecked"] = []string{"live DOM element count on target page"}
	} else if req.Name == "read" {
		if out := strOpt(req.Opts, "out"); out != "" {
			abs, err := network.CheckExclusivePath(out)
			if err != nil {
				return nil, err
			}
			preview["out"] = abs
		}
		if fmtOpt := strOpt(req.Opts, "format"); fmtOpt != "" {
			preview["format"] = fmtOpt
		}
		preview["unchecked"] = []string{"live page text length"}
	} else if req.Name == "eval" || req.Name == "exec" {
		if fPath := strOpt(req.Opts, "file"); fPath != "" {
			if _, err := os.Stat(fPath); err != nil {
				return nil, contract.NewFailure("NOT_FOUND", "无法读取脚本文件", "检查 --file 路径")
			}
			preview["file"] = fPath
		}
		if out := strOpt(req.Opts, "out"); out != "" {
			abs, err := network.CheckExclusivePath(out)
			if err != nil {
				return nil, err
			}
			preview["out"] = abs
		}
		preview["unchecked"] = []string{"live JS evaluation result on target page"}
	}
	return map[string]any{"data": preview}, nil
}

func attachTargetDetails(f *contract.Failure, session string, tgt store.Target) {
	if session != "" {
		f.Details["session"] = session
	}
	if tgt.Browser != "" {
		f.Details["browser"] = tgt.Browser
	}
	if tgt.Profile != "" {
		f.Details["profile"] = tgt.Profile
	}
	if tgt.Tab != "" {
		f.Details["tab"] = tgt.Tab
	}
}

func handleTabError(err error, task *store.Task, chrome *bridge.Chrome, name string, stepIdx *int, started bool, session string, tgt store.Target) error {
	f := contract.AsFailure(err)
	attachTargetDetails(f, session, tgt)
	if f.Details["outcome"] == "unknown" && chrome != nil {
		chrome.MayHaveWritten = true
	}
	if started && f.Code == "TASK_PAUSED" {
		reason := "paused"
		if chrome.MayHaveWritten {
			reason = "unknown"
			f.Details["outcome"] = "unknown"
		}
		f.Details["checkpoint"] = task.Stop(reason, name, stepIdx)
	} else if started && f.Code == "NEEDS_HUMAN" {
		f.Details["checkpoint"] = task.Stop("human", name, stepIdx)
		f.Details["detached"] = releaseControl(chrome)
		if session != "" {
			f.Next = &contract.NextAction{Op: "resume", Args: map[string]any{"session": session}}
		}
	} else if f.Code == "DIALOG_OPEN" {
		args := map[string]any{"action": "status"}
		if session != "" {
			args["session"] = session
		}
		f.Next = &contract.NextAction{Op: "dialog", Args: args}
	} else if f.Code == "LOAD_FAILED" {
		if session != "" {
			f.Next = &contract.NextAction{Op: "reload", Args: map[string]any{"session": session}}
		}
	} else if started && (f.Details["outcome"] == "unknown" || f.Details["dispatched"] == true || (chrome.MayHaveWritten &&
		(f.Code == "TIMEOUT" || f.Code == "DISCONNECTED" || f.Code == "BAD_FRAME" || f.Code == "NAVIGATING" || f.Code == "BRIDGE_ERROR" || f.Code == "BRIDGE_UNAVAILABLE" || f.Code == "PAGE_ERROR"))) {
		f.Details["outcome"] = "unknown"
		f.Details["checkpoint"] = task.Stop("unknown", name, stepIdx)
		f.Hint = "结果待核对，已暂停。先用 read 或 snapshot 检查原标签，再执行 resume，切勿自动重放"
		if session != "" {
			f.Next = &contract.NextAction{Op: "snapshot", Args: map[string]any{"session": session}}
		}
	}
	return f
}

// Execute parses and runs one CLI invocation, returning a finalized Envelope.
func Execute(argv []string, readStdin func() (string, error)) (*contract.Request, *contract.Envelope) {
	req, err := contract.Parse(argv, nil, os.Getenv("BROWSERCTL_SESSION"))
	if err != nil {
		env := contract.ErrorEnvelope("", err)
		if setup.IsIsolated() {
			env.Context = "sandbox"
		}
		return nil, env
	}
	if req.Sandbox {
		_ = os.Setenv("BROWSERCTL_MODE", "sandbox")
	} else if os.Getenv("BROWSERCTL_MODE") == "" {
		_ = os.Setenv("BROWSERCTL_MODE", "chrome")
	}

	task := &store.Task{}
	defer task.Release()
	defer bridge.ClosePool()

	startedAt := time.Now()
	receiptID := strOpt(req.Opts, "operation-id")
	if receiptID != "" {
		if err := store.BeginOperation(receiptID, req.Name, req.Args, req.Opts); err != nil {
			env := contract.ErrorEnvelope(req.Name, err)
			if req.Sandbox {
				env.Context = "sandbox"
			}
			store.RecordAudit(req.Name, receiptID, strOpt(req.Opts, "session"), strOpt(req.Opts, "tab"), env.Status, err, time.Since(startedAt).Milliseconds())
			return req, env
		}
		store.UpdateOperation(receiptID, store.OpPatch{Phase: "sent"})
	}

	var res map[string]any
	if req.Name != "batch" {
		if hasPageCondition(req.Opts) {
			var ok bool
			ok, err = shouldRunBatchStep(req, task, nil)
			if err == nil && !ok {
				out := map[string]any{"data": map[string]any{"skipped": true, "outcome": "unchanged", "dispatched": false}}
				if s := strOpt(req.Opts, "session"); s != "" {
					out["session"] = s
				}
				if task.Target != nil {
					out["browser"] = task.Target.Browser
					out["profile"] = task.Target.Profile
					out["tab"] = task.Target.Tab
				}
				res = out
			} else if err == nil {
				res, err = runOne(req, task, nil, readStdin)
			}
		} else {
			res, err = runOne(req, task, nil, readStdin)
		}
	} else {
		var rawBatch string
		if len(req.Args) > 0 {
			rawBatch = req.Args[0]
		} else {
			rawBatch, err = readStdin()
		}
		if err == nil {
			var steps []*contract.Request
			steps, err = contract.CompileBatch(rawBatch, req.Opts)
			if err == nil {
				results := make([]map[string]any, 0, len(steps))
				var prev map[string]any
				for i, st := range steps {
					if cerr := task.Check(); cerr != nil {
						f := contract.AsFailure(cerr)
						f.Details["index"] = i
						f.Details["command"] = st.Name
						f.Details["completed"] = results
						err = f
						break
					}
					ok, serr := shouldRunBatchStep(st, task, prev)
					if serr != nil {
						f := contract.AsFailure(serr)
						f.Details["index"] = i
						f.Details["command"] = st.Name
						f.Details["completed"] = results
						err = f
						break
					}
					if !ok {
						prev = map[string]any{"command": st.Name, "skipped": true}
						results = append(results, prev)
						continue
					}
					idx := i
					one, rerr := runOne(st, task, &idx, readStdin)
					if rerr != nil {
						f := contract.AsFailure(rerr)
						f.Details["index"] = i
						f.Details["command"] = st.Name
						f.Details["completed"] = results
						err = f
						break
					}
					prev = map[string]any{"command": st.Name}
					for k, v := range one {
						prev[k] = v
					}
					results = append(results, prev)
				}
				if err == nil {
					res = map[string]any{"data": map[string]any{"results": results}}
				}
			}
		}
	}

	dur := time.Since(startedAt).Milliseconds()
	if err != nil {
		env := contract.ErrorEnvelope(req.Name, err)
		if req.Sandbox {
			env.Context = "sandbox"
		}
		if receiptID != "" {
			f := contract.AsFailure(err)
			outcome := "unknown"
			if o, ok := f.Details["outcome"].(string); ok && o != "" {
				outcome = o
			} else if f.Details["dispatched"] == false {
				outcome = "rejected"
			}
			var disp *bool
			if b, ok := f.Details["dispatched"].(bool); ok {
				disp = &b
			}
			store.UpdateOperation(receiptID, store.OpPatch{
				Phase: "reply", Outcome: outcome, Dispatched: disp,
				Browser: strOpt(f.Details, "browser"), Profile: strOpt(f.Details, "profile"), Tab: strOpt(f.Details, "tab"),
				ErrCode: f.Code, ErrMessage: f.Message,
			})
		}
		store.RecordAudit(req.Name, receiptID, strOpt(req.Opts, "session"), strOpt(req.Opts, "tab"), env.Status, err, dur)
		return req, env
	}

	env := contract.SuccessEnvelope(req.Name, res["data"])
	if req.Sandbox {
		env.Context = "sandbox"
	}
	if s, ok := res["session"].(string); ok && s != "" {
		env.Session = s
	}
	if b, ok := res["browser"].(string); ok && b != "" {
		env.Browser = b
	}
	if p, ok := res["profile"].(string); ok && p != "" {
		env.Profile = p
	}
	if t, ok := res["tab"].(string); ok && t != "" {
		env.Tab = t
	}
	// Populate structured `next` action for pagination or opened native dialog.
	if m, ok := res["data"].(map[string]any); ok {
		if nxtOff, exists := m["next"]; exists && nxtOff != nil {
			args := map[string]any{"offset": nxtOff}
			if env.Session != "" {
				args["session"] = env.Session
			}
			env.HasMore = true
			env.Next = &contract.NextAction{Op: req.Name, Args: args}
		} else if m["outcome"] == "dialog_opened" {
			args := map[string]any{"action": "status"}
			if env.Session != "" {
				args["session"] = env.Session
			}
			env.Next = &contract.NextAction{Op: "dialog", Args: args}
		}
	}

	if receiptID != "" {
		phase := "reply"
		outcome := "success"
		var disp *bool
		if dm, ok := res["data"].(map[string]any); ok {
			if o, ok := dm["outcome"].(string); ok && o != "" {
				outcome = o
				if o == "observed" {
					phase = "observed"
				}
			}
			if b, ok := dm["dispatched"].(bool); ok {
				disp = &b
			}
		}
		store.UpdateOperation(receiptID, store.OpPatch{
			Phase: phase, Outcome: outcome, Dispatched: disp,
			Browser: env.Browser, Profile: env.Profile, Tab: env.Tab,
		})
	}
	store.RecordAudit(req.Name, receiptID, env.Session, env.Tab, env.Status, nil, dur)
	return req, env
}
