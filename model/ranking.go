package model

import (
	"fmt"

	"github.com/QuantumNous/new-api/common"
)

// RankingItem 排行榜单条记录
type RankingItem struct {
	ID                  int     `json:"id"`
	Name                string  `json:"name"`
	UserName            string  `json:"user_name,omitempty"`
	Group               string  `json:"group,omitempty"`
	Quota               int64   `json:"quota"`
	PromptTokens        int64   `json:"prompt_tokens"`
	CompletionTokens    int64   `json:"completion_tokens"`
	CacheTokens         int64   `json:"cache_tokens"`
	CacheCreationTokens int64   `json:"cache_creation_tokens"`
	TotalTokens         int64   `json:"total_tokens"`
	RequestCount        int64   `json:"request_count"`
	ErrorCount          int64   `json:"error_count"`
	ErrorRate           float64 `json:"error_rate"`
	AvgUseTime          float64 `json:"avg_use_time"`
}

// buildRankingCacheExprs 构建跨数据库兼容的缓存 token SQL 表达式
func buildRankingCacheExprs() (cacheExpr, cacheCreationExpr string) {
	if common.UsingPostgreSQL || common.LogSqlType == common.DatabaseTypePostgreSQL {
		cacheExpr = `COALESCE(SUM(CASE WHEN other != '' AND other != '{}' THEN CAST(other::json->>'cache_tokens' AS INTEGER) ELSE 0 END), 0)`
		cacheCreationExpr = `COALESCE(SUM(CASE WHEN other != '' AND other != '{}' THEN CAST(other::json->>'cache_creation_tokens' AS INTEGER) ELSE 0 END), 0)`
	} else if common.UsingMySQL || common.LogSqlType == common.DatabaseTypeMySQL {
		cacheExpr = `COALESCE(SUM(CASE WHEN other != '' AND other != '{}' THEN CAST(JSON_EXTRACT(other, '$.cache_tokens') AS SIGNED) ELSE 0 END), 0)`
		cacheCreationExpr = `COALESCE(SUM(CASE WHEN other != '' AND other != '{}' THEN CAST(JSON_EXTRACT(other, '$.cache_creation_tokens') AS SIGNED) ELSE 0 END), 0)`
	} else {
		// SQLite
		cacheExpr = `COALESCE(SUM(CASE WHEN other != '' AND other != '{}' THEN CAST(json_extract(other, '$.cache_tokens') AS INTEGER) ELSE 0 END), 0)`
		cacheCreationExpr = `COALESCE(SUM(CASE WHEN other != '' AND other != '{}' THEN CAST(json_extract(other, '$.cache_creation_tokens') AS INTEGER) ELSE 0 END), 0)`
	}
	return
}

// buildRankingSQL 构建排行榜聚合 SQL
// scope: user/token/group/model/channel
// whereClause: 时间范围和用户过滤条件
func buildRankingSQL(scope string, whereClause string) (string, error) {
	cacheExpr, cacheCreationExpr := buildRankingCacheExprs()

	// 公共聚合列
	commonAgg := fmt.Sprintf(`
		COALESCE(SUM(CASE WHEN type = 2 THEN quota ELSE 0 END), 0) AS quota,
		COALESCE(SUM(prompt_tokens), 0) AS prompt_tokens,
		COALESCE(SUM(completion_tokens), 0) AS completion_tokens,
		%s AS cache_tokens,
		%s AS cache_creation_tokens,
		COUNT(*) AS request_count,
		COALESCE(SUM(CASE WHEN type != 2 THEN 1 ELSE 0 END), 0) AS error_count,
		COALESCE(AVG(use_time), 0) AS avg_use_time`,
		cacheExpr, cacheCreationExpr)

	var selectCols, groupBy string
	switch scope {
	case "user":
		selectCols = fmt.Sprintf("user_id AS id, username AS name, %s", commonAgg)
		groupBy = "user_id, username"
	case "token":
		selectCols = fmt.Sprintf("token_id AS id, token_name AS name, username AS user_name, %s AS %s, %s",
			logGroupCol, logGroupCol, commonAgg)
		groupBy = fmt.Sprintf("token_id, token_name, username, %s", logGroupCol)
	case "group":
		selectCols = fmt.Sprintf("%s AS name, %s", logGroupCol, commonAgg)
		groupBy = logGroupCol
	case "model":
		selectCols = fmt.Sprintf("model_name AS name, %s", commonAgg)
		groupBy = "model_name"
	case "channel":
		selectCols = fmt.Sprintf("channel_id AS id, %s", commonAgg)
		groupBy = "channel_id"
	default:
		return "", fmt.Errorf("invalid ranking scope: %s", scope)
	}

	return fmt.Sprintf("SELECT %s FROM logs WHERE type IN (2, 5) AND %s GROUP BY %s ORDER BY quota DESC LIMIT ?",
		selectCols, whereClause, groupBy), nil
}

// GetRanking 获取排行榜数据
func GetRanking(scope string, startTime, endTime int64, userId, limit int) ([]*RankingItem, error) {
	var whereClause string
	var args []interface{}

	if startTime > 0 && endTime > 0 {
		whereClause = "created_at >= ? AND created_at <= ?"
		args = append(args, startTime, endTime)
	} else if startTime > 0 {
		whereClause = "created_at >= ?"
		args = append(args, startTime)
	} else {
		whereClause = "1 = 1"
	}

	if userId > 0 {
		whereClause += " AND user_id = ?"
		args = append(args, userId)
	}

	args = append(args, limit)

	sql, err := buildRankingSQL(scope, whereClause)
	if err != nil {
		return nil, err
	}
	var items []*RankingItem
	err = LOG_DB.Raw(sql, args...).Scan(&items).Error
	if err != nil {
		return nil, err
	}

	// 计算 total_tokens 和 error_rate
	for _, item := range items {
		item.TotalTokens = item.PromptTokens + item.CompletionTokens + item.CacheTokens + item.CacheCreationTokens
		if item.RequestCount > 0 {
			item.ErrorRate = float64(item.ErrorCount) / float64(item.RequestCount) * 100
		}
	}

	return items, nil
}

// GetRankingWithChannelNames 获取渠道排行并填充渠道名称
func GetRankingWithChannelNames(startTime, endTime int64, limit int) ([]*RankingItem, error) {
	items, err := GetRanking("channel", startTime, endTime, 0, limit)
	if err != nil {
		return nil, err
	}

	// 批量查询渠道名称
	channelIds := make([]int, 0, len(items))
	for _, item := range items {
		channelIds = append(channelIds, item.ID)
	}

	if len(channelIds) > 0 {
		type ChannelName struct {
			ID   int    `gorm:"column:id"`
			Name string `gorm:"column:name"`
		}
		var channels []ChannelName
		DB.Table("channels").Select("id, name").Where("id IN ?", channelIds).Find(&channels)
		nameMap := make(map[int]string)
		for _, ch := range channels {
			nameMap[ch.ID] = ch.Name
		}
		for _, item := range items {
			if name, ok := nameMap[item.ID]; ok {
				item.Name = name
			} else {
				item.Name = fmt.Sprintf("Channel #%d", item.ID)
			}
		}
	}

	return items, nil
}
