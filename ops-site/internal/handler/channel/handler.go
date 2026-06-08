// Package channellist 提供 GET /api/v1/channels（列表）端点。
//
// 数据来源：
//  1. sqlexec 模板 channels_list_all（含禁用渠道，Story 1.1 baseline）。
//  2. 探活元数据：probe_history 表 LatestByChannel(channelID) 取最近一次记录（成功/失败均显示）。
//
// 返回结构与前端 ChannelListItem 类型对齐：id/name/type/status/last_probe_status/last_probe_ts/last_probe_error_msg/last_probe_http_status。
//
// 上游不可用（dev 模式缺 admin token）时返回 503 + code=upstream_unavailable，
// 与 token list（C12-001）保持一致语义，前端 react-query 默认会展示降级文案。
package channellist

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/sqlexecclient"
)

type SqlExecClient interface {
	Exec(ctx context.Context, name string, params map[string]any) (*sqlexecclient.QueryResult, error)
}

type ProbeRepo interface {
	LatestByChannel(ctx context.Context, channelID int64) (*models.ProbeHistory, error)
}

type Handler struct {
	sqlexec   SqlExecClient
	probeRepo ProbeRepo
}

func New(sqlexec SqlExecClient, probeRepo ProbeRepo) *Handler {
	return &Handler{sqlexec: sqlexec, probeRepo: probeRepo}
}

type channelRow struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Type    int    `json:"type"`
	Status  int    `json:"status"`
	BaseURL string `json:"base_url"`
	Models  string `json:"models"`
	Group   string `json:"group"`
	Tag     string `json:"tag"`
}

type listItem struct {
	ID                  int        `json:"id"`
	Name                string     `json:"name"`
	Type                string     `json:"type"`
	TypeRaw             int        `json:"type_raw"`
	Status              string     `json:"status"`
	StatusRaw           int        `json:"status_raw"`
	Group               string     `json:"group,omitempty"`
	Tag                 string     `json:"tag,omitempty"`
	LastProbeStatus     string     `json:"last_probe_status,omitempty"`
	LastProbeTS         *time.Time `json:"last_probe_ts,omitempty"`
	LastProbeHTTPStatus int        `json:"last_probe_http_status,omitempty"`
	LastProbeErrorMsg   string     `json:"last_probe_error_msg,omitempty"`
}

// List 处理 GET /api/v1/channels
func (h *Handler) List(c *gin.Context) {
	ctx := c.Request.Context()

	result, err := h.sqlexec.Exec(ctx, "channels_list_all", map[string]any{"limit": 1000})
	if err != nil {
		if errors.Is(err, sqlexecclient.ErrClientUnavailable) {
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"success": false,
				"code":    "upstream_unavailable",
				"message": "渠道查询服务未就绪：缺少主站 admin token，dev 模式下属预期。完成 Story 0.4 admin token 注入后恢复。",
			})
			return
		}
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
		return
	}

	var rows []channelRow
	if _, err := sqlexecclient.ScanRows(result, &rows); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}

	items := make([]listItem, len(rows))
	for i, r := range rows {
		items[i] = listItem{
			ID:        r.ID,
			Name:      r.Name,
			Type:      strconv.Itoa(r.Type),
			TypeRaw:   r.Type,
			Status:    statusLabel(r.Status),
			StatusRaw: r.Status,
			Group:     r.Group,
			Tag:       r.Tag,
		}
		probe, perr := h.probeRepo.LatestByChannel(ctx, int64(r.ID))
		if perr == nil && probe != nil {
			ts := probe.TS
			items[i].LastProbeTS = &ts
			items[i].LastProbeHTTPStatus = probe.HTTPStatus
			switch {
			case probe.HTTPStatus >= 200 && probe.HTTPStatus < 300:
				items[i].LastProbeStatus = "success"
			case probe.HTTPStatus == 401 || probe.HTTPStatus == 403:
				items[i].LastProbeStatus = "auth_failed"
				items[i].LastProbeErrorMsg = probe.ErrorMsg
			case probe.HTTPStatus == 429:
				items[i].LastProbeStatus = "rate_limited"
				items[i].LastProbeErrorMsg = probe.ErrorMsg
			case probe.HTTPStatus >= 500:
				items[i].LastProbeStatus = "upstream_error"
				items[i].LastProbeErrorMsg = probe.ErrorMsg
			default:
				// HTTPStatus == 0（连接失败/超时）或其它 4xx
				items[i].LastProbeStatus = "network_error"
				items[i].LastProbeErrorMsg = probe.ErrorMsg
			}
		} else if perr != nil && !errors.Is(perr, gorm.ErrRecordNotFound) {
			items[i].LastProbeStatus = "unknown"
		}
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": items})
}

// statusLabel 主站 channel.status 枚举：1=enabled, 2=manually_disabled, 3=auto_disabled
func statusLabel(s int) string {
	switch s {
	case 1:
		return "enabled"
	case 2:
		return "manually_disabled"
	case 3:
		return "auto_disabled"
	default:
		return "unknown"
	}
}
