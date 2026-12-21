package network

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Xichun123/browserctl/internal/bridge"
	"github.com/Xichun123/browserctl/internal/contract"
)

const reloadHint = "在 chrome://extensions 重新加载 Browserctl，再重新执行 network start"

func strVal(v any) string {
	s, _ := v.(string)
	return s
}

func floatVal(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}

func intVal(opts map[string]any, key string, def int) int {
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

func sendNet(chrome *bridge.Chrome, action, id string) (map[string]any, error) {
	params := map[string]any{"action": action, "limit": 300}
	if id != "" {
		params["id"] = id
	}
	raw, err := chrome.Command("network", params)
	if err != nil {
		return nil, err
	}
	m, _ := raw.(map[string]any)
	return m, nil
}

func diagFields(res map[string]any) map[string]any {
	streams, _ := res["streams"].(bool)
	reqDetails, _ := res["requestDetails"].(bool)
	d := map[string]any{"streams": streams, "requestDetails": reqDetails}
	if !streams {
		d["hint"] = "完整请求详情和实时消息需要更新扩展。" + reloadHint
	}
	return d
}

func fetchRecords(chrome *bridge.Chrome) (map[string]any, []map[string]any, error) {
	res, err := sendNet(chrome, "list", "")
	if err != nil {
		return nil, nil, err
	}
	rawItems, _ := res["items"].([]any)
	items := make([]map[string]any, 0, len(rawItems))
	hasDetails, _ := res["requestDetails"].(bool)
	for _, it := range rawItems {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		if !hasDetails {
			cp := make(map[string]any, len(m))
			for k, v := range m {
				cp[k] = v
			}
			cp["url"] = SafeURL(strVal(m["url"]), false)
			if m["error"] != nil {
				cp["error"] = "failed"
			}
			m = cp
		}
		items = append(items, m)
	}
	return res, items, nil
}

func IsAPI(row map[string]any) bool {
	tp := strVal(row["type"])
	if tp == "Fetch" || tp == "XHR" || tp == "WebSocket" || tp == "EventSource" {
		return true
	}
	mime := strings.ToLower(strVal(row["mime"]))
	return strings.Contains(mime, "/json") || strings.Contains(mime, "+json") || strings.Contains(mime, "text/event-stream")
}

func MatchesFilter(row map[string]any, opts map[string]any) bool {
	if since, ok := floatVal(opts["since"]); ok {
		t, hasT := floatVal(row["time"])
		if !hasT || t < since {
			return false
		}
	}
	if f := strVal(opts["filter"]); f != "" {
		if !strings.Contains(strings.ToLower(strVal(row["url"])), strings.ToLower(f)) {
			return false
		}
	}
	if b, _ := opts["api"].(bool); b && !IsAPI(row) {
		return false
	}
	if tp := strVal(opts["type"]); tp != "" {
		if !strings.EqualFold(strVal(row["type"]), tp) {
			return false
		}
	}
	if m := strVal(opts["method"]); m != "" {
		if !strings.EqualFold(strVal(row["method"]), m) {
			return false
		}
	}
	if st := strings.ToLower(strVal(opts["status"])); st != "" {
		if st == "failed" {
			return row["error"] != nil && row["error"] != ""
		}
		stNum, hasSt := floatVal(row["status"])
		if !hasSt {
			return false
		}
		stStr := strconv.Itoa(int(stNum))
		if strings.HasSuffix(st, "xx") {
			return len(stStr) > 0 && stStr[0] == st[0]
		}
		return stStr == st
	}
	return true
}

func paginateRows(items []map[string]any, opts map[string]any) map[string]any {
	total := len(items)
	limit := intVal(opts, "limit", 50)
	offset := max(0, total-limit)
	if _, hasOff := opts["offset"]; hasOff {
		offset = intVal(opts, "offset", 0)
	}
	start := min(offset, total)
	end := min(total, start+limit)
	hasMore := end < total
	var next any
	if hasMore {
		next = end
	}
	return map[string]any{
		"recording": true,
		"total":     total,
		"offset":    start,
		"has_more":  hasMore,
		"next":      next,
		"items":     items[start:end],
	}
}

type ActionBaseline struct {
	Since   float64
	IDs     map[string]bool
	Dropped float64
}

func BeforeAction(chrome *bridge.Chrome) (*ActionBaseline, error) {
	res, items, err := fetchRecords(chrome)
	if err != nil {
		return nil, err
	}
	since, ok := floatVal(res["now"])
	if !ok {
		since = float64(time.Now().UnixMilli()) / 1000.0
	}
	ids := make(map[string]bool, len(items))
	for _, r := range items {
		ids[strVal(r["id"])] = true
	}
	dropped, _ := floatVal(res["dropped"])
	return &ActionBaseline{Since: since, IDs: ids, Dropped: dropped}, nil
}

func AfterAction(chrome *bridge.Chrome, base *ActionBaseline) (map[string]any, error) {
	res, items, err := fetchRecords(chrome)
	if err != nil {
		return nil, err
	}
	var added, api []map[string]any
	var reqIDs []string
	for _, r := range items {
		id := strVal(r["id"])
		if !base.IDs[id] {
			added = append(added, r)
			reqIDs = append(reqIDs, id)
			if IsAPI(r) {
				api = append(api, r)
			}
		}
	}
	until, ok := floatVal(res["now"])
	if !ok {
		until = float64(time.Now().UnixMilli()) / 1000.0
	}
	if len(api) > 20 {
		api = api[:20]
	}
	out := map[string]any{
		"since":      base.Since,
		"until":      until,
		"total":      len(added),
		"api":        len(api),
		"requestIds": reqIDs,
		"items":      api,
		"relation":   "time-window",
		"hint":       "仅表示操作期间新增。延迟请求可用 network list --since 加上 since 返回值查看",
	}
	if curDrop, ok := floatVal(res["dropped"]); ok {
		d := curDrop - base.Dropped
		if d < 0 {
			d = 0
		}
		out["dropped"] = int(d)
	}
	return out, nil
}

func parseResponseBody(body, mime string) (any, bool, error) {
	trimmed := strings.TrimSpace(body)
	looksJSON := strings.Contains(strings.ToLower(mime), "/json") || strings.Contains(strings.ToLower(mime), "+json") ||
		(len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '['))
	if looksJSON {
		if val, err := ParseJSONPreserveBigInt(trimmed); err == nil {
			scrubbed, ok := Scrub(val, 250000)
			if !ok {
				return nil, false, contract.NewFailure("UNSAFE_BODY", "响应 JSON 结构超过安全分析上限", "使用 --out 导出前先缩小范围")
			}
			return scrubbed, true, nil
		}
	}
	return SafeText(body), false, nil
}

