package portalhandler

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	svc "github.com/QuantumNous/new-api/ops-site/internal/service/portal"
	"github.com/QuantumNous/new-api/ops-site/internal/service/urlvalidator"
)

type Handler struct {
	svc *svc.Service
}

func New(db *gorm.DB, mode urlvalidator.Mode) *Handler {
	return &Handler{svc: svc.New(db, mode)}
}

type createReq struct {
	Name         string `json:"name"          binding:"required,min=1,max=64"`
	URL          string `json:"url"           binding:"required"`
	Category     string `json:"category"      binding:"required,min=1,max=32"`
	Region       string `json:"region"        binding:"max=32"`
	Icon         string `json:"icon"          binding:"max=32"`
	DisplayOrder int    `json:"display_order" binding:"gte=0"`
	OpenMode     string `json:"open_mode"     binding:"omitempty,oneof=new_tab same_tab"`
	Enabled      *bool  `json:"enabled"`
}

type updateReq struct {
	Name         *string `json:"name"          binding:"omitempty,min=1,max=64"`
	URL          *string `json:"url"`
	Category     *string `json:"category"      binding:"omitempty,min=1,max=32"`
	Region       *string `json:"region"        binding:"omitempty,max=32"`
	Icon         *string `json:"icon"          binding:"omitempty,max=32"`
	DisplayOrder *int    `json:"display_order" binding:"omitempty,gte=0"`
	OpenMode     *string `json:"open_mode"     binding:"omitempty,oneof=new_tab same_tab"`
	Enabled      *bool   `json:"enabled"`
}

func (h *Handler) List(c *gin.Context) {
	if c.Query("include_disabled") == "1" {
		items, err := h.svc.ListAll(c.Request.Context())
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"items": items}})
		return
	}
	groups, err := h.svc.ListGrouped(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"categories": groups}})
}

// TODO(after Story 0.8 admin role middleware): require admin role here.
func (h *Handler) Create(c *gin.Context) {
	var r createReq
	if err := c.ShouldBindJSON(&r); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	created, err := h.svc.Create(c.Request.Context(), svc.CreateInput{
		Name:         r.Name,
		URL:          r.URL,
		Category:     r.Category,
		Region:       r.Region,
		Icon:         r.Icon,
		DisplayOrder: r.DisplayOrder,
		OpenMode:     r.OpenMode,
		Enabled:      r.Enabled,
	})
	if err != nil {
		if errors.Is(err, svc.ErrInvalidInput) {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
			return
		}
		if errors.Is(err, svc.ErrDuplicate) {
			c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	if _, err := audit.Write(c.Request.Context(), audit.Entry{
		Actor:      audit.UserActor(currentUserID(c)),
		Action:     "portal_link.create",
		ObjectType: "portal_link",
		ObjectID:   strconv.FormatInt(created.Id, 10),
		Before:     nil,
		After:      created,
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "audit failed: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": created})
}

// TODO(after Story 0.8 admin role middleware): require admin role here.
func (h *Handler) Update(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid id"})
		return
	}
	old, err := h.svc.Get(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	var r updateReq
	if err := c.ShouldBindJSON(&r); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	updated, err := h.svc.Update(c.Request.Context(), id, svc.UpdateInput{
		Name:         r.Name,
		URL:          r.URL,
		Category:     r.Category,
		Region:       r.Region,
		Icon:         r.Icon,
		DisplayOrder: r.DisplayOrder,
		OpenMode:     r.OpenMode,
		Enabled:      r.Enabled,
	})
	if err != nil {
		if errors.Is(err, svc.ErrInvalidInput) {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
			return
		}
		if errors.Is(err, svc.ErrDuplicate) {
			c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	if _, err := audit.Write(c.Request.Context(), audit.Entry{
		Actor:      audit.UserActor(currentUserID(c)),
		Action:     "portal_link.update",
		ObjectType: "portal_link",
		ObjectID:   strconv.FormatInt(id, 10),
		Before:     old,
		After:      updated,
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "audit failed: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": updated})
}

// TODO(after Story 0.8 admin role middleware): require admin role here.
func (h *Handler) Delete(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid id"})
		return
	}
	old, err := h.svc.Get(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err := h.svc.SoftDelete(c.Request.Context(), id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	after := *old
	after.Enabled = false
	if _, err := audit.Write(c.Request.Context(), audit.Entry{
		Actor:      audit.UserActor(currentUserID(c)),
		Action:     "portal_link.delete",
		ObjectType: "portal_link",
		ObjectID:   strconv.FormatInt(id, 10),
		Before:     old,
		After:      &after,
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "audit failed: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "deleted"})
}

// currentUserID 从 gin.Context 读 auth middleware 注入的用户 ID（int）。
// 未注入时（单测直接打 handler）返回 0，对应 "ops-site:user:0"。
func currentUserID(c *gin.Context) int {
	return c.GetInt("id")
}
