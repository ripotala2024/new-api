package adminclient

import "errors"

var (
	ErrAdminTokenInvalid    = errors.New("adminclient: admin token invalid (HTTP 401)")
	ErrAdminAPIServerError  = errors.New("adminclient: main station 5xx after retries")
	ErrAdminAPIBadResponse  = errors.New("adminclient: main station response not parseable")
	ErrAdminAPIFailed       = errors.New("adminclient: main station returned success=false")
	ErrAdminClientMisconfig = errors.New("adminclient: misconfigured")
)

// APIError 包裹主站返回 success=false 时的 message，用于上层 errors.As 判别
type APIError struct {
	Message string
}

func (e *APIError) Error() string { return "adminclient api error: " + e.Message }
func (e *APIError) Is(target error) bool {
	return target == ErrAdminAPIFailed
}
