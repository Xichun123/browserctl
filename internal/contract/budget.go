package contract

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Conservative default byte budget well below pi's 50 KiB tail-truncation cliff.
const (
	DefaultMaxBytes = 28 * 1024 // 28 KiB
	MinMaxBytes     = 2048
	MaxAllowedBytes = 1024 * 1024 // explicit --max-bytes / --raw opt-in up to 1 MiB
)

// EnforceBudget serializes env to JSON and ensures it fits within maxBytes.
// If it exceeds maxBytes (and raw is false), it writes the full JSON payload to a
// 0600 spill file inside spillDir, trims env.Data cleanly while keeping valid JSON,
// and marks env.Truncated = true + env.SpillFile.
func EnforceBudget(env *Envelope, maxBytes int, raw bool, pretty bool, spillDir string) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	b, err := marshalEnv(env, pretty)
	if err != nil {
		return nil, err
	}
	if raw || len(b) <= maxBytes {
		return b, nil
	}

	// Write full data to a private 0600 spill file before trimming.
	spillPath := writeSpill(spillDir, b)
	spillShape := DescribeSpillShape(env.Data)
	env.Truncated = true
	if spillPath != "" {
		env.SpillFile = spillPath
	}
	if spillShape != "" {
		env.SpillShape = spillShape
	}

	// Progressively trim env.Data until serialized envelope fits cleanly inside maxBytes.
	env.Data = shrinkValue(env.Data, maxBytes)
	b, err = marshalEnv(env, pretty)
	if err != nil {
		return nil, err
	}
	if len(b) <= maxBytes {
		return b, nil
	}

	// Second pass: aggressive summary trim preserving top-level keys and counts.
	env.Data = summarizeData(env.Data, spillPath, spillShape)
	b, err = marshalEnv(env, pretty)
	if err != nil {
		return nil, err
	}
	if len(b) > maxBytes && pretty {
		// Fall back to compact JSON if pretty indentation pushed over budget.
		b, err = marshalEnv(env, false)
	}
	return b, err
}

func marshalEnv(env *Envelope, pretty bool) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if pretty {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(env); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeSpill(dir string, content []byte) string {
	if dir == "" {
		dir = os.TempDir()
	}
	spillDir := filepath.Join(dir, "spill")
	if err := os.MkdirAll(spillDir, 0o700); err != nil {
		return ""
	}
	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	name := "out-" + hex.EncodeToString(rnd[:]) + ".json"
	full := filepath.Join(spillDir, name)
	if err := os.WriteFile(full, content, 0o600); err != nil {
		return ""
	}
	return full
}

func shrinkValue(v any, budget int) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	out := make(map[string]any, len(m)+2)
	for k, val := range m {
		out[k] = val
	}
	// Shrink known large array fields cleanly (keep first N elements that fit ~60% of budget).
	target := budget * 6 / 10
	for _, key := range []string{"items", "results", "elements", "tabs", "entries", "cookies"} {
		raw, exists := out[key]
		if !exists {
			continue
		}
		arr, ok := toAnySlice(raw)
		if !ok || len(arr) == 0 {
			continue
		}
		kept := make([]any, 0, min(len(arr), 25))
		used := 0
		for _, item := range arr {
			ib, err := json.Marshal(item)
			if err != nil {
				break
			}
			if used+len(ib)+2 > target && len(kept) > 0 {
				break
			}
			kept = append(kept, item)
			used += len(ib) + 2
		}
		if len(kept) < len(arr) {
			out[key] = kept
			out["returned_count"] = len(kept)
			out["total_count"] = len(arr)
		}
	}
	// Shrink large string fields (text, body, html, value) if still huge.
	for _, key := range []string{"text", "body", "html", "value"} {
		if s, ok := out[key].(string); ok && len(s) > target {
			out[key] = truncateUTF8(s, target)
		}
	}
	// If value is a massive non-string (e.g. eval returning huge JSON), trim its slice or replace with notice.
	if val, ok := out["value"]; ok {
		if vb, err := json.Marshal(val); err == nil && len(vb) > target {
			if arr, ok := toAnySlice(val); ok && len(arr) > 0 {
				kept := make([]any, 0, min(len(arr), 20))
				used := 0
				for _, item := range arr {
					ib, err := json.Marshal(item)
					if err != nil {
						break
					}
					if used+len(ib)+2 > target && len(kept) > 0 {
						break
					}
					kept = append(kept, item)
					used += len(ib) + 2
				}
				out["value"] = kept
				out["value_returned_count"] = len(kept)
				out["value_total_count"] = len(arr)
			}
		}
	}
	return out
}

// DescribeSpillShape produces a compact structural fingerprint for spill_file JSON
// so an agent can parse it in one shot without writing an exploratory probe script.
func DescribeSpillShape(data any) string {
	m, ok := data.(map[string]any)
	if !ok {
		return "envelope: .data"
	}
	for _, key := range []string{"items", "results", "elements", "tabs", "entries", "cookies", "commands"} {
		raw, exists := m[key]
		if !exists {
			continue
		}
		if arr, ok := toAnySlice(raw); ok {
			ks := sampleKeys(arr)
			if ks != "" {
				return fmt.Sprintf("envelope: .data.%s[%d] keys=[%s]", key, len(arr), ks)
			}
			return fmt.Sprintf("envelope: .data.%s[%d]", key, len(arr))
		}
		if mp, ok := raw.(map[string]any); ok {
			return fmt.Sprintf("envelope: .data.%s{%d keys}", key, len(mp))
		}
	}
	for _, key := range []string{"text", "body", "html", "value"} {
		if s, ok := m[key].(string); ok {
			return fmt.Sprintf("envelope: .data.%s (string, %d bytes)", key, len(s))
		}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) > 8 {
		keys = keys[:8]
	}
	return "envelope: .data keys=[" + strings.Join(keys, ",") + "]"
}

func sampleKeys(arr []any) string {
	if len(arr) == 0 {
		return ""
	}
	m, ok := arr[0].(map[string]any)
	if !ok {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) > 10 {
		keys = keys[:10]
	}
	return strings.Join(keys, ",")
}

func summarizeData(v any, spillPath, spillShape string) any {
	summary := map[string]any{
		"notice": "output exceeded byte budget; full JSON written to spill_file",
	}
	if spillPath != "" {
		summary["spill_file"] = spillPath
	}
	if spillShape != "" {
		summary["spill_shape"] = spillShape
	}
	if m, ok := v.(map[string]any); ok {
		for _, keep := range []string{"title", "url", "count", "total", "total_count", "pages", "plan", "counts", "output", "path", "bytes", "offset", "next", "has_more", "id"} {
			if val, ok := m[keep]; ok {
				summary[keep] = val
			}
		}
		for _, arrKey := range []string{"items", "results", "elements", "tabs"} {
			if raw, ok := m[arrKey]; ok {
				if arr, ok := toAnySlice(raw); ok {
					summary[arrKey+"_total"] = len(arr)
					if len(arr) > 3 {
						summary[arrKey+"_sample"] = arr[:3]
					} else {
						summary[arrKey+"_sample"] = arr
					}
				}
			}
		}
	}
	return summary
}

func toAnySlice(v any) ([]any, bool) {
	if s, ok := v.([]any); ok {
		return s, true
	}
	b, err := json.Marshal(v)
	if err != nil || len(b) == 0 || b[0] != '[' {
		return nil, false
	}
	var out []any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, false
	}
	return out, true
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	i := maxBytes
	for i > 0 && (s[i]&0xC0) == 0x80 {
		i--
	}
	return s[:i]
}
