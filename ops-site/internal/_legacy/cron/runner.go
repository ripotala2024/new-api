package cron

import (
	"context"
	"fmt"
	"log"
	"runtime/debug"
	"time"

	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

// wrappedRun 返回 gocron 真正执行的闭包。
// 负责：开 history 行 → withTimeout → recover panic → 写回 history → 异步 OnError。
func wrappedRun(db *gorm.DB, spec JobSpec, defaultTimeout time.Duration) func() {
	timeout := spec.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}

	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		// 开 history 行
		rowID, err := opsdb.InsertRunning(ctx, db, spec.Name)
		if err != nil {
			log.Printf("[cron] failed to insert history for job=%s: %v", spec.Name, err)
			return
		}

		var runErr error
		func() {
			defer func() {
				if r := recover(); r != nil {
					stack := string(debug.Stack())
					if len(stack) > 1024 {
						stack = stack[:1024]
					}
					runErr = fmt.Errorf("panic: %v\n%s", r, stack)
				}
			}()
			runErr = spec.Run(ctx)
		}()

		status := "success"
		errMsg := ""
		if runErr != nil {
			status = "fail"
			errMsg = runErr.Error()
		}

		if err := opsdb.MarkFinished(context.Background(), db, rowID, status, errMsg); err != nil {
			log.Printf("[cron] failed to mark finished for job=%s id=%d: %v", spec.Name, rowID, err)
		}

		// OnError 异步执行，不阻塞下次调度
		if runErr != nil && spec.OnError != nil {
			go spec.OnError(context.Background(), spec.Name, runErr)
		}
	}
}
