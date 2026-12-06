package server

import (
 "bytes"
 "context"
 "encoding/hex"
 "encoding/json"
 "errors"
 "fmt"
 "io"
 "net/http"
 "strings"
 "time"
 "unicode"

 "github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
 "github.com/QuantumNous/new-api/ops-site/internal/shell/notify"
 "github.com/QuantumNous/new-api/ops-site/internal/shell/station"
)

const errorAlertDeliveryPage = "error-alert-delivery"
const errorAlertDeliveryParent = "https://ops-alert-delivery.invalid"

type errorAlertSession struct {
 frame,session,revision string
 expires,retry time.Time
}
type attributionDeliveryEvent struct {
 ID string `json:"id"`
 Claim string `json:"claim"`
 TargetKind string `json:"target_kind"`
 Target string `json:"target"`
 Mode string `json:"mode"`
 WindowMinutes int `json:"window_minutes"`
 Threshold int64 `json:"threshold"`
 Count int64 `json:"count"`
 PreviousCount int64 `json:"previous_count"`
 WindowEnd int64 `json:"window_end"`
 Kind string `json:"kind"`
}

func deliveryID(v string)bool{b,e:=hex.DecodeString(v);return e==nil&&len(b)==16&&len(v)==32}
func validAttributionDeliveryEvent(v *attributionDeliveryEvent)bool{
 return v!=nil&&deliveryID(v.ID)&&deliveryID(v.Claim)&&
  (v.Kind=="trigger"||v.Kind=="recovery")&&(v.TargetKind=="status"||v.TargetKind=="fingerprint")&&
  len(v.Target)>0&&len(v.Target)<=512&&(v.Mode=="count"||v.Mode=="increase")&&
  v.WindowMinutes>=1&&v.WindowMinutes<=60&&v.Threshold>0&&v.Count>=0&&v.PreviousCount>=0&&v.WindowEnd>0
}
func safeAlertText(v string)string{
 // Never let archived text or station labels add mentions, links, markup,
 // or multiline instructions to a notification.
 v=strings.Map(func(r rune)rune{
  if unicode.IsControl(r){return ' '}
  switch r{case '@':return '＠';case '[':return '［';case ']':return '］';case '<':return '＜';case '>':return '＞';case '*':return '＊';case '_':return '＿';case '`':return '｀';case '#':return '＃';case '\\':return '＼'}
  return r
 },v)
 if len([]rune(v))>180{v=string([]rune(v)[:180])+"…"}
 return v
}
func attributionDeliveryMarkdown(stationName string,v *attributionDeliveryEvent)string{
 title:="错误归因 · 数量告警";if v.Kind=="recovery"{title="错误归因 · 恢复"}
 target:="HTTP "+safeAlertText(v.Target)
 if v.TargetKind=="fingerprint"{target=safeAlertText(v.Target)}
 if v.Target=="unknown"&&v.TargetKind=="status"{target="未知状态码"}
 condition:=fmt.Sprintf("窗口总数 ≥ %d",v.Threshold)
 if v.Mode=="increase"{condition=fmt.Sprintf("比上一等长窗口增加 ≥ %d",v.Threshold)}
 zone:=time.FixedZone("CST",8*3600)
 from:=time.Unix(v.WindowEnd-int64(v.WindowMinutes)*60,0).In(zone).Format("01-02 15:04")
 to:=time.Unix(v.WindowEnd,0).In(zone).Format("01-02 15:04")
 return fmt.Sprintf("### %s\n\n- 站点：%s\n- 目标：%s\n- 统计窗口：%s — %s（北京时间，结束不含）\n- 告警条件：%s\n- 当前错误日志：%d 条\n- 上一窗口：%d 条\n- 增量：%+d 条\n- 口径：分析站已同步本地错误日志；不执行日志删除。",title,safeAlertText(stationName),target,from,to,condition,v.Count,v.PreviousCount,v.Count-v.PreviousCount)
}

