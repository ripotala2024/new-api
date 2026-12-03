// Package station 维护主站注册表，按 id 取 {base_url, sk, uid}。支持运行期热重载。
package station

import (
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

// Station 是单个主站条目（SK 与分析站 SK 已解出真值）。
type Station struct {
	ID, Name, BaseURL, SK string
	UID                   int
	// IsMain 标记该站是否为「主站」。日志归集跨站追链时，上游请求 ID 仅在主站集合内检索。
	IsMain bool
	// LatmonDisabled / ErrmonDisabled 标记是否关闭该站的延迟预警 / 报错监控定时拉取。
	// 零值 false 即默认开启，保证未显式配置时向后兼容。
	LatmonDisabled bool
	ErrmonDisabled bool
	// AnalyticsURL / AnalyticsSK 为该站点对应分析站的嵌入地址（HTTPS origin）与共享签名密钥（≥32 字节）。
	AnalyticsURL string
	AnalyticsSK  string
}

// LatmonEnabled 返回该站是否启用延迟预警定时拉取。
func (s Station) LatmonEnabled() bool { return !s.LatmonDisabled }

// ErrmonEnabled 返回该站是否启用报错监控定时拉取。
func (s Station) ErrmonEnabled() bool { return !s.ErrmonDisabled }

// NormalizeAnalyticsOrigin 校验并规范化分析站 origin（要求 https://host[:port]，无路径、查询串、fragment 与 userinfo）。
// 与分析站 v2 嵌入协议 embedOrigin 保持完全一致，防止 CSP frame-ancestors 注入与端口/大小写差异。
func NormalizeAnalyticsOrigin(raw string) (*url.URL, bool) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" || len(trimmed) > 512 || strings.ContainsAny(trimmed, " \t\r\n;,'\"*\\") {
		return nil, false
	}
	u, err := url.Parse(trimmed)
	if err != nil || u == nil || u.Scheme != "https" || u.Hostname() == "" ||
		u.User != nil || u.Path != "" || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return nil, false
	}
	host := strings.ToLower(u.Hostname())
	if net.ParseIP(host) == nil {
		for _, c := range host {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '-') {
				return nil, false
			}
		}
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return nil, false
		}
		if n != 443 {
			host += ":" + strconv.Itoa(n)
		}
	}
	return &url.URL{Scheme: "https", Host: host}, true
}

// HasAnalytics 判断该站点是否已配置可用的分析站嵌入地址与可复用的管理员凭据（v2 协议不再要求单独配置旧版嵌入 SK）。
func (s Station) HasAnalytics() bool {
	if strings.TrimSpace(s.SK) == "" || s.UID <= 0 {
		return false
	}
	_, ok := NormalizeAnalyticsOrigin(s.AnalyticsURL)
	return ok
}

// Registry 保存有序 station 列表与默认站 id，支持并发读 + 热重载。
type Registry struct {
	mu        sync.RWMutex
	stations  []Station
	byID      map[string]Station
	defaultID string
}

// New 用有序 station 列表与默认站 id 构建注册表。
func New(stations []Station, defaultID string) *Registry {
	r := &Registry{}
	r.Reload(stations, defaultID)
	return r
}

// Reload 加写锁整体替换内存快照（增删改站点后调用，热重载生效）。
func (r *Registry) Reload(stations []Station, defaultID string) {
	byID := make(map[string]Station, len(stations))
	for _, s := range stations {
		byID[s.ID] = s
	}
	if defaultID == "" && len(stations) > 0 {
		defaultID = stations[0].ID
	}
	r.mu.Lock()
	r.stations, r.byID, r.defaultID = stations, byID, defaultID
	r.mu.Unlock()
}

// Get 按 id 取 station，第二返回值表示是否存在。
func (r *Registry) Get(id string) (Station, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.byID[id]
	return s, ok
}

// Default 返回默认 station（缺省取列表首个）。
func (r *Registry) Default() Station {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if s, ok := r.byID[r.defaultID]; ok {
		return s
	}
	if len(r.stations) > 0 {
		return r.stations[0]
	}
	return Station{}
}

// All 返回有序 station 列表副本。
func (r *Registry) All() []Station {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Station, len(r.stations))
	copy(out, r.stations)
	return out
}

// MainStations 返回被标记为主站（IsMain）的站点子集，保持原有序。
// 日志归集跨站追链用它把上游请求 ID 的检索范围限定在主站集合。
func (r *Registry) MainStations() []Station {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Station, 0, len(r.stations))
	for _, s := range r.stations {
		if s.IsMain {
			out = append(out, s)
		}
	}
	return out
}

// BusinessStations 返回未被标记为主站的站点子集（即业务站），保持原有序。
// 客户侧报错事件只由业务站日志创建，故报错监控的拉取范围是主站集合的补集。
func (r *Registry) BusinessStations() []Station {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Station, 0, len(r.stations))
	for _, s := range r.stations {
		if !s.IsMain {
			out = append(out, s)
		}
	}
	return out
}
