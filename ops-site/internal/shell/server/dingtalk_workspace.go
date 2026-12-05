package server

import (
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
)

const miniappWorkspaceTarget = "/miniapp/workspace"
const miniappMorePath = "/miniapp/more"
const miniappReauthPath = "/api/dingtalk/miniapp/reauth"

// Layout selection comes from the verified scoped WebView cookie, never a
// query parameter, User-Agent string or client-supplied identity.
func (s *Server) isDingTalkWebView(r *http.Request,user string) bool {
	if user=="" || VerifiedDingTalkUser(r)!=user { return false }
	cookie,err:=r.Cookie(auth.CookieName)
	if err!=nil || !strings.HasPrefix(cookie.Value,"dt.") { return false }
	verified,ok:=s.opts.DingTalk.VerifyWebCookie(cookie.Value)
	return ok && verified==user
}

func (s *Server) miniappWorkspaceStart(r *http.Request) string {
	for _,item:=range s.shellNav(r) {
		if item.ID=="analytics-overview" { return item.Path }
	}
	// No overview permission: do not issue an unauthorized analytics request.
	return miniappMorePath
}

// Public, presentation-only recovery screen. It contains no account or business
// information; its sole bridge command asks the native page for a new login.
// The native client still verifies the enterprise and performs the normal RBAC flow.
func (s *Server) handleDingTalkMiniAppReauth(w http.ResponseWriter,r *http.Request) {
	w.Header().Set("Cache-Control","no-store")
	w.Header().Set("Referrer-Policy","no-referrer")
	w.Header().Set("X-Content-Type-Options","nosniff")
	w.Header().Set("Content-Type","text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy","default-src 'none'; script-src 'unsafe-inline' https://appx; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'")
	_,_=w.Write([]byte(miniappReauthHTML))
}

const miniappReauthHTML = `<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>重新验证身份 · 运管平台</title>
<style>body{margin:0;background:#f3f6fa;color:#172538;font:14px -apple-system,BlinkMacSystemFont,"PingFang SC",sans-serif}main{min-height:85vh;display:grid;place-items:center;padding:24px;box-sizing:border-box}section{max-width:380px;width:100%;box-sizing:border-box;background:#fff;border:1px solid #e2e8f0;border-radius:16px;padding:28px;text-align:center}h1{font-size:22px;margin:12px 0}p{color:#68788c;line-height:1.7}button{background:#126f68;color:#fff;border:0;border-radius:10px;padding:12px 20px;width:100%;font:inherit}</style></head>
<body><main><section><h1>需要重新验证身份</h1><p id="status">会话已过期或权限已变化，正在请求钉钉重新验证。</p><button id="retry">重新免登</button><p>若按钮没有响应，请关闭小程序后重新进入。</p></section></main>
<script>
(function(){
var sent=false;
function retry(manual){
  try {
    if(window.dd&&typeof window.dd.postMessage==='function'){
      window.dd.postMessage({type:'ops-reauth-v1',manual:manual===true});
      sent=true;
      document.getElementById('status').textContent='正在恢复网页会话，请稍候。';
      return;
    }
  }catch(_){}
  document.getElementById('status').textContent='请关闭小程序后重新进入，系统会自动检查身份。';
}
document.getElementById('retry').onclick=function(){retry(true)};
var script=document.createElement('script');
script.src='https://appx/web-view.min.js';
script.onload=function(){if(!sent)retry(false)};
script.onerror=function(){document.getElementById('status').textContent='请关闭小程序后重新进入，系统会自动检查身份。'};
document.head.appendChild(script);
})();
</script></body></html>`
