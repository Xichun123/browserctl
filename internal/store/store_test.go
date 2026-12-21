package store

import (
	"testing"

	"github.com/Xichun123/browserctl/internal/contract"
	"github.com/Xichun123/browserctl/internal/setup"
)

func TestSessionExclusivityBorrowAndOperations(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BROWSERCTL_SANDBOX_DIR", dir)
	t.Setenv("BROWSERCTL_MODE", "sandbox")
	if err := setup.PrivateDir(setup.RuntimeDir()); err != nil {
		t.Fatalf("PrivateDir: %v", err)
	}

	target := Target{Browser: "b-1", Profile: "p-1", Tab: "101"}
	if err := BindSession("sess-a", target, true, "/tmp/ws"); err != nil {
		t.Fatalf("BindSession sess-a: %v", err)
	}
	// Another session cannot steal the same live tab
	if err := BindSession("sess-b", target, false, "/tmp/ws"); err == nil {
		t.Fatal("expected conflict when binding already-owned tab")
	}

	// Borrowed tab: bind opened=false and verify close refuses with BORROWED_TAB
	target2 := Target{Browser: "b-1", Profile: "p-1", Tab: "102"}
	if err := BindSession("borrowed-s", target2, false, "/tmp/ws"); err != nil {
		t.Fatalf("BindSession borrowed-s: %v", err)
	}
	task := &Task{}
	defer task.Release()
	if _, err := task.Acquire("close", "borrowed-s", "/tmp/ws", "", nil); err != nil {
		t.Fatalf("Acquire borrowed-s: %v", err)
	}
	if _, err := task.Begin("close", "tab", "", false, false, false, nil); err == nil {
		t.Fatal("expected BORROWED_TAB refusal on close without --allow-borrowed")
	} else if f := contract.AsFailure(err); f.Code != "BORROWED_TAB" || f.Next == nil || f.Next.Op != "forget" {
		t.Fatalf("expected BORROWED_TAB with next=forget, got %+v", f)
	}
	task.Release()

	// Opened tab: forget without --keep-open refuses with OPENED_TAB and next=close
	if _, err := ForgetSession("sess-a", false); err == nil {
		t.Fatal("expected OPENED_TAB refusal on forget of opened session without --keep-open")
	} else if f := contract.AsFailure(err); f.Code != "OPENED_TAB" || f.Next == nil || f.Next.Op != "close" || f.Next.Args["session"] != "sess-a" {
		t.Fatalf("expected OPENED_TAB with next=close(sess-a), got %+v", f)
	}

	// Open with duplicate session name returns SESSION_EXISTS with next=go
	dupTask := &Task{}
	if _, err := dupTask.Acquire("open", "sess-a", "/tmp/ws", "", nil); err == nil {
		dupTask.Release()
		t.Fatal("expected SESSION_EXISTS on duplicate open")
	} else {
		dupTask.Release()
		if f := contract.AsFailure(err); f.Code != "SESSION_EXISTS" || f.Next == nil || f.Next.Op != "go" || f.Next.Args["session"] != "sess-a" {
			t.Fatalf("expected SESSION_EXISTS with next=go(sess-a), got %+v", f)
		}
	}

	// Forget releases borrowed session cleanly and returns its metadata
	info, err := ForgetSession("borrowed-s", false)
	if err != nil {
		t.Fatalf("ForgetSession borrowed: %v", err)
	}
	if info == nil || info.Origin != "borrowed" || info.Tab != "102" {
		t.Fatalf("unexpected forgotten borrowed info: %+v", info)
	}

	// Forget on opened session succeeds when keepOpen=true
	openedInfo, err := ForgetSession("sess-a", true)
	if err != nil {
		t.Fatalf("ForgetSession opened --keep-open: %v", err)
	}
	if openedInfo == nil || openedInfo.Origin != "opened" || openedInfo.Tab != "101" {
		t.Fatalf("unexpected forgotten opened info: %+v", openedInfo)
	}

	// Idempotent operations table: Begin -> duplicate refused -> conflict refused -> Update -> GetStatus
	opts1 := map[string]any{"session": "sess-a"}
	if err := BeginOperation("op-123", "click", []string{"#submit"}, opts1); err != nil {
		t.Fatalf("BeginOperation: %v", err)
	}
	if err := BeginOperation("op-123", "click", []string{"#submit"}, opts1); err == nil {
		t.Fatal("expected OPERATION_EXISTS on duplicate")
	} else if contract.AsFailure(err).Code != "OPERATION_EXISTS" {
		t.Fatalf("expected OPERATION_EXISTS, got %+v", err)
	}
	if err := BeginOperation("op-123", "click", []string{"#other"}, opts1); err == nil {
		t.Fatal("expected OPERATION_ID_CONFLICT on different args")
	} else if contract.AsFailure(err).Code != "OPERATION_ID_CONFLICT" {
		t.Fatalf("expected OPERATION_ID_CONFLICT, got %+v", err)
	}
	dispatched := true
	UpdateOperation("op-123", OpPatch{Phase: "completed", Outcome: "completed", Dispatched: &dispatched, Tab: "101"})
	rec, err := GetOperationStatus("op-123")
	if err != nil || rec == nil || rec.Phase != "completed" || rec.Outcome != "completed" {
		t.Fatalf("GetOperationStatus failed: %+v err=%v", rec, err)
	}
}
