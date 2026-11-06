package datasource

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/xuri/excelize/v2"
)

// ImportRow 是导入的一行（对齐 ds_upstream_targets 列）。
// 不含 SK：SK 属敏感字段，导入/导出均不涉及，统一在编辑页手动维护。
type ImportRow struct {
	Name        string `json:"name"`
	BaseURL     string `json:"base_url"`
	SiteType    string `json:"site_type"`    // 站点类型，可从导出文件回读
	RPACurrency string `json:"rpa_currency"` // RPA 站点币种，可从导出文件回读
	// Alias 渠道别名：表头无「渠道别名」列 → nil（保留原别名）；有该列 → 取值（空串=清除别名）。
	Alias       *string `json:"alias"`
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

// importHeader 是模板列头（也是导入必需列的子集）。不含 SK。
var importHeader = []string{"站点名称", "渠道别名", "接口地址", "预警阈值", "启用", "用户ID", "联系方式", "联系人", "开票方式"}

// aliasColumn 是导入表头中渠道别名列的列名（存在与否决定别名是否参与更新）。
const aliasColumn = "渠道别名"

// importRequiredCols 是导入必须出现的列名（其余列如「余额」「状态」等只读列会被忽略）。
// 这样导出的业务快照 xlsx 可直接回导——按列名取值，多余列不影响。
var importRequiredCols = []string{"站点名称", "接口地址", "用户ID"}

// parseImportXLSX 解析 xlsx 首个 sheet，按列名匹配后交给 parseRecords。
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

// parseTable 表格 → 行解析：按列名建立索引后逐行取值。
func parseTable(records [][]string) ([]ImportRow, []string) {
	if len(records) == 0 {
		return nil, []string{"空文件"}
	}
	colIdx := headerIndex(records[0])
	var missing []string
	for _, c := range importRequiredCols {
		if _, ok := colIdx[c]; !ok {
			missing = append(missing, c)
		}
	}
	if len(missing) > 0 {
		return nil, []string{fmt.Sprintf("表头缺少必需列: %s（必需列：%s）",
			strings.Join(missing, "、"), strings.Join(importRequiredCols, "、"))}
	}
	return parseRecords(records[1:], colIdx)
}

// headerIndex 把表头行映射为「列名 → 列序」，列名做 TrimSpace 并忽略大小写。
func headerIndex(h []string) map[string]int {
	m := make(map[string]int, len(h))
	for i, name := range h {
		key := strings.TrimSpace(name)
		if key == "" {
			continue
		}
		// 首次出现优先（避免重复列名覆盖）
		if _, exists := m[key]; !exists {
			m[key] = i
		}
	}
	return m
}

// cellAt 安全取第 rec 行的 col 列（列名经 colIdx 解析），越界返回空串。
func cellAt(rec []string, colIdx map[string]int, name string) string {
	i, ok := colIdx[name]
	if !ok || i >= len(rec) {
		return ""
	}
	return strings.TrimSpace(rec[i])
}

func parseRecords(recs [][]string, colIdx map[string]int) ([]ImportRow, []string) {
	var rows []ImportRow
	var errs []string
	for i, rec := range recs {
		name := cellAt(rec, colIdx, "站点名称")
		if name == "" {
			// 整行空则静默跳过（导出文件末尾可能带空行）
			if isBlankRow(rec) {
				continue
			}
			errs = append(errs, fmt.Sprintf("第 %d 行站点名称为空", i+2))
			continue
		}
		baseURL := cellAt(rec, colIdx, "接口地址")
		if baseURL == "" {
			errs = append(errs, fmt.Sprintf("第 %d 行接口地址为空", i+2))
			continue
		}
		// 导出的 new-api 站点地址是打码值（含 ***）；回导时视为“不修改”，
		// 置空交给 store 的 COALESCE 保留原真实地址，避免把真地址覆盖成打码串。
		if strings.Contains(baseURL, "***") {
			baseURL = ""
		}
		th, _ := strconv.ParseFloat(cellAt(rec, colIdx, "预警阈值"), 64)
		siteType := siteTypeCode(cellAt(rec, colIdx, "站点类型"))
		currency := cellAt(rec, colIdx, "币种")
		enRaw := cellAt(rec, colIdx, "启用")
		en := enRaw == "1" || strings.EqualFold(enRaw, "true") || enRaw == "是"
		// 用户ID 仅 new-api 类型采集余额时用，RPA 站点无需此字段；允许空/0。
		uid, _ := strconv.ParseInt(cellAt(rec, colIdx, "用户ID"), 10, 64)
		if uid < 0 {
			errs = append(errs, fmt.Sprintf("第 %d 行用户ID不合法（须 ≥ 0）", i+2))
			continue
		}
		// 别名只在表头确实带该列时参与更新，避免老模板（无此列）回导时把已设别名清空。
		var alias *string
		if _, hasAlias := colIdx[aliasColumn]; hasAlias {
			a := cellAt(rec, colIdx, aliasColumn)
			alias = &a
		}
		rows = append(rows, ImportRow{
			Name: name, BaseURL: baseURL, SiteType: siteType, RPACurrency: currency,
			Threshold: th, Enabled: en, Alias: alias,
			UserID: uid, ContactType: cellAt(rec, colIdx, "联系方式"),
			Contact: cellAt(rec, colIdx, "联系人"), InvoiceType: cellAt(rec, colIdx, "开票方式"),
		})
	}
	return rows, errs
}

// siteTypeCode 把导出可读标签（RPA / new-api / kiro 号池）或原始码还原为内部类型码。
// 空值返回 ""，由 store 的 normalizeSiteType 兜底为 new-api。
func siteTypeCode(label string) string {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "rpa":
		return "rpa"
	case "new-api", "newapi":
		return "new-api"
	case "kiro", "kiro 号池", "kiro号池":
		return "kiro"
	case "tinsura", "tinsura 万数", "tinsura万数", "万数":
		return "tinsura"
	default:
		return strings.TrimSpace(label)
	}
}

// isBlankRow 判断整行是否全为空白（用于跳过导出文件的尾部空行）。
func isBlankRow(rec []string) bool {
	for _, c := range rec {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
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

var importExample = []string{"示例站", "渠道A", "https://example.com/", "50", "TRUE", "1", "微信", "wxid_xxx", "在线"}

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
