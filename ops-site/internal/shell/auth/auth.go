// Package auth 实现 admin/password → HMAC 签名 cookie 的统一鉴权。
package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// CookieName 是会话 cookie 名。
const CookieName = "ops_session"

// Manager 用 session key 签发/校验 HMAC cookie。
type Manager struct{ key []byte }

// New 用 session key 构造 Manager。
func New(key []byte) *Manager { return &Manager{key: key} }

// Sign 产出 "user|expUnix|sig" 形式的 token；sig = HMAC-SHA256(user|expUnix)。
func (m *Manager) Sign(user string, exp time.Time) string {
	payload := user + "|" + strconv.FormatInt(exp.Unix(), 10)
	return payload + "|" + m.mac(payload)
}

// Verify 校验签名与过期，返回 user。
func (m *Manager) Verify(token string) (string, bool) {
	parts := strings.Split(token, "|")
	if len(parts) != 3 {
		return "", false
	}
	payload := parts[0] + "|" + parts[1]
	if subtle.ConstantTimeCompare([]byte(m.mac(payload)), []byte(parts[2])) != 1 {
		return "", false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return "", false
	}
	return parts[0], true
}

func (m *Manager) mac(payload string) string {
	h := hmac.New(sha256.New, m.key)
	h.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

// Credentials 校验登录账号密码（常数时间比较）。
func Credentials(user, pass, wantUser, wantPass string) bool {
	uOK := subtle.ConstantTimeCompare([]byte(user), []byte(wantUser)) == 1
	pOK := subtle.ConstantTimeCompare([]byte(pass), []byte(wantPass)) == 1
	return uOK && pOK
}

var _ = fmt.Sprintf
