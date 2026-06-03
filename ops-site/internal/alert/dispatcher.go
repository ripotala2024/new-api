package alert

import (
	"context"
	"crypto/md5"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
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

func (d *dispatcher) send(ctx context.Context, event Event) error {
	if event.Title == "" {
		return ErrEventTitleRequired
	}
	if event.Body == "" {
		return ErrEventBodyRequired
	}
	if len(event.Channels) == 0 {
		return ErrChannelsEmpty
	}
	if event.DedupKey == "" {
		event.DedupKey = autoKey(event)
	}

	hasFallback := false
	for _, ch := range event.Channels {
		if ch == "fallback_email" {
			hasFallback = true
			break
		}
	}

	if !hasFallback {
		suppressed, err := IsSuppressed(ctx, d.db, event.DedupKey, d.dedupWindowSec)
		if err == nil && suppressed {
			now := time.Now()
			for _, chName := range event.Channels {
				_ = opsdb.InsertAlertHistory(ctx, d.db, opsdb.AlertHistoryRow{
					Ts: now, Channel: chName, Payload: event.Body,
					OK: false, ErrMsg: "suppressed by dedup window", DedupKey: event.DedupKey,
				})
			}
			return nil
		}
	}

	var failedChannels []string
	var lastErr error
	now := time.Now()

	for _, chName := range event.Channels {
		ch, err := getChannel(chName)
		if err != nil {
			failedChannels = append(failedChannels, chName)
			lastErr = err
			_ = opsdb.InsertAlertHistory(ctx, d.db, opsdb.AlertHistoryRow{
				Ts: now, Channel: chName, Payload: event.Body,
				OK: false, ErrMsg: err.Error(), DedupKey: event.DedupKey,
			})
			continue
		}

		chCtx, cancel := context.WithTimeout(ctx, time.Duration(d.timeoutSec)*time.Second)
		sendErr := ch.Send(chCtx, event)
		cancel()

		ok := sendErr == nil
		errMsg := ""
		if !ok {
			failedChannels = append(failedChannels, chName)
			lastErr = sendErr
			errMsg = sendErr.Error()
		}
		_ = opsdb.InsertAlertHistory(ctx, d.db, opsdb.AlertHistoryRow{
			Ts: now, Channel: chName, Payload: event.Body,
			OK: ok, ErrMsg: errMsg, DedupKey: event.DedupKey,
		})
	}

	if len(failedChannels) == 0 {
		return nil
	}
	if len(failedChannels) == len(event.Channels) {
		return fmt.Errorf("%w: last=%v", ErrAllChannelsFailed, lastErr)
	}
	return fmt.Errorf("%w: channels=%v last=%v", ErrPartialFailure, failedChannels, lastErr)
}

func autoKey(event Event) string {
	sum := md5.Sum([]byte(event.Title + event.Body))
	return fmt.Sprintf("%s:%x", event.RuleID, sum)
}
