package page

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Xichun123/browserctl/internal/bridge"
	"github.com/Xichun123/browserctl/internal/contract"
	"github.com/Xichun123/browserctl/internal/dom"
	"github.com/Xichun123/browserctl/internal/store"
)

func ResultOf(reply map[string]any) (map[string]any, error) {
	if exc, ok := reply["exceptionDetails"].(map[string]any); ok && exc != nil {
		msg := "页面求值失败"
		if eObj, ok := exc["exception"].(map[string]any); ok {
			if d, ok := eObj["description"].(string); ok && d != "" {
				msg = d
			}
		} else if t, ok := exc["text"].(string); ok && t != "" {
			msg = t
		}
		if nl := strings.IndexByte(msg, '\n'); nl >= 0 {
			msg = msg[:nl]
		}
		if len(msg) > 320 {
			msg = msg[:320]
		}
		if idx := strings.Index(msg, "INVALID_SELECTOR:"); idx >= 0 {
			detail := strings.TrimSpace(msg[idx+len("INVALID_SELECTOR:"):])
			if detail == "" {
				detail = "CSS 选择器无效"
			}
			return nil, contract.NewFailure("INVALID_SELECTOR", detail, "检查 --target 或 --fields 中的 CSS 选择器（行本身可用 \".\" 或 \":scope\"，取属性用 CSS@attr）")
		}
		if strings.Contains(msg, "querySelector") || strings.Contains(msg, "not a valid selector") {
			return nil, contract.NewFailure("INVALID_SELECTOR", "CSS 选择器无效: "+msg, "检查 CSS 选择器语法或重新 snapshot")
		}
		return nil, contract.NewFailure("PAGE_ERROR", msg, "检查表达式或重新 snapshot")
	}
	res, ok := reply["result"].(map[string]any)
	if !ok || res == nil {
		return nil, contract.NewFailure("BRIDGE_ERROR", "未取得页面结果", "browserctl doctor")
	}
	return res, nil
}

func Evaluate(chrome *bridge.Chrome, expression string) (any, error) {
	reply, err := chrome.CDP("Runtime.evaluate", map[string]any{
		"expression":    expression,
		"returnByValue": true,
		"awaitPromise":  true,
		"timeout":       chrome.Timeout * 1000,
	})
	if err != nil {
		return nil, err
	}
	obj, err := ResultOf(reply)
	if err != nil {
		return nil, err
	}
	if v, ok := obj["value"]; ok {
		return v, nil
	}
	if uv, ok := obj["unserializableValue"]; ok {
		return uv, nil
	}
	return nil, nil
}

func Summary(p map[string]any) map[string]any {
	return map[string]any{
		"title": strOf(p["title"]),
		"url":   strOf(p["url"]),
	}
}

func Guard(p map[string]any) (map[string]any, error) {
	if p == nil {
		return nil, contract.NewFailure("NAVIGATING", "页面信息暂不可用", "等待后重新 snapshot")
	}
	if blocked, _ := p["blocked"].(bool); blocked {
		f := contract.NewFailure("NEEDS_HUMAN", "页面可能要求人工验证，已停止后续操作",
			"请本人在原标签完成验证，然后执行 resume 并重新 snapshot，不要重放之前的操作",
			map[string]any{"page": Summary(p)})
		return nil, f
	}
	u := strOf(p["url"])
	orig, okOrig := numOf(p["origin"])
	if u == "" || !okOrig || math.IsNaN(orig) || math.IsInf(orig, 0) {
		return nil, contract.NewFailure("NAVIGATING", "页面信息暂不可用", "等待后重新 snapshot")
	}
	if strings.HasPrefix(u, "chrome-error:") {
		f := contract.NewFailure("LOAD_FAILED", "Chrome 未能载入网址", "请检查网址和网络；若为偶发断连，可直接在同一会话用 reload 或 go <url> 重试（无需新建标签）")
		f.Next = &contract.NextAction{Op: "reload"}
		return nil, f
	}
	return p, nil
}

func InspectRaw(chrome *bridge.Chrome, condition, value string, offset, limit int, monitor, exact bool) (map[string]any, error) {
	if condition == "" {
		condition = "ready"
	}
	val, err := Evaluate(chrome, dom.Call(dom.InspectPageFn, condition, value, offset, limit, monitor, exact))
	if err != nil {
		return nil, err
	}
	m, _ := val.(map[string]any)
	return m, nil
}