func SelectPointer(root any, pointer string) (any, error) {
	if pointer == "" || pointer == "/" {
		return root, nil
	}
	parts := strings.Split(pointer[1:], "/")
	cur := root
	for _, raw := range parts {
		token := strings.ReplaceAll(strings.ReplaceAll(raw, "~1", "/"), "~0", "~")
		switch node := cur.(type) {
		case map[string]any:
			v, exists := node[token]
			if !exists {
				return nil, contract.NewFailure("FIELD_NOT_FOUND", "JSON 路径不存在: "+pointer, "先用 network analyze 查看可用路径")
			}
			cur = v
		case []any:
			idx, err := strconv.Atoi(token)
			if err != nil || idx < 0 || idx >= len(node) {
				return nil, contract.NewFailure("FIELD_NOT_FOUND", "数组索引超出范围: "+pointer, "先用 network analyze 查看数组长度")
			}
			cur = node[idx]
		default:
			return nil, contract.NewFailure("FIELD_NOT_FOUND", "JSON 路径无法继续展开: "+pointer, "先用 network analyze 查看合法的 JSON Pointer 路径")
		}
	}
	return cur, nil
}

func analyzeValue(val any, root string) map[string]any {
	fields := []map[string]any{}
	arrays := []map[string]any{}
	pagination := []string{}
	truncated := false
	pageHints := map[string]bool{
		"page": true, "pages": true, "pagesize": true, "pageno": true, "total": true, "totalcount": true,
		"totalpages": true, "hasmore": true, "has_more": true, "next": true, "nextcursor": true, "cursor": true, "offset": true, "limit": true,
	}
	var walk func(node any, path string, depth int)
	walk = func(node any, path string, depth int) {
		if len(fields) >= 150 || depth > 8 {
			truncated = true
			return
		}
		switch tv := node.(type) {
		case map[string]any:
			keys := make([]string, 0, len(tv))
			for k := range tv {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				p := path + "/" + strings.ReplaceAll(strings.ReplaceAll(k, "~", "~0"), "/", "~1")
				if pageHints[strings.ToLower(k)] {
					pagination = append(pagination, p)
				}
				walk(tv[k], p, depth+1)
			}
		case []any:
			colSet := map[string]bool{}
			for i := 0; i < len(tv) && i < 20; i++ {
				if m, ok := tv[i].(map[string]any); ok {
					for k := range m {
						colSet[k] = true
					}
				}
			}
			cols := make([]string, 0, len(colSet))
			for k := range colSet {
				cols = append(cols, k)
			}
			sort.Strings(cols)
			arrays = append(arrays, map[string]any{"path": path, "length": len(tv), "columns": cols})
			fields = append(fields, map[string]any{"path": path, "type": "array", "length": len(tv)})
			if len(tv) > 0 {
				walk(tv[0], path+"/0", depth+1)
			}
		default:
			tp := "null"
			if tv != nil {
				switch tv.(type) {
				case string:
					tp = "string"
				case bool:
					tp = "boolean"
				default:
					tp = "number"
				}
			}
			fields = append(fields, map[string]any{"path": path, "type": tp})
		}
	}
	walk(val, root, 0)
	return map[string]any{"fields": fields, "arrays": arrays, "pagination": pagination, "truncated": truncated}
}

