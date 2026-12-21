package network

import (
	"archive/zip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrivacyScrubPreservesBigOrderIDs(t *testing.T) {
	raw := `{"order_id":900719925474099312,"id_str":"9007199254740993123","tweet_id":"2134597679309320287","next_cursor":"1797841614000","user_id":"9007199254740993999","phone":"13800138000","authorization":"Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig","email":"alice@example.com","price":49.9}`
	parsed, err := ParseJSONPreserveBigInt(raw)
	if err != nil {
		t.Fatalf("ParseJSONPreserveBigInt: %v", err)
	}
	scrubbed, _ := Scrub(parsed, 1000)
	out := scrubbed.(map[string]any)
	for _, want := range [][2]string{
		{"order_id", "900719925474099312"},
		{"id_str", "9007199254740993123"},
		{"tweet_id", "2134597679309320287"},
		{"next_cursor", "1797841614000"},
	} {
		if out[want[0]] != want[1] {
			t.Fatalf("%s should be preserved as %q, got %#v", want[0], want[1], out[want[0]])
		}
	}
	for _, k := range []string{"user_id", "phone", "authorization", "email"} {
		if out[k] != "[redacted]" {
			t.Fatalf("%s must be redacted, got %v", k, out[k])
		}
	}
	if out["price"] != 49.9 {
		t.Fatalf("price must be preserved, got %v", out["price"])
	}
}

func TestSaveBodySupportsXLSX(t *testing.T) {
	dir := t.TempDir()
	rows := []any{
		map[string]any{"id_str": "9007199254740993123", "name": "Alpha", "amount": 120.5},
		map[string]any{"id_str": "9007199254740993124", "name": "Beta", "amount": 240.0},
	}
	xlsxPath := filepath.Join(dir, "body.xlsx")
	info, err := SaveBody(xlsxPath, rows, true)
	if err != nil {
		t.Fatalf("SaveBody xlsx: %v", err)
	}
	if info["format"] != "xlsx" {
		t.Fatalf("expected format=xlsx, got %+v", info)
	}
	back, err := LoadInputItems(xlsxPath)
	if err != nil {
		t.Fatalf("LoadInputItems xlsx: %v", err)
	}
	b, _ := json.Marshal(back)
	if !strings.Contains(string(b), "9007199254740993123") {
		t.Fatalf("expected id_str preserved in xlsx, got %s", string(b))
	}
}

func TestExportJSONCSVXLSXExclusive(t *testing.T) {
	dir := t.TempDir()
	rows := []any{
		map[string]any{"order_id": "900719925474099312", "name": "Widget", "price": 19.5},
		map[string]any{"order_id": "900719925474099313", "name": "Gadget, Pro", "price": 29.0},
	}

	jsonPath := filepath.Join(dir, "out.json")
	info, err := WriteDataFile(jsonPath, rows, false)
	if err != nil {
		t.Fatalf("WriteDataFile json: %v", err)
	}
	if info["format"] != "json" {
		t.Fatalf("unexpected info: %+v", info)
	}
	if sh, _ := info["shape"].(string); !strings.Contains(sh, "array[2]") || !strings.Contains(sh, "order_id") {
		t.Fatalf("expected json export shape fingerprint, got %#v", info["shape"])
	}
	if _, err := WriteDataFile(jsonPath, rows, false); err == nil {
		t.Fatal("second WriteDataFile to same path must fail with FILE_EXISTS")
	}

	csvPath := filepath.Join(dir, "out.csv")
	if _, err := WriteDataFile(csvPath, rows, false); err != nil {
		t.Fatalf("WriteDataFile csv: %v", err)
	}
	readBack, err := LoadInputItems(csvPath)
	if err != nil {
		t.Fatalf("LoadInputItems csv: %v", err)
	}
	b, _ := json.Marshal(readBack)
	if !strings.Contains(string(b), "900719925474099312") || !strings.Contains(string(b), "Gadget, Pro") {
		t.Fatalf("csv roundtrip mismatch: %s", string(b))
	}

	xlsxPath := filepath.Join(dir, "out.xlsx")
	if _, err := WriteDataFile(xlsxPath, rows, false); err != nil {
		t.Fatalf("WriteDataFile xlsx: %v", err)
	}
	zr, err := zip.OpenReader(xlsxPath)
	if err != nil {
		t.Fatalf("invalid xlsx zip: %v", err)
	}
	foundSheet := false
	for _, f := range zr.File {
		if f.Name == "xl/worksheets/sheet1.xml" {
			foundSheet = true
		}
	}
	zr.Close()
	if !foundSheet {
		t.Fatal("xlsx missing xl/worksheets/sheet1.xml")
	}
	xRead, err := LoadInputItems(xlsxPath)
	if err != nil {
		t.Fatalf("LoadInputItems xlsx: %v", err)
	}
	xb, _ := json.Marshal(xRead)
	if !strings.Contains(string(xb), "900719925474099312") {
		t.Fatalf("xlsx roundtrip missing big order_id: %s", string(xb))
	}
}

