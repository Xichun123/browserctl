package runner

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"syscall"
	"time"

	_ "modernc.org/sqlite"

	"github.com/Xichun123/browserctl/internal/contract"
	"github.com/Xichun123/browserctl/internal/network"
	"github.com/Xichun123/browserctl/internal/store"
)

type bulkPlan struct {
	Items []any      `json:"items"`
	Steps [][]string `json:"steps"`
	Name  string     `json:"name,omitempty"`
	Hash  string     `json:"hash"`
}

type bulkRow struct {
	Index   int            `json:"index"`
	Item    any            `json:"item"`
	Status  string         `json:"status"`
	Result  map[string]any `json:"result,omitempty"`
	Error   map[string]any `json:"error,omitempty"`
	Updated string         `json:"updated,omitempty"`
}

var reTemplate = regexp.MustCompile(`\{\{\s*(json:)?([^}\s]+)\s*\}\}`)
var reNonSafe = regexp.MustCompile(`[^a-zA-Z0-9_.-]`)

func renderTemplate(val string, item any, index int) string {
	return reTemplate.ReplaceAllStringFunc(val, func(match string) string {
		m := reTemplate.FindStringSubmatch(match)
		asJSON := m[1] != ""
		key := m[2]
		var picked any
		if key == "index" {
			picked = index
		} else if key == "value" {
			picked = item
		} else if mItem, ok := item.(map[string]any); ok {
			picked = mItem[key]
		} else if key == "url" {
			picked = item
		}
		if asJSON {
			if picked == nil {
				picked = ""
			}
			b, _ := json.Marshal(picked)
			return string(b)
		}
		if picked == nil {
			return ""
		}
		return fmt.Sprint(picked)
	})
}

func renderSteps(steps [][]string, item any, index int) [][]string {
	out := make([][]string, len(steps))
	for i, st := range steps {
		row := make([]string, len(st))
		for j, s := range st {
			row[j] = renderTemplate(s, item, index)
		}
		out[i] = row
	}
	return out
}

func compileBulkPlan(raw any, input []any) (*bulkPlan, error) {
	var planMap map[string]any
	if arr, ok := raw.([]any); ok {
		planMap = map[string]any{"items": arr}
	} else if m, ok := raw.(map[string]any); ok {
		planMap = m
	} else {
		return nil, contract.UsageField("bulk", "plan", "JSON object or array", "批量计划需要 items 数组，或用 --input 提供数据", nil)
	}
	var steps [][]string
	if rawSteps, ok := planMap["steps"]; ok && rawSteps != nil {
		arr, ok := rawSteps.([]any)
		if !ok || len(arr) == 0 {
			return nil, contract.UsageField("bulk", "steps", "non-empty array of string arrays", "批量计划的 steps 需要字符串数组", nil)
		}
		for _, s := range arr {
			sa, ok := s.([]any)
			if !ok {
				return nil, contract.UsageField("bulk", "steps", "array of string arrays", "批量计划的 steps 需要字符串数组", nil)
			}
			line := make([]string, len(sa))
			for i, v := range sa {
				str, ok := v.(string)
				if !ok {
					return nil, contract.UsageField("bulk", "steps", "string elements only", "批量计划的 steps 需要字符串数组", nil)
				}
				line[i] = str
			}
			steps = append(steps, line)
		}
	} else {
		steps = [][]string{{"open", "{{url}}"}, {"read", "--format", "article"}}
	}
	items := input
	if items == nil {
		arr, ok := planMap["items"].([]any)
		if !ok {
			return nil, contract.UsageField("bulk", "items", "1 to 10000 items or --input", "批量计划需要 items 数组，或用 --input 提供数据", nil)
		}
		items = arr
	}
	if len(items) == 0 || len(items) > 10000 {
		return nil, contract.UsageField("bulk", "items", "1 to 10000 items", "批量数据需要 1 到 10000 条", nil)
	}
	hb, _ := json.Marshal(map[string]any{"items": items, "steps": steps})
	sum := sha256.Sum256(hb)
	name, _ := planMap["name"].(string)
	return &bulkPlan{Items: items, Steps: steps, Name: name, Hash: hex.EncodeToString(sum[:])}, nil
}

func secureCheckpoint(file string) error {
	for _, cand := range []string{file, file + "-wal", file + "-shm"} {
		st, err := os.Lstat(cand)
		if err != nil {
			continue
		}
		sys, ok := st.Sys().(*syscall.Stat_t)
		if !st.Mode().IsRegular() || !ok || int(sys.Uid) != os.Getuid() {
			return contract.NewFailure("UNSAFE_DIRECTORY", "检查点及其 SQLite 旁车文件必须由当前用户拥有", "")
		}
		if (st.Mode().Perm() & 0o077) != 0 {
			_ = os.Chmod(cand, 0o600)
		}
	}
	return nil
}

