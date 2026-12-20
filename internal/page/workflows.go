package page

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/Xichun123/browserctl/internal/bridge"
	"github.com/Xichun123/browserctl/internal/contract"
	"github.com/Xichun123/browserctl/internal/dom"
)

func ViewportText(chrome *bridge.Chrome) (string, error) {
	v, err := Evaluate(chrome, dom.Call(dom.ViewportTextFn))
	if err != nil {
		return "", err
	}
	return strOf(v), nil
}

func ExtractOnce(chrome *bridge.Chrome, kind string, opts map[string]any) (map[string]any, error) {
	target := strOf(opts["target"])
	fields := opts["fields"]
	if fields == nil {
		fields = map[string]any{}
	}
	val, err := Evaluate(chrome, dom.Call(dom.ExtractDOMFn, kind, target, fields))
	if err != nil {
		return nil, err
	}
	count := 1
	if arr, ok := val.([]any); ok {
		count = len(arr)
	}
	return map[string]any{"items": val, "count": count}, nil
}

func ScrollState(chrome *bridge.Chrome, target string) (map[string]any, error) {
	v, err := Evaluate(chrome, dom.Call(dom.ScrollStateFn, target))
	if err != nil {
		return nil, err
	}
	m, _ := v.(map[string]any)
	return m, nil
}

func WaitForTargetChange(chrome *bridge.Chrome, target string) (any, error) {
	read := func() (any, error) {
		return Evaluate(chrome, dom.Call(dom.TargetStateFn, target))
	}
	base, err := read()
	if err != nil {
		return nil, err
	}
	baseB, _ := json.Marshal(base)
	deadline := time.Now().Add(time.Duration(chrome.Timeout) * time.Second)
	attempt := 0
	for {
		cur, err := read()
		if err != nil {
			return nil, err
		}
		curB, _ := json.Marshal(cur)
		if string(curB) != string(baseB) {
			return cur, nil
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			break
		}
		time.Sleep(nextPollDelay(attempt, rem))
		attempt++
	}
	return nil, contract.NewFailure("TIMEOUT", "指定区域在等待时间内没有变化", "先用 read 或 snapshot 检查页面", map[string]any{"condition": "change", "target": target})
}

func WaitForChange(chrome *bridge.Chrome, baseline map[string]any) (map[string]any, error) {
	deadline := time.Now().Add(time.Duration(chrome.Timeout) * time.Second)
	attempt := 0
	for {
		cur, err := Inspect(chrome, "ready", "", 0, 8000, true, false)
		if err != nil {
			f := contract.AsFailure(err)
			if f.Code != "NAVIGATING" && f.Code != "TAB_UNAVAILABLE" {
				return nil, err
			}
		} else {
			ready, _ := cur["matched"].(bool)
			if ready && (strOf(cur["url"]) != strOf(baseline["url"]) || strOf(cur["text"]) != strOf(baseline["text"]) || strOf(cur["controls"]) != strOf(baseline["controls"])) {
				return cur, nil
			}
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			break
		}
		time.Sleep(nextPollDelay(attempt, rem))
		attempt++
	}
	return nil, contract.NewFailure("TIMEOUT", "页面在等待时间内没有变化", "先用 read 或 snapshot 检查页面", map[string]any{"condition": "change"})
}

