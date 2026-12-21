package bridge

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveChromeProfile(t *testing.T) {
	dir := t.TempDir()
	extDir := "/tmp/fake-browserctl/extension"
	write := func(rel, body string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Multi-profile Local State where last_used is Profile 1 (no extension),
	// Profile 2 has Browserctl extension, and last_active_profiles is empty (Profile Picker).
	write("Local State", `{"profile":{"last_used":"Profile 1","last_active_profiles":[],"info_cache":{"Default":{},"Profile 1":{},"Profile 2":{}}}}`)
	write("Profile 1/Secure Preferences", `{"extensions":{"settings":{}}}`)
	write("Profile 2/Secure Preferences", `{"extensions":{"settings":{"abc":{"path":"/tmp/fake-browserctl/extension","manifest":{"name":"Browserctl"}}}}}`)

	prof, active := resolveChromeProfile(dir, extDir)
	if prof != "Profile 2" || active {
		t.Fatalf("expected Profile 2 (inactive), got prof=%q active=%v", prof, active)
	}

	// Now mark Profile 2 active.
	write("Local State", `{"profile":{"last_used":"Profile 2","last_active_profiles":["Profile 2"],"info_cache":{"Default":{},"Profile 1":{},"Profile 2":{}}}}`)
	prof, active = resolveChromeProfile(dir, extDir)
	if prof != "Profile 2" || !active {
		t.Fatalf("expected Profile 2 (active), got prof=%q active=%v", prof, active)
	}
}

func TestBrowserErrorDialogOpen(t *testing.T) {
	raw := map[string]any{
		"code":    "DIALOG_OPEN",
		"message": "页面存在未处理的 confirm 弹窗: Remove item?",
		"details": map[string]any{
			"dialog": map[string]any{
				"type":    "confirm",
				"message": "Remove item?",
			},
		},
	}
	f := BrowserError(raw)
	if f.Code != "DIALOG_OPEN" {
		t.Fatalf("expected DIALOG_OPEN, got %s", f.Code)
	}
	dlg, ok := f.Details["dialog"].(map[string]any)
	if !ok || dlg["type"] != "confirm" || dlg["message"] != "Remove item?" {
		t.Fatalf("expected preserved dialog details, got %+v", f.Details)
	}
	if f.Next == nil || f.Next.Op != "dialog" || f.Next.Args["action"] != "status" {
		t.Fatalf("expected next=dialog(status), got %+v", f.Next)
	}
}
