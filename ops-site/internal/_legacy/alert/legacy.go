package alert

import "context"

func SendLegacy(ctx context.Context, chs []string, payload, dedupKey string) error {
	return Send(ctx, Event{
		Channels: chs,
		Body:     payload,
		DedupKey: dedupKey,
		Title:    "alert",
		Severity: SeverityWarn,
	})
}

func DefaultChannels() []string {
	if globalDispatcher == nil {
		return []string{"dingtalk"}
	}
	return globalDispatcher.defaultChannels
}

type Option func(*Event)

func WithChannels(chans []string) Option {
	return func(e *Event) { e.Channels = chans }
}
