package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
)

type analyticsEmbedTicket struct {
	Frame  string `json:"frame"`
	Ticket string `json:"ticket"`
}

// analyticsTicketError 表示分析站换票接口返回的已知业务错误码，供输出清晰排障页。
type analyticsTicketError struct {
	Status int
	Code   string
	Detail string
}

func (e *analyticsTicketError) Error() string {
	if e.Code != "" {
		return e.Code
	}
	if e.Detail != "" {
		return e.Detail
	}
	return fmt.Sprintf("http %d", e.Status)
}

var defaultAnalyticsTicketClient = &http.Client{
	Transport: &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
		TLSHandshakeTimeout:   3 * time.Second,
		ResponseHeaderTimeout: 6 * time.Second,
		MaxIdleConnsPerHost:   2,
		MaxConnsPerHost:       4,
		IdleConnTimeout:       30 * time.Second,
	},
	Timeout: 10 * time.Second,
	// 严禁跟随重定向，避免带管理员 SK 的换票请求被重定向至非信任目标。
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (s *Server) analyticsHTTPClient() *http.Client {
	if s.analyticsClient != nil {
		return s.analyticsClient
	}
	return defaultAnalyticsTicketClient
}

// resolveEnvAnalyticsURL 读取全局环境变量配置的分析站 HTTPS 根地址（向后兼容未逐站配置时的兜底）。
func resolveEnvAnalyticsURL() (*url.URL, bool) {
	return station.NormalizeAnalyticsOrigin(os.Getenv("OPS_ANALYTICS_EMBED_URL"))
}

// resolveEnvAnalyticsFallback 在所有运营站点均未单独配置分析站地址时，结合 OPS_ANALYTICS_EMBED_URL 与默认站管理员凭据兜底。
func (s *Server) resolveEnvAnalyticsFallback() (*url.URL, station.Station, bool) {
	u, ok := resolveEnvAnalyticsURL()
	if !ok || s.opts.Deps.Stations == nil {
		return nil, station.Station{}, false
	}
	if def := s.opts.Deps.Stations.Default(); strings.TrimSpace(def.SK) != "" && def.UID > 0 {
		return u, def, true
	}
	for _, st := range s.opts.Deps.Stations.All() {
		if strings.TrimSpace(st.SK) != "" && st.UID > 0 {
			return u, st, true
		}
	}
	return nil, station.Station{}, false
}

// resolveAnalyticsTarget 按优先顺序解析嵌入分析站目标及复用管理员凭据的运营站点：
// 1. 显式传入 station 参数时，只取该运营站点配置的分析站地址与该站管理员 SK/UID（绝不跨站串用）；
// 2. 未传 station 时，优先取默认站，其次首个已配置分析站的运营站点，最后回退全局 OPS_ANALYTICS_EMBED_URL + 默认站凭据。
func (s *Server) resolveAnalyticsTarget(stationID string) (*url.URL, station.Station, int, string) {
	stationID = strings.TrimSpace(stationID)
	if stationID != "" {
		if s.opts.Deps.Stations == nil {
			return nil, station.Station{}, http.StatusServiceUnavailable, "analytics embedding not configured"
		}
		st, ok := s.opts.Deps.Stations.Get(stationID)
		if !ok {
			return nil, station.Station{}, http.StatusNotFound, "station not found"
		}
		if st.HasAnalytics() {
			if target, valid := station.NormalizeAnalyticsOrigin(st.AnalyticsURL); valid {
				return target, st, 0, ""
			}
		}
		return nil, station.Station{}, http.StatusServiceUnavailable, "analytics embedding not configured for station"
	}

	if s.opts.Deps.Stations != nil {
		if def := s.opts.Deps.Stations.Default(); def.HasAnalytics() {
			if target, valid := station.NormalizeAnalyticsOrigin(def.AnalyticsURL); valid {
				return target, def, 0, ""
			}
		}
		for _, st := range s.opts.Deps.Stations.All() {
			if st.HasAnalytics() {
				if target, valid := station.NormalizeAnalyticsOrigin(st.AnalyticsURL); valid {
					return target, st, 0, ""
				}
			}
		}
	}

	if target, st, ok := s.resolveEnvAnalyticsFallback(); ok {
		return target, st, 0, ""
	}
	return nil, station.Station{}, http.StatusServiceUnavailable, "analytics embedding not configured"
}

