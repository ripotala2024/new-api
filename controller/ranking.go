package controller

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// 排行查询并发信号量
var rankingSemaphore chan struct{}

func init() {
	rankingSemaphore = make(chan struct{}, common.RankingMaxConcurrent)
}

func acquireRankingSemaphore() bool {
	select {
	case rankingSemaphore <- struct{}{}:
		return true
	default:
		return false
	}
}

func releaseRankingSemaphore() {
	<-rankingSemaphore
}

// parseRankingDate 解析排行查询的时间参数，兼容两种精度。
//
// 返回的 dateOnly 标志用于区分语义：纯日期 YYYY-MM-DD 表示「这一天」，
// 由调用方决定展开成 00:00:00 还是 23:59:59；带时间的
// YYYY-MM-DD HH:mm:ss 按字面值使用，不做任何补偏。
func parseRankingDate(field, v string, loc *time.Location) (t time.Time, dateOnly bool, err error) {
	if t, err = time.ParseInLocation("2006-01-02 15:04:05", v, loc); err == nil {
		return t, false, nil
	}
	if t, err = time.ParseInLocation("2006-01-02", v, loc); err == nil {
		return t, true, nil
	}
	return time.Time{}, false, fmt.Errorf("invalid %s: expected YYYY-MM-DD or YYYY-MM-DD HH:mm:ss", field)
}

// parsePeriodToTimeRange 将 period 参数转换为 Unix 时间戳范围
func parsePeriodToTimeRange(period, startDate, endDate string) (int64, int64) {
	now := time.Now()
	var start time.Time
	end := now

	switch period {
	case "today":
		start = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	case "week":
		weekday := int(now.Weekday())
		if weekday == 0 {
			weekday = 7
		}
		start = time.Date(now.Year(), now.Month(), now.Day()-weekday+1, 0, 0, 0, 0, now.Location())
	case "month":
		start = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	case "last7":
		start = now.AddDate(0, 0, -7)
	case "last30":
		start = now.AddDate(0, 0, -30)
	case "last90":
		start = now.AddDate(0, 0, -90)
	case "last180":
		start = now.AddDate(0, 0, -180)
	case "all":
		return 0, 0
	case "custom":
		// 解析失败时保持 start 为零值会让 start.Unix() 变成大负数，
		// 等价于放开成全量扫描。因此非法格式一律退化到「今日」而非静默放行。
		start = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		if startDate != "" {
			if t, _, err := parseRankingDate("start_date", startDate, now.Location()); err == nil {
				start = t
			}
		}
		if endDate != "" {
			if t, dateOnly, err := parseRankingDate("end_date", endDate, now.Location()); err == nil {
				if dateOnly {
					// 纯日期表示该日全天，展开到 23:59:59，保持旧客户端语义不变
					end = t.Add(24*time.Hour - time.Second)
				} else {
					// 秒级精度按字面值使用，不再隐式补到当日末尾
					end = t
				}
			}
		}
	default:
		start = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	}

	return start.Unix(), end.Unix()
}

// parseLimit 解析并校验 limit 参数。
//
// limit=0 表示 Top「不限」：不做 LIMIT 截断，返回当前筛选条件下的全部聚合行。
// 扫描量仍由时间范围、RankingQueryTimeout 与 RankingMaxConcurrent 约束，
// 与 Top 50/100/200 走同一条查询路径。
func parseLimit(c *gin.Context) int {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	switch limit {
	case 0, 50, 100, 200:
		return limit
	default:
		return 50
	}
}

// parsePage 解析页码参数（从 1 开始，0 表示不分页）
func parsePage(c *gin.Context) int {
	page, _ := strconv.Atoi(c.Query("page"))
	if page < 0 {
		page = 0
	}
	return page
}

// parsePageSize 解析每页大小参数（默认 50，最大 100）
func parsePageSize(c *gin.Context) int {
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "50"))
	if pageSize <= 0 {
		pageSize = 50
	}
	if pageSize > 100 {
		pageSize = 100
	}
	return pageSize
}

