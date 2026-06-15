// Package constant 集中维护 ops-site 范围内的常量。
package constant

// Token status 与主站 model.Token 的状态字段保持一致。
// 主站定义见 model/token.go（status 字段）。
const (
	TokenStatusEnabled   = 1
	TokenStatusDisabled  = 2
	TokenStatusExpired   = 3
	TokenStatusExhausted = 4
)