// normalizeEmbedParentOrigin 校验并规范化父站 origin（与分析站 v2 embedOrigin 规则对齐）：
// 允许标准 https:// origin，以及仅限本地回环（localhost / loopback IP）的 http:// origin。
func normalizeEmbedParentOrigin(raw string) (string, bool) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" || len(trimmed) > 512 || strings.ContainsAny(trimmed, " \t\r\n;,'\"*\\") {
		return "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil || u == nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" ||
		u.User != nil || u.Path != "" || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	ip := net.ParseIP(host)
	if u.Scheme == "http" && host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return "", false
	}
	if ip == nil {
		for _, c := range host {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '-') {
				return "", false
			}
		}
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", false
		}
		if !(u.Scheme == "https" && n == 443 || u.Scheme == "http" && n == 80) {
			host += ":" + strconv.Itoa(n)
		}
	}
	return u.Scheme + "://" + host, true
}

// resolveAnalyticsParentOrigin 解析用于分析站 frame-ancestors 绑定的精确父站 Origin：
// 1. 优先使用显式配置的 OPS_SITE_BASE_URL（HTTPS 或本地回环 HTTP）；
// 2. 请求走 TLS / X-Forwarded-Proto=https 时使用 https://；
// 3. 本地回环 HTTP 直连（localhost / 127.0.0.1 / ::1）保留 http://，其余公网域名默认 https://（兼容 WAF 终止 TLS）。
func resolveAnalyticsParentOrigin(r *http.Request) (string, bool) {
	if base := strings.TrimSpace(os.Getenv("OPS_SITE_BASE_URL")); base != "" {
		if origin, ok := normalizeEmbedParentOrigin(base); ok {
			return origin, true
		}
	}
	host := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0])
	if host == "" {
		host = strings.TrimSpace(r.Host)
	}
	if requestIsHTTPS(r) {
		return normalizeEmbedParentOrigin("https://" + host)
	}
	if origin, ok := normalizeEmbedParentOrigin("http://" + host); ok {
		return origin, true
	}
	return normalizeEmbedParentOrigin("https://" + host)
}

func requestIsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	proto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0])
	return strings.EqualFold(proto, "https")
}

func allowedEmbedNavigation(r *http.Request) bool {
	site := r.Header.Get("Sec-Fetch-Site")
	return site == "" || site == "same-origin" || site == "none"
}

