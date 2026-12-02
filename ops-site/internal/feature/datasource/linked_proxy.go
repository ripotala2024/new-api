package datasource

import (
	"bytes"
	"encoding/json"
	"html"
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

// proxyMountPrefix 是关联站点反代路由的完整外部前缀。路径形如 /f/datasource/proxy/{id}/{path...}。
const proxyMountPrefix = "/f/datasource/proxy/"

// monitorProxyMountPrefix 是监控站点反代路由的前缀。与 linked 分开挂载而非共用一条路由：
// 两张表的 id 空间各自独立（linked 的 1 与 monitor 的 1 是完全不同的站），
// 共用前缀会让 id 撞车时串站。
const monitorProxyMountPrefix = "/f/datasource/monitor-proxy/"

// linkedAuthStatusPath 和 linkedAuthClearPath 位于代理前缀下，令浏览器只回传对应站点的命名空间 Cookie。
// 这些端点由 ops-site 处理，不会转发到上游。
const linkedAuthStatusPath = "/__ops/auth-status"
const linkedAuthClearPath = "/__ops/auth-clear"

// proxySource 描述一类可反代的站点来源（关联站点表 / 监控站点表）。
//
// cookieTag 进入 cookie 与 localStorage 的命名空间前缀：两表 id 独立，若不区分来源，
// linked#1 与 monitor#1 会共用 __p1_ 命名空间互相覆盖登录态。linked 的 tag 为空串，
// 保持既有 __p{id}_ 格式不变（存量浏览器里的 cookie 不失效）。
type proxySource struct {
	mountPrefix string
	cookieTag   string
	// allowTarget 判定哪些登记 URL 允许经该反代转发。
	// 关联站点允许全部 http/https（解决业务站 SameSite=Strict Cookie 在跨站 iframe 无法登录的问题）；
	// 监控站点仍只反代 http+IP（https 检测站直接 iframe）。
	allowTarget func(u *url.URL) bool
	// lookupURL 按 id 返回站点 URL；found=false 表示不存在（非错误）。
	lookupURL func(id int64) (url string, found bool, err error)
}

// linkedProxyHandler 为登记的关联站点（http/https）与内网 http+IP 监控站点提供服务端反向代理：
// 一方面解决 https 页面内嵌 http iframe 的混合内容拦截，另一方面让 SameSite=Strict 的 HTTPS
// 业务站（如 new-api 主站）变为同源 iframe，避免登录 Cookie 被跨站策略拒发。仅反代表内登记站点（SSRF 白名单）。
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

// linkedSource 是关联站点来源。cookieTag 为空串以保持既有 __p{id}_ 命名空间不变。
func (h *linkedProxyHandler) linkedSource() proxySource {
	return proxySource{
		mountPrefix: proxyMountPrefix,
		cookieTag:   "",
		allowTarget: isProxyableLinkedURL,
		lookupURL: func(id int64) (string, bool, error) {
			site, found, err := h.store.GetLinked(id)
			return site.URL, found, err
		},
	}
}

// monitorSource 是监控站点来源（移动端「监控」tab 内嵌的内部检测站多为 http + 内网 IP）。
func (h *linkedProxyHandler) monitorSource() proxySource {
	return proxySource{
		mountPrefix: monitorProxyMountPrefix,
		cookieTag:   "m",
		allowTarget: isProxyableIPHTTP,
		lookupURL: func(id int64) (string, bool, error) {
			site, found, err := h.store.GetMonitorSite(id)
			return site.URL, found, err
		},
	}
}

// isProxyableLinkedURL 判定关联站点 URL 是否允许走服务端反代：已登记的合法 http/https 地址即可。
func isProxyableLinkedURL(u *url.URL) bool {
	if u == nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return (scheme == "http" || scheme == "https") && u.Hostname() != ""
}

// isProxyableIPHTTP 判定 URL 是否应走服务端反代：scheme==http 且主机名是 IP。
// 用于监控站点：https 外站保持直接 iframe，仅 http+IP 走反代避免混合内容拦截。
func isProxyableIPHTTP(u *url.URL) bool {
	if u == nil || strings.ToLower(u.Scheme) != "http" {
		return false
	}
	return net.ParseIP(u.Hostname()) != nil
}

// clientIsHTTPS 判定浏览器到 ops-site 的入站连接是否为 HTTPS（用于决定改写后 Cookie 的 Secure 标志）。
func clientIsHTTPS(r *http.Request) bool {
	if r == nil {
		return false
	}
	if r.TLS != nil {
		return true
	}
	proto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0])
	return strings.EqualFold(proto, "https")
}

// Serve 处理 GET/POST/... /f/datasource/proxy/{id}/{path...}（关联站点）。
func (h *linkedProxyHandler) Serve(w http.ResponseWriter, r *http.Request) {
	h.serveWithSource(w, r, h.linkedSource())
}

// ServeMonitor 处理 /f/datasource/monitor-proxy/{id}/{path...}（监控站点）。
func (h *linkedProxyHandler) ServeMonitor(w http.ResponseWriter, r *http.Request) {
	h.serveWithSource(w, r, h.monitorSource())
}

