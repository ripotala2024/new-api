// ops-site/internal/service/token/audit.go
package token

import (
	"context"
	"encoding/json"
	"fmt"

	tokenhandler "github.com/QuantumNous/new-api/ops-site/internal/handler/token"
)

// snapshotToken 调用 get_token_by_id 模板取一行快照，并对 key 字段脱敏。
// 返回值是已序列化的 JSON 字符串，可直接传给 adminclient *WithSnapshot 方法的 beforeJSON 参数。
// why: 写动作需要 before 状态用于审计回溯；key 脱敏避免明文落 audit_log。
func (s *Service) snapshotToken(ctx context.Context, tokenID int) (string, error) {
	res, err := s.sqlexec.Exec(ctx, "get_token_by_id", map[string]any{"id": tokenID})
	if err != nil {
		return "", fmt.Errorf("snapshot exec: %w", err)
	}
	if res == nil || len(res.Rows) == 0 {
		return "", fmt.Errorf("snapshot: %w: id=%d", tokenhandler.ErrTokenNotFound, tokenID)
	}
	row := rowToMap(res.Columns, res.Rows[0])
	if k, ok := row["key"].(string); ok {
		row["key"] = tokenhandler.MaskToken(k)
	}
	b, err := json.Marshal(row)
	if err != nil {
		return "", fmt.Errorf("snapshot marshal: %w", err)
	}
	return string(b), nil
}
