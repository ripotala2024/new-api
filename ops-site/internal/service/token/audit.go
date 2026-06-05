// ops-site/internal/service/token/audit.go
package token

import (
	"context"
	"encoding/json"
	"fmt"
	"math"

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
	// P4: 防御性处理 NaN/Inf——json.Marshal 遇 NaN/Inf 会直接返回 error
	// 导致整个写动作 502。把这些值替换成 nil（JSON null），保证 audit before 总能成功。
	sanitized, _ := sanitizeForJSON(row).(map[string]any)
	if sanitized == nil {
		sanitized = row
	}
	b, err := json.Marshal(sanitized)
	if err != nil {
		return "", fmt.Errorf("snapshot marshal: %w", err)
	}
	return string(b), nil
}

// sanitizeForJSON 递归把 NaN / ±Inf 替换为 nil，使 json.Marshal 不再报错。
// 仅处理 float64（sqlexec 数值列默认 marshal 为 float64）；其他类型原样返回。
func sanitizeForJSON(v any) any {
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil
		}
		return x
	case float32:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil
		}
		return x
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, vv := range x {
			out[k] = sanitizeForJSON(vv)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, vv := range x {
			out[i] = sanitizeForJSON(vv)
		}
		return out
	default:
		return v
	}
}
