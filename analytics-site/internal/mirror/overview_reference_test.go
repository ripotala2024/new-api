package mirror
import("context";"database/sql";"errors";"fmt";"strconv";"strings")
func(s *Store) statisticsReference(ctx context.Context,m Manifest,q Query)(out Record,err error){
 if q.Category!="common"{return nil,errors.New("common logs required")}
 err=s.Read(ctx,func(db *sql.DB)error{
  if e:=s.statWindow(ctx,db,m,q);e!=nil{return e}
  typ:=2;if v:=q.Filters["type"];v!=""&&v!="0"{n,e:=strconv.Atoi(v);if e!=nil||n<1||n>6{return errors.New("invalid type")};typ=n}
  cond:=fmt.Sprintf("type=%d",typ);if q.Filters["stream_status"]=="error"{cond+=" AND stream_error=TRUE"}
  parts:=[]string{}
  for _,k:=range []string{"quota","prompt_tokens","completion_tokens","cache_tokens","cache_creation_tokens"}{parts=append(parts,"CAST(coalesce(sum("+k+") FILTER(WHERE "+cond+"),0) AS BIGINT) AS "+k)}
  parts=append(parts,cacheUsageSums(" FILTER(WHERE "+cond+")"))
  parts=append(parts,"count(DISTINCT request_key) FILTER(WHERE type IN(2,5)) AS total","count(*) FILTER(WHERE type=2) AS success_count","count(DISTINCT request_key) FILTER(WHERE type=5) AS failed_count","count(*) FILTER(WHERE type NOT IN(2,5)) AS unknown_count","count(*) FILTER(WHERE type=2 AND is_stream AND stream_error) AS stream_error_count")
  for _,v:=range []struct{col,name,extra string}{{"use_time","use_time",""},{"frt_ms","frt"," AND is_stream"}}{
   for _,agg:=range []string{"avg","min","max"}{parts=append(parts,fmt.Sprintf("%s(%s) FILTER(WHERE %s%s) AS %s_%s",agg,v.col,cond,v.extra,v.name,agg))}
   for _,pct:=range []int{50,95,99}{parts=append(parts,fmt.Sprintf("quantile_cont(%s,%.2f) FILTER(WHERE %s%s) AS %s_p%d",v.col,float64(pct)/100,cond,v.extra,v.name,pct))}
  }
  rows,e:=selectRecords(ctx,db,"SELECT "+strings.Join(parts,",")+" FROM "+cacheUsageRows("(SELECT * FROM stat_window)"),1);if e!=nil{return e};out=rows[0];applyCacheRates(out)
  codes,e:=selectRecords(ctx,db,"SELECT status_code AS code,count(DISTINCT request_key) AS count FROM stat_window WHERE type=5 AND status_code IS NOT NULL GROUP BY status_code ORDER BY count DESC,code LIMIT 5",5);if e!=nil{return e};out["error_codes"]=codes
  recent:=commonFilters(q,true);recent.Start=m.DataAsOf-60;recent.End=m.DataAsOf;recent.Filters["type"]=strconv.Itoa(typ)
  p,e:=plan(recent);if e!=nil{return e};rpm,e:=selectRecords(ctx,db,"SELECT count(*) AS rpm,CAST(coalesce(sum(prompt_tokens+completion_tokens),0) AS BIGINT) AS tpm FROM "+s.relation(m,"common",recent.Start,recent.End,false)+" WHERE "+p.Predicate,1,p.Args...);if e!=nil{return e};out["rpm"]=rpm[0]["rpm"];out["tpm"]=rpm[0]["tpm"]
  for _,h:=range []struct{name,col,extra string;bounds []int}{{"use_time_hist","use_time","",[]int{1,2,4,8,16,32,64}},{"frt_hist","frt_ms"," AND is_stream",[]int{100,200,500,1000,2000,5000,10000}}}{
   bins:=[]string{};for i:=0;i<=len(h.bounds);i++{c:=cond+h.extra+" AND "+h.col+" IS NOT NULL";if i>0{c+=fmt.Sprintf(" AND %s >= %d",h.col,h.bounds[i-1])};if i<len(h.bounds){c+=fmt.Sprintf(" AND %s < %d",h.col,h.bounds[i])};bins=append(bins,fmt.Sprintf("count(*) FILTER(WHERE %s) AS b%d",c,i))}
   rr,e:=selectRecords(ctx,db,"SELECT "+strings.Join(bins,",")+" FROM stat_window",1);if e!=nil{return e};v:=[]int64{};for i:=0;i<=len(h.bounds);i++{v=append(v,intValue(rr[0][fmt.Sprintf("b%d",i)]))};out[h.name]=v
  }
  out["metric_contract"]="mirror-test-v1; site-isolated requests; parity pending";return nil
 });return out,err
}
