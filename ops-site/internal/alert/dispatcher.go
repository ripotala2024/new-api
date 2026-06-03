package alert

import (
	"context"
	"crypto/md5"
	"fmt"

	"gorm.io/gorm"
)

type dispatcher struct {
	db              *gorm.DB
	secrets         secretGetter
	dedupWindowSec  int
	timeoutSec      int
	defaultChannels []string
}

type secretGetter interface {
	Get(ctx context.Context, name string) (string, error)
}

var globalDispatcher *dispatcher

func Send(ctx context.Context, event Event) error {
	if globalDispatcher == nil {
		return nil
	}
	return globalDispatcher.send(ctx, event)
}

func (d *dispatcher) send(_ context.Context, _ Event) error {
	return nil // Task 2 实现
}

func autoKey(event Event) string {
	sum := md5.Sum([]byte(event.Title + event.Body))
	return fmt.Sprintf("%s:%x", event.RuleID, sum)
}
