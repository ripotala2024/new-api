package auth

import (
	"net/http"
	"time"
)

// sessionTTL 是会话有效期。
const sessionTTL = 12 * time.Hour

// LoginHandler 处理 GET（返回登录表单）与 POST（校验后下发 cookie）。
func (m *Manager) LoginHandler(wantUser, wantPass string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(loginHTML))
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		if !Credentials(r.PostForm.Get("user"), r.PostForm.Get("password"), wantUser, wantPass) {
			http.Error(w, "invalid credentials", http.StatusUnauthorized)
			return
		}
		exp := time.Now().Add(sessionTTL)
		http.SetCookie(w, &http.Cookie{
			Name: CookieName, Value: m.Sign(wantUser, exp), Path: "/",
			Expires: exp, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		})
		http.Redirect(w, r, "/", http.StatusFound)
	}
}

// Require 包裹 handler，cookie 失效则 302 跳 /login。
func (m *Manager) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ck, err := r.Cookie(CookieName)
		if err != nil {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		if _, ok := m.Verify(ck.Value); !ok {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		next.ServeHTTP(w, r)
	})
}

const loginHTML = `<!doctype html><html lang="zh"><head><meta charset="utf-8">` +
	`<meta name="viewport" content="width=device-width,initial-scale=1">` +
	`<title>ops-site 登录</title>` +
	`<link rel="stylesheet" href="/static/shell.css"></head>` +
	`<body class="ops-login-body">` +
	`<div class="ops-login-card">` +
	`<div class="ops-login-logo">运</div>` +
	`<div class="ops-login-title">运管平台</div>` +
	`<div class="ops-login-sub">多主站只读看板 · 受控操作</div>` +
	`<form method="post" action="/login">` +
	`<div class="ops-login-field"><input name="user" placeholder="账号" autofocus></div>` +
	`<div class="ops-login-field"><input name="password" type="password" placeholder="密码"></div>` +
	`<button type="submit" class="ops-btn-primary ops-login-btn">登录</button>` +
	`</form></div></body></html>`
