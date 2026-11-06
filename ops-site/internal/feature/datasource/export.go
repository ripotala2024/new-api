package datasource

import (
	"strconv"
	"time"

	"github.com/xuri/excelize/v2"
)

// dayTimeStringUpstream 把秒级 unix 转本地时区 YYYY-MM-DD HH:MM:SS（导出用可读时间）。
func dayTimeStringUpstream(sec int64) string {
	return time.Unix(sec, 0).Format("2006-01-02 15:04:05")
}

// exportHeader 是导出表格的列头（业务快照，非导入格式）。
// SK 已打码不入表；base_url 用打码值（rpa 站点 buildTargetView 已明文透出）。
var exportHeader = []string{
	"站点名称", "渠道别名", "站点类型", "币种", "接口地址", "余额", "状态",
	"预警阈值", "今日消耗", "近7日消耗", "本月消耗", "累计消耗",
	"最后检查", "启用", "用户ID", "联系方式", "联系人",
}

// stateLabel 把内部状态码映射为中文（导出可读）。
func stateLabel(s string) string {
	switch s {
	case stateOK:
		return "正常"
	case stateBelow:
		return "低于阈值"
	default:
		return "未知"
	}
}

// siteTypeLabel 把站点类型码映射为可读名。
func siteTypeLabel(t string) string {
	switch t {
	case "rpa":
		return "RPA"
	case "kiro":
		return "kiro 号池"
	case "tinsura":
		return "tinsura 万数"
	case "new-api", "":
		return "new-api"
	default:
		return t
	}
}

// boolLabel 布尔转中文。
func boolLabel(b bool) string {
	if b {
		return "是"
	}
	return "否"
}

// balCell 余额格式化：nil 余额显示空串，其余保留两位小数。
func balCell(v *float64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatFloat(*v, 'f', 2, 64)
}

// numCell 消耗/阈值数值格式化：保留两位小数。
func numCell(v float64) string {
	return strconv.FormatFloat(v, 'f', 2, 64)
}

// exportRow 把单个视图行拍平成导出用的字符串切片（列序与 exportHeader 对齐）。
func exportRow(v upstreamTargetView) []string {
	lastChecked := ""
	if v.LastChecked > 0 {
		lastChecked = dayTimeStringUpstream(v.LastChecked)
	}
	userID := ""
	if v.UserID > 0 {
		userID = strconv.FormatInt(v.UserID, 10)
	}
	return []string{
		v.Name,
		v.Alias,
		siteTypeLabel(v.SiteType),
		v.RPACurrency,
		v.BaseURLMasked,
		balCell(v.Balance),
		stateLabel(v.State),
		numCell(v.Threshold),
		numCell(v.TodayConsumed),
		numCell(v.Last7Consumed),
		numCell(v.MonthConsumed),
		numCell(v.TotalConsumed),
		lastChecked,
		boolLabel(v.Enabled),
		userID,
		v.ContactType,
		v.Contact,
	}
}

// exportXLSX 生成 xlsx（首行表头 + 数据行）。
func exportXLSX(views []upstreamTargetView) ([]byte, error) {
	f := excelize.NewFile()
	defer f.Close()
	sheet := f.GetSheetName(0)
	for i, h := range exportHeader {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		if err := f.SetCellValue(sheet, cell, h); err != nil {
			return nil, err
		}
	}
	for r, v := range views {
		for c, val := range exportRow(v) {
			cell, _ := excelize.CoordinatesToCellName(c+1, r+2)
			if err := f.SetCellValue(sheet, cell, val); err != nil {
				return nil, err
			}
		}
	}
	buf, err := f.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
