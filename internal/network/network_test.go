package network

import (
	"archive/zip"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrivacyScrubPreservesBigOrderIDs(t *testing.T) {
	raw := `{"order_id":900719925474099312,"authorization":"Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig","email":"alice@example.com","price":49.9}`
	parsed, err := ParseJSONPreserveBigInt(raw)
	if err != nil {
		t.Fatalf("ParseJSONPreserveBigInt: %v", err)
	}
	scrubbed, _ := Scrub(parsed, 1000)
	out := scrubbed.(map[string]any)
	if out["order_id"] != "900719925474099312" {
		t.Fatalf("18-digit order_id should be preserved as exact string, got %#v", out["order_id"])
	}
	if out["authorization"] != "[redacted]" {
		t.Fatalf("authorization must be redacted, got %v", out["authorization"])
	}
	if out["email"] != "[redacted]" {
		t.Fatalf("email must be redacted, got %v", out["email"])
	}
	if out["price"] != 49.9 {
		t.Fatalf("price must be preserved, got %v", out["price"])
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
