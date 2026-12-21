package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	_ "modernc.org/sqlite"

	"github.com/Xichun123/browserctl/internal/contract"
	"github.com/Xichun123/browserctl/internal/setup"
)

type Target struct {
	Browser string `json:"browser"`
	Profile string `json:"profile"`
	Tab     string `json:"tab"`
	Warning string `json:"warning,omitempty"`
}

func ScopeHash() string {
	ns := ""
	if !setup.IsIsolated() {
		ns = os.Getenv("BROWSERCTL_HOME")
		if ns == "" {
			ns = os.Getenv("XDG_STATE_HOME")
		}
	}
	key := "default"
	if ns != "" {
		if abs, err := filepath.Abs(ns); err == nil {
			key = abs
		} else {
			key = ns
		}
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func errMissing() *contract.Failure {
	f := contract.NewFailure("NO_SESSION", "没有这个任务", "用 open 新建任务，或用 use 绑定已有标签")
	f.Next = &contract.NextAction{Op: "sessions"}
	return f
}

func errConflict() *contract.Failure {
	f := contract.NewFailure("TAB_OWNED", "该标签已由其他任务接管", "请使用独立标签，或让原任务完成后用 forget 归还")
	f.Next = &contract.NextAction{Op: "sessions"}
	return f
}

func errBusy() *contract.Failure {
	f := contract.NewFailure("TAB_BUSY", "该标签有命令正在执行", "同一 --session 或标签须串行执行命令（勿并发调用）；等待前一条结束后用 sessions 核对状态再继续")
	f.Next = &contract.NextAction{Op: "sessions"}
	return f
}

func OpenDB(optional bool) (*sql.DB, error) {
	dir := setup.RuntimeDir()
	if err := setup.CheckPrivateDir(dir); err != nil {
		if os.IsNotExist(err) {
			if optional {
				return nil, nil
			}
			return nil, contract.NewFailure("BRIDGE_UNAVAILABLE", "未找到本机连接目录", "browserctl doctor")
		}
		return nil, err
	}
	dbPath := filepath.Join(dir, "tasks.sqlite")
	info, err := os.Lstat(dbPath)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, err
		}
		if optional {
			return nil, nil
		}
	} else {
		st, ok := info.Sys().(*syscall.Stat_t)
		if !info.Mode().IsRegular() || !ok || int(st.Uid) != os.Getuid() {
			return nil, contract.NewFailure("UNSAFE_DIRECTORY", "任务库路径不安全", "检查目录和文件归属")
		}
	}

	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(3000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)", dbPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if info == nil {
		// Force file creation then lock permissions to 0600.
		if _, err := db.Exec("PRAGMA user_version"); err != nil {
			_ = db.Close()
			return nil, err
		}
		_ = os.Chmod(dbPath, 0o600)
	}
	if err := ensureSchema(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	for _, side := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		if st, err := os.Lstat(side); err == nil && (st.Mode().Perm()&0o077) != 0 {
			_ = os.Chmod(side, 0o600)
		}
	}
	return db, nil
}

