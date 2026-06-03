package audithandler

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	auditservice "github.com/QuantumNous/new-api/ops-site/internal/service/audit"
)

type Handler struct {
	Svc auditservice.AuditService
}

func New(db *gorm.DB) *Handler {
	return &Handler{Svc: auditservice.New(db)}
}

// GET /api/audit-logs
func (h *Handler) List(c *gin.Context) {
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if err != nil || limit < 1 || limit > 50 {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false, "code": "param_invalid",
			"message": "limit must be in [1, 50]",
		})
		return
	}
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))

	req := auditservice.ListRequest{Limit: limit, Offset: offset}
	if v := c.Query("actor"); v != "" {
		req.Actor = &v
	}
	if v := c.Query("actor_kind"); v != "" {
		req.ActorKind = &v
	}
	if v := c.Query("object_type"); v != "" {
		req.ObjectType = &v
	}
	if v := c.Query("object_id"); v != "" {
		req.ObjectID = &v
	}
	if v := c.Query("action"); v != "" {
		req.Action = &v
	}
	if v := c.Query("from"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"success": false, "code": "param_invalid", "message": "from must be RFC3339",
			})
			return
		}
		req.From = &t
	}
	if v := c.Query("to"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"success": false, "code": "param_invalid", "message": "to must be RFC3339",
			})
			return
		}
		req.To = &t
	}

	resp, err := h.Svc.List(c.Request.Context(), req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false, "code": "db_error", "message": err.Error(),
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": resp})
}
