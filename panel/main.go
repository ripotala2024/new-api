package main

import (
	"log"
	"os"
	"time"

	"github.com/QuantumNous/new-api-panel/internal/auth"
	"github.com/QuantumNous/new-api-panel/internal/handler"
	"github.com/QuantumNous/new-api-panel/internal/monitor"
	"github.com/QuantumNous/new-api-panel/internal/store"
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

	// 监控模块（可选，需要 NEWAPI_DB_DSN）
	monitorEnabled := false
	if newAPIDBDSN := os.Getenv("NEWAPI_DB_DSN"); newAPIDBDSN != "" {
		sqlitePath := os.Getenv("MONITOR_SQLITE_PATH")
		if sqlitePath == "" {
			sqlitePath = "/data/monitor.db"
		}
		sqliteDB, err := store.InitSQLite(sqlitePath)
		if err != nil {
			log.Printf("WARNING: monitor SQLite init failed: %v", err)
		} else {
			pgDB, err := store.InitPG(newAPIDBDSN)
			if err != nil {
				log.Printf("WARNING: monitor PG init failed: %v", err)
			} else {
				pollInterval := 30 * time.Second
				if v := os.Getenv("MONITOR_POLL_INTERVAL"); v != "" {
					if d, err := time.ParseDuration(v); err == nil {
						pollInterval = d
					}
				}

				poller := monitor.NewPoller(monitor.PollerConfig{
					PGDB:                      pgDB,
					SQLiteDB:                  sqliteDB,
					Interval:                  pollInterval,
					FrequencyUpgradeWindow:    5 * time.Minute,
					FrequencyUpgradeThreshold: 10,
				})

				handler.InitMonitor(poller, sqliteDB)
				go poller.Start()

				monitorEnabled = true
				log.Println("Monitor module enabled")
			}
		}
	} else {
		log.Println("NEWAPI_DB_DSN not set, monitor module disabled")
	}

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

		// 监控（仅当 NEWAPI_DB_DSN 配置时启用）
		if monitorEnabled {
			api.GET("/monitor/errors", handler.MonitorErrors)
			api.GET("/monitor/stats", handler.MonitorStats)
			api.GET("/monitor/sse", handler.MonitorSSE)

			api.GET("/monitor/duty", handler.GetDutyConfig)
			api.PUT("/monitor/duty", handler.UpdateDutyConfig)
			api.POST("/monitor/duty/override", handler.OverrideDuty)

			api.GET("/monitor/rules", handler.GetAlertRules)
			api.POST("/monitor/rules", handler.CreateAlertRule)
			api.PUT("/monitor/rules/:id", handler.UpdateAlertRule)
			api.DELETE("/monitor/rules/:id", handler.DeleteAlertRule)

			api.GET("/monitor/alerts", handler.GetAlertHistory)
		}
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
