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
func filterOptionField(field string)bool{return field=="group_name"||field=="model_name"||field=="token_name"||field=="user_id"||field=="token_id"||field=="channel_id"}
func filterOptionCategory(category,field string)bool{return category=="common"||field=="channel_id"&&(category=="drawing"||category=="task")}
type filterChoice struct{Value string `json:"value"`; Label string `json:"label"`}
type filterOptionsResult struct{
 Choices []filterChoice `json:"choices,omitempty"`
 Items []string `json:"items"`
 Complete bool `json:"complete"`
 SnapshotID string `json:"snapshot_id"`
}
func(s *Store) filterOptions(ctx context.Context,m Manifest,q Query,field,term string)(out filterOptionsResult,err error){
 out=filterOptionsResult{Items:[]string{},SnapshotID:m.ID,Complete:true}
 if !filterOptionField(field)||len(term)>256||!filterOptionCategory(q.Category,field)||q.Start>=q.End{return out,errors.New("invalid filter suggestion")}
 timeColumn:="created_at";if q.Category!="common"{timeColumn="submit_time"}
 seen:=map[string]bool{}
 nameColumn:=map[string]string{"user_id":"username","token_id":"token_name","channel_id":"channel_name"}[field]
 err=s.ReadContext(ctx,func(ctx context.Context,db *sql.DB)error{
  for i,d:=range logDays(m,q){
   if i>=60{out.Complete=false;break}
   if e:=ctx.Err();e!=nil{return e}
   projection:=timeColumn+","+field
   if nameColumn!=""{projection+=","+nameColumn}
   base:=s.projectedRelation(m,q.Category,d.start,d.end,false,1,0,projection)
   query:="SELECT DISTINCT "+field+" FROM "+base+" WHERE "+timeColumn+">=? AND "+timeColumn+"<? AND "+field+"<>'' AND contains(lower("+field+"),lower(?)) ORDER BY "+field+" LIMIT 31"
   args:=[]any{d.start,d.end,term}
   if nameColumn!=""{
    query="SELECT CAST("+field+" AS VARCHAR),coalesce(max("+nameColumn+"),'') FROM "+base+" WHERE "+timeColumn+">=? AND "+timeColumn+"<? AND "+field+">0 AND (contains(lower(coalesce("+nameColumn+",'')),lower(?)) OR contains(CAST("+field+" AS VARCHAR),?)) GROUP BY "+field+" ORDER BY "+field+" LIMIT 31"
    args=append(args,term)
   }
   rows,e:=db.QueryContext(ctx,query,args...);if e!=nil{return e}
   for rows.Next(){
    var value,label string
    if nameColumn!=""{e=rows.Scan(&value,&label)}else{e=rows.Scan(&value)}
    if e!=nil{rows.Close();return e}
    if len(value)>512||seen[value]{continue};seen[value]=true
    if nameColumn==""{out.Items=append(out.Items,value)}else{
     if label==""{label="ID "+value}else{label+=" · ID "+value}
     out.Choices=append(out.Choices,filterChoice{Value:value,Label:label})
    }
   }
   e=rows.Err();rows.Close();if e!=nil{return e}
   if len(out.Items)+len(out.Choices)>=filterOptionLimit{out.Complete=false;break}
  }
  return nil
 })
 sort.Slice(out.Items,func(i,j int)bool{a,b:=strings.ToLower(out.Items[i]),strings.ToLower(out.Items[j]);if a==b{return out.Items[i]<out.Items[j]};return a<b})
 if len(out.Items)>filterOptionLimit{out.Items=out.Items[:filterOptionLimit]}
 sort.Slice(out.Choices,func(i,j int)bool{return out.Choices[i].Label<out.Choices[j].Label})
 if len(out.Choices)>filterOptionLimit{out.Choices=out.Choices[:filterOptionLimit]}
 return
}
func(s *Server) filterSuggestions(w http.ResponseWriter,r *http.Request){
 values:=r.URL.Query();field,term:=values.Get("field"),values.Get("keyword")
 category:=values.Get("category");if category==""{category="common"}
 start,e1:=strconv.ParseInt(values.Get("start"),10,64);end,e2:=strconv.ParseInt(values.Get("end"),10,64)
 if !filterOptionField(field)||!filterOptionCategory(category,field)||len(term)>256||e1!=nil||e2!=nil||start<946684800||end>4102444800||end<=start||end-start>366*86400{fail(w,400,"INVALID_QUERY");return}
 m:=s.store.Current()
 if m.ID==""||customerMaintenance(s.syncer.Status()){fail(w,409,"SYNC_BUSY");return}
 if start<m.CoverageStart{start=m.CoverageStart};if end>m.DataAsOf{end=m.DataAsOf}
 if end<=start{writeJSON(w,200,filterOptionsResult{Items:[]string{},SnapshotID:m.ID});return}
 ctx,cancel:=context.WithTimeout(r.Context(),4*time.Second);defer cancel()
 defer s.jobs.beginForeground()()
 result,e:=s.store.filterOptions(ctx,m,Query{Category:category,Start:start,End:end},field,term)
 if e!=nil{fail(w,503,"QUERY_FAILED_OR_BUDGET_EXCEEDED");return}
 writeJSON(w,200,result)
}
