package server

import (
 "bytes"
 "context"
 "database/sql"
 "encoding/json"
 "errors"
 "html/template"
 "io"
 "net"
 "net/http"
 "net/url"
 "strconv"
 "strings"
 "time"

 "github.com/QuantumNous/new-api/ops-site/internal/shell/station"
)

const analyticsBindingNS="analytics_embed"
const analyticsBindingDDL=`CREATE TABLE IF NOT EXISTS analytics_bindings (station_id TEXT PRIMARY KEY, source_url TEXT NOT NULL, uid INTEGER NOT NULL, analytics_url TEXT NOT NULL)`

func analyticsOrigin(raw string)(string,bool){
 if raw==""||len(raw)>512||strings.ContainsAny(raw," \t\r\n;,'\"*\\"){return "",false}
 u,e:=url.Parse(strings.TrimSuffix(raw,"/"))
 if e!=nil||u==nil||u.Scheme!="https"||u.Hostname()==""||u.User!=nil||u.Path!=""||u.RawPath!=""||u.RawQuery!=""||u.ForceQuery||u.Fragment!=""||u.Opaque!=""{return "",false}
 host:=strings.ToLower(u.Hostname())
 if net.ParseIP(host)==nil{
  for _,c:=range host{if !(c>='a'&&c<='z'||c>='0'&&c<='9'||c=='.'||c=='-'){return "",false}}
 }else if strings.Contains(host,":"){host="["+host+"]"}
 port:=u.Port()
 if port!=""{n,e:=strconv.Atoi(port);if e!=nil||n<1||n>65535{return "",false};if n!=443{host+=":"+strconv.Itoa(n)}}
 return "https://"+host,true
}
func analyticsPage(p string)bool{return p=="overview"||p=="rank"||p=="logs"}
func(s *Server) analyticsStation(id string)(station.Station,bool){
 if s.opts.Deps.Stations==nil{return station.Station{},false}
 if id==""{st:=s.opts.Deps.Stations.Default();return st,st.ID!=""}
 return s.opts.Deps.Stations.Get(id)
}
func(s *Server) analyticsBindingDB(ctx context.Context)(*sql.DB,error){
 if s.opts.Deps.LocalDB==nil{return nil,errors.New("analytics binding unavailable")}
 db:=s.opts.Deps.LocalDB(analyticsBindingNS);if db==nil{return nil,errors.New("analytics binding unavailable")}
 if _,e:=db.ExecContext(ctx,analyticsBindingDDL);e!=nil{return nil,errors.New("analytics binding unavailable")}
 return db,nil
}
func analyticsTarget(ctx context.Context,db *sql.DB,st station.Station)(string,error){
 var base,target string;var uid int
 e:=db.QueryRowContext(ctx,"SELECT source_url,uid,analytics_url FROM analytics_bindings WHERE station_id=?",st.ID).Scan(&base,&uid,&target)
 if e==sql.ErrNoRows{return "",nil};if e!=nil{return "",errors.New("analytics binding unavailable")}
 if base!=st.BaseURL||uid!=st.UID{return "",nil}
 canonical,ok:=analyticsOrigin(target);if !ok||canonical!=target{return "",nil}
 return target,nil
}
func saveAnalyticsTarget(ctx context.Context,db *sql.DB,st station.Station,raw string)error{
 if raw==""{_,e:=db.ExecContext(ctx,"DELETE FROM analytics_bindings WHERE station_id=?",st.ID);return e}
 target,ok:=analyticsOrigin(raw);if !ok{return errors.New("invalid HTTPS analytics origin")}
 _,e:=db.ExecContext(ctx,`INSERT INTO analytics_bindings(station_id,source_url,uid,analytics_url) VALUES(?,?,?,?) ON CONFLICT(station_id) DO UPDATE SET source_url=excluded.source_url,uid=excluded.uid,analytics_url=excluded.analytics_url`,st.ID,st.BaseURL,st.UID,target)
 return e
}
func embedRequestHeaders(w http.ResponseWriter){
 w.Header().Set("Cache-Control","no-store")
 w.Header().Set("Referrer-Policy","no-referrer")
 w.Header().Set("X-Content-Type-Options","nosniff")
 // Binding form belongs to the trusted ops origin, never an external iframe.
 w.Header().Set("X-Frame-Options","SAMEORIGIN")
 w.Header().Set("Content-Security-Policy","default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'self'; form-action 'self'; base-uri 'none'")
}
func allowedEmbedNavigation(r *http.Request)bool{
 site:=r.Header.Get("Sec-Fetch-Site")
 return site==""||site=="same-origin"||site=="none"
}
func analyticsConfigPath(stationID,page string)string{
 return "/analytics/embed/config?"+url.Values{"station":{stationID},"page":{page}}.Encode()
}
func analyticsOpenPath(stationID,page string)string{
 return "/analytics/embed?"+url.Values{"station":{stationID},"page":{page}}.Encode()
}
var analyticsBindingPage=template.Must(template.New("analytics-binding").Parse(`<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>分析站接入</title><style>body{font:14px system-ui;margin:0;background:#f7fafb;color:#243b48}main{max-width:760px;margin:40px auto;padding:24px;background:white;border:1px solid #dce5ea;border-radius:12px}label{display:block;margin:14px 0}input{width:100%;box-sizing:border-box;padding:10px;border:1px solid #b8c9ce;border-radius:6px}a{color:#087f76}button{padding:10px 16px;border:0;background:#087f76;color:white;border-radius:6px}p{line-height:1.8}nav a{display:inline-block;padding:6px 12px}</style><main><h2>分析站接入</h2><p>选择现有运营站点，并绑定对应分析站 HTTPS 地址。直接复用已保存的管理员 SK / UID，不新增密钥或环境变量。</p><nav>{{range .Stations}}<a href="/analytics/embed/config?station={{.ID}}&amp;page={{$.Page}}">{{.Name}}</a>{{end}}</nav><hr><h3>{{.Name}}</h3><p>来源：{{.Source}} · UID {{.UID}}</p><form method="post" action="/analytics/embed/config"><input type="hidden" name="station" value="{{.ID}}"><input type="hidden" name="page" value="{{.Page}}"><input type="hidden" name="source" value="{{.Source}}"><input type="hidden" name="uid" value="{{.UID}}"><label>对应分析站 HTTPS 地址<input name="analytics_url" value="{{.Target}}" placeholder="https://analytics.example.com" autocomplete="off"></label><p>保存后运管站仅向此地址发送该站已有管理访问令牌；请确认它是本方运营的、与上述来源对应的分析站。留空保存可解除地址绑定。</p><label><input style="width:auto" type="checkbox" name="confirm" value="1" required> 确认已核对目标站点及 HTTPS 地址归属</label><button type="submit">保存并打开</button></form>{{if .Target}}<p><a href="/analytics/embed?station={{.ID}}&amp;page={{.Page}}">返回运营页面</a></p>{{end}}</main></html>`))
type analyticsBindingStation struct{ID,Name string}
type analyticsBindingView struct{ID,Name,Source,Page,Target string;UID int;Stations []analyticsBindingStation}

