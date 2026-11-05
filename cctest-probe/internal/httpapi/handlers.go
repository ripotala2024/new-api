package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/manualimg"
	"github.com/QuantumNous/new-api/cctest-probe/internal/scheduler"
	"github.com/QuantumNous/new-api/cctest-probe/internal/settings"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

const (
	// trendPointLimit 是趋势图取点数。原型用 7 点，这里多取一些让前端有余量
	// 按屏宽裁剪。
	trendPointLimit = 30
	// historyPageLimit 是历史记录单页条数。
	historyPageLimit = 50
)

// Trigger 是 handler 对调度器的要求。抽成接口让端点测试不必起真实调度器。
//
// TriggerAll 的返回类型取自 scheduler 包，故这里有一个指向 scheduler 的
// 类型依赖。不构成环（scheduler 不依赖 httpapi），接口本身仍是测试缝。
type Trigger interface {
	TriggerManual(ctx context.Context, tierID, model, depth string) error
	StartBatch(depth, scopeID string) (scheduler.BatchStatus, error)
	BatchStatus() scheduler.BatchStatus
}

// AvailTrigger 是 handler 对可用性调度器的要求。
//
// 与 Trigger 分开：两类检测的触发语义不同（可用性没有 depth 概念，也不
// 需要返回逐组合结果——探针免费且秒级，失败下一轮就重试）。
type AvailTrigger interface {
	ProbeCombo(ctx context.Context, tierID, groupID, model string, at int64) error
	ProbeAll(ctx context.Context, at int64) error
}

// Server 持有端点依赖。
type Server struct {
	live         *settings.Live
	store        *store.Store
	trigger      Trigger
	availTrigger AvailTrigger
	catalog      Catalog
	auth         *Auth
	// images 是人工实测截图的文件存储。路径由 main 从 CCP_DB_PATH 推导，
	// 本包不关心它落在哪——换成对象存储时这里一行都不用改。
	images *manualimg.Store
	logger *slog.Logger
}

// cfg 返回当前生效配置。
//
// 不缓存成字段：管理员可在配置页改档位与节奏，缓存就意味着看板还画着旧模型
// 而检测已按新清单在跑。每次取是一次原子指针读，代价可忽略。
func (s *Server) cfg() *config.Config { return s.live.Current().Cfg }

// tierView 是 /api/config 与 /api/overview 共用的档位骨架。
// 绝不含 sk —— 这个结构体就是"对外能说什么"的边界。
type tierView struct {
	ParentTierID   string           `json:"parent_tier_id,omitempty"`
	ParentTierName string           `json:"parent_tier_name,omitempty"`
	ID             string           `json:"id"`
	Name           string           `json:"name"`
	Models         []comboModelView `json:"models"`
}

type comboModelView struct {
	SkipReason string   `json:"skip_reason,omitempty"`
	Model      string   `json:"model"`
	Latest     *RunView `json:"latest"`
	// ManualTest 是人工实测结果。不可见、未配置或图片文件缺失时为 nil，
	// 序列化后键整个消失——前端据此决定渲不渲染那个按钮。
	//
	// 它与 Latest 并列而非嵌进去：人工实测不参与机器评分，
	// 嵌套会让人以为它是分数的一部分。
	ManualTest *ManualTestView `json:"manual_test,omitempty"`
}

// handleSession 告知前端当前是否为管理员，决定渲染哪一层。
func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"is_admin": s.auth.IsAdmin(r)})
}

// handleHealthz 是 k8s 探针端点。
//
// 真对库做一次 ping 而不只回 200：只检查进程活着的探针，在 SQLite 文件
// 损坏或挂卷掉了的情况下仍会报健康，于是 k8s 把一个读不出数据的 Pod
// 留在 Service 后面继续接流量。
//
// 响应体刻意只有一个 status 字段——探针端点免鉴权，任何配置信息
// （档位、target_url、key 长度）都不该从这里漏出去。
func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DB().PingContext(r.Context()); err != nil {
		s.logger.Error("健康检查失败：数据库不可用", "err", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "db_unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleConfig 下发档位与模型清单供前端渲染骨架。
func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"tiers":      s.tierSkeleton(s.auth.IsAdmin(r)),
		"target_url": s.cfg().QualityTargetURL(),
	})
}

// tierSkeleton 返回不含任何检测数据的档位骨架。
func (s *Server) tierSkeleton(isAdmin bool) []tierView {
	cfg := s.cfg()
	out := make([]tierView, 0, len(cfg.Tiers))
	for _, t := range cfg.QualityCatalogScopes() {
		if t.Group != nil && (t.Group.Disabled || t.Group.PublicHidden) && !isAdmin {
			continue
		}
		models := t.CatalogModels(cfg.DefaultModels)
		mv := make([]comboModelView, 0, len(models))
		for _, m := range models {
			if !isAdmin && t.Group != nil && !t.Group.PubliclyVisible(m) {
				continue
			}
			mv = append(mv, comboModelView{Model: m, SkipReason: t.SkipReason(m)})
		}
		out = append(out, tierView{ID: t.ID, Name: t.Name, Models: mv, ParentTierID: t.ParentTierID, ParentTierName: t.ParentTierName})
	}
	return out
}

