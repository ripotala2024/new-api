package dummytick

import (
	"context"
	"log"
	"time"
)

// Run 是 W0 PoC dummy_tick 的执行函数
// 仅记录一行 tick 日志，验证调度框架基础功能
func Run(_ context.Context) error {
	log.Printf("[dummy_tick] tick at %s", time.Now().UTC().Format(time.RFC3339))
	return nil
}
