package mirror

import (
 "context"
 "database/sql"
 "errors"
 "net/http"
 "regexp"
 "sort"
 "strings"
 "time"
 "unicode/utf8"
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
 State string `json:"state"`
 Start int64 `json:"start"`
 End int64 `json:"end"`
 Snapshot string `json:"snapshot"`
 DaysDone int `json:"days_done"`
 DaysTotal int `json:"days_total"`
 Total int64 `json:"total"`
 Missing int64 `json:"missing"`
 Groups int `json:"groups"`
 Items []errorCluster `json:"items"`
 Error string `json:"error,omitempty"`
}
const errorClusterGroupLimit = 3000
var errErrorClusterCardinality = errors.New("ERROR_CLUSTER_TOO_MANY_GROUPS")

func addErrorCluster(groups map[string]errorCluster, raw string, stamp int64) error {
 fp := errorFingerprint(raw)
 if fp == "" { return nil }
 item, ok := groups[fp]
 if !ok {
  if len(groups) >= errorClusterGroupLimit { return errErrorClusterCardinality }
  item = errorCluster{Fingerprint:fp, First:stamp, Last:stamp, Cleanable:cleanableErrorFingerprint(fp)}
  if m := errorStatusPrefix.FindStringSubmatch(fp); len(m)==2 { item.Status=m[1] }
 }
 item.Count++
 if stamp < item.First { item.First=stamp }
 if stamp > item.Last { item.Last=stamp }
 groups[fp]=item
 return nil
}

// Bound each engine admission to a day/identity shard, then release the
// engine before the next slice. A failed slice never contributes counts.
func (s *Store) errorClusterSlice(ctx context.Context, m Manifest, d logDayRange, parts, bucket int) (map[string]errorCluster, int64, int64, error) {
 groups:=map[string]errorCluster{}
 var total, missing int64
 e:=s.readCountSlice(ctx,func(work context.Context,db *sql.DB) error {
  base:=s.projectedRelation(m,"common",d.start,d.end,false,parts,bucket,"type,created_at,detail")
  rows,e:=db.QueryContext(work,"SELECT coalesce(json_extract_string(detail,'$.content'),''),created_at FROM "+base+" WHERE type=5 AND created_at>=? AND created_at<?",d.start,d.end)
  if e!=nil{return e}
  defer rows.Close()
  for rows.Next(){
   var raw string;var stamp int64
   if e=rows.Scan(&raw,&stamp);e!=nil{return e}
   total++
   if strings.TrimSpace(raw)==""{missing++;continue}
   if e=addErrorCluster(groups,raw,stamp);e!=nil{return e}
  }
  return rows.Err()
 })
 return groups,total,missing,e
}

func (s *Server) startErrorClusters(w http.ResponseWriter,r *http.Request) {
 if !s.authenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 g:=s.errLogs
 if g==nil||s.opt.Mode!="mirror"{fail(w,409,"ERROR_GOVERNANCE_UNAVAILABLE");return}
 var body struct{Start int64 `json:"start"`;End int64 `json:"end"`}
 if decode(w,r,&body)!=nil||!validErrorWindow(body.Start,body.End){fail(w,400,"ERROR_GOVERNANCE_INVALID_WINDOW");return}
 if !s.opt.Source.IncludeText{fail(w,409,"ERROR_CLUSTER_TEXT_DISABLED");return}
 m:=s.store.Current()
 if m.ID==""||body.Start<m.CoverageStart||body.End>m.DataAsOf{fail(w,409,"ERROR_CLUSTER_NOT_COVERED");return}
 days:=logDays(m,Query{Category:"common",Start:body.Start,End:body.End})
 g.mu.Lock()
 defer g.mu.Unlock()
 if g.cluster.State=="running"{fail(w,409,"ERROR_CLUSTER_BUSY");return}
 g.cluster=errorClusterView{State:"running",Start:body.Start,End:body.End,Snapshot:m.ID,DaysTotal:len(days),Items:[]errorCluster{}}
 release:=s.store.beginGCScope(m.ID)
 go func(){
  defer release()
  ctx,cancel:=context.WithTimeout(s.jobContext,15*time.Minute);defer cancel()
  groups:=map[string]errorCluster{}
  var total,missing int64
  var runErr error
  merge:=func(other map[string]errorCluster)error{
   for key,item:=range other{
    old,ok:=groups[key]
    if !ok{if len(groups)>=errorClusterGroupLimit{return errErrorClusterCardinality};groups[key]=item;continue}
    old.Count+=item.Count
    if item.First<old.First{old.First=item.First}
    if item.Last>old.Last{old.Last=item.Last}
    groups[key]=old
   }
   return nil
  }
  var slice func(logDayRange,int,int)error
  slice=func(d logDayRange,parts,bucket int)error{
   group,n,miss,e:=s.store.errorClusterSlice(ctx,m,d,parts,bucket)
   if e!=nil{
    if ctx.Err()!=nil||parts>=maxLogCountSegments||(!errors.Is(e,context.DeadlineExceeded)&&!resourceRetryable(e)){return e}
    if e=slice(d,parts*2,bucket);e!=nil{return e}
    return slice(d,parts*2,bucket+parts)
   }
   if e=merge(group);e!=nil{return e};total+=n;missing+=miss
   return nil
  }
  for i,d:=range days{
   // Start with bounded identity shards, especially for dense days.
   for bucket:=0;bucket<8;bucket++{if runErr=slice(d,8,bucket);runErr!=nil{break}}
   if runErr!=nil{break}
   g.mu.Lock();g.cluster.DaysDone=i+1;g.mu.Unlock()
  }
  g.mu.Lock();defer g.mu.Unlock()
  if runErr!=nil{
   g.cluster.State="failed";g.cluster.Error="ERROR_CLUSTER_QUERY_FAILED"
   if errors.Is(runErr,errErrorClusterCardinality){g.cluster.Error=errErrorClusterCardinality.Error()}
   return
  }
  items:=make([]errorCluster,0,len(groups))
  for _,item:=range groups{items=append(items,item)}
  sort.Slice(items,func(i,j int)bool{if items[i].Count!=items[j].Count{return items[i].Count>items[j].Count};return items[i].Fingerprint<items[j].Fingerprint})
  g.cluster.State="ready";g.cluster.Total=total;g.cluster.Missing=missing;g.cluster.Groups=len(items)
  if len(items)>100{items=items[:100]}
  g.cluster.Items=items
 }()
 writeJSON(w,202,g.cluster)
}
