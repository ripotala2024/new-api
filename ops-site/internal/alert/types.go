package alert

import "context"

// Alerter 是告警发送接口；Story 0.7 接入时替换 stubAlerter 实现，签名不变
type Alerter interface {
	Send(ctx context.Context, channels []string, payload, dedupKey string) error
}

// Payload 告警内容结构
type Payload struct {
	JobName   string `json:"job_name"`
	LastErr   string `json:"last_err"`
	FailCount int    `json:"fail_count"`
}
