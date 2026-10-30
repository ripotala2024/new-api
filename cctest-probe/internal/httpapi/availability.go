package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/cctest-probe/internal/availability"
	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/redact"
	"github.com/QuantumNous/new-api/cctest-probe/internal/settings"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// 公开面的探针结果归类。未登录只看到这三类。
//
// 不下发四态细分是因为细分本身在泄漏架构信息：bad_response 告诉外人我们
// 前面有个会改写响应的中间层，transport_error 暴露网络拓扑特征。
const (
	// ProbeClassOK 探通了。
	ProbeClassOK = "ok"
	// ProbeClassFailed 目标站侧失败——客户此刻真的用不了。
	ProbeClassFailed = "failed"
	// ProbeClassNoData 我们没拿到有效观测（探针侧问题）。
	//
	// 必须与 failed 分开：transport_error 可能是我们自己的网络、DNS、
	// 容器出口的问题，对公开面报 failed 等于凭空指控自己的服务挂了。
	// 这与质量侧把 platform_error 归成 no_data 是同一条产品底线。
	ProbeClassNoData = "no_data"
)

// uptimeWindow 是可用率的统计窗口。
//
// 取 24 小时：短于此会让一次短暂故障把数字砸得很低而无法反映"今天整体
// 如何"，长于此则故障恢复后数字迟迟不回升，运维会以为还没好。
const uptimeWindow = 24 * time.Hour

// probeListLimit 是探针序列的返回条数上限，供气泡展示近期记录。
const probeListLimit = 20

// ProbeView 是对外的探针记录视图。
//
// 敏感字段一律指针 + omitempty：isAdmin=false 时置 nil，序列化后**键整个
// 消失**。这比"置零值"更强——前端拿不到键就不可能误渲染，而
// http_status=0 很容易被当成一个真实状态码显示出来。
type ProbeView struct {
	TierID string `json:"tier_id"`
	// GroupID 对两种角色都下发：公开页靠它分区。它是结构信息而非凭据。
	GroupID string `json:"group_id"`
	Model   string `json:"model"`
	// Outcome 对未登录是归并后的三类，对管理员是四态原值。
	Outcome   string `json:"outcome"`
	LatencyMs int64  `json:"latency_ms"`
	ProbedAt  int64  `json:"probed_at"`

	// 以下仅管理员可见。
	HTTPStatus   *int    `json:"http_status,omitempty"`
	ErrorMessage *string `json:"error_message,omitempty"`
	Provider     string  `json:"provider,omitempty"`
	Source       string  `json:"source,omitempty"`
	// RoundVerdict 不下发给未登录：它是内部判据，公开面的 no_data
	// 已经把结论说完了。
	RoundVerdict string `json:"round_verdict,omitempty"`
}

// SanitizeProbe 是**唯一**允许产出对外探针记录的函数。
//
// 所有返回探针数据的 handler 都必须经此出口。在每个 handler 里各写一遍
// 字段筛选，漏一处就是一次数据泄漏，而新增端点时漏掉几乎是必然的。
func SanitizeProbe(p store.Probe, isAdmin bool) ProbeView {
	v := ProbeView{
		TierID:    p.TierID,
		GroupID:   p.GroupID,
		Model:     p.Model,
		Outcome:   p.Outcome,
		LatencyMs: p.LatencyMs,
		ProbedAt:  p.ProbedAt,
	}
	if !isAdmin {
		v.Outcome = publicProbeClass(p.Outcome, p.RoundVerdict)
		return v
	}

	v.Provider = p.Provider
	v.Source = p.Source
	v.RoundVerdict = p.RoundVerdict
	if p.HTTPStatus != 0 {
		status := p.HTTPStatus
		v.HTTPStatus = &status
	}
	// 即便是管理员，错因里的凭据也要抹掉：探针错因是目标站的原始响应，
	// 比质量侧（cctest 转述）带凭据的概率更高。
	v.ErrorMessage = optionalString(redact.Credentials(p.ErrorMessage))
	return v
}

// SanitizeProbes 批量脱敏。
func SanitizeProbes(probes []store.Probe, isAdmin bool) []ProbeView {
	out := make([]ProbeView, 0, len(probes))
	for _, p := range probes {
		out = append(out, SanitizeProbe(p, isAdmin))
	}
	return out
}