func validAnalyticsTicket(v string) bool {
	if len(v) < 16 || len(v) > 4096 || strings.Count(v, ".") != 1 {
		return false
	}
	for _, c := range v {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

func requestAnalyticsTicket(ctx context.Context, client *http.Client, target, parent, page string, st station.Station, billWrite bool) (analyticsEmbedTicket, error) {
	var ticket analyticsEmbedTicket
	canonical, ok := station.NormalizeAnalyticsOrigin(target)
	if !ok || canonical.String() != target || strings.TrimSpace(st.SK) == "" || st.UID <= 0 {
		return ticket, &analyticsTicketError{Code: "LOCAL_CREDENTIAL_INVALID", Detail: "运营站点管理员 SK / UID 或分析站 HTTPS 地址无效"}
	}
	ticketRequest := map[string]any{"page": page, "parent_origin": parent}
	if page == "bills" && billWrite {
		ticketRequest["bill_write"] = true
	}
	raw, _ := json.Marshal(ticketRequest)
	credential := st.SK
	if strings.HasPrefix(st.SK, "nap_") {
		var err error
		credential, err = requestAnalyticsSourceGrant(ctx, client, st, raw)
		if err != nil {
			return ticket, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target+"/api/analytics/v1/embed/ticket", bytes.NewReader(raw))
	if err != nil {
		return ticket, &analyticsTicketError{Code: "REQUEST_BUILD_FAILED", Detail: "构造换票请求失败"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Analytics-Action", "1")
	req.Header.Set("Authorization", "Bearer "+credential)
	req.Header.Set("New-Api-User", strconv.Itoa(st.UID))

	// 复制 client 并强制禁用重定向，防止凭证被 3xx 泄露。
	safeClient := *client
	safeClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := safeClient.Do(req)
	if err != nil {
		return ticket, &analyticsTicketError{Code: "UPSTREAM_UNREACHABLE", Detail: "无法连接分析站换票接口"}
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 16385))
	if resp.StatusCode != http.StatusOK {
		var errResp struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &errResp)
		// A misconfigured upstream must not reflect a credential into the
		// operator's browser via an arbitrary error string.
		switch errResp.Error {
		case "EMBED_ADMIN_REQUIRED", "EMBED_ROOT_REQUIRED", "EMBED_SOURCE_AUTH_UNAVAILABLE",
			"EMBED_AUTH_UNAVAILABLE", "EMBED_AUTH_BUSY", "EMBED_SOURCE_GRANT_USED",
			"EMBED_PAT_GRANT_REQUIRED", "INVALID_EMBED_TICKET", "INVALID_EMBED_PARENT",
			"EMBED_MIRROR_REQUIRED", "EMBED_SECURE_MIRROR_REQUIRED", "ACTION_HEADER_REQUIRED":
		default:
			if strings.HasPrefix(st.SK, "nap_") {
				errResp.Error = "EMBED_SOURCE_GRANT_UNAVAILABLE"
			} else {
				// Old sites also receive a long-lived credential. Never
				// reflect their arbitrary error text to the browser.
				errResp.Error = "EMBED_TICKET_REJECTED"
			}
		}
		return ticket, &analyticsTicketError{
			Status: resp.StatusCode,
			Code:   strings.TrimSpace(errResp.Error),
		}
	}
	if readErr != nil || len(body) > 16384 || json.Unmarshal(body, &ticket) != nil ||
		!validAnalyticsTicket(ticket.Frame) || !validAnalyticsTicket(ticket.Ticket) ||
		strings.Contains(ticket.Frame, credential) || strings.Contains(ticket.Ticket, credential) ||
		strings.Contains(ticket.Frame, st.SK) || strings.Contains(ticket.Ticket, st.SK) {
		return analyticsEmbedTicket{}, &analyticsTicketError{Code: "INVALID_TICKET_RESPONSE", Detail: "分析站返回了无效票据格式"}
	}
	return ticket, nil
}

func embedRequestHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'self'; base-uri 'none'")
}

var analyticsErrorPage = template.Must(template.New("analytics-embed-error").Parse(`<!doctype html>
<html lang="zh-CN">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>分析站嵌入失败</title>
<style>
body{margin:0;padding:24px;font:14px/1.65 -apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif;background:#f8fafc;color:#1e293b}
main{max-width:640px;margin:28px auto;padding:24px;background:#fff;border:1px solid #e2e8f0;border-radius:14px;box-shadow:0 1px 2px rgba(15,23,42,.04)}
h2{margin:0 0 8px;font-size:16px;color:#0f172a}
p{margin:8px 0;color:#475569}
.code{display:inline-block;margin:6px 0 12px;padding:2px 8px;border-radius:6px;background:#fef2f2;border:1px solid #fecaca;color:#b91c1c;font:12px/1.5 ui-monospace,SFMono-Regular,Menlo,monospace}
.meta{margin-top:14px;padding:12px 14px;border-radius:10px;background:#f8fafc;border:1px solid #e2e8f0;font-size:12px;color:#64748b}
.meta div{margin:3px 0}
code{font-family:ui-monospace,SFMono-Regular,Menlo,monospace;background:#f1f5f9;padding:1px 5px;border-radius:4px;color:#0f172a}
</style>
<main>
<h2>{{.Title}}</h2>
{{if .Code}}<div class="code">{{.Code}}</div>{{end}}
<p>{{.Message}}</p>
{{if .Hint}}<p>{{.Hint}}</p>{{end}}
<div class="meta">
  {{if .Station}}<div>运营站点：<code>{{.Station}}</code></div>{{end}}
  {{if .Target}}<div>分析站地址：<code>{{.Target}}</code></div>{{end}}
  {{if .Parent}}<div>声明父站 Origin：<code>{{.Parent}}</code></div>{{end}}
  {{if .LocalHTTP}}<div>提示：当前运管站通过 HTTP 访问；本地回环地址（localhost / 127.0.0.1）需目标分析站同样放行回环 HTTP 父站 Origin，否则需经 HTTPS 访问运管站。</div>{{end}}
</div>
</main>
</html>`))

func writeAnalyticsEmbedError(w http.ResponseWriter, status int, title, code, msg, hint, stationName, target, parent string, localHTTP bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = analyticsErrorPage.Execute(w, map[string]any{
		"Title":     title,
		"Code":      code,
		"Message":   msg,
		"Hint":      hint,
		"Station":   stationName,
		"Target":    target,
		"Parent":    parent,
		"LocalHTTP": localHTTP,
	})
}

func explainAnalyticsTicketError(err error, page string) (title, code, msg, hint string) {
	title = "分析站嵌入换票失败"
	var te *analyticsTicketError
	if !errors.As(err, &te) {
		return title, "", "向分析站换取嵌入票据失败，请稍后重试。", ""
	}
	code = te.Code
	switch te.Code {
	case "EMBED_SECURE_MIRROR_REQUIRED":
		msg = "分析站拒绝签发嵌入会话：目标分析站当前未运行在安全 HTTPS 镜像模式。"
		hint = "请检查目标分析站的环境变量配置：确保运行模式为 mirror，且未开启 ANALYTICS_INSECURE_HTTP=true（即使前端由 nginx 终结 HTTPS，容器侧也需关闭 ANALYTICS_INSECURE_HTTP）。"
	case "EMBED_ADMIN_REQUIRED":
		msg = "分析站拒绝了该运营站点的管理员凭据核验。"
		hint = "请到「数据源设置 → 运营站点」核对该站点的管理员系统访问令牌（SK）和 UID，确认对应账号在源站为启用状态的管理员（role 10/100）且分析站指向同一源站库。"
	case "EMBED_SOURCE_GRANT_DENIED":
		msg = "New API 拒绝了站点 PAT 的嵌入授权。"
		hint = "核对 PAT 的 UID、有效期、账号状态及 log:read；账单写入另需 billing:write，错误概览另需 ops:read，错误治理和告警投递另需 ops:write。"
	case "EMBED_SOURCE_GRANT_UNAVAILABLE", "EMBED_PAT_GRANT_REQUIRED", "EMBED_SOURCE_GRANT_USED":
		msg = "New API 的短时嵌入授权不可用或已使用。"
		hint = "请确认主站、运管站、分析站均已完成配套升级，分析站绑定正确 PG 源库，然后重新签发。"
	case "EMBED_ROOT_REQUIRED":
		msg = "错误日志清理需要源站超级管理员（role=100）的管理 SK / UID。"
		hint = "请核对当前运营站点的管理员凭据。普通管理员仍可使用原有分析页面；清理入口不开放给普通角色。"
	case "INVALID_EMBED_TICKET":
		if page == "error-governance" || page == "error-overview" {
			msg = "目标分析站尚未支持错误归因或错误概览嵌入。"
			hint = "请同时升级分析站和运管站，然后重新签发会话。"
		} else if page == "bills" {
			msg = "分析站当前版本的 v2 嵌入协议暂未开放「账单中心（bills）」页面。"
			hint = "当前分析站 v2 嵌入仅支持 overview（经营总览）、rank（分类排行）与 logs（日志查询）；账单中心请直接从分析站独立访问或待分析站侧放开 bills 白名单。"
		} else {
			msg = "分析站判定嵌入换票参数不合法。"
			hint = "请确认分析站与运管站版本匹配后点击「重新签发」。"
		}
	case "INVALID_EMBED_PARENT":
		msg = "分析站拒绝了当前运管站的父站 Origin。"
		hint = "分析站要求合法的 HTTPS 父站 Origin（不含路径与非法字符）；请在 HTTPS 域名下访问运管站或配置 HTTPS 的 OPS_SITE_BASE_URL。"
	case "EMBED_SOURCE_AUTH_UNAVAILABLE", "EMBED_AUTH_UNAVAILABLE":
		msg = "分析站内部依赖（源库或 Redis 防重放缓存）暂不可用，无法签发嵌入会话。"
		hint = "请在目标分析站的「系统设置」中检查源库与 Redis 连接状态后重试。"
	case "EMBED_AUTH_BUSY":
		msg = "分析站换票请求过于频繁（限流触发）。"
		hint = "请稍等片刻后点击「重新签发」。"
	case "UPSTREAM_UNREACHABLE":
		msg = "运管站服务端无法连接到目标分析站。"
		hint = "请核对「数据源设置 → 运营站点」中填写的分析站 HTTPS 地址、网络连通性及 TLS 证书是否有效。"
	default:
		if te.Detail != "" {
			msg = te.Detail
		} else if te.Status > 0 {
			msg = fmt.Sprintf("分析站换票接口返回 HTTP %d。", te.Status)
		} else {
			msg = "向分析站换取嵌入票据失败。"
		}
		hint = "请核对该运营站点的管理员 SK / UID、分析站 HTTPS 地址以及分析站部署状态。"
	}
	return title, code, msg, hint
}

// This opaque, process-local fingerprint is a cache invalidation marker,
// never an authorization token. Keying the digest avoids exposing a verifier
// for the station credential. Restart/configuration changes invalidate it.
var analyticsFrameRevisionKey = func() [32]byte {
 var key [32]byte
 if _,err:=rand.Read(key[:]);err!=nil{panic("analytics frame revision entropy unavailable")}
 return key
}()
func analyticsFrameRevision(target,parent,user string,st station.Station,billWrite ...bool) string {
 raw,_:=json.Marshal([]any{target,parent,user,st.ID,st.UID,st.SK,st.BaseURL,len(billWrite)>0&&billWrite[0]})
 mac:=hmac.New(sha256.New,analyticsFrameRevisionKey[:])
 _,_=mac.Write(raw)
 return hex.EncodeToString(mac.Sum(nil))
}
func validAnalyticsBridge(raw string)bool{
 b,e:=hex.DecodeString(raw)
 return len(raw)==32&&e==nil&&len(b)==16
}

func (s *Server) analyticsEmbed(w http.ResponseWriter, r *http.Request) {
	embedRequestHeaders(w)
	if !allowedEmbedNavigation(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	page := r.URL.Query().Get("page")
	if page == "" {
		page = "overview"
	}
	if page != "overview" && page != "logs" && page != "rank" && page != "bills" && page != "error-governance" && page != "error-overview" {
		http.Error(w, "invalid analytics page", http.StatusBadRequest)
		return
	}
	// The destructive governance scope is never role-delegatable.
	// Overview is a separate non-destructive ticket, authorized by errmon read.
	if page == "error-governance" {
		_, full, ok := s.userPermMap(s.currentUser(r))
		if !ok || !full {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
	} else if page == "error-overview" {
		if !s.requestHasPerm(r, "errmon", "read") {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
	} else if !s.requestHasPerm(r, "analytics-"+page, "read") {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	// Both error scopes must be bound to an explicitly registered station;
	// do not silently fall back to a different station or global URL.
	if (page == "error-governance" || page == "error-overview") && strings.TrimSpace(r.URL.Query().Get("station")) == "" {
		http.Error(w, "error governance requires an explicit station", http.StatusBadRequest)
		return
	}
	parent, ok := resolveAnalyticsParentOrigin(r)
	if !ok {
		http.Error(w, "invalid ops HTTPS origin", http.StatusBadRequest)
		return
	}
	target, st, errCode, errMsg := s.resolveAnalyticsTarget(r.URL.Query().Get("station"))
	if errCode != 0 {
		http.Error(w, errMsg, errCode)
		return
	}

 // A local permission/configuration check on every activation; no upstream
 // request, no PG validation or Redis nonce allocation on this path.
 billWrite:=page=="bills"&&s.requestHasPerm(r,permAnalyticsBills,"write")
 revision:=analyticsFrameRevision(target.String(),parent,s.currentUser(r),st,billWrite)
 if r.URL.Query().Get("describe")=="1"{
  w.Header().Set("Content-Type","application/json")
  _=json.NewEncoder(w).Encode(map[string]string{"origin":target.String(),"revision":revision,"station_id":st.ID})
  return
 }
 bridge:=r.URL.Query().Get("bridge")
 if bridge!=""{
  if !validAnalyticsBridge(bridge){http.Error(w,"invalid analytics bridge",http.StatusBadRequest);return}
  if r.URL.Query().Get("revision")!=revision{http.Error(w,"analytics configuration changed; retry",http.StatusConflict);return}
 }

	ticket, err := requestAnalyticsTicket(r.Context(), s.analyticsHTTPClient(), target.String(), parent, page, st, billWrite)
	if err != nil {
		title, code, msg, hint := explainAnalyticsTicketError(err, page)
		writeAnalyticsEmbedError(w, http.StatusBadGateway, title, code, msg, hint, st.Name, target.String(), parent, !requestIsHTTPS(r))
		return
	}

	dest := *target
	dest.Path = "/"
	dest.RawQuery = url.Values{
		"embed": {"1"},
		"page":  {page},
		"frame": {ticket.Frame},
	}.Encode()
	if bridge!=""{q:=dest.Query();q.Set("bridge",bridge);dest.RawQuery=q.Encode()}
	// Fragment 不进入反代访问日志与 Referer 头，避免一次性交换票据外泄。
	dest.Fragment = url.Values{"skey": {ticket.Ticket}}.Encode()
	http.Redirect(w, r, dest.String(), http.StatusSeeOther)
}
