package mirror
// Isolated benchmark reference; not called from the online query path.
import("context";"database/sql";"encoding/base64";"encoding/json";"errors")
func(s *Store) referenceList(ctx context.Context,m Manifest,q Query,limit int,after string)(out LogPage,err error){
 if limit<1||limit>200{return out,errors.New("invalid page size")}
 p,err:=plan(q);if err!=nil{return out,err};cur,err:=parseCursor(after);if err!=nil{return out,err}
 err=s.ReadContext(ctx,func(ctx context.Context,db *sql.DB)error{
  base:=s.relation(m,q.Category,q.Start,q.End,false)
  if e:=db.QueryRowContext(ctx,"SELECT count(*) FROM "+base+" WHERE "+p.Predicate,p.Args...).Scan(&out.Total);e!=nil{return e}
  pred:=p.Predicate;args:=append([]any{},p.Args...)
  if cur.ID>0{if q.Category=="common"||q.Category=="login"{pred+=" AND (created_at,id,site,source_id)<(?,?,?,?)";args=append(args,cur.CreatedAt,cur.ID,cur.Site,cur.SourceID)}else{pred+=" AND (id,site,source_id)<(?,?,?)";args=append(args,cur.ID,cur.Site,cur.SourceID)}}
  // Only the bounded log-list page gets detail metadata, not the
  // statistics/ranking projection or the existing CSV export contract.
  projection:=listColumns
  withClient:=q.Category=="common"||q.Category=="login"
  if withClient{projection+=",detail"}
  rows,e:=selectRecords(ctx,db,"SELECT "+projection+" FROM "+base+" WHERE "+pred+" ORDER BY "+p.Order+",site DESC,source_id DESC LIMIT ?",limit+1,append(args,limit+1)...)
  if e!=nil{return e}
  if len(rows)>limit{rows=rows[:limit];r:=rows[len(rows)-1];b,_:=json.Marshal(pageCursor{intValue(r["id"]),intValue(r["created_at"]),textValue(r["site"]),intValue(r["source_id"])});out.NextCursor=base64.RawURLEncoding.EncodeToString(b)}
  if withClient{for _,row:=range rows{
   d:=detailFields(row)
   for _,key:=range clientDetailKeys{if v,ok:=d[key].(string);ok&&v!=""{row[key]=v}}
   for _,key:=range []string{"usage_backfill_status","error_type","error_code"}{if v,ok:=d[key].(string);ok&&v!=""{row[key]=v}}
   delete(row,"detail")
  }}
  out.Items=rows;out.TotalKnown=true;return nil
 });return out,err
}