// publicProbeClass 把四态归并成公开面的三类。
//
// no_data 的判据是 **round_verdict 而非 outcome**：只有被判为探针侧异常
// 的那些轮才是"我们没有有效观测"。正常轮里的 transport_error 是实打实的
// 目标站失败，对外必须显示 failed——客户此刻确实连不上。
//
// 按 outcome 归并（曾经的写法）会在目标站连不上时对客户显示"无有效观测"，
// 把一次真实故障粉饰成监控缺数据。
func publicProbeClass(outcome, roundVerdict string) string {
	if roundVerdict == store.RoundProbeSide {
		return ProbeClassNoData
	}
	switch outcome {
	case store.OutcomeOK:
		return ProbeClassOK
	case store.OutcomeHTTPError, store.OutcomeBadResponse, store.OutcomeTransportError:
		return ProbeClassFailed
	default:
		// 未知 outcome（将来新增的判定）归成 no_data 而非 failed：
		// 不认识的结果不该被当成"服务挂了"。
		return ProbeClassNoData
	}
}

// availModelView 是看板上一个组合的完整状态。
type availModelView struct {
	SkipReason string `json:"skip_reason,omitempty"`
	Model      string `json:"model"`
	Status     string `json:"status"`

	Latest *ProbeView `json:"latest"`

	// UptimePercent 为 nil 表示窗口内没有有效样本。
	//
	// 必须可空：报 0 会在页面上显示成"全程挂着"，而真相是还没攒够样本
	// （新加的模型、刚清理完的库、刚重启的服务）。
	UptimePercent *float64 `json:"uptime_percent"`
	SampleCount   int      `json:"sample_count"`
	// okCount 不下发，只供分组聚合用。
	//
	// 必须带着整数走：从 UptimePercent 反推 OK 数要先除再乘，int() 截断，
	// 最坏把分组可用率腰斩（3 个模型各 2/3 会算成 33% 而非 67%）。
	// UptimePercent 是展示值，不是真相的来源。
	okCount int
	// ProbeSideCount 被排除出可用率的探针侧失败数。这个数字高说明我们
	// 自己的监控有问题，而不是目标站有问题。
	ProbeSideCount int `json:"probe_side_count"`

	ConsecutiveFails int `json:"consecutive_fails"`
	ConsecutiveOKs   int `json:"consecutive_oks"`
	// ChangedAt 状态翻转时刻，供页面显示"已故障多久"。
	ChangedAt int64 `json:"changed_at"`
	// NextProbe 下次探测时刻，0 表示永不触发（停用或表达式不可达）。
	//
	// 必须给：节奏一旦可在页面上改，就有"被改成永不触发"或"被关掉"的
	// 可能，而挂着一个停止更新的绿灯是最坏的失效模式。
	NextProbe int64 `json:"next_probe"`
}

// availGroupView 是看板的分组层：一条上游线路。
//
// 聚合字段（UpCount/DownCount/UnknownCount/UptimePercent）在服务端算：
// 前端折叠头要显示它们，23 个分组各在前端遍历一遍不划算，而两端各算
// 一遍迟早会漂移。
type availGroupView struct {
	GroupID string `json:"group_id"`
	// GroupName 是中文分组名，对两种角色都下发——客户需要看懂自己用的
	// 是哪条线路，而这正是他们在商务沟通里听到的那个名字。
	GroupName string `json:"group_name"`
	// ClientProfile 非空表示该分组需要特殊客户端特征才能探通。只对
	// 管理员下发：它是我们的探针实现细节，对客户没有意义。
	ClientProfile string `json:"client_profile,omitempty"`

	// Disabled 表示这条线路已停用。**只会出现在管理员的响应里**——
	// 客户侧的停用分组整个不下发（见 handleAvailability），对客户来说
	// "这条线路不提供了"，挂一条灰条只会引起询问。
	//
	// 管理员这边要留痕：不显示的话排障时看不出"这条线路曾经在探、现在被
	// 人停了"，而那正是"为什么它不更新了"的答案。
	Disabled bool `json:"disabled,omitempty"`

	Models []availModelView `json:"models"`

	// 折叠头用的聚合。
	UpCount      int `json:"up_count"`
	DownCount    int `json:"down_count"`
	UnknownCount int `json:"unknown_count"`
	// UptimePercent 是该分组全部样本的合并可用率，nil 表示没有有效样本。
	UptimePercent *float64 `json:"uptime_percent"`
	// ProbeSideCount 被排除出可用率的探针侧失败数。
	//
	// 折叠态下这是唯一能看出"分母被削薄"的信号——client_profile 失效会让
	// 整个分组被判探针侧异常，而那时的可用率不是"服务好着"而是"没在看"。
	ProbeSideCount int `json:"probe_side_count"`
}