// handleOverview 返回主看板数据：每个模型最近一次有评分的成功深测。
func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	isAdmin := s.auth.IsAdmin(r)

	latest, err := s.store.LatestScoredPerCombo(r.Context())
	if err != nil {
		s.fail(w, "查询最新状态", err)
		return
	}
	byCombo := make(map[string]store.Run, len(latest))
	for _, run := range latest {
		byCombo[run.TierID+"|"+run.Model] = run
	}

	// 人工实测与机器检测分开取：两者的生命周期无关，而全量取回只是一次
	// 查询（一个组合一行，配过的是个位数到几十）。
	//
	// 刻意**不**经 retentionFloor：公开回溯窗口防的是"拿一条很旧的自动记录
	// 当现状"，而人工实测是人主动放上去的一张名片，何时下架是人的判断。
	manuals, err := s.store.AllManualTests(r.Context())
	if err != nil {
		s.fail(w, "查询人工实测记录", err)
		return
	}
	manualByCombo := make(map[string]store.ManualTest, len(manuals))
	for _, m := range manuals {
		manualByCombo[m.TierID+"|"+m.Model] = m
	}

	// 以配置为骨架而非以数据为骨架：从未检测过的组合也要出现，
	// 否则页面"少一行"，看不出是没测还是没配。
	tiers := s.tierSkeleton(isAdmin)
	for ti := range tiers {
		for mi := range tiers[ti].Models {
			key := tiers[ti].ID + "|" + tiers[ti].Models[mi].Model
			if run, ok := byCombo[key]; ok {
				view := SanitizeRun(run, isAdmin)
				tiers[ti].Models[mi].Latest = &view
			}
			if manual, ok := manualByCombo[key]; ok {
				tiers[ti].Models[mi].ManualTest = s.SanitizeManualTest(manual, isAdmin)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"tiers": tiers})
}

func (s *Server) handleQualityTrend(w http.ResponseWriter, r *http.Request) {
	tierID, model := r.URL.Query().Get("tier"), r.URL.Query().Get("model")
	if !s.isConfigured(tierID, model, s.auth.IsAdmin(r)) {
		writeJSONError(w, http.StatusNotFound, "该档位未配置此模型")
		return
	}
	isAdmin := s.auth.IsAdmin(r)
	to := time.Now().Unix()
	from := s.retentionFloor(isAdmin)
	runs, err := s.store.QualityTrend(r.Context(), tierID, model, from, to)
	if err != nil {
		s.fail(w, "查询最近七次质量趋势", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"from": from, "to": to, "runs": SanitizeRuns(runs, isAdmin),
	})
}

// handleDetail 返回单个组合的详情：浅深分离的趋势 + 历史记录。
func (s *Server) handleDetail(w http.ResponseWriter, r *http.Request) {
	tierID := r.URL.Query().Get("tier")
	model := r.URL.Query().Get("model")
	if !s.isConfigured(tierID, model, s.auth.IsAdmin(r)) {
		writeJSONError(w, http.StatusNotFound, "该档位未配置此模型")
		return
	}
	isAdmin := s.auth.IsAdmin(r)
	notBefore := s.retentionFloor(isAdmin)

	// 浅测与深测必须分成两个序列：前者的 100 只代表归因一维，后者的 100
	// 是 11 维满分，画在一条线上会得出错误结论。
	shallow, err := s.store.TrendPoints(r.Context(), tierID, model, store.DepthShallow, trendPointLimit)
	if err != nil {
		s.fail(w, "查询浅测趋势", err)
		return
	}
	deep, err := s.store.TrendPoints(r.Context(), tierID, model, store.DepthDeep, trendPointLimit)
	if err != nil {
		s.fail(w, "查询深测趋势", err)
		return
	}
	recent, err := s.store.RunsByCombo(r.Context(), tierID, model, historyPageLimit, 0, notBefore)
	if err != nil {
		s.fail(w, "查询历史记录", err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"tier":          tierID,
		"model":         model,
		"shallow_trend": SanitizeRuns(shallow, isAdmin),
		"deep_trend":    SanitizeRuns(deep, isAdmin),
		"recent":        SanitizeRuns(recent, isAdmin),
	})
}

