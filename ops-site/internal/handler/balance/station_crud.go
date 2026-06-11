package balance

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/service/urlvalidator"
)

// 上游站点 CRUD（FR-10 配套管理 UI 的后端）。
// 约定：
//   - token 明文只进 secret_store（AES-GCM），站点行仅存引用名 user_token_ref；
//     审计 before/after 携带的是站点行（含引用名），绝不含明文。
//   - 配置变更必审计（FR-21），审计失败 = 整体失败（与 portal_link CRUD 同模式）。

const stationTypeOneof = "new-api sub2api custom"

func validStationType(t string) bool {
	return t == "new-api" || t == "sub2api" || t == "custom"
}

// stationTokenRef 站点 token 在 secret_store 中的引用名
func stationTokenRef(stationID int64) string {
	return fmt.Sprintf("upstream_station_token_%d", stationID)
}

type createStationReq struct {
	Name    string `json:"name" binding:"required,min=1,max=64"`
	Type    string `json:"type" binding:"required"`
	BaseURL string `json:"base_url" binding:"required"`
	Token   string `json:"token" binding:"required,min=1"`
	Enabled *bool  `json:"enabled"`
}

type updateStationReq struct {
	Name    *string `json:"name" binding:"omitempty,min=1,max=64"`
	Type    *string `json:"type"`
	BaseURL *string `json:"base_url"`
	// 留空 = 不更换 token
	Token   string `json:"token"`
	Enabled *bool  `json:"enabled"`
}

// stationView 对外响应（不含 user_token_ref，引用名属内部实现细节）
type stationView struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	BaseURL string `json:"base_url"`
	Enabled bool   `json:"enabled"`
}

func toStationView(s *opsdb.UpstreamStation) stationView {
	return stationView{ID: s.ID, Name: s.Name, Type: s.Type, BaseURL: s.BaseURL, Enabled: s.Enabled}
}

// CreateStation POST /api/v1/balance/stations
func (h *Handler) CreateStation(c *gin.Context) {
	ctx := c.Request.Context()

	var req createStationReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if !validStationType(req.Type) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "type must be one of: " + stationTypeOneof})
		return
	}
	if err := urlvalidator.Validate(ctx, req.BaseURL, h.urlMode); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "base_url invalid: " + err.Error()})
		return
	}

	// 名称唯一性预检（uniqueIndex 兜底）
	var dup int64
	if err := h.db.WithContext(ctx).Model(&opsdb.UpstreamStation{}).
		Where("name = ?", req.Name).Count(&dup).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	if dup > 0 {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "station name already exists"})
		return
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	station := opsdb.UpstreamStation{
		Name:         req.Name,
		Type:         req.Type,
		BaseURL:      req.BaseURL,
		UserTokenRef: "",
		Enabled:      enabled,
	}
	if err := h.db.WithContext(ctx).Create(&station).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}

	// token 入 secret_store，站点行只挂引用名；secret 写失败则回滚站点行
	ref := stationTokenRef(station.ID)
	if err := h.secrets.Set(ctx, ref, req.Token); err != nil {
		h.db.WithContext(ctx).Delete(&opsdb.UpstreamStation{}, station.ID)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "store token failed: " + err.Error()})
		return
	}
	station.UserTokenRef = ref
	if err := h.db.WithContext(ctx).Model(&opsdb.UpstreamStation{}).
		Where("id = ?", station.ID).Update("user_token_ref", ref).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}

	if _, err := audit.Write(ctx, audit.Entry{
		Actor:      audit.UserActor(currentUserID(c)),
		Action:     "upstream_station.create",
		ObjectType: "upstream_station",
		ObjectID:   strconv.FormatInt(station.ID, 10),
		Before:     nil,
		After:      &station,
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "audit failed: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": toStationView(&station)})
}

