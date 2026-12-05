package mirror

import (
 "context"
 "crypto/rand"
 "encoding/hex"
 "errors"
 "net/http"
 "regexp"
 "sort"
 "strings"
 "time"
 "unicode"
 "unicode/utf8"

 "github.com/jackc/pgx/v5"
)

// Normalize only explicitly named, trailing opaque identifiers. Never
// replace arbitrary numbers, status codes, model names or error reasons.
var errorIDSuffix = regexp.MustCompile(`[[:space:]]+\((?:cch_session_id|session_id|request_id|trace_id):[[:space:]]+[A-Za-z0-9_-]{1,128}\)$`)
var errorStatusPrefix = regexp.MustCompile(`^status_code=([1-5][0-9][0-9]),`)

func errorFingerprint(content string) string {
 content = strings.TrimSpace(content)
 for {
  next := errorIDSuffix.ReplaceAllString(content, "")
  if next == content { return content }
  content = next
 }
}

func cleanableErrorFingerprint(s string) bool {
 return s != "" && len(s) <= 4096 && utf8.RuneCountInString(s) <= 4000 &&
  !strings.Contains(s, "[REDACTED]") && !strings.HasSuffix(s, "…") &&
  strings.IndexFunc(s,unicode.IsControl)<0 &&
  scrub(s) == s && errorFingerprint(s) == s
}

type errorCluster struct {
 Fingerprint string `json:"fingerprint"`
 Count int64 `json:"count"`
 First int64 `json:"first"`
 Last int64 `json:"last"`
 Cleanable bool `json:"cleanable"`
 Status string `json:"status,omitempty"`
}

type errorClusterView struct {
 ID string `json:"id,omitempty"`
 State string `json:"state"`
 Start int64 `json:"start"`
 End int64 `json:"end"`
 Started int64 `json:"started_at,omitempty"`
 Finished int64 `json:"finished_at,omitempty"`
 ScanStamp int64 `json:"scan_stamp"`
 Scanned int64 `json:"scanned"`
 Total int64 `json:"total"`
 Missing int64 `json:"missing"`
 Groups int `json:"groups"`
 Items []errorCluster `json:"items"`
 BatchSize int `json:"batch_size"`
 IntervalMS int `json:"interval_ms"`
 Batches int64 `json:"batches"`
 Rate float64 `json:"rate"`
 LastMS int64 `json:"last_ms"`
 Reason string `json:"reason,omitempty"`
 Error string `json:"error,omitempty"`
}

const errorClusterGroupLimit = 3000
var errErrorClusterCardinality = errors.New("ERROR_CLUSTER_TOO_MANY_GROUPS")

// PG content has not passed archive scrubbing. Keep only bounded, scrubbed
// display fingerprints in process memory. An altered display key can never
// authorize deletion, even if several different originals share it.
func addErrorCluster(groups map[string]errorCluster, raw string, stamp int64) error {
 fp := errorFingerprint(raw)
 if fp == "" { return nil }
 display:=strings.TrimSpace(scrub(strings.Map(func(r rune)rune{if unicode.IsControl(r){return ' '};return r},fp)))
 if len(display)>4096{
  cut:=4093
  for cut>0&&!utf8.RuneStart(display[cut]){cut--}
  display=display[:cut]+"…"
 }
 if display==""{display="[REDACTED]"}
 cleanable:=display==fp&&cleanableErrorFingerprint(fp)
 item, ok := groups[display]
 if !ok {
  if len(groups) >= errorClusterGroupLimit { return errErrorClusterCardinality }
  item = errorCluster{Fingerprint:display, First:stamp, Last:stamp, Cleanable:cleanable}
  if m := errorStatusPrefix.FindStringSubmatch(display); len(m)==2 { item.Status=m[1] }
 }else{item.Cleanable=item.Cleanable&&cleanable}
 item.Count++
 if stamp < item.First { item.First=stamp }
 if stamp > item.Last { item.Last=stamp }
 groups[display]=item
 return nil
}

