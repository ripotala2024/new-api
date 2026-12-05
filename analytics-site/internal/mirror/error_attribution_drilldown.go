package mirror

import (
 "context"
 "database/sql"
 "encoding/json"
 "errors"
 "fmt"
 "net/http"
 "sort"
 "strconv"
 "strings"
 "time"
)

const errorDrillOperation="error-drilldown"
const errorDrillGroupLimit=100000
const errorDrillTop=100

type errorDrillRequest struct{
 OverviewID string `json:"overview_id"`
 SnapshotID string `json:"snapshot_id"`
 Code string `json:"code"`
 Start int64 `json:"start"`
 End int64 `json:"end"`
}
type errorDrillItem struct{
 Site string `json:"site"`
 ID string `json:"id"`
 Name string `json:"name"`
 Count int64 `json:"count"`
}
type errorDrillDimension struct{
 Items []errorDrillItem `json:"items"`
 Groups int `json:"groups"`
 Other int64 `json:"other"`
}
type errorDrillResult struct{
 errorDrillRequest
 Total int64 `json:"total"`
 Users errorDrillDimension `json:"users"`
 Tokens errorDrillDimension `json:"tokens"`
 Channels errorDrillDimension `json:"channels"`
}
type errorDrillKey struct{Dimension,Site string;ID int64}
type errorDrillAggregate struct{Name string;Count int64}

// Bind the requested interval to the visible chart. Both full-window and
// exactly clipped single-bucket drilldowns are supported, not arbitrary SQL.
func validateErrorDrill(v errorAttributionView,r errorDrillRequest)(int64,bool){
 if v.State!="ready"||v.ID==""||r.OverviewID!=v.ID||r.SnapshotID!=v.SnapshotID||
 r.Start<v.Start||r.End>v.End||r.End<=r.Start||v.BucketSeconds<=0{return 0,false}
 if r.Code!=""&&!validErrorAlertTarget("status",r.Code){return 0,false}
 if r.Start!=v.Start||r.End!=v.End{
  stamp:=r.Start/v.BucketSeconds*v.BucketSeconds
  if r.Start!=max(stamp,v.Start)||r.End!=min(stamp+v.BucketSeconds,v.End){return 0,false}
 }
 var count int64
 for _,row:=range v.Buckets{
  if (r.Code==""||row.Code==r.Code)&&row.Stamp<r.End&&row.Stamp+v.BucketSeconds>r.Start{count+=row.Count}
 }
 return count,true
}

// Use the identical latest-revision selection and HTTP classification
// expression as overview/alerts. Aggregate by source site + stable numeric
// identity, not display name; missing IDs stay explicitly unattributed.
func(s *Store) scanErrorDrillShard(ctx context.Context,m Manifest,shard errorLocalShard,code string)(map[errorDrillKey]errorDrillAggregate,error){
 out:=map[errorDrillKey]errorDrillAggregate{}
 err:=s.readCountSlice(ctx,func(work context.Context,db *sql.DB)error{
  d:=shard.Range
  base:=s.errorAttributionRelationWithProjection(m,d,shard.Parts,shard.Bucket,
   "created_at,type,status_code,detail,site,user_id,username,token_id,token_name,channel_id,channel_name")
  args:=[]any{d.start,d.end}
  q:="WITH matched AS MATERIALIZED (SELECT site,user_id,username,token_id,token_name,channel_id,channel_name FROM "+base+" WHERE type=5 AND created_at>=? AND created_at<?"
  if code!=""{q+=" AND ("+errorAttributionCode+")=?";args=append(args,code)}
  q+=") "
  parts:=[]string{}
  for _,d:=range []struct{kind,id,name string}{{"user","user_id","username"},{"token","token_id","token_name"},{"channel","channel_id","channel_name"}}{
   // Names are labels only. Never expose token secrets or split an ID
   // into multiple groups because its name changed historically.
   parts=append(parts,"SELECT '"+d.kind+"' AS dimension,site,greatest(coalesce("+d.id+",0),0) AS ident,max(left(coalesce("+d.name+",''),256)) AS name,count(*) AS n FROM matched GROUP BY site,ident")
  }
  q+=strings.Join(parts," UNION ALL ")+" LIMIT "+strconv.Itoa(errorDrillGroupLimit+1)
  rows,e:=db.QueryContext(work,q,args...);if e!=nil{return e};defer rows.Close()
  for rows.Next(){
   var key errorDrillKey;var value errorDrillAggregate
   if e=rows.Scan(&key.Dimension,&key.Site,&key.ID,&value.Name,&value.Count);e!=nil{return e}
   if key.ID==0{value.Name=""}
   out[key]=value
   if len(out)>errorDrillGroupLimit{return errors.New("response row budget exceeded")}
  }
  return rows.Err()
 })
 return out,err
}
func(s *Store) errorAttributionDrill(ctx context.Context,m Manifest,r errorDrillRequest)(errorDrillResult,error){
 result:=errorDrillResult{errorDrillRequest:r}
 shards:=errorLocalShards(m,errorClusterView{Start:r.Start,End:r.End})
 merged:=map[errorDrillKey]errorDrillAggregate{}
 reportQueryPhase(ctx,"error_drilldown",0,len(shards))
 for i,shard:=range shards{
  if e:=ctx.Err();e!=nil{return result,e}
  values,e:=s.scanErrorDrillShard(ctx,m,shard,r.Code);if e!=nil{return result,e}
  for key,v:=range values{
   old,exists:=merged[key]
   if !exists&&len(merged)>=errorDrillGroupLimit{return result,errors.New("response row budget exceeded")}
   old.Count+=v.Count
   if v.Name>old.Name{old.Name=v.Name}
   merged[key]=old
  }
  reportQueryPhase(ctx,"error_drilldown",i+1,len(shards))
 }
 var totals [3]int64
 for i,dim:=range []struct{kind string;target *errorDrillDimension}{{"user",&result.Users},{"token",&result.Tokens},{"channel",&result.Channels}}{
  items:=[]errorDrillItem{}
  for key,v:=range merged{
   if key.Dimension!=dim.kind{continue}
   totals[i]+=v.Count
   items=append(items,errorDrillItem{Site:key.Site,ID:strconv.FormatInt(key.ID,10),Name:v.Name,Count:v.Count})
  }
  sort.Slice(items,func(i,j int)bool{
   a,b:=items[i],items[j];if a.Count!=b.Count{return a.Count>b.Count};if a.Site!=b.Site{return a.Site<b.Site};return a.ID<b.ID
  })
  dim.target.Groups=len(items)
  if len(items)>errorDrillTop{items=items[:errorDrillTop]}
  dim.target.Items=items
  shown:=int64(0);for _,v:=range items{shown+=v.Count}
  dim.target.Other=totals[i]-shown
 }
 if totals[0]!=totals[1]||totals[0]!=totals[2]{return result,errors.New("error drilldown aggregate mismatch")}
 result.Total=totals[0]
 return result,nil
}