type availTierView struct {
	ID     string           `json:"id"`
	Name   string           `json:"name"`
	Groups []availGroupView `json:"groups"`
}

// handleAvailability 返回可用性看板数据。
//
// 以配置为骨架而非以数据为骨架：从未探测过的组合也要出现，否则页面
// "少一行"，看不出是没探还是没配。
func (s *Server) handleAvailability(w http.ResponseWriter, r *http.Request) {
	isAdmin := s.auth.IsAdmin(r)
	snap := s.live.Current()
	cfg := snap.Cfg
	now := time.Now()
	since := now.Add(-uptimeWindow).Unix()

	latest, err := s.store.LatestProbePerCombo(r.Context())
	if err != nil {
		s.fail(w, "查询最新探针", err)
		return
	}
	byCombo := make(map[string]store.Probe, len(latest))
	for _, p := range latest {
		byCombo[store.ComboKey(p.TierID, p.GroupID, p.Model)] = p
	}

	states, err := s.store.AllProbeStates(r.Context())
	if err != nil {
		s.fail(w, "查询可用性状态", err)
		return
	}
	stateByCombo := make(map[string]store.ProbeState, len(states))
	for _, st := range states {
		stateByCombo[store.ComboKey(st.TierID, st.GroupID, st.Model)] = st
	}

	// 一次查出全部组合的可用率，而非每个组合一次聚合扫描。
	// 这是个公开免鉴权端点且嵌入页每分钟自刷，N+1 会把单次请求放大成
	// N 次全表聚合。
	statsByCombo, err := s.store.UptimeStatsPerCombo(r.Context(), since)
	if err != nil {
		s.fail(w, "统计可用率", err)
		return
	}

	// 以配置为骨架：库里可能留着已从 yaml 删掉的分组的状态行，那些不该
	// 显示——否则删一个分组后它会永远挂在页面上，状态不再更新。
	tiers := make([]availTierView, 0, len(cfg.Tiers))
	for _, tier := range cfg.Tiers {
		groups := cfg.GroupsByTier(tier.ID)
		gv := make([]availGroupView, 0, len(groups))
		for _, g := range groups {
			// 停用的线路对客户整个不下发：对他们来说这条线路不提供了，
			// 挂一条灰条只会引起询问。管理员那边照常下发并带 disabled 标记，
			// 否则排障时看不出"这条线路是被人停了"而非"监控坏了"。
			if (g.Disabled || g.PublicHidden) && !isAdmin {
				continue
			}
			gv = append(gv, buildAvailGroupView(g, isAdmin,
				byCombo, stateByCombo, statsByCombo, snap, now))
		}
		// 没有分组的档位仍然出现，但没有分组行——页面据此显示
		// "该档位未配置可用性检测"，而不是让档位整个消失。
		tiers = append(tiers, availTierView{ID: tier.ID, Name: tier.Name, Groups: gv})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":           cfg.Availability.Enabled,
		"uptime_window_h":   int(uptimeWindow.Hours()),
		"fail_threshold":    cfg.Availability.EffectiveFailThreshold(),
		"recover_threshold": cfg.Availability.EffectiveRecoverThreshold(),
		"tiers":             tiers,
	})
}

// buildAvailGroupView 组装一个分组，顺带算折叠头要的聚合。
func buildAvailGroupView(g config.Group, isAdmin bool,
	byCombo map[string]store.Probe, stateByCombo map[string]store.ProbeState,
	statsByCombo map[string]store.UptimeStats,
	snap *settings.Snapshot, now time.Time) availGroupView {
	view := availGroupView{GroupID: g.ID, GroupName: g.Name, Disabled: g.Disabled}
	if isAdmin {
		view.ClientProfile = g.ClientProfile
	}

	view.Models = make([]availModelView, 0, len(g.Models))
	var okTotal, sampleTotal int
	for _, model := range g.Models {
		if !isAdmin && !g.PubliclyVisible(model) {
			continue
		}
		mv := buildAvailModelView(g.Tier, g.ID, model, isAdmin,
			byCombo, stateByCombo, statsByCombo, snap, now)
		// 停用的线路不会再被派发，下次探测时刻必须归零——留着一个未来
		// 时间点等于告诉管理员"它还会更新"，而那是停用最坏的失效模式。
		mv.SkipReason = g.ProbeSkipReason(model)
		if mv.SkipReason != "" {
			mv.Status = store.StatusUnknown
			mv.UptimePercent = nil
			mv.SampleCount = 0
			mv.okCount = 0
			mv.ProbeSideCount = 0
			mv.NextProbe = 0
		}
		switch mv.Status {
		case store.StatusUp:
			view.UpCount++
		case store.StatusDown:
			view.DownCount++
		default:
			view.UnknownCount++
		}
		// 分组可用率按**整数样本数**合并。
		//
		// 两件事都要避开：对各模型的百分比取平均会让只探过 1 次的模型与
		// 探过 100 次的等权；而从百分比反推 OK 数（先除再乘后 int 截断）
		// 会系统性低报——3 个模型各 2/3 会算成 33% 而非 67%。
		sampleTotal += mv.SampleCount
		okTotal += mv.okCount
		view.ProbeSideCount += mv.ProbeSideCount
		view.Models = append(view.Models, mv)
	}
	if sampleTotal > 0 {
		pct := float64(okTotal) / float64(sampleTotal) * 100
		view.UptimePercent = &pct
	}
	return view
}