func diffRows(before, after map[string]any) map[string]any {
	parseQ := func(u string) map[string]string {
		out := map[string]string{}
		if pu, err := url.Parse(u); err == nil {
			for k, vals := range pu.Query() {
				out[k] = strings.Join(vals, ",")
			}
		}
		return out
	}
	q1, q2 := parseQ(strVal(before["url"])), parseQ(strVal(after["url"]))
	qDiff := map[string]any{}
	keys := map[string]bool{}
	for k := range q1 {
		keys[k] = true
	}
	for k := range q2 {
		keys[k] = true
	}
	for k := range keys {
		if q1[k] != q2[k] {
			qDiff[k] = map[string]any{"before": q1[k], "after": q2[k]}
		}
	}
	return map[string]any{
		"before": map[string]any{"id": before["id"], "method": before["method"], "status": before["status"], "url": before["url"]},
		"after":  map[string]any{"id": after["id"], "method": after["method"], "status": after["status"], "url": after["url"]},
		"query":  qDiff,
		"post":   map[string]any{"before": before["post"], "after": after["post"]},
	}
}

func fetchBody(chrome *bridge.Chrome, hasDetails bool, row map[string]any) (any, bool, error) {
	id := strVal(row["id"])
	var res map[string]any
	var err error
	if hasDetails {
		res, err = sendNet(chrome, "body", id)
		if err != nil {
			return nil, false, err
		}
	} else {
		res, err = chrome.CDP("Network.getResponseBody", map[string]any{"requestId": id})
		if err != nil {
			if contract.AsFailure(err).Code != "CHROME_ERROR" {
				return nil, false, err
			}
			res = map[string]any{"bodyUnavailable": true}
		}
	}
	if b, _ := res["tooLarge"].(bool); b {
		return nil, false, contract.NewFailure("TOO_LARGE", "正文超过读取上限", "单次响应超过缓存上限，无法直接读取正文；可缩小页面筛选条件或改用页面自带导出")
	}
	bodyStr, okStr := res["body"].(string)
	b64, _ := res["base64Encoded"].(bool)
	if b64 || !okStr {
		return nil, false, contract.NewFailure("BODY_UNAVAILABLE", "没有可读的文本响应",
			"请求可能尚未完成、为二进制、超过缓存限制或已释放。实时消息请用 network messages")
	}
	return parseResponseBody(bodyStr, strVal(row["mime"]))
}

func previewBody(val any, isJSON bool, opts map[string]any, defaultLimit int) map[string]any {
	var text string
	if isJSON {
		b, _ := json.Marshal(val)
		text = string(b)
	} else {
		text = strVal(val)
	}
	runes := []rune(text)
	offset := intVal(opts, "offset", 0)
	limit := intVal(opts, "limit", defaultLimit)
	start := min(offset, len(runes))
	end := min(len(runes), start+limit)
	hasMore := end < len(runes)
	var next any
	if hasMore {
		next = end
	}
	return map[string]any{
		"external_data": true,
		"body":          string(runes[start:end]),
		"base64Encoded": false,
		"json":          isJSON,
		"total":         len(runes),
		"offset":        start,
		"has_more":      hasMore,
		"next":          next,
	}
}

