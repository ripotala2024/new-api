package alert

import "context"

type dingtalkChannel struct{ secrets secretGetter }

func (d *dingtalkChannel) Name() string                         { return "dingtalk" }
func (d *dingtalkChannel) Send(_ context.Context, _ Event) error { return nil }
