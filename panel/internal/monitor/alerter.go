package monitor

import (
	"fmt"
	"time"

	"github.com/QuantumNous/new-api-panel/internal/store"
	"github.com/jmoiron/sqlx"
)

type AlerterConfig struct {
	ThrottleInterval time.Duration
	HourlyLimit      int
}

type Alerter struct {
	db  *sqlx.DB
	cfg AlerterConfig
}

func NewAlerter(db *sqlx.DB, cfg AlerterConfig) *Alerter {
	return &Alerter{db: db, cfg: cfg}
}

func (a *Alerter) ShouldNotify(channelID int, errorCode string) bool {
	key := fmt.Sprintf("%d:%s", channelID, errorCode)

	var throttle store.AlertThrottle
	err := a.db.Get(&throttle,
		"SELECT * FROM alert_throttle WHERE throttle_key = ?", key)

	now := time.Now()

	if err != nil {
		a.db.Exec(
			`INSERT INTO alert_throttle (throttle_key, last_alert_at, count_in_window, window_start)
			 VALUES (?, ?, 1, ?)`, key, now, now)
		return true
	}

	if now.Sub(throttle.LastAlertAt) < a.cfg.ThrottleInterval {
		return false
	}

	a.db.Exec(
		"UPDATE alert_throttle SET last_alert_at = ?, count_in_window = count_in_window + 1 WHERE throttle_key = ?",
		now, key)
	return true
}

func (a *Alerter) RecordAlert(logID, channelID int, errorCode string, level int, notifyType string) {
	a.db.Exec(
		`INSERT INTO alert_history (log_id, channel_id, error_code, level, notify_type)
		 VALUES (?, ?, ?, ?, ?)`,
		logID, channelID, errorCode, level, notifyType)
}

func NotifyMethods(level int, onDuty bool) []string {
	switch level {
	case 1:
		if onDuty {
			return []string{"email", "page_popup", "sound"}
		}
		return []string{"sms", "email", "page_popup"}
	case 2:
		if onDuty {
			return []string{"page_highlight"}
		}
		return []string{"page_highlight", "email"}
	default:
		return []string{"page_normal"}
	}
}
