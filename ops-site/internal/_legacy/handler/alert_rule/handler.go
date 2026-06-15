package alertrulehandler

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	svc "github.com/QuantumNous/new-api/ops-site/internal/service/alert_rule"
)

type Handler struct{ svc *svc.Service }

func New(db *gorm.DB) *Handler { return &Handler{svc: svc.New(db)} }

func (h *Handler) List(c *gin.Context) {
	var q struct {
		Enabled *bool  `form:"enabled"`
		Kind    string `form:"kind"`
	}
	_ = c.ShouldBindQuery(&q)
	items, total, err := h.svc.List(c.Request.Context(), q.Enabled, q.Kind)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	// channels 字段反序列化为 []string
	type item struct {
		opsdb.AlertRule
		Channels []string `json:"channels"`
	}
	out := make([]item, len(items))
	for i, r := range items {
		out[i] = item{AlertRule: r, Channels: svc.ChannelsFromJSON(r.Channels)}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"items": out, "total": total}})
}

type ruleReq struct {
	Name           string   `json:"name" binding:"required"`
	Kind           string   `json:"kind" binding:"required"`
	Params         string   `json:"params"`
	Channels       []string `json:"channels" binding:"required"`
	DedupWindowSec int      `json:"dedup_window_sec"`
	Enabled        bool     `json:"enabled"`
}

func (h *Handler) Create(c *gin.Context) {
	var req ruleReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if !svc.ValidateChannels(req.Channels) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "param_invalid: invalid channel name"})
		return
	}
	chJSON, _ := json.Marshal(req.Channels)
	rule := &opsdb.AlertRule{
		Name: req.Name, Kind: req.Kind, Params: req.Params,
		Channels: string(chJSON), DedupWindowSec: req.DedupWindowSec, Enabled: req.Enabled,
	}
	uid, _ := c.Get("id")
	if err := h.svc.Create(c.Request.Context(), uid.(int), rule); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": rule})
}

func (h *Handler) Update(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid id"})
		return
	}
	var req ruleReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if !svc.ValidateChannels(req.Channels) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "param_invalid: invalid channel name"})
		return
	}
	chJSON, _ := json.Marshal(req.Channels)
	fields := map[string]any{
		"name": req.Name, "kind": req.Kind, "params": req.Params,
		"channels": string(chJSON), "dedup_window_sec": req.DedupWindowSec, "enabled": req.Enabled,
	}
	uid, _ := c.Get("id")
	if err := h.svc.Update(c.Request.Context(), uid.(int), id, fields); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *Handler) Delete(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid id"})
		return
	}
	uid, _ := c.Get("id")
	if err := h.svc.Delete(c.Request.Context(), uid.(int), id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
