package model

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

// RankingItem 排行榜单条记录
type RankingItem struct {
	ID                  int            `json:"id"`
	Name                string         `json:"name"`
	UserName            string         `json:"user_name,omitempty"`
	Group               string         `json:"group,omitempty"`
	Quota               int64          `json:"quota"`
	PromptTokens        int64          `json:"prompt_tokens"`
	CompletionTokens    int64          `json:"completion_tokens"`
	CacheTokens         int64          `json:"cache_tokens"`
	CacheCreationTokens int64          `json:"cache_creation_tokens"`
	TotalTokens         int64          `json:"total_tokens"`
	RequestCount        int64          `json:"request_count"`
	ErrorCount          int64          `json:"error_count"`
	ErrorRate           float64        `json:"error_rate"`
	AvgUseTime          float64        `json:"avg_use_time"`
	// 错误细分（所有维度均返回）
	RetrySuccessCount int64 `json:"retry_success_count"` // 重试成功：该渠道失败但最终其他渠道成功
	RetryFailedCount  int64 `json:"retry_failed_count"`  // 重试失败：该渠道失败且最终也失败
	DirectErrorCount  int64 `json:"direct_error_count"`  // 直接错误：未触发重试（request_id 为空）
	// 模型明细（仅 scope=token 且 includeModels=true 时返回）
	// gorm:"-" 必须保留：该字段由 GetTokenModelDetails 在内存中填充，
	// 不加会让 GORM 把它当成关联关系去推导外键，导致 Raw().Scan() 直接报错。
	ModelDetails []*ModelDetail `json:"model_details,omitempty" gorm:"-"`
}

// ModelDetail 模型消耗明细（用于 token scope）
type ModelDetail struct {
	ModelName           string  `json:"model_name"`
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
	RetrySuccessCount   int64   `json:"retry_success_count"`
	RetryFailedCount    int64   `json:"retry_failed_count"`
	DirectErrorCount    int64   `json:"direct_error_count"`
}

// buildRankingCacheExprs 构建跨数据库兼容的缓存 token SQL 表达式
func buildRankingCacheExprs() (cacheExpr, cacheCreationExpr string) {
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) || common.UsingLogDatabase(common.DatabaseTypePostgreSQL) {
		cacheExpr = `COALESCE(SUM(CASE WHEN other != '' AND other != '{}' THEN CAST(other::json->>'cache_tokens' AS INTEGER) ELSE 0 END), 0)`
		cacheCreationExpr = `COALESCE(SUM(CASE WHEN other != '' AND other != '{}' THEN CAST(other::json->>'cache_creation_tokens' AS INTEGER) ELSE 0 END), 0)`
	} else if common.UsingMainDatabase(common.DatabaseTypeMySQL) || common.UsingLogDatabase(common.DatabaseTypeMySQL) {
		cacheExpr = `COALESCE(SUM(CASE WHEN other != '' AND other != '{}' THEN CAST(JSON_EXTRACT(other, '$.cache_tokens') AS SIGNED) ELSE 0 END), 0)`
		cacheCreationExpr = `COALESCE(SUM(CASE WHEN other != '' AND other != '{}' THEN CAST(JSON_EXTRACT(other, '$.cache_creation_tokens') AS SIGNED) ELSE 0 END), 0)`
	} else {
		// SQLite
		cacheExpr = `COALESCE(SUM(CASE WHEN other != '' AND other != '{}' THEN CAST(json_extract(other, '$.cache_tokens') AS INTEGER) ELSE 0 END), 0)`
		cacheCreationExpr = `COALESCE(SUM(CASE WHEN other != '' AND other != '{}' THEN CAST(json_extract(other, '$.cache_creation_tokens') AS INTEGER) ELSE 0 END), 0)`
	}
	return
}