func Inspect(chrome *bridge.Chrome, condition, value string, offset, limit int, monitor, exact bool) (map[string]any, error) {
	m, err := InspectRaw(chrome, condition, value, offset, limit, monitor, exact)
	if err != nil {
		return nil, err
	}
	return Guard(m)
}

func nextPollDelay(attempt int, rem time.Duration) time.Duration {
	delay := 150 * time.Millisecond
	switch attempt {
	case 0:
		delay = 20 * time.Millisecond
	case 1:
		delay = 40 * time.Millisecond
	case 2:
		delay = 80 * time.Millisecond
	}
	if rem < delay {
		return rem
	}
	return delay
}

func WaitFor(chrome *bridge.Chrome, condition, value string, exact bool, previous map[string]any) (map[string]any, error) {
	deadline := time.Now().Add(time.Duration(chrome.Timeout) * time.Second)
	var last map[string]any
	attempt := 0
	prevIsErr := previous != nil && strings.HasPrefix(strOf(previous["url"]), "chrome-error:")
	for {
		var (
			p   map[string]any
			err error
		)
		if prevIsErr {
			var raw map[string]any
			raw, err = InspectRaw(chrome, condition, value, 0, 0, false, exact)
			if err == nil {
				if raw != nil && strings.HasPrefix(strOf(raw["url"]), "chrome-error:") && raw["origin"] == previous["origin"] {
					err = contract.NewFailure("NAVIGATING", "正在从错误页重新导航", "")
				} else {
					p, err = Guard(raw)
				}
			}
		} else {
			p, err = Inspect(chrome, condition, value, 0, 0, false, exact)
		}
		if err != nil {
			f := contract.AsFailure(err)
			if f.Code != "NAVIGATING" && f.Code != "TAB_UNAVAILABLE" {
				return nil, err
			}
		} else {
			last = p
			changed := previous == nil || strOf(p["url"]) != strOf(previous["url"]) || p["origin"] != previous["origin"]
			if matched, _ := p["matched"].(bool); matched && changed && strOf(p["url"]) != "about:blank" {
				return p, nil
			}
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			break
		}
		time.Sleep(nextPollDelay(attempt, rem))
		attempt++
	}
	details := map[string]any{"condition": condition}
	if last != nil {
		details["page"] = Summary(last)
	}
	return nil, contract.NewFailure("TIMEOUT", "等待条件未满足", "先用 read 或 snapshot 检查当前页面（--after 默认忽略大小写；若页面较慢可加 --timeout SEC）", details)
}

// WaitForNavigation waits for the document to become ready and then gives SPA pages a bounded
// settle window (up to 4.5s) so client-rendered feeds/articles finish mounting before returning.
// Once ready is satisfied, it never fails with TIMEOUT if settle heuristics don't trigger.
func WaitForNavigation(chrome *bridge.Chrome, previous map[string]any) (map[string]any, error) {
	start := time.Now()
	p, err := WaitFor(chrome, "ready", "", false, previous)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(strings.ToLower(strOf(p["url"])), "chrome:") {
		return p, nil
	}
	if settled, _ := p["settled"].(bool); settled {
		return p, nil
	}

	totalDeadline := start.Add(time.Duration(chrome.Timeout) * time.Second)
	settleDeadline := time.Now().Add(4500 * time.Millisecond)
	if totalDeadline.Before(settleDeadline) {
		settleDeadline = totalDeadline
	}

	last := p
	prevTitle := strOf(p["title"])
	prevMainLen, _ := numOf(p["mainLen"])
	stable := 0
	attempt := 0

	for {
		rem := time.Until(settleDeadline)
		if rem <= 0 {
			return last, nil
		}
		time.Sleep(nextPollDelay(attempt+2, rem))
		attempt++

		cur, err := Inspect(chrome, "ready", "", 0, 0, false, false)
		if err != nil {
			f := contract.AsFailure(err)
			if f.Code == "NAVIGATING" || f.Code == "TAB_UNAVAILABLE" {
				continue
			}
			if f.Code == "NEEDS_HUMAN" || f.Code == "LOAD_FAILED" || f.Code == "DIALOG_OPEN" {
				return nil, err
			}
			return last, nil
		}
		last = cur
		if settled, _ := cur["settled"].(bool); settled {
			return cur, nil
		}
		curTitle := strOf(cur["title"])
		curMainLen, _ := numOf(cur["mainLen"])
		hasSpinner, _ := cur["hasSpinner"].(bool)
		if strOf(cur["ready"]) == "complete" && !hasSpinner {
			if curTitle == prevTitle && curMainLen == prevMainLen {
				stable++
				if stable >= 2 {
					return cur, nil
				}
			} else {
				stable = 0
			}
		} else {
			stable = 0
		}
		prevTitle = curTitle
		prevMainLen = curMainLen
	}
}

