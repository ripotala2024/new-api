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

func filterOptionField(field string)bool{
 switch field{
 case "group_name","model_name","token_name","user_id","token_id","channel_id",
  "login_method","mj_id","task_id","platform","status","action":
  return true
 }
 return false
}

func filterOptionCategory(category,field string)bool{
 switch category{
 case "common":
  return field=="group_name"||field=="model_name"||field=="token_name"||field=="user_id"||field=="token_id"||field=="channel_id"
 case "login":
  return field=="user_id"||field=="login_method"
 case "drawing":
  return field=="user_id"||field=="channel_id"||field=="mj_id"||field=="status"||field=="action"
 case "task":
  return field=="user_id"||field=="channel_id"||field=="task_id"||field=="platform"||field=="status"||field=="action"
 }
 return false
}

type filterChoice struct{Value string `json:"value"`; Label string `json:"label"`}
type filterOptionsResult struct{
 Choices []filterChoice `json:"choices,omitempty"`
 Items []string `json:"items"`
 Complete bool `json:"complete"`
 SnapshotID string `json:"snapshot_id"`
}

func filterOptionTermAllowed(field,term string)bool{
 term=strings.TrimSpace(term)
 if field=="mj_id"||field=="task_id"{return len([]rune(term))>=2}
 return true
}

func escapeFilterOptionLike(value string)string{
 return strings.NewReplacer("!","!!","%","!%","_","!_").Replace(value)
}

// pgFilterOptions reads small dimension tables directly from the read-only source.
// It deliberately does not constrain by the analytics time window: the selected
// ID/name is still applied to the pinned DuckDB snapshot by the main query.
func(s Source) pgFilterOptions(ctx context.Context,category,field,term string)(out filterOptionsResult,err error){
 out=filterOptionsResult{Items:[]string{},Complete:true}
 term=strings.TrimSpace(term)
 if !filterOptionField(field)||!filterOptionCategory(category,field)||len(term)>256{return out,errors.New("invalid filter suggestion")}
 term=strings.TrimSpace(term)
 highCard:=field=="mj_id"||field=="task_id"
 if !filterOptionTermAllowed(field,term){return out,nil}
 pattern:="%"+escapeFilterOptionLike(term)+"%"
 if highCard{pattern=escapeFilterOptionLike(term)+"%"}
 idPattern:="%"+escapeFilterOptionLike(term)+"%"
 choice:=field=="user_id"||field=="token_id"||field=="channel_id"
 var query string
 var args []any
 switch field{
 case "user_id":
  query=`SELECT id,coalesce(nullif(display_name,''),username) FROM public.users WHERE (username ILIKE $1 ESCAPE '!' OR display_name ILIKE $1 ESCAPE '!' OR CAST(id AS text) LIKE $2 ESCAPE '!') ORDER BY lower(username),id LIMIT 31`
  args=[]any{pattern,idPattern}
 case "token_id":
  query=`SELECT id,name FROM public.tokens WHERE (name ILIKE $1 ESCAPE '!' OR CAST(id AS text) LIKE $2 ESCAPE '!') ORDER BY lower(name),id LIMIT 31`
  args=[]any{pattern,idPattern}
 case "channel_id":
  query=`SELECT id,name FROM public.channels WHERE (name ILIKE $1 ESCAPE '!' OR CAST(id AS text) LIKE $2 ESCAPE '!') ORDER BY lower(name),id LIMIT 31`
  args=[]any{pattern,idPattern}
 case "token_name":
  query=`SELECT DISTINCT name FROM public.tokens WHERE coalesce(name,'')<>'' AND name ILIKE $1 ESCAPE '!' ORDER BY name LIMIT 31`
  args=[]any{pattern}
 case "model_name":
  query=`SELECT DISTINCT model_name FROM public.models WHERE coalesce(model_name,'')<>'' AND model_name ILIKE $1 ESCAPE '!' ORDER BY model_name LIMIT 31`
  args=[]any{pattern}
 case "group_name":
  query=`SELECT value FROM (SELECT trim(coalesce("group",'')) AS value FROM public.users UNION SELECT trim(coalesce("group",'')) AS value FROM public.tokens UNION SELECT trim(coalesce("group",'')) AS value FROM public.channels UNION SELECT trim(a."group") AS value FROM public.abilities a UNION SELECT trim(jsonb_array_elements_text(CASE WHEN left(ltrim(t.groups),1)='[' THEN t.groups::jsonb ELSE '[]'::jsonb END)) AS value FROM public.tokens t) groups WHERE value<>'' AND value ILIKE $1 ESCAPE '!' ORDER BY value LIMIT 31`
  args=[]any{pattern}
 default:
  table:=""
  switch category {
  case "login":
   if field=="login_method" { table="login_logs" }
  case "drawing":
   if field=="mj_id"||field=="status"||field=="action" { table="midjourneys" }
  case "task":
   if field=="task_id"||field=="platform"||field=="status"||field=="action" { table="tasks" }
  }
  if table=="" {return out,errors.New("unsupported PG filter field")}
  query="SELECT DISTINCT "+field+" FROM public."+table+" WHERE coalesce("+field+",'')<>'' AND "+field+" ILIKE $1 ESCAPE '!' ORDER BY "+field+" LIMIT 31"
  args=[]any{pattern}
 }
 conn,e:=s.connect(ctx);if e!=nil{return out,e};defer conn.Close(context.Background())
 rows,e:=conn.Query(ctx,query,args...);if e!=nil{return out,e};defer rows.Close()
 for rows.Next(){
  if choice{
   var id int64;var label string
   if e=rows.Scan(&id,&label);e!=nil{return out,e}
   value:=strconv.FormatInt(id,10);if label==""{label="ID "+value}else{label+=" · ID "+value}
   out.Choices=append(out.Choices,filterChoice{Value:value,Label:label})
  }else{
   var value string;if e=rows.Scan(&value);e!=nil{return out,e}
   if value!=""{out.Items=append(out.Items,value)}
  }
 }
 if e=rows.Err();e!=nil{return out,e}
 if len(out.Items)+len(out.Choices)>=filterOptionLimit{out.Complete=false}
 if len(out.Items)>filterOptionLimit{out.Items=out.Items[:filterOptionLimit]}
 if len(out.Choices)>filterOptionLimit{out.Choices=out.Choices[:filterOptionLimit]}
 return out,nil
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
 // Dimension candidates are read from PG and cached separately from DuckDB
 // query results. A failure falls through to the old snapshot-backed path.
 if s.opt.Mode=="mirror"&&s.opt.Source.DSN!=""{
  identity,ie:=s.opt.Source.Identity()
  if ie==nil{
   load:=func(ctx context.Context)(filterOptionsResult,error){return s.opt.Source.pgFilterOptions(ctx,category,field,term)}
   var result filterOptionsResult
   var pe error
   ctx,cancel:=context.WithTimeout(r.Context(),2*time.Second);defer cancel()
   if s.cache!=nil{result,pe=s.cache.FilterOptions(ctx,identity,category,field,term,load)}else{result,pe=load(ctx)}
   if pe==nil{result.SnapshotID=m.ID;writeJSON(w,200,result);return}
  }
 }
 ctx,cancel:=context.WithTimeout(r.Context(),4*time.Second);defer cancel()
 defer s.jobs.beginForeground()()
 result,e:=s.store.filterOptions(ctx,m,Query{Category:category,Start:start,End:end},field,term)
 if e!=nil{fail(w,503,"QUERY_FAILED_OR_BUDGET_EXCEEDED");return}
 writeJSON(w,200,result)
}
