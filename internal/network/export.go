package network

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/Xichun123/browserctl/internal/contract"
)

func WriteExclusive(path string, content []byte) (map[string]any, error) {
	out, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if os.IsExist(err) {
			return nil, contract.NewFailure("FILE_EXISTS", "输出路径已存在", "请换用新文件名", map[string]any{"path": out, "dispatched": false})
		}
		return nil, contract.NewFailure("IO_ERROR", "无法写入输出文件: "+err.Error(), "检查目录和文件权限")
	}
	_, werr := f.Write(content)
	cerr := f.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(out)
		return nil, contract.NewFailure("IO_ERROR", "写入输出文件失败", "检查磁盘空间和权限")
	}
	return map[string]any{"path": out, "bytes": len(content)}, nil
}

func CheckExclusivePath(path string) (string, error) {
	out, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(out); err == nil {
		return "", contract.NewFailure("FILE_EXISTS", "输出路径已存在", "请换用新文件名", map[string]any{"path": out, "dispatched": false})
	}
	return out, nil
}

func csvSafeCell(v any) string {
	if v == nil {
		return ""
	}
	var s string
	switch tv := v.(type) {
	case string:
		s = tv
	case float64:
		s = strconv.FormatFloat(tv, 'f', -1, 64)
	case int:
		s = strconv.Itoa(tv)
	case int64:
		s = strconv.FormatInt(tv, 10)
	case bool:
		s = strconv.FormatBool(tv)
	default:
		b, _ := json.Marshal(tv)
		s = string(b)
	}
	if len(s) > 0 && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		s = "'" + s
	}
	return s
}