func openExistingCheckpoint(path string) (*sql.DB, string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, "", err
	}
	if err := secureCheckpoint(abs); err != nil {
		return nil, "", err
	}
	if _, err := os.Stat(abs); err != nil {
		return nil, "", contract.NewFailure("NOT_FOUND", "检查点文件不存在", "确认 --checkpoint 路径")
	}
	db, err := sql.Open("sqlite", fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)", abs))
	if err != nil {
		return nil, "", err
	}
	db.SetMaxOpenConns(1)
	_ = os.Chmod(abs, 0o600)
	return db, abs, nil
}

func openCheckpoint(path string, plan *bulkPlan, resume bool) (*sql.DB, string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, "", err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		return nil, "", err
	}
	if err := secureCheckpoint(abs); err != nil {
		return nil, "", err
	}
	db, err := sql.Open("sqlite", fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)", abs))
	if err != nil {
		return nil, "", err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
		CREATE TABLE IF NOT EXISTS items (id INTEGER PRIMARY KEY, item TEXT NOT NULL, status TEXT NOT NULL, result TEXT, error TEXT, updated TEXT NOT NULL)`)
	if err != nil {
		_ = db.Close()
		return nil, "", err
	}
	_ = secureCheckpoint(abs)

	var existing string
	err = db.QueryRow("SELECT value FROM meta WHERE key='plan'").Scan(&existing)
	if err == nil {
		var saved bulkPlan
		_ = json.Unmarshal([]byte(existing), &saved)
		if saved.Hash != plan.Hash {
			_ = db.Close()
			return nil, "", contract.NewFailure("CHECKPOINT_MISMATCH", "检查点与当前批量计划不一致", "继续时使用原计划，或换用新的 --checkpoint")
		}
		if !resume {
			_ = db.Close()
			return nil, "", contract.NewFailure("CHECKPOINT_EXISTS", "检查点已存在", "用 --resume 继续，或换用新的 --checkpoint")
		}
		return db, abs, nil
	}
	pb, _ := json.Marshal(plan)
	if _, err := db.Exec("INSERT INTO meta(key,value) VALUES('plan',?)", string(pb)); err != nil {
		_ = db.Close()
		return nil, "", err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := db.Begin()
	if err != nil {
		_ = db.Close()
		return nil, "", err
	}
	stmt, err := tx.Prepare("INSERT INTO items(id,item,status,updated) VALUES(?,?,?,?)")
	if err != nil {
		_ = tx.Rollback()
		_ = db.Close()
		return nil, "", err
	}
	for i, it := range plan.Items {
		ib, _ := json.Marshal(it)
		if _, err := stmt.Exec(i, string(ib), "pending", now); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			_ = db.Close()
			return nil, "", err
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		_ = db.Close()
		return nil, "", err
	}
	return db, abs, nil
}

func readStoredPlan(db *sql.DB) (*bulkPlan, error) {
	var raw string
	if err := db.QueryRow("SELECT value FROM meta WHERE key='plan'").Scan(&raw); err != nil {
		return nil, contract.NewFailure("CHECKPOINT_INVALID", "检查点缺少批量计划", "")
	}
	var p bulkPlan
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return nil, contract.NewFailure("CHECKPOINT_INVALID", "检查点计划损坏", "")
	}
	return &p, nil
}

func readCheckpointRows(db *sql.DB) ([]bulkRow, error) {
	rows, err := db.Query("SELECT id,item,status,result,error,updated FROM items ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []bulkRow
	for rows.Next() {
		var r bulkRow
		var itemS, updated string
		var resS, errS sql.NullString
		if err := rows.Scan(&r.Index, &itemS, &r.Status, &resS, &errS, &updated); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(itemS), &r.Item)
		if resS.Valid {
			_ = json.Unmarshal([]byte(resS.String), &r.Result)
		}
		if errS.Valid {
			_ = json.Unmarshal([]byte(errS.String), &r.Error)
		}
		r.Updated = updated
		out = append(out, r)
	}
	return out, rows.Err()
}

func updateCheckpointRow(db *sql.DB, idx int, status string, res, errObj map[string]any) {
	var rNull, eNull sql.NullString
	if res != nil {
		b, _ := json.Marshal(res)
		if len(b) > 500000 {
			b = b[:500000]
		}
		rNull = sql.NullString{String: string(b), Valid: true}
	}
	if errObj != nil {
		b, _ := json.Marshal(errObj)
		if len(b) > 500000 {
			b = b[:500000]
		}
		eNull = sql.NullString{String: string(b), Valid: true}
	}
	_, _ = db.Exec("UPDATE items SET status=?,result=?,error=?,updated=? WHERE id=?",
		status, rNull, eNull, time.Now().UTC().Format(time.RFC3339Nano), idx)
}

func runBulk(req *contract.Request, readStdin func() (string, error)) (map[string]any, error) {
	opts := req.Opts
	resume, _ := opts["resume"].(bool)
	dryRun, _ := opts["dry-run"].(bool)
	cpPath, _ := opts["checkpoint"].(string)
	outPath, _ := opts["out"].(string)
	stream, _ := opts["stream"].(bool)
	if p, _ := opts["progress"].(bool); p {
		stream = true
	}

	var db *sql.DB
	var plan *bulkPlan
	var err error
	if resume && opts["file"] == nil && len(req.Args) == 0 {
		db, _, err = openExistingCheckpoint(cpPath)
		if err != nil {
			return nil, err
		}
		defer db.Close()
		plan, err = readStoredPlan(db)
		if err != nil {
			return nil, err
		}
	} else {
		var raw any
		if fPath, ok := opts["file"].(string); ok {
			b, err := os.ReadFile(fPath)
			if err != nil {
				return nil, contract.NewFailure("NOT_FOUND", "无法读取批量计划文件", "检查 --file 路径")
			}
			if err := json.Unmarshal(b, &raw); err != nil {
				return nil, contract.UsageField("bulk", "--file", "valid JSON plan", "批量计划 JSON 解析失败", nil)
			}
		} else if len(req.Args) > 0 {
			if err := json.Unmarshal([]byte(req.Args[0]), &raw); err != nil {
				return nil, contract.UsageField("bulk", "plan", "valid JSON plan", "批量计划 JSON 解析失败", nil)
			}
		} else if opts["input"] != nil {
			raw = map[string]any{}
		} else {
			s, err := readStdin()
			if err != nil {
				return nil, err
			}
			if err := json.Unmarshal([]byte(s), &raw); err != nil {
				return nil, contract.UsageField("bulk", "stdin", "valid JSON plan", "标准输入批量计划 JSON 解析失败", nil)
			}
		}
		var inputItems []any
		if inPath, ok := opts["input"].(string); ok {
			inputItems, err = network.LoadInputItems(inPath)
			if err != nil {
				return nil, err
			}
		}
		plan, err = compileBulkPlan(raw, inputItems)
		if err != nil {
			return nil, err
		}
		if cpPath != "" && !dryRun {
			db, _, err = openCheckpoint(cpPath, plan, resume)
			if err != nil {
				return nil, err
			}
			defer db.Close()
		}
	}

	jobs := 4
	if j, ok := opts["jobs"].(int); ok && j > 0 {
		jobs = j
	}
	if dryRun {
		out := map[string]any{
			"plan":       plan.Hash,
			"count":      len(plan.Items),
			"jobs":       jobs,
			"steps":      plan.Steps,
			"created":    false,
			"dispatched": false,
			"outcome":    "preview",
		}
		if cpPath != "" {
			abs, _ := filepath.Abs(cpPath)
			out["checkpoint"] = abs
		}
		if outPath != "" {
			abs, err := network.CheckExclusivePath(outPath)
			if err != nil {
				return nil, err
			}
			out["out"] = abs
		}
		return out, nil
	}

	var stored []bulkRow
	if db != nil {
		stored, err = readCheckpointRows(db)
		if err != nil {
			return nil, err
		}
	} else {
		stored = make([]bulkRow, len(plan.Items))
		for i, it := range plan.Items {
			stored[i] = bulkRow{Index: i, Item: it, Status: "pending"}
		}
	}

	var todo []bulkRow
	results := make(map[int]bulkRow, len(stored))
	for _, r := range stored {
		results[r.Index] = r
		if !(resume && (r.Status == "success" || r.Status == "review")) {
			todo = append(todo, r)
		}
	}

	var mu sync.Mutex
	var dbMu sync.Mutex
	var outMu sync.Mutex
	cursor := 0
	workers := min(jobs, max(1, len(todo)))

	wsName, _ := opts["workspace"].(string)
	prefix := "bulk"
	if wsName != "" {
		prefix = reNonSafe.ReplaceAllString(wsName, "-")
	}
	if len(prefix) > 36 {
		prefix = prefix[:36]
	}
	keep, _ := opts["keep"].(bool)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				if cursor >= len(todo) {
					mu.Unlock()
					return
				}
				row := todo[cursor]
				cursor++
				mu.Unlock()

				session := fmt.Sprintf("%s-%s-%d", prefix, plan.Hash[:8], row.Index)
				if len(session) > 64 {
					session = session[:64]
				}
				task := &store.Task{}
				var stepResults []map[string]any
				status := "success"
				var errData map[string]any

				rendered := renderSteps(plan.Steps, row.Item, row.Index)
				renderedJSON, _ := json.Marshal(rendered)
				stepDefaults := map[string]any{"session": session}
				for _, k := range []string{"timeout", "workspace", "profile", "browser"} {
					if opts[k] != nil {
						stepDefaults[k] = opts[k]
					}
				}
				steps, err := contract.CompileBatch(string(renderedJSON), stepDefaults)
				if err == nil && (len(steps) == 0 || steps[0].Name != "open") {
					err = contract.UsageField("bulk", "steps", "first step must be open", "bulk 计划的第一步必须是 open", nil)
				}
				if err == nil {
					for i, st := range steps {
						if cerr := task.Check(); cerr != nil {
							err = cerr
							break
						}
						idx := i
						res, rerr := runOne(st, task, &idx, readStdin)
						if rerr != nil {
							err = rerr
							break
						}
						entry := map[string]any{"command": st.Name}
						for k, v := range res {
							entry[k] = v
						}
						stepResults = append(stepResults, entry)
					}
					if err == nil && !keep && task.Target != nil {
						closeReq, _ := contract.Parse([]string{"close", "--discard"}, map[string]any{"session": session, "timeout": opts["timeout"]}, "")
						idx := len(steps)
						_, err = runOne(closeReq, task, &idx, readStdin)
					}
				}
				if err != nil {
					f := contract.AsFailure(err)
					if f.Details["outcome"] == "unknown" || f.Code == "NEEDS_HUMAN" || f.Code == "TASK_PAUSED" {
						status = "review"
					} else {
						status = "failed"
					}
					errData = f.ToMap()
					if status == "failed" && task.Target != nil {
						closeReq, _ := contract.Parse([]string{"close", "--discard"}, map[string]any{"session": session, "timeout": opts["timeout"]}, "")
						idx := len(stepResults)
						_, _ = runOne(closeReq, task, &idx, readStdin)
					}
				}
				task.Release()

				rowRes := bulkRow{Index: row.Index, Item: row.Item, Status: status}
				if len(stepResults) > 0 {
					rowRes.Result = map[string]any{"steps": stepResults}
				}
				if errData != nil {
					rowRes.Error = errData
				}
				mu.Lock()
				results[row.Index] = rowRes
				mu.Unlock()
				if db != nil {
					dbMu.Lock()
					updateCheckpointRow(db, row.Index, status, rowRes.Result, rowRes.Error)
					dbMu.Unlock()
				}
				if stream {
					// Emit clean NDJSON progress lines on stdout (NEVER pollute stderr when caller merges streams!).
					ev, _ := json.Marshal(map[string]any{
						"event":  "progress",
						"index":  row.Index,
						"total":  len(plan.Items),
						"status": status,
					})
					outMu.Lock()
					_, _ = os.Stdout.Write(append(ev, '\n'))
					outMu.Unlock()
				}
			}
		}()
	}
	wg.Wait()

	keys := make([]int, 0, len(results))
	for k := range results {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	outRows := make([]bulkRow, 0, len(keys))
	counts := map[string]int{}
	for _, k := range keys {
		r := results[k]
		outRows = append(outRows, r)
		counts[r.Status]++
	}

	resp := map[string]any{
		"plan":   plan.Hash,
		"total":  len(outRows),
		"counts": counts,
	}
	if outPath != "" {
		// Convert to []any for WriteDataFile
		rawArr := make([]any, len(outRows))
		for i, r := range outRows {
			b, _ := json.Marshal(r)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			rawArr[i] = m
		}
		fileInfo, err := network.WriteDataFile(outPath, rawArr, req.Pretty)
		if err != nil {
			return nil, err
		}
		resp["output"] = fileInfo
		var attn []map[string]any
		for _, r := range outRows {
			if r.Status != "success" {
				item := map[string]any{"index": r.Index, "status": r.Status}
				if c, ok := r.Error["code"].(string); ok {
					item["code"] = c
				}
				attn = append(attn, item)
			}
		}
		if len(attn) > 0 {
			resp["attention"] = attn
		}
	} else {
		resp["results"] = outRows
	}
	return resp, nil
}
