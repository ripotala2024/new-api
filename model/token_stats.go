package model

import (
	"github.com/QuantumNous/new-api/common"
)

type TokenStats struct {
	PromptTokens        int64 `json:"prompt_tokens"`
	CompletionTokens    int64 `json:"completion_tokens"`
	CacheTokens         int64 `json:"cache_tokens"`
	CacheCreationTokens int64 `json:"cache_creation_tokens"`
	TotalTokens         int64 `json:"total_tokens"`
}

func buildTokenStatsSQL(whereClause string) string {
	var cacheExpr, cacheCreationExpr string
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		cacheExpr = `COALESCE(SUM(CASE WHEN other != '' AND other != '{}' THEN CAST(other::json->>'cache_tokens' AS INTEGER) ELSE 0 END), 0)`
		cacheCreationExpr = `COALESCE(SUM(CASE WHEN other != '' AND other != '{}' THEN CAST(other::json->>'cache_creation_tokens' AS INTEGER) ELSE 0 END), 0)`
	} else {
		// MySQL and SQLite both support json_extract / JSON_EXTRACT
		cacheExpr = `COALESCE(SUM(CAST(json_extract(other, '$.cache_tokens') AS SIGNED)), 0)`
		cacheCreationExpr = `COALESCE(SUM(CAST(json_extract(other, '$.cache_creation_tokens') AS SIGNED)), 0)`
		if common.UsingMainDatabase(common.DatabaseTypeMySQL) {
			cacheExpr = `COALESCE(SUM(CAST(JSON_EXTRACT(other, '$.cache_tokens') AS SIGNED)), 0)`
			cacheCreationExpr = `COALESCE(SUM(CAST(JSON_EXTRACT(other, '$.cache_creation_tokens') AS SIGNED)), 0)`
		}
	}

	return `SELECT COALESCE(SUM(prompt_tokens), 0), COALESCE(SUM(completion_tokens), 0), ` +
		cacheExpr + `, ` + cacheCreationExpr + ` FROM logs WHERE ` + whereClause
}

func GetTokenStatsByUserId(userId int, startTime int64, endTime int64) (*TokenStats, error) {
	stats := &TokenStats{}
	sql := buildTokenStatsSQL("type = 2 AND user_id = ? AND created_at >= ? AND created_at <= ?")
	err := LOG_DB.Raw(sql, userId, startTime, endTime).Row().Scan(
		&stats.PromptTokens, &stats.CompletionTokens,
		&stats.CacheTokens, &stats.CacheCreationTokens,
	)
	if err != nil {
		return nil, err
	}
	stats.TotalTokens = stats.PromptTokens + stats.CompletionTokens + stats.CacheTokens + stats.CacheCreationTokens
	return stats, nil
}

func GetTokenStatsByUsername(username string, startTime int64, endTime int64) (*TokenStats, error) {
	stats := &TokenStats{}
	sql := buildTokenStatsSQL("type = 2 AND username = ? AND created_at >= ? AND created_at <= ?")
	err := LOG_DB.Raw(sql, username, startTime, endTime).Row().Scan(
		&stats.PromptTokens, &stats.CompletionTokens,
		&stats.CacheTokens, &stats.CacheCreationTokens,
	)
	if err != nil {
		return nil, err
	}
	stats.TotalTokens = stats.PromptTokens + stats.CompletionTokens + stats.CacheTokens + stats.CacheCreationTokens
	return stats, nil
}

func GetAllTokenStats(startTime int64, endTime int64) (*TokenStats, error) {
	stats := &TokenStats{}
	sql := buildTokenStatsSQL("type = 2 AND created_at >= ? AND created_at <= ?")
	err := LOG_DB.Raw(sql, startTime, endTime).Row().Scan(
		&stats.PromptTokens, &stats.CompletionTokens,
		&stats.CacheTokens, &stats.CacheCreationTokens,
	)
	if err != nil {
		return nil, err
	}
	stats.TotalTokens = stats.PromptTokens + stats.CompletionTokens + stats.CacheTokens + stats.CacheCreationTokens
	return stats, nil
}
