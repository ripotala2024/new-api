package balance

import (
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/xuri/excelize/v2"
)

// ImportRow 是导入的一行（对齐 balance_target 列）。
type ImportRow struct {
	Name      string  `json:"name"`
	BaseURL   string  `json:"base_url"`
	SK        string  `json:"sk"`
	Threshold float64 `json:"threshold"`
	Enabled   bool    `json:"enabled"`
}

// Preview 是导入预览统计。
type Preview struct {
	Insert int      `json:"insert"`
	Update int      `json:"update"`
	Errors []string `json:"errors"`
}

var importHeader = []string{"name", "base_url", "sk", "threshold", "enabled"}

// parseImportCSV 解析 CSV，校验表头与每行；返回行 + 错误清单。
func parseImportCSV(r io.Reader) ([]ImportRow, []string) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1 // 允许列数不齐，由 parseRecords 逐行校验
	records, err := cr.ReadAll()
	if err != nil {
		return nil, []string{"CSV 解析失败: " + err.Error()}
	}
	return parseTable(records)
}

// parseImportXLSX 解析 xlsx 首个 sheet，复用 headerMatches/parseRecords。
func parseImportXLSX(r io.Reader) ([]ImportRow, []string) {
	f, err := excelize.OpenReader(r)
	if err != nil {
		return nil, []string{"xlsx 解析失败: " + err.Error()}
	}
	defer f.Close()
	sheets := f.GetSheetList()
	if len(sheets) == 0 {
		return nil, []string{"空文件"}
	}
	records, err := f.GetRows(sheets[0])
	if err != nil {
		return nil, []string{"xlsx 读取失败: " + err.Error()}
	}
	return parseTable(records)
}

// parseTable 是 CSV/xlsx 共用的表格 → 行解析：校验表头后交给 parseRecords。
func parseTable(records [][]string) ([]ImportRow, []string) {
	if len(records) == 0 {
		return nil, []string{"空文件"}
	}
	if !headerMatches(records[0]) {
		return nil, []string{fmt.Sprintf("表头必须为: %s", strings.Join(importHeader, ","))}
	}
	return parseRecords(records[1:])
}

func headerMatches(h []string) bool {
	if len(h) < len(importHeader) {
		return false
	}
	for i, want := range importHeader {
		if strings.TrimSpace(strings.ToLower(h[i])) != want {
			return false
		}
	}
	return true
}

func parseRecords(recs [][]string) ([]ImportRow, []string) {
	var rows []ImportRow
	var errs []string
	for i, rec := range recs {
		if len(rec) < 5 {
			errs = append(errs, fmt.Sprintf("第 %d 行列数不足", i+2))
			continue
		}
		th, _ := strconv.ParseFloat(strings.TrimSpace(rec[3]), 64)
		en := strings.TrimSpace(rec[4]) == "1" || strings.EqualFold(strings.TrimSpace(rec[4]), "true")
		name := strings.TrimSpace(rec[0])
		if name == "" {
			errs = append(errs, fmt.Sprintf("第 %d 行 name 为空", i+2))
			continue
		}
		rows = append(rows, ImportRow{
			Name: name, BaseURL: strings.TrimSpace(rec[1]),
			SK: strings.TrimSpace(rec[2]), Threshold: th, Enabled: en,
		})
	}
	return rows, errs
}

// diffPreview 按已存在 name 集合统计新增/更新。
func diffPreview(rows []ImportRow, existing map[string]bool) Preview {
	var p Preview
	for _, r := range rows {
		if existing[r.Name] {
			p.Update++
		} else {
			p.Insert++
		}
	}
	return p
}

// maskSK 把 SK 打码为「****尾4位」，不足 4 位返回 "****"，空串返回空。
// 预览响应只回显打码值，绝不返回明文 SK。
func maskSK(sk string) string {
	if sk == "" {
		return ""
	}
	r := []rune(sk)
	if len(r) < 4 {
		return "****"
	}
	return "****" + string(r[len(r)-4:])
}

// importTemplateCSV 返回空模板 CSV 内容（仅表头）。
func importTemplateCSV() []byte {
	return []byte(strings.Join(importHeader, ",") + "\n")
}

// importTemplateXLSX 返回空模板 xlsx 内容（首行表头）。
func importTemplateXLSX() ([]byte, error) {
	f := excelize.NewFile()
	defer f.Close()
	sheet := f.GetSheetName(0)
	for i, h := range importHeader {
		cell, err := excelize.CoordinatesToCellName(i+1, 1)
		if err != nil {
			return nil, err
		}
		if err := f.SetCellValue(sheet, cell, h); err != nil {
			return nil, err
		}
	}
	buf, err := f.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
