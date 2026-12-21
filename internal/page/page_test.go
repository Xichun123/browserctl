package page

import (
	"strings"
	"testing"

	"github.com/Xichun123/browserctl/internal/bridge"
	"github.com/Xichun123/browserctl/internal/contract"
)

func TestNormalizeSemanticNameAndSemanticKey(t *testing.T) {
	articleT1 := map[string]any{
		"nodeId":           "10",
		"backendDOMNodeId": float64(10764),
		"role":             map[string]any{"value": "article"},
		"name":             map[string]any{"value": "cilaoya 认证账号 @cilaoya 26秒钟 前 谷歌云端Agent免费了 40 条回复 18 次转帖 169 次喜欢 11,050 次查看"},
	}
	articleT2 := map[string]any{
		"nodeId":           "10",
		"backendDOMNodeId": float64(10764),
		"role":             map[string]any{"value": "article"},
		"name":             map[string]any{"value": "cilaoya 认证账号 @cilaoya 37秒钟 前 谷歌云端Agent免费了 42 条回复 19 次转帖 175 次喜欢 11,300 次查看"},
	}
	articleOther := map[string]any{
		"nodeId":           "10",
		"backendDOMNodeId": float64(10764),
		"role":             map[string]any{"value": "article"},
		"name":             map[string]any{"value": "otheruser 认证账号 @otheruser 37秒钟 前 另一条完全不同的帖子"},
	}

	k1 := semanticKey(articleT1, map[string]map[string]any{"10": articleT1}, false)
	k2 := semanticKey(articleT2, map[string]map[string]any{"10": articleT2}, false)
	kOther := semanticKey(articleOther, map[string]map[string]any{"10": articleOther}, false)
	if k1 != k2 {
		t.Fatalf("expected ticking relative time/metrics on same article to keep identical semanticKey: %s != %s", k1, k2)
	}
	if k1 == kOther {
		t.Fatalf("expected distinct articles to have different semanticKey: %s", k1)
	}

	// Child link inside a ticking article stays stable too.
	child := map[string]any{
		"nodeId":           "11",
		"parentId":         "10",
		"backendDOMNodeId": float64(10799),
		"role":             map[string]any{"value": "link"},
		"name":             map[string]any{"value": "显示更多"},
	}
	kc1 := semanticKey(child, map[string]map[string]any{"10": articleT1, "11": child}, false)
	kc2 := semanticKey(child, map[string]map[string]any{"10": articleT2, "11": child}, false)
	if kc1 != kc2 {
		t.Fatalf("expected child inside ticking article to keep identical semanticKey: %s != %s", kc1, kc2)
	}

	// Non-article order buttons with distinct numbers MUST remain distinct.
	btn1 := map[string]any{"nodeId": "20", "role": map[string]any{"value": "button"}, "name": map[string]any{"value": "Delete Order #101"}}
	btn2 := map[string]any{"nodeId": "20", "role": map[string]any{"value": "button"}, "name": map[string]any{"value": "Delete Order #102"}}
	if semanticKey(btn1, map[string]map[string]any{"20": btn1}, false) == semanticKey(btn2, map[string]map[string]any{"20": btn2}, false) {
		t.Fatal("expected distinct non-article button labels to produce different semanticKeys")
	}

	// English relative timestamps on article normalize identically.
	en1 := normalizeSemanticName("alice @alice · 5s ago Hello world 12 likes 1.2K views", true)
	en2 := normalizeSemanticName("alice @alice · 2m ago Hello world 19 likes 1.4K views", true)
	if en1 != en2 {
		t.Fatalf("expected English relative timestamps & metrics to normalize identically: %q != %q", en1, en2)
	}
}

