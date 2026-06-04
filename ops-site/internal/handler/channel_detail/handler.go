// ops-site/internal/handler/channel_detail/handler.go
package channeldetail

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/cron/probe"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/mainstation/channelcache"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/sqlexecclient"
)

// Handler 渠道详情 handler
type Handler struct {
	sqlexec          SqlExecClient
	probeRepo        ProbeRepo
	prober           Prober
	probeHistoryRepo ProbeHistoryRepo
	adminClient      AdminClient      // Story 1.5: 用于恢复渠道
	channelCache     ChannelCache     // Story 1.5: 用于失效缓存
}

// SqlExecClient sqlexecclient 接口（便于 mock）
type SqlExecClient interface {
	Exec(ctx context.Context, templateName string, params map[string]interface{}) (*sqlexecclient.QueryResult, error)
}

// ProbeRepo probe_history 仓储接口
type ProbeRepo interface {
	LatestSuccessByChannel(ctx context.Context, channelID int64) (*models.ProbeHistory, error)
}

// Prober 探活器接口
type Prober interface {
	Probe(ctx context.Context, channel *channelcache.Channel) probe.ProbeResult
}

// ProbeHistoryRepo probe_history 完整仓储接口
type ProbeHistoryRepo interface {
	Insert(ctx context.Context, probe *models.ProbeHistory) error
}

// AdminClient adminclient 接口（便于 mock）
type AdminClient interface {
	RestoreChannel(ctx context.Context, channelId int, reason string) error
}

// ChannelCache channelcache 接口（便于 mock）
type ChannelCache interface {
	Invalidate()
}

// New 创建 Handler
func New(sqlexec SqlExecClient, probeRepo ProbeRepo, prober Prober, probeHistoryRepo ProbeHistoryRepo, adminClient AdminClient, channelCache ChannelCache) *Handler {
	return &Handler{
		sqlexec:          sqlexec,
		probeRepo:        probeRepo,
		prober:           prober,
		probeHistoryRepo: probeHistoryRepo,
		adminClient:      adminClient,
		channelCache:     channelCache,
	}
}

// GetDetail 获取渠道详情（系统侧 + 上游侧）
func (h *Handler) GetDetail(c *gin.Context) {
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

	ctx := c.Request.Context()

	// 2. 并行查询
	var systemData *SystemMetadata
	var upstreamData *UpstreamMetadata
	var lastProbeTS *time.Time

	g, gctx := errgroup.WithContext(ctx)

	// 查询主站 channels 表
	g.Go(func() error {
		result, err := h.sqlexec.Exec(gctx, "channels_get_by_id", map[string]interface{}{
			"id": channelID,
		})
		if err != nil {
			return err
		}
		if result.RowCount == 0 {
			return sqlexecclient.ErrTemplateNotFound // 渠道不存在
		}
		// 解析第一行
		row := make(map[string]interface{})
		for i, col := range result.Columns {
			row[col] = result.Rows[0][i]
		}
		systemData = parseSystemMetadata(row)
		return nil
	})

	// 查询探活历史
	g.Go(func() error {
		probe, err := h.probeRepo.LatestSuccessByChannel(gctx, channelID)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if probe != nil {
			upstreamData = parseUpstreamMetadata(probe.MetadataJSON)
			lastProbeTS = &probe.TS
		}
		return nil
	})

	// 3. 等待并发完成
	if err := g.Wait(); err != nil {
		if errors.Is(err, sqlexecclient.ErrTemplateNotFound) {
			c.JSON(http.StatusNotFound, gin.H{
				"success": false,
				"error":   "channel not found",
			})
			return
		}
		c.JSON(http.StatusBadGateway, gin.H{
			"success": false,
			"error":   err.Error(),
		})
		return
	}

	// 4. 返回响应
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": DetailResponse{
			System:      systemData,
			Upstream:    upstreamData,
			LastProbeTS: lastProbeTS,
		},
	})
}
