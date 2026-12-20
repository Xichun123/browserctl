package store

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/Xichun123/browserctl/internal/contract"
	"github.com/Xichun123/browserctl/internal/setup"
)

type AuditRow struct {
	Time        string         `json:"time"`
	Command     string         `json:"command"`
	DurationMs  int64          `json:"durationMs"`
	OperationID string         `json:"operationId,omitempty"`
	Session     string         `json:"session,omitempty"`
	Tab         string         `json:"tab,omitempty"`
	OK          bool           `json:"ok"`
	Error       map[string]any `json:"error,omitempty"`
	Status      string         `json:"status,omitempty"`
}

func auditPath() string {
	return filepath.Join(setup.RuntimeDir(), "operations.jsonl")
}

func RecordAudit(cmd, operationID, session, tab string, status string, err error, durationMs int64) {
	dir := setup.RuntimeDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	row := AuditRow{
		Time:        time.Now().UTC().Format(time.RFC3339Nano),
		Command:     cmd,
		DurationMs:  durationMs,
		OperationID: operationID,
		Session:     session,
		Tab:         tab,
		OK:          err == nil,
		Status:      status,
	}
	if err != nil {
		f := contract.AsFailure(err)
		row.Error = map[string]any{"code": f.Code, "message": f.Message}
	}
	b, err2 := json.Marshal(row)
	if err2 != nil {
		return
	}
	p := auditPath()
	f, err2 := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err2 != nil {
		return
	}
	_, _ = f.Write(append(b, '\n'))
	_ = f.Close()
	_ = os.Chmod(p, 0o600)
}

func ReadAudit(limit int, session string) ([]AuditRow, error) {
	if limit <= 0 {
		limit = 100
	}
	f, err := os.Open(auditPath())
	if err != nil {
		if os.IsNotExist(err) {
			return []AuditRow{}, nil
		}
		return nil, err
	}
	defer f.Close()
	var rows []AuditRow
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var r AuditRow
		if json.Unmarshal(sc.Bytes(), &r) == nil {
			if session == "" || r.Session == session {
				rows = append(rows, r)
			}
		}
	}
	if len(rows) > limit {
		rows = rows[len(rows)-limit:]
	}
	if rows == nil {
		rows = []AuditRow{}
	}
	return rows, nil
}
