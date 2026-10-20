package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/cctest-probe/internal/availability"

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
	Model  string `json:"model"`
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
	Model  string `json:"model"`
	Status string `json:"status"`

	Latest *ProbeView `json:"latest"`

	// UptimePercent 为 nil 表示窗口内没有有效样本。
	//
	// 必须可空：报 0 会在页面上显示成"全程挂着"，而真相是还没攒够样本
	// （新加的模型、刚清理完的库、刚重启的服务）。
	UptimePercent *float64 `json:"uptime_percent"`
	SampleCount   int      `json:"sample_count"`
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

type availTierView struct {
	ID     string           `json:"id"`
	Name   string           `json:"name"`
	Models []availModelView `json:"models"`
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
		byCombo[p.TierID+"|"+p.Model] = p
	}

	states, err := s.store.AllProbeStates(r.Context())
	if err != nil {
		s.fail(w, "查询可用性状态", err)
		return
	}
	stateByCombo := make(map[string]store.ProbeState, len(states))
	for _, st := range states {
		stateByCombo[st.TierID+"|"+st.Model] = st
	}

	// 一次查出全部组合的可用率，而非每个组合一次聚合扫描。
	// 这是个公开免鉴权端点且嵌入页每分钟自刷，N+1 会把单次请求放大成
	// N 次全表聚合。
	statsByCombo, err := s.store.UptimeStatsPerCombo(r.Context(), since)
	if err != nil {
		s.fail(w, "统计可用率", err)
		return
	}

	tiers := make([]availTierView, 0, len(cfg.Tiers))
	for _, tier := range cfg.Tiers {
		models := tier.EffectiveAvailabilityModels()
		// 清单为空的档位仍然出现在响应里，但没有模型行——页面据此显示
		// "该档位未配置可用性检测"，而不是让档位整个消失。
		mv := make([]availModelView, 0, len(models))
		for _, model := range models {
			mv = append(mv, buildAvailModelView(tier.ID, model, isAdmin,
				byCombo, stateByCombo, statsByCombo, snap, now))
		}
		tiers = append(tiers, availTierView{ID: tier.ID, Name: tier.Name, Models: mv})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":           cfg.Availability.Enabled,
		"uptime_window_h":   int(uptimeWindow.Hours()),
		"fail_threshold":    cfg.Availability.EffectiveFailThreshold(),
		"recover_threshold": cfg.Availability.EffectiveRecoverThreshold(),
		"tiers":             tiers,
	})
}

func buildAvailModelView(tierID, model string, isAdmin bool,
	byCombo map[string]store.Probe, stateByCombo map[string]store.ProbeState,
	statsByCombo map[string]store.UptimeStats,
	snap *settings.Snapshot, now time.Time) availModelView {
	key := tierID + "|" + model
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
	model := r.URL.Query().Get("model")
	// 只允许配置里声明过的组合：不校验就等于一个可以枚举我们配置的
	// 公开接口。
	if !s.isAvailabilityConfigured(tierID, model) {
		writeJSONError(w, http.StatusNotFound, "该档位的可用性清单中没有此模型")
		return
	}
	isAdmin := s.auth.IsAdmin(r)

	probes, err := s.store.ProbesByCombo(r.Context(), tierID, model,
		probeListLimit, s.retentionFloor(isAdmin))
	if err != nil {
		s.fail(w, "查询探针记录", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tier":   tierID,
		"model":  model,
		"probes": SanitizeProbes(probes, isAdmin),
	})
}

// handleAvailabilityProbe 手工探一个组合。仅管理员。
func (s *Server) handleAvailabilityProbe(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Tier  string `json:"tier"`
		Model string `json:"model"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体格式错误")
		return
	}
	// 组合合法性由调度器按可用性清单校验（它持有当前快照）。
	if err := s.availTrigger.ProbeCombo(r.Context(), body.Tier, body.Model, time.Now().Unix()); err != nil {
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
	return http.StatusBadRequest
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

// isAvailabilityConfigured 判断组合是否在某档的可用性清单里。
//
// 按可用性清单而非质量清单：否则"该档不做可用性检测"这个配置意图能被
// 查询接口绕过（虽然查不到数据，但会暴露组合的存在）。
func (s *Server) isAvailabilityConfigured(tierID, model string) bool {
	for _, t := range s.cfg().Tiers {
		if t.ID != tierID {
			continue
		}
		for _, m := range t.EffectiveAvailabilityModels() {
			if m == model {
				return true
			}
		}
		return false
	}
	return false
}