// parsePagedTimeRange 解析并强校验分页模式下的时间范围。
//
// 分页会翻多页、且每页可能再叠加一次模型明细查询，因此必须把扫描量钉死在
// 单日内：既避免 period 缺省/非法值静默退化成全量扫描，也保证 total 与
// 各页顺序在整个翻页过程中对应同一个固定区间。
//
// 约束：start_date/end_date 必填，格式 YYYY-MM-DD 或 YYYY-MM-DD HH:mm:ss；
// 起始必须是 00:00:00，跨度不得超过一天。结束允许 23:59:59 或次日 00:00:00
// 两种写法，但统一归一到当日 23:59:59 —— 否则闭区间下相邻两天会把零点整
// 那一秒的日志各计一次，客户按天翻页汇总时出现重复计数。
func parsePagedTimeRange(c *gin.Context) (int64, int64, error) {
	startDate := strings.TrimSpace(c.Query("start_date"))
	endDate := strings.TrimSpace(c.Query("end_date"))
	if startDate == "" || endDate == "" {
		return 0, 0, fmt.Errorf("start_date and end_date are required when page is specified")
	}

	loc := time.Now().Location()
	// dateOnly 用于区分两种 end_date 语义：纯日期 YYYY-MM-DD 表示"该日全天"，
	// 而显式 00:00:00 才被视为边界时刻。否则 start=08-19&end=08-20 这种
	// 跨两天的请求会被误当成 08-19 单日放行。
	start, _, err := parseRankingDate("start_date", startDate, loc)
	if err != nil {
		return 0, 0, err
	}
	end, endDateOnly, err := parseRankingDate("end_date", endDate, loc)
	if err != nil {
		return 0, 0, err
	}

	dayStart := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, loc)
	if !start.Equal(dayStart) {
		return 0, 0, fmt.Errorf("start_date must be at 00:00:00")
	}

	nextDayStart := dayStart.AddDate(0, 0, 1)
	dayEnd := nextDayStart.Add(-time.Second) // 当日 23:59:59
	if endDateOnly {
		// 纯日期表示该日全天，展开到 23:59:59
		end = time.Date(end.Year(), end.Month(), end.Day(), 23, 59, 59, 0, loc)
	} else if end.Equal(nextDayStart) {
		// 显式次日 00:00:00 归一到 23:59:59，避免相邻两天重复计入零点整那一秒
		end = dayEnd
	}

	if !end.After(start) {
		return 0, 0, fmt.Errorf("end_date must be after start_date")
	}
	if end.After(dayEnd) {
		return 0, 0, fmt.Errorf("time range must not exceed one day: use %s 00:00:00 to %s 23:59:59",
			dayStart.Format("2006-01-02"), dayStart.Format("2006-01-02"))
	}

	return start.Unix(), end.Unix(), nil
}

// validAdminScopes 管理员可用的 scope
var validAdminScopes = map[string]bool{
	"user": true, "token": true, "group": true, "model": true, "channel": true,
}

// validUserScopes 普通用户可用的 scope
var validUserScopes = map[string]bool{
	"token": true, "group": true, "model": true,
}

