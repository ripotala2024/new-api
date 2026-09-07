// Package viewer 提供令牌自助查询的 HTTP 接口与页面。
//
// # 令牌如何变成查询条件
//
// 用户只输入自己的 API 令牌，不选站点。服务端按 TP_STATIONS 的声明顺序在各站点
// 依次调 GET /api/token/all/search 反查，命中即停，得到令牌名与余额；日志与统计
// 再按 token_name + username 过滤（官方 /api/log/ 与 /api/log/stat 的过滤维度），
// 口径与 ops-site 的日志归集一致。
//
// 命中的站点 id 回给前端，后续 overview/logs 直接带上它，避免每次重新遍历。
// 前端传来的 station 只作为提示：服务端仍会校验该站确实存在且令牌确实属于它。
//
// 用户令牌不落任何服务端存储，也不进日志；管理员 SK 只在服务端使用，绝不下发。
package viewer

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/token-portal/internal/config"
	"github.com/QuantumNous/new-api/token-portal/internal/upstream"
)

// Viewer 持有站点与其上游客户端。
type Viewer struct {
	stations []config.Station            // 保持 TP_STATIONS 的声明顺序，即查找优先级
	clients  map[string]*upstream.Client // key = station id
	cache    *responseCache              // overview/logs 成功响应短 TTL，少打主站
	locates  *locateCache                // 令牌 → 站点/身份，省 TokenSearch 配额
	logger   *slog.Logger
}

// New 构造 Viewer，为每个站点预建客户端。
func New(stations []config.Station, logger *slog.Logger) *Viewer {
	clients := make(map[string]*upstream.Client, len(stations))
	for _, s := range stations {
		clients[s.ID] = upstream.New(s.ID, s.BaseURL, s.SK, s.UID)
	}
	return &Viewer{
		stations: stations,
		clients:  clients,
		cache:    newResponseCache(defaultCacheTTL, defaultCacheMaxSize),
		locates:  newLocateCache(defaultLocateTTL, defaultLocateMaxSize),
		logger:   logger,
	}
}

// Register 将业务查询 API 挂到 mux（login/overview/logs）。
// SPA 与门户级接口由 shell 组装，本方法只负责 viewer 业务面。
func (v *Viewer) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/login", v.handleLogin)
	mux.HandleFunc("POST /api/overview", v.handleOverview)
	mux.HandleFunc("POST /api/logs", v.handleLogs)
	mux.HandleFunc("POST /api/token-detail", v.handleTokenDetail)
}

// located 是一次令牌定位的结果：命中的站点及其令牌记录。
type located struct {
	station config.Station
	client  *upstream.Client
	token   upstream.TokenRow
}

// 令牌定位的开销控制说明。
//
// 每个需要令牌的接口都得先 locate 一次，才能拿到 token_name + username 作
// 过滤条件。这里刻意不缓存「令牌 → 身份」的映射来跳过 TokenSearch：
//
// 余额与状态本就来自令牌记录本身，凭前端回传值直接返回等于把校验交给客户端，
// 伪造者只需猜中 token_name + username 就能读到他人余额和日志，而这远比猜中
// 完整令牌容易。令牌是本站唯一凭据，每次请求都必须由主站实际验证一次。
//
// 实际开销已经受控：前端回传上次命中的 station，locate 把它排到队首，正常
// 情况下只打 1 次单站 TokenSearch（而非遍历所有站）。真正需要省的是重复的
// 聚合统计 —— 见 handleLogs 与 handleOverview 的拆分：翻页只拉日志，
// 不重复触发 /api/log/stat。