func DocumentKey(target store.Target, frame string, p map[string]any) string {
	arr := []any{target.Browser, target.Profile, target.Tab}
	if frame != "" {
		arr = append(arr, frame)
	}
	arr = append(arr, p["origin"], strOf(p["url"]))
	b, _ := json.Marshal(arr)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:10]
}

var refRe = regexp.MustCompile(`^@(\d+)\.([a-f0-9]{10})\.([a-f0-9]{12})$`)

func RefID(ref, docKey string) (int, error) {
	m := refRe.FindStringSubmatch(ref)
	if m == nil || m[2] != docKey {
		f := contract.NewFailure("STALE_REF", "引用与当前标签或页面不匹配", "重新 snapshot 后使用新引用", map[string]any{"dispatched": false})
		f.Next = &contract.NextAction{Op: "snapshot"}
		return 0, f
	}
	n, _ := strconv.Atoi(m[1])
	return n, nil
}

var controlRoles = map[string]bool{
	"button": true, "link": true, "textbox": true, "searchbox": true, "combobox": true,
	"checkbox": true, "radio": true, "switch": true, "slider": true, "spinbutton": true,
	"listbox": true, "option": true, "tab": true, "menuitem": true, "menuitemcheckbox": true,
	"menuitemradio": true, "treeitem": true, "disclosuretriangle": true, "colorwell": true,
	"date": true, "datetime": true, "inputtime": true, "scrollbar": true, "iframe": true,
}

func axValStr(node map[string]any, key string) string {
	if obj, ok := node[key].(map[string]any); ok {
		if s, ok := obj["value"].(string); ok {
			return s
		}
	}
	return ""
}

func axValRaw(node map[string]any, key string) any {
	if obj, ok := node[key].(map[string]any); ok {
		return obj["value"]
	}
	return nil
}

func indexAXNodes(nodes []any) map[string]map[string]any {
	byID := make(map[string]map[string]any, len(nodes))
	for _, raw := range nodes {
		n, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if id, ok := n["nodeId"].(string); ok && id != "" {
			byID[id] = n
		}
	}
	return byID
}

var (
	reRelTimeCN    = regexp.MustCompile(`\d+\s*(?:秒钟?|分钟?|小时|天)\s*前`)
	reRelTimeEN    = regexp.MustCompile(`(?i)\b\d+\s*(?:seconds?|secs?|minutes?|mins?|hours?|hrs?|days?)\s+ago\b`)
	reRelTimeShort = regexp.MustCompile(`(?i)(^|[\s·•])\d+[smh]($|[\s·•])`)
	reJustNow      = regexp.MustCompile(`(?i)(?:刚刚|\bjust now\b)`)
	reFeedMetrics  = regexp.MustCompile(`(?i)\d[\d,.万亿kKmMbB]*\s*(?:次查看|次浏览|条回复|个回复|次转帖|次转发|次喜欢|个赞|次点赞|个书签|次收藏|views?|replies|reply|reposts?|retweets?|likes?|bookmarks?)`)
)

// normalizeSemanticName strips ticking relative timestamps (and live engagement counters on
// social/feed articles) so refs on the same DOM node do not spuriously go stale seconds later.
func normalizeSemanticName(raw any, isArticle bool) any {
	s, ok := raw.(string)
	if !ok || s == "" {
		return raw
	}
	s = reRelTimeCN.ReplaceAllString(s, "<reltime>")
	s = reRelTimeEN.ReplaceAllString(s, "<reltime>")
	if isArticle {
		s = reJustNow.ReplaceAllString(s, "<reltime>")
		s = reRelTimeShort.ReplaceAllString(s, "${1}<reltime>${2}")
		s = reFeedMetrics.ReplaceAllString(s, "<metric>")
	}
	return normalizeSpace(s)
}

