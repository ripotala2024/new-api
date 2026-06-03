package alert

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"gorm.io/gorm"
)

func Init(db *gorm.DB, secrets secretGetter, defaultChannels []string, dedupWindowSec, timeoutSec int) {
	globalDispatcher = &dispatcher{
		db:              db,
		secrets:         secrets,
		dedupWindowSec:  dedupWindowSec,
		timeoutSec:      timeoutSec,
		defaultChannels: defaultChannels,
	}
	hc := &http.Client{Timeout: time.Duration(timeoutSec) * time.Second}
	Register("dingtalk", &dingtalkChannel{secrets: secrets, client: hc})
	Register("email", &emailChannel{fallback: false, secrets: secrets})
	Register("webhook", &webhookChannel{secrets: secrets, client: hc})
	Register("fallback_email", &emailChannel{fallback: true, secrets: secrets})
}

func ScanAlertRuleParamsAtStartup(ctx context.Context, db *gorm.DB) {
	var params []string
	db.WithContext(ctx).Table("alert_rule").Pluck("params", &params)
	for _, p := range params {
		for _, k := range []string{"webhook_url", "smtp_pass", "secret"} {
			if strings.Contains(p, k) {
				log.Fatalf("[alert] FAIL-FAST: alert_rule.params contains sensitive key %q — move to secret-store", k)
			}
		}
	}
}