// buildRankingSQL 构建排行榜聚合 SQL（CTE + LEFT JOIN 修正 error_count）
// scope: user/token/group/model/channel
// whereClause: 时间范围和用户过滤条件（不含 WHERE 关键字）
// timeFilter: 仅时间范围条件（用于 CTE 子查询，不含用户过滤）
// withCount: 是否需要查询总数（分页时需要）
func buildRankingSQL(scope string, whereClause string, timeFilter string, withCount bool) (mainSQL string, countSQL string, err error) {
	cacheExpr, cacheCreationExpr := buildRankingCacheExprs()

	// error_count（错误率分子）：只计入最终失败，且按 request_id 去重。
	// 一次客户端请求因重试会产生多条 type=5 日志，按行计数会放大失败数。
	// 排除重试后成功的请求（sr.request_id IS NOT NULL），非空 request_id 用
	// COUNT(DISTINCT) 折叠重试，空 request_id（历史/早期失败日志）逐条计数。
	errorCountExpr := `(COUNT(DISTINCT CASE WHEN l.type = 5 AND l.request_id <> '' AND sr.request_id IS NULL
		THEN l.request_id END)
		+ COALESCE(SUM(CASE WHEN l.type = 5 AND l.request_id = '' THEN 1 ELSE 0 END), 0))`

	// request_count（错误率分母）：按 request_id 去重的真实请求数，与 error_count
	// 同口径，使错误率=失败请求占比。范围已由 WHERE 限定为 type IN (2,5)。
	requestCountExpr := `(COUNT(DISTINCT CASE WHEN l.request_id <> '' THEN l.request_id END)
		+ COALESCE(SUM(CASE WHEN l.request_id = '' OR l.request_id IS NULL THEN 1 ELSE 0 END), 0))`

	// 公共聚合列
	commonAgg := fmt.Sprintf(`
		COALESCE(SUM(CASE WHEN l.type = 2 THEN l.quota ELSE 0 END), 0) AS quota,
		COALESCE(SUM(l.prompt_tokens), 0) AS prompt_tokens,
		COALESCE(SUM(l.completion_tokens), 0) AS completion_tokens,
		%s AS cache_tokens,
		%s AS cache_creation_tokens,
		%s AS request_count,
		%s AS error_count,
		COALESCE(AVG(l.use_time), 0) AS avg_use_time`,
		// cache 表达式中的列名需要加 l. 前缀
		strings.Replace(cacheExpr, "other", "l.other", -1),
		strings.Replace(cacheCreationExpr, "other", "l.other", -1),
		requestCountExpr,
		errorCountExpr)

	// 错误细分列（所有维度通用）
	errorDetailCols := `,
		COALESCE(SUM(CASE WHEN l.type = 5 AND l.request_id <> ''
			AND sr.request_id IS NOT NULL
			THEN 1 ELSE 0 END), 0) AS retry_success_count,
		COALESCE(SUM(CASE WHEN l.type = 5 AND l.request_id <> ''
			AND sr.request_id IS NULL
			THEN 1 ELSE 0 END), 0) AS retry_failed_count,
		COALESCE(SUM(CASE WHEN l.type = 5 AND l.request_id = ''
			THEN 1 ELSE 0 END), 0) AS direct_error_count`

	var selectCols, groupBy string
	switch scope {
	case "user":
		selectCols = fmt.Sprintf("l.user_id AS id, l.username AS name, %s%s", commonAgg, errorDetailCols)
		groupBy = "l.user_id, l.username"
	case "token":
		selectCols = fmt.Sprintf("l.token_id AS id, l.token_name AS name, l.username AS user_name, l.%s AS %s, %s%s",
			logGroupCol, logGroupCol, commonAgg, errorDetailCols)
		groupBy = fmt.Sprintf("l.token_id, l.token_name, l.username, l.%s", logGroupCol)
	case "group":
		selectCols = fmt.Sprintf("l.%s AS name, %s%s", logGroupCol, commonAgg, errorDetailCols)
		groupBy = fmt.Sprintf("l.%s", logGroupCol)
	case "model":
		selectCols = fmt.Sprintf("l.model_name AS name, %s%s", commonAgg, errorDetailCols)
		groupBy = "l.model_name"
	case "channel":
		selectCols = fmt.Sprintf("l.channel_id AS id, %s%s", commonAgg, errorDetailCols)
		groupBy = "l.channel_id"
	default:
		return "", "", fmt.Errorf("invalid ranking scope: %s", scope)
	}

	// CTE: 找出时间范围内所有成功的 request_id
	cte := fmt.Sprintf(`WITH success_requests AS (
		SELECT DISTINCT request_id
		FROM logs
		WHERE type = 2 AND request_id <> '' AND %s
	)`, timeFilter)

	mainSQL = fmt.Sprintf(`%s
		SELECT %s
		FROM logs l
		LEFT JOIN success_requests sr
			ON l.request_id = sr.request_id AND l.type = 5
		WHERE l.type IN (2, 5) AND %s
		GROUP BY %s
		ORDER BY quota DESC
		LIMIT ? OFFSET ?`,
		cte, selectCols, whereClause, groupBy)

	// 如果需要总数，构建 count SQL。
	// 用子查询包裹 GROUP BY 再外层 COUNT(*)：groupBy 可能是多列，
	// 而 COUNT(DISTINCT a, b, ...) 在 PostgreSQL 下是非法语法。
	if withCount {
		countSQL = fmt.Sprintf(`%s
			SELECT COUNT(*) AS total FROM (
				SELECT 1 AS one
				FROM logs l
				LEFT JOIN success_requests sr
					ON l.request_id = sr.request_id AND l.type = 5
				WHERE l.type IN (2, 5) AND %s
				GROUP BY %s
			) AS grouped_total`,
			cte, whereClause, groupBy)
	}

	return mainSQL, countSQL, nil
}

