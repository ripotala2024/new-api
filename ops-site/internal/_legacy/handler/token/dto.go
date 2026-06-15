// ops-site/internal/handler/token/dto.go
package token

// TokenDTO 是返回前端的令牌实体。Key 字段必须已脱敏。
type TokenDTO struct {
	ID          int    `json:"id"`
	Key         string `json:"key"`
	UserID      int    `json:"user_id"`
	Username    string `json:"username"`
	Status      int    `json:"status"`
	Quota       int    `json:"quota"`
	UsedQuota   int    `json:"used_quota"`
	CreatedTime int64  `json:"created_time"`
	ExpiredTime *int64 `json:"expired_time,omitempty"`
}

// TokenListResponse 是 GET /api/v1/tokens 的响应体。
type TokenListResponse struct {
	Success  bool       `json:"success"`
	Data     []TokenDTO `json:"data"`
	Total    int        `json:"total"`
	Page     int        `json:"page"`
	PageSize int        `json:"page_size"`
}

// TokenQueryParams 是查询参数。所有过滤字段为指针表示可选；nil 表示不过滤。
type TokenQueryParams struct {
	UserID        *int    `form:"user_id"`
	Username      *string `form:"username"`
	Status        *int    `form:"status"`
	QuotaMin      *int    `form:"quota_min"`
	QuotaMax      *int    `form:"quota_max"`
	CreatedAfter  *int64  `form:"created_after"`
	CreatedBefore *int64  `form:"created_before"`
	Page          int     `form:"page" binding:"required,min=1"`
	PageSize      int     `form:"page_size" binding:"required,min=1,max=200"`
}

// UpdateQuotaRequest 是 PUT /api/v1/tokens/:id/quota 的请求体。
// Quota 为指针：允许显式 0，但不允许字段缺失（binding required 校验非 nil）。
type UpdateQuotaRequest struct {
	Quota *int `json:"quota" binding:"required,min=0"`
}

// SimpleResponse 是 disable / enable / quota 写动作的统一响应体。
// 保留旧形态供错误响应使用（错误时只回 success=false + message）。
type SimpleResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message,omitempty"`
}

// WriteResponse 是 disable / enable / update_quota 成功响应体（P2: 与 alert_rule 风格对齐）。
// data 字段携带新状态/额度，前端可直接 setQueryData 替换缓存，无需再 GET。
type WriteResponse struct {
	Success bool              `json:"success"`
	Data    WriteResponseData `json:"data"`
}

// WriteResponseData 写动作的新状态。
// Status 仅 disable/enable 设置（update_quota 不改 status，故为 nil 不输出）；
// Quota 仅 update_quota 设置（disable/enable 不改 quota，故为 nil 不输出）。
type WriteResponseData struct {
	TokenID int  `json:"token_id"`
	Status  *int `json:"status,omitempty"`
	Quota   *int `json:"quota,omitempty"`
}