func (g *errorGovernance) clusterView()errorClusterView{
 g.mu.Lock();defer g.mu.Unlock();return g.cluster
}
func (g *errorGovernance) updateCluster(fn func(*errorClusterView)){
 g.mu.Lock();defer g.mu.Unlock();fn(&g.cluster)
}
func (s *Server) startErrorClusters(w http.ResponseWriter,r *http.Request) {
 if !s.authenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 g:=s.errLogs
 if g==nil||s.opt.Mode!="mirror"{fail(w,409,"ERROR_GOVERNANCE_UNAVAILABLE");return}
 var body struct{Start int64 `json:"start"`;End int64 `json:"end"`;Batch int `json:"batch_size"`;Delay int `json:"interval_ms"`}
 if decode(w,r,&body)!=nil||!validErrorWindow(body.Start,body.End){fail(w,400,"ERROR_GOVERNANCE_INVALID_WINDOW");return}
 if body.Batch==0{body.Batch=1000};if body.Delay==0{body.Delay=1000}
 if !validErrorPacing(body.Batch,body.Delay){fail(w,400,"ERROR_CLEANUP_INVALID_CONTROL");return}
 g.mu.Lock();defer g.mu.Unlock()
 if g.clusterCancel!=nil||g.cancel!=nil||len(g.records)>0&&g.records[0].State=="ready"{fail(w,409,"ERROR_CLEANUP_BUSY");return}
 if _,e:=readPGMaintenanceEndpoint(s.opt.Source);e!=nil{fail(w,409,"ERROR_CLEANUP_SOURCE_CHANGED");return}
 // Same process and PG advisory-lock admission as preview/delete. No extra
 // connection or concurrent scan, and no dependency on archive text or coverage.
 if e:=s.errorCleanupAdmission();e!=nil{fail(w,409,e.Error());return}
 var nonce [16]byte
 if _,e:=rand.Read(nonce[:]);e!=nil{s.releaseErrorCleanup();fail(w,500,"ERROR_CLUSTER_QUERY_FAILED");return}
 job:=errorClusterView{ID:hex.EncodeToString(nonce[:]),State:"running",Start:body.Start,End:body.End,Started:time.Now().Unix(),ScanStamp:body.Start,BatchSize:body.Batch,IntervalMS:body.Delay,Items:[]errorCluster{}}
 g.cluster=job
 ctx,cancel:=context.WithTimeout(s.jobContext,24*time.Hour)
 g.clusterCancel=cancel;g.clusterDone=make(chan struct{})
 go s.runErrorClusters(ctx,job)
 writeJSON(w,202,job)
}

func (s *Server) controlErrorClusters(w http.ResponseWriter,r *http.Request){
 if !s.authenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 g:=s.errLogs;if g==nil{fail(w,409,"ERROR_GOVERNANCE_UNAVAILABLE");return}
 var body struct{ID string `json:"id"`;Action string `json:"action"`;Batch int `json:"batch_size"`;Delay int `json:"interval_ms"`}
 if decode(w,r,&body)!=nil{fail(w,400,"ERROR_CLEANUP_INVALID_CONTROL");return}
 g.mu.Lock();defer g.mu.Unlock()
 job:=&g.cluster
 if g.clusterCancel==nil||job.ID!=body.ID||job.Reason=="ERROR_CLUSTER_CANCEL_REQUESTED"{fail(w,409,"ERROR_CLUSTER_JOB_CHANGED");return}
 switch body.Action{
 case "cancel":job.Reason="ERROR_CLUSTER_CANCEL_REQUESTED";g.clusterCancel()
 case "pause":
  if job.State=="paused"{fail(w,409,"ERROR_CLUSTER_JOB_CHANGED");return}
  job.State="paused";job.Reason="manual"
 case "resume":
  if job.State!="paused"{fail(w,409,"ERROR_CLUSTER_JOB_CHANGED");return}
  job.State="pressure_paused";job.Reason="health_check"
 case "pace":
  if !validErrorPacing(body.Batch,body.Delay){fail(w,400,"ERROR_CLEANUP_INVALID_CONTROL");return}
  job.BatchSize=body.Batch;job.IntervalMS=body.Delay
 default:fail(w,400,"ERROR_CLEANUP_INVALID_CONTROL");return
 }
 writeJSON(w,200,*job)
}

func (g *errorGovernance) awaitErrorClusterHealth(ctx context.Context,conn *pgx.Conn)error{
 healthy:=0
 for{
  if e:=ctx.Err();e!=nil{return e}
  job:=g.clusterView()
  if job.State=="paused"{healthy=0;if e:=cleanupSleep(ctx,time.Second);e!=nil{return e};continue}
  probe,done:=context.WithTimeout(ctx,2*time.Second)
  reason,e:=errorCleanupHealth(probe,conn);done()
  if ctx.Err()!=nil{return ctx.Err()}
  if conn.IsClosed(){return errors.New("ERROR_CLEANUP_CONNECT_FAILED")}
  if e!=nil&&reason==""{reason="health_unknown"}
  if reason==""{
   healthy++
   if job.State!="pressure_paused"||healthy>=2{
    g.updateCluster(func(v *errorClusterView){if v.State=="pressure_paused"&&v.Reason!="ERROR_CLUSTER_CANCEL_REQUESTED"{v.State="running";v.Reason=""}})
    if g.clusterView().State=="paused"{continue}
    return ctx.Err()
   }
  }else{
   healthy=0
   g.updateCluster(func(v *errorClusterView){if v.State!="paused"&&v.Reason!="ERROR_CLUSTER_CANCEL_REQUESTED"{v.State="pressure_paused";v.Reason=reason}})
  }
  if e:=cleanupSleep(ctx,10*time.Second);e!=nil{return e}
 }
}

