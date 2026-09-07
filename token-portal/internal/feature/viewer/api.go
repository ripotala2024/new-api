package viewer

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/token-portal/internal/upstream"
)

// 主站令牌状态取值。
const (
	tokenStatusEnabled  = 1
	tokenStatusDisabled = 2
	tokenStatusExpired  = 3
	tokenStatusExhaust  = 4
)

// logTypeConsume 是主站的「消费」日志类型，用于统计真实调用次数。
const logTypeConsume = 2

// logView 是下发给前端的日志行。
//
// 刻意不含主站的 other 原文与 username/group/ip —— 那些是运维视角信息，
// 自助查询页不需要，也不该外泄。缓存 token / 首字延迟已从 other 解析成独立字段。
type logView struct {
	ID               int64  `json:"id"`
	Type             int    `json:"type"`
	CreatedAt        int64  `json:"created_at"`
	ModelName        string `json:"model_name"`
	Quota            int64  `json:"quota"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	// CacheTokens 缓存读、CacheCreationTokens 缓存写入，两笔独立用量
	CacheTokens         int64 `json:"cache_tokens"`
	CacheCreationTokens int64 `json:"cache_creation_tokens"`
	UseTime             int64 `json:"use_time"`
	// Frt 首字延迟毫秒；仅流式且主站写入 other.frt 时 >0，非流为 0
	Frt      int64  `json:"frt"`
	IsStream bool   `json:"is_stream"`
	Content  string `json:"content"`
}

// tokenRequest 是需要令牌的接口的公共请求体。
// Station 可选，是上次登录命中的站点，仅作查找提示以省去重复遍历。
type tokenRequest struct {
	Token   string `json:"token"`
	Station string `json:"station"`
}

// handleLogin 在所有配置站点内定位令牌，回令牌名与命中的站点。
// 不签发会话 —— 令牌本身是凭据，由前端存 sessionStorage，每次请求带上。
func (v *Viewer) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req tokenRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if req.Token == "" {
		writeErr(w, http.StatusBadRequest, "请填写令牌")
		return
	}

	// 多站点串行遍历，超时按站点数放宽。
	ctx, cancel := context.WithTimeout(r.Context(), v.lookupTimeout())
	defer cancel()

	// 登录必须回源：下面要按实时 status 判断令牌是否被禁用/过期，
	// 拿几分钟前的缓存值会把已封禁的令牌放进来。
	found, err := v.locateCached(ctx, req.Token, req.Station, true)
	if err != nil {
		v.writeLocateErr(w, err)
		return
	}
	if msg, blocked := tokenBlockedReason(found.token); blocked {
		writeErr(w, http.StatusForbidden, msg)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"token_name":   found.token.Name,
		"station":      found.station.ID,
		"station_name": found.station.Name,
	})
}

// handleOverview 返回余额、已用额度、请求次数与聚合统计。
//
// 额度来自令牌记录（quota 原始整数，按站点展示配置换算）；请求次数与耗时分位
// 来自 /api/log/stat，与日志归集同源。
//
// 成功响应按「完整令牌哈希 + 筛选」缓存 60s：HIT 跳过 locate 与主站统计，
// 少打上游；这不是缓存「令牌→身份」映射（见 viewer.go 的 locate 安全注释）。
func (v *Viewer) handleOverview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		tokenRequest
		// 统计随筛选条件变化；额度与令牌状态不受影响（它们来自令牌记录本身）
		ModelName string `json:"model_name"`
		StartSec  int64  `json:"start_timestamp"`
		EndSec    int64  `json:"end_timestamp"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if req.Token == "" {
		writeErr(w, http.StatusBadRequest, "请填写令牌")
		return
	}

	startSec, endSec := clampRange(req.StartSec, req.EndSec)
	cacheKey := overviewCacheKey(req.Token, req.Station, req.ModelName, startSec, endSec)
	if body, ok := v.cache.Get(cacheKey); ok {
		writeJSONBytes(w, http.StatusOK, body)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), v.lookupTimeout())
	defer cancel()

	// 概览必须回源：额度卡直接展示 remain_quota / used_quota，
	// 这两个值每次调用都在变，缓存值会让用户看到过期余额。
	found, err := v.locateCached(ctx, req.Token, req.Station, true)
	if err != nil {
		v.writeLocateErr(w, err)
		return
	}
	tk := found.token

	// 展示配置拿不到时退回默认（USD / 500000），不阻断额度展示。
	cur, err := found.client.CurrencyConfig(ctx)
	if err != nil {
		v.logger.Warn("取展示配置失败，按默认换算", "station", found.station.ID, "err", err)
		cur = upstream.CurrencyConfig{}
	}
	// scale 一并下发：日志表格要按同一口径把每行 quota 换算成金额，
	// 否则同一笔消费在概览（金额）与日志（原始整数）会显示成两个数。
	scale, symbol, isTokens := cur.DisplayScale()

	resp := map[string]any{
		"station":      found.station.ID,
		"station_name": found.station.Name,
		"token_name":   tk.Name,
		"status":       tk.Status,
		"status_text":  tokenStatusText(tk.Status),
		// owner/dept 是令牌自身的归属信息，持有者本人查询自己的令牌，
		// 不算越权外泄；主站未挂部门时 dept 为空，前端显示 —。
		"owner":         tk.Username,
		"dept":          tk.DeptName,
		"group":         tk.Group,
		"remark":        tk.Remark,
		"symbol":        symbol,
		"is_tokens":     isTokens,
		"quota_scale":   scale,
		"unlimited":     tk.UnlimitedQuota,
		"remain":        cur.QuotaToDisplay(tk.RemainQuota),
		"used":          cur.QuotaToDisplay(tk.UsedQuota),
		"rpm_limit":     tk.RPMLimit,
		"expired_time":  tk.ExpiredTime,
		"created_time":  tk.CreatedTime,
		"accessed_time": tk.AccessedTime,
	}

	// 统计失败只降级这几项，额度照常展示。
	filter := upstream.LogFilter{
		Type:      logTypeConsume,
		TokenName: tk.Name,
		Username:  tk.Username,
		ModelName: req.ModelName,
		StartSec:  startSec,
		EndSec:    endSec,
	}
	if stat, err := found.client.LogStat(ctx, filter); err == nil {
		resp["request_count"] = stat.Total
		resp["success_count"] = stat.SuccessCount
		resp["failed_count"] = stat.FailedCount
		resp["consumed"] = cur.QuotaToDisplay(int64(stat.Quota))
		resp["rpm"] = stat.Rpm
		resp["tpm"] = stat.Tpm
		resp["use_time_avg"] = stat.UseTimeAvg
		resp["use_time_p95"] = stat.UseTimeP95
		resp["frt_avg"] = stat.FrtAvg
	} else {
		v.logger.Warn("取聚合统计失败，overview 降级", "station", found.station.ID, "err", err)
	}

	writeJSONCached(w, v.cache, cacheKey, resp)
}