type linkedAuthStatus struct {
	SiteID      int64 `json:"site_id"`
	Proxyable   bool  `json:"proxyable"`
	HasSession  bool  `json:"has_session"`
	CookieCount int   `json:"cookie_count"`
	Cleared     bool  `json:"cleared,omitempty"`
}

// AuthStatus 返回当前站点在 OPS Site 代理 Cookie 命名空间内是否已有会话 Cookie。
// 这里只报告是否保存过 Cookie，不读取或返回 Cookie 名称和值。
func (h *linkedProxyHandler) AuthStatus(w http.ResponseWriter, r *http.Request) {
	h.handleAuthState(w, r, false)
}

// AuthClear 删除当前站点在 OPS Site 代理 Cookie 命名空间内保存的会话 Cookie。
func (h *linkedProxyHandler) AuthClear(w http.ResponseWriter, r *http.Request) {
	h.handleAuthState(w, r, true)
}

func (h *linkedProxyHandler) handleAuthState(w http.ResponseWriter, r *http.Request, clear bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad site id", http.StatusBadRequest)
		return
	}
	siteURL, found, err := h.linkedSource().lookupURL(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !found {
		http.Error(w, "site not found", http.StatusNotFound)
		return
	}
	target, err := url.Parse(siteURL)
	if err != nil {
		http.Error(w, "bad site url", http.StatusBadRequest)
		return
	}
	src := h.linkedSource()
	status := linkedAuthStatus{SiteID: id, Proxyable: src.allowTarget(target)}
	if status.Proxyable {
		prefix := cookiePrefixFor("", id)
		cookies := r.Cookies()
		secure := clientIsHTTPS(r)
		for _, cookie := range cookies {
			if !strings.HasPrefix(cookie.Name, prefix) {
				continue
			}
			status.CookieCount++
			if clear {
				pubPrefix := proxyMountPrefix + strconv.FormatInt(id, 10) + "/"
				http.SetCookie(w, &http.Cookie{
					Name:     cookie.Name,
					Value:    "",
					Path:     pubPrefix,
					MaxAge:   -1,
					HttpOnly: true,
					Secure:   secure,
					SameSite: http.SameSiteLaxMode,
				})
			}
		}
		status.HasSession = status.CookieCount > 0
		if clear {
			status.Cleared = status.CookieCount > 0
			status.CookieCount = 0
			status.HasSession = false
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(status)
}

func (h *linkedProxyHandler) serveWithSource(w http.ResponseWriter, r *http.Request, src proxySource) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad site id", http.StatusBadRequest)
		return
	}
	h.serveProxy(w, r, src, id, r.PathValue("path"))
}

// refererSiteIDRe 从 Referer 路径提取关联站点 id：
// /f/datasource/proxy/{id}/、view?id={id} 或 ops-view?id={id}。
var refererSiteIDRe = regexp.MustCompile(`/f/datasource/(?:proxy/(\d+)(?:/|$)|(?:ops-)?view\?id=(\d+))`)

// refererMonitorSiteIDRe 同上，但匹配监控站点的反代前缀。两条正则分开而非合并出
// 一个可选分支：合并后无法区分命中的是哪张表，而两表 id 空间独立、取错表就串站。
var refererMonitorSiteIDRe = regexp.MustCompile(`/f/datasource/monitor-proxy/(\d+)(?:/|$)`)

// linkedSiteCookie 记录「最近经代理访问的站点 id」。SPA 客户端导航后地址栏是裸路径
// （不 patch history，见 runtimePatchScript 注释），后续裸 /_next/ 请求的 Referer
// 无法关联站点，此 cookie 是兜底关联手段。会话级、HttpOnly。
const linkedSiteCookie = "ops_linked_site"

// monitorCookieMarker 前缀标记 cookie 值属于监控站点表。裸数字（无前缀）仍是关联站点，
// 保证升级后存量浏览器里已有的 cookie 继续按原语义解析。
//
// FIXME(已知边界，非本次引入)：linkedSiteCookie 是「最近经代理访问的站点」单槽记录，
// 裸 /_next/ 请求靠它兜底关联。单槽意味着交错访问会错配：先逛 A 站（cookie=A）、
// 再逛 B 站（cookie=B），然后回到 iframe 里仍活着的 A 站页面继续点击 —— A 的 SPA
// 导航后发出的裸 /_next/ 会按 B 回源，chunk 拿到 404/HTML 导致 hydration 卡死。
// 分表没有改变这个缺陷的性质（单表时代同样会 A/B 互串），但把它从「串到另一个关联站」
// 扩大到「串到另一张表」，而两表 id 都从 1 自增、几乎必然重叠，命中率上升。
// 已实测可复现。根治要让 cookie 变成 per-site（名字含站点标识、Path 收敛到各自代理
// 前缀），但那样根路由 /_next/* 就收不到任何 cookie，需连带改造兜底策略——超出本次
// 改动范围，故记在此处而非当作已隔离。
const monitorCookieMarker = "m:"

