package model

import (
	"net/http"
	"os"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/gin-gonic/gin"
)

type RequestRejectionLogParams struct {
	StatusCode int
	Message    string
	Stage      string
	ErrorType  string
	ErrorCode  string
}

// RecordRequestRejection records terminal API 401/403s, including failures
// before relay/billing starts. It never reads the request body or query string.
// Unresolved API keys are correlated by HMAC fingerprint, not plaintext.
func RecordRequestRejection(c *gin.Context, params RequestRejectionLogParams) {
	if params.StatusCode != http.StatusUnauthorized && params.StatusCode != http.StatusForbidden {
		return
	}
	if common.GetContextKeyBool(c, constant.ContextKeyRequestRejectionLogged) {
		return
	}
	common.SetContextKey(c, constant.ContextKeyRequestRejectionLogged, true)
	message := params.Message
	if key := c.GetString("token_key"); key != "" {
		message = strings.ReplaceAll(message, key, "[REDACTED]")
	}
	message = kitutil.MaskSensitiveInfo(message, common.UpstreamAddresses(c)...)
	if runes := []rune(message); len(runes) > 2048 {
		message = string(runes[:2048])
	}
	group := common.GetContextKeyString(c, constant.ContextKeyAutoGroup)
	if group == "" {
		group = common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
	}
	if group == "" {
		group = common.GetContextKeyString(c, constant.ContextKeyTokenGroup)
	}
	if group == "" {
		group = common.GetContextKeyString(c, constant.ContextKeyUserGroup)
	}
	host, _ := os.Hostname()
	adminInfo := map[string]interface{}{
		"token_dept_id":     common.GetContextKeyInt(c, constant.ContextKeyTokenDeptId),
		"token_fingerprint": common.GetContextKeyString(c, constant.ContextKeyTokenFingerprint),
		"node_name":         common.NodeName, "instance": host,
	}
	for _, key := range []string{"auth_token_status", "user_status", "auth_department_status"} {
		if value, ok := c.Get(key); ok {
			adminInfo[key] = value
		}
	}
	other := NewLogOther()
	other.MergePublic(map[string]any{"status_code": params.StatusCode, "error_type": params.ErrorType, "error_code": params.ErrorCode, "stage": params.Stage})
	if c.Request != nil {
		other.SetPublic("request_method", c.Request.Method)
		if c.Request.URL != nil {
			other.SetPublic("request_path", c.Request.URL.Path)
		}
		agent := []rune(c.Request.UserAgent())
		if len(agent) > 512 {
			agent = agent[:512]
		}
		adminInfo["user_agent"] = string(agent)
	}
	other.MergeAdmin(adminInfo)
	// JSON escapes control characters in client-supplied metadata and keeps
	// one diagnostic event per line in container logs.
	diagnostic := map[string]interface{}{"request_id": c.GetString(common.RequestIdKey), "upstream_request_id": c.GetString(common.UpstreamRequestIdKey), "user_id": c.GetInt("id"), "token_id": c.GetInt("token_id"), "channel_id": c.GetInt("channel_id"), "message": message, "details": other}
	logger.LogError(c, "request rejected: "+common.GetJsonString(diagnostic))
	if !constant.ErrorLogEnabled || common.GetContextKeyBool(c, constant.ContextKeyRequestErrorLogRecorded) {
		return
	}
	RecordErrorLog(c, c.GetInt("id"), c.GetInt("channel_id"), c.GetString("original_model"), c.GetString("token_name"), message, c.GetInt("token_id"), 0, common.GetContextKeyBool(c, constant.ContextKeyIsStream), group, other)
	common.SetContextKey(c, constant.ContextKeyRequestErrorLogRecorded, true)
}
