package controller

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// A server-to-server trace receipt is a distinct purpose, not an iframe
// session or an origin allowed to embed Analytics.
const analyticsTraceGrantParent = "https://trace-lookup.invalid"

type analyticsEmbedGrantRequest struct {
	Page        string `json:"page"`
	Parent      string `json:"parent_origin"`
	BillWrite   bool   `json:"bill_write"`
}

// The final origin canonicalization and exact frame-ancestors policy remain
// the Analytics site's responsibility. This endpoint binds the exact string.
func validAnalyticsGrantParent(raw string) bool {
	if raw == "" || len(raw) > 512 || strings.ContainsAny(raw, " \t\r\n;,'\"*\\") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" ||
		u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	ip := net.ParseIP(u.Hostname())
	return u.Scheme == "http" && (u.Hostname() == "localhost" || (ip != nil && ip.IsLoopback()))
}

func analyticsGrantPageScope(page string, billWrite bool) (scope string, root, valid bool) {
	if billWrite && page != "bills" {
		return "", false, false
	}
	switch page {
	case "overview", "logs", "rank", "trace-lookup":
		return "", false, true
	case "bills":
		if billWrite {
			return "billing:write", false, true
		}
		return "", false, true
	case "error-overview":
		return "ops:read", true, true
	case "error-governance", "error-alert-delivery":
		return "ops:write", true, true
	default:
		return "", false, false
	}
}

// IssueAnalyticsEmbedGrant runs behind AdminAuth and the declared log:read
// PAT rule. It deliberately accepts neither a browser JWT nor a legacy SK.
// Legacy-only stations retain the old fixed-source path during transition.
func IssueAnalyticsEmbedGrant(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	deny := func() {
		writeAccessTokenError(c, http.StatusForbidden, "ANALYTICS_EMBED_SCOPE_DENIED", "Unauthorized, insufficient privileges")
	}
	unavailable := func() {
		writeAccessTokenError(c, http.StatusServiceUnavailable, "ANALYTICS_EMBED_AUTH_UNAVAILABLE", "Database error, please contact the administrator")
	}
	uid, err := strconv.Atoi(c.GetHeader("New-Api-User"))
	tokenID := c.GetInt("access_token_id")
	ref := c.GetString("access_token_ref")
	if err != nil || uid <= 0 || uid != c.GetInt("id") ||
		!c.GetBool("use_access_token") || c.GetBool("access_token_legacy") || tokenID <= 0 || ref == "" {
		deny()
		return
	}
	var req analyticsEmbedGrantRequest
	if err := common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, 4096), &req); err != nil {
		writeAccessTokenError(c, http.StatusBadRequest, "INVALID_ANALYTICS_EMBED_GRANT", "Invalid request body.")
		return
	}
	scope, root, valid := analyticsGrantPageScope(req.Page, req.BillWrite)
	if !valid || !validAnalyticsGrantParent(req.Parent) ||
		(req.Page == "trace-lookup" && req.Parent != analyticsTraceGrantParent) {
		writeAccessTokenError(c, http.StatusBadRequest, "INVALID_ANALYTICS_EMBED_GRANT", "Invalid request body.")
		return
	}

	// Reload the live owner and token from the authoritative main DB. The
	// receipt is also bound to these values at redemption, so a changed role,
	// auth version, revoked token or changed scope cannot be replayed.
	db := model.DB.WithContext(c.Request.Context())
	var user model.User
	if err := db.Select("id", "username", "role", "status", "auth_version").First(&user, uid).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			deny()
		} else {
			unavailable()
		}
		return
	}
	if user.Status != common.UserStatusEnabled || strings.TrimSpace(user.Username) == "" ||
		(user.Role != common.RoleAdminUser && user.Role != common.RoleRootUser) ||
		user.AuthVersion <= 0 || (root && user.Role != common.RoleRootUser) {
		deny()
		return
	}
	var token model.UserAccessToken
	if err := db.Where("id = ? AND user_id = ?", tokenID, uid).First(&token).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			deny()
		} else {
			unavailable()
		}
		return
	}
	now := common.GetTimestamp()
	scopes := token.GetScopes()
	if token.TokenHash != ref || token.Expired(now) ||
		!service.AccessTokenScopeGranted(scopes, "log:read") ||
		(scope != "" && !service.AccessTokenScopeGranted(scopes, scope)) {
		deny()
		return
	}
	var entropy [32]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		unavailable()
		return
	}
	raw := "aeg_" + hex.EncodeToString(entropy[:])
	expires := now + 60
	if token.ExpiresAt > 0 && token.ExpiresAt < expires {
		expires = token.ExpiresAt
	}
	grant := model.AnalyticsEmbedGrant{
		Hash: model.AnalyticsEmbedGrantHash(raw), UserID: uid, TokenID: tokenID,
		TokenRef: ref, ScopeHash: model.AnalyticsEmbedScopeHash(token.Scopes),
		Role: user.Role, AuthVersion: user.AuthVersion, Page: req.Page, Parent: req.Parent,
		BillWrite: req.BillWrite, ExpiresAt: expires,
	}
	if err := db.Create(&grant).Error; err != nil {
		unavailable()
		return
	}
	common.ApiSuccess(c, gin.H{"grant": raw})
}
