package extensions

import "testing"

func TestChooseRouteReloadSelfUsesNative(t *testing.T) {
	extID := "nneigilhemhdalaeedgggkgmhceepdgj"
	if got := ChooseRoute([]string{"reload"}, map[string]any{}, extID); got != "native" {
		t.Fatalf("expected reload with no target to route via native, got %q", got)
	}
	if got := ChooseRoute([]string{"reload", "Browserctl"}, map[string]any{}, extID); got != "native" {
		t.Fatalf("expected reload Browserctl to route via native, got %q", got)
	}
	if got := ChooseRoute([]string{"reload", extID}, map[string]any{}, extID); got != "native" {
		t.Fatalf("expected reload <extID> to route via native, got %q", got)
	}
}