func formatCSV(rows []map[string]any, columns []string) ([]byte, error) {
	if len(columns) == 0 {
		seen := map[string]bool{}
		for _, r := range rows {
			for k := range r {
				if !seen[k] {
					seen[k] = true
					columns = append(columns, k)
				}
			}
		}
		sort.Strings(columns)
	}
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	if err := w.Write(columns); err != nil {
		return nil, err
	}
	for _, r := range rows {
		rec := make([]string, len(columns))
		for i, col := range columns {
			rec[i] = csvSafeCell(r[col])
		}
		if err := w.Write(rec); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}

func colLetters(idx int) string {
	var b []byte
	for n := idx + 1; n > 0; {
		rem := (n - 1) % 26
		b = append([]byte{byte('A' + rem)}, b...)
		n = (n - 1) / 26
	}
	return string(b)
}

func xmlEscape(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}

func formatXLSX(rows []map[string]any, columns []string) ([]byte, error) {
	cols := columns
	if len(cols) == 0 {
		seen := map[string]bool{}
		for _, r := range rows {
			for k := range r {
				if !seen[k] {
					seen[k] = true
					cols = append(cols, k)
				}
			}
		}
		sort.Strings(cols)
	}
	var sheet strings.Builder
	sheet.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	sheet.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	fmt.Fprintf(&sheet, `<row r="1">`)
	for cIdx, h := range cols {
		fmt.Fprintf(&sheet, `<c r="%s1" t="inlineStr"><is><t>%s</t></is></c>`, colLetters(cIdx), xmlEscape(h))
	}
	sheet.WriteString(`</row>`)
	for i, r := range rows {
		rIdx := i + 2
		fmt.Fprintf(&sheet, `<row r="%d">`, rIdx)
		for cIdx, c := range cols {
			ref := fmt.Sprintf("%s%d", colLetters(cIdx), rIdx)
			v := r[c]
			switch tv := v.(type) {
			case float64:
				if !math.IsNaN(tv) && !math.IsInf(tv, 0) {
					fmt.Fprintf(&sheet, `<c r="%s" t="n"><v>%s</v></c>`, ref, strconv.FormatFloat(tv, 'f', -1, 64))
					continue
				}
			case int:
				fmt.Fprintf(&sheet, `<c r="%s" t="n"><v>%d</v></c>`, ref, tv)
				continue
			case int64:
				fmt.Fprintf(&sheet, `<c r="%s" t="n"><v>%d</v></c>`, ref, tv)
				continue
			case bool:
				bVal := "0"
				if tv {
					bVal = "1"
				}
				fmt.Fprintf(&sheet, `<c r="%s" t="b"><v>%s</v></c>`, ref, bVal)
				continue
			}
			fmt.Fprintf(&sheet, `<c r="%s" t="inlineStr"><is><t>%s</t></is></c>`, ref, xmlEscape(csvSafeCell(v)))
		}
		sheet.WriteString(`</row>`)
	}
	sheet.WriteString(`</sheetData></worksheet>`)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := map[string]string{
		"[Content_Types].xml":        `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/></Types>`,
		"_rels/.rels":                `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`,
		"xl/workbook.xml":            `<?xml version="1.0" encoding="UTF-8"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Data" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/worksheets/sheet1.xml":   sheet.String(),
	}
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write([]byte(body)); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func toMapRows(data any) []map[string]any {
	rows, _ := tabularRowsAndCols(data)
	return rows
}

func isExtractedTableObj(m map[string]any) bool {
	if len(m) != 3 {
		return false
	}
	_, okC := m["columns"].([]any)
	_, okR := m["rows"].([]any)
	_, okV := m["values"].([]any)
	return okC && okR && okV
}

func isExtractedListObj(m map[string]any) bool {
	if len(m) != 2 {
		return false
	}
	_, okO := m["ordered"].(bool)
	_, okI := m["items"].([]any)
	return okO && okI
}

// tabularRowsAndCols normalizes extracted data into flat tabular rows + explicit column order for CSV/XLSX.
// HTML tables (`extract table`) and lists (`extract list`) are unwrapped into real data rows instead of JSON blobs.
func tabularRowsAndCols(data any) ([]map[string]any, []string) {
	var arr []any
	if s, ok := data.([]any); ok {
		arr = s
	} else {
		arr = []any{data}
	}
	if len(arr) > 0 {
		allTables := true
		allLists := true
		for _, item := range arr {
			m, ok := item.(map[string]any)
			if !ok {
				allTables = false
				allLists = false
				break
			}
			if !isExtractedTableObj(m) {
				allTables = false
			}
			if !isExtractedListObj(m) {
				allLists = false
			}
		}
		if allTables {
			multi := len(arr) > 1
			var cols []string
			colSeen := map[string]bool{}
			addCol := func(name string) {
				if !colSeen[name] {
					colSeen[name] = true
					cols = append(cols, name)
				}
			}
			if multi {
				addCol("table")
			}
			var out []map[string]any
			for tIdx, item := range arr {
				m := item.(map[string]any)
				rawCols, _ := m["columns"].([]any)
				rawRows, _ := m["rows"].([]any)
				maxW := len(rawCols)
				for _, rr := range rawRows {
					if cells, ok := rr.([]any); ok && len(cells) > maxW {
						maxW = len(cells)
					}
				}
				headers := make([]string, maxW)
				localCount := map[string]int{}
				for i := 0; i < maxW; i++ {
					h := ""
					if i < len(rawCols) {
						h = strings.TrimSpace(fmt.Sprint(rawCols[i]))
					}
					if h == "" || h == "<nil>" {
						h = fmt.Sprintf("column%d", i+1)
					}
					localCount[h]++
					if localCount[h] > 1 {
						h = fmt.Sprintf("%s_%d", h, localCount[h])
					}
					headers[i] = h
					addCol(h)
				}
				for _, rr := range rawRows {
					cells, ok := rr.([]any)
					if !ok {
						continue
					}
					rec := make(map[string]any, len(headers)+1)
					if multi {
						rec["table"] = tIdx + 1
					}
					for i, h := range headers {
						if i < len(cells) {
							rec[h] = cells[i]
						} else {
							rec[h] = ""
						}
					}
					out = append(out, rec)
				}
			}
			return out, cols
		}
		if allLists {
			multi := len(arr) > 1
			var cols []string
			if multi {
				cols = []string{"list", "ordered", "index", "item"}
			} else {
				cols = []string{"index", "item"}
			}
			var out []map[string]any
			for lIdx, item := range arr {
				m := item.(map[string]any)
				ordered, _ := m["ordered"].(bool)
				items, _ := m["items"].([]any)
				for i, v := range items {
					rec := map[string]any{"index": i + 1, "item": v}
					if multi {
						rec["list"] = lIdx + 1
						rec["ordered"] = ordered
					}
					out = append(out, rec)
				}
			}
			return out, cols
		}
	}

	rows := make([]map[string]any, 0, len(arr))
	for _, item := range arr {
		if m, ok := item.(map[string]any); ok {
			rows = append(rows, m)
		} else {
			rows = append(rows, map[string]any{"value": item})
		}
	}
	return rows, nil
}

func describeExportShape(format string, data any, rowCount int) string {
	switch format {
	case "csv", "xlsx":
		rows, cols := tabularRowsAndCols(data)
		if len(cols) == 0 {
			cols = mapKeysSorted(rows)
		}
		if len(cols) > 0 {
			return fmt.Sprintf("%s[%d] cols=[%s]", format, len(rows), strings.Join(cols, ","))
		}
		return fmt.Sprintf("%s[%d]", format, len(rows))
	case "txt":
		if s, ok := data.(string); ok {
			return fmt.Sprintf("text (%d bytes)", len(s))
		}
		return "text"
	default:
		if arr, ok := data.([]any); ok {
			if len(arr) > 0 {
				if m, ok := arr[0].(map[string]any); ok {
					return fmt.Sprintf("array[%d] keys=[%s]", len(arr), strings.Join(keysOfMap(m, 10), ","))
				}
			}
			return fmt.Sprintf("array[%d]", len(arr))
		}
		if rows, ok := data.([]map[string]any); ok {
			cols := mapKeysSorted(rows)
			if len(cols) > 0 {
				return fmt.Sprintf("array[%d] keys=[%s]", len(rows), strings.Join(cols, ","))
			}
			return fmt.Sprintf("array[%d]", len(rows))
		}
		if m, ok := data.(map[string]any); ok {
			return fmt.Sprintf("object keys=[%s]", strings.Join(keysOfMap(m, 10), ","))
		}
		if rowCount > 0 {
			return fmt.Sprintf("json[%d]", rowCount)
		}
		return "json"
	}
}

func keysOfMap(m map[string]any, maxK int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) > maxK {
		keys = keys[:maxK]
	}
	return keys
}

func mapKeysSorted(rows []map[string]any) []string {
	if len(rows) == 0 {
		return nil
	}
	return keysOfMap(rows[0], 12)
}

func WriteDataFile(path string, data any, pretty bool) (map[string]any, error) {
	ext := strings.ToLower(filepath.Ext(path))
	var raw []byte
	var err error
	var rows []map[string]any
	switch ext {
	case ".json":
		if pretty {
			raw, err = json.MarshalIndent(data, "", "  ")
		} else {
			raw, err = json.Marshal(data)
		}
		raw = append(raw, '\n')
	case ".csv":
		var cols []string
		rows, cols = tabularRowsAndCols(data)
		raw, err = formatCSV(rows, cols)
	case ".xlsx":
		var cols []string
		rows, cols = tabularRowsAndCols(data)
		raw, err = formatXLSX(rows, cols)
	default:
		return nil, contract.UsageField("extract", "--out", ".json | .csv | .xlsx", "不支持的输出格式", nil)
	}
	if err != nil {
		return nil, err
	}
	info, err := WriteExclusive(path, raw)
	if err != nil {
		return nil, err
	}
	fmtName := strings.TrimPrefix(ext, ".")
	info["format"] = fmtName
	info["shape"] = describeExportShape(fmtName, data, len(rows))
	return info, nil
}

func SaveBody(path string, value any, isJSON bool) (map[string]any, error) {
	ext := strings.ToLower(filepath.Ext(path))
	var raw []byte
	var err error
	var rows []map[string]any
	switch ext {
	case ".txt":
		if s, ok := value.(string); ok {
			raw = []byte(s)
		} else {
			raw, err = json.Marshal(value)
		}
	case ".json":
		raw, err = json.MarshalIndent(value, "", "  ")
		raw = append(raw, '\n')
	case ".csv", ".xlsx":
		arr, ok := value.([]any)
		if !ok {
			return nil, contract.NewFailure("INVALID_FORMAT", "导出 CSV/XLSX 需要 JSON 对象数组", "用 --path 选择对象数组字段，或改存为 .json")
		}
		rows = make([]map[string]any, 0, len(arr))
		for _, item := range arr {
			m, ok := item.(map[string]any)
			if !ok {
				return nil, contract.NewFailure("INVALID_FORMAT", "导出 CSV/XLSX 需要 JSON 对象数组", "改存为 .json")
			}
			rows = append(rows, m)
		}
		if ext == ".xlsx" {
			raw, err = formatXLSX(rows, nil)
		} else {
			raw, err = formatCSV(rows, nil)
		}
	default:
		return nil, contract.UsageField("network", "--out", ".json | .csv | .xlsx | .txt", "不支持的保存格式", nil)
	}
	if err != nil {
		return nil, err
	}
	info, err := WriteExclusive(path, raw)
	if err != nil {
		return nil, err
	}
	fmtName := strings.TrimPrefix(ext, ".")
	info["format"] = fmtName
	info["shape"] = describeExportShape(fmtName, value, len(rows))
	return info, nil
}

func ExportTrace(path string, items []map[string]any) (map[string]any, error) {
	summaries := make([]map[string]any, 0, len(items))
	for _, r := range items {
		summaries = append(summaries, map[string]any{
			"id":         r["id"],
			"url":        SafeURL(strVal(r["url"]), true),
			"method":     r["method"],
			"status":     r["status"],
			"type":       r["type"],
			"mime":       r["mime"],
			"bytes":      r["bytes"],
			"durationMs": r["durationMs"],
			"error":      r["error"],
		})
	}
	ext := strings.ToLower(filepath.Ext(path))
	var raw []byte
	var err error
	switch ext {
	case ".json":
		raw, err = json.MarshalIndent(summaries, "", "  ")
		raw = append(raw, '\n')
	case ".csv":
		raw, err = formatCSV(summaries, []string{"id", "method", "status", "type", "mime", "bytes", "durationMs", "error", "url"})
	case ".har":
		entries := make([]map[string]any, 0, len(summaries))
		for _, s := range summaries {
			dur, _ := s["durationMs"].(float64)
			entries = append(entries, map[string]any{
				"startedDateTime": "1970-01-01T00:00:00.000Z",
				"time":            dur,
				"request": map[string]any{
					"method":      s["method"],
					"url":         s["url"],
					"httpVersion": "HTTP/1.1",
					"headers":     []any{},
					"queryString": []any{},
					"cookies":     []any{},
					"headersSize": -1,
					"bodySize":    -1,
				},
				"response": map[string]any{
					"status":      s["status"],
					"statusText":  "",
					"httpVersion": "HTTP/1.1",
					"headers":     []any{},
					"cookies":     []any{},
					"content":     map[string]any{"size": s["bytes"], "mimeType": s["mime"]},
					"redirectURL": "",
					"headersSize": -1,
					"bodySize":    s["bytes"],
				},
				"cache":   map[string]any{},
				"timings": map[string]any{"send": 0, "wait": dur, "receive": 0},
			})
		}
		harObj := map[string]any{
			"log": map[string]any{
				"version": "1.2",
				"creator": map[string]any{"name": "browserctl", "version": contract.CLIVersion},
				"entries": entries,
			},
		}
		raw, err = json.MarshalIndent(harObj, "", "  ")
		raw = append(raw, '\n')
	default:
		return nil, contract.UsageField("network", "file", ".har | .json | .csv", "不支持的导出格式", nil)
	}
	if err != nil {
		return nil, err
	}
	info, err := WriteExclusive(path, raw)
	if err != nil {
		return nil, err
	}
	info["count"] = len(summaries)
	info["format"] = strings.TrimPrefix(ext, ".")
	return info, nil
}

// LoadInputItems loads bulk items from .json, .csv, .xlsx, or .txt without shelling out to `unzip`!
func LoadInputItems(path string) ([]any, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	ext := strings.ToLower(filepath.Ext(abs))
	if ext == ".xlsx" {
		return readXLSX(abs)
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return nil, contract.NewFailure("NOT_FOUND", "无法读取输入文件: "+err.Error(), "检查 --input 路径")
	}
	switch ext {
	case ".json":
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, contract.UsageField("bulk", "--input", "valid JSON", "JSON 输入解析失败", nil)
		}
		if arr, ok := v.([]any); ok {
			return arr, nil
		}
		if m, ok := v.(map[string]any); ok {
			for _, k := range []string{"items", "rows", "data"} {
				if arr, ok := m[k].([]any); ok {
					return arr, nil
				}
			}
		}
		return []any{v}, nil
	case ".csv":
		r := csv.NewReader(bytes.NewReader(raw))
		recs, err := r.ReadAll()
		if err != nil {
			return nil, contract.UsageField("bulk", "--input", "valid CSV", "CSV 解析失败", nil)
		}
		if len(recs) == 0 {
			return []any{}, nil
		}
		headers := recs[0]
		out := make([]any, 0, len(recs)-1)
		for _, rec := range recs[1:] {
			obj := map[string]any{}
			for i, h := range headers {
				k := h
				if k == "" {
					k = fmt.Sprintf("column%d", i+1)
				}
				if i < len(rec) {
					obj[k] = rec[i]
				} else {
					obj[k] = ""
				}
			}
			out = append(out, obj)
		}
		return out, nil
	default:
		lines := strings.Split(string(raw), "\n")
		out := make([]any, 0, len(lines))
		for _, l := range lines {
			l = strings.TrimSpace(l)
			if l != "" {
				out = append(out, l)
			}
		}
		return out, nil
	}
}

func readXLSX(path string) ([]any, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, contract.NewFailure("FILE_READ_FAILED", "无法打开 XLSX 文件", "检查文件格式")
	}
	defer zr.Close()
	readZipFile := func(name string) ([]byte, error) {
		for _, f := range zr.File {
			if f.Name == name {
				rc, err := f.Open()
				if err != nil {
					return nil, err
				}
				defer rc.Close()
				return io.ReadAll(io.LimitReader(rc, 16*1024*1024))
			}
		}
		return nil, os.ErrNotExist
	}
	var shared []string
	if sb, err := readZipFile("xl/sharedStrings.xml"); err == nil {
		var sst struct {
			SI []struct {
				T string `xml:"t"`
			} `xml:"si"`
		}
		if xml.Unmarshal(sb, &sst) == nil {
			for _, si := range sst.SI {
				shared = append(shared, si.T)
			}
		}
	}
	sheetBytes, err := readZipFile("xl/worksheets/sheet1.xml")
	if err != nil {
		return nil, contract.NewFailure("FILE_READ_FAILED", "XLSX 缺少 sheet1.xml", "")
	}
	var ws struct {
		Rows []struct {
			Cells []struct {
				T  string `xml:"t,attr"`
				V  string `xml:"v"`
				IS struct {
					T string `xml:"t"`
				} `xml:"is"`
			} `xml:"c"`
		} `xml:"sheetData>row"`
	}
	if err := xml.Unmarshal(sheetBytes, &ws); err != nil {
		return nil, contract.NewFailure("FILE_READ_FAILED", "XLSX 解析失败", "")
	}
	if len(ws.Rows) == 0 {
		return []any{}, nil
	}
	cellVal := func(t, v, ist string) string {
		if t == "s" {
			if idx, err := strconv.Atoi(v); err == nil && idx >= 0 && idx < len(shared) {
				return shared[idx]
			}
		}
		if t == "b" {
			if v == "1" {
				return "true"
			}
			return "false"
		}
		if ist != "" {
			return ist
		}
		return v
	}
	headers := make([]string, len(ws.Rows[0].Cells))
	for i, c := range ws.Rows[0].Cells {
		headers[i] = cellVal(c.T, c.V, c.IS.T)
	}
	out := make([]any, 0, len(ws.Rows)-1)
	for _, r := range ws.Rows[1:] {
		obj := map[string]any{}
		for i, h := range headers {
			k := h
			if k == "" {
				k = fmt.Sprintf("column%d", i+1)
			}
			val := ""
			if i < len(r.Cells) {
				val = cellVal(r.Cells[i].T, r.Cells[i].V, r.Cells[i].IS.T)
			}
			obj[k] = val
		}
		out = append(out, obj)
	}
	return out, nil
}