func(s *Server) startErrorDrilldown(w http.ResponseWriter,r *http.Request){
 if !s.errorGovernanceAuthenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 a:=s.errorAttribution
 if a==nil||s.store==nil||s.jobs==nil||s.activationBlocked(){fail(w,409,"ERROR_GOVERNANCE_UNAVAILABLE");return}
 var b errorDrillRequest
 if decode(w,r,&b)!=nil||!validPGMaintenanceID(b.OverviewID)||b.SnapshotID==""||b.SnapshotID=="latest"{fail(w,400,"ERROR_DRILLDOWN_INVALID");return}
 a.mu.Lock();view:=a.view;a.mu.Unlock()
 expected,ok:=validateErrorDrill(view,b)
 if !ok{fail(w,409,"ERROR_DRILLDOWN_CHANGED");return}
 release:=s.store.beginGCScope(b.SnapshotID);defer release()
 m,e:=s.store.Version(b.SnapshotID)
 if e!=nil||m.ID!=b.SnapshotID||m.Bulk!=nil||b.Start<m.CoverageStart||b.End>m.DataAsOf{fail(w,409,"SNAPSHOT_EXPIRED");return}
 key:=fmt.Sprintf("error-drilldown:%s:%s:%d:%d:%s",m.ID,b.OverviewID,b.Start,b.End,b.Code)
 job,e:=s.jobs.StartWaiting(s.jobContext,key,errorDrillOperation,m.ID,5*time.Minute,func(ctx context.Context)(json.RawMessage,error){
  if e:=s.waitAdminMaintenance(ctx);e!=nil{return nil,e}
  result,e:=s.store.errorAttributionDrill(ctx,m,b);if e!=nil{return nil,e}
  if result.Total!=expected{return nil,errors.New("error drilldown chart count mismatch")}
  return json.Marshal(result)
 })
 if e!=nil{fail(w,429,"QUERY_QUEUE_FULL");return}
 writeJSON(w,202,job)
}
func(s *Server) errorDrilldownJob(w http.ResponseWriter,r *http.Request){
 if !s.errorGovernanceAuthenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 id:=r.PathValue("job");waiter:=r.URL.Query().Get("waiter_id")
 if !validPGMaintenanceID(id)||!validPGMaintenanceID(waiter){fail(w,400,"ERROR_DRILLDOWN_INVALID");return}
 meta,ok:=s.jobs.Get(id,false)
 if !ok||meta.Operation!=errorDrillOperation{fail(w,404,"QUERY_JOB_EXPIRED");return}
 job,ok:=s.jobs.Poll(id,waiter)
 if !ok{fail(w,404,"QUERY_JOB_EXPIRED");return}
 writeJSON(w,200,job)
}
func(s *Server) releaseErrorDrilldown(w http.ResponseWriter,r *http.Request){
 if !s.errorGovernanceAuthenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 var body struct{WaiterID string `json:"waiter_id"`}
 id:=r.PathValue("job")
 if decode(w,r,&body)!=nil||!validPGMaintenanceID(id)||!validPGMaintenanceID(body.WaiterID){fail(w,400,"ERROR_DRILLDOWN_INVALID");return}
 if meta,ok:=s.jobs.Get(id,false);ok&&meta.Operation==errorDrillOperation{s.jobs.Release(id,body.WaiterID)}
 writeJSON(w,200,map[string]bool{"released":true})
}

func embeddedErrorDrilldownRouteAllowed(r *http.Request)bool{
 prefix:=apiPrefix+"/admin/error-governance/drilldown"
 if r.Method==http.MethodPost&&r.URL.Path==prefix{return true}
 if !strings.HasPrefix(r.URL.Path,prefix+"/"){return false}
 parts:=strings.Split(strings.TrimPrefix(r.URL.Path,prefix+"/"),"/")
 if !validPGMaintenanceID(parts[0]){return false}
 return r.Method==http.MethodGet&&len(parts)==1||r.Method==http.MethodPost&&len(parts)==2&&parts[1]=="release"
}
