package controller

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// validRankingExportScopes 限定支持导出的维度。
// 用户排行按用户分组，页面「搜索名称」已等价于用户名筛选，导出无额外价值，
// 故显式拒绝而非静默返回空文件。
var validRankingExportScopes = map[string]bool{
	"token":   true,
	"group":   true,
	"model":   true,
	"channel": true,
}

// rankingExportIdentityCols 各维度导出的前置标识列表头。
// channel 维度带上 ID：渠道名称允许重复，且页面同样以 ID + 名称两列展示。
var rankingExportIdentityCols = map[string][]string{
	"token":   {"令牌名称", "所属用户", "分组"},
	"group":   {"分组名称"},
	"model":   {"模型名称"},
	"channel": {"渠道ID", "渠道名称"},
}

// buildRankingExportRows 生成排行导出的表头与数据行。
//
// 与 controller 解耦以便单测覆盖：金额列的折算口径必须与页面一致，
// 这是最容易出错也最需要锁定的部分。
// 即使 items 为空也返回表头，避免导出一个没有列名的空文件。
//
// username 为页面上的用户名筛选值。除 token 外的维度都不按用户分组，用户信息
// 只体现在过滤条件里，导出后无从判断数据归属；筛选生效时补一列「所属用户」
// 回填该值（精确匹配，故全部行都属于同一用户）。token 维度本身已有该列，
// 不重复添加。
func buildRankingExportRows(scope string, items []*model.RankingItem, symbol string, rate float64, displayType string, username string) ([]string, [][]string) {
	amount := func(quota float64) string {
		return formatAmountForExport(quota/common.QuotaPerUnit, symbol, rate, displayType)
	}

	withUserCol := scope != "token" && username != ""

	header := append([]string{}, rankingExportIdentityCols[scope]...)
	if withUserCol {
		header = append(header, "所属用户")
	}
	header = append(header, "消耗金额", "原价金额", "总Token")

	rows := make([][]string, 0, len(items))
	for _, it := range items {
		var row []string
		switch scope {
		case "token":
			row = []string{it.Name, it.UserName, it.Group}
		case "channel":
			row = []string{strconv.Itoa(it.ID), it.Name}
		default:
			row = []string{it.Name}
		}
		if withUserCol {
			row = append(row, username)
		}
		row = append(row,
			amount(float64(it.Quota)), amount(it.OriginalQuota),
			strconv.FormatInt(it.TotalTokens, 10),
		)
		rows = append(rows, row)
	}
	return header, rows
}

// ExportRankingCSV 导出当前筛选条件下的排行数据。
//
// 导出恒为全量（limit=0），不受页面 Top 档位截断——用户点导出是想拿到完整数据，
// 而非屏幕上那 50 行。扫描量仍由时间范围与既有的查询超时/并发上限约束。
//
// 不走缓存：导出是低频操作，且 limit=0 的结果集通常远大于页面查询，
// 写入 Redis 意义不大还会挤占缓存空间。
func ExportRankingCSV(c *gin.Context) {
	scope := c.Query("scope")
	if !validRankingExportScopes[scope] {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "该维度不支持导出",
		})
		return
	}

	// 与查询接口共用信号量：导出是 limit=0 的全量扫描，比页面查询更重，
	// 不设限会和页面查询争数据库资源。
	// 放在 scope 校验之后，避免非法请求白占一个并发额度。
	if !acquireRankingSemaphore() {
		c.JSON(http.StatusTooManyRequests, gin.H{
			"success": false,
			"message": "ranking query is busy, please try again later",
		})
		return
	}
	defer releaseRankingSemaphore()

	period := c.DefaultQuery("period", "today")
	startDate := c.Query("start_date")
	endDate := c.Query("end_date")
	username := strings.TrimSpace(c.Query("username"))

	startTime, endTime := parsePeriodToTimeRange(period, startDate, endDate)
	if period == "all" {
		startTime, endTime = checkAndFallbackTimeRange(startTime, endTime)
	}

	// limit=0：导出当前筛选条件下的全部聚合行。
	// channel 维度的主查询只出 channel_id，名称需另查 channels 表回填，
	// 否则导出的「渠道名称」列会全为空。
	var items []*model.RankingItem
	var err error
	if scope == "channel" {
		items, _, err = model.GetRankingWithChannelNames(startTime, endTime, username, 0, 0, false)
	} else {
		items, _, err = model.GetRanking(scope, startTime, endTime, 0, username, 0, 0, false)
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}

	symbol, rate, displayType := getExportCurrencyConfig()
	header, rows := buildRankingExportRows(scope, items, symbol, rate, displayType, username)

	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=ranking_%s_export.csv", scope))
	// UTF-8 BOM：否则 Excel 打开中文表头会乱码
	_, _ = c.Writer.Write([]byte{0xEF, 0xBB, 0xBF})

	writer := csv.NewWriter(c.Writer)
	defer writer.Flush()

	_ = writer.Write(header)
	for _, row := range rows {
		_ = writer.Write(row)
	}
}