// handleRuns 分页返回某组合的历史记录，供详情页翻页。
func (s *Server) handleRuns(w http.ResponseWriter, r *http.Request) {
	tierID := r.URL.Query().Get("tier")
	model := r.URL.Query().Get("model")
	if !s.isConfigured(tierID, model, s.auth.IsAdmin(r)) {
		writeJSONError(w, http.StatusNotFound, "该档位未配置此模型")
		return
	}
	isAdmin := s.auth.IsAdmin(r)
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)

	runs, err := s.store.RunsByCombo(r.Context(), tierID, model,
		s.pageLimit(r), before, s.retentionFloor(isAdmin))
	if err != nil {
		s.fail(w, "查询历史记录", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": SanitizeRuns(runs, isAdmin)})
}

// handleHistory 是管理员的全局记录流，跨档位。
func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	runs, err := s.store.AllRuns(r.Context(), s.pageLimit(r), before, 0)
	if err != nil {
		s.fail(w, "查询全部记录", err)
		return
	}
	// 走到这里已过 RequireAdmin，故 isAdmin 恒为 true。
	writeJSON(w, http.StatusOK, map[string]any{"runs": SanitizeRuns(runs, true)})
}

// handleRunRaw 返回 cctest 的原始响应。仅管理员，且**有意不脱敏**——
// 这个端点存在的意义就是查证原文。
func (s *Server) handleRunRaw(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "无效的记录 id")
		return
	}
	run, err := s.store.RunByID(r.Context(), id)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "记录不存在")
		return
	}
	if len(run.RawJSON) == 0 {
		writeJSONError(w, http.StatusNotFound, "该记录没有原始响应")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(run.RawJSON)
}

// handleProbe 手工触发单个组合的一次深测。仅管理员。
//
// depth 仍接受但只允许 deep：浅测已停用（拿不到 11 维明细），
// 保留参数是为了让老客户端的显式 "deep" 请求继续可用。
func (s *Server) handleProbe(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Tier  string `json:"tier"`
		Model string `json:"model"`
		Depth string `json:"depth"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体格式错误")
		return
	}
	// 只允许配置里声明过的组合。不校验就等于把我们的 sk 与 credit
	// 变成一个任人调用的公开检测服务。
	if !s.isConfigured(body.Tier, body.Model, true) {
		writeJSONError(w, http.StatusBadRequest, "该档位未配置此模型")
		return
	}
	// 不传 depth 视为深测；显式传 shallow 则拒绝，避免调用方以为跑了浅测。
	if body.Depth == "" {
		body.Depth = store.DepthDeep
	}
	if body.Depth != store.DepthDeep {
		writeJSONError(w, http.StatusBadRequest, "浅测已停用，depth 只能是 deep")
		return
	}

	for _, scope := range s.cfg().QualityCatalogScopes() {
		if scope.ID == body.Tier && scope.SkipReason(body.Model) != "" {
			writeJSONError(w, http.StatusBadRequest, "该模型未启用质量检测或检测接口不支持")
			return
		}
	}
	if err := s.trigger.TriggerManual(r.Context(), body.Tier, body.Model, body.Depth); err != nil {
		// 去重窗口内重复触发也走这里，对调用方是正常的拒绝而非服务故障。
		writeJSONError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleProbeAll accepts background work and returns before any long polling.
//
// scope 查询参数限定只测一个检测范围（看板上的一个分组 Tab）；省略则测全部，
// 老客户端不带这个参数时语义不变。
func (s *Server) handleProbeAll(w http.ResponseWriter, r *http.Request) {
	status, err := s.trigger.StartBatch(store.DepthDeep, r.URL.Query().Get("scope"))
	if err != nil {
		if errors.Is(err, scheduler.ErrBatchRunning) {
			writeJSONError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, status)
}

func (s *Server) handleBatchStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.trigger.BatchStatus())
}

// retentionFloor 返回查询的时间下界。公开面按 public.retention_days 回溯，
// 管理员不限。数据本身不删。
func (s *Server) retentionFloor(isAdmin bool) int64 {
	days := s.cfg().Public.RetentionDays
	if isAdmin || days <= 0 {
		return 0
	}
	return time.Now().AddDate(0, 0, -days).Unix()
}

func (s *Server) pageLimit(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || n <= 0 || n > historyPageLimit {
		return historyPageLimit
	}
	return n
}

func (s *Server) isConfigured(tierID, model string, isAdmin bool) bool {
	cfg := s.cfg()
	for _, t := range cfg.QualityCatalogScopes() {
		if t.ID != tierID {
			continue
		}
		for _, m := range t.CatalogModels(cfg.DefaultModels) {
			if m == model {
				return isAdmin || t.Group == nil || t.Group.PubliclyVisible(model)
			}
		}
		return false
	}
	return false
}

// fail 记录内部错误并回一个不泄漏细节的响应。
func (s *Server) fail(w http.ResponseWriter, what string, err error) {
	s.logger.Error("请求处理失败", "what", what, "err", err)
	writeJSONError(w, http.StatusInternalServerError, what+"失败")
}