func buildAvailModelView(tierID, groupID, model string, isAdmin bool,
	byCombo map[string]store.Probe, stateByCombo map[string]store.ProbeState,
	statsByCombo map[string]store.UptimeStats,
	snap *settings.Snapshot, now time.Time) availModelView {
	key := store.ComboKey(tierID, groupID, model)
	view := availModelView{Model: model, Status: store.StatusUnknown}

	if p, ok := byCombo[key]; ok {
		pv := SanitizeProbe(p, isAdmin)
		view.Latest = &pv
	}
	if st, ok := stateByCombo[key]; ok {
		view.Status = st.Status
		view.ConsecutiveFails = st.ConsecutiveFails
		view.ConsecutiveOKs = st.ConsecutiveOKs
		view.ChangedAt = st.ChangedAt
	}
	if next, ok := snap.AvailNextRun(tierID, now); ok {
		view.NextProbe = next.Unix()
	}

	// 组合从未探测过时 map 里没有这个键，零值即"没数据"。
	stats := statsByCombo[key]
	view.SampleCount = stats.Total
	view.okCount = stats.OKCount
	view.ProbeSideCount = stats.ProbeSideCount
	if stats.Total > 0 {
		pct := stats.UptimePercent
		view.UptimePercent = &pct
	}
	return view
}

// handleAvailabilityProbes 返回某组合的近期探针序列，供详情气泡展示。
func (s *Server) handleAvailabilityProbes(w http.ResponseWriter, r *http.Request) {
	tierID := r.URL.Query().Get("tier")
	groupID := r.URL.Query().Get("group")
	model := r.URL.Query().Get("model")

	// group 缺失必须拒绝而非猜一个：同名模型在多个分组里都存在，猜错会
	// 把另一条线路的探针序列显示成这条的。
	if groupID == "" {
		writeJSONError(w, http.StatusBadRequest, "缺少 group 参数")
		return
	}
	// 只允许配置里声明过的组合：不校验就等于一个可以枚举我们配置的
	// 公开接口。
	// 未配置的组合回 404 而非 400：400 暗示"请求格式不对"，会引导调用方
	// 去改参数再试；404 不确认该组合是否存在，对一个公开端点更合适。
	isAdmin := s.auth.IsAdmin(r)
	if !s.isAvailabilityConfigured(tierID, groupID, model, isAdmin) {
		writeJSONError(w, http.StatusNotFound, "该分组的模型清单中没有此模型")
		return
	}

	probes, err := s.store.ProbesByCombo(r.Context(), tierID, groupID, model,
		probeListLimit, s.retentionFloor(isAdmin))
	if err != nil {
		s.fail(w, "查询探针记录", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tier":   tierID,
		"group":  groupID,
		"model":  model,
		"probes": SanitizeProbes(probes, isAdmin),
	})
}

