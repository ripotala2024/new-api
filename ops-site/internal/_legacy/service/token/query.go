// ops-site/internal/service/token/query.go
package token

import (
	tokenhandler "github.com/QuantumNous/new-api/ops-site/internal/handler/token"
)

// BuildSqlParams 把 TokenQueryParams 转换成 sqlexecclient 需要的命名参数 map。
// 指针为 nil 的字段映射为 nil（SQL 模板使用 IS NULL 短路过滤）。
func BuildSqlParams(q tokenhandler.TokenQueryParams) map[string]any {
	m := map[string]any{
		"user_id":        nilOrInt(q.UserID),
		"username":       nilOrStr(q.Username),
		"status":         nilOrInt(q.Status),
		"quota_min":      nilOrInt(q.QuotaMin),
		"quota_max":      nilOrInt(q.QuotaMax),
		"created_after":  nilOrInt64(q.CreatedAfter),
		"created_before": nilOrInt64(q.CreatedBefore),
		"limit":          q.PageSize,
		"offset":         (q.Page - 1) * q.PageSize,
	}
	return m
}

func nilOrInt(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func nilOrStr(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func nilOrInt64(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}