// UpdateStation PUT /api/v1/balance/stations/:id
func (h *Handler) UpdateStation(c *gin.Context) {
	ctx := c.Request.Context()

	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid id"})
		return
	}

	var old opsdb.UpstreamStation
	if err := h.db.WithContext(ctx).Where("id = ?", id).First(&old).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "station not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}

	var req updateStationReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}

	updated := old
	if req.Name != nil && *req.Name != old.Name {
		var dup int64
		if err := h.db.WithContext(ctx).Model(&opsdb.UpstreamStation{}).
			Where("name = ? AND id <> ?", *req.Name, id).Count(&dup).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
			return
		}
		if dup > 0 {
			c.JSON(http.StatusConflict, gin.H{"success": false, "message": "station name already exists"})
			return
		}
		updated.Name = *req.Name
	}
	if req.Type != nil {
		if !validStationType(*req.Type) {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "type must be one of: " + stationTypeOneof})
			return
		}
		updated.Type = *req.Type
	}
	if req.BaseURL != nil {
		if err := urlvalidator.Validate(ctx, *req.BaseURL, h.urlMode); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "base_url invalid: " + err.Error()})
			return
		}
		updated.BaseURL = *req.BaseURL
	}
	if req.Enabled != nil {
		updated.Enabled = *req.Enabled
	}
	if req.Token != "" {
		ref := updated.UserTokenRef
		if ref == "" {
			ref = stationTokenRef(id)
		}
		if err := h.secrets.Set(ctx, ref, req.Token); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "store token failed: " + err.Error()})
			return
		}
		updated.UserTokenRef = ref
	}

	if err := h.db.WithContext(ctx).Model(&opsdb.UpstreamStation{}).
		Where("id = ?", id).Updates(map[string]interface{}{
		"name":           updated.Name,
		"type":           updated.Type,
		"base_url":       updated.BaseURL,
		"user_token_ref": updated.UserTokenRef,
		"enabled":        updated.Enabled,
	}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}

	if _, err := audit.Write(ctx, audit.Entry{
		Actor:      audit.UserActor(currentUserID(c)),
		Action:     "upstream_station.update",
		ObjectType: "upstream_station",
		ObjectID:   strconv.FormatInt(id, 10),
		Before:     &old,
		After:      &updated,
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "audit failed: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": toStationView(&updated)})
}

// DeleteStation DELETE /api/v1/balance/stations/:id
// 删除站点行 + 阈值配置 + secret 引用；balance_history 保留（按 90 天滚动归档自然过期）。
func (h *Handler) DeleteStation(c *gin.Context) {
	ctx := c.Request.Context()

	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid id"})
		return
	}

	var old opsdb.UpstreamStation
	if err := h.db.WithContext(ctx).Where("id = ?", id).First(&old).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "station not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}

	if err := h.db.WithContext(ctx).Where("station_id = ?", id).Delete(&opsdb.BalanceThreshold{}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err := h.db.WithContext(ctx).Delete(&opsdb.UpstreamStation{}, id).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	// secret 清理 best-effort：站点已删，残留密文无引用且加密存放，不阻塞删除
	if old.UserTokenRef != "" {
		_ = h.secrets.Delete(ctx, old.UserTokenRef)
	}

	if _, err := audit.Write(ctx, audit.Entry{
		Actor:      audit.UserActor(currentUserID(c)),
		Action:     "upstream_station.delete",
		ObjectType: "upstream_station",
		ObjectID:   strconv.FormatInt(id, 10),
		Before:     &old,
		After:      nil,
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "audit failed: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true})
}

// PollStationNow POST /api/v1/balance/stations/:id/poll
// 手动查询单站余额（source=manual），用于新建站点后立即验证 token / 排障，
// 不必等每小时的 balance_poll cron。
func (h *Handler) PollStationNow(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid id"})
		return
	}
	if h.poller == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "balance poller unavailable"})
		return
	}

	history, err := h.poller.PollOne(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "station not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}

	resp := LatestBalanceResponse{}
	if history.Balance.Valid {
		resp.Balance = &history.Balance.Float64
	}
	if history.Quota.Valid {
		resp.Quota = &history.Quota.Float64
	}
	if history.UsedQuota.Valid {
		resp.UsedQuota = &history.UsedQuota.Float64
	}
	if history.Status.Valid {
		resp.Status = &history.Status.String
	}
	if history.ErrorMsg.Valid {
		resp.ErrorMsg = &history.ErrorMsg.String
	}
	ts := history.Ts.Format("2006-01-02T15:04:05Z07:00")
	resp.TS = &ts

	c.JSON(http.StatusOK, gin.H{"success": true, "data": resp})
}
