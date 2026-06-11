package balance

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

type UpdateThresholdRequest struct {
	SufficientMin float64 `json:"sufficient_min" binding:"required"`
	WarningMin    float64 `json:"warning_min" binding:"required"`
}

func (h *Handler) UpdateBalanceThreshold(c *gin.Context) {
	stationID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "invalid station_id",
		})
		return
	}

	var req UpdateThresholdRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	// C3: 阈值非负校验（sufficient_min > 0，warning_min >= 0）
	if req.SufficientMin <= 0 || req.WarningMin < 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "阈值必须为非负数，sufficient_min 必须大于 0",
		})
		return
	}

	// 校验阈值合理性
	if req.WarningMin >= req.SufficientMin {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "warning_min must be less than sufficient_min",
		})
		return
	}

	// 检查站点是否存在
	var station opsdb.UpstreamStation
	if err := h.db.Where("id = ?", stationID).First(&station).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			c.JSON(http.StatusNotFound, gin.H{
				"success": false,
				"message": "station not found",
			})
		} else {
			c.JSON(http.StatusInternalServerError, gin.H{
				"success": false,
				"message": "failed to query station",
			})
		}
		return
	}

	// Upsert: 查询是否已存在阈值配置
	var threshold opsdb.BalanceThreshold
	err = h.db.Where("station_id = ?", stationID).First(&threshold).Error

	// 审计 before 快照（不存在时为 nil）
	var before *opsdb.BalanceThreshold
	if err == nil {
		cp := threshold
		before = &cp
	}

	if err == gorm.ErrRecordNotFound {
		// 不存在，创建新记录
		threshold = opsdb.BalanceThreshold{
			StationID:     stationID,
			SufficientMin: req.SufficientMin,
			WarningMin:    req.WarningMin,
		}
		if err := h.db.Create(&threshold).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"success": false,
				"message": "failed to create threshold",
			})
			return
		}
	} else if err != nil {
		// 查询错误
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": "failed to query threshold",
		})
		return
	} else {
		// 已存在，更新
		if err := h.db.Model(&threshold).Updates(map[string]interface{}{
			"sufficient_min": req.SufficientMin,
			"warning_min":    req.WarningMin,
		}).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"success": false,
				"message": "failed to update threshold",
			})
			return
		}
	}

	// 阈值属业务配置，变更必审计（FR-21，与 portal_link / upstream_station CRUD 同模式）
	after := opsdb.BalanceThreshold{
		ID:            threshold.ID,
		StationID:     stationID,
		SufficientMin: req.SufficientMin,
		WarningMin:    req.WarningMin,
	}
	if _, err := audit.Write(c.Request.Context(), audit.Entry{
		Actor:      audit.UserActor(currentUserID(c)),
		Action:     "balance_threshold.update",
		ObjectType: "balance_threshold",
		ObjectID:   strconv.FormatInt(stationID, 10),
		Before:     before,
		After:      &after,
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": "audit failed: " + err.Error(),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "阈值已更新",
	})
}
