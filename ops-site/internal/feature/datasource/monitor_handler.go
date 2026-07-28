package datasource

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

// monitorHandler 处理余额监控配置的写入（阈值 + 告警联系人）。读走 upstreamHandler.List。
type monitorHandler struct {
	store *datasourcestore.Store
}

func newMonitorHandler(store *datasourcestore.Store) *monitorHandler {
	return &monitorHandler{store: store}
}

type monitorConfigReq struct {
	Threshold   float64 `json:"threshold"`
	ContactType string  `json:"contact_type"`
	Contact     string  `json:"contact"`
	InvoiceType string  `json:"invoice_type"`
}

// UpsertConfig PUT /api/monitor/config/{id}：写某上游站点的监控配置。
func (h *monitorHandler) UpsertConfig(w http.ResponseWriter, r *http.Request) {
	id, err := upstreamPathID(r)
	if err != nil {
		writeUpstreamErr(w, http.StatusBadRequest, err)
		return
	}
	var req monitorConfigReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeUpstreamErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.store.UpsertMonitorConfig(r.Context(), datasourcestore.MonitorConfig{
		TargetID: id, Threshold: req.Threshold, ContactType: req.ContactType,
		Contact: req.Contact, InvoiceType: req.InvoiceType,
	}); err != nil {
		writeUpstreamErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// Ack POST /api/monitor/ack/{id}：人工确认站点当前全部活跃告警，提前静默。
// 站点不存在 → 404；无活跃告警 → 幂等成功。收敛记录仍由条件消失时 Resolve 清除。
func (h *monitorHandler) Ack(w http.ResponseWriter, r *http.Request) {
	id, err := upstreamPathID(r)
	if err != nil {
		writeUpstreamErr(w, http.StatusBadRequest, err)
		return
	}
	if _, err := h.store.GetUpstream(r.Context(), id); err != nil {
		writeUpstreamErr(w, http.StatusNotFound, fmt.Errorf("target %d not found", id))
		return
	}
	if err := h.store.AckAlertStates(r.Context(), id); err != nil {
		writeUpstreamErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