func TestExtractTableAndListExportAndXLSXTypes(t *testing.T) {
	dir := t.TempDir()
	tables := []any{
		map[string]any{
			"columns": []any{"Cluster", "Region", "QPS", "LatencyMs"},
			"rows": []any{
				[]any{"alpha-prod", "cn-beijing", "14200", "18"},
				[]any{"beta-edge", "hk-edge", "9850", "24"},
			},
			"values": []any{
				[]any{"Cluster", "Region", "QPS", "LatencyMs"},
				[]any{"alpha-prod", "cn-beijing", "14200", "18"},
				[]any{"beta-edge", "hk-edge", "9850", "24"},
			},
		},
	}

	csvPath := filepath.Join(dir, "table.csv")
	info, err := WriteDataFile(csvPath, tables, false)
	if err != nil {
		t.Fatalf("WriteDataFile table csv: %v", err)
	}
	if info["shape"] != "csv[2] cols=[Cluster,Region,QPS,LatencyMs]" {
		t.Fatalf("expected flattened table shape with preserved column order, got %v", info["shape"])
	}
	rawCSV, _ := os.ReadFile(csvPath)
	lines := strings.Split(strings.TrimSpace(string(rawCSV)), "\n")
	if len(lines) != 3 || lines[0] != "Cluster,Region,QPS,LatencyMs" || lines[1] != "alpha-prod,cn-beijing,14200,18" {
		t.Fatalf("unexpected table CSV:\n%s", string(rawCSV))
	}

	lists := []any{
		map[string]any{"ordered": false, "items": []any{"a", "b", "c"}},
	}
	listCSV := filepath.Join(dir, "list.csv")
	lInfo, err := WriteDataFile(listCSV, lists, false)
	if err != nil {
		t.Fatalf("WriteDataFile list csv: %v", err)
	}
	if lInfo["shape"] != "csv[3] cols=[index,item]" {
		t.Fatalf("expected flattened list shape, got %v", lInfo["shape"])
	}

	typedRows := []any{
		map[string]any{"cluster": "alpha-prod", "qps": float64(14200), "healthy": true},
		map[string]any{"cluster": "delta-batch", "qps": float64(7300), "healthy": false},
	}
	xlsxPath := filepath.Join(dir, "typed.xlsx")
	if _, err := WriteDataFile(xlsxPath, typedRows, false); err != nil {
		t.Fatalf("WriteDataFile typed xlsx: %v", err)
	}
	zr, err := zip.OpenReader(xlsxPath)
	if err != nil {
		t.Fatalf("open typed xlsx: %v", err)
	}
	var sheetXML string
	for _, f := range zr.File {
		if f.Name == "xl/worksheets/sheet1.xml" {
			rc, _ := f.Open()
			b, _ := io.ReadAll(rc)
			rc.Close()
			sheetXML = string(b)
		}
	}
	zr.Close()
	if !strings.Contains(sheetXML, `t="n"><v>14200</v>`) || !strings.Contains(sheetXML, `t="b"><v>1</v>`) || !strings.Contains(sheetXML, `t="b"><v>0</v>`) {
		t.Fatalf("expected native numeric and boolean cells in xlsx, got:\n%s", sheetXML)
	}
	rb, err := LoadInputItems(xlsxPath)
	if err != nil {
		t.Fatalf("LoadInputItems typed xlsx: %v", err)
	}
	rbJSON, _ := json.Marshal(rb)
	if !strings.Contains(string(rbJSON), `"qps":"14200"`) || !strings.Contains(string(rbJSON), `"healthy":"true"`) || !strings.Contains(string(rbJSON), `"healthy":"false"`) {
		t.Fatalf("typed xlsx roundtrip mismatch: %s", string(rbJSON))
	}
}