// ServeRootNext 处理根路径 GET/HEAD /_next/{path...} 兜底。
// turbopack runtime 硬编码 "/_next/" 加载 chunk，代理页内产生的裸 /_next/ 请求会打到
// 站点根。优先从 Referer 解析出发起页所属的代理站点 id（含表归属）；SPA 客户端导航后
// Referer 变成裸路径无法关联，退回读 ops_linked_site cookie（serveProxy 种下）。
// 两者都无法关联时 404（不猜默认站点，避免串站）。
func (h *linkedProxyHandler) ServeRootNext(w http.ResponseWriter, r *http.Request) {
	raw, src := "", h.linkedSource()
	ref := r.Header.Get("Referer")
	switch {
	case refererMonitorSiteIDRe.MatchString(ref):
		raw = refererMonitorSiteIDRe.FindStringSubmatch(ref)[1]
		src = h.monitorSource()
	case refererSiteIDRe.MatchString(ref):
		m := refererSiteIDRe.FindStringSubmatch(ref)
		raw = m[1]
		if raw == "" {
			raw = m[2]
		}
	default:
		if c, err := r.Cookie(linkedSiteCookie); err == nil {
			raw = c.Value
			if strings.HasPrefix(raw, monitorCookieMarker) {
				raw = strings.TrimPrefix(raw, monitorCookieMarker)
				src = h.monitorSource()
			}
		}
	}
	if raw == "" {
		http.Error(w, "no proxy site referer", http.StatusNotFound)
		return
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		http.Error(w, "bad referer site id", http.StatusNotFound)
		return
	}
	h.serveProxy(w, r, src, id, "_next/"+r.PathValue("path"))
}

// serveProxy 校验站点并把请求（tail 为上游相对路径）反代到 src 表中 id 对应上游。
func (h *linkedProxyHandler) serveProxy(w http.ResponseWriter, r *http.Request, src proxySource, id int64, tail string) {
	siteURL, found, err := src.lookupURL(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !found {
		http.Error(w, "site not found", http.StatusNotFound)
		return
	}
	target, err := url.Parse(siteURL)
	if err != nil {
		http.Error(w, "bad site url", http.StatusBadRequest)
		return
	}
	// 纵深防御：校验登记地址协议与范围（前端判定不可信）。
	if !src.allowTarget(target) {
		http.Error(w, "site is not proxyable", http.StatusBadRequest)
		return
	}

	pubPrefix := src.mountPrefix + strconv.FormatInt(id, 10) + "/"

	// injectPrefix 供运行时注入脚本改写「裸绝对路径」请求（如 kiro 号池 axios 的
	// baseURL=/api/admin）。号池上游按 location 首段数字识别坑位（/{slot}/admin/），
	// 但它认不出 ops-site 三段式代理前缀，会发不带坑位号的裸 /api/admin，若用 pubPrefix
	// 前缀化会打到上游根（=0 号）。故坑位路径下把坑位号并入注入前缀，令裸请求回到本坑位。
	// 非坑位路径 slot=="" 时 injectPrefix==pubPrefix，行为不变。
	// 注意：HTML 静态属性、Location、Link 仍用 pubPrefix——它们是服务端产物、路径已含
	// 坑位号，再补会双重前缀。
	injectPrefix := pubPrefix
	if slot := slotFromTail(tail); slot != "" {
		injectPrefix = pubPrefix + slot + "/"
	}

	// baseHref 处理「上游 SPA 部署在子路径 + 相对资源引用」场景（如国产号池
	// http://IP:PORT/admin，Vite base:'./' 产物用 ./assets/x.js 且无 <base>）。
	// 浏览器地址栏是 {pubPrefix}（不含子路径段），相对资源会解析成 {pubPrefix}assets/x
	// 丢掉子路径段，反代拼上游根 /assets/x → 404。注入 <base href="{pubPrefix}{sub}/">
	// 把相对基准修正回子路径目录，令 ./assets/x → {pubPrefix}{sub}/assets/x → 上游
	// /{sub}/assets/x。是站点级常量（与 tail 无关，深层 HTML 页同基准）；根部署
	// （sub 为空）不注入，零回归。<base> 只影响相对 URL，与绝对路径改写正交。
	baseHref := ""
	if sub := strings.Trim(target.Path, "/"); sub != "" {
		baseHref = pubPrefix + sub + "/"
	}

	// 种「最近代理站点」cookie：SPA 客户端导航后 Referer 变裸路径，ServeRootNext
	// 靠它兜底关联站点。值带表归属标记（监控站点加 "m:" 前缀），否则两表 id 撞车时
	// 会按错的表查站。会话级、HttpOnly、SameSite=Lax（同站 iframe 内请求会携带）。
	cookieVal := strconv.FormatInt(id, 10)
	if src.cookieTag != "" {
		cookieVal = monitorCookieMarker + cookieVal
	}
	http.SetCookie(w, &http.Cookie{
		Name:     linkedSiteCookie,
		Value:    cookieVal,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})

	secureClient := clientIsHTTPS(r)
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(&url.URL{Scheme: target.Scheme, Host: target.Host})
			// 站点 URL 的 path（如 /dashboard）语义是「入口页」而非基路径：
			// 空尾段 → 入口页；非空尾段 → 拼上游根。SPA 的绝对路径（/0/admin/、
			// /assets/x.js）都是根相对的，若当基路径拼接会全部 404。
			if tail == "" {
				pr.Out.URL.Path = singleJoiningSlash(target.Path, "")
			} else {
				pr.Out.URL.Path = "/" + strings.TrimLeft(tail, "/")
			}
			pr.Out.URL.RawQuery = pr.In.URL.RawQuery
			pr.Out.Host = target.Host
			rewriteOutboundOriginReferer(pr.Out, target, pubPrefix)
			rewriteOutboundCookies(pr.Out, src.cookieTag, id)
			// 仅 HTML 文档请求删客户端 Accept-Encoding：删掉后 http.Transport 会自动补
			// "gzip" 并对响应透明解压，令 rewriteHTML 拿到明文以注入 <base> 与 patch 脚本。
			// 静态资源（JS/CSS/字体）透传客户端原值，压缩体原样回程由浏览器解压，省掉
			// ops-site 解压后再以明文回传的带宽。判据用请求 Accept——Rewrite 阶段还没有响应。
			if strings.Contains(strings.ToLower(pr.In.Header.Get("Accept")), "text/html") {
				pr.Out.Header.Del("Accept-Encoding")
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			resp.Header.Del("X-Frame-Options")
			relaxFrameAncestors(resp.Header)
			rewriteSetCookie(resp, src.cookieTag, id, pubPrefix, secureClient)
			rewriteLocation(resp, target, pubPrefix)
			rewriteLinkHeader(resp, pubPrefix)
			rewriteHTML(resp, pubPrefix, injectPrefix, cookiePrefixFor(src.cookieTag, id), target.Host, baseHref)
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, e error) {
			h.logger.Warn("linked proxy: upstream error", "site_id", id, "url", siteURL, "err", e)
			http.Error(w, "upstream unavailable", http.StatusBadGateway)
		},
	}
	rp.ServeHTTP(w, r)
}

