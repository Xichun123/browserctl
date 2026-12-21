package runner

import (
	"testing"

	"github.com/Xichun123/browserctl/internal/bridge"
	"github.com/Xichun123/browserctl/internal/contract"
	"github.com/Xichun123/browserctl/internal/setup"
	"github.com/Xichun123/browserctl/internal/store"
)

func TestSameURLIgnoringTrailingSlash(t *testing.T) {
	if !sameURLIgnoringTrailingSlash("https://example.com/", "https://example.com") {
		t.Fatal("expected trailing slash normalization match")
	}
	if sameURLIgnoringTrailingSlash("https://x.com/yetone/status/1", "https://api.fxtwitter.com/2/openapi.json") {
		t.Fatal("expected distinct URLs not to match")
	}
}

func TestExecuteOpenReuseHintAndForgetGuardrails(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BROWSERCTL_SANDBOX_DIR", dir)
	t.Setenv("BROWSERCTL_MODE", "sandbox")
	if err := setup.PrivateDir(setup.RuntimeDir()); err != nil {
		t.Fatalf("PrivateDir: %v", err)
	}

	if err := store.BindSession("opened-s", store.Target{Browser: "b-1", Profile: "p-1", Tab: "201"}, true, ""); err != nil {
		t.Fatalf("BindSession opened-s: %v", err)
	}
	if err := store.BindSession("borrowed-s", store.Target{Browser: "b-1", Profile: "p-1", Tab: "202"}, false, ""); err != nil {
		t.Fatalf("BindSession borrowed-s: %v", err)
	}

	// open with existing session name returns SESSION_EXISTS with structured next=go including url.
	_, env := Execute([]string{"--sandbox", "open", "https://example.com/page2", "--session", "opened-s"}, nil)
	if env.OK || env.Error == nil || env.Error.Code != "SESSION_EXISTS" {
		t.Fatalf("expected SESSION_EXISTS, got %+v", env)
	}
	if env.Error.Next == nil || env.Error.Next.Op != "go" || env.Error.Next.Args["session"] != "opened-s" || env.Error.Next.Args["url"] != "https://example.com/page2" {
		t.Fatalf("expected error.next=go with url and session, got %+v", env.Error.Next)
	}

	// forget on opened tab refuses with OPENED_TAB and next=close.
	_, env = Execute([]string{"--sandbox", "forget", "--session", "opened-s"}, nil)
	if env.OK || env.Error == nil || env.Error.Code != "OPENED_TAB" {
		t.Fatalf("expected OPENED_TAB, got %+v", env)
	}
	if env.Error.Next == nil || env.Error.Next.Op != "close" || env.Error.Next.Args["session"] != "opened-s" {
		t.Fatalf("expected error.next=close(opened-s), got %+v", env.Error.Next)
	}

	// forget on opened tab with --keep-open succeeds.
	_, env = Execute([]string{"--sandbox", "forget", "--session", "opened-s", "--keep-open"}, nil)
	if !env.OK {
		t.Fatalf("expected forget --keep-open to succeed, got %+v", env)
	}
	data, _ := env.Data.(map[string]any)
	if data["forgotten"] != true || data["origin"] != "opened" || data["kept_open"] != true {
		t.Fatalf("unexpected forget --keep-open data: %+v", data)
	}

	// forget on borrowed tab succeeds without --keep-open.
	_, env = Execute([]string{"--sandbox", "forget", "--session", "borrowed-s"}, nil)
	if !env.OK {
		t.Fatalf("expected forget on borrowed tab to succeed, got %+v", env)
	}
	data, _ = env.Data.(map[string]any)
	if data["forgotten"] != true || data["origin"] != "borrowed" {
		t.Fatalf("unexpected forget borrowed data: %+v", data)
	}
}

func TestHandleTabErrorDialogOpenDoesNotPauseSession(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BROWSERCTL_SANDBOX_DIR", dir)
	t.Setenv("BROWSERCTL_MODE", "sandbox")
	if err := setup.PrivateDir(setup.RuntimeDir()); err != nil {
		t.Fatalf("PrivateDir: %v", err)
	}
	tgt := store.Target{Browser: "b-1", Profile: "p-1", Tab: "301"}
	if err := store.BindSession("dlg-s", tgt, true, ""); err != nil {
		t.Fatalf("BindSession: %v", err)
	}

	task := &store.Task{}
	defer task.Release()
	if _, err := task.Acquire("click", "dlg-s", "", "", nil); err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	if _, err := task.Begin("click", "input", "", false, false, false, nil); err != nil {
		t.Fatalf("Begin: %v", err)
	}

	chrome := bridge.NewChrome(tgt, 10, nil)
	chrome.MayHaveWritten = true
	dlgErr := contract.NewFailure("DIALOG_OPEN", "页面存在未处理的 confirm 弹窗", "处理弹窗", map[string]any{
		"dispatched": true,
		"dialog":     map[string]any{"type": "confirm", "message": "Delete?"},
	})
	outErr := handleTabError(dlgErr, task, chrome, "click", nil, true, "dlg-s", tgt)
	f := contract.AsFailure(outErr)
	if f.Code != "DIALOG_OPEN" {
		t.Fatalf("expected DIALOG_OPEN, got %s", f.Code)
	}
	if f.Details["outcome"] == "unknown" || f.Details["checkpoint"] != nil {
		t.Fatalf("DIALOG_OPEN must not pause session as unknown: %+v", f.Details)
	}
	if f.Next == nil || f.Next.Op != "dialog" || f.Next.Args["action"] != "status" || f.Next.Args["session"] != "dlg-s" {
		t.Fatalf("expected next=dialog(status, dlg-s), got %+v", f.Next)
	}
	task.Finish("click")
	task.Release()

	rows, err := store.ListSessions()
	if err != nil || len(rows) != 1 {
		t.Fatalf("ListSessions: %v %+v", err, rows)
	}
	if rows[0].State != "ready" {
		t.Fatalf("expected session state to stay ready, got %+v", rows[0])
	}
}
