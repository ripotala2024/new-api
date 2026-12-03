package modeltest

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
)

// Handler 仅持有 logger（计数用）。
// 零持久化铁律（spec §7.7）：结构上不持有 Deps/LocalDB/Upstream，
// 从根本杜绝把用户输入的 url+sk 落盘或入库。
type Handler struct {
	logger *slog.Logger
}

// New 构造 modeltest handler。logger 可为 nil。
func New(logger *slog.Logger) *Handler { return &Handler{logger: logger} }

// Catalog GET /f/modeltest/api/catalog — 返回内置模型分类名单。
func (h *Handler) Catalog(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"categories": builtinCatalog()})
}

// Prompts GET /f/modeltest/api/prompts — 返回内置提示词分类列表（有序，不含 SK）。
func (h *Handler) Prompts(w http.ResponseWriter, _ *http.Request) {
	cats, err := loadPrompts()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "模板库加载失败"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"categories": cats})
}

type runReq struct {
	URL      string   `json:"url"`
	SK       string   `json:"sk"`
	Model    string   `json:"model"`
	Models   []string `json:"models"`
	Mode     string   `json:"mode"`
	Protocol string   `json:"protocol"`
	Prompt   string   `json:"prompt"`
	Answer   string   `json:"answer"`
}

// Run POST /f/modeltest/api/run — 直连用户 url+sk 跑选中模型，测完即丢。
func (h *Handler) Run(w http.ResponseWriter, r *http.Request) {
	var in runReq
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体解析失败"})
		return
	}
	if in.URL == "" || in.SK == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请填 API 地址和 SK"})
		return
	}
	model := strings.TrimSpace(in.Model)
	if model == "" && len(in.Models) > 0 {
		model = strings.TrimSpace(in.Models[0])
	}
	if model == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请填写模型"})
		return
	}
	mode, protocol := in.Mode, in.Protocol
	if mode == "" || protocol == "" {
		protocol = providerOf(model)
		mode = modeText
		if protocol == protocolOpenAIImages {
			mode = modeImage
		}
	}
	if !validateSelection(mode, protocol) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "模态与协议不兼容"})
		return
	}
	res := runOne(r.Context(), TestRequest{
		URL: in.URL, SK: in.SK, Model: model, Mode: mode, Protocol: protocol,
		Prompt: in.Prompt, Answer: in.Answer,
	})
	results := []TestResult{res}
	pass := 0
	if res.OK {
		pass = 1
	}
	// 零持久化：仅记录计数，绝不打印 in.SK / in.URL。
	if h.logger != nil {
		h.logger.Info("modeltest run", "models", len(in.Models), "passed", pass)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"results": results, "total": len(results), "passed": pass,
	})
	// in.SK / in.URL 随函数返回即被 GC，无任何落盘/入库。
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
