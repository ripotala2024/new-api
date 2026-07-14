package datasource

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

// proxyMountPrefix 是反代路由的完整外部前缀。路径形如 /f/datasource/proxy/{id}/{path...}。
const proxyMountPrefix = "/f/datasource/proxy/"

// linkedProxyHandler 为「http 协议 + host 为 IP」的关联站点提供服务端反向代理，
// 解决 https 页面内嵌 http iframe 的混合内容拦截。仅反代表内登记站点（SSRF 白名单）。
type linkedProxyHandler struct {
	store  *datasourcestore.Store
	logger *slog.Logger
}

func newLinkedProxyHandler(store *datasourcestore.Store, logger *slog.Logger) *linkedProxyHandler {
	if logger == nil {
		logger = slog.Default()
	}
	return &linkedProxyHandler{store: store, logger: logger}
}

// isProxyableIPHTTP 判定 URL 是否应走服务端反代：scheme==http 且主机名是 IP。
// https 站点或 http+域名站点返回 false（保持直接 iframe）。
func isProxyableIPHTTP(u *url.URL) bool {
	if u == nil || strings.ToLower(u.Scheme) != "http" {
		return false
	}
	return net.ParseIP(u.Hostname()) != nil
}

// Serve 处理 GET/POST/... /f/datasource/proxy/{id}/{path...}。
func (h *linkedProxyHandler) Serve(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad site id", http.StatusBadRequest)
		return
	}
	site, found, err := h.store.GetLinked(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !found {
		http.Error(w, "site not found", http.StatusNotFound)
		return
	}
	target, err := url.Parse(site.URL)
	if err != nil {
		http.Error(w, "bad site url", http.StatusBadRequest)
		return
	}
	// 纵深防御：非 http+IP 站点不该走代理，拒绝（前端判定不可信）。
	if !isProxyableIPHTTP(target) {
		http.Error(w, "site is not proxyable (only http + IP sites)", http.StatusBadRequest)
		return
	}

	pubPrefix := proxyMountPrefix + strconv.FormatInt(id, 10) + "/"
	tail := r.PathValue("path") // ServeMux 已解码的 {path...} 尾段

	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(&url.URL{Scheme: target.Scheme, Host: target.Host})
			pr.Out.URL.Path = singleJoiningSlash(target.Path, tail)
			pr.Out.URL.RawQuery = pr.In.URL.RawQuery
			pr.Out.Host = target.Host
			stripOpsSessionCookie(pr.Out)
			pr.Out.Header.Del("Accept-Encoding") // 便于 HTML <base> 注入
		},
		ModifyResponse: func(resp *http.Response) error {
			resp.Header.Del("X-Frame-Options")
			relaxFrameAncestors(resp.Header)
			rewriteLocation(resp, target, pubPrefix)
			rewriteHTML(resp, pubPrefix)
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, e error) {
			h.logger.Warn("linked proxy: upstream error", "site_id", id, "url", site.URL, "err", e)
			http.Error(w, "upstream unavailable", http.StatusBadGateway)
		},
	}
	rp.ServeHTTP(w, r)
}

// singleJoiningSlash 拼接 base path 与尾段，避免双斜杠/缺斜杠。
func singleJoiningSlash(base, tail string) string {
	base = strings.TrimRight(base, "/")
	tail = strings.TrimLeft(tail, "/")
	if base == "" {
		return "/" + tail
	}
	if tail == "" {
		return base + "/"
	}
	return base + "/" + tail
}

// stripOpsSessionCookie 从出站请求移除 ops-site 会话 cookie，避免泄露给被代理站点。
func stripOpsSessionCookie(out *http.Request) {
	cookies := out.Cookies()
	if len(cookies) == 0 {
		return
	}
	out.Header.Del("Cookie")
	for _, c := range cookies {
		if c.Name == auth.CookieName {
			continue
		}
		out.AddCookie(c)
	}
}

// relaxFrameAncestors 移除 CSP 里的 frame-ancestors 指令（否则上游仍可能拒绝被内嵌），其余指令保留。
func relaxFrameAncestors(hdr http.Header) {
	for _, key := range []string{"Content-Security-Policy", "Content-Security-Policy-Report-Only"} {
		vals := hdr.Values(key)
		if len(vals) == 0 {
			continue
		}
		hdr.Del(key)
		for _, v := range vals {
			cleaned := dropFrameAncestors(v)
			if strings.TrimSpace(cleaned) != "" {
				hdr.Add(key, cleaned)
			}
		}
	}
}

// dropFrameAncestors 移除单条 CSP 值里的 frame-ancestors 指令。
func dropFrameAncestors(csp string) string {
	parts := strings.Split(csp, ";")
	kept := parts[:0]
	for _, p := range parts {
		if strings.HasPrefix(strings.TrimSpace(strings.ToLower(p)), "frame-ancestors") {
			continue
		}
		kept = append(kept, p)
	}
	return strings.Join(kept, ";")
}

// rewriteLocation 把 3xx 里指向上游 host 的绝对 Location 改写为 ops-site 代理前缀，使重定向留在代理内。
func rewriteLocation(resp *http.Response, target *url.URL, pubPrefix string) {
	loc := resp.Header.Get("Location")
	if loc == "" {
		return
	}
	lu, err := url.Parse(loc)
	if err != nil {
		return
	}
	if lu.IsAbs() && lu.Host == target.Host {
		p := strings.TrimPrefix(lu.Path, strings.TrimRight(target.Path, "/"))
		newLoc := strings.TrimRight(pubPrefix, "/") + "/" + strings.TrimLeft(p, "/")
		if lu.RawQuery != "" {
			newLoc += "?" + lu.RawQuery
		}
		resp.Header.Set("Location", newLoc)
	}
}