// slotPathRe 匹配号池坑位面板路径：单个数字坑位号 + /admin 段（/admin 结尾或后接 /...）。
// 例：3/admin/、0/admin、9/admin/overview。容忍前导斜杠。
var slotPathRe = regexp.MustCompile(`^/?(\d)/admin(?:/|$)`)

// slotFromTail 从反代尾段提取号池坑位号；非坑位路径返回空串。
// 号池上游（kiro）用 location 首段数字识别坑位，此函数与其语义对齐。
func slotFromTail(tail string) string {
	m := slotPathRe.FindStringSubmatch(tail)
	if m == nil {
		return ""
	}
	return m[1]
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

// cookiePrefixFor 生成某代理站点的 cookie 名前缀，形如 __p{tag}{id}_。被代理站点
// （尤其同栈业务站）常下发 Path=/、名为 ops_session 的会话 cookie，若原样透传会覆盖
// ops-site 外壳会话，导致点击任意链接被 Auth.Require 判失效而弹回登录页。故对入站
// Set-Cookie 统一加此前缀 + 限定 Path 到代理前缀做命名空间隔离；出站请求再还原真名
// 发上游，二者对称。
//
// tag 区分站点来源：关联站点为空串（保持既有 __p{id}_ 格式，存量 cookie 不失效），
// 监控站点为 "m"。两张表的 id 空间独立，不区分来源会让同号站点共用命名空间、
// 互相覆盖登录态。
func cookiePrefixFor(tag string, id int64) string {
	return "__p" + tag + strconv.FormatInt(id, 10) + "_"
}

// rewriteOutboundCookies 处理发往上游的 Cookie：
//  1. 丢弃 ops-site 外壳会话（auth.CookieName），避免泄露给被代理站点；
//  2. 把浏览器回传的、带本站点前缀的 cookie 还原成上游真名（与 rewriteSetCookie 对称）。
//
// 只还原本站点前缀的 cookie，其它站点前缀（__pN_）一律丢弃，防止跨站点串味。
func rewriteOutboundCookies(out *http.Request, tag string, id int64) {
	cookies := out.Cookies()
	if len(cookies) == 0 {
		return
	}
	prefix := cookiePrefixFor(tag, id)
	out.Header.Del("Cookie")
	for _, c := range cookies {
		switch {
		case c.Name == auth.CookieName:
			continue // 外壳会话不外泄
		case strings.HasPrefix(c.Name, prefix):
			out.AddCookie(&http.Cookie{Name: strings.TrimPrefix(c.Name, prefix), Value: c.Value})
		case strings.HasPrefix(c.Name, "__p"):
			continue // 他站点前缀，丢弃防串站
		default:
			out.AddCookie(c) // 无前缀的普通 cookie 原样透传
		}
	}
}

// rewriteOutboundOriginReferer 把指向 ops-site 的 Origin/Referer 还原成上游源，
// 防止上游 WAF/CSRF 校验因浏览器发出的 ops-site Origin（如 localhost:3002）拒绝登录或写请求。
func rewriteOutboundOriginReferer(out *http.Request, target *url.URL, pubPrefix string) {
	upstreamOrigin := target.Scheme + "://" + target.Host
	if out.Header.Get("Origin") != "" {
		out.Header.Set("Origin", upstreamOrigin)
	}
	ref := out.Header.Get("Referer")
	if ref == "" {
		return
	}
	if ru, err := url.Parse(ref); err == nil {
		path := "/"
		if strings.HasPrefix(ru.Path, pubPrefix) {
			path = "/" + strings.TrimLeft(strings.TrimPrefix(ru.Path, pubPrefix), "/")
		}
		rebuilt := upstreamOrigin + path
		if ru.RawQuery != "" {
			rebuilt += "?" + ru.RawQuery
		}
		out.Header.Set("Referer", rebuilt)
	}
}

// rewriteSetCookie 重写上游下发的 Set-Cookie，做命名空间隔离与同源适配：
//   - 名字加本站点前缀（__pN_），杜绝与外壳 ops_session 或他站点同名 cookie 互相覆盖；
//   - Path 收敛到代理前缀，令浏览器只在访问本代理站点时回传，配合 rewriteOutboundCookies 还原；
//   - Domain 一律清除（cookie 属于 ops-site 域）；
//   - SameSite 统一置 Lax（避免上游 SameSite=Strict / SameSite=None 在同源 iframe 或本地 HTTP 失效）；
//   - Secure 跟随客户端到 ops-site 的连接协议（HTTPS=true，本地 HTTP=false，防本地开发被拒收）。
func rewriteSetCookie(resp *http.Response, tag string, id int64, pubPrefix string, secure bool) {
	vals := resp.Header.Values("Set-Cookie")
	if len(vals) == 0 {
		return
	}
	prefix := cookiePrefixFor(tag, id)
	// 借 http.Response.Cookies() 解析，避免手写 Set-Cookie 语法解析。
	parsed := (&http.Response{Header: http.Header{"Set-Cookie": vals}}).Cookies()
	resp.Header.Del("Set-Cookie")
	for _, c := range parsed {
		nc := *c
		nc.Name = prefix + c.Name
		nc.Path = pubPrefix
		nc.Domain = ""
		nc.SameSite = http.SameSiteLaxMode
		nc.Secure = secure
		resp.Header.Add("Set-Cookie", nc.String())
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

// rewriteLocation 把 3xx 里的 Location 改写为 ops-site 代理前缀，使重定向留在代理内。
// 处理两种情况：1) 指向上游 host 的绝对 URL；2) 上游返回的相对路径重定向（如 Next.js 的 /zh-CN/login）。
func rewriteLocation(resp *http.Response, target *url.URL, pubPrefix string) {
	loc := resp.Header.Get("Location")
	if loc == "" {
		return
	}
	lu, err := url.Parse(loc)
	if err != nil {
		return
	}
	// 情况 1：绝对 URL 且指向上游 host。
	if lu.IsAbs() && lu.Host == target.Host {
		p := strings.TrimPrefix(lu.Path, strings.TrimRight(target.Path, "/"))
		newLoc := strings.TrimRight(pubPrefix, "/") + "/" + strings.TrimLeft(p, "/")
		if lu.RawQuery != "" {
			newLoc += "?" + lu.RawQuery
		}
		resp.Header.Set("Location", newLoc)
		return
	}
	// 情况 2：相对路径重定向（/path 或 path）→ 拼到代理前缀，留在代理内。
	if !lu.IsAbs() && lu.Host == "" {
		newLoc := strings.TrimRight(pubPrefix, "/") + "/" + strings.TrimLeft(lu.Path, "/")
		if lu.RawQuery != "" {
			newLoc += "?" + lu.RawQuery
		}
		resp.Header.Set("Location", newLoc)
	}
}

// linkHeaderAbsPathRe 匹配 Link 头里 <...> 尖括号包裹的、以单个 / 开头的绝对路径
// （排除 //，那是协议相对 URL）。Link: </_next/x.css>; rel=preload; as="style"。
var linkHeaderAbsPathRe = regexp.MustCompile(`<(/(?:[^/][^>]*)?)>`)

// rewriteLinkHeader 改写 Link 响应头里的绝对路径预加载资源到代理前缀。
// Next.js 通过响应头 Link: </_next/..>; rel=preload 让浏览器在解析 HTML body 之前
// 就预取资源。此路径不带代理前缀会脱代理 404（text/plain）→ 触发 MIME 拒绝，
// 且早于任何 HTML 改写与运行时 JS patch，故必须在响应头层改写。
func rewriteLinkHeader(resp *http.Response, pubPrefix string) {
	vals := resp.Header.Values("Link")
	if len(vals) == 0 {
		return
	}
	prefix := strings.TrimRight(pubPrefix, "/") + "/"
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		out = append(out, linkHeaderAbsPathRe.ReplaceAllStringFunc(v, func(m string) string {
			sub := linkHeaderAbsPathRe.FindStringSubmatch(m)
			// sub[1] = 尖括号内的绝对路径（含开头 /）。已带前缀则跳过，保证幂等；
			// /_next/ 保持裸路径（与 HTML 层豁免一致，由根路由按 Referer 兜底）。
			p := sub[1]
			if strings.HasPrefix(p, prefix) || strings.HasPrefix(p, "/_next/") {
				return m
			}
			return "<" + prefix + strings.TrimLeft(p, "/") + ">"
		}))
	}
	resp.Header.Del("Link")
	for _, v := range out {
		resp.Header.Add("Link", v)
	}
}

// injectBaseHref 对 text/html 响应在 <head> 后注入 <base href="{pubPrefix}">，让相对资源经代理寻址。
// htmlAttrAbsPathRe 匹配 HTML 属性里以单个 / 开头的绝对路径（排除 //，那是协议相对 URL）。
// 覆盖 src=/href=/action= 三类；引号支持单双引号。捕获完整路径便于按前缀豁免。
var htmlAttrAbsPathRe = regexp.MustCompile(`(?i)(\b(?:src|href|action)\s*=\s*)(["'])(/[^"']*)`)

// rewriteHTML 处理 text/html 响应：
//  1. 头部注入运行时脚本，patch fetch/XHR，把绝对路径请求 (/xxx) 前缀到代理路径；
//  2. 重写 HTML 属性里的静态资源绝对路径 (src/href/action="/xxx") 到代理前缀。
//
// 目的：让用绝对路径的 SPA（如 NewAPI）在 iframe 内经代理正确加载首屏资源与运行时 API。
// pubPrefix 用于 HTML 静态属性绝对路径改写（服务端产物，不含坑位号语义）；
// injectPrefix 用于运行时注入脚本改写裸绝对请求（坑位路径下含坑位号，见 serveProxy）。
// 非坑位场景二者相等。
// storageNS 是站点级 localStorage/sessionStorage key 前缀（__p{id}_，不含坑位号）：
// 多个 new-api 站走反代后是同一 ops-site origin，前端登录态存 localStorage（uid/user/
// status），同 origin 共享会导致切站互相覆盖。注入脚本据此给 Storage 读写加站点前缀隔离。
// upstreamHost 是被代理站点的上游 host（含端口）：供注入脚本 fix 改写站点前端硬编码的
// 上游绝对 URL（如 http://47.253.69.71:30817/v0/..），避免 https 外壳下混合内容拦截。
// baseHref 非空时（上游 SPA 部署在子路径）在 <head> 最前注入 <base href="baseHref">，
// 修正相对资源解析基准；为空（根部署）时不注入，保持既有行为。
func rewriteHTML(resp *http.Response, pubPrefix, injectPrefix, storageNS, upstreamHost, baseHref string) {
	ct := resp.Header.Get("Content-Type")
	if !strings.Contains(strings.ToLower(ct), "text/html") {
		return
	}
	// 带 Content-Encoding 的响应体是压缩字节，对其做正则改写会产出既非合法压缩流也非
	// 合法 HTML 的垃圾（浏览器白屏）。这类响应只在客户端 Accept 不含 text/html 却拿到
	// HTML 时出现（Accept-Encoding 被透传、Transport 未解压），原样放行由浏览器解压。
	if resp.Header.Get("Content-Encoding") != "" {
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
	//    豁免：// 协议相对 URL 不动；/_next/ 保持裸路径（turbopack runtime 硬编码
	//    "/_next/" 做 chunk 寻址与 DOM link 匹配，改写会令 hydration 卡死；裸路径
	//    由根路由 /_next/* 按 Referer 兜底回源）。
	prefix := strings.TrimRight(pubPrefix, "/") + "/"
	body = htmlAttrAbsPathRe.ReplaceAllStringFunc(body, func(m string) string {
		sub := htmlAttrAbsPathRe.FindStringSubmatch(m)
		// sub[1]=属性名+=  sub[2]=引号  sub[3]=完整绝对路径(以/开头)
		p := sub[3]
		if strings.HasPrefix(p, "//") || strings.HasPrefix(p, "/_next/") || strings.HasPrefix(p, prefix) {
			return m
		}
		return sub[1] + sub[2] + prefix + strings.TrimPrefix(p, "/")
	})

	// 注意：不改写 Next.js flight payload（self.__next_f.push 里转义的 \"/_next/..）。
	// 那是 React RSC 的序列化 hydration 数据，篡改其中 URL 会导致客户端 hydration
	// 不一致、渲染中断（现象：客户端组件不渲染）。preload 资源已由 rewriteLinkHeader
	// 在响应头层解决，运行时动态请求由注入脚本的 fetch/XHR/setAttribute patch 兜底。

	// 2) 注入运行时 patch 脚本到 <head> 最前（早于 defer 脚本执行）。
	//    注入前缀用 injectPrefix（坑位路径含坑位号），使号池裸 /api/admin 打到本坑位。
	//    baseHref 非空时把 <base> 置于脚本之前、head 最前，令后续相对资源以子路径为基准解析。
	injPrefix := strings.TrimRight(injectPrefix, "/") + "/"
	inject := runtimePatchScript(injPrefix, storageNS, upstreamHost)
	if baseHref != "" {
		inject = `<base href="` + html.EscapeString(baseHref) + `">` + inject
	}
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
func runtimePatchScript(prefix, storageNS, upstreamHost string) string {
	// prefix 注入 JS 字符串，做 JSON 转义防注入（prefix 由 id 拼成，本就安全，仍稳妥处理）。
	p, _ := json.Marshal(prefix)
	ns, _ := json.Marshal(storageNS)
	// upstreamHost 为被代理站点的上游 host（含端口，如 47.253.69.71:30817）。
	// 部分站点前端把上游地址硬编码成完整绝对 URL 发请求（如 CLI Proxy 管理页的
	// http://47.253.69.71:30817/v0/management/config），这类 URL 既非根相对、也不指向
	// 本页 origin，逃出 fix 前三形态；https 外壳下会被浏览器混合内容拦截。注入上游 host
	// 后 fix 增加第四形态改写它们回代理前缀。空串时该分支不生效（行为不变）。
	uh, _ := json.Marshal(upstreamHost)
	return `<script>(function(){var P=` + string(p) + `;var NS=` + string(ns) + `;var UH=` + string(uh) + `;` +
		// 1. 让 bundler 动态 chunk 从代理前缀加载（rspack/webpack 兼容）
		`__webpack_public_path__=P;` +
		// 2. patch fetch/XHR，让 SPA 的绝对路径请求走代理前缀。
		//    fix 处理两种形态：
		//    a) "/xxx" 根相对路径（非 //）→ 前缀化；
		//    b) "http(s)://<本页origin>/xxx" 指向本站的完整 URL（turbopack 常用
		//       new URL('/_next/..',location.href).href 拼出）→ 剥 origin 后前缀化。
		//    豁免 /_next/：turbopack runtime 硬编码该前缀做 chunk 寻址与 DOM link
		//    匹配（querySelectorAll link[href="/_next/.."]），改写会令其找不到已
		//    加载资源、重复加载并卡死 hydration。裸 /_next/ 由服务端根路由按
		//    Referer 兜底回源，无需客户端改写。
		`var O=location.origin;var H=location.host;` +
		`function pfx(path){if(path.charAt(0)!=="/"||path.charAt(1)==="/")return null;` +
		`if(path.indexOf("/_next/")===0)return null;` +
		`if(path.indexOf(P)===0)return path;return P+path.slice(1);}` +
		// fix 的四种命中形态（上游 host 优先判定，否则协议相对上游 //UH/ 会被形态3的
		// pfx 当作 // 开头拒绝、返回原值，逃过改写）：
		//  1. http(s)://上游host/xxx 或 //上游host/xxx —— 站点前端硬编码上游绝对地址
		//     （如 CLI Proxy 管理页 http://47.253.69.71:30817/v0/..）。剥 scheme+host 后
		//     统一返回根相对路径：pfx 命中则前缀化；pfx 拒绝（/_next/）则返回裸根相对路径
		//     （由服务端根路由按 Referer/cookie 兜底），绝不保留完整上游 URL 否则 https 外壳
		//     下混合内容拦截。
		//  2. //本页host/xxx 协议相对（号池用 "//"+location.host+"/0/admin/" 拼管理面板）。
		//  3. /xxx 根相对。
		//  4. http(s)://本页origin/xxx 完整 URL（turbopack new URL('/_next/..',href).href）。
		// 指向其它 host 的 //cdn.example.com 保持原样。
		`function fix(u){try{if(typeof u!=="string")return u;` +
		`if(UH){var ui=u.indexOf("//"+UH+"/");` +
		`if(ui===0||(ui>0&&(u.slice(0,ui)==="http:"||u.slice(0,ui)==="https:"))){` +
		`var rest3=u.slice(ui+2+UH.length);var r3=pfx(rest3);return r3===null?rest3:r3;}}` +
		`if(u.indexOf("//"+H+"/")===0){var rest0=u.slice(2+H.length);var r0=pfx(rest0);` +
		`return r0===null?u:"//"+H+r0;}` +
		`if(u.charAt(0)==="/"){var r=pfx(u);return r===null?u:r;}` +
		`if(u.indexOf(O+"/")===0){var rest=u.slice(O.length);var r2=pfx(rest);` +
		`return r2===null?u:O+r2;}` +
		`return u;}catch(e){return u;}}` +
		// fetch 入参三种形态都要覆盖：string / URL / Request（Next 16 Router 的
		// RSC prefetch 传 Request 对象，只 patch string 会漏掉页面导航请求）。
		`var of=window.fetch;if(of){window.fetch=function(input,init){` +
		`try{if(typeof input==="string"){input=fix(input);}` +
		`else if(input instanceof URL){input=new URL(fix(input.href));}` +
		`else if(typeof Request!=="undefined"&&input instanceof Request){` +
		`var fu=fix(input.url);if(fu!==input.url){input=new Request(fu,input);}}}catch(e){}` +
		`return of.call(this,input,init);};}` +
		`var ox=window.XMLHttpRequest&&window.XMLHttpRequest.prototype.open;` +
		`if(ox){window.XMLHttpRequest.prototype.open=function(m,u){` +
		`arguments[1]=fix(u);return ox.apply(this,arguments);};}` +
		// 注意：不 patch history.pushState/replaceState。SPA 路由器（国际主站 TanStack
		// Router 等）导航后会读回 location 做路由匹配，前缀化的地址
		// （/f/datasource/proxy/{id}/console）不在其路由表内 → 匹配失败、点击无响应。
		// 导航后地址栏脱前缀导致的裸 /_next/ Referer 关联失败，由服务端 cookie
		// （ops_linked_site，serveProxy 种下）兜底，见 ServeRootNext。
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
		`if(window.HTMLIFrameElement)patchProto(HTMLIFrameElement.prototype,"src");` +
		// 4. patch setAttribute：Next.js/turbopack 动态插 <link>/<script> 时用
		//    el.setAttribute("href","/_next/..") 而非 .href=，绕过上面的原型 setter。
		//    仅对 src/href/action 三个属性做前缀改写，其余原样透传。
		`var osa=Element.prototype.setAttribute;` +
		`if(osa){Element.prototype.setAttribute=function(name,value){` +
		`try{if(typeof name==="string"){var n=name.toLowerCase();` +
		`if(n==="src"||n==="href"||n==="action"){arguments[1]=fix(value);}}}catch(e){}` +
		`return osa.apply(this,arguments);};}` +
		// 5. MutationObserver 兜底：innerHTML/insertAdjacentHTML 直接注入的
		//    <iframe>/<script>/<img>/<a>（号池用模板字符串拼 iframe src="//host/1/admin/"
		//    再 innerHTML 插入）不经过 setter/setAttribute，这里在节点入 DOM 后立即
		//    改写其 src/href；iframe 改 src 会中断错误加载并重新指向代理路径。
		`function fixEl(el){try{if(!el.getAttribute)return;` +
		`var a=el.hasAttribute("src")?"src":(el.hasAttribute("href")?"href":null);` +
		`if(!a)return;var v=el.getAttribute(a);var fv=fix(v);` +
		`if(fv!==v){el.setAttribute(a,fv);}}catch(e){}}` +
		`try{new MutationObserver(function(ms){ms.forEach(function(m){` +
		`m.addedNodes.forEach(function(nd){if(nd.nodeType!==1)return;fixEl(nd);` +
		`if(nd.querySelectorAll){nd.querySelectorAll("[src],[href]").forEach(fixEl);}});` +
		`});}).observe(document.documentElement,{childList:true,subtree:true});}catch(e){}` +
		// 6. Storage 命名空间隔离：多个 new-api 站走反代后同属 ops-site origin，前端把
		//    登录态存 localStorage（uid/user/status），同 origin 共享会导致切站互相覆盖、
		//    记住的账号错乱。给 Storage 原型的 get/set/removeItem 读写透明加站点前缀 NS，
		//    并让 key(n)/length/clear 只在本站点命名空间内可见，业务站前端零改动。
		//    NS 为空串时不隔离（行为不变）。new-api 前端全部走 localStorage.xxx() 原型方法，
		//    无解构/无 Storage.prototype 依赖，故原型级 patch 可全覆盖两种调用形态。
		`if(NS){try{var SP=Storage.prototype;` +
		// 本命名空间内的物理 key 列表：遍历原始 store，过滤出带 NS 前缀者，去前缀返回。
		`function nsKeys(s){var out=[];for(var i=0;i<ogl.call(s);i++){` +
		`var k=ogk.call(s,i);if(k&&k.indexOf(NS)===0){out.push(k.slice(NS.length));}}return out;}` +
		`var ogi=SP.getItem,osi=SP.setItem,ori=SP.removeItem,ogk=SP.key,ocl=SP.clear;` +
		`var ogl=Object.getOwnPropertyDescriptor(SP,"length").get;` +
		`SP.getItem=function(k){return ogi.call(this,NS+k);};` +
		`SP.setItem=function(k,v){return osi.call(this,NS+k,v);};` +
		`SP.removeItem=function(k){return ori.call(this,NS+k);};` +
		`SP.key=function(n){var ks=nsKeys(this);return n>=0&&n<ks.length?ks[n]:null;};` +
		// clear 只清本命名空间，不误删同 origin 下别站点 key。
		`SP.clear=function(){var self=this;nsKeys(self).forEach(function(k){ori.call(self,NS+k);});};` +
		`Object.defineProperty(SP,"length",{configurable:true,get:function(){return nsKeys(this).length;}});` +
		`}catch(e){}}` +
		`})();</script>`
}