func semanticKey(node map[string]any, byID map[string]map[string]any, internal bool) string {
	roleStr := strings.ToLower(axValStr(node, "role"))
	sig := []any{axValRaw(node, "role"), normalizeSemanticName(axValRaw(node, "name"), roleStr == "article")}
	if internal {
		if desc := axValStr(node, "description"); desc != "" {
			sig = append(sig, desc)
		}
	}
	parentID, _ := node["parentId"].(string)
	for depth := 0; parentID != "" && depth < 64; depth++ {
		parent, ok := byID[parentID]
		if !ok {
			break
		}
		pr := strings.ToLower(axValStr(parent, "role"))
		if pr == "row" || pr == "layouttablerow" || pr == "listitem" || pr == "article" || pr == "treeitem" {
			sig = append(sig, parent["backendDOMNodeId"], normalizeSemanticName(axValRaw(parent, "name"), pr == "article"))
			break
		}
		parentID, _ = parent["parentId"].(string)
	}
	b, _ := json.Marshal(sig)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:12]
}

func VerifyRef(chrome *bridge.Chrome, ref string, p map[string]any) (int, error) {
	id, err := RefID(ref, DocumentKey(chrome.Target, chrome.Frame, p))
	if err != nil {
		return 0, err
	}
	res, err := chrome.CDP("Accessibility.getPartialAXTree", map[string]any{
		"backendNodeId":  id,
		"fetchRelatives": true,
	})
	if err != nil {
		return 0, err
	}
	nodes, _ := res["nodes"].([]any)
	byID := indexAXNodes(nodes)
	internal := contract.NormalizeInternalURL(strOf(p["url"])) != ""
	for _, raw := range nodes {
		n, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if ignored, _ := n["ignored"].(bool); ignored {
			continue
		}
		if bid, ok := numOf(n["backendDOMNodeId"]); ok && int(bid) == id {
			if strings.HasSuffix(ref, "."+semanticKey(n, byID, internal)) {
				return id, nil
			}
			break
		}
	}
	f := contract.NewFailure("STALE_REF", "控件名称、角色或所属记录已改变", "重新 snapshot 核对当前目标", map[string]any{"dispatched": false})
	f.Next = &contract.NextAction{Op: "snapshot"}
	return 0, f
}

func ExtractElements(nodes []any, key string, internal bool, selectOpts []any) []map[string]any {
	byID := indexAXNodes(nodes)
	seen := map[int]bool{}
	out := []map[string]any{}

	// Map select options by normalized label/name for enriching combobox nodes.
	selByLabel := map[string]any{}
	for _, raw := range selectOpts {
		if m, ok := raw.(map[string]any); ok {
			lbl := normalizeSpace(strOf(m["label"]))
			if lbl != "" {
				selByLabel[strings.ToLower(lbl)] = m["options"]
			}
			if nm := normalizeSpace(strOf(m["name"])); nm != "" {
				if _, exists := selByLabel[strings.ToLower(nm)]; !exists {
					selByLabel[strings.ToLower(nm)] = m["options"]
				}
			}
		}
	}

	for _, raw := range nodes {
		node, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if ignored, _ := node["ignored"].(bool); ignored {
			continue
		}
		bidF, okID := numOf(node["backendDOMNodeId"])
		id := int(bidF)
		if !okID || id == 0 || seen[id] {
			continue
		}
		role := strings.ToLower(axValStr(node, "role"))
		props := map[string]any{}
		if rawProps, ok := node["properties"].([]any); ok {
			for _, pr := range rawProps {
				if pm, ok := pr.(map[string]any); ok {
					pname, _ := pm["name"].(string)
					props[pname] = axValRaw(pm, "value")
				}
			}
		}
		focusable, _ := props["focusable"].(bool)
		editable, _ := props["editable"].(bool)
		if !controlRoles[role] && !focusable && !editable {
			continue
		}
		if role == "rootwebarea" || role == "webarea" {
			continue
		}
		seen[id] = true
		name := axValStr(node, "name")
		if len(name) > 200 {
			name = truncateStr(name, 200)
		}
		item := map[string]any{
			"ref":  "@" + strconv.Itoa(id) + "." + key + "." + semanticKey(node, byID, internal),
			"role": role,
			"name": name,
		}
		if internal {
			desc := axValStr(node, "description")
			if desc != "" && desc != name {
				item["description"] = truncateStr(desc, 300)
			}
		}
		for _, prop := range []string{"disabled", "checked", "expanded", "selected", "readonly", "required", "focused"} {
			if v, ok := props[prop]; ok && v != nil {
				if b, isBool := v.(bool); isBool {
					if b || prop == "checked" || prop == "selected" || prop == "expanded" {
						item[prop] = b
					}
				} else {
					item[prop] = v
				}
			}
		}
		if role == "combobox" && len(selByLabel) > 0 {
			if opts, ok := selByLabel[strings.ToLower(normalizeSpace(name))]; ok {
				item["options"] = opts
			}
		}
		out = append(out, item)
	}
	return out
}

