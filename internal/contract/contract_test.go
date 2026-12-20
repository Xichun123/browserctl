package contract

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestGlobalFlagsAnywhereAndSandbox(t *testing.T) {
	r1, err := Parse([]string{"--pretty", "--sandbox", "tabs"}, nil, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !r1.Pretty || !r1.Sandbox || r1.Name != "tabs" {
		t.Fatalf("got pretty=%v sandbox=%v name=%q", r1.Pretty, r1.Sandbox, r1.Name)
	}

	r2, err := Parse([]string{"sandbox", "open", "https://example.com", "--session", "s1", "--max-bytes", "8192", "--operation-id", "op-1"}, nil, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !r2.Sandbox || r2.Name != "open" || r2.MaxBytes != 8192 || r2.Opts["operation-id"] != "op-1" {
		t.Fatalf("unexpected parsed request: %+v", r2)
	}
	if r2.Opts["session"] != "s1" {
		t.Fatalf("expected session=s1, got %v", r2.Opts["session"])
	}
}

func TestVersionStandaloneAndConflict(t *testing.T) {
	r, err := Parse([]string{"--version"}, nil, "")
	if err != nil || !r.VersionOnly {
		t.Fatalf("expected version request, got req=%+v err=%v", r, err)
	}
	_, err = Parse([]string{"--version", "open", "https://example.com"}, nil, "")
	if err == nil {
		t.Fatal("expected error when combining --version with subcommand")
	}
	f := AsFailure(err)
	if f.Code != "USAGE" || ExitCodeFor(f.Code) != ExitUsage {
		t.Fatalf("expected USAGE/2, got %s/%d", f.Code, ExitCodeFor(f.Code))
	}
}

func TestZeroEchoOnUnknownCommandAndFlag(t *testing.T) {
	secretCmd := "super-secret-unknown-cmd-xyz"
	_, err := Parse([]string{secretCmd}, nil, "")
	if err == nil {
		t.Fatal("expected error")
	}
	env := ErrorEnvelope("", err)
	b, _ := json.Marshal(env)
	if strings.Contains(string(b), secretCmd) {
		t.Fatalf("error echoed raw unknown command: %s", string(b))
	}

	secretFlag := "--my-secret-bad-flag-999"
	_, err = Parse([]string{"click", "@1.1", secretFlag}, nil, "")
	if err == nil {
		t.Fatal("expected error")
	}
	env = ErrorEnvelope("click", err)
	b, _ = json.Marshal(env)
	if strings.Contains(string(b), secretFlag) || strings.Contains(string(b), "my-secret-bad-flag-999") {
		t.Fatalf("error echoed raw unknown flag: %s", string(b))
	}
}

func TestFillDashValueAndTrailingOptionTrap(t *testing.T) {
	r, err := Parse([]string{"fill", "@1.1", "--value", "-priority", "--session", "s1"}, nil, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(r.Args) != 2 || r.Args[1] != "-priority" || r.Opts["session"] != "s1" {
		t.Fatalf("unexpected fill args=%v opts=%v", r.Args, r.Opts)
	}

	rStdin, err := Parse([]string{"fill", "@1.1", "--stdin", "--session", "s1"}, nil, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rStdin.Opts["stdin"] != true {
		t.Fatalf("expected stdin=true, got %+v", rStdin.Opts)
	}

	_, err = Parse([]string{"fill", "@1.1", "--", "-priority", "--session", "s1"}, nil, "")
	if err == nil {
		t.Fatal("expected trailing option error after --")
	}
	f := AsFailure(err)
	if f.Code != "USAGE" || !strings.Contains(f.Message, "--value") {
		t.Fatalf("unexpected error: %+v", f)
	}
}

func TestHelpEqualsSchemaAndBudgetSafe(t *testing.T) {
	// Ensure zero group/command name collisions and help <cmd> === schema <cmd> for EVERY command!
	for _, g := range GroupOrder {
		if _, collides := Commands[g]; collides {
			t.Fatalf("group name %q collides with a command name", g)
		}
	}
	for _, name := range CommandNames {
		hReq, _ := Parse([]string{"help", name}, nil, "")
		sReq, _ := Parse([]string{"schema", name}, nil, "")
		h, err := Discover(hReq)
		if err != nil {
			t.Fatalf("Discover help %s: %v", name, err)
		}
		s, err := Discover(sReq)
		if err != nil {
			t.Fatalf("Discover schema %s: %v", name, err)
		}
		hb, _ := json.Marshal(h)
		sb, _ := json.Marshal(s)
		if string(hb) != string(sb) {
			t.Fatalf("help %s != schema %s:\n%s\nvs\n%s", name, name, hb, sb)
		}
	}

	allReq, _ := Parse([]string{"schema"}, nil, "")
	all, err := Discover(allReq)
	if err != nil {
		t.Fatalf("Discover schema: %v", err)
	}
	env := SuccessEnvelope("schema", all)
	b, err := EnforceBudget(env, DefaultMaxBytes, false, false, t.TempDir())
	if err != nil {
		t.Fatalf("EnforceBudget failed: %v", err)
	}
	if env.Truncated || len(b) > DefaultMaxBytes {
		t.Fatalf("compact schema all should fit without truncation: bytes=%d truncated=%v", len(b), env.Truncated)
	}

	rsReq, _ := Parse([]string{"schema", "click", "--response-schema"}, nil, "")
	rs, err := Discover(rsReq)
	if err != nil {
		t.Fatalf("Discover schema --response-schema: %v", err)
	}
	rsMap, ok := rs["responseSchema"].(map[string]any)
	if !ok || rsMap["$schema"] == "" {
		t.Fatalf("missing response_schema: %+v", rs)
	}
}

func TestEnforceBudgetSpillAndValidJSON(t *testing.T) {
	items := make([]map[string]any, 400)
	for i := range items {
		items[i] = map[string]any{
			"id":    i + 1,
			"title": strings.Repeat("ProductName ", 12),
		}
	}
	dir := t.TempDir()
	env := SuccessEnvelope("extract", map[string]any{"count": 400, "items": items})
	out, err := EnforceBudget(env, 4096, false, false, dir)
	if err != nil {
		t.Fatalf("EnforceBudget error: %v", err)
	}
	if len(out) > 4096 {
		t.Fatalf("output exceeded budget: %d > 4096", len(out))
	}
	var parsed map[string]any
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("budgeted output is not valid JSON: %v", err)
	}
	if parsed["truncated"] != true {
		t.Fatalf("expected truncated=true, got %v", parsed["truncated"])
	}
	spillShape, _ := parsed["spill_shape"].(string)
	if !strings.Contains(spillShape, ".data.items[400]") || !strings.Contains(spillShape, "id,title") {
		t.Fatalf("unexpected spill_shape: %q", spillShape)
	}
	spill, _ := parsed["spill_file"].(string)
	if spill == "" {
		t.Fatal("expected spill_file path")
	}
	st, err := os.Stat(spill)
	if err != nil {
		t.Fatalf("stat spill file: %v", err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions on spill file, got %o", st.Mode().Perm())
	}
	fullBytes, err := os.ReadFile(spill)
	if err != nil {
		t.Fatalf("read spill file: %v", err)
	}
	var fullParsed map[string]any
	if err := json.Unmarshal(fullBytes, &fullParsed); err != nil {
		t.Fatalf("spill file is not valid JSON: %v", err)
	}
	s := string(out)
	if strings.Index(s, `"ok":true`) > strings.Index(s, `"data":`) || strings.Index(s, `"truncated":true`) > strings.Index(s, `"data":`) {
		t.Fatalf("control fields must precede data: %s", s[:min(300, len(s))])
	}
}

func TestURLValidation(t *testing.T) {
	if u := NormalizeInternalURL("chrome://extensions/?id=abc"); u != "chrome://extensions/?id=abc" {
		t.Fatalf("unexpected chrome URL: %q", u)
	}
	if u := NormalizeInternalURL("chrome://crash"); u != "" {
		t.Fatalf("blocked chrome host should be rejected, got %q", u)
	}
	if u, err := NormalizeWebURL("localhost:3000/test", "open"); err != nil || u != "http://localhost:3000/test" {
		t.Fatalf("localhost normalization failed: %q err=%v", u, err)
	}
	if _, err := NormalizeWebURL("javascript:alert(1)", "open"); err == nil {
		t.Fatal("javascript: URL must be rejected")
	}
	if _, err := NormalizeWebURL("https://user:pass@example.com/", "open"); err == nil {
		t.Fatal("URL with embedded credentials must be rejected")
	}
}
