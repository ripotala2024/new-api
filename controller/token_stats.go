package controller

import (
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)

type tokenStatsCacheEntry struct {
	data      *model.TokenStats
	expiredAt time.Time
}

var (
	tokenStatsCache    = sync.Map{}
	tokenStatsCacheTTL = 5 * time.Minute
)

func getTokenStatsFromCache(key string) (*model.TokenStats, bool) {
	val, ok := tokenStatsCache.Load(key)
	if !ok {
		return nil, false
	}
	entry := val.(*tokenStatsCacheEntry)
	if time.Now().After(entry.expiredAt) {
		tokenStatsCache.Delete(key)
		return nil, false
	}
	return entry.data, true
}

func setTokenStatsCache(key string, data *model.TokenStats) {
	tokenStatsCache.Store(key, &tokenStatsCacheEntry{
		data:      data,
		expiredAt: time.Now().Add(tokenStatsCacheTTL),
	})
}

func GetAllTokenStats(c *gin.Context) {
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	username := c.Query("username")

	cacheKey := fmt.Sprintf("token_stats:admin:%s:%d:%d", username, startTimestamp, endTimestamp)
	if cached, ok := getTokenStatsFromCache(cacheKey); ok {
		c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": cached})
		return
	}

	var stats *model.TokenStats
	var err error
	if username != "" {
		stats, err = model.GetTokenStatsByUsername(username, startTimestamp, endTimestamp)
	} else {
		stats, err = model.GetAllTokenStats(startTimestamp, endTimestamp)
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}

	setTokenStatsCache(cacheKey, stats)
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": stats})
}

func GetUserTokenStats(c *gin.Context) {
	userId := c.GetInt("id")
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)

	if startTimestamp > 0 && endTimestamp-startTimestamp > 2592000 {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "时间跨度不能超过 1 个月",
		})
		return
	}

	cacheKey := fmt.Sprintf("token_stats:user:%d:%d:%d", userId, startTimestamp, endTimestamp)
	if cached, ok := getTokenStatsFromCache(cacheKey); ok {
		c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": cached})
		return
	}

	stats, err := model.GetTokenStatsByUserId(userId, startTimestamp, endTimestamp)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	setTokenStatsCache(cacheKey, stats)
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": stats})
}
