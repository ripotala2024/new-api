package mirror

import (
 "context"
 "database/sql"
 "errors"
 "net/http"
 "sort"
 "strconv"
 "strings"
 "time"
)
const filterOptionLimit=30
func filterOptionField(field string)bool{return field=="group_name"||field=="model_name"||field=="token_name"}
type filterOptionsResult struct{
 Items []string `json:"items"`
 Complete bool `json:"complete"`
 SnapshotID string `json:"snapshot_id"`
}
func(s *Store) filterOptions(ctx context.Context,m Manifest,q Query,field,term string)(out filterOptionsResult,err error){
 out=filterOptionsResult{Items:[]string{},SnapshotID:m.ID,Complete:true}
 if !filterOptionField(field)||len(term)>256||q.Category!="common"||q.Start>=q.End{return out,errors.New("invalid filter suggestion")}
 seen:=map[string]bool{}
 err=s.Read(ctx,func(db *sql.DB)error{
  for i,d:=range logDays(m,q){
   if i>=60{out.Complete=false;break}
   if e:=ctx.Err();e!=nil{return e}
   base:=s.projectedRelation(m,"common",d.start,d.end,false,1,0,"created_at,"+field)
   rows,e:=db.QueryContext(ctx,"SELECT DISTINCT "+field+" FROM "+base+" WHERE created_at>=? AND created_at<? AND "+field+"<>'' AND contains(lower("+field+"),lower(?)) ORDER BY "+field+" LIMIT 31",d.start,d.end,term)
   if e!=nil{return e}
   for rows.Next(){var item string;if e=rows.Scan(&item);e!=nil{rows.Close();return e};if len(item)<=512&&!seen[item]{seen[item]=true;out.Items=append(out.Items,item)}}
   e=rows.Err();rows.Close();if e!=nil{return e}
   if len(out.Items)>=filterOptionLimit{out.Complete=false;break}
  }
  return nil
 })
 sort.Slice(out.Items,func(i,j int)bool{a,b:=strings.ToLower(out.Items[i]),strings.ToLower(out.Items[j]);if a==b{return out.Items[i]<out.Items[j]};return a<b})
 if len(out.Items)>filterOptionLimit{out.Items=out.Items[:filterOptionLimit]}
 return
}
func(s *Server) filterSuggestions(w http.ResponseWriter,r *http.Request){
 values:=r.URL.Query();field,term:=values.Get("field"),values.Get("keyword")
 start,e1:=strconv.ParseInt(values.Get("start"),10,64);end,e2:=strconv.ParseInt(values.Get("end"),10,64)
 if !filterOptionField(field)||len(term)>256||e1!=nil||e2!=nil||start<946684800||end>4102444800||end<=start||end-start>366*86400{fail(w,400,"INVALID_QUERY");return}
 m:=s.store.Current()
 if m.ID==""||customerMaintenance(s.syncer.Status()){fail(w,409,"SYNC_BUSY");return}
 if start<m.CoverageStart{start=m.CoverageStart};if end>m.DataAsOf{end=m.DataAsOf}
 if end<=start{writeJSON(w,200,filterOptionsResult{Items:[]string{},SnapshotID:m.ID});return}
 ctx,cancel:=context.WithTimeout(r.Context(),4*time.Second);defer cancel()
 defer s.jobs.beginForeground()()
 result,e:=s.store.filterOptions(ctx,m,Query{Category:"common",Start:start,End:end},field,term)
 if e!=nil{fail(w,503,"QUERY_FAILED_OR_BUDGET_EXCEEDED");return}
 writeJSON(w,200,result)
}
