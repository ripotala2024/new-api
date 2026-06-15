package providerclient

import "fmt"

// ErrorType 错误类型枚举
type ErrorType string

const (
	ErrorTypeNetwork     ErrorType = "network"     // 网络错误
	ErrorTypeAuth        ErrorType = "auth"        // 认证错误
	ErrorTypeServer      ErrorType = "server"      // 服务器错误
	ErrorTypeTimeout     ErrorType = "timeout"     // 超时错误
	ErrorTypeUnsupported ErrorType = "unsupported" // 不支持的操作
	ErrorTypeNotFound    ErrorType = "not_found"   // 资源不存在 (HTTP 404)
	ErrorTypeRateLimit   ErrorType = "rate_limit"  // 请求限流 (HTTP 429)
)

// BalanceError 余额查询错误
type BalanceError struct {
	Type    ErrorType
	Message string
	Wrapped error
}

func (e *BalanceError) Error() string {
	if e.Wrapped != nil {
		return fmt.Sprintf("[%s] %s: %v", e.Type, e.Message, e.Wrapped)
	}
	return fmt.Sprintf("[%s] %s", e.Type, e.Message)
}

func (e *BalanceError) Unwrap() error {
	return e.Wrapped
}