// Reuse only the explicitly registered site's trusted analytics origin.
// All credentials remain server-side; redirect responses are never followed.
func(s *Server) errorAlertDeliveryPost(ctx context.Context,target,path string,grant errorAlertSession,body,result any)error{
 raw,e:=json.Marshal(body);if e!=nil{return errors.New("alert request invalid")}
 req,e:=http.NewRequestWithContext(ctx,http.MethodPost,target+"/api/analytics/v1"+path,bytes.NewReader(raw))
 if e!=nil{return errors.New("alert request invalid")}
 req.Header.Set("Content-Type","application/json")
 req.Header.Set("X-Analytics-Action","1")
 if grant.session!=""{req.Header.Set("X-Analytics-Embed-Frame",grant.frame);req.Header.Set("X-Analytics-Embed-Session",grant.session)}
 client:=*s.analyticsHTTPClient();client.CheckRedirect=func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}
 resp,e:=client.Do(req);if e!=nil{return errors.New("analytics alert endpoint unreachable")}
 defer resp.Body.Close()
 data,e:=io.ReadAll(io.LimitReader(resp.Body,32769))
 if e!=nil||len(data)>32768||resp.StatusCode!=http.StatusOK{return errors.New("analytics alert endpoint rejected request")}
 if json.Unmarshal(data,result)!=nil{return errors.New("analytics alert response invalid")}
 return nil
}
func(s *Server) getErrorAlertSession(ctx context.Context,target string,st station.Station,old errorAlertSession)(errorAlertSession,error){
 now:=time.Now()
 rev:=analyticsFrameRevision(target,errorAlertDeliveryParent,errorAlertDeliveryPage,st)
 if old.revision==rev&&old.retry.After(now){return old,errors.New("alert endpoint cooling down")}
 if old.revision==rev&&old.session!=""&&old.expires.After(now.Add(time.Minute)){return old,nil}
 fail:=errorAlertSession{revision:rev,retry:now.Add(5*time.Minute)}
 ticket,e:=requestAnalyticsTicket(ctx,s.analyticsHTTPClient(),target,errorAlertDeliveryParent,errorAlertDeliveryPage,st,false)
 if e!=nil{return fail,errors.New("alert delivery authorization unavailable")}
 var result struct{Role string `json:"role"`;Page string `json:"page"`;Session string `json:"session"`;Expires int64 `json:"expires_in_seconds"`}
 e=s.errorAlertDeliveryPost(ctx,target,"/embed/session",errorAlertSession{},map[string]string{"skey":ticket.Ticket,"frame":ticket.Frame,"page":errorAlertDeliveryPage},&result)
 if e!=nil||result.Role!="embed-error-alert-delivery"||result.Page!=errorAlertDeliveryPage||!validAnalyticsTicket(result.Session)||result.Expires<=0||result.Expires>1800{return fail,errors.New("alert delivery session unavailable")}
 return errorAlertSession{frame:ticket.Frame,session:result.Session,revision:rev,expires:now.Add(time.Duration(result.Expires)*time.Second)},nil
}

func realAttributionNotifier(n notify.DingTalk)bool{
 if n==nil{return false}
 switch n.(type){case notify.Noop,*notify.Noop:return false}
 return true
}
func(s *Server) registerErrorAttributionDelivery(){
 if s.opts.Deps.Stations==nil{return}
 sender:=s.opts.Deps.ErrmonNotify
 if !realAttributionNotifier(sender){sender=s.opts.Deps.Notify}
 if !realAttributionNotifier(sender){return}
 sessions:=map[string]errorAlertSession{}
 s.jobs=append(s.jobs,jobs.Job{Name:"analytics.error-attribution.delivery",Interval:30*time.Second,Run:func(ctx context.Context)error{
  active:=map[string]bool{};seen:=map[string]bool{};unavailable:=map[string]bool{}
  failures:=0;budget:=20
  for _,st:=range s.opts.Deps.Stations.All(){
   if ctx.Err()!=nil||budget<=0{break}
   target,ok:=station.NormalizeAnalyticsOrigin(st.AnalyticsURL)
   if !st.HasAnalytics()||!ok||strings.TrimSpace(st.SK)==""||st.UID<=0{continue}
   origin:=target.String()
   active[st.ID]=true
   if seen[origin]{continue}
   grant,e:=s.getErrorAlertSession(ctx,origin,st,sessions[st.ID]);sessions[st.ID]=grant
   if e!=nil{unavailable[origin]=true;continue}
   // Multiple registered stations can point at the same Analytics source
   // with different scoped PATs. A read-only station must not suppress the
   // independently authorized delivery station. Each attempt uses only its
   // own station's credentials; mark the origin seen before any claim so
   // ambiguous delivery failures never cause a second station to retry it.
   seen[origin]=true
   delete(unavailable,origin)
   // Bound delivery work per site and globally. Claims are durable and
   // cannot be consumed twice, even when multiple ops instances poll.
   for i:=0;i<3&&budget>0&&ctx.Err()==nil;i++{
    budget--
    var result struct{Event *attributionDeliveryEvent `json:"event"`}
    if e=s.errorAlertDeliveryPost(ctx,origin,"/error-alert-delivery/claim",grant,struct{}{},&result);e!=nil{
     // A restart may invalidate the scoped session before its TTL.
     delete(sessions,st.ID);failures++;break
    }
    if result.Event==nil{break}
    v:=result.Event
    if !validAttributionDeliveryEvent(v){failures++;break}
    state:="sent"
    sendCtx,cancel:=context.WithTimeout(ctx,10*time.Second)
    e=sender.Send(sendCtx,attributionDeliveryMarkdown(st.Name,v));cancel()
    // A generic HTTP send error may be ambiguous. Do not blindly retry.
    if e!=nil{state="unknown";failures++}
    var ack struct{OK bool `json:"ok"`}
    if e=s.errorAlertDeliveryPost(ctx,origin,"/error-alert-delivery/ack",grant,map[string]string{"id":v.ID,"claim":v.Claim,"state":state},&ack);e!=nil||!ack.OK{failures++;break}
   }
  }
  for id:=range sessions{if !active[id]{delete(sessions,id)}}
  failures+=len(unavailable)
  if failures>0{return fmt.Errorf("error attribution delivery: %d unavailable/uncertain operations",failures)}
  return nil
 }})
}
