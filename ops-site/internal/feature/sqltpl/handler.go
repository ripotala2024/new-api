package sqltpl

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// Handler 持有 station 注册表，按请求 station 自建模板 REST client。
type Handler struct {
	reg *station.Registry
}

// New 构造 sqltpl handler。
func New(reg *station.Registry) *Handler { return &Handler{reg: reg} }

// clientOf 按请求 station（缺省回退默认站）建模板 client。
func (h *Handler) clientOf(r *http.Request) *templateAdminClient {
	id := r.URL.Query().Get("station")
	st, ok := h.reg.Get(id)
	if !ok {
		st = h.reg.Default()
	}
	return newTemplateClient(st)
}

func passthrough(w http.ResponseWriter, raw []byte, err error) {
	if err != nil {
		if ue, ok := err.(*upstream.UpstreamError); ok {
			writeJSON(w, http.StatusBadGateway,
				map[string]any{"error": ue.Msg, "code": ue.Code, "station": ue.Station})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(raw)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	raw, err := h.clientOf(r).List(r.Context())
	passthrough(w, raw, err)
}
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	raw, err := h.clientOf(r).Get(r.Context(), r.URL.Query().Get("name"))
	passthrough(w, raw, err)
}
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	raw, err := h.clientOf(r).Create(r.Context(), body)
	passthrough(w, raw, err)
}
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	raw, err := h.clientOf(r).Update(r.Context(), r.URL.Query().Get("name"), body)
	passthrough(w, raw, err)
}
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	raw, err := h.clientOf(r).Delete(r.Context(), r.URL.Query().Get("name"))
	passthrough(w, raw, err)
}
func (h *Handler) Toggle(w http.ResponseWriter, r *http.Request) {
	raw, err := h.clientOf(r).Toggle(r.Context(), r.URL.Query().Get("name"))
	passthrough(w, raw, err)
}