// handleLogs 返回该令牌的日志分页，走官方 /api/log/ 的服务端分页。
// 成功响应缓存策略与 handleOverview 相同。
func (v *Viewer) handleLogs(w http.ResponseWriter, r *http.Request) {
	var body struct {
		tokenRequest
		Page      int    `json:"page"`
		PageSize  int    `json:"page_size"`
		Type      int    `json:"type"`
		ModelName string `json:"model_name"`
		StartSec  int64  `json:"start_timestamp"`
		EndSec    int64  `json:"end_timestamp"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if body.Token == "" {
		writeErr(w, http.StatusBadRequest, "请填写令牌")
		return
	}

	startSec, endSec := clampRange(body.StartSec, body.EndSec)
	page := max(body.Page, 1)
	cacheKey := logsCacheKey(body.Token, body.Station, body.ModelName, body.Type, startSec, endSec, page, body.PageSize)
	if cached, ok := v.cache.Get(cacheKey); ok {
		writeJSONBytes(w, http.StatusOK, cached)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), v.lookupTimeout())
	defer cancel()

	// 日志可用缓存定位：下面只取 Name / Username / ID 作过滤条件，全是不变
	// 字段，日志内容本身来自 /api/log/。翻页是最高频操作，这里省下的
	// TokenSearch 配额最多。
	found, err := v.locateCached(ctx, body.Token, body.Station, false)
	if err != nil {
		v.writeLocateErr(w, err)
		return
	}

	filter := upstream.LogFilter{
		Type:      body.Type,
		TokenName: found.token.Name,
		Username:  found.token.Username,
		ModelName: body.ModelName,
		StartSec:  startSec,
		EndSec:    endSec,
	}
	rows, total, err := found.client.LogList(ctx, filter, body.Page, body.PageSize)
	if err != nil {
		v.writeLocateErr(w, err)
		return
	}

	// 同名令牌在主站可能属于不同用户，locate 已锁定 username，
	// 这里再按 token_id 精确过滤，避免同名跨用户串数据。
	//
	// 转成 logView 而非直接透传：主站 other 字段含模型倍率、渠道亲和等
	// 内部信息，不该下发给终端用户，只取其中的缓存 token 与首字延迟。
	filtered := make([]logView, 0, len(rows))
	for _, row := range rows {
		if row.TokenID != 0 && row.TokenID != found.token.ID {
			continue
		}
		filtered = append(filtered, logView{
			ID:                  row.ID,
			Type:                row.Type,
			CreatedAt:           row.CreatedAt,
			ModelName:           row.ModelName,
			Quota:               row.Quota,
			PromptTokens:        row.PromptTokens,
			CompletionTokens:    row.CompletionTokens,
			CacheTokens:         row.CacheTokens(),
			CacheCreationTokens: row.CacheCreationTokens(),
			UseTime:             row.UseTime,
			Frt:                 row.FrtMs(),
			IsStream:            row.IsStream,
			Content:             row.Content,
		})
	}

	writeJSONCached(w, v.cache, cacheKey, map[string]any{
		"logs":      filtered,
		"total":     total,
		"page":      page,
		"page_size": body.PageSize,
		"station":   found.station.ID,
	})
}

// groupView 是下发给前端的一个绑定分组。
//
// Rank 由 Groups 数组下标推出（1 起）：主站的 groups 数组本身有序，顺序即路由
// 优先级，没有独立的 priority 数字字段。
type groupView struct {
	Name string `json:"name"`
	Rank int    `json:"rank"`
	// Ratio 是计费倍率。分组元信息取不到时为 nil，前端显示 —。
	Ratio       *float64              `json:"ratio"`
	Description string                `json:"description"`
	Models      []upstream.GroupModel `json:"models"`
}

// handleTokenDetail 返回令牌档案与其绑定分组、各分组可用模型。
//
// 与 overview 的分工：overview 答「还剩多少、这段时间调得怎样」，本接口答
// 「这个令牌是什么、能调哪些模型」。分组元信息与模型清单都与时间筛选无关，
// 故不接受筛选参数，缓存 key 只含令牌与站点。
//
// 降级策略：分组元信息（倍率/描述）与模型清单任一失败都不阻断响应 —— 分组名
// 与优先级来自令牌记录本身，那是本页的主干信息，不该被附属数据拖垮。
func (v *Viewer) handleTokenDetail(w http.ResponseWriter, r *http.Request) {
	var req tokenRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if req.Token == "" {
		writeErr(w, http.StatusBadRequest, "请填写令牌")
		return
	}

	cacheKey := detailCacheKey(req.Token, req.Station)
	if body, ok := v.cache.Get(cacheKey); ok {
		writeJSONBytes(w, http.StatusOK, body)
		return
	}

	// 比 lookupTimeout 再宽一档：locate 之后还要拉分组元信息与全量模型清单
	// （后者可能翻多页），共用 locate 的预算会让模型清单频繁降级为空。
	ctx, cancel := context.WithTimeout(r.Context(), v.detailTimeout())
	defer cancel()

	// 详情回源：本页展示 status 与 accessed_time（「最后使用」），
	// 叠加 locate 缓存会让这两项明显滞后。响应本身已有 60s 缓存兜住频次。
	found, err := v.locateCached(ctx, req.Token, req.Station, true)
	if err != nil {
		v.writeLocateErr(w, err)
		return
	}
	tk := found.token

	resp := map[string]any{
		"station":       found.station.ID,
		"station_name":  found.station.Name,
		"token_name":    tk.Name,
		"status":        tk.Status,
		"status_text":   tokenStatusText(tk.Status),
		"owner":         tk.Username,
		"dept":          tk.DeptName,
		"remark":        tk.Remark,
		"rpm_limit":     tk.RPMLimit,
		"expired_time":  tk.ExpiredTime,
		"created_time":  tk.CreatedTime,
		"accessed_time": tk.AccessedTime,
		// auto 分组不列分组清单，前端据此改文案（自动路由由主站择优）
		"auto_route":          tk.Group == upstream.GroupAuto,
		"smart_route_enabled": tk.SmartRouteEnabled,
		"cross_group_retry":   tk.CrossGroupRetry,
		"model_limits":        tk.ModelLimitsList(),
	}

	names := tk.GroupsList()
	groups := make([]groupView, 0, len(names))
	if len(names) > 0 {
		// 分组元信息以令牌所有者为口径，不是管理员口径（见 UserGroups 注释）。
		metas, _, err := found.client.UserGroups(ctx, tk.UserID)
		if err != nil {
			v.logger.Warn("取分组元信息失败，倍率与描述降级",
				"station", found.station.ID, "user_id", tk.UserID, "err", err)
		}
		// 模型清单拉全量后按分组取用；失败时分组仍列出，只是没有模型胶囊。
		modelsByGroup, err := found.client.GroupModels(ctx)
		if err != nil {
			v.logger.Warn("取模型清单失败，分组模型清单降级",
				"station", found.station.ID, "err", err)
		}

		limits := tk.ModelLimitsList()
		for i, name := range names {
			g := groupView{Name: name, Rank: i + 1, Models: []upstream.GroupModel{}}
			if meta, ok := metas[name]; ok {
				if ratio, ok := meta.RatioValue(); ok {
					g.Ratio = &ratio
				}
				// display_name 仅 tag 模式下有值，此时 desc 才是真正的说明文案
				g.Description = meta.Desc
			}
			// 令牌级白名单与分组可用模型是交集：只列真正调得通的
			g.Models = filterByModelLimits(modelsByGroup[name], limits)
			groups = append(groups, g)
		}
	}
	resp["groups"] = groups

	writeJSONCached(w, v.cache, cacheKey, resp)
}

// filterByModelLimits 按令牌级模型白名单收窄分组可用模型。
// limits 为空表示未启用白名单，原样返回。
func filterByModelLimits(models []upstream.GroupModel, limits []string) []upstream.GroupModel {
	if len(models) == 0 {
		return []upstream.GroupModel{}
	}
	if len(limits) == 0 {
		return models
	}
	allowed := make(map[string]bool, len(limits))
	for _, l := range limits {
		allowed[l] = true
	}
	out := make([]upstream.GroupModel, 0, len(models))
	for _, m := range models {
		if allowed[m.Name] {
			out = append(out, m)
		}
	}
	return out
}

// maxRangeDays 是允许查询的最长时间跨度。
//
// /api/log/stat 是主站的聚合查询，扫描量随区间线性增长。自定义区间来自
// 客户端，若不设上限会拖垮主站。页面快捷最长「近 1 个月」，自定义上限
// 与前端 MAX_RANGE_DAYS 对齐为 60 天；客户端绕过时服务端仍收窄。
const maxRangeDays = 60

// clampRange 归一时间区间，防止客户端传入过宽或倒置的范围拖累主站。
//
// 语义：两端都为 0 时返回 0（不设边界，由主站按默认范围处理）；只给下界时
// 补当前时间为上界；上下界倒置时交换；跨度超过 maxRangeDays 时向前收窄上界。
func clampRange(startSec, endSec int64) (int64, int64) {
	if startSec <= 0 && endSec <= 0 {
		return 0, 0
	}
	if endSec <= 0 {
		endSec = time.Now().Unix()
	}
	if startSec > 0 && startSec > endSec {
		startSec, endSec = endSec, startSec
	}
	if startSec > 0 {
		const maxSpan = int64(maxRangeDays) * 24 * 3600
		if endSec-startSec > maxSpan {
			endSec = startSec + maxSpan
		}
	}
	return startSec, endSec
}

// lookupTimeout 给一次请求的整体预算。定位可能串行走完所有站点，
// 故按站点数放宽，同时设上限避免前端长时间挂起。
func (v *Viewer) lookupTimeout() time.Duration {
	const perStation = 15 * time.Second
	const ceiling = 60 * time.Second
	budget := time.Duration(len(v.stations)) * perStation
	if budget > ceiling {
		return ceiling
	}
	if budget < perStation {
		return perStation
	}
	return budget
}

// detailTimeout 给详情接口的预算：locate 之后还有分组元信息与全量模型清单两趟
// 调用，后者按 100/页翻页。在 lookupTimeout 之上加固定余量，上限同样兜住，
// 免得主站慢时前端长时间空转。
func (v *Viewer) detailTimeout() time.Duration {
	const extra = 20 * time.Second
	const ceiling = 90 * time.Second
	budget := v.lookupTimeout() + extra
	if budget > ceiling {
		return ceiling
	}
	return budget
}

// tokenBlockedReason 判断令牌是否处于不可用状态。
func tokenBlockedReason(tk upstream.TokenRow) (string, bool) {
	switch tk.Status {
	case tokenStatusEnabled:
		return "", false
	case tokenStatusDisabled:
		return "该令牌已被禁用", true
	case tokenStatusExpired:
		return "该令牌已过期", true
	case tokenStatusExhaust:
		return "该令牌额度已耗尽", true
	default:
		return "该令牌状态异常", true
	}
}

func tokenStatusText(status int) string {
	switch status {
	case tokenStatusEnabled:
		return "正常"
	case tokenStatusDisabled:
		return "已禁用"
	case tokenStatusExpired:
		return "已过期"
	case tokenStatusExhaust:
		return "已耗尽"
	default:
		return "未知"
	}
}

// writeLocateErr 把定位与查询错误翻译成对用户可读的响应。
// 令牌查不到回 401（让页面回登录），上游故障回 502。
func (v *Viewer) writeLocateErr(w http.ResponseWriter, err error) {
	if errors.Is(err, errTokenNotFound) {
		writeErr(w, http.StatusUnauthorized, "令牌不存在，请检查是否复制完整")
		return
	}
	var ue *upstream.Error
	if errors.As(err, &ue) {
		// 限流按 429 原样下发，让前端能识别并走「保留数据 + 轻提示」路径。
		// 若混入 502，前端只能当故障处理，会把用户已看到的数据一起否掉。
		if ue.RateLimited() {
			v.logger.Warn("上游限流", "station", ue.Station)
			writeErr(w, http.StatusTooManyRequests, "查询过于频繁，请稍后再试")
			return
		}
		v.logger.Error("上游查询失败", "station", ue.Station, "code", ue.Code, "msg", ue.Msg)
		writeErr(w, http.StatusBadGateway, "查询失败，站点暂时不可用："+ue.Msg)
		return
	}
	v.logger.Error("查询失败", "err", err)
	writeErr(w, http.StatusInternalServerError, "查询失败")
}

func decodeBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(dst); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// writeJSONBytes 写出已序列化的 JSON（缓存 HIT 路径）。
func writeJSONBytes(w http.ResponseWriter, code int, body []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_, _ = w.Write(body)
}

// writeJSONCached 序列化成功体、写入缓存后响应。序列化失败时退回 writeJSON 且不缓存。
func writeJSONCached(w http.ResponseWriter, c *responseCache, key string, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		writeJSON(w, http.StatusOK, v)
		return
	}
	// Encoder 会追加换行；缓存与 HIT 统一不追加，避免二次命中 body 差一个 \n。
	c.Set(key, raw)
	writeJSONBytes(w, http.StatusOK, raw)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
