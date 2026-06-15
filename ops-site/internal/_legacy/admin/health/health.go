package health

import (
	"sync"
	"time"
)

// Source 健康状态来源枚举
const (
	SourceStartupProbe = "startup_probe"
	SourceRuntime401   = "runtime_401"
	SourceCronSignal   = "cron_signal"
	SourceSynced       = "synced"
)

// Snapshot admin token 健康状态快照
type Snapshot struct {
	AdminTokenHealthy bool      `json:"adminTokenHealthy"`
	LastFailReason    string    `json:"lastFailReason"`
	LastFailAt        time.Time `json:"lastFailAt"`
	Source            string    `json:"source"`
}

var (
	mu    sync.RWMutex
	state = Snapshot{
		AdminTokenHealthy: true,
		Source:            SourceStartupProbe,
	}
)

// MarkUnhealthy 标记为不健康
func MarkUnhealthy(reason, source string) {
	if reason == "" {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	state.AdminTokenHealthy = false
	state.LastFailReason = reason
	state.LastFailAt = time.Now().UTC()
	state.Source = source
}

// MarkHealthy 标记为健康
func MarkHealthy(source string) {
	mu.Lock()
	defer mu.Unlock()
	state.AdminTokenHealthy = true
	state.LastFailReason = ""
	state.LastFailAt = time.Time{}
	state.Source = source
}

// Get 获取当前健康状态快照
func Get() Snapshot {
	mu.RLock()
	defer mu.RUnlock()
	return state
}
