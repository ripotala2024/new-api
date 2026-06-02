package server

import (
	"io/fs"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/QuantumNous/new-api/ops-site/internal/config"
)

// NewRouter 创建并配置 Gin 路由
func NewRouter(cfg *config.Config) *gin.Engine {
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

	// 静态资源：/assets/* → embed://web_dist/assets/*
	sub, err := fs.Sub(WebDist, "web_dist")
	if err == nil {
		router.StaticFS("/assets", http.FS(sub))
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

	// TODO: Story 0.5+ 路由组
	// - /api/cron/* (定时任务管理)
	// - /api/audit/* (审计日志查询)
	// - /api/alert/* (告警配置)

	// TODO: Story 0.8 认证中间件
	// api := router.Group("/api")
	// api.Use(AuthMiddleware(cfg))

	return router
}
