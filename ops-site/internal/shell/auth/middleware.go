package auth

import (
	"html"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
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
// 浏览器解析 URL 时会删掉制表符、换行等控制字符并把反斜杠当作斜杠，
// 所以 "/\t/evil.example" 这类写法在浏览器里等同 "//evil.example"，一律退回首页。
func safeReturnPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") ||
		strings.ContainsRune(raw, '\\') || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return "/"
	}
	if u, err := url.Parse(raw); err != nil || u.Scheme != "" || u.Host != "" {
		return "/"
	}
	return raw
}

func loginHTMLForReturn(returnTo string) string {
	hidden := `<input type="hidden" name="return" value="` + html.EscapeString(returnTo) + `">`
	return strings.Replace(loginHTML,
		`<form id="ops-login-form" method="post" action="/login">`,
		`<form id="ops-login-form" method="post" action="/login">`+hidden, 1)
}

const loginHTML = `<!doctype html><html lang="zh"><head><meta charset="utf-8">` +
	`<meta name="viewport" content="width=device-width,initial-scale=1">` +
	`<title>运管平台 登录</title>` +
	`` +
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
	// 登录成功后回到 return（服务端已用 safeReturnPath 限定为站内路径，这里再按同源校验一次）。
	// 不能用 res.url：fetch 跟随重定向后的地址不含 hash，SPA 的 #<页面> 会丢失。
	// 会话过期时直接打开 /app/#<页面>，服务端只拿到 /app/，hash 留在登录页地址上，需要补回。
	`if(res.ok){var ret=f.querySelector('input[name=return]');var to=(ret&&ret.value)||'/';` +
	`if(location.hash&&to.indexOf('#')<0&&/^\/app\/?$/.test(to))to='/app/'+location.hash;` +
	`try{if(new URL(to,location.origin).origin!==location.origin)to='/';}catch(_){to='/';}` +
	`window.location.assign(to);return;}` +
	`btn.disabled=false;` +
	`showErr(res.status===401?'账号或密码错误':'登录失败（'+res.status+'）');})` +
	`.catch(function(){btn.disabled=false;showErr('网络异常，请重试');});` +
	`});})();</script>` +
	`</body></html>`