// locateCached 是 locate 的带缓存入口，用于压低 SearchRateLimit 消耗。
//
// needFresh 决定命中缓存后是否仍回源：
//   - false：只需要身份字段（token_name / username / user_id）作过滤条件，
//     直接用缓存。日志与详情走这条 —— 它们展示的数据来自各自的上游接口，
//     令牌记录本身只是拿来定位的。
//   - true：调用方要展示令牌记录里的可变字段（余额、状态），必须回源。
//     概览走这条：额度卡显示的就是 remain_quota，给个几分钟前的值不可接受。
//
// 即便 needFresh 为 true 也不是白缓存：命中时能把站点直接定到位，
// 多站部署下省掉对其余站的遍历。
func (v *Viewer) locateCached(ctx context.Context, token, preferred string, needFresh bool) (located, error) {
	if stationID, row, ok := v.locates.Get(token); ok {
		if s, client, found := v.stationByID(stationID); found {
			if !needFresh {
				return located{station: s, client: client, token: row}, nil
			}
			// 需要实时字段：只借缓存把站点定到位，仍回源取最新记录。
			preferred = stationID
		}
	}

	found, err := v.locate(ctx, token, preferred)
	if err != nil {
		// 定位失败不写缓存。同时清掉可能存在的旧条目：令牌刚被删除时，
		// 不清会让用户在整个 TTL 内继续命中一个已失效的定位。
		v.locates.Invalidate(token)
		return located{}, err
	}
	v.locates.Set(token, found.station.ID, found.token)
	return found, nil
}

// stationByID 按 id 取站点及其客户端。station id 来自缓存而非请求，
// 但仍校验存在性：配置可能在缓存写入后被改过（站点删除/改名）。
func (v *Viewer) stationByID(id string) (config.Station, *upstream.Client, bool) {
	if id == "" {
		return config.Station{}, nil, false
	}
	for _, s := range v.stations {
		if s.ID != id {
			continue
		}
		client := v.clients[s.ID]
		if client == nil {
			return config.Station{}, nil, false
		}
		return s, client, true
	}
	return config.Station{}, nil, false
}

// locate 在站点集合内定位令牌。
//
// preferred 非空时先查该站（来自前端的命中缓存，省去重复遍历）；未命中再按声明
// 顺序遍历其余站点。全部查不到返回 errTokenNotFound。
//
// 单站查询出错（网络/鉴权）不终止遍历：某站挂了不该让其他站的用户查不了。
// 但若所有站都出错且无一命中，返回最后一个上游错误而非「不存在」，
// 否则会把「主站故障」误报成「令牌无效」，让人白折腾。
//
// 直接调用会每次都打主站 TokenSearch。除「必须回源」的场合外，
// 优先用 locateCached。
func (v *Viewer) locate(ctx context.Context, token, preferred string) (located, error) {
	key := normalizeKey(token)
	if key == "" {
		return located{}, errTokenNotFound
	}

	var lastErr error
	for _, s := range v.orderedStations(preferred) {
		client := v.clients[s.ID]
		if client == nil {
			continue
		}
		rows, _, err := client.TokenSearch(ctx, key, 1, 10)
		if err != nil {
			v.logger.Warn("站点令牌查询失败，继续查下一站", "station", s.ID, "err", err)
			lastErr = err
			continue
		}
		switch len(rows) {
		case 0:
			continue
		case 1:
			return located{station: s, client: client, token: rows[0]}, nil
		default:
			// 主站 token 参数是精确全匹配，正常只会命中 1 条。命中多条说明该站
			// 数据异常（同一密钥重复入库），跳过该站以免展示错人的数据。
			v.logger.Warn("同一密钥命中多条令牌，跳过该站", "station", s.ID, "count", len(rows))
			continue
		}
	}

	if lastErr != nil {
		return located{}, lastErr
	}
	return located{}, errTokenNotFound
}

// orderedStations 返回查找顺序：preferred 排首位，其余保持声明顺序。
// preferred 无效（不存在的 id）时退回纯声明顺序。
func (v *Viewer) orderedStations(preferred string) []config.Station {
	if preferred == "" {
		return v.stations
	}
	ordered := make([]config.Station, 0, len(v.stations))
	for _, s := range v.stations {
		if s.ID == preferred {
			ordered = append(ordered, s)
		}
	}
	for _, s := range v.stations {
		if s.ID != preferred {
			ordered = append(ordered, s)
		}
	}
	return ordered
}

// errTokenNotFound 表示令牌在所有已配置站点内都查不到。
var errTokenNotFound = errors.New("令牌不存在")

// normalizeKey 清掉用户粘贴时常带的首尾空白。
// sk- 前缀不在此处剥离：主站 SearchAllTokensForAdmin 自己会 TrimPrefix，
// 这里再剥一次会让 "sk-sk-xxx" 这类误输入意外通过。
func normalizeKey(token string) string {
	return strings.TrimSpace(token)
}
