package common

import "sync/atomic"

// upstreamBindClientContext 控制上游请求是否绑定客户端 context。
// true：客户端断开时级联 cancel 上游连接（commit ebe307392 行为）。
// false：上游使用独立 context，downstream 抖动/reset 不会掐断上游（旧行为）。
// 默认 false，作为 A/B 对照的安全回退项。
var upstreamBindClientContext atomic.Bool

// SetUpstreamBindClientContext 设置上游请求 context 绑定开关。
func SetUpstreamBindClientContext(enabled bool) {
	upstreamBindClientContext.Store(enabled)
}

// GetUpstreamBindClientContext 读取上游请求 context 绑定开关。
func GetUpstreamBindClientContext() bool {
	return upstreamBindClientContext.Load()
}