// Only the existing environment super-admin may bind a credential-bearing
// destination. No arbitrary target from an open-page request and no SK in UI.
func(s *Server) analyticsEmbedConfig(w http.ResponseWriter,r *http.Request){
 embedRequestHeaders(w)
 if !s.isSuperAdmin(s.currentUser(r))||!allowedEmbedNavigation(r){http.Error(w,"forbidden",403);return}
 var id,page string
 if r.Method==http.MethodPost{
  expected,ok:=analyticsOrigin("https://"+r.Host)
  actual,valid:=analyticsOrigin(r.Header.Get("Origin"))
  if !ok||!valid||actual!=expected{http.Error(w,"origin rejected",403);return}
  r.Body=http.MaxBytesReader(w,r.Body,8192)
  if r.ParseForm()!=nil||r.PostForm.Get("confirm")!="1"{http.Error(w,"confirmation required",400);return}
  id,page=r.PostForm.Get("station"),r.PostForm.Get("page")
 }else{id,page=r.URL.Query().Get("station"),r.URL.Query().Get("page")}
 if page==""{page="overview"}
 if !analyticsPage(page){http.Error(w,"invalid analytics page",400);return}
 st,ok:=s.analyticsStation(id);if !ok{http.Error(w,"请先配置运营站点",400);return}
 db,e:=s.analyticsBindingDB(r.Context());if e!=nil{http.Error(w,"analytics binding unavailable",503);return}
 if r.Method==http.MethodPost{
  if id!=st.ID||r.PostForm.Get("source")!=st.BaseURL||r.PostForm.Get("uid")!=strconv.Itoa(st.UID){http.Error(w,"station changed, reload configuration",409);return}
  raw:=strings.TrimSpace(r.PostForm.Get("analytics_url"))
  if raw!=""{if _,ok:=analyticsOrigin(raw);!ok{http.Error(w,"invalid HTTPS analytics origin",400);return}}
  if e=saveAnalyticsTarget(r.Context(),db,st,raw);e!=nil{http.Error(w,"analytics binding save failed",503);return}
  target:=analyticsOpenPath(st.ID,page);if raw==""{target=analyticsConfigPath(st.ID,page)}
  http.Redirect(w,r,target,http.StatusSeeOther);return
 }
 target,e:=analyticsTarget(r.Context(),db,st);if e!=nil{http.Error(w,"analytics binding unavailable",503);return}
 v:=analyticsBindingView{ID:st.ID,Name:st.Name,Source:st.BaseURL,UID:st.UID,Page:page,Target:target}
 for _,x:=range s.opts.Deps.Stations.All(){v.Stations=append(v.Stations,analyticsBindingStation{ID:x.ID,Name:x.Name})}
 w.Header().Set("Content-Type","text/html; charset=utf-8")
 _=analyticsBindingPage.Execute(w,v)
}

