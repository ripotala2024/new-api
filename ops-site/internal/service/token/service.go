// ops-site/internal/service/token/service.go
package token

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	tokenhandler "github.com/QuantumNous/new-api/ops-site/internal/handler/token"
	"github.com/QuantumNous/new-api/ops-site/internal/constant"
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
	// C4: per-tokenID 单实例串行化锁，防止同实例内并发写动作让 before 快照失真。
	// 注意：多实例部署下 in-process mutex 无效，需主站层乐观锁兜底（follow-up Story 4.3）。
	locks sync.Map // key: int (tokenID), value: *sync.Mutex
}

// NewService 构造 Service。admin 在仅查询场景可为 nil。
func NewService(sqlexec SqlExecutor, admin AdminWriter) *Service {
	return &Service{sqlexec: sqlexec, admin: admin}
}

// lockToken 取得指定 tokenID 的进程内互斥锁，返回 unlock 闭包。
// 调用者应该 `defer unlock()` 以确保释放。
// 局限：仅在单实例进程内生效；多实例并发写需主站乐观锁兜底。
func (s *Service) lockToken(tokenID int) func() {
	raw, _ := s.locks.LoadOrStore(tokenID, &sync.Mutex{})
	mu := raw.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// ListTokens 查询令牌列表 + 总数（顺序执行，避免 sqlexecclient semaphore 自死锁）。
func (s *Service) ListTokens(ctx context.Context, q tokenhandler.TokenQueryParams) (*tokenhandler.TokenListResponse, error) {
	listParams := BuildSqlParams(q)

	// count_tokens 模板不接受 limit/offset：分页只属于 list。
	// 拷贝 listParams 后删除分页字段，避免 binder 报 "unknown parameter"。
	countParams := make(map[string]any, len(listParams))
	for k, v := range listParams {
		if k == "limit" || k == "offset" {
			continue
		}
		countParams[k] = v
	}

	listRes, err := s.sqlexec.Exec(ctx, "list_tokens", listParams)
	if err != nil {
		return nil, fmt.Errorf("list_tokens: %w", err)
	}
	countRes, err := s.sqlexec.Exec(ctx, "count_tokens", countParams)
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

// writeAction 是写动作的统一模板：lock → snapshot → 调用 admin。
// preflight 在 snapshot 之后、admin 调用之前执行（如 EnableToken 的 status 校验）；返回 error 中止流程。
// adminCall 接收已序列化的 before JSON，自行决定调哪个 admin API。
func (s *Service) writeAction(ctx context.Context, tokenID int, preflight func(beforeJSON string) error, adminCall func(beforeJSON string) error) error {
	unlock := s.lockToken(tokenID)
	defer unlock()
	before, err := s.snapshotToken(ctx, tokenID)
	if err != nil {
		return err
	}
	if preflight != nil {
		if err := preflight(before); err != nil {
			return err
		}
	}
	return adminCall(before)
}

// DisableToken 禁用令牌：先取 before 快照（含脱敏 key），再调 adminclient
// after 传空串，由 adminclient 内部 writeWithAudit 三联机制记录 success/failure。
// 返回新 status（动作意图，实际为 TokenStatusDisabled）。
func (s *Service) DisableToken(ctx context.Context, tokenID int) (int, error) {
	err := s.writeAction(ctx, tokenID, nil, func(before string) error {
		if err := s.admin.DisableTokenWithSnapshot(ctx, tokenID, before, "", "manual disable"); err != nil {
			return fmt.Errorf("admin disable: %w", err)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return constant.TokenStatusDisabled, nil
}

// EnableToken 启用令牌（status=1）。
// C5: 仅允许 2→1（disabled→enabled）；status=3 (expired) / 4 (exhausted)
// 由主站基于业务规则恢复（重置过期/补额度），ops-site 不直接覆盖。
// 返回新 status（动作意图，实际为 TokenStatusEnabled）。
func (s *Service) EnableToken(ctx context.Context, tokenID int) (int, error) {
	preflight := func(before string) error {
		var snap map[string]any
		if err := json.Unmarshal([]byte(before), &snap); err != nil {
			return nil
		}
		status, ok := snap["status"].(float64)
		if !ok {
			return nil
		}
		switch int(status) {
		case constant.TokenStatusExpired:
			return fmt.Errorf("cannot enable expired token %d (status=%d); reset expiry first", tokenID, constant.TokenStatusExpired)
		case constant.TokenStatusExhausted:
			return fmt.Errorf("cannot enable exhausted token %d (status=%d); update quota first", tokenID, constant.TokenStatusExhausted)
		}
		return nil
	}
	err := s.writeAction(ctx, tokenID, preflight, func(before string) error {
		if err := s.admin.EnableTokenWithSnapshot(ctx, tokenID, before, "", "manual enable"); err != nil {
			return fmt.Errorf("admin enable: %w", err)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return constant.TokenStatusEnabled, nil
}

// UpdateQuota 修改令牌额度。返回新 quota（与入参 newQuota 相同）。
func (s *Service) UpdateQuota(ctx context.Context, tokenID int, newQuota int) (int, error) {
	err := s.writeAction(ctx, tokenID, nil, func(before string) error {
		if err := s.admin.UpdateTokenQuotaWithSnapshot(ctx, tokenID, newQuota, before, ""); err != nil {
			return fmt.Errorf("admin update quota: %w", err)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return newQuota, nil
}
