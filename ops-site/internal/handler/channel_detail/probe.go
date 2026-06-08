package channeldetail

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/mainstation/channelcache"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/sqlexecclient"
)

// channelProbeRow 与 channels_get_by_id_with_key 模板 SELECT 列严格对齐
type channelProbeRow struct {
	ID      int64  `gorm:"column:id"`
	Name    string `gorm:"column:name"`
	Type    int64  `gorm:"column:type"`
	Status  int64  `gorm:"column:status"`
	BaseURL string `gorm:"column:base_url"`
	Models  string `gorm:"column:models"`
	Key     string `gorm:"column:key"`
}

// ProbeResponse 手动探活响应
type ProbeResponse struct {
	ChannelID    int       `json:"channel_id"`
	Endpoint     string    `json:"endpoint"`
	HTTPStatus   int       `json:"http_status"`
	Success      bool      `json:"success"`
	ErrorMsg     string    `json:"error_msg,omitempty"`
	DurationMs   int       `json:"duration_ms"`
	MetadataJSON string    `json:"metadata_json,omitempty"`
	TS           time.Time `json:"ts"`
}

// ManualProbe 手动触发渠道探活
// POST /api/v1/channels/:id/probe
func (h *Handler) ManualProbe(c *gin.Context) {
	// 1. 解析 channel ID
	idStr := c.Param("id")
	channelID, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   "invalid channel id",
		})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 12*time.Second)
	defer cancel()

	// 2. 查询渠道真实信息（含 key）
	queryResult, err := h.sqlexec.Exec(ctx, "channels_get_by_id_with_key", map[string]interface{}{
		"id": channelID,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": fmt.Sprintf("query channel failed: %v", err)})
		return
	}
	var rows []channelProbeRow
	if _, err := sqlexecclient.ScanRows(queryResult, &rows); err != nil || len(rows) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "channel not found"})
		return
	}
	r := rows[0]
	channel := &channelcache.Channel{
		ID:      int(r.ID),
		Name:    r.Name,
		Type:    int(r.Type),
		Status:  int(r.Status),
		Key:     r.Key,
		BaseURL: r.BaseURL,
		Models:  r.Models,
	}

	// 3. 执行探活
	probeResult := h.prober.Probe(ctx, channel)

	// 4. 写入 probe_history（source=manual）
	probeRecord := &models.ProbeHistory{
		ChannelID:    int(channelID),
		Endpoint:     probeResult.Endpoint,
		HTTPStatus:   probeResult.HTTPStatus,
		ErrorMsg:     probeResult.ErrorMsg,
		DurationMs:   probeResult.DurationMs,
		MetadataJSON: probeResult.MetadataJSON,
		Source:       "manual",
		TS:           time.Now(),
	}

	if err := h.probeHistoryRepo.Insert(ctx, probeRecord); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"error":   "failed to save probe history",
		})
		return
	}

	// 5. 返回结果（不触发规则评估）
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": ProbeResponse{
			ChannelID:    int(channelID),
			Endpoint:     probeResult.Endpoint,
			HTTPStatus:   probeResult.HTTPStatus,
			Success:      probeResult.HTTPStatus >= 200 && probeResult.HTTPStatus < 300,
			ErrorMsg:     probeResult.ErrorMsg,
			DurationMs:   probeResult.DurationMs,
			MetadataJSON: probeResult.MetadataJSON,
			TS:           probeRecord.TS,
		},
	})
}