type analyticsEmbedTicket struct{Frame string `json:"frame"`;Ticket string `json:"ticket"`}
var analyticsTicketClient=&http.Client{
 Transport:&http.Transport{Proxy:nil,DialContext:(&net.Dialer{Timeout:3*time.Second}).DialContext,TLSHandshakeTimeout:3*time.Second,ResponseHeaderTimeout:6*time.Second,MaxIdleConnsPerHost:2,MaxConnsPerHost:4,IdleConnTimeout:30*time.Second},
 Timeout:10*time.Second,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse},
}
func requestAnalyticsTicket(ctx context.Context,client *http.Client,target,parent,page string,st station.Station)(analyticsEmbedTicket,error){
 var ticket analyticsEmbedTicket
 if canonical,ok:=analyticsOrigin(target);!ok||canonical!=target||st.SK==""||st.UID<=0{return ticket,errors.New("analytics station credential or address invalid")}
 raw,_:=json.Marshal(map[string]string{"page":page,"parent_origin":parent})
 req,e:=http.NewRequestWithContext(ctx,http.MethodPost,target+"/api/analytics/v1/embed/ticket",bytes.NewReader(raw));if e!=nil{return ticket,errors.New("analytics ticket unavailable")}
 req.Header.Set("Content-Type","application/json")
 req.Header.Set("X-Analytics-Action","1")
 req.Header.Set("Authorization","Bearer "+st.SK)
 req.Header.Set("New-Api-User",strconv.Itoa(st.UID))
 // A bound destination may never redirect a credential-bearing request.
 safeClient:=*client
 safeClient.CheckRedirect=func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}
 resp,e:=safeClient.Do(req)
 if e!=nil{return ticket,errors.New("analytics ticket unavailable")}
 defer resp.Body.Close()
 if resp.StatusCode!=200{return ticket,errors.New("analytics source administrator verification failed or service unavailable")}
 b,e:=io.ReadAll(io.LimitReader(resp.Body,16385))
 if e!=nil||len(b)>16384||json.Unmarshal(b,&ticket)!=nil||!validAnalyticsTicket(ticket.Frame)||!validAnalyticsTicket(ticket.Ticket){return analyticsEmbedTicket{},errors.New("invalid analytics ticket response")}
 return ticket,nil
}
func validAnalyticsTicket(v string)bool{
 if len(v)<16||len(v)>4096||strings.Count(v,".")!=1{return false}
 for _,c:=range v{if !(c>='a'&&c<='z'||c>='A'&&c<='Z'||c>='0'&&c<='9'||c=='-'||c=='_'||c=='.'){return false}}
 return true
}
func(s *Server) analyticsEmbed(w http.ResponseWriter,r *http.Request){
 embedRequestHeaders(w)
 if !s.isSuperAdmin(s.currentUser(r))||!allowedEmbedNavigation(r){http.Error(w,"forbidden",403);return}
 parent,ok:=analyticsOrigin("https://"+r.Host);if !ok{http.Error(w,"invalid ops HTTPS origin",400);return}
 page:=r.URL.Query().Get("page");if page==""{page="overview"}
 if !analyticsPage(page){http.Error(w,"invalid analytics page",400);return}
 st,ok:=s.analyticsStation(r.URL.Query().Get("station"));if !ok{http.Error(w,"请先配置运营站点",400);return}
 db,e:=s.analyticsBindingDB(r.Context());if e!=nil{http.Error(w,"analytics binding unavailable",503);return}
 target,e:=analyticsTarget(r.Context(),db,st);if e!=nil{http.Error(w,"analytics binding unavailable",503);return}
 if target==""{http.Redirect(w,r,analyticsConfigPath(st.ID,page),http.StatusSeeOther);return}
 ticket,e:=requestAnalyticsTicket(r.Context(),analyticsTicketClient,target,parent,page,st)
 if e!=nil{http.Error(w,"分析站换票失败，请核对该站管理员 SK / UID、来源及 HTTPS 地址。",http.StatusBadGateway);return}
 u,_:=url.Parse(target)
 u.Path="/";u.RawQuery=url.Values{"embed":{"1"},"page":{page},"frame":{ticket.Frame}}.Encode()
 u.Fragment=url.Values{"skey":{ticket.Ticket}}.Encode()
 // Never put the existing SK or short-lived exchange ticket in query params.
 http.Redirect(w,r,u.String(),http.StatusSeeOther)
}
