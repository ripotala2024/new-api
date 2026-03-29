package main

import (
	"log"
	"os"

	"github.com/QuantumNous/new-api-panel/internal/auth"
	"github.com/QuantumNous/new-api-panel/internal/handler"
	"github.com/gin-gonic/gin"
)

func main() {
	// 初始化 JWT
	jwtSecret := os.Getenv("JWT_SECRET")
	if jwtSecret == "" {
		jwtSecret = "change-me-in-production"
	}
	auth.InitJWT(jwtSecret)

	// 初始化管理员密码
	adminPass := os.Getenv("ADMIN_PASSWORD")
	if adminPass == "" {
		// 尝试从 Docker Secret 读取
		if data, err := os.ReadFile("/run/secrets/panel_admin_password"); err == nil {
			adminPass = string(data)
		} else {
			adminPass = "admin123"
			log.Println("WARNING: using default admin password")
		}
	}
	hash, err := auth.HashPassword(adminPass)
	if err != nil {
		log.Fatal("failed to hash admin password:", err)
	}
	auth.InitAdmin(hash)

	r := gin.Default()

	// 健康检查
	r.GET("/api/health", func(c *gin.Context) {
		c.JSON(200, gin.H{"status": "ok"})
	})

	// 登录
	r.POST("/api/login", auth.LoginHandler)

	// 需要认证的路由组
	api := r.Group("/api", auth.AuthMiddleware())
	{
		// 服务管理
		api.GET("/services", handler.GetServices)
		api.GET("/services/:name/tasks", handler.GetServiceTasks)
		api.POST("/services/:name/scale", handler.ScaleService)

		// 升级回滚
		api.GET("/versions", handler.GetVersions)
		api.POST("/upgrade", handler.UpgradeService)
		api.POST("/rollback", handler.RollbackService)

		// 日志
		api.GET("/logs/:name", handler.GetServiceLogs)

		// 基础设施
		api.GET("/nodes", handler.GetNodes)
		api.GET("/cluster/info", handler.GetSwarmInfo)

		// 流量
		api.GET("/traffic/services", handler.GetTrafficServices)
		api.GET("/traffic/stats", handler.GetTrafficStats)

		// Registry 镜像管理
		api.GET("/registry/tags", handler.GetRegistryTags)
		api.GET("/registry/current", handler.GetRegistryCurrentVersions)
		api.GET("/registry/platform", handler.GetNodePlatform)
		api.POST("/registry/upgrade", handler.RegistryUpgrade)
		api.POST("/registry/restart", handler.RestartDeployment)

		// 配置
		api.GET("/config", handler.GetConfig)
	}

	// 静态文件 serve（SPA）
	webDir := os.Getenv("WEB_DIR")
	if webDir == "" {
		webDir = "web/dist"
	}
	r.Static("/assets", webDir+"/assets")
	r.StaticFile("/favicon.svg", webDir+"/favicon.svg")
	r.StaticFile("/icons.svg", webDir+"/icons.svg")
	r.NoRoute(func(c *gin.Context) {
		c.File(webDir + "/index.html")
	})

	port := os.Getenv("PORT")
	if port == "" {
		port = "9090"
	}
	log.Printf("Panel server starting on :%s", port)
	if err := r.Run(":" + port); err != nil {
		log.Fatal(err)
	}
}
