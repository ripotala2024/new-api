package alert

import "context"

type webhookChannel struct{ secrets secretGetter }

func (w *webhookChannel) Name() string                         { return "webhook" }
func (w *webhookChannel) Send(_ context.Context, _ Event) error { return nil }
