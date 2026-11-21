package benchmark

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// pruneInterval 是旧压测记录清理任务的运行间隔（移植自原 pruneLoop 的 1h ticker）。
const pruneInterval = 1 * time.Hour

// Handler 提供 benchmark 的 HTTP 端点（移植自原 server.Server 的 handler 方法）。
// 它把请求委托给 runner（持有 store/agg/sched/clients）。
type Handler struct {
	r      *runner
	logger *slog.Logger
}

// newHandler 构造 Handler，内部装配 runner。
func newHandler(db *sql.DB, sk string, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{r: newRunner(db, sk, logger), logger: logger}
}

// Jobs 返回周期清理任务（interval-only，铁律3）。
func (h *Handler) Jobs() []jobs.Job {
	return []jobs.Job{
		{Name: "benchmark.prune", Interval: pruneInterval, Run: func(_ context.Context) error {
			return h.r.pruneOnce()
		}},
	}
}

func writeJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// benchShellHTML 是套壳首页：注入统一外壳侧栏/顶栏，主显示区用 iframe 内嵌
// 原压测控制台（/f/benchmark/ui/index.html），避免其整页样式覆盖外壳、像"跳出去"。
const benchShellHTML = `<!DOCTYPE html>
<html lang="zh">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>性能压测 · ops-site</title>
<link rel="stylesheet" href="/static/shell.css">
<link rel="stylesheet" href="/static/tailwind.css">
<style>
.ops-main.bench-main{padding:0;height:calc(100vh - 56px);}
.bench-frame{display:block;width:100%;height:100%;border:0;}
</style>
</head>
<body class="ops-shell bg-slate-50 text-slate-800">
<main class="ops-main bench-main">
<iframe class="bench-frame" src="/f/benchmark/ui/index.html" title="Token 压测控制台"></iframe>
</main>
<script src="/static/shell-nav.js"></script>
<script>window.OPS_ACTIVE = 'benchmark';</script>
</body>
</html>`

// ServeIndex 输出套壳首页：外壳侧栏 + iframe 内嵌原压测控制台。
func (h *Handler) ServeIndex(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(benchShellHTML))
}

// GetConfig 返回模型配置 + 运行态。ready=false 时附带 init 错误，前端可提示。
func (h *Handler) GetConfig(w http.ResponseWriter, _ *http.Request) {
	type modelView struct {
		Name               string   `json:"name"`
		Workers            int      `json:"workers"`
		QPS                float64  `json:"qps"`
		Stream             bool     `json:"stream"`
		PromptTargetTokens int      `json:"prompt_target_tokens"`
		MaxTokens          int      `json:"max_tokens"`
		Temperature        float64  `json:"temperature"`
		Categories         []string `json:"categories"`
	}
	mv := []modelView{}
	if h.r.cfg != nil {
		for _, m := range h.r.cfg.Models {
			mv = append(mv, modelView{m.Name, m.Workers, m.QPS, m.Stream, m.PromptTargetTokens, m.MaxTokens, m.Temperature, m.Categories})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"models":   mv,
		"run_id":   h.r.runID,
		"ready":    h.r.ready,
		"init_err": h.r.initErr,
	})
}

// Groups 返回当前运行中的 model groups。
func (h *Handler) Groups(w http.ResponseWriter, _ *http.Request) {
	if !h.r.ready || h.r.sched == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	writeJSON(w, http.StatusOK, h.r.sched.Info())
}

type groupReq struct {
	Model string `json:"model"`
}

// StartGroup 启动指定模型的压测 group。
func (h *Handler) StartGroup(w http.ResponseWriter, req *http.Request) {
	if !h.r.ready {
		writeErr(w, http.StatusServiceUnavailable, h.r.initErr)
		return
	}
	var body groupReq
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	m, err := h.r.findModel(body.Model)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	c, ok := h.r.clients[m.Name]
	if !ok {
		writeErr(w, http.StatusInternalServerError, "client missing")
		return
	}
	// 调度生命周期独立于 HTTP 请求：用 background，避免 handler return 时 ctx 被 cancel。
	h.r.sched.Start(context.Background(), *m, c)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "model": m.Name})
}

// StopGroup 停止指定模型的压测 group。
func (h *Handler) StopGroup(w http.ResponseWriter, req *http.Request) {
	if !h.r.ready {
		writeErr(w, http.StatusServiceUnavailable, h.r.initErr)
		return
	}
	var body groupReq
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	stopped := h.r.sched.Stop(body.Model)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "stopped": stopped, "model": body.Model})
}

// StartAll 启动全部模型的压测 group。
func (h *Handler) StartAll(w http.ResponseWriter, _ *http.Request) {
	if !h.r.ready {
		writeErr(w, http.StatusServiceUnavailable, h.r.initErr)
		return
	}
	started := make([]string, 0, len(h.r.cfg.Models))
	skipped := make([]map[string]any, 0)
	for i := range h.r.cfg.Models {
		m := h.r.cfg.Models[i]
		c, ok := h.r.clients[m.Name]
		if !ok {
			skipped = append(skipped, map[string]any{"model": m.Name, "reason": "client missing"})
			continue
		}
		h.r.sched.Start(context.Background(), m, c)
		started = append(started, m.Name)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "started": started, "skipped": skipped})
}

// StopAll 停止全部压测 group。
func (h *Handler) StopAll(w http.ResponseWriter, _ *http.Request) {
	if !h.r.ready || h.r.sched == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "stopped": []string{}})
		return
	}
	stopped := h.r.sched.StopAll()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "stopped": stopped})
}

// Metrics 返回聚合指标快照 + recorder 队列水位。
func (h *Handler) Metrics(w http.ResponseWriter, _ *http.Request) {
	if !h.r.ready || h.r.agg == nil {
		writeJSON(w, http.StatusOK, map[string]any{"models": map[string]any{}, "recorder_queue": 0, "recorder_drops": 0})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"models":         h.r.agg.Snapshot(),
		"recorder_queue": h.r.rec.QueueLen(),
		"recorder_drops": h.r.rec.DropTotal(),
	})
}

// Timeseries 返回某模型最近 5 分钟的吞吐时序。
func (h *Handler) Timeseries(w http.ResponseWriter, req *http.Request) {
	model := req.URL.Query().Get("model")
	if model == "" {
		writeErr(w, http.StatusBadRequest, "model required")
		return
	}
	if h.r.cfg != nil {
		if _, err := h.r.findModel(model); err != nil {
			writeErr(w, http.StatusNotFound, "unknown model")
			return
		}
	}
	if !h.r.ready || h.r.agg == nil {
		writeJSON(w, http.StatusOK, map[string]any{"model": model, "points": []any{}})
		return
	}
	pts := h.r.agg.Timeseries(model, time.Now().Add(-5*time.Minute).Unix())
	writeJSON(w, http.StatusOK, map[string]any{"model": model, "points": pts})
}

// Recent 返回最近的请求明细（持久层读取，重启后历史仍可见）。
func (h *Handler) Recent(w http.ResponseWriter, req *http.Request) {
	model := req.URL.Query().Get("model")
	rs, err := h.r.st.Recent(50, model)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"requests": rs})
}
