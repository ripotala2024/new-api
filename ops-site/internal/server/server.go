package server

import (
	"io/fs"
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/config"
	alertrulehandler "github.com/QuantumNous/new-api/ops-site/internal/handler/alert_rule"
	audithandler "github.com/QuantumNous/new-api/ops-site/internal/handler/audit"
	cronhandler "github.com/QuantumNous/new-api/ops-site/internal/handler/cron"
)

// NewRouter 创建并配置 Gin 路由
func NewRouter(cfg *config.Config, db *gorm.DB) *gin.Engine {
	// 根据配置设置 Gin 模式
	if cfg.Mode == "release" {
		gin.SetMode(gin.ReleaseMode)
	}

	router := gin.New()

	// 中间件顺序：Recovery → RequestID → CORS
	router.Use(gin.Recovery())
	router.Use(RequestIDMiddleware())
	router.Use(CORSMiddleware(cfg))

	// 健康检查端点
	router.GET("/health", func(c *gin.Context) {
		c.JSON(200, gin.H{
			"success": true,
			"data": gin.H{
				"version": "dev",
				"mode":    cfg.Mode,
			},
		})
	})

	// 静态资源：直接挂根路径，让 embed FS 按原始路径提供
	sub, err := fs.Sub(WebDist, "web_dist")
	if err == nil {
		fileServer := http.FileServer(http.FS(sub))
		router.GET("/static/*filepath", func(c *gin.Context) {
			fileServer.ServeHTTP(c.Writer, c.Request)
		})
	}

	// SPA fallback：所有未匹配路径返回 index.html
	router.NoRoute(func(c *gin.Context) {
		data, err := WebDist.ReadFile("web_dist/index.html")
		if err != nil {
			c.String(http.StatusNotFound, "index.html not found")
			return
		}
		c.Data(http.StatusOK, "text/html; charset=utf-8", data)
	})

	// API 路由组（Story 0.8 接入 AuthRequired 中间件后在此处 Use）
	api := router.Group("/api")
	cronH := cronhandler.New(db)
	api.GET("/cron-runs", cronH.GetRuns)
	api.GET("/cron-jobs", cronH.GetJobs)

	// audit-logs
	auditH := audithandler.New(db)
	api.GET("/audit-logs", stubAdminAuth(), auditH.List)

	// alert-rules CRUD
	alertRuleH := alertrulehandler.New(db)
	api.GET("/alert-rules", stubAdminAuth(), alertRuleH.List)
	api.POST("/alert-rules", stubAdminAuth(), alertRuleH.Create)
	api.PUT("/alert-rules/:id", stubAdminAuth(), alertRuleH.Update)
	api.DELETE("/alert-rules/:id", stubAdminAuth(), alertRuleH.Delete)

	return router
}

// stubAdminAuth 是 Story 0.8 真实鉴权的占位；透传所有请求并注入管理员 role。
func stubAdminAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set("id", 0)
		c.Set("role", "admin")
		c.Next()
	}
}
