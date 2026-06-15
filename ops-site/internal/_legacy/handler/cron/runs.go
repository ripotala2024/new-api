package cronhandler

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	cronservice "github.com/QuantumNous/new-api/ops-site/internal/service/cron"
)

type Handler struct{ svc *cronservice.Service }

func New(db *gorm.DB) *Handler {
	return &Handler{svc: cronservice.New(db)}
}

// GET /api/cron-runs?job_id=&limit=20&offset=0
func (h *Handler) GetRuns(c *gin.Context) {
	jobID := c.Query("job_id")
	limit := queryInt(c, "limit", 20)
	offset := queryInt(c, "offset", 0)

	rows, total, err := h.svc.ListRuns(c.Request.Context(), jobID, limit, offset)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false, "code": "db_error", "message": err.Error(),
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"items":    rows,
			"total":    total,
			"has_more": int64(offset+limit) < total,
		},
	})
}

// GET /api/cron-jobs
func (h *Handler) GetJobs(c *gin.Context) {
	jobs, err := h.svc.ListJobs(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false, "code": "db_error", "message": err.Error(),
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"items": jobs}})
}

func queryInt(c *gin.Context, key string, def int) int {
	if v, err := strconv.Atoi(c.Query(key)); err == nil && v > 0 {
		return v
	}
	return def
}
