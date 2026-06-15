package sqlexecclient

import (
	"errors"
	"fmt"
)

// 9 个类型化错误（对应主站 controller/sql_exec.go#sqlErrorCode）
var (
	ErrFeatureDisabled  = errors.New("sqlexec: feature disabled")
	ErrIPForbidden      = errors.New("sqlexec: ip forbidden")
	ErrRoleForbidden    = errors.New("sqlexec: role forbidden")
	ErrParamInvalid     = errors.New("sqlexec: param invalid")
	ErrTemplateNotFound = errors.New("sqlexec: template not found")
	ErrB64DecodeError   = errors.New("sqlexec: base64 decode error")
	ErrSQLStaticInvalid = errors.New("sqlexec: sql static invalid")
	ErrSQLTimeout       = errors.New("sqlexec: sql timeout")
	ErrSQLExec          = errors.New("sqlexec: sql exec error")
	ErrNoAdminToken     = errors.New("sqlexec: no admin token")
	// ErrClientUnavailable: 上游客户端未就绪（dev 模式下 admin token 缺失等场景），
	// caller 应映射到 503 Service Unavailable 而非 500，避免误导排查方向。
	ErrClientUnavailable = errors.New("sqlexec: client unavailable (admin token missing?)")
)

// mapCode 将主站错误码映射到类型化错误
func mapCode(code string) error {
	switch code {
	case "feature_disabled":
		return ErrFeatureDisabled
	case "ip_forbidden":
		return ErrIPForbidden
	case "role_forbidden":
		return ErrRoleForbidden
	case "param_invalid":
		return ErrParamInvalid
	case "template_not_found":
		return ErrTemplateNotFound
	case "b64_decode_error":
		return ErrB64DecodeError
	case "sql_static_invalid":
		return ErrSQLStaticInvalid
	case "sql_timeout":
		return ErrSQLTimeout
	case "sql_exec_error":
		return ErrSQLExec
	default:
		return fmt.Errorf("sqlexec: unknown code %s", code)
	}
}
