// ops-site/internal/handler/channel_detail/types.go
package channeldetail

import "time"

// DetailResponse 渠道详情响应
type DetailResponse struct {
	System      *SystemMetadata   `json:"system"`
	Upstream    *UpstreamMetadata `json:"upstream"`
	LastProbeTS *time.Time        `json:"last_probe_ts"`
}

// SystemMetadata 系统侧元数据（主站 channels 表）
type SystemMetadata struct {
	ID       int      `json:"id"`
	Name     string   `json:"name"`
	Type     int      `json:"type"`
	BaseURL  string   `json:"base_url"`
	Models   []string `json:"models"`
	Group    string   `json:"group"`
	Priority int      `json:"priority"`
	Weight   int      `json:"weight"`
}

// UpstreamMetadata 上游侧元数据（探活获取）
type UpstreamMetadata struct {
	Models    []string       `json:"models"`
	Region    string         `json:"region"`
	RateLimit *RateLimitInfo `json:"rate_limit"`
}

// RateLimitInfo 上游限流信息
type RateLimitInfo struct {
	RPM        *int `json:"rpm"`
	TPM        *int `json:"tpm"`
	Concurrent *int `json:"concurrent"`
}
