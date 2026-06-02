// TODO(Story 0.7): replaced by real alerter with dingtalk + email + webhook + dedup
package alert

import (
	"context"
	"fmt"
	"os"
)

type stubAlerter struct{}

// New 返回 stub 实现，Story 0.7 接入时替换此函数
func New() Alerter {
	return &stubAlerter{}
}

func (s *stubAlerter) Send(_ context.Context, _ []string, payload, dedupKey string) error {
	fmt.Fprintf(os.Stderr, "[alert-stub] %s payload=%s\n", dedupKey, payload)
	return nil
}

// DefaultChannels 返回默认告警通道（stub 只输出到 stderr）
func DefaultChannels() []string {
	return []string{"stderr"}
}