func WaitForResponse(chrome *bridge.Chrome, base *ActionBaseline, spec string, timeoutSec int) (map[string]any, error) {
	eq := strings.IndexByte(spec, '=')
	if eq <= 0 {
		return nil, contract.UsageField("click", "--after-response", "/pointer=value", "响应条件格式为 /字段=值", nil)
	}
	ptr, expected := spec[:eq], spec[eq+1:]
	deadline := time.Now().Add(time.Duration(timeoutSec) * time.Second)
	var candidates []map[string]any
	attempt := 0

	for {
		logRes, items, err := fetchRecords(chrome)
		if err != nil {
			return nil, err
		}
		hasDetails, _ := logRes["requestDetails"].(bool)
		candidates = nil
		for _, r := range items {
			if !base.IDs[strVal(r["id"])] && IsAPI(r) && r["status"] != nil {
				candidates = append(candidates, r)
			}
		}
		var matched []map[string]any
		for _, row := range candidates {
			valObj := map[string]any{
				"status": row["status"], "url": row["url"], "method": row["method"], "type": row["type"], "mime": row["mime"],
			}
			if ptr == "/body" || strings.HasPrefix(ptr, "/body/") {
				bodyVal, _, berr := fetchBody(chrome, hasDetails, row)
				if berr != nil {
					code := contract.AsFailure(berr).Code
					if code == "BODY_UNAVAILABLE" || code == "NOT_FOUND" || code == "TOO_LARGE" || code == "UNSAFE_BODY" {
						continue
					}
					return nil, berr
				}
				valObj["body"] = bodyVal
			}
			got, serr := SelectPointer(valObj, ptr)
			if serr != nil {
				continue
			}
			gotJSON, _ := json.Marshal(got)
			if fmt.Sprint(got) == expected || string(gotJSON) == expected {
				matched = append(matched, map[string]any{
					"id": row["id"], "url": row["url"], "method": row["method"], "status": row["status"],
					"type": row["type"], "mime": row["mime"], "path": ptr, "value": got,
				})
			}
		}
		if len(matched) == 1 {
			return matched[0], nil
		}
		if len(matched) > 1 {
			return nil, contract.NewFailure("AMBIGUOUS_RESPONSE", "多个网络响应满足条件，无法确认业务回执",
				"缩小响应条件后重试，或用 network list 和 network detail 单独核对",
				map[string]any{"dispatched": true, "outcome": "unknown", "response": map[string]any{"condition": spec, "candidates": matched}})
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			break
		}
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
			delay = rem
		}
		time.Sleep(delay)
		attempt++
	}
	cands := make([]map[string]any, 0, min(20, len(candidates)))
	for i := 0; i < len(candidates) && i < 20; i++ {
		r := candidates[i]
		cands = append(cands, map[string]any{"id": r["id"], "url": r["url"], "method": r["method"], "status": r["status"], "type": r["type"]})
	}
	return nil, contract.NewFailure("TIMEOUT", "操作后的网络响应没有满足条件", "先用 network list 或 network detail 核对响应，勿自动重放",
		map[string]any{"dispatched": true, "outcome": "unknown", "response": map[string]any{"condition": spec, "candidates": cands}})
}

