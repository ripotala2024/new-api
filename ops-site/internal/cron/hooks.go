package cron

import (
	"context"
	"fmt"
	"log"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ops-site/internal/alert"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

// AlertOnConsecutiveFailures 返回一个 JobErrorHandler：
// 当某 job 最近 threshold 次记录全部为 fail 时，触发 alerter.Send。
func AlertOnConsecutiveFailures(threshold int) JobErrorHandler {
	return func(ctx context.Context, jobName string, err error) {
		statuses, queryErr := opsdb.LatestNByJob(ctx, deps.db, jobName, threshold)
		if queryErr != nil {
			log.Printf("[cron] AlertOnConsecutiveFailures query error for job=%s: %v", jobName, queryErr)
			return
		}
		if len(statuses) == 0 {
			return
		}

		// 严格模式：必须凑满 threshold 条
		if deps.cfg.CronStrictThreshold && len(statuses) < threshold {
			return
		}

		// 检查是否全部 fail
		for _, s := range statuses {
			if s != "fail" {
				return
			}
		}

		payload, _ := common.Marshal(alert.Payload{
			JobName:   jobName,
			LastErr:   err.Error(),
			FailCount: len(statuses),
		})
		dedupKey := fmt.Sprintf("cron-fail:%s", jobName)

		if sendErr := deps.alerter.Send(ctx, alert.DefaultChannels(), string(payload), dedupKey); sendErr != nil {
			log.Printf("[cron] alert.Send failed for job=%s: %v", jobName, sendErr)
		}
	}
}
