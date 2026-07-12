package datasource

import (
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/xuri/excelize/v2"
)

// ImportRow 是导入的一行（对齐 ds_upstream_targets 列）。
type ImportRow struct {
	Name        string  `json:"name"`
	BaseURL     string  `json:"base_url"`
	SK          string  `json:"sk"`
	Threshold   float64 `json:"threshold"`
	Enabled     bool    `json:"enabled"`
	UserID      int64   `json:"user_id"`
	ContactType string  `json:"contact_type"`
	Contact     string  `json:"contact"`
	InvoiceType string  `json:"invoice_type"`
}

// Preview 是导入预览统计。
type Preview struct {
	Insert int      `json:"insert"`
	Update int      `json:"update"`
	Errors []string `json:"errors"`
}

var importHeader = []string{"站点名称", "接口地址", "SK密钥", "预警阈值", "启用", "用户ID", "联系方式", "联系人", "开票方式"}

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
		if !strings.EqualFold(strings.TrimSpace(h[i]), want) {
			return false
		}
	}
	return true
}

func parseRecords(recs [][]string) ([]ImportRow, []string) {
	var rows []ImportRow
	var errs []string
	for i, rec := range recs {
		if len(rec) < 9 {
			errs = append(errs, fmt.Sprintf("第 %d 行列数不足（需9列）", i+2))
			continue
		}
		name := strings.TrimSpace(rec[0])
		if name == "" {
			errs = append(errs, fmt.Sprintf("第 %d 行站点名称为空", i+2))
			continue
		}
		baseURL := strings.TrimSpace(rec[1])
		if baseURL == "" {
			errs = append(errs, fmt.Sprintf("第 %d 行接口地址为空", i+2))
			continue
		}
		th, _ := strconv.ParseFloat(strings.TrimSpace(rec[3]), 64)
		en := strings.TrimSpace(rec[4]) == "1" || strings.EqualFold(strings.TrimSpace(rec[4]), "true")
		uidStr := strings.TrimSpace(rec[5])
		uid, err := strconv.ParseInt(uidStr, 10, 64)
		if err != nil || uid <= 0 {
			errs = append(errs, fmt.Sprintf("第 %d 行用户ID必须为正整数", i+2))
			continue
		}
		rows = append(rows, ImportRow{
			Name: name, BaseURL: baseURL,
			SK: strings.TrimSpace(rec[2]), Threshold: th, Enabled: en,
			UserID: uid, ContactType: strings.TrimSpace(rec[6]),
			Contact: strings.TrimSpace(rec[7]), InvoiceType: strings.TrimSpace(rec[8]),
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

// maskSKImport 把 SK 打码为「****尾4位」，不足 4 位返回 "****"，空串返回空。
// 预览响应只回显打码值，绝不返回明文 SK。
// 命名区别于 operate_handler.go 的 maskSK（同包已存在同名函数，语义相近但保留尾4位规则不同）。
func maskSKImport(sk string) string {
	if sk == "" {
		return ""
	}
	r := []rune(sk)
	if len(r) < 4 {
		return "****"
	}
	return "****" + string(r[len(r)-4:])
}

var importExample = []string{"示例站", "https://example.com/", "sk-xxx", "50", "TRUE", "1", "微信", "wxid_xxx", "在线"}

// importTemplateCSV 返回模板 CSV（表头+示例行）。
func importTemplateCSV() []byte {
	return []byte(strings.Join(importHeader, ",") + "\n" + strings.Join(importExample, ",") + "\n")
}

// importTemplateXLSX 返回模板 xlsx（表头+示例行）。
func importTemplateXLSX() ([]byte, error) {
	f := excelize.NewFile()
	defer f.Close()
	sheet := f.GetSheetName(0)
	for i, h := range importHeader {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		if err := f.SetCellValue(sheet, cell, h); err != nil {
			return nil, err
		}
	}
	for i, v := range importExample {
		cell, _ := excelize.CoordinatesToCellName(i+1, 2)
		if err := f.SetCellValue(sheet, cell, v); err != nil {
			return nil, err
		}
	}
	buf, err := f.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
