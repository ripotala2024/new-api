package alert

import "context"

type emailChannel struct {
	fallback bool
	secrets  secretGetter
}

func (e *emailChannel) Name() string {
	if e.fallback {
		return "fallback_email"
	}
	return "email"
}
func (e *emailChannel) Send(_ context.Context, _ Event) error { return nil }
