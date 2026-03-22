package model

import (
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const rankingCacheTTL = 5 * time.Minute

// buildRankingCacheKey 构建缓存键
func buildRankingCacheKey(scope, period, startDate, endDate string, userId, limit int) string {
	return fmt.Sprintf("ranking:%s:%s:%s:%s:%d:%d", scope, period, startDate, endDate, userId, limit)
}

// GetRankingWithCache 带缓存的排行榜查询
func GetRankingWithCache(scope, period, startDate, endDate string, startTime, endTime int64, userId, limit int) ([]*RankingItem, error) {
	cacheKey := buildRankingCacheKey(scope, period, startDate, endDate, userId, limit)

	// 1. 尝试读缓存
	if common.RedisEnabled {
		cached, err := common.RedisGet(cacheKey)
		if err == nil && cached != "" {
			var items []*RankingItem
			if err := common.Unmarshal([]byte(cached), &items); err == nil {
				return items, nil
			}
		}
	}

	// 2. 查数据库
	var items []*RankingItem
	var err error
	if scope == "channel" {
		items, err = GetRankingWithChannelNames(startTime, endTime, limit)
	} else {
		items, err = GetRanking(scope, startTime, endTime, userId, limit)
	}
	if err != nil {
		return nil, err
	}

	// 3. 写缓存
	if common.RedisEnabled {
		data, marshalErr := common.Marshal(items)
		if marshalErr == nil {
			_ = common.RedisSet(cacheKey, string(data), rankingCacheTTL)
		}
	}

	return items, nil
}