// GetRanking 获取排行榜数据
// withCount 为 true 时额外查询分组总数（分页模式使用）；
// 不能用 offset > 0 推断，否则第一页（offset=0）拿不到 total。
func GetRanking(scope string, startTime, endTime int64, userId, limit, offset int, withCount bool) ([]*RankingItem, int, error) {
	var whereClause string
	var timeFilter string
	var args []interface{}

	if startTime > 0 && endTime > 0 {
		timeFilter = "created_at >= ? AND created_at <= ?"
		whereClause = "l.created_at >= ? AND l.created_at <= ?"
		args = append(args, startTime, endTime) // CTE 参数
		args = append(args, startTime, endTime) // 主查询参数
	} else if startTime > 0 {
		timeFilter = "created_at >= ?"
		whereClause = "l.created_at >= ?"
		args = append(args, startTime) // CTE 参数
		args = append(args, startTime) // 主查询参数
	} else {
		timeFilter = "1 = 1"
		whereClause = "1 = 1"
	}

	if userId > 0 {
		whereClause += " AND l.user_id = ?"
		args = append(args, userId)
	}

	mainSQL, countSQL, err := buildRankingSQL(scope, whereClause, timeFilter, withCount)
	if err != nil {
		return nil, 0, err
	}

	// 设置 SQL 语句级超时
	timeout := common.RankingQueryTimeout
	db := LOG_DB
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) || common.UsingLogDatabase(common.DatabaseTypePostgreSQL) {
		db = db.Exec(fmt.Sprintf("SET LOCAL statement_timeout = '%d'", timeout*1000))
	} else if common.UsingMainDatabase(common.DatabaseTypeMySQL) || common.UsingLogDatabase(common.DatabaseTypeMySQL) {
		db = db.Exec(fmt.Sprintf("SET SESSION MAX_EXECUTION_TIME = %d", timeout*1000))
	}
	// SQLite 已有内置 busy_timeout

	// 查询主数据
	mainArgs := append(args, limit, offset)
	var items []*RankingItem
	err = db.Raw(mainSQL, mainArgs...).Scan(&items).Error
	if err != nil {
		return nil, 0, err
	}

	// 计算 total_tokens 和 error_rate
	for _, item := range items {
		item.TotalTokens = item.PromptTokens + item.CompletionTokens + item.CacheTokens + item.CacheCreationTokens
		if item.RequestCount > 0 {
			item.ErrorRate = float64(item.ErrorCount) / float64(item.RequestCount) * 100
		}
	}

	// 查询总数（仅分页模式）
	var total int
	if withCount {
		var countResult struct {
			Total int `gorm:"column:total"`
		}
		err = db.Raw(countSQL, args...).Scan(&countResult).Error
		if err != nil {
			return nil, 0, err
		}
		total = countResult.Total
	}

	return items, total, nil
}