// CollectExtract executes single- or multi-page/scroll extraction, strictly applying --limit and --offset!
func CollectExtract(chrome *bridge.Chrome, req *contract.Request, first map[string]any, writeOut func(path string, items any, pretty bool) (map[string]any, error)) (map[string]any, error) {
	opts := req.Opts
	kind := req.Args[0]
	nextSel := strOf(opts["next"])
	scrollMode := boolOpt(opts, "scroll")
	outPath := strOf(opts["out"])
	offset := intOpt(opts, "offset", 0)
	limit := intOpt(opts, "limit", 0)

	if nextSel == "" && !scrollMode {
		items := first["items"]
		res := map[string]any{"external_data": true, "items": items, "count": first["count"]}
		if arr, ok := items.([]any); ok {
			if outPath != "" {
				fileInfo, err := writeOut(outPath, arr, req.Pretty)
				if err != nil {
					return nil, err
				}
				res["output"] = fileInfo
				// When saving to file, avoid echoing huge arrays back to stdout!
				previewCount := min(3, len(arr))
				res["items_preview"] = arr[:previewCount]
				delete(res, "items")
				return res, nil
			}
			if offset > 0 || limit > 0 {
				start := min(offset, len(arr))
				end := len(arr)
				if limit > 0 {
					end = min(len(arr), start+limit)
				}
				sliced := arr[start:end]
				res["items"] = sliced
				res["count"] = len(sliced)
				for k, v := range SliceInfo(offset, len(sliced), len(arr)) {
					res[k] = v
				}
			}
		} else if outPath != "" {
			fileInfo, err := writeOut(outPath, items, req.Pretty)
			if err != nil {
				return nil, err
			}
			res["output"] = fileInfo
			delete(res, "items")
		}
		return res, nil
	}

	maxPages := intOpt(opts, "pages", 50)
	keyField := strOf(opts["key"])
	collected := []any{}
	seen := map[string]bool{}
	add := func(val any) {
		var rows []any
		if arr, ok := val.([]any); ok {
			rows = arr
		} else {
			rows = []any{val}
		}
		for _, row := range rows {
			var k any = row
			if keyField != "" {
				if m, ok := row.(map[string]any); ok {
					k = m[keyField]
				}
			}
			kb, _ := json.Marshal(k)
			id := string(kb)
			if !seen[id] {
				seen[id] = true
				collected = append(collected, row)
			}
		}
	}
	add(first["items"])
	pages := 1
	stopped := false
	for pages < maxPages && !stopped {
		p, err := Inspect(chrome, "ready", "", 0, 8000, true, false)
		if err != nil {
			return nil, err
		}
		if chrome.Check != nil {
			if err := chrome.Check(); err != nil {
				return nil, err
			}
		}
		if nextSel != "" {
			nextJSON, _ := json.Marshal(nextSel)
			expr := fmt.Sprintf(`(function(){const e=document.querySelector(%s);return !e||e.matches(':disabled,[aria-disabled=true]')||!e.checkVisibility({visibilityProperty:true,opacityProperty:true})})()`, string(nextJSON))
			disabled, err := Evaluate(chrome, expr)
			if err != nil {
				return nil, err
			}
			if b, _ := disabled.(bool); b {
				break
			}
			chrome.MayHaveWritten = true
			clickReq := &contract.Request{Name: "click", Args: []string{nextSel}, Opts: map[string]any{"timeout": chrome.Timeout}}
			if _, err := Interact(chrome, p, clickReq); err != nil {
				return nil, err
			}
			if _, err := WaitForChange(chrome, p); err != nil {
				return nil, err
			}
		} else {
			container := strOf(opts["container"])
			before, err := ScrollState(chrome, container)
			if err != nil {
				return nil, err
			}
			if end, _ := before["end"].(bool); end {
				break
			}
			chrome.MayHaveWritten = true
			vpH, _ := numOf(before["viewport"])
			px := max(320, int(vpH*0.8))
			scrollReq := &contract.Request{Name: "scroll", Args: []string{"down"}, Opts: map[string]any{"_pixels": px, "target": container, "timeout": chrome.Timeout}}
			if _, err := Interact(chrome, p, scrollReq); err != nil {
				return nil, err
			}
			afterScroll, err := ScrollState(chrome, container)
			if err != nil {
				return nil, err
			}
			if afterScroll["top"] == before["top"] && afterScroll["end"] == true {
				stopped = true
			}
			if !stopped {
				if _, err := WaitForChange(chrome, p); err != nil {
					if contract.AsFailure(err).Code == "TIMEOUT" {
						stopped = true
					} else {
						return nil, err
					}
				}
			}
		}
		nxt, err := ExtractOnce(chrome, kind, opts)
		if err != nil {
			return nil, err
		}
		oldCount := len(collected)
		add(nxt["items"])
		pages++
		if len(collected) == oldCount && nextSel == "" {
			stopped = true
		}
	}

	hasMorePages := pages >= maxPages && !stopped
	res := map[string]any{
		"external_data":  true,
		"count":          len(collected),
		"pages":          pages,
		"has_more_pages": hasMorePages,
	}
	if outPath != "" {
		fileInfo, err := writeOut(outPath, collected, req.Pretty)
		if err != nil {
			return nil, err
		}
		res["output"] = fileInfo
		res["items_preview"] = collected[:min(3, len(collected))]
		return res, nil
	}
	if offset > 0 || limit > 0 {
		start := min(offset, len(collected))
		end := len(collected)
		if limit > 0 {
			end = min(len(collected), start+limit)
		}
		sliced := collected[start:end]
		res["items"] = sliced
		res["count"] = len(sliced)
		for k, v := range SliceInfo(offset, len(sliced), len(collected)) {
			res[k] = v
		}
		return res, nil
	}
	res["items"] = collected
	return res, nil
}