func TestFilterElementsMultiKeyword(t *testing.T) {
	all := []map[string]any{
		{"name": "FxTwitter API", "role": "link"},
		{"name": "cilaoya 认证账号 @cilaoya 谷歌 Antigravity 免费版", "role": "article"},
		{"name": "白嫖 免费 云电脑 4核 16G AI 算力", "role": "article"},
		{"name": "免费 试用 活动", "role": "article"},
		{"name": "登录", "role": "button"},
	}

	// Exact phrase match
	res, mode := filterElements(all, "FxTwitter API")
	if mode != "exact" || len(res) != 1 || res[0]["name"] != "FxTwitter API" {
		t.Fatalf("exact phrase failed: mode=%q res=%+v", mode, res)
	}

	// Space-separated AND match
	res, mode = filterElements(all, "cilaoya Antigravity")
	if mode != "all" || len(res) != 1 || res[0]["name"] != all[1]["name"] {
		t.Fatalf("all-token AND failed: mode=%q res=%+v", mode, res)
	}

	// Space-separated OR fallback ranked by matched token count desc
	res, mode = filterElements(all, "白嫖 免费 云 AI 优惠")
	if mode != "any" || len(res) != 3 {
		t.Fatalf("any-token OR fallback failed: mode=%q len=%d res=%+v", mode, len(res), res)
	}
	if res[0]["name"] != all[2]["name"] {
		t.Fatalf("expected highest-scoring element first (4 hits), got %+v", res[0])
	}

	// Explicit | alternation
	res, mode = filterElements(all, "登录|FxTwitter API")
	if mode != "or" || len(res) != 2 {
		t.Fatalf("explicit OR failed: mode=%q res=%+v", mode, res)
	}
}

func TestResultOfInvalidSelectorPreservesDetail(t *testing.T) {
	_, err := ResultOf(map[string]any{
		"exceptionDetails": map[string]any{
			"exception": map[string]any{
				"description": `Error: INVALID_SELECTOR: 字段 "url" 的选择器 "a[href*=/status/]" 无效`,
			},
		},
	})
	f := contract.AsFailure(err)
	if f.Code != "INVALID_SELECTOR" || !strings.Contains(f.Message, `字段 "url"`) {
		t.Fatalf("expected detailed INVALID_SELECTOR, got %+v", f)
	}

	_, err = ResultOf(map[string]any{
		"exceptionDetails": map[string]any{
			"exception": map[string]any{
				"description": `SyntaxError: Failed to execute 'querySelector' on 'Document': 'div[foo' is not a valid selector.`,
			},
		},
	})
	f = contract.AsFailure(err)
	if f.Code != "INVALID_SELECTOR" || !strings.Contains(f.Message, "div[foo") {
		t.Fatalf("expected native selector error detail preserved, got %+v", f)
	}
}

func TestWaitForRecoversFromChromeErrorPage(t *testing.T) {
	prev := map[string]any{"url": "chrome-error://chromewebdata/", "origin": float64(1000)}

	// Case 1: first poll still sees stale chrome-error (same origin), second poll sees recovered page.
	calls := 0
	chrome := &bridge.Chrome{
		Timeout: 3,
		CustomCDP: func(method string, params map[string]any) (map[string]any, error) {
			calls++
			if calls == 1 {
				return map[string]any{"result": map[string]any{"value": map[string]any{
					"url": "chrome-error://chromewebdata/", "origin": float64(1000), "matched": true, "ready": "complete",
				}}}, nil
			}
			return map[string]any{"result": map[string]any{"value": map[string]any{
				"url": "https://fly.io/docs/about/pricing/", "origin": float64(2000), "matched": true, "ready": "complete", "title": "Pricing",
			}}}, nil
		},
	}
	got, err := WaitFor(chrome, "ready", "", false, prev)
	if err != nil {
		t.Fatalf("expected recovery from chrome-error, got err=%v", err)
	}
	if strOf(got["url"]) != "https://fly.io/docs/about/pricing/" || calls < 2 {
		t.Fatalf("unexpected recovery result: calls=%d got=%+v", calls, got)
	}

	// Case 2: fresh chrome-error with new origin fails immediately with LOAD_FAILED.
	chromeFail := &bridge.Chrome{
		Timeout: 3,
		CustomCDP: func(method string, params map[string]any) (map[string]any, error) {
			return map[string]any{"result": map[string]any{"value": map[string]any{
				"url": "chrome-error://chromewebdata/", "origin": float64(3000), "matched": true, "ready": "complete",
			}}}, nil
		},
	}
	if _, err := WaitFor(chromeFail, "ready", "", false, prev); err == nil {
		t.Fatal("expected LOAD_FAILED for fresh chrome-error page")
	} else {
		f := contract.AsFailure(err)
		if f.Code != "LOAD_FAILED" || !strings.Contains(f.Hint, "reload") || !strings.Contains(f.Hint, "go") {
			t.Fatalf("expected LOAD_FAILED with reload/go recovery hint, got %+v", f)
		}
	}
}