func SliceInfo(offset, length, total int) map[string]any {
	var next any
	hasMore := offset+length < total
	if hasMore {
		next = offset + length
	}
	return map[string]any{
		"offset":   offset,
		"total":    total,
		"has_more": hasMore,
		"next":     next,
	}
}

func elementHaystack(el map[string]any) string {
	return strings.ToLower(strOf(el["name"]) + " " + strOf(el["role"]) + " " + strOf(el["description"]))
}

// filterElements matches snapshot controls using exact phrase -> all-words AND -> any-word OR
// (ranked by distinct token hits), plus explicit `|` alternation.
func filterElements(all []map[string]any, rawFilter string) ([]map[string]any, string) {
	filter := strings.ToLower(strings.TrimSpace(rawFilter))
	if filter == "" {
		return all, ""
	}
	if strings.Contains(filter, "|") {
		rawBranches := strings.Split(filter, "|")
		var branches [][]string
		for _, br := range rawBranches {
			if toks := strings.Fields(br); len(toks) > 0 {
				branches = append(branches, toks)
			}
		}
		if len(branches) == 0 {
			return all, ""
		}
		out := make([]map[string]any, 0, len(all))
		for _, el := range all {
			hay := elementHaystack(el)
			for _, toks := range branches {
				ok := true
				for _, t := range toks {
					if !strings.Contains(hay, t) {
						ok = false
						break
					}
				}
				if ok {
					out = append(out, el)
					break
				}
			}
		}
		return out, "or"
	}

	tokens := strings.Fields(filter)
	if len(tokens) <= 1 {
		out := make([]map[string]any, 0, len(all))
		for _, el := range all {
			if strings.Contains(elementHaystack(el), filter) {
				out = append(out, el)
			}
		}
		return out, "exact"
	}

	var exactHits []map[string]any
	for _, el := range all {
		if strings.Contains(elementHaystack(el), filter) {
			exactHits = append(exactHits, el)
		}
	}
	if len(exactHits) > 0 {
		return exactHits, "exact"
	}

	var allHits []map[string]any
	for _, el := range all {
		hay := elementHaystack(el)
		ok := true
		for _, t := range tokens {
			if !strings.Contains(hay, t) {
				ok = false
				break
			}
		}
		if ok {
			allHits = append(allHits, el)
		}
	}
	if len(allHits) > 0 {
		return allHits, "all"
	}

	type scored struct {
		el    map[string]any
		score int
		idx   int
	}
	var anyHits []scored
	for i, el := range all {
		hay := elementHaystack(el)
		hits := 0
		for _, t := range tokens {
			if strings.Contains(hay, t) {
				hits++
			}
		}
		if hits > 0 {
			anyHits = append(anyHits, scored{el: el, score: hits, idx: i})
		}
	}
	sort.SliceStable(anyHits, func(i, j int) bool {
		if anyHits[i].score != anyHits[j].score {
			return anyHits[i].score > anyHits[j].score
		}
		return anyHits[i].idx < anyHits[j].idx
	})
	out := make([]map[string]any, 0, len(anyHits))
	for _, s := range anyHits {
		out = append(out, s.el)
	}
	return out, "any"
}