func ensureSchema(db *sql.DB) error {
	var ver int
	if err := db.QueryRow("PRAGMA user_version").Scan(&ver); err != nil {
		return err
	}
	if ver >= 2 {
		return nil
	}
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS tabs (
			id INTEGER PRIMARY KEY, browser TEXT, profile TEXT, tab TEXT,
			scope TEXT, session TEXT, opened INTEGER NOT NULL DEFAULT 0,
			pid INTEGER, reason TEXT, command TEXT, step INTEGER, interrupted INTEGER NOT NULL DEFAULT 0,
			last_url TEXT, last_title TEXT, workspace TEXT,
			UNIQUE(browser, profile, tab), UNIQUE(scope, session)
		);
		CREATE TABLE IF NOT EXISTS operations (
			scope TEXT NOT NULL, operation_id TEXT NOT NULL, args_hash TEXT NOT NULL,
			command TEXT NOT NULL, session TEXT, phase TEXT NOT NULL,
			outcome TEXT, dispatched INTEGER, browser TEXT, profile TEXT, tab TEXT,
			error_code TEXT, error_message TEXT, created TEXT NOT NULL, updated TEXT NOT NULL,
			PRIMARY KEY(scope, operation_id)
		);
		CREATE TABLE IF NOT EXISTS page_state (
			key TEXT PRIMARY KEY, hash TEXT NOT NULL, text TEXT NOT NULL,
			controls TEXT NOT NULL, elements TEXT NOT NULL, updated TEXT NOT NULL
		);
	`)
	if err != nil {
		return err
	}
	for _, col := range []string{"last_url", "last_title", "workspace"} {
		_, _ = db.Exec("ALTER TABLE tabs ADD COLUMN " + col + " TEXT")
	}
	_, err = db.Exec("PRAGMA user_version = 2")
	return err
}

func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err != syscall.ESRCH
}

func withImmediateTx(db *sql.DB, fn func() error) error {
	if _, err := db.Exec("BEGIN IMMEDIATE"); err != nil {
		return err
	}
	if err := fn(); err != nil {
		_, _ = db.Exec("ROLLBACK")
		return err
	}
	_, err := db.Exec("COMMIT")
	return err
}

type tabRow struct {
	ID          int64
	Browser     sql.NullString
	Profile     sql.NullString
	Tab         sql.NullString
	Scope       sql.NullString
	Session     sql.NullString
	Opened      int
	PID         sql.NullInt64
	Reason      sql.NullString
	Command     sql.NullString
	Step        sql.NullInt64
	Interrupted int
	LastURL     sql.NullString
	LastTitle   sql.NullString
	Workspace   sql.NullString
}

func scanTab(row *sql.Row) (*tabRow, error) {
	var r tabRow
	err := row.Scan(&r.ID, &r.Browser, &r.Profile, &r.Tab, &r.Scope, &r.Session, &r.Opened, &r.PID, &r.Reason, &r.Command, &r.Step, &r.Interrupted, &r.LastURL, &r.LastTitle, &r.Workspace)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func scanTabRows(rows *sql.Rows) ([]*tabRow, error) {
	var out []*tabRow
	for rows.Next() {
		var r tabRow
		if err := rows.Scan(&r.ID, &r.Browser, &r.Profile, &r.Tab, &r.Scope, &r.Session, &r.Opened, &r.PID, &r.Reason, &r.Command, &r.Step, &r.Interrupted, &r.LastURL, &r.LastTitle, &r.Workspace); err != nil {
			return nil, err
		}
		out = append(out, &r)
	}
	return out, rows.Err()
}

const selectTabCols = `SELECT id,browser,profile,tab,scope,session,opened,pid,reason,command,step,interrupted,last_url,last_title,workspace FROM tabs`

func recoverRow(db *sql.DB, row *tabRow) (*tabRow, error) {
	if row == nil || !row.PID.Valid || pidAlive(int(row.PID.Int64)) {
		return row, nil
	}
	if !row.Tab.Valid || row.Tab.String == "" {
		_, err := db.Exec("DELETE FROM tabs WHERE id=?", row.ID)
		return nil, err
	}
	row.PID = sql.NullInt64{}
	if row.Command.Valid && row.Command.String != "" && !row.Reason.Valid {
		row.Reason = sql.NullString{String: "unknown", Valid: true}
	}
	_, err := db.Exec("UPDATE tabs SET pid=NULL,reason=? WHERE id=?", row.Reason, row.ID)
	return row, err
}

func findNamed(db *sql.DB, scope, name string) (*tabRow, error) {
	row, err := scanTab(db.QueryRow(selectTabCols+" WHERE scope=? AND session=?", scope, name))
	if err != nil {
		return nil, err
	}
	return recoverRow(db, row)
}

func rowState(r *tabRow) map[string]any {
	st := "ready"
	if r.Reason.Valid && r.Reason.String != "" {
		st = r.Reason.String
	} else if r.PID.Valid {
		st = "busy"
	}
	origin := "borrowed"
	if r.Opened != 0 {
		origin = "opened"
	}
	out := map[string]any{"state": st, "origin": origin}
	if r.Command.Valid && r.Command.String != "" {
		out["command"] = r.Command.String
	}
	if r.Step.Valid {
		out["index"] = int(r.Step.Int64)
	}
	return out
}

type SessionInfo struct {
	Session   string `json:"session"`
	Browser   string `json:"browser,omitempty"`
	Profile   string `json:"profile,omitempty"`
	Tab       string `json:"tab,omitempty"`
	State     string `json:"state"`
	Origin    string `json:"origin"`
	Command   string `json:"command,omitempty"`
	Index     *int   `json:"index,omitempty"`
	LastURL   string `json:"lastUrl,omitempty"`
	LastTitle string `json:"lastTitle,omitempty"`
	Workspace string `json:"workspace,omitempty"`
}

func ListSessions() ([]SessionInfo, error) {
	db, err := OpenDB(true)
	if err != nil || db == nil {
		return []SessionInfo{}, err
	}
	defer db.Close()
	scope := ScopeHash()
	var list []SessionInfo
	err = withImmediateTx(db, func() error {
		rows, err := db.Query(selectTabCols+" WHERE scope=? AND session IS NOT NULL ORDER BY session", scope)
		if err != nil {
			return err
		}
		defer rows.Close()
		all, err := scanTabRows(rows)
		if err != nil {
			return err
		}
		for _, r := range all {
			r, err = recoverRow(db, r)
			if err != nil {
				return err
			}
			if r == nil {
				continue
			}
			st := rowState(r)
			si := SessionInfo{
				Session:   r.Session.String,
				Browser:   r.Browser.String,
				Profile:   r.Profile.String,
				Tab:       r.Tab.String,
				State:     st["state"].(string),
				Origin:    st["origin"].(string),
				LastURL:   r.LastURL.String,
				LastTitle: r.LastTitle.String,
				Workspace: r.Workspace.String,
			}
			if c, ok := st["command"].(string); ok {
				si.Command = c
			}
			if idx, ok := st["index"].(int); ok {
				v := idx
				si.Index = &v
			}
			list = append(list, si)
		}
		return nil
	})
	if list == nil {
		list = []SessionInfo{}
	}
	return list, err
}

func BindSession(name string, target Target, opened bool, workspace string) error {
	db, err := OpenDB(false)
	if err != nil {
		return err
	}
	defer db.Close()
	scope := ScopeHash()
	return withImmediateTx(db, func() error {
		ex, err := findNamed(db, scope, name)
		if err != nil {
			return err
		}
		if ex != nil {
			return contract.NewFailure("SESSION_EXISTS", "任务名已被占用", "改用其他任务名或先核对 sessions")
		}
		row, err := scanTab(db.QueryRow(selectTabCols+" WHERE browser=? AND profile=? AND tab=?", target.Browser, target.Profile, target.Tab))
		if err != nil {
			return err
		}
		row, err = recoverRow(db, row)
		if err != nil {
			return err
		}
		if row != nil && row.Session.Valid && row.Session.String != "" {
			return errConflict()
		}
		opInt := 0
		if opened {
			opInt = 1
		}
		var ws sql.NullString
		if workspace != "" {
			ws = sql.NullString{String: workspace, Valid: true}
		}
		if row == nil {
			_, err = db.Exec(`INSERT INTO tabs (browser,profile,tab,scope,session,opened,workspace) VALUES (?,?,?,?,?,?,?)`,
				target.Browser, target.Profile, target.Tab, scope, name, opInt, ws)
			return err
		}
		_, err = db.Exec(`UPDATE tabs SET scope=?,session=?,pid=NULL,reason=NULL,command=NULL,step=NULL,opened=?,workspace=? WHERE id=?`,
			scope, name, opInt, ws, row.ID)
		return err
	})
}

func ForgetSession(name string, keepOpen bool) (*SessionInfo, error) {
	db, err := OpenDB(true)
	if err != nil {
		return nil, err
	}
	if db == nil {
		return nil, errMissing()
	}
	defer db.Close()
	scope := ScopeHash()
	var forgotten *SessionInfo
	err = withImmediateTx(db, func() error {
		row, err := findNamed(db, scope, name)
		if err != nil {
			return err
		}
		if row == nil {
			return errMissing()
		}
		if row.PID.Valid {
			return errBusy()
		}
		if row.Opened != 0 && !keepOpen {
			details := map[string]any{"dispatched": false, "origin": "opened", "session": name}
			if row.Tab.Valid && row.Tab.String != "" {
				details["tab"] = row.Tab.String
			}
			f := contract.NewFailure(
				"OPENED_TAB",
				"该标签由任务新建，forget 会留下未关闭的孤儿标签",
				"用 browserctl close --session "+name+" 关闭临时标签；仅在用户明确要求保留该页时用 forget --keep-open",
				details,
			)
			f.Next = &contract.NextAction{Op: "close", Args: map[string]any{"session": name}}
			return f
		}
		st := rowState(row)
		forgotten = &SessionInfo{
			Session:   name,
			Browser:   row.Browser.String,
			Profile:   row.Profile.String,
			Tab:       row.Tab.String,
			State:     st["state"].(string),
			Origin:    st["origin"].(string),
			LastURL:   row.LastURL.String,
			LastTitle: row.LastTitle.String,
			Workspace: row.Workspace.String,
		}
		if row.Reason.Valid && row.Reason.String != "" {
			_, err = db.Exec("UPDATE tabs SET scope=NULL,session=NULL,opened=0 WHERE id=?", row.ID)
			return err
		}
		_, err = db.Exec("DELETE FROM tabs WHERE id=?", row.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return forgotten, nil
}

func RemoveSession(name string) error {
	db, err := OpenDB(true)
	if err != nil {
		return err
	}
	if db == nil {
		return errMissing()
	}
	defer db.Close()
	scope := ScopeHash()
	return withImmediateTx(db, func() error {
		row, err := findNamed(db, scope, name)
		if err != nil {
			return err
		}
		if row == nil {
			return errMissing()
		}
		if row.PID.Valid {
			return errBusy()
		}
		_, err = db.Exec("DELETE FROM tabs WHERE id=?", row.ID)
		return err
	})
}

func RecoverSession(name string, target Target) error {
	db, err := OpenDB(false)
	if err != nil {
		return err
	}
	defer db.Close()
	scope := ScopeHash()
	return withImmediateTx(db, func() error {
		row, err := findNamed(db, scope, name)
		if err != nil {
			return err
		}
		if row == nil {
			return errMissing()
		}
		if row.PID.Valid {
			return errBusy()
		}
		var occ sql.NullString
		err = db.QueryRow("SELECT session FROM tabs WHERE browser=? AND profile=? AND tab=? AND id<>?", target.Browser, target.Profile, target.Tab, row.ID).Scan(&occ)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if occ.Valid && occ.String != "" {
			return errConflict()
		}
		_, err = db.Exec("UPDATE tabs SET browser=?,profile=?,tab=?,reason=NULL,command=NULL,step=NULL,interrupted=0 WHERE id=?",
			target.Browser, target.Profile, target.Tab, row.ID)
		return err
	})
}

// Operation receipts (idempotency & crash recovery)

type OperationRecord struct {
	OperationID string         `json:"operationId"`
	Command     string         `json:"command"`
	Phase       string         `json:"phase"`
	Outcome     string         `json:"outcome,omitempty"`
	Dispatched  *bool          `json:"dispatched,omitempty"`
	Session     string         `json:"session,omitempty"`
	Browser     string         `json:"browser,omitempty"`
	Profile     string         `json:"profile,omitempty"`
	Tab         string         `json:"tab,omitempty"`
	Error       map[string]any `json:"error,omitempty"`
	Created     string         `json:"created"`
	Updated     string         `json:"updated"`
}

func operationHash(cmd string, args []string, opts map[string]any) string {
	clean := make(map[string]any, len(opts))
	for k, v := range opts {
		if k == "operation-id" || k == "pretty" || k == "max-bytes" || k == "raw" {
			continue
		}
		clean[k] = v
	}
	b, _ := json.Marshal(map[string]any{"name": cmd, "args": args, "opts": clean})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func scanOp(scan func(dest ...any) error) (*OperationRecord, string, error) {
	var op OperationRecord
	var hash string
	var outcome, sess, browser, profile, tab, errCode, errMsg sql.NullString
	var dispatched sql.NullInt64
	if err := scan(&op.OperationID, &hash, &op.Command, &sess, &op.Phase, &outcome, &dispatched, &browser, &profile, &tab, &errCode, &errMsg, &op.Created, &op.Updated); err != nil {
		return nil, "", err
	}
	op.Outcome = outcome.String
	op.Session = sess.String
	op.Browser = browser.String
	op.Profile = profile.String
	op.Tab = tab.String
	if dispatched.Valid {
		v := dispatched.Int64 != 0
		op.Dispatched = &v
	}
	if errCode.Valid && errCode.String != "" {
		op.Error = map[string]any{"code": errCode.String, "message": errMsg.String}
	}
	return &op, hash, nil
}

const selectOpCols = `SELECT operation_id,args_hash,command,session,phase,outcome,dispatched,browser,profile,tab,error_code,error_message,created,updated FROM operations`

func BeginOperation(operationID, cmd string, args []string, opts map[string]any) error {
	db, err := OpenDB(false)
	if err != nil {
		return err
	}
	defer db.Close()
	scope := ScopeHash()
	hash := operationHash(cmd, args, opts)
	sess, _ := opts["session"].(string)
	return withImmediateTx(db, func() error {
		row := db.QueryRow(selectOpCols+" WHERE scope=? AND operation_id=?", scope, operationID)
		existing, exHash, err := scanOp(row.Scan)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if existing != nil {
			nxt := &contract.NextAction{Op: "operations", Args: map[string]any{"sub": "status", "id": operationID}}
			if exHash != hash {
				f := contract.NewFailure("OPERATION_ID_CONFLICT", "操作 ID 已绑定其他参数", "换用新的 --operation-id，或先查询原操作状态",
					map[string]any{"operationId": operationID, "operation": existing, "dispatched": false})
				f.Next = nxt
				return f
			}
			f := contract.NewFailure("OPERATION_EXISTS", "操作 ID 已经执行或正在执行", "先查询原操作状态，不要重复发送",
				map[string]any{"operationId": operationID, "operation": existing, "dispatched": false})
			f.Next = nxt
			return f
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		var sNull sql.NullString
		if sess != "" {
			sNull = sql.NullString{String: sess, Valid: true}
		}
		_, err = db.Exec(`INSERT INTO operations(scope,operation_id,args_hash,command,session,phase,created,updated) VALUES(?,?,?,?,?,?,?,?)`,
			scope, operationID, hash, cmd, sNull, "prepared", now, now)
		return err
	})
}

type OpPatch struct {
	Phase      string
	Outcome    string
	Dispatched *bool
	Browser    string
	Profile    string
	Tab        string
	ErrCode    string
	ErrMessage string
}

func UpdateOperation(operationID string, p OpPatch) {
	if operationID == "" {
		return
	}
	db, err := OpenDB(true)
	if err != nil || db == nil {
		return
	}
	defer db.Close()
	scope := ScopeHash()
	_ = withImmediateTx(db, func() error {
		var sets []string
		var vals []any
		add := func(col string, v any) {
			sets = append(sets, col+"=?")
			vals = append(vals, v)
		}
		if p.Phase != "" {
			add("phase", p.Phase)
		}
		if p.Outcome != "" {
			add("outcome", p.Outcome)
		}
		if p.Dispatched != nil {
			d := 0
			if *p.Dispatched {
				d = 1
			}
			add("dispatched", d)
		}
		if p.Browser != "" {
			add("browser", p.Browser)
		}
		if p.Profile != "" {
			add("profile", p.Profile)
		}
		if p.Tab != "" {
			add("tab", p.Tab)
		}
		if p.ErrCode != "" {
			add("error_code", p.ErrCode)
			add("error_message", p.ErrMessage)
		}
		if len(sets) == 0 {
			return nil
		}
		add("updated", time.Now().UTC().Format(time.RFC3339Nano))
		vals = append(vals, scope, operationID)
		q := "UPDATE operations SET "
		for i, s := range sets {
			if i > 0 {
				q += ", "
			}
			q += s
		}
		q += " WHERE scope=? AND operation_id=?"
		_, err := db.Exec(q, vals...)
		return err
	})
}

func GetOperationStatus(operationID string) (*OperationRecord, error) {
	db, err := OpenDB(true)
	if err != nil {
		return nil, err
	}
	if db == nil {
		f := contract.NewFailure("OPERATION_NOT_FOUND", "没有这个操作回执", "用 operations list 查看现有操作", map[string]any{"operationId": operationID})
		f.Next = &contract.NextAction{Op: "operations", Args: map[string]any{"sub": "list"}}
		return nil, f
	}
	defer db.Close()
	row := db.QueryRow(selectOpCols+" WHERE scope=? AND operation_id=?", ScopeHash(), operationID)
	op, _, err := scanOp(row.Scan)
	if err == sql.ErrNoRows {
		f := contract.NewFailure("OPERATION_NOT_FOUND", "没有这个操作回执", "用 operations list 查看现有操作", map[string]any{"operationId": operationID})
		f.Next = &contract.NextAction{Op: "operations", Args: map[string]any{"sub": "list"}}
		return nil, f
	}
	return op, err
}

func ListOperations(session string, limit int) ([]OperationRecord, error) {
	if limit <= 0 {
		limit = 100
	}
	db, err := OpenDB(true)
	if err != nil || db == nil {
		return []OperationRecord{}, err
	}
	defer db.Close()
	scope := ScopeHash()
	var rows *sql.Rows
	if session != "" {
		rows, err = db.Query(selectOpCols+" WHERE scope=? AND session=? ORDER BY updated DESC LIMIT ?", scope, session, limit)
	} else {
		rows, err = db.Query(selectOpCols+" WHERE scope=? ORDER BY updated DESC LIMIT ?", scope, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OperationRecord{}
	for rows.Next() {
		op, _, err := scanOp(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *op)
	}
	return out, rows.Err()
}

// PageChange tracks snapshot --changes hash across CLI invocations.
func PageChange(key, url, title, text, controls string, elements any) map[string]any {
	eb, _ := json.Marshal(elements)
	payload, _ := json.Marshal(map[string]any{"url": url, "title": title, "text": text, "controls": controls, "elements": string(eb)})
	sum := sha256.Sum256(payload)
	hash := hex.EncodeToString(sum[:])

	db, err := OpenDB(false)
	if err != nil {
		return map[string]any{"baseline": true, "changed": true, "hash": hash[:12]}
	}
	defer db.Close()

	var prevHash, prevText, prevControls, prevElems string
	err = db.QueryRow("SELECT hash,text,controls,elements FROM page_state WHERE key=?", key).Scan(&prevHash, &prevText, &prevControls, &prevElems)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, _ = db.Exec(`INSERT INTO page_state(key,hash,text,controls,elements,updated) VALUES(?,?,?,?,?,?)
		ON CONFLICT(key) DO UPDATE SET hash=excluded.hash,text=excluded.text,controls=excluded.controls,elements=excluded.elements,updated=excluded.updated`,
		key, hash, text, controls, string(eb), now)
	if err == sql.ErrNoRows {
		return map[string]any{"baseline": true, "changed": true, "hash": hash[:12]}
	}
	return map[string]any{
		"baseline":        false,
		"changed":         prevHash != hash,
		"hash":            hash[:12],
		"textChanged":     prevText != text,
		"controlsChanged": prevControls != controls,
		"elementsChanged": prevElems != string(eb),
	}
}

// WatchOwner checks cross-process pause/ownership from the debug-host.
type OwnerWatcher struct {
	db     *sql.DB
	target Target
	pid    int
}

func NewOwnerWatcher(target Target, pid int) (*OwnerWatcher, error) {
	db, err := OpenDB(false)
	if err != nil {
		return nil, err
	}
	return &OwnerWatcher{db: db, target: target, pid: pid}, nil
}

func (w *OwnerWatcher) Check() error {
	var interrupted int
	err := w.db.QueryRow("SELECT interrupted FROM tabs WHERE browser=? AND profile=? AND tab=? AND pid=?",
		w.target.Browser, w.target.Profile, w.target.Tab, w.pid).Scan(&interrupted)
	if err == sql.ErrNoRows || interrupted != 0 || !pidAlive(w.pid) {
		return contract.NewFailure("TASK_PAUSED", "标签已暂停或调用进程已退出", "先检查原标签，确认后执行 resume")
	}
	return err
}

func (w *OwnerWatcher) Close() {
	if w.db != nil {
		_ = w.db.Close()
	}
}

// Task holds an exclusive process claim on one tab across a CLI call or batch.
type Task struct {
	db       *sql.DB
	id       int64
	pending  int64
	Stopping bool
	Target   *Target
}

func (t *Task) Acquire(cmd, session, workspace string, explicitBrowser string, resolveTarget func() (Target, error)) (*Target, error) {
	opening := cmd == "open"
	binding := opening || cmd == "use"
	db, err := OpenDB(false)
	if err != nil {
		f := contract.AsFailure(err)
		if opening && !setup.IsIsolated() && explicitBrowser == "" && os.Getenv("BROWSERCTL_AUTO_START") != "0" && f.Code == "BRIDGE_UNAVAILABLE" && setup.IsInstalled() {
			if err2 := setup.PrivateDir(setup.RuntimeDir()); err2 == nil {
				db, err = OpenDB(false)
			}
		}
		if err != nil {
			return nil, err
		}
	}
	t.db = db
	scope := ScopeHash()
	pid := os.Getpid()

	if opening && session != "" {
		err := withImmediateTx(db, func() error {
			ex, err := findNamed(db, scope, session)
			if err != nil {
				return err
			}
			if ex != nil {
				origin := "borrowed"
				if ex.Opened != 0 {
					origin = "opened"
				}
				details := map[string]any{"dispatched": false, "session": session, "origin": origin}
				if ex.Tab.Valid && ex.Tab.String != "" {
					details["tab"] = ex.Tab.String
				}
				if ex.LastURL.Valid && ex.LastURL.String != "" {
					details["lastUrl"] = ex.LastURL.String
				}
				f := contract.NewFailure(
					"SESSION_EXISTS",
					"任务名已被占用",
					"该会话已有绑定标签，连续浏览请用 browserctl go <url> --session "+session+" 复用原标签；仅需并行对照多页时才换新任务名",
					details,
				)
				f.Next = &contract.NextAction{Op: "go", Args: map[string]any{"session": session}}
				return f
			}
			res, err := db.Exec("INSERT INTO tabs (scope,session,pid) VALUES (?,?,?)", scope, session, pid)
			if err != nil {
				return err
			}
			t.pending, _ = res.LastInsertId()
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	var resolved *Target
	if binding || session == "" {
		tgt, err := resolveTarget()
		if err != nil {
			return nil, err
		}
		resolved = &tgt
	}

	var claimed *tabRow
	err = withImmediateTx(db, func() error {
		if t.pending != 0 {
			_, _ = db.Exec("DELETE FROM tabs WHERE id=?", t.pending)
			t.pending = 0
		}
		if cmd == "use" {
			ex, err := findNamed(db, scope, session)
			if err != nil {
				return err
			}
			if ex != nil {
				return contract.NewFailure("SESSION_EXISTS", "任务名已被占用", "先用 sessions 核对已绑定的标签")
			}
		}
		var row *tabRow
		if resolved != nil {
			r, err := scanTab(db.QueryRow(selectTabCols+" WHERE browser=? AND profile=? AND tab=?", resolved.Browser, resolved.Profile, resolved.Tab))
			if err != nil {
				return err
			}
			r, err = recoverRow(db, r)
			if err != nil {
				return err
			}
			if r != nil && r.Session.Valid && r.Session.String != "" {
				return errConflict()
			}
			if r == nil {
				opInt := 0
				if opening {
					opInt = 1
				}
				res, err := db.Exec("INSERT INTO tabs (browser,profile,tab,opened) VALUES (?,?,?,?)", resolved.Browser, resolved.Profile, resolved.Tab, opInt)
				if err != nil {
					return err
				}
				newID, _ := res.LastInsertId()
				r, err = scanTab(db.QueryRow(selectTabCols+" WHERE id=?", newID))
				if err != nil {
					return err
				}
			}
			row = r
		} else {
			r, err := findNamed(db, scope, session)
			if err != nil {
				return err
			}
			row = r
		}
		if row == nil {
			return errMissing()
		}
		if row.PID.Valid {
			if cmd != "pause" || !row.Tab.Valid || row.Tab.String == "" {
				return errBusy()
			}
			_, err := db.Exec("UPDATE tabs SET reason=coalesce(reason,'paused'),interrupted=1 WHERE id=?", row.ID)
			if err != nil {
				return err
			}
			t.Stopping = true
			claimed = row
			return nil
		}
		opened := row.Opened
		if cmd == "use" {
			opened = 0
		}
		var sNull, wsNull sql.NullString
		if session != "" {
			sNull = sql.NullString{String: session, Valid: true}
		}
		if workspace != "" {
			wsNull = sql.NullString{String: workspace, Valid: true}
		}
		_, err := db.Exec("UPDATE tabs SET scope=?,session=?,pid=?,interrupted=0,opened=?,workspace=coalesce(?,workspace) WHERE id=?",
			scope, sNull, pid, opened, wsNull, row.ID)
		if err != nil {
			return err
		}
		claimed, err = scanTab(db.QueryRow(selectTabCols+" WHERE id=?", row.ID))
		return err
	})
	if err != nil {
		return nil, err
	}
	if !t.Stopping {
		t.id = claimed.ID
	}
	tgt := &Target{
		Browser: claimed.Browser.String,
		Profile: claimed.Profile.String,
		Tab:     claimed.Tab.String,
	}
	if resolved != nil {
		tgt.Warning = resolved.Warning
	}
	t.Target = tgt
	return tgt, nil
}

func (t *Task) Check() error {
	if t.id == 0 || t.db == nil {
		return nil
	}
	var interrupted int
	err := t.db.QueryRow("SELECT interrupted FROM tabs WHERE id=? AND pid=?", t.id, os.Getpid()).Scan(&interrupted)
	if err == sql.ErrNoRows {
		return errConflict()
	}
	if err != nil {
		return err
	}
	if interrupted != 0 {
		return contract.NewFailure("TASK_PAUSED", "任务已暂停，后续指令已停止", "先检查原标签，确认后执行 resume")
	}
	return nil
}

func (t *Task) Begin(cmd, effect string, subArg string, allowBorrowed, discard, hasOut bool, stepIdx *int) (map[string]any, error) {
	var prior map[string]any
	err := withImmediateTx(t.db, func() error {
		row, err := scanTab(t.db.QueryRow(selectTabCols+" WHERE id=? AND pid=?", t.id, os.Getpid()))
		if err != nil {
			return err
		}
		if row == nil {
			return errConflict()
		}
		passiveNetwork := cmd == "network" && !hasOut &&
			(subArg == "list" || subArg == "detail" || subArg == "body" || subArg == "analyze" || subArg == "diff" || subArg == "messages")
		inspection := row.Reason.Valid && row.Reason.String == "unknown" &&
			(passiveNetwork || cmd == "snapshot" || cmd == "read" || cmd == "history" || cmd == "screenshot" || cmd == "wait" ||
				(cmd == "dialog" && subArg == "status"))
		allowedWhilePaused := cmd == "pause" || cmd == "resume" || cmd == "switch" || cmd == "detach" || cmd == "use" || cmd == "dialog" || (cmd == "close" && discard)
		if row.Reason.Valid && row.Reason.String != "" && !inspection && !allowedWhilePaused {
			human := row.Reason.String == "human"
			code := "TASK_PAUSED"
			hint := "先核对原任务结果，确认后用 resume 恢复，切勿重放提交"
			if human {
				code = "NEEDS_HUMAN"
				hint = "请本人完成验证，再明确执行 resume"
			}
			f := contract.NewFailure(code, "该标签已暂停，未执行新操作", hint, map[string]any{
				"checkpoint": rowState(row),
				"dispatched": false,
			})
			if row.Session.Valid {
				f.Next = &contract.NextAction{Op: "resume", Args: map[string]any{"session": row.Session.String}}
			}
			return f
		}
		if cmd == "close" && row.Opened == 0 && !allowBorrowed {
			f := contract.NewFailure("BORROWED_TAB", "该标签由用户借出，默认保留", "用 forget 归还。仅在用户明确要求关闭时用 close --allow-borrowed", map[string]any{"dispatched": false})
			if row.Session.Valid {
				f.Next = &contract.NextAction{Op: "forget", Args: map[string]any{"session": row.Session.String}}
			}
			return f
		}
		if (!row.Reason.Valid || row.Reason.String == "") && effect != "read" && effect != "file" && effect != "local" {
			var idx sql.NullInt64
			if stepIdx != nil {
				idx = sql.NullInt64{Int64: int64(*stepIdx), Valid: true}
			}
			if _, err := t.db.Exec("UPDATE tabs SET command=?,step=? WHERE id=?", cmd, idx, t.id); err != nil {
				return err
			}
		}
		copyRow := *row
		copyRow.PID = sql.NullInt64{}
		prior = rowState(&copyRow)
		return nil
	})
	return prior, err
}

func (t *Task) Stop(reason, cmd string, stepIdx *int) map[string]any {
	if t.id == 0 || t.db == nil {
		return nil
	}
	var idx sql.NullInt64
	if stepIdx != nil {
		idx = sql.NullInt64{Int64: int64(*stepIdx), Valid: true}
	}
	_, _ = t.db.Exec(`UPDATE tabs SET reason=?,command=coalesce(command,?),step=coalesce(step,?) WHERE id=? AND (reason IS NULL OR reason='paused' OR ?='human')`,
		reason, cmd, idx, t.id, reason)
	row, err := scanTab(t.db.QueryRow(selectTabCols+" WHERE id=?", t.id))
	if err != nil || row == nil {
		return nil
	}
	return rowState(row)
}

func (t *Task) Remember(url, title string) {
	if t.id == 0 || t.db == nil || (url == "" && title == "") {
		return
	}
	var u, ti sql.NullString
	if url != "" {
		u = sql.NullString{String: url, Valid: true}
	}
	if title != "" {
		ti = sql.NullString{String: title, Valid: true}
	}
	_, _ = t.db.Exec("UPDATE tabs SET last_url=coalesce(?,last_url),last_title=coalesce(?,last_title) WHERE id=? AND pid=?", u, ti, t.id, os.Getpid())
}

func (t *Task) Finish(cmd string) error {
	if t.id == 0 || t.db == nil {
		return nil
	}
	switch cmd {
	case "close":
		_, err := t.db.Exec("DELETE FROM tabs WHERE id=? AND pid=?", t.id, os.Getpid())
		t.id = 0
		return err
	case "resume":
		res, err := t.db.Exec("UPDATE tabs SET reason=NULL,command=NULL,step=NULL WHERE id=? AND interrupted=0", t.id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return t.Check()
		}
		return nil
	default:
		_, err := t.db.Exec("UPDATE tabs SET command=NULL,step=NULL WHERE id=? AND reason IS NULL", t.id)
		return err
	}
}

func (t *Task) Release() {
	if t.db == nil {
		return
	}
	defer func() {
		_ = t.db.Close()
		t.db = nil
	}()
	pid := os.Getpid()
	_ = withImmediateTx(t.db, func() error {
		if t.pending != 0 {
			_, _ = t.db.Exec("DELETE FROM tabs WHERE id=? AND pid=? AND tab IS NULL", t.pending, pid)
			t.pending = 0
		}
		if t.id == 0 {
			return nil
		}
		_, _ = t.db.Exec("DELETE FROM tabs WHERE id=? AND pid=? AND session IS NULL AND opened=0 AND reason IS NULL", t.id, pid)
		_, _ = t.db.Exec(`UPDATE tabs SET pid=NULL, command=CASE WHEN reason IS NOT NULL THEN command END,
			step=CASE WHEN reason IS NOT NULL THEN step END WHERE id=? AND pid=?`, t.id, pid)
		return nil
	})
}

// InspectSession returns the stored tab row metadata without claiming it (for --dry-run preflight).
func InspectSession(name string) (*SessionInfo, error) {
	all, err := ListSessions()
	if err != nil {
		return nil, err
	}
	for _, s := range all {
		if s.Session == name {
			return &s, nil
		}
	}
	return nil, nil
}
