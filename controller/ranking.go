package controller

import (
	"fmt"
	"net/http"
	"strconv"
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
		if startDate != "" {
			if t, err := time.ParseInLocation("2006-01-02", startDate, now.Location()); err == nil {
				start = t
			}
		}
		if endDate != "" {
			if t, err := time.ParseInLocation("2006-01-02", endDate, now.Location()); err == nil {
				end = t.Add(24*time.Hour - time.Second)
			}
		}
	default:
		start = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	}

	return start.Unix(), end.Unix()
}

// parseLimit 解析并校验 limit 参数
func parseLimit(c *gin.Context) int {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if limit != 50 && limit != 100 && limit != 200 {
		limit = 50
	}
	return limit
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
	limit := parseLimit(c)

	startTime, endTime := parsePeriodToTimeRange(period, startDate, endDate)

	// "全部"时检查行数，超阈值自动回退到近180天
	if period == "all" {
		startTime, endTime = checkAndFallbackTimeRange(startTime, endTime)
	}

	items, err := model.GetRankingWithCache(scope, period, startDate, endDate, startTime, endTime, 0, limit)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    items,
	})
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
	limit := parseLimit(c)

	startTime, endTime := parsePeriodToTimeRange(period, startDate, endDate)

	items, err := model.GetRankingWithCache(scope, period, startDate, endDate, startTime, endTime, userId, limit)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    items,
	})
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