func (s *Server) runErrorClusters(ctx context.Context,job errorClusterView){
 g:=s.errLogs
 e:=s.executeErrorClusters(ctx,job)
 g.mu.Lock();defer g.mu.Unlock()
 v:=&g.cluster;v.Finished=time.Now().Unix()
 switch{
 case e==nil&&ctx.Err()==nil:v.State="ready";v.Reason=""
 case errors.Is(ctx.Err(),context.DeadlineExceeded):v.State="failed";v.Error="ERROR_CLUSTER_TIMEOUT";v.Reason="";v.Items=[]errorCluster{}
 case ctx.Err()!=nil:v.State="canceled";v.Reason="";v.Items=[]errorCluster{}
 default:v.State="failed";v.Error=e.Error();v.Reason="";v.Items=[]errorCluster{}
 }
 g.clusterCancel();g.clusterCancel=nil
 s.releaseErrorCleanup()
 close(g.clusterDone)
}

// Use bounded keyset pages over the validated (created_at,id) index. The
// LIMIT bounds visited rows even when matching errors are sparse. Never send
// non-error content to the application. No long-lived transaction, COUNT(*),
// GROUP BY over source data, unbounded result set, or PG writes.
func (s *Server) executeErrorClusters(ctx context.Context,job errorClusterView)error{
 g:=s.errLogs
 conn,_,_,e:=errorCleanupConnect(ctx,s.opt.Source,false);if e!=nil{return e}
 defer conn.Close(context.Background())
 groups:=map[string]errorCluster{}
 var scanned,total,missing,batches int64
 cursorStamp,cursorID:=job.Start,int64(0)
 for{
  if e=g.awaitErrorClusterHealth(ctx,conn);e!=nil{return e}
  pace:=g.clusterView();started:=time.Now()
  if !validErrorPacing(pace.BatchSize,pace.IntervalMS){return errors.New("ERROR_CLEANUP_INVALID_CONTROL")}
  work,cancel:=context.WithTimeout(ctx,6*time.Second)
  rows,e:=conn.Query(work,`SELECT id,created_at,type,CASE WHEN type=5 AND octet_length(content)<=16000 THEN content ELSE NULL END
 FROM public.logs WHERE (created_at,id)>($1,$2) AND created_at<$3 ORDER BY created_at,id LIMIT $4`,cursorStamp,cursorID,job.End,pace.BatchSize)
  if e!=nil{cancel();return errors.New("ERROR_CLUSTER_QUERY_FAILED")}
  n:=0
  for rows.Next(){
   var id,stamp int64;var kind *int32;var raw *string
   if e=rows.Scan(&id,&stamp,&kind,&raw);e!=nil{break}
   cursorStamp,cursorID=stamp,id;n++
   if kind==nil||*kind!=5{continue}
   total++
   if raw==nil||errorFingerprint(*raw)==""{missing++;continue}
   if e=addErrorCluster(groups,*raw,stamp);e!=nil{break}
  }
  rows.Close();if e==nil{e=rows.Err()};cancel()
  if e!=nil{if errors.Is(e,errErrorClusterCardinality){return e};return errors.New("ERROR_CLUSTER_QUERY_FAILED")}
  scanned+=int64(n);batches++
  elapsed:=time.Since(started)
  delay:=time.Duration(pace.IntervalMS)*time.Millisecond
  if elapsed>time.Second&&delay<5*time.Second{delay=5*time.Second}
  g.updateCluster(func(v *errorClusterView){
   v.ScanStamp=cursorStamp;v.Scanned=scanned;v.Total=total;v.Missing=missing;v.Groups=len(groups);v.Batches=batches
   v.LastMS=elapsed.Milliseconds();v.Rate=float64(n)/(elapsed.Seconds()+delay.Seconds())
  })
  if n<pace.BatchSize{break}
  if e=cleanupSleep(ctx,delay);e!=nil{return e}
 }
 if e=ctx.Err();e!=nil{return e}
 items:=make([]errorCluster,0,len(groups))
 for _,item:=range groups{items=append(items,item)}
 sort.Slice(items,func(i,j int)bool{if items[i].Count!=items[j].Count{return items[i].Count>items[j].Count};return items[i].Fingerprint<items[j].Fingerprint})
 if len(items)>100{items=items[:100]}
 g.updateCluster(func(v *errorClusterView){v.ScanStamp=job.End;v.Items=items})
 return nil
}