func Snapshot(chrome *bridge.Chrome, opts map[string]any) (map[string]any, error) {
	offset := intOpt(opts, "offset", 0)
	limit := intOpt(opts, "limit", 60)
	filter := strOf(opts["filter"])
	viewport := boolOpt(opts, "viewport")
	changes := boolOpt(opts, "changes")

	steps := [][]any{
		{"Runtime.evaluate", map[string]any{"expression": dom.Call(dom.InspectPageFn, "ready", "", 0, 600, changes, false), "returnByValue": true}},
		{"Accessibility.getFullAXTree", map[string]any{}},
		{"Runtime.evaluate", map[string]any{"expression": dom.Call(dom.SnapshotExtrasFn), "returnByValue": true}},
		{"Runtime.evaluate", map[string]any{"expression": "[performance.timeOrigin,location.href]", "returnByValue": true}},
	}
	replies, err := chrome.Sequence(steps)
	if err != nil {
		return nil, err
	}
	beforeObj, err := ResultOf(replies[0])
	if err != nil {
		return nil, err
	}
	pMap, _ := beforeObj["value"].(map[string]any)
	p, err := Guard(pMap)
	if err != nil {
		return nil, err
	}
	afterObj, err := ResultOf(replies[3])
	if err != nil {
		return nil, err
	}
	afterArr, _ := afterObj["value"].([]any)
	if len(afterArr) < 2 || afterArr[0] != p["origin"] || strOf(afterArr[1]) != strOf(p["url"]) {
		return nil, contract.NewFailure("NAVIGATING", "生成快照时页面已切换", "重新 snapshot")
	}

	var selectOpts []any
	var structures []any
	if extObj, err := ResultOf(replies[2]); err == nil {
		if m, ok := extObj["value"].(map[string]any); ok {
			selectOpts, _ = m["selects"].([]any)
			structures, _ = m["structures"].([]any)
		}
	}

	treeNodes, _ := replies[1]["nodes"].([]any)
	docKey := DocumentKey(chrome.Target, chrome.Frame, p)
	internal := contract.NormalizeInternalURL(strOf(p["url"])) != ""
	all := ExtractElements(treeNodes, docKey, internal, selectOpts)

	filtered, filterMode := filterElements(all, filter)

	// Fast batched viewport filtering! Uses extension's parallel batchBoxModels when available,
	// or batches DOM.getBoxModel into chunks via chrome.Sequence (1-2 IPC hops instead of 200!).
	if viewport && len(filtered) > 0 {
		vpMap, _ := p["viewport"].(map[string]any)
		scrollX, _ := numOf(vpMap["scrollX"])
		scrollY, _ := numOf(vpMap["scrollY"])
		vpW, _ := numOf(vpMap["width"])
		vpH, _ := numOf(vpMap["height"])

		ids := make([]int, len(filtered))
		for i, item := range filtered {
			ref := strOf(item["ref"])
			if dot := strings.IndexByte(ref, '.'); dot > 1 {
				ids[i], _ = strconv.Atoi(ref[1:dot])
			}
		}

		var boxes []any
		peer, _ := chrome.EnsurePeer()
		if peer.FastViewport && chrome.CustomCDP == nil {
			if raw, err := chrome.Command("boxModels", map[string]any{"backendNodeIds": ids}); err == nil {
				boxes, _ = raw.([]any)
			}
		}
		if boxes == nil {
			// Fallback: single-socket batched CDP calls via Sequence!
			boxes = make([]any, len(ids))
			for start := 0; start < len(ids); start += 40 {
				end := min(len(ids), start+40)
				batch := make([][]any, 0, end-start)
				for _, bid := range ids[start:end] {
					batch = append(batch, []any{"DOM.getBoxModel", map[string]any{"backendNodeId": bid}})
				}
				if res, err := chrome.Sequence(batch); err == nil {
					for i, b := range res {
						boxes[start+i] = b
					}
				} else {
					for i, bid := range ids[start:end] {
						if b, err := chrome.CDP("DOM.getBoxModel", map[string]any{"backendNodeId": bid}); err == nil {
							boxes[start+i] = b
						}
					}
				}
			}
		}

		vis := make([]map[string]any, 0, len(filtered))
		for i, item := range filtered {
			if i >= len(boxes) {
				continue
			}
			bm, _ := boxes[i].(map[string]any)
			model, _ := bm["model"].(map[string]any)
			quad, _ := model["content"].([]any)
			if len(quad) < 8 {
				continue
			}
			minX, maxX := math.Inf(1), math.Inf(-1)
			minY, maxY := math.Inf(1), math.Inf(-1)
			for j := 0; j+1 < len(quad); j += 2 {
				x, _ := numOf(quad[j])
				y, _ := numOf(quad[j+1])
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
			if maxX-scrollX > 0 && minX-scrollX < vpW && maxY-scrollY > 0 && minY-scrollY < vpH {
				vis = append(vis, item)
			}
		}
		filtered = vis
	}

	var change map[string]any
	if changes {
		change = store.PageChange(docKey, strOf(p["url"]), strOf(p["title"]), strOf(p["text"]), strOf(p["controls"]), all)
	}
	unchanged := change != nil && change["changed"] == false
	visible := filtered
	if unchanged {
		visible = []map[string]any{}
	}
	end := min(len(visible), offset+limit)
	start := min(offset, len(visible))
	items := visible[start:end]

	textVal := strOf(p["text"])
	if unchanged {
		textVal = ""
	}
	totalText, _ := numOf(p["total"])
	out := map[string]any{
		"external_data": true,
		"title":         strOf(p["title"]),
		"url":           strOf(p["url"]),
		"viewport":      p["viewport"],
		"text":          textVal,
		"text_has_more": int(totalText) > len([]rune(textVal)),
		"elements":      items,
	}
	if filterMode == "any" {
		out["filter_mode"] = "any"
	}
	if unchanged {
		out["outcome"] = "unchanged"
	} else if len(structures) > 0 {
		out["data_structures"] = structures
	}
	if change != nil {
		out["changes"] = change
	}
	for k, v := range SliceInfo(offset, len(items), len(visible)) {
		out[k] = v
	}
	return out, nil
}

func HistoryEntry(chrome *bridge.Chrome, dir string) (map[string]any, error) {
	res, err := chrome.CDP("Page.getNavigationHistory", nil)
	if err != nil {
		return nil, err
	}
	curF, _ := numOf(res["currentIndex"])
	entries, _ := res["entries"].([]any)
	delta := 1
	if dir == "back" {
		delta = -1
	}
	idx := int(curF) + delta
	if idx < 0 || idx >= len(entries) {
		return nil, contract.NewFailure("HISTORY_BOUNDARY", "这个方向没有更多历史记录", "browserctl history")
	}
	entry, _ := entries[idx].(map[string]any)
	u := strOf(entry["url"])
	if strings.HasPrefix(strings.ToLower(u), "chrome:") && contract.NormalizeInternalURL(u) == "" {
		return nil, contract.NewFailure("INVALID_URL", "不能通过历史记录执行 Chrome 命令地址", "")
	}
	return entry, nil
}

func Navigate(chrome *bridge.Chrome, cmd, url string, before map[string]any) (map[string]any, error) {
	previous := before
	switch cmd {
	case "go":
		res, err := chrome.CDP("Page.navigate", map[string]any{"url": url})
		if err != nil {
			return nil, err
		}
		if et := strOf(res["errorText"]); et != "" {
			f := contract.NewFailure("LOAD_FAILED", et, "请检查网址和网络；若为偶发断连，可直接在同一会话用 reload 或 go <url> 重试（无需新建标签）")
			f.Next = &contract.NextAction{Op: "reload"}
			return nil, f
		}
		if dl, _ := res["isDownload"].(bool); dl {
			return map[string]any{"downloadStarted": true}, nil
		}
		if strOf(res["loaderId"]) == "" && strOf(before["url"]) == url {
			previous = nil
		}
	case "reload":
		if _, err := chrome.CDP("Page.reload", nil); err != nil {
			return nil, err
		}
	default:
		entry := chrome.HistoryTarget
		if entry == nil {
			var err error
			entry, err = HistoryEntry(chrome, cmd)
			if err != nil {
				return nil, err
			}
		}
		if _, err := chrome.CDP("Page.navigateToHistoryEntry", map[string]any{"entryId": entry["id"]}); err != nil {
			return nil, err
		}
	}
	after, err := WaitForNavigation(chrome, previous)
	if err != nil {
		return nil, err
	}
	return Summary(after), nil
}

func strOf(v any) string {
	s, _ := v.(string)
	return s
}

func numOf(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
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

func normalizeSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func truncateStr(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes])
}
