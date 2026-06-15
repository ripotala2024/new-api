package balance

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

// LatestBalanceResponse 最新余额响应结构
type LatestBalanceResponse struct {
	Balance   *float64 `json:"balance"`
	Quota     *float64 `json:"quota"`
	UsedQuota *float64 `json:"used_quota"`
	Status    *string  `json:"status"`
	TS        *string  `json:"ts"` // ISO 8601 格式
	ErrorMsg  *string  `json:"error_msg"`
}

// ThresholdResponse 阈值响应结构
type ThresholdResponse struct {
	SufficientMin float64 `json:"sufficient_min"`
	WarningMin    float64 `json:"warning_min"`
}

// StationResponse 站点响应结构
type StationResponse struct {
	ID            int64                  `json:"id"`
	Name          string                 `json:"name"`
	Type          string                 `json:"type"`
	BaseURL       string                 `json:"base_url"`
	Enabled       bool                   `json:"enabled"`
	LatestBalance *LatestBalanceResponse `json:"latest_balance"`
	Threshold     *ThresholdResponse     `json:"threshold"`
}

// ListUpstreamStations 返回站点列表 + 最新余额 + 阈值配置
func (h *Handler) ListUpstreamStations(c *gin.Context) {
	ctx := c.Request.Context()

	// 1. 查询所有站点
	var stations []opsdb.UpstreamStation
	if err := h.db.WithContext(ctx).Find(&stations).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"error":   err.Error(),
		})
		return
	}

	// 2. 为每个站点查询最新余额和阈值
	result := make([]StationResponse, 0, len(stations))
	for _, station := range stations {
		resp := StationResponse{
			ID:      station.ID,
			Name:    station.Name,
			Type:    station.Type,
			BaseURL: station.BaseURL,
			Enabled: station.Enabled,
		}

		// 查询最新余额记录
		var history opsdb.BalanceHistory
		err := h.db.WithContext(ctx).
			Where("station_id = ?", station.ID).
			Order("ts DESC").
			First(&history).Error

		if err == nil {
			// 找到记录
			latestBalance := &LatestBalanceResponse{}

			if history.Balance.Valid {
				latestBalance.Balance = &history.Balance.Float64
			}
			if history.Quota.Valid {
				latestBalance.Quota = &history.Quota.Float64
			}
			if history.UsedQuota.Valid {
				latestBalance.UsedQuota = &history.UsedQuota.Float64
			}
			if history.Status.Valid {
				latestBalance.Status = &history.Status.String
			}
			if history.ErrorMsg.Valid {
				latestBalance.ErrorMsg = &history.ErrorMsg.String
			}

			// 格式化时间为 ISO 8601
			tsStr := history.Ts.Format("2006-01-02T15:04:05Z07:00")
			latestBalance.TS = &tsStr

			resp.LatestBalance = latestBalance
		} else if err != gorm.ErrRecordNotFound {
			// 数据库错误（非记录不存在）
			c.JSON(http.StatusInternalServerError, gin.H{
				"success": false,
				"error":   err.Error(),
			})
			return
		}
		// 如果是 ErrRecordNotFound，LatestBalance 保持为 nil

		// 查询阈值配置
		var threshold opsdb.BalanceThreshold
		err = h.db.WithContext(ctx).
			Where("station_id = ?", station.ID).
			First(&threshold).Error

		if err == nil {
			resp.Threshold = &ThresholdResponse{
				SufficientMin: threshold.SufficientMin,
				WarningMin:    threshold.WarningMin,
			}
		} else if err != gorm.ErrRecordNotFound {
			// 数据库错误（非记录不存在）
			c.JSON(http.StatusInternalServerError, gin.H{
				"success": false,
				"error":   err.Error(),
			})
			return
		}
		// 如果是 ErrRecordNotFound，Threshold 保持为 nil

		result = append(result, resp)
	}

	// 3. 返回响应
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    result,
	})
}
