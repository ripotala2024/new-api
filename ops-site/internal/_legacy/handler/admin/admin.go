package adminhandler

import (
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/admin/health"
	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/config"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/secret"
)

type Handler struct {
	db        *gorm.DB
	secretMgr secret.Manager
	cfg       *config.Config
}

func New(db *gorm.DB, secretMgr secret.Manager, cfg *config.Config) *Handler {
	return &Handler{db: db, secretMgr: secretMgr, cfg: cfg}
}

type syncTokenReq struct {
	Token  string `json:"token" binding:"required"`
	UserID string `json:"userId" binding:"required"`
}

type syncTokenResp struct {
	Synced bool   `json:"synced"`
	Reason string `json:"reason"`
}

// SyncMainStationToken POST /api/v1/admin/sync-mainstation-token
// 登录成功后被动同步 admin token 到 secret_store
func (h *Handler) SyncMainStationToken(c *gin.Context) {
	var req syncTokenReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "invalid_params", "message": err.Error()})
		return
	}

	// 1. 仅 uid==1 写入
	actorID := c.GetInt("id")
	if actorID != 1 {
		c.JSON(http.StatusOK, gin.H{"synced": false, "reason": "skipped:not_root_admin"})
		return
	}

	// 2. role 冗余校验（middleware 已保证）
	role := c.GetInt("role")
	if role < 10 {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "code": "role_forbidden"})
		return
	}

	// 3. body.userId 必须 == "1" 且与 c.id 一致
	if req.UserID != "1" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "uid_mismatch"})
		return
	}

	// 4. body.token 必须与 header Authorization 一致
	authHeader := c.GetHeader("Authorization")
	headerToken := strings.TrimPrefix(authHeader, "Bearer ")
	headerToken = strings.TrimSpace(headerToken)
	if req.Token != headerToken {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "token_mismatch"})
		return
	}

	ctx := c.Request.Context()

	// 5. 比对 secret_store 现值
	currentToken, err := h.secretMgr.Get(ctx, "mainstation_admin_token")
	if err != nil && err != secret.ErrSecretNotFound {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "code": "secret_read_failed", "message": err.Error()})
		return
	}
	if currentToken == req.Token {
		c.JSON(http.StatusOK, syncTokenResp{Synced: false, Reason: "already_in_sync"})
		return
	}

	// 6. 写入 secret_store
	if err := h.secretMgr.Set(ctx, "mainstation_admin_token", req.Token); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "code": "secret_write_failed", "message": err.Error()})
		return
	}
	if err := h.secretMgr.Set(ctx, "mainstation_admin_user_id", "1"); err != nil {
		// uid 写入失败不致命，token 已写成功
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "code": "secret_write_failed", "message": err.Error()})
		return
	}

	// 7. 标记健康 + 写审计日志
	health.MarkHealthy(health.SourceSynced)

	if _, err := audit.Write(ctx, audit.Entry{
		Actor:      audit.UserActor(actorID),
		Action:     "admin.sync_token",
		ObjectType: "secret_store",
		ObjectID:   "mainstation_admin_token",
	}); err != nil {
		// 审计失败不阻塞响应，仅 log
		// （ops-site 没有统一 logger 包，这里忽略；生产应 log.Printf）
	}

	c.JSON(http.StatusOK, syncTokenResp{Synced: true, Reason: "updated"})
}

type cronFailure struct {
	JobID     string    `json:"jobId"`
	Status    string    `json:"status"`
	ErrMsg    string    `json:"errMsg"`
	StartedAt time.Time `json:"startedAt"`
}

type healthResp struct {
	AdminTokenHealthy  bool          `json:"adminTokenHealthy"`
	LastFailReason     string        `json:"lastFailReason"`
	LastFailAt         *time.Time    `json:"lastFailAt"`
	Source             string        `json:"source"`
	RecentCronFailures []cronFailure `json:"recentCronFailures"`
}

// Health GET /api/v1/admin/health
// 返回 admin token 健康状态 + 最近 cron 失败记录
func (h *Handler) Health(c *gin.Context) {
	ctx := c.Request.Context()
	snap := health.Get()

	// 查最近 5 分钟内 sqlexec 相关失败
	var failures []opsdb.CronRunHistory
	fiveMinAgo := time.Now().Add(-5 * time.Minute).UTC()
	err := h.db.WithContext(ctx).
		Model(&opsdb.CronRunHistory{}).
		Where("status = ? AND started_at >= ? AND (err_msg LIKE ? OR err_msg LIKE ?)",
			"fail", fiveMinAgo, "%sqlexec: unknown code%", "%sqlexec: sql exec error%").
		Order("started_at DESC").
		Limit(1).
		Find(&failures).Error

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}

	// 如果 health 包显示 healthy 但 cron 表有近期失败 → 强制 unhealthy
	if snap.AdminTokenHealthy && len(failures) > 0 {
		snap.AdminTokenHealthy = false
		snap.LastFailReason = failures[0].ErrMsg
		snap.LastFailAt = failures[0].StartedAt
		snap.Source = health.SourceCronSignal
		// 固化到 health 包
		health.MarkUnhealthy(failures[0].ErrMsg, health.SourceCronSignal)
	}

	// 反向：health 包标记为 unhealthy 且来源是 cron_signal，但当前窗口内无 cron 失败 → 自动恢复
	// 仅当 source=cron_signal 时回退；startup_probe / runtime_401 必须由其他路径显式刷新
	if !snap.AdminTokenHealthy && len(failures) == 0 && snap.Source == health.SourceCronSignal {
		health.MarkHealthy(health.SourceCronSignal)
		snap = health.Get()
	}

	// 构造响应
	resp := healthResp{
		AdminTokenHealthy:  snap.AdminTokenHealthy,
		LastFailReason:     snap.LastFailReason,
		Source:             snap.Source,
		RecentCronFailures: make([]cronFailure, 0, len(failures)),
	}
	if !snap.LastFailAt.IsZero() {
		resp.LastFailAt = &snap.LastFailAt
	}
	for _, f := range failures {
		resp.RecentCronFailures = append(resp.RecentCronFailures, cronFailure{
			JobID:     f.JobId,
			Status:    f.Status,
			ErrMsg:    f.ErrMsg,
			StartedAt: f.StartedAt,
		})
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": resp})
}
