package wire

import (
	"bytes"
	"testing"
)

func TestFrameRoundtrip(t *testing.T) {
	var buf bytes.Buffer
	in := map[string]any{"op": "tabs", "nested": map[string]any{"n": float64(42)}}
	if err := WriteFrame(&buf, in, RequestLimit); err != nil {
		t.Fatalf("WriteFrame: %v", err)
	}
	raw, err := ReadFrame(&buf, RequestLimit)
	if err != nil {
		t.Fatalf("ReadFrame: %v", err)
	}
	if !bytes.Contains(raw, []byte(`"tabs"`)) {
		t.Fatalf("unexpected decoded frame: %s", string(raw))
	}
}