// injectBaseHref 对 text/html 响应在 <head> 后注入 <base href="{pubPrefix}">，让相对资源经代理寻址。
// htmlAttrAbsPathRe 匹配 HTML 属性里以单个 / 开头的绝对路径（排除 //，那是协议相对 URL）。
// 覆盖 src=/href=/action= 三类；引号支持单双引号。
var htmlAttrAbsPathRe = regexp.MustCompile(`(?i)(\b(?:src|href|action)\s*=\s*)(["'])/(?:([^/"'])|$)`)

// rewriteHTML 处理 text/html 响应：
//  1. 头部注入运行时脚本，patch fetch/XHR，把绝对路径请求 (/xxx) 前缀到代理路径；
//  2. 重写 HTML 属性里的静态资源绝对路径 (src/href/action="/xxx") 到代理前缀。
//
// 目的：让用绝对路径的 SPA（如 NewAPI）在 iframe 内经代理正确加载首屏资源与运行时 API。
func rewriteHTML(resp *http.Response, pubPrefix string) {
	ct := resp.Header.Get("Content-Type")
	if !strings.Contains(strings.ToLower(ct), "text/html") {
		return
	}
	raw, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		resp.Body = io.NopCloser(bytes.NewReader(nil))
		resp.ContentLength = 0
		resp.Header.Del("Content-Length")
		return
	}
	body := string(raw)

	// 1) 重写属性绝对路径：src="/x" → src="{pubPrefix}x"（pubPrefix 以 / 结尾）。
	//    正则捕获 /后首字符，避免吃掉它；// 开头不匹配（协议相对，保留）。
	prefix := strings.TrimRight(pubPrefix, "/") + "/"
	body = htmlAttrAbsPathRe.ReplaceAllStringFunc(body, func(m string) string {
		sub := htmlAttrAbsPathRe.FindStringSubmatch(m)
		// sub[1]=属性名+=  sub[2]=引号  sub[3]=/后首字符(可能空)
		return sub[1] + sub[2] + prefix + sub[3]
	})

	// 2) 注入运行时 patch 脚本到 <head> 最前（早于 defer 脚本执行）。
	inject := runtimePatchScript(prefix)
	lower := strings.ToLower(body)
	switch {
	case strings.Contains(lower, "<head>"):
		i := strings.Index(lower, "<head>")
		body = body[:i+len("<head>")] + inject + body[i+len("<head>"):]
	case strings.Contains(lower, "<head "):
		i := strings.Index(lower, "<head ")
		if j := strings.Index(body[i:], ">"); j >= 0 {
			body = body[:i+j+1] + inject + body[i+j+1:]
		} else {
			body = inject + body
		}
	default:
		body = inject + body
	}

	nb := []byte(body)
	resp.Body = io.NopCloser(bytes.NewReader(nb))
	resp.ContentLength = int64(len(nb))
	resp.Header.Set("Content-Length", strconv.Itoa(len(nb)))
}

// runtimePatchScript 生成注入脚本（插入 <head> 最前）：
// 1. 设置 __webpack_public_path__ 让 rspack/webpack 动态 chunk 从代理前缀加载；
// 2. patch fetch/XHR 让 SPA 运行时 API 请求走代理前缀。
func runtimePatchScript(prefix string) string {
	// prefix 注入 JS 字符串，做 JSON 转义防注入（prefix 由 id 拼成，本就安全，仍稳妥处理）。
	p, _ := json.Marshal(prefix)
	return `<script>(function(){var P=` + string(p) + `;` +
		// 1. 让 bundler 动态 chunk 从代理前缀加载（rspack/webpack 兼容）
		`__webpack_public_path__=P;` +
		// 2. patch fetch/XHR，让 SPA 的绝对路径 API 请求走代理前缀
		`function fix(u){try{if(typeof u!=="string")return u;` +
		`if(u.charAt(0)==="/"&&u.charAt(1)!=="/"){` +
		`if(u.indexOf(P)===0)return u;return P+u.slice(1);}return u;}catch(e){return u;}}` +
		`var of=window.fetch;if(of){window.fetch=function(input,init){` +
		`if(typeof input==="string"){input=fix(input);}` +
		`return of.call(this,input,init);};}` +
		`var ox=window.XMLHttpRequest&&window.XMLHttpRequest.prototype.open;` +
		`if(ox){window.XMLHttpRequest.prototype.open=function(m,u){` +
		`arguments[1]=fix(u);return ox.apply(this,arguments);};}` +
		// 3. 在元素属性层兜底：bundler 用写死的 publicPath("/") 拼 chunk 路径并 createElement
		//    注入 <script>；组件也可能 new Image()/设 img.src 加载 /logo.png 等绝对路径资源。
		//    fetch/XHR patch 拦不到这些，故在原型 src/href setter 上统一改写。
		`function patchProto(proto,attr){try{var d=Object.getOwnPropertyDescriptor(proto,attr);` +
		`if(d&&d.set&&d.get){Object.defineProperty(proto,attr,{configurable:true,enumerable:d.enumerable,` +
		`get:function(){return d.get.call(this);},` +
		`set:function(v){d.set.call(this,fix(v));}});}}catch(e){}}` +
		`if(window.HTMLScriptElement)patchProto(HTMLScriptElement.prototype,"src");` +
		`if(window.HTMLImageElement)patchProto(HTMLImageElement.prototype,"src");` +
		`if(window.HTMLLinkElement)patchProto(HTMLLinkElement.prototype,"href");` +
		`})();</script>`
}
