package server

// Re-export middleware functions for backward compatibility
// Actual implementations moved to internal/server/middleware/ subdirectory

import (
	"github.com/QuantumNous/new-api/ops-site/internal/config"
	"github.com/QuantumNous/new-api/ops-site/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

// RequestIDMiddleware delegates to middleware.RequestIDMiddleware
func RequestIDMiddleware() gin.HandlerFunc {
	return middleware.RequestIDMiddleware()
}

// CORSMiddleware delegates to middleware.CORSMiddleware
func CORSMiddleware(cfg *config.Config) gin.HandlerFunc {
	return middleware.CORSMiddleware(cfg)
}
