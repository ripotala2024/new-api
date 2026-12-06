package model

import (
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const rankingCacheTTL = 5 * time.Minute

// buildRankingCacheKey 构建缓存键
// username 必须计入缓存键：否则不同用户名筛选共用同一条缓存，
// A 的筛选结果会被 B 读到。
func buildRankingCacheKey(scope, period, startDate, endDate string, userId int, username string, limit, offset int, includeModels bool) string {
	return fmt.Sprintf("ranking:%s:%s:%s:%s:%d:%s:%d:%d:%t", scope, period, startDate, endDate, userId, username, limit, offset, includeModels)
}

// GetRankingWithCache 带缓存的排行榜查询
// withCount 为 true 时返回分组总数（分页模式使用）
func GetRankingWithCache(scope, period, startDate, endDate string, startTime, endTime int64, userId int, username string, limit, offset int, includeModels, withCount bool) ([]*RankingItem, int, error) {
	cacheKey := buildRankingCacheKey(scope, period, startDate, endDate, userId, username, limit, offset, includeModels)
	if userId > 0 {
		// Archived rows could enter the legacy self cache. Start a fresh,
		// site-specific namespace for the restricted query.
		cacheKey = fmt.Sprintf("self-local-v2:%q:%t:%s", common.SiteName, withCount, cacheKey)
	}

	// 1. 尝试读缓存
	if common.RedisEnabled {
		cached, err := common.RedisGet(cacheKey)
		if err == nil && cached != "" {
			type CacheData struct {
				Items []*RankingItem `json:"items"`
				Total int            `json:"total"`
			}
			var data CacheData
			if err := common.Unmarshal([]byte(cached), &data); err == nil {
				return data.Items, data.Total, nil
			}
		}
	}

	// 2. 查数据库
	var items []*RankingItem
	var total int
	var err error
	if scope == "channel" && userId == 0 {
		items, total, err = GetRankingWithChannelNames(startTime, endTime, username, limit, offset, withCount)
	} else {
		items, total, err = GetRanking(scope, startTime, endTime, userId, username, limit, offset, withCount)
	}
	if err != nil {
		return nil, 0, err
	}

	// 3. 如果是 token scope 且需要模型明细，查询并填充
	if scope == "token" && includeModels && len(items) > 0 {
		tokenIds := make([]int, 0, len(items))
		for _, item := range items {
			tokenIds = append(tokenIds, item.ID)
		}

		modelDetailsMap, err := GetTokenModelDetails(tokenIds, startTime, endTime, userId)
		if err != nil {
			// 模型明细查询失败不影响主数据返回，只记录错误
			common.SysError(fmt.Sprintf("failed to get token model details: %v", err))
		} else {
			// 按 (token_id, group) 取：同一 token 跨分组会拆成多行，
			// 只按 token_id 匹配会让每行都拿到该 token 的全量明细。
			for _, item := range items {
				if details, ok := modelDetailsMap[TokenGroupKey{TokenID: item.ID, Group: item.Group}]; ok {
					item.ModelDetails = details
				}
			}
		}
	}

	// 4. 写缓存
	if common.RedisEnabled {
		type CacheData struct {
			Items []*RankingItem `json:"items"`
			Total int            `json:"total"`
		}
		cacheData := CacheData{Items: items, Total: total}
		data, marshalErr := common.Marshal(cacheData)
		if marshalErr == nil {
			_ = common.RedisSet(cacheKey, string(data), rankingCacheTTL)
		}
	}

	return items, total, nil
}
