// ops-site/internal/service/token/service.go
package token

import (
	"context"
	"fmt"

	tokenhandler "github.com/QuantumNous/new-api/ops-site/internal/handler/token"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/sqlexecclient"
)

// SqlExecutor 是 service 依赖的 sqlexecclient 子接口（便于测试 mock）。
type SqlExecutor interface {
	Exec(ctx context.Context, name string, params map[string]any) (*sqlexecclient.QueryResult, error)
}

// AdminWriter 是 service 依赖的 adminclient 子接口。
type AdminWriter interface {
	DisableTokenWithSnapshot(ctx context.Context, tokenId int, beforeJSON, afterJSON, reason string) error
	EnableTokenWithSnapshot(ctx context.Context, tokenId int, beforeJSON, afterJSON, reason string) error
	UpdateTokenQuotaWithSnapshot(ctx context.Context, tokenId int, newQuota int, beforeJSON, afterJSON string) error
}

// Service 是 token 业务服务。
type Service struct {
	sqlexec SqlExecutor
	admin   AdminWriter
}

// NewService 构造 Service。admin 在仅查询场景可为 nil。
func NewService(sqlexec SqlExecutor, admin AdminWriter) *Service {
	return &Service{sqlexec: sqlexec, admin: admin}
}

// ListTokens 查询令牌列表 + 总数（顺序执行，避免 sqlexecclient semaphore 自死锁）。
func (s *Service) ListTokens(ctx context.Context, q tokenhandler.TokenQueryParams) (*tokenhandler.TokenListResponse, error) {
	params := BuildSqlParams(q)

	listRes, err := s.sqlexec.Exec(ctx, "list_tokens", params)
	if err != nil {
		return nil, fmt.Errorf("list_tokens: %w", err)
	}
	countRes, err := s.sqlexec.Exec(ctx, "count_tokens", params)
	if err != nil {
		return nil, fmt.Errorf("count_tokens: %w", err)
	}

	data := make([]tokenhandler.TokenDTO, 0, len(listRes.Rows))
	for _, row := range listRes.Rows {
		data = append(data, rowToTokenDTO(rowToMap(listRes.Columns, row)))
	}

	total := 0
	if len(countRes.Rows) > 0 {
		m := rowToMap(countRes.Columns, countRes.Rows[0])
		if v, ok := m["total"].(float64); ok {
			total = int(v)
		}
	}

	return &tokenhandler.TokenListResponse{
		Success:  true,
		Data:     data,
		Total:    total,
		Page:     q.Page,
		PageSize: q.PageSize,
	}, nil
}

// rowToMap 把 columns + row 切片配对成 map，便于按列名解析。
func rowToMap(columns []string, row []interface{}) map[string]any {
	m := make(map[string]any, len(columns))
	for i, col := range columns {
		if i >= len(row) {
			break
		}
		m[col] = row[i]
	}
	return m
}

func rowToTokenDTO(row map[string]any) tokenhandler.TokenDTO {
	dto := tokenhandler.TokenDTO{
		ID:          asInt(row["id"]),
		Key:         tokenhandler.MaskToken(asString(row["key"])),
		UserID:      asInt(row["user_id"]),
		Username:    asString(row["username"]),
		Status:      asInt(row["status"]),
		Quota:       asInt(row["quota"]),
		UsedQuota:   asInt(row["used_quota"]),
		CreatedTime: asInt64(row["created_time"]),
	}
	if v, ok := row["expired_time"].(float64); ok && v > 0 {
		t := int64(v)
		dto.ExpiredTime = &t
	}
	return dto
}

func asInt(v any) int {
	if f, ok := v.(float64); ok {
		return int(f)
	}
	return 0
}

func asInt64(v any) int64 {
	if f, ok := v.(float64); ok {
		return int64(f)
	}
	return 0
}

func asString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