// GetRankingWithChannelNames 获取渠道排行并填充渠道名称
func GetRankingWithChannelNames(startTime, endTime int64, limit, offset int, withCount bool) ([]*RankingItem, int, error) {
	items, total, err := GetRanking("channel", startTime, endTime, 0, limit, offset, withCount)
	if err != nil {
		return nil, 0, err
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

	return items, total, nil
}

// TokenGroupKey 标识排行榜中一行 token 的分组身份。
// token scope 的主查询按 (token_id, token_name, username, group) 分组，
// 同一个 token 当天若跨多个分组调用就会拆成多行，因此模型明细必须带上
// group 才能对应到正确的行；只按 token_id 索引会让每一行都拿到该 token
// 的全量明细，客户按行汇总时重复计数。
type TokenGroupKey struct {
	TokenID int
	Group   string
}

// GetTokenModelDetails 获取指定 token 列表的模型消耗明细，
// 结果按 (token_id, group) 索引，与主查询的分组粒度保持一致。
func GetTokenModelDetails(tokenIds []int, startTime, endTime int64, userId int) (map[TokenGroupKey][]*ModelDetail, error) {
	if len(tokenIds) == 0 {
		return make(map[TokenGroupKey][]*ModelDetail), nil
	}

	cacheExpr, cacheCreationExpr := buildRankingCacheExprs()

	errorCountExpr := `(COUNT(DISTINCT CASE WHEN l.type = 5 AND l.request_id <> '' AND sr.request_id IS NULL
		THEN l.request_id END)
		+ COALESCE(SUM(CASE WHEN l.type = 5 AND l.request_id = '' THEN 1 ELSE 0 END), 0))`

	requestCountExpr := `(COUNT(DISTINCT CASE WHEN l.request_id <> '' THEN l.request_id END)
		+ COALESCE(SUM(CASE WHEN l.request_id = '' OR l.request_id IS NULL THEN 1 ELSE 0 END), 0))`

	commonAgg := fmt.Sprintf(`
		COALESCE(SUM(CASE WHEN l.type = 2 THEN l.quota ELSE 0 END), 0) AS quota,
		COALESCE(SUM(l.prompt_tokens), 0) AS prompt_tokens,
		COALESCE(SUM(l.completion_tokens), 0) AS completion_tokens,
		%s AS cache_tokens,
		%s AS cache_creation_tokens,
		%s AS request_count,
		%s AS error_count,
		COALESCE(AVG(l.use_time), 0) AS avg_use_time`,
		strings.Replace(cacheExpr, "other", "l.other", -1),
		strings.Replace(cacheCreationExpr, "other", "l.other", -1),
		requestCountExpr,
		errorCountExpr)

	errorDetailCols := `,
		COALESCE(SUM(CASE WHEN l.type = 5 AND l.request_id <> ''
			AND sr.request_id IS NOT NULL
			THEN 1 ELSE 0 END), 0) AS retry_success_count,
		COALESCE(SUM(CASE WHEN l.type = 5 AND l.request_id <> ''
			AND sr.request_id IS NULL
			THEN 1 ELSE 0 END), 0) AS retry_failed_count,
		COALESCE(SUM(CASE WHEN l.type = 5 AND l.request_id = ''
			THEN 1 ELSE 0 END), 0) AS direct_error_count`

	selectCols := fmt.Sprintf("l.token_id AS token_id, l.%s AS %s, l.model_name AS model_name, %s%s",
		logGroupCol, logGroupCol, commonAgg, errorDetailCols)
	groupBy := fmt.Sprintf("l.token_id, l.%s, l.model_name", logGroupCol)

	var whereClause string
	var timeFilter string
	var args []interface{}

	if startTime > 0 && endTime > 0 {
		timeFilter = "created_at >= ? AND created_at <= ?"
		whereClause = "l.created_at >= ? AND l.created_at <= ?"
		args = append(args, startTime, endTime)
		args = append(args, startTime, endTime)
	} else if startTime > 0 {
		timeFilter = "created_at >= ?"
		whereClause = "l.created_at >= ?"
		args = append(args, startTime)
		args = append(args, startTime)
	} else {
		timeFilter = "1 = 1"
		whereClause = "1 = 1"
	}

	whereClause += " AND l.token_id IN ?"
	args = append(args, tokenIds)

	if userId > 0 {
		whereClause += " AND l.user_id = ?"
		args = append(args, userId)
	}

	cte := fmt.Sprintf(`WITH success_requests AS (
		SELECT DISTINCT request_id
		FROM logs
		WHERE type = 2 AND request_id <> '' AND %s
	)`, timeFilter)

	sql := fmt.Sprintf(`%s
		SELECT %s
		FROM logs l
		LEFT JOIN success_requests sr
			ON l.request_id = sr.request_id AND l.type = 5
		WHERE l.type IN (2, 5) AND %s
		GROUP BY %s
		ORDER BY l.token_id, quota DESC`,
		cte, selectCols, whereClause, groupBy)

	type ModelDetailRow struct {
		TokenID             int     `gorm:"column:token_id"`
		Group               string  `gorm:"column:group"`
		ModelName           string  `gorm:"column:model_name"`
		Quota               int64   `gorm:"column:quota"`
		PromptTokens        int64   `gorm:"column:prompt_tokens"`
		CompletionTokens    int64   `gorm:"column:completion_tokens"`
		CacheTokens         int64   `gorm:"column:cache_tokens"`
		CacheCreationTokens int64   `gorm:"column:cache_creation_tokens"`
		RequestCount        int64   `gorm:"column:request_count"`
		ErrorCount          int64   `gorm:"column:error_count"`
		AvgUseTime          float64 `gorm:"column:avg_use_time"`
		RetrySuccessCount   int64   `gorm:"column:retry_success_count"`
		RetryFailedCount    int64   `gorm:"column:retry_failed_count"`
		DirectErrorCount    int64   `gorm:"column:direct_error_count"`
	}

	timeout := common.RankingQueryTimeout
	db := LOG_DB
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) || common.UsingLogDatabase(common.DatabaseTypePostgreSQL) {
		db = db.Exec(fmt.Sprintf("SET LOCAL statement_timeout = '%d'", timeout*1000))
	} else if common.UsingMainDatabase(common.DatabaseTypeMySQL) || common.UsingLogDatabase(common.DatabaseTypeMySQL) {
		db = db.Exec(fmt.Sprintf("SET SESSION MAX_EXECUTION_TIME = %d", timeout*1000))
	}

	var rows []ModelDetailRow
	err := db.Raw(sql, args...).Scan(&rows).Error
	if err != nil {
		return nil, err
	}

	// 组装到 map[(tokenId, group)][]*ModelDetail
	result := make(map[TokenGroupKey][]*ModelDetail)
	for _, row := range rows {
		detail := &ModelDetail{
			ModelName:           row.ModelName,
			Quota:               row.Quota,
			PromptTokens:        row.PromptTokens,
			CompletionTokens:    row.CompletionTokens,
			CacheTokens:         row.CacheTokens,
			CacheCreationTokens: row.CacheCreationTokens,
			TotalTokens:         row.PromptTokens + row.CompletionTokens + row.CacheTokens + row.CacheCreationTokens,
			RequestCount:        row.RequestCount,
			ErrorCount:          row.ErrorCount,
			AvgUseTime:          row.AvgUseTime,
			RetrySuccessCount:   row.RetrySuccessCount,
			RetryFailedCount:    row.RetryFailedCount,
			DirectErrorCount:    row.DirectErrorCount,
		}
		if detail.RequestCount > 0 {
			detail.ErrorRate = float64(detail.ErrorCount) / float64(detail.RequestCount) * 100
		}
		k := TokenGroupKey{TokenID: row.TokenID, Group: row.Group}
		result[k] = append(result[k], detail)
	}

	return result, nil
}
