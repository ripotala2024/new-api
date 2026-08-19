package service

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// ExtractSessionID extracts session ID from request header or generates UUID
// Priority: x-claude-code-session-id > x-cursor-session-id > UUID
func ExtractSessionID(c *gin.Context) string {
	// Priority 1: Claude Code session header
	if sessionID := c.GetHeader("x-claude-code-session-id"); sessionID != "" {
		return sessionID
	}

	// Priority 2: Cursor session header (future support)
	if sessionID := c.GetHeader("x-cursor-session-id"); sessionID != "" {
		return sessionID
	}

	// Fallback: generate UUID
	return uuid.New().String()
}
