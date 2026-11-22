package auth

import (
	"html"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// sessionTTL 是会话有效期。
const sessionTTL = 12 * time.Hour

// SessionTTL 返回浏览器会话的滚动有效期。
func SessionTTL() time.Duration { return sessionTTL }

// LoginHandler 处理 GET（返回登录表单）与 POST（校验后下发 cookie）。
// verifyDB 为 nil 时仅校验 env 超管；非 nil 时超管不中则回退到库用户校验。
func (m *Manager) LoginHandler(wantUser, wantPass string, verifyDB func(u, p string) (string, bool)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(loginHTMLForReturn(safeReturnPath(r.URL.Query().Get("return")))))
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
		user, pass := r.PostForm.Get("user"), r.PostForm.Get("password")
		signUser := ""
		if Credentials(user, pass, wantUser, wantPass) {
			signUser = wantUser
		} else if verifyDB != nil {
			if u, ok := verifyDB(user, pass); ok {
				signUser = u
			}
		}
		if signUser == "" {
			http.Error(w, "invalid credentials", http.StatusUnauthorized)
			return
		}
		exp := time.Now().Add(sessionTTL)
		http.SetCookie(w, &http.Cookie{
			Name: CookieName, Value: m.Sign(signUser, exp), Path: "/",
			Expires: exp, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		})
		http.Redirect(w, r, safeReturnPath(r.PostForm.Get("return")), http.StatusFound)
	}
}

// Require 包裹 handler，cookie 失效则 302 跳 /login。
func (m *Manager) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ck, err := r.Cookie(CookieName)
		if err != nil {
			http.Redirect(w, r, loginRedirect(r), http.StatusFound)
			return
		}
		if _, ok := m.Verify(ck.Value); !ok {
			http.Redirect(w, r, loginRedirect(r), http.StatusFound)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func loginRedirect(r *http.Request) string {
	return "/login?expired=1&return=" + url.QueryEscape(r.URL.RequestURI())
}

// safeReturnPath 只允许站内绝对路径，避免登录回跳形成开放重定向。
func safeReturnPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.ContainsAny(raw, "\\\\\\r\\n") {
		return "/"
	}
	return raw
}

func loginHTMLForReturn(returnTo string) string {
	hidden := `<input type="hidden" name="return" value="` + html.EscapeString(returnTo) + `">`
	page := strings.Replace(loginHTML,
		`<form id="ops-login-form" method="post" action="/login">`,
		`<form id="ops-login-form" method="post" action="/login">`+hidden, 1)
	return strings.Replace(page,
		`if(res.ok){window.location.assign('/');return;}`,
		`if(res.ok){window.location.assign(res.url || '/');return;}`, 1)
}

const loginHTML = `<!doctype html><html lang="zh"><head><meta charset="utf-8">` +
	`<meta name="viewport" content="width=device-width,initial-scale=1">` +
	`<title>运管平台 登录</title>` +
	``+
	`<link rel="stylesheet" href="/static/shell.css">
<link rel="stylesheet" href="/static/tailwind.css">
</head>` +
	`<body class="ops-login-body bg-slate-50 text-slate-800">` +
	`<div class="ops-login-card">` +
	`<div class="ops-login-logo">运</div>` +
	`<div class="ops-login-title">运管平台</div>` +
	`<form id="ops-login-form" method="post" action="/login">` +
	`<div class="ops-login-field"><input name="user" placeholder="账号" autofocus></div>` +
	`<div class="ops-login-field"><input name="password" type="password" placeholder="密码"></div>` +
	`<div id="ops-login-error" class="ops-login-error" role="alert" hidden></div>` +
	`<button type="submit" class="ops-btn-primary ops-login-btn">登录</button>` +
	`</form></div>` +
	`<script>(function(){` +
	`var f=document.getElementById('ops-login-form');` +
	`var box=document.getElementById('ops-login-error');` +
	`var btn=f.querySelector('button[type=submit]');` +
	`function showErr(msg){box.textContent=msg;box.hidden=false;}` +
	`f.addEventListener('submit',function(e){` +
	`e.preventDefault();box.hidden=true;btn.disabled=true;` +
	`fetch('/login',{method:'POST',body:new URLSearchParams(new FormData(f)),` +
	`headers:{'X-Requested-With':'fetch'},redirect:'follow'})` +
	`.then(function(res){` +
	`if(res.ok){window.location.assign('/');return;}` +
	`btn.disabled=false;` +
	`showErr(res.status===401?'账号或密码错误':'登录失败（'+res.status+'）');})` +
	`.catch(function(){btn.disabled=false;showErr('网络异常，请重试');});` +
	`});})();</script>` +
	`</body></html>`