// handleAvailabilityProbe 手工探一个组合。仅管理员。
func (s *Server) handleAvailabilityProbe(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Tier  string `json:"tier"`
		Group string `json:"group"`
		Model string `json:"model"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体格式错误")
		return
	}
	if body.Group == "" {
		writeJSONError(w, http.StatusBadRequest, "缺少 group 字段")
		return
	}
	// 组合合法性由调度器按分组清单校验（它持有当前快照）。
	if err := s.availTrigger.ProbeCombo(r.Context(), body.Tier, body.Group, body.Model, time.Now().Unix()); err != nil {
		writeJSONError(w, availTriggerStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// availTriggerStatus 把触发错误映射成状态码。
//
// 去重窗口内重复触发是**时机冲突**而非请求有问题，故 409——前端据此
// 提示"稍后再试"而不是报成参数错误。
func availTriggerStatus(err error) int {
	if errors.Is(err, availability.ErrTriggerTooSoon) {
		return http.StatusConflict
	}
	// 停用也是状态冲突而非参数错误：请求本身没问题，是这条线路当前不接受
	// 探测。前端据此提示"先启用这条线路"，而不是让人去怀疑参数。
	if errors.Is(err, availability.ErrGroupDisabled) {
		return http.StatusConflict
	}
	return http.StatusBadRequest
}

// handleAvailabilityGroupPurge 清除一个分组的全部探针历史与状态。仅管理员。
//
// # 为什么与"停用"分成两个动作
//
// 停用可逆、随时能开回来；清历史不可逆。绑在一个按钮上，一次误点就同时
// 失去了这条线路的全部历史，而那是排查"它当初为什么挂"的唯一依据。
//
// # 为什么不要求先停用
//
// 换过模型清单的分组，旧组合的历史已无意义，清掉它不必让整条线路下线。
// 要求先停用会逼人为一次数据清理制造一段监控空窗。
func (s *Server) handleAvailabilityGroupPurge(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Tier  string `json:"tier"`
		Group string `json:"group"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体格式错误")
		return
	}
	if body.Group == "" || body.Tier == "" {
		writeJSONError(w, http.StatusBadRequest, "缺少 tier 或 group 字段")
		return
	}
	// 只允许清配置里声明过的分组。不校验就等于一个能按任意 id 删数据的
	// 端点——而 tier/group 对不上时删掉的是零行，调用方分不清"删完了"与
	// "打错了名字"。
	//
	// 校验含停用的分组：清历史的典型时机正是刚把一条线路停用之后。
	if !s.isGroupConfigured(body.Tier, body.Group) {
		writeJSONError(w, http.StatusNotFound, "分组不存在或不属于该档位")
		return
	}

	deleted, err := s.store.DeleteGroupData(r.Context(), body.Tier, body.Group)
	if err != nil {
		s.fail(w, "清除分组历史数据", err)
		return
	}
	s.logger.Info("已清除分组的可用性历史数据",
		"tier", body.Tier, "group", body.Group, "deleted", deleted)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"deleted": deleted,
	})
}

// isGroupConfigured 判断 (档位, 分组) 在配置里且归属关系对得上。
//
// 与 isAvailabilityConfigured 分开而不是给它加一个"不校验模型"的开关：
// 那个函数服务公开端点、要按角色闭合停用分组；这个只服务管理员的清理
// 动作、刻意含停用分组。合并会让两套判据缠在一组布尔参数里。
func (s *Server) isGroupConfigured(tierID, groupID string) bool {
	for _, g := range s.cfg().Availability.Groups {
		if g.ID == groupID {
			return g.Tier == tierID
		}
	}
	return false
}

// handleAvailabilityProbeAll 手工探全部组合。仅管理员。
//
// 不需要质量侧那套"上一轮还在跑"的单飞闸门：探针免费且秒级，重入一次的
// 代价远低于一轮 8 次付费深测。并发由闸门控制。
func (s *Server) handleAvailabilityProbeAll(w http.ResponseWriter, r *http.Request) {
	if err := s.availTrigger.ProbeAll(r.Context(), time.Now().Unix()); err != nil {
		writeJSONError(w, availTriggerStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// isAvailabilityConfigured 判断 (档位, 分组, 模型) 是否在配置里。
//
// 三者都要对得上：分组属于该档位、模型在该分组的清单里。只校验模型名
// 会让 /probes?tier=tier1&group=tier2-g1 这种跨档位组合查出数据。
//
// isAdmin 决定停用的线路算不算"配置过"：客户侧看板已经看不到这些分组，
// 探针序列端点也必须跟着闭合，否则一个被下线的线路仍可按 id 查出历史。
// 管理员那边照常可查——灰显的那条线路要能点开看最后发生了什么。
func (s *Server) isAvailabilityConfigured(tierID, groupID, model string, isAdmin bool) bool {
	for _, g := range s.cfg().Availability.Groups {
		if g.ID != groupID || g.Tier != tierID {
			continue
		}
		if !isAdmin && !g.PubliclyVisible(model) {
			return false
		}
		for _, m := range g.Models {
			if m == model {
				return true
			}
		}
		return false
	}
	return false
}