func Command(chrome *bridge.Chrome, req *contract.Request) (map[string]any, error) {
	op := req.Args[0]
	id := ""
	other := ""
	if len(req.Args) > 1 {
		id = req.Args[1]
	}
	if len(req.Args) > 2 {
		other = req.Args[2]
	}
	opts := req.Opts
	dryRun, _ := opts["dry-run"].(bool)

	if op == "start" || op == "clear" || op == "stop" {
		res, err := sendNet(chrome, op, "")
		if err != nil {
			return nil, err
		}
		if op == "start" {
			for k, v := range diagFields(res) {
				res[k] = v
			}
		}
		return res, nil
	}
	if op == "messages" {
		res, err := sendNet(chrome, "messages", "")
		if err != nil {
			return nil, err
		}
		rawMsgs, ok := res["messages"].([]any)
		if !ok {
			return nil, contract.NewFailure("EXTENSION_UPDATE_REQUIRED", "当前加载的扩展暂不支持实时消息", reloadHint)
		}
		filtered := []map[string]any{}
		for _, it := range rawMsgs {
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			if (id == "" || strVal(m["id"]) == id) && MatchesFilter(m, opts) {
				filtered = append(filtered, m)
			}
		}
		out := paginateRows(filtered, opts)
		out["dropped"] = res["dropped"]
		out["streamsUnavailable"] = res["streamsUnavailable"]
		if res["streamIssue"] != nil {
			out["streamIssue"] = res["streamIssue"]
		}
		return out, nil
	}

	logRes, items, err := fetchRecords(chrome)
	if err != nil {
		return nil, err
	}
	hasDetails, _ := logRes["requestDetails"].(bool)
	if op == "mark" {
		now, ok := floatVal(logRes["now"])
		if !ok {
			now = float64(time.Now().UnixMilli()) / 1000.0
		}
		return map[string]any{"since": now}, nil
	}
	if op == "list" || op == "export" {
		filtered := []map[string]any{}
		for _, r := range items {
			if MatchesFilter(r, opts) {
				filtered = append(filtered, r)
			}
		}
		if op == "export" {
			if dryRun {
				abs, err := CheckExclusivePath(id)
				if err != nil {
					return nil, err
				}
				return map[string]any{"path": abs, "count": len(filtered), "dispatched": false, "outcome": "preview"}, nil
			}
			out, err := ExportTrace(id, filtered)
			if err != nil {
				return nil, err
			}
			out["dropped"] = logRes["dropped"]
			for k, v := range diagFields(logRes) {
				out[k] = v
			}
			return out, nil
		}
		out := paginateRows(filtered, opts)
		out["dropped"] = logRes["dropped"]
		for k, v := range diagFields(logRes) {
			out[k] = v
		}
		return out, nil
	}

	findMeta := func(reqID string) (map[string]any, error) {
		var found map[string]any
		for _, r := range items {
			if strVal(r["id"]) == reqID {
				found = r
				break
			}
		}
		if found == nil {
			f := contract.NewFailure("NOT_FOUND", "记录不存在或已被淘汰", "请重新执行 network list")
			f.Next = &contract.NextAction{Op: "network", Args: map[string]any{"sub": "list"}}
			return nil, f
		}
		if hasDetails {
			return sendNet(chrome, "metadata", reqID)
		}
		return found, nil
	}

	row, err := findMeta(id)
	if err != nil {
		return nil, err
	}
	if op == "diff" {
		row2, err := findMeta(other)
		if err != nil {
			return nil, err
		}
		out := diffRows(row, row2)
		for k, v := range diagFields(logRes) {
			out[k] = v
		}
		return out, nil
	}

	val, isJSON, berr := fetchBody(chrome, hasDetails, row)
	if berr != nil {
		code := contract.AsFailure(berr).Code
		if op == "detail" && (code == "BODY_UNAVAILABLE" || code == "UNSAFE_BODY" || code == "TOO_LARGE") {
			out := map[string]any{}
			for k, v := range row {
				out[k] = v
			}
			out["bodyUnavailable"] = true
			out["reason"] = code
			for k, v := range diagFields(logRes) {
				out[k] = v
			}
			return out, nil
		}
		return nil, berr
	}

	// Conservative default for detail: 8000 chars (was 65536 -> guaranteed pi truncation!).
	if op == "detail" {
		out := map[string]any{}
		for k, v := range row {
			out[k] = v
		}
		for k, v := range previewBody(val, isJSON, opts, 8000) {
			out[k] = v
		}
		for k, v := range diagFields(logRes) {
			out[k] = v
		}
		return out, nil
	}

	ptr := strVal(opts["path"])
	if !isJSON && (op == "analyze" || ptr != "") {
		return nil, contract.NewFailure("NOT_JSON", "该响应不是 JSON", "用 network body 读取普通文本")
	}
	selected := val
	if ptr != "" {
		selected, err = SelectPointer(val, ptr)
		if err != nil {
			return nil, err
		}
	}
	if op == "analyze" {
		out := analyzeValue(selected, ptr)
		out["id"] = id
		return out, nil
	}
	if outPath := strVal(opts["out"]); outPath != "" {
		if dryRun {
			abs, err := CheckExclusivePath(outPath)
			if err != nil {
				return nil, err
			}
			return map[string]any{"id": id, "path": abs, "json": isJSON, "dispatched": false, "outcome": "preview"}, nil
		}
		saved, err := SaveBody(outPath, selected, isJSON)
		if err != nil {
			return nil, err
		}
		saved["id"] = id
		return saved, nil
	}
	out := previewBody(selected, isJSON, opts, 8000)
	out["id"] = id
	return out, nil
}
