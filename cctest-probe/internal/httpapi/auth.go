package httpapi

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"
)

const (
	sessionCookieName = "ccp_session"

	// sessionTTL 是 session 有效期。进程内存储，重启即失效——
	// 这是单管理员的运维工具，没有必要为"重启后免登录"引入持久化。
	sessionTTL = 12 * time.Hour

	// maxLoginFailures 与 loginBackoff 构成失败限速。
	// 单密码接口不限速等于敞开暴力枚举。
	maxLoginFailures = 5
	loginBackoff     = 5 * time.Minute
)

// Auth 管理管理员身份。两种角色没有中间态：持有有效 session 即管理员，
// 否则就是普通用户（未登录）。
type Auth struct {
	password string
	logger   *slog.Logger

	mu       sync.Mutex
	sessions map[string]time.Time // token → 过期时刻
	failures map[string]*failureState

	now func() time.Time
}

type failureState struct {
	count     int
	blockedAt time.Time
}

// NewAuth 构造鉴权器。password 为空时调用方应当拒绝启动——
// 空密码会让权限层形同虚设。
func NewAuth(password string, logger *slog.Logger) *Auth {
	return &Auth{
		password: password,
		logger:   logger,
		sessions: map[string]time.Time{},
		failures: map[string]*failureState{},
		now:      time.Now,
	}
}

// Login 校验密码并发 session cookie。
func (a *Auth) Login(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体格式错误")
		return
	}

	ip := clientIP(r)
	if a.isBlocked(ip) {
		// 退避期内即使密码正确也拒绝，否则限速可被"穷举到对的那次"绕过。
		writeJSONError(w, http.StatusTooManyRequests, "登录失败次数过多，请稍后再试")
		return
	}

	// 定时比较，避免按字符逐位泄漏密码长度与前缀。
	if subtle.ConstantTimeCompare([]byte(body.Password), []byte(a.password)) != 1 {
		a.recordFailure(ip)
		a.logger.Warn("管理员登录失败", "ip", ip)
		writeJSONError(w, http.StatusUnauthorized, "密码错误")
		return
	}

	token, err := newSessionToken()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "创建会话失败")
		return
	}
	a.grant(ip, token)

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil,
		Expires:  a.now().Add(sessionTTL),
	})
	writeJSON(w, http.StatusOK, map[string]bool{"is_admin": true})
}

// Logout 作废当前 session。
func (a *Auth) Logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookieName); err == nil {
		a.mu.Lock()
		delete(a.sessions, c.Value)
		a.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"is_admin": false})
}

// IsAdmin 判断请求是否持有有效的管理员 session。
func (a *Auth) IsAdmin(r *http.Request) bool {
	c, err := r.Cookie(sessionCookieName)
	if err != nil || c.Value == "" {
		return false
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	exp, ok := a.sessions[c.Value]
	if !ok {
		return false
	}
	if a.now().After(exp) {
		delete(a.sessions, c.Value)
		return false
	}
	return true
}

// RequireAdmin 包装仅管理员可访问的 handler。
func (a *Auth) RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.IsAdmin(r) {
			writeJSONError(w, http.StatusUnauthorized, "需要管理员身份")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *Auth) grant(ip, token string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sessions[token] = a.now().Add(sessionTTL)
	// 成功即清零该 IP 的失败计数：合法用户敲错几次不该留下长期惩罚。
	delete(a.failures, ip)
	a.pruneExpiredLocked()
}

// pruneExpiredLocked 清理过期 session，防止长期运行后 map 无界增长。
func (a *Auth) pruneExpiredLocked() {
	now := a.now()
	for token, exp := range a.sessions {
		if now.After(exp) {
			delete(a.sessions, token)
		}
	}
}

func (a *Auth) recordFailure(ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	st, ok := a.failures[ip]
	if !ok {
		st = &failureState{}
		a.failures[ip] = st
	}
	st.count++
	if st.count >= maxLoginFailures {
		st.blockedAt = a.now()
	}
}

func (a *Auth) isBlocked(ip string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	st, ok := a.failures[ip]
	if !ok || st.count < maxLoginFailures {
		return false
	}
	if a.now().Sub(st.blockedAt) >= loginBackoff {
		delete(a.failures, ip)
		return false
	}
	return true
}

func newSessionToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// clientIP 取请求来源 IP 作为限速维度。
//
// 只用 RemoteAddr，不信任 X-Forwarded-For：该头可被客户端任意伪造，
// 用它做限速等于没有限速。部署在反代后时限速维度会退化为反代 IP，
// 这是有意的保守选择——宁可限得过严，不可被绕过。
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
