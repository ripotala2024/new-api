// ops-site/internal/handler/channel_detail/batch_probe.go
package channeldetail

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/mainstation/channelcache"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/sqlexecclient"
)

const batchProbeMaxConcurrency = 8
const batchProbeMaxIDs = 200

type BatchProbeRequest struct {
	ChannelIDs []int64 `json:"channel_ids" binding:"required"`
}

type BatchProbeItem struct {
	ChannelID  int    `json:"channel_id"`
	HTTPStatus int    `json:"http_status"`
	Success    bool   `json:"success"`
	ErrorMsg   string `json:"error_msg,omitempty"`
	DurationMs int    `json:"duration_ms"`
	Skipped    bool   `json:"skipped,omitempty"`
	SkipReason string `json:"skip_reason,omitempty"`
}

// BatchProbe POST /api/v1/channels/probe-batch
// 并发对一批渠道执行探活，禁用渠道（status != 1）会被跳过。
func (h *Handler) BatchProbe(c *gin.Context) {
	var req BatchProbeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid request body"})
		return
	}
	if len(req.ChannelIDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "channel_ids is empty"})
		return
	}
	if len(req.ChannelIDs) > batchProbeMaxIDs {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "too many channels (max 200)"})
		return
	}

	// 整体超时：单个 12s × 并发 8 在最差串行下可能拖慢，给 60s 上限
	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	defer cancel()

	results := make([]BatchProbeItem, len(req.ChannelIDs))
	sem := make(chan struct{}, batchProbeMaxConcurrency)
	var wg sync.WaitGroup

	for i, cid := range req.ChannelIDs {
		i, cid := i, cid
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			results[i] = h.probeOne(ctx, cid)
		}()
	}
	wg.Wait()

	c.JSON(http.StatusOK, gin.H{"success": true, "data": results})
}

// probeOne 对单个渠道执行探活并落库（source=manual_batch）
// 若渠道已禁用（status != 1）或不存在，则跳过且不写入 probe_history。
func (h *Handler) probeOne(ctx context.Context, channelID int64) BatchProbeItem {
	item := BatchProbeItem{ChannelID: int(channelID)}

	queryResult, err := h.sqlexec.Exec(ctx, "channels_get_by_id_with_key", map[string]interface{}{
		"id": channelID,
	})
	if err != nil {
		item.Skipped = true
		item.SkipReason = "query failed: " + err.Error()
		return item
	}
	var rows []channelProbeRow
	if _, err := sqlexecclient.ScanRows(queryResult, &rows); err != nil || len(rows) == 0 {
		item.Skipped = true
		item.SkipReason = "channel not found"
		return item
	}
	r := rows[0]
	if r.Status != 1 {
		item.Skipped = true
		item.SkipReason = "channel disabled"
		return item
	}

	channel := &channelcache.Channel{
		ID:      int(r.ID),
		Name:    r.Name,
		Type:    int(r.Type),
		Status:  int(r.Status),
		Key:     r.Key,
		BaseURL: r.BaseURL,
		Models:  r.Models,
	}

	probeResult := h.prober.Probe(ctx, channel)

	record := &models.ProbeHistory{
		ChannelID:    int(channelID),
		Endpoint:     probeResult.Endpoint,
		HTTPStatus:   probeResult.HTTPStatus,
		ErrorMsg:     probeResult.ErrorMsg,
		DurationMs:   probeResult.DurationMs,
		MetadataJSON: probeResult.MetadataJSON,
		Source:       "manual_batch",
		TS:           time.Now(),
	}
	_ = h.probeHistoryRepo.Insert(ctx, record)

	item.HTTPStatus = probeResult.HTTPStatus
	item.Success = probeResult.HTTPStatus >= 200 && probeResult.HTTPStatus < 300
	item.ErrorMsg = probeResult.ErrorMsg
	item.DurationMs = probeResult.DurationMs
	return item
}
