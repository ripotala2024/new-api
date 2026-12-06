package service

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/bytedance/gopkg/util/gopool"
)

const usageReconciliationSyncInterval = 15 * time.Second

// StartUsageReconciliationSync retries only the cache projection of committed
// financial receipts. It never replays the SQL adjustment, so a restart cannot
// double charge or double refund a request.
func StartUsageReconciliationSync() {
	gopool.Go(func() {
		run := func() {
			receipts, err := model.GetPendingUsageReconciliations(100)
			if err != nil {
				logger.LogWarn(context.Background(), common.LogText("usage reconciliation cache recovery query failed: %v", err))
				return
			}
			for i := range receipts {
				if err := model.SyncUsageReconciliationCache(&receipts[i]); err != nil {
					logger.LogWarn(context.Background(), common.LogText("usage reconciliation cache recovery failed: receipt=%d attempts=%d error=%v", receipts[i].Id, receipts[i].CacheSyncAttempts, err))
				}
			}
		}
		run()
		ticker := time.NewTicker(usageReconciliationSyncInterval)
		defer ticker.Stop()
		for range ticker.C {
			run()
		}
	})
}