// GetRanking 管理员排行榜
func GetRanking(c *gin.Context) {
	scope := c.Query("scope")
	if !validAdminScopes[scope] {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid scope"})
		return
	}

	// 并发控制
	if !acquireRankingSemaphore() {
		c.JSON(http.StatusTooManyRequests, gin.H{"success": false, "message": "ranking query is busy, please try again later"})
		return
	}
	defer releaseRankingSemaphore()

	period := c.DefaultQuery("period", "today")
	startDate := c.Query("start_date")
	endDate := c.Query("end_date")
	includeModels := c.Query("include_models") == "true"
	username := strings.TrimSpace(c.Query("username"))

	// 分页参数
	page := parsePage(c)
	var limit, offset int
	var startTime, endTime int64
	if page > 0 {
		// 分页模式：时间范围必填且限定单日，避免翻页放大扫描量
		var err error
		startTime, endTime, err = parsePagedTimeRange(c)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
			return
		}
		pageSize := parsePageSize(c)
		limit = pageSize
		offset = (page - 1) * pageSize
	} else {
		// 传统模式
		limit = parseLimit(c)
		offset = 0
		startTime, endTime = parsePeriodToTimeRange(period, startDate, endDate)
		// "全部"时检查行数，超阈值自动回退到近180天
		if period == "all" {
			startTime, endTime = checkAndFallbackTimeRange(startTime, endTime)
		}
	}

	items, total, err := model.GetRankingWithCache(scope, period, startDate, endDate, startTime, endTime, 0, username, limit, offset, includeModels, page > 0)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": err.Error()})
		return
	}

	response := gin.H{
		"success": true,
		"data":    items,
	}

	// 分页模式返回分页信息
	if page > 0 {
		totalPages := (total + limit - 1) / limit
		response["pagination"] = gin.H{
			"page":        page,
			"page_size":   limit,
			"total":       total,
			"total_pages": totalPages,
		}
	}

	c.JSON(http.StatusOK, response)
}

// GetSelfRanking 用户排行榜（仅自己的数据）
func GetSelfRanking(c *gin.Context) {
	scope := c.Query("scope")
	if !validUserScopes[scope] {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid scope"})
		return
	}

	// 并发控制
	if !acquireRankingSemaphore() {
		c.JSON(http.StatusTooManyRequests, gin.H{"success": false, "message": "ranking query is busy, please try again later"})
		return
	}
	defer releaseRankingSemaphore()

	userId := c.GetInt("id")
	period := c.DefaultQuery("period", "today")
	startDate := c.Query("start_date")
	endDate := c.Query("end_date")
	includeModels := c.Query("include_models") == "true"

	// 分页参数
	page := parsePage(c)
	var limit, offset int
	var startTime, endTime int64
	if page > 0 {
		// 分页模式：时间范围必填且限定单日，避免翻页放大扫描量
		var err error
		startTime, endTime, err = parsePagedTimeRange(c)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
			return
		}
		pageSize := parsePageSize(c)
		limit = pageSize
		offset = (page - 1) * pageSize
	} else {
		// 传统模式
		limit = parseLimit(c)
		offset = 0
		startTime, endTime = parsePeriodToTimeRange(period, startDate, endDate)
	}

	// 恒传空 username：普通用户只能看自己的数据，范围已由 userId 限定。
	// 接受客户端传来的 username 会让普通用户能窥探他人排行。
	items, total, err := model.GetRankingWithCache(scope, period, startDate, endDate, startTime, endTime, userId, "", limit, offset, includeModels, page > 0)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": err.Error()})
		return
	}

	response := gin.H{
		"success": true,
		"data":    items,
	}

	// 分页模式返回分页信息
	if page > 0 {
		totalPages := (total + limit - 1) / limit
		response["pagination"] = gin.H{
			"page":        page,
			"page_size":   limit,
			"total":       total,
			"total_pages": totalPages,
		}
	}

	c.JSON(http.StatusOK, response)
}

// checkAndFallbackTimeRange 检查日志行数，超阈值自动回退到近180天
func checkAndFallbackTimeRange(startTime, endTime int64) (int64, int64) {
	var count int64
	model.LOG_DB.Table("logs").Where("type IN (2, 5)").Count(&count)
	if count > int64(common.RankingMaxRows) {
		common.SysLog(fmt.Sprintf("ranking: logs count %d exceeds threshold %d, falling back to last 180 days", count, common.RankingMaxRows))
		return time.Now().AddDate(0, 0, -180).Unix(), time.Now().Unix()
	}
	return startTime, endTime
}
