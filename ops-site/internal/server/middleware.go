package server

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/QuantumNous/new-api/ops-site/internal/config"
)

// RequestIDMiddleware 为每个请求生成唯一 ID
func RequestIDMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		// 尝试从请求头获取，没有则生成新的
		requestID := c.GetHeader("X-Request-Id")
		if requestID == "" {
			requestID = uuid.New().String()
		}

		// 设置到响应头和上下文
		c.Header("X-Request-Id", requestID)
		c.Set("request_id", requestID)

		c.Next()
	}
}

// CORSMiddleware CORS 中间件
func CORSMiddleware(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		// dev 模式下宽松策略
		if cfg.Mode == "dev" {
			c.Header("Access-Control-Allow-Origin", "*")
			c.Header("Access-Control-Allow-Methods", "*")
			c.Header("Access-Control-Allow-Headers", "*")
		} else {
			// TODO: Story 0.8 生产环境 CORS 配置
			// 从 cfg.AllowOrigins 读取白名单
			c.Header("Access-Control-Allow-Origin", "*")
			c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
			c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Request-Id")
		}

		c.Header("Access-Control-Allow-Credentials", "true")

		// 处理预检请求
		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(204)
			return
		}

		c.Next()
	}
}
