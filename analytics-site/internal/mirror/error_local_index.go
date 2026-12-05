package mirror

import (
 "context"
 "database/sql"
 "encoding/binary"
 "errors"
 "io"
 "os"
 "path/filepath"
 "strings"
 "time"
 "unicode/utf8"

 "github.com/jackc/pgx/v5"
)

// This derived catalog is private to analytics-site. The ordinary mirror
// stores only two internal diagnostic keys in existing detail JSON; old
// snapshots can be read unchanged. Full log text remains opt-in.
const errorLabelKey="_error_governance_fp_v1"
const errorCleanableKey="_error_governance_cleanable_v1"
const errorLabelMaxBytes=512
const errorCatalogMaxBytes int64=2*1024*1024*1024
const errorCatalogMaxRows int64=10_000_000

func archivedErrorMetadata(raw string,complete bool)(string,bool){
 if !complete{return "",false}
 label,clean:=errorDisplayFingerprint(raw)
 if len(label)>errorLabelMaxBytes{
  cut:=errorLabelMaxBytes-3
  for cut>0&&!utf8.RuneStart(label[cut]){cut--}
  label=label[:cut]+"…";clean=false
 }
 return label,clean
}
func addArchivedErrorMetadata(m map[string]any,r *Row){
 // Source.Pull already projects left(content,8000); equality with that
 // limit is ambiguous. Never make a potentially truncated label deletable.
 label,clean:=archivedErrorMetadata(r.Content,utf8.RuneCountInString(r.Content)<8000&&len(r.Content)<=16000)
 m[errorLabelKey]=label
 m[errorCleanableKey]=clean
}

type errorLocalKey struct{ ID,Stamp int64 }
type errorBackfillKey struct{
 errorLocalKey
 Hash,Site string
 SourceID int64
}
type errorBackfillValue struct{
 Key errorBackfillKey
 Label string
 Cleanable bool
}
type errorPGRow struct{
 Key errorLocalKey
 Content *string
 Site string
 SourceID int64
 TID string
 Relation uint32
}
func errorCatalogPath(dir,source string)(string,error){
 if !validPGMaintenanceSourceID(source){return "",errors.New("ERROR_CLEANUP_SOURCE_CHANGED")}
 return filepath.Join(dir,"error-governance-"+source+".duckdb"),nil
}
func checkErrorCatalog(path string)error{
 if e:=checkFree(filepath.Dir(path));e!=nil{return errors.New("ERROR_CATALOG_DISK_LIMIT")}
 var size int64
 for _,name:=range []string{path,path+".wal"}{
  st,e:=os.Lstat(name)
  if errors.Is(e,os.ErrNotExist){continue}
  if e!=nil||!st.Mode().IsRegular()||st.Mode().Perm()&0077!=0{return errors.New("ERROR_CATALOG_UNSAFE_FILE")}
  size+=st.Size()
 }
 if size>=errorCatalogMaxBytes{return errors.New("ERROR_CATALOG_DISK_LIMIT")}
 return nil
}
// Reuse the existing low-priority DuckDB gate, memory limit, spill budget
// and pressure cancellation. No second ungoverned engine instance.
// Only this governance task can access this local catalog at a time.
func (s *Server) withErrorCatalog(ctx context.Context,path string,write bool,fn func(context.Context,*sql.DB)error)error{
 if e:=checkErrorCatalog(path);e!=nil{return e}
 return s.store.readCountSlice(ctx,func(work context.Context,db *sql.DB)error{
  suffix:=" (READ_ONLY)";if write{suffix=""}
  if _,e:=db.ExecContext(work,"ATTACH "+quote(path)+" AS errorgov"+suffix);e!=nil{return errors.New("ERROR_CATALOG_OPEN_FAILED")}
  // The stable configuration directory is private (0700). Tighten the
  // database and any WAL before allowing another operation to use them.
  if write{
   for _,name:=range []string{path,path+".wal"}{
    if e:=os.Chmod(name,0600);e!=nil&&!errors.Is(e,os.ErrNotExist){return errors.New("ERROR_CATALOG_UNSAFE_FILE")}
   }
  }
  e:=fn(work,db)
  if write{
   // DuckDB may recreate its WAL during writes. Detach before checking
   // the final file and release the ordinary engine admission afterwards.
   if _,closeErr:=db.ExecContext(work,"DETACH errorgov");e==nil{e=closeErr}
   for _,name:=range []string{path,path+".wal"}{
    if chmodErr:=os.Chmod(name,0600);chmodErr!=nil&&!errors.Is(chmodErr,os.ErrNotExist)&&e==nil{e=chmodErr}
   }
  }
  return e
 })
}
func (s *Server) initLocalErrorCatalog(ctx context.Context,path,job string)error{
 return s.withErrorCatalog(ctx,path,true,func(work context.Context,db *sql.DB)error{
  // Derived backfill cache survives scans; scratch candidates belong only
  // to the last scan. No source tables or persistent PG objects.
  tx,e:=db.BeginTx(work,nil);if e!=nil{return e};defer tx.Rollback()
  for _,q:=range []string{
   "CREATE TABLE IF NOT EXISTS errorgov.backfill_v1 (id BIGINT, stamp BIGINT, row_hash VARCHAR, fingerprint VARCHAR, cleanable BOOLEAN)",
   "CREATE OR REPLACE TABLE errorgov.candidates_v1 (shard INTEGER, id BIGINT, stamp BIGINT, row_hash VARCHAR, site VARCHAR, source_id BIGINT, fingerprint VARCHAR, cleanable BOOLEAN)",
   "CREATE OR REPLACE TABLE errorgov.job_v1 (id VARCHAR)",
  }{if _,e=tx.ExecContext(work,q);e!=nil{return e}}
  if _,e=tx.ExecContext(work,"INSERT INTO errorgov.job_v1 VALUES (?)",job);e!=nil{return e}
  return tx.Commit()
 })
}
func verifyLocalErrorJob(ctx context.Context,db *sql.DB,job string)error{
 var id string
 if e:=db.QueryRowContext(ctx,"SELECT id FROM errorgov.job_v1").Scan(&id);e!=nil||id!=job{return errors.New("ERROR_CLUSTER_RESCAN_REQUIRED")}
 return nil
}
func (s *Server) stageErrorShard(ctx context.Context,path string,m Manifest,d logDayRange,parts,bucket,shard int)(int64,error){
 var count int64
 e:=s.withErrorCatalog(ctx,path,true,func(work context.Context,db *sql.DB)error{
  base:=s.store.projectedRelation(m,"common",d.start,d.end,false,parts,bucket,"id,site,source_id,created_at,type,row_hash,detail")
  tx,e:=db.BeginTx(work,nil);if e!=nil{return e};defer tx.Rollback()
  _,e=tx.ExecContext(work,`INSERT INTO errorgov.candidates_v1
 SELECT ?, id,created_at,row_hash,site,source_id,
 TRY(json_extract_string(detail,'$._error_governance_fp_v1')),
 coalesce(TRY_CAST(json_extract_string(detail,'$._error_governance_cleanable_v1') AS BOOLEAN),false)
 FROM `+base+` WHERE type=5 AND created_at>=? AND created_at<?`,shard,d.start,d.end)
  if e!=nil{return e}
  // Only legacy rows missing the extracted key can use the backfill cache.
  // Match the physical ID, time and immutable source-row hash. A restored
  // or corrected row cannot silently inherit a different fingerprint.
  _,e=tx.ExecContext(work,`UPDATE errorgov.candidates_v1 AS c
 SET fingerprint=b.fingerprint,cleanable=b.cleanable
 FROM (
 SELECT id,stamp,row_hash,min(fingerprint) AS fingerprint,
 bool_and(cleanable) AND count(DISTINCT fingerprint)=1 AS cleanable
 FROM errorgov.backfill_v1 WHERE stamp>=? AND stamp<?
 GROUP BY id,stamp,row_hash
 ) b
 WHERE c.shard=? AND c.fingerprint IS NULL
 AND c.id=b.id AND c.stamp=b.stamp AND c.row_hash=b.row_hash`,d.start,d.end,shard)
  if e!=nil{return e}
  if e=tx.QueryRowContext(work,"SELECT count(*) FROM errorgov.candidates_v1 WHERE shard=?",shard).Scan(&count);e!=nil{return e}
  return tx.Commit()
 })
 return count,e
}
func(s *Server) missingErrorKeys(ctx context.Context,path string,shard,limit int)(out []errorBackfillKey,err error){
 err=s.withErrorCatalog(ctx,path,false,func(work context.Context,db *sql.DB)error{
  rows,e:=db.QueryContext(work,`SELECT id,stamp,row_hash,site,source_id FROM errorgov.candidates_v1 WHERE shard=? AND fingerprint IS NULL LIMIT ?`,shard,limit)
  if e!=nil{return e};defer rows.Close()
  for rows.Next(){var k errorBackfillKey;if e=rows.Scan(&k.ID,&k.Stamp,&k.Hash,&k.Site,&k.SourceID);e!=nil{return e};out=append(out,k)}
  return rows.Err()
 })
 return
}
func(s *Server) cacheErrorBackfill(ctx context.Context,path string,shard int,values []errorBackfillValue)error{
 if len(values)==0{return nil}
 return s.withErrorCatalog(ctx,path,true,func(work context.Context,db *sql.DB)error{
  args:=make([]any,0,len(values)*5)
  placeholders:=make([]string,len(values))
  for i,v:=range values{
   placeholders[i]="(?,?,?,?,?)";args=append(args,v.Key.ID,v.Key.Stamp,v.Key.Hash,v.Label,v.Cleanable)
  }
  // Prepare the in-memory input before the attached-database transaction.
  if _,e:=db.ExecContext(work,"CREATE TEMP TABLE error_batch_v1 (id BIGINT,stamp BIGINT,row_hash VARCHAR,fingerprint VARCHAR,cleanable BOOLEAN)");e!=nil{return e}
  if _,e:=db.ExecContext(work,"INSERT INTO error_batch_v1 VALUES "+strings.Join(placeholders,","),args...);e!=nil{return e}
  tx,e:=db.BeginTx(work,nil);if e!=nil{return e};defer tx.Rollback()
  if _,e=tx.ExecContext(work,"INSERT INTO errorgov.backfill_v1 SELECT * FROM error_batch_v1");e!=nil{return e}
  if _,e=tx.ExecContext(work,`UPDATE errorgov.candidates_v1 AS c SET fingerprint=b.fingerprint,cleanable=b.cleanable
 FROM error_batch_v1 b WHERE c.shard=? AND c.fingerprint IS NULL AND c.id=b.id AND c.stamp=b.stamp AND c.row_hash=b.row_hash`,shard);e!=nil{return e}
  return tx.Commit()
 })
}
func(s *Server) aggregateErrorShard(ctx context.Context,path string,shard int)(groups []errorCluster,total,missing,legacy int64,err error){
 err=s.withErrorCatalog(ctx,path,false,func(work context.Context,db *sql.DB)error{
  if e:=db.QueryRowContext(work,`SELECT count(*),count(*) FILTER(WHERE fingerprint IS NULL OR fingerprint=''),count(*) FILTER(WHERE fingerprint IS NULL) FROM errorgov.candidates_v1 WHERE shard=?`,shard).Scan(&total,&missing,&legacy);e!=nil{return e}
  rows,e:=db.QueryContext(work,`SELECT fingerprint,count(*),min(stamp),max(stamp),bool_and(cleanable) FROM errorgov.candidates_v1 WHERE shard=? AND fingerprint IS NOT NULL AND fingerprint<>'' GROUP BY fingerprint LIMIT ?`,shard,errorClusterGroupLimit+1)
  if e!=nil{return e};defer rows.Close()
  for rows.Next(){
   var item errorCluster
   if e=rows.Scan(&item.Fingerprint,&item.Count,&item.First,&item.Last,&item.Cleanable);e!=nil{return e}
   item.Cleanable=item.Cleanable&&cleanableErrorFingerprint(item.Fingerprint)
   if m:=errorStatusPrefix.FindStringSubmatch(item.Fingerprint);len(m)==2{item.Status=m[1]}
   groups=append(groups,item)
   if len(groups)>errorClusterGroupLimit{return errErrorClusterCardinality}
  }
  return rows.Err()
 })
 return
}
func errorKeyArrays(keys []errorLocalKey)(ids,stamps []int64){
 ids=make([]int64,len(keys));stamps=make([]int64,len(keys))
 for i,k:=range keys{ids[i]=k.ID;stamps[i]=k.Stamp}
 return
}
// Point lookups with a LATERAL LIMIT bound results per local candidate. The
// connector checks an existing usable btree index; no time-range PG scan.
// The same key is checked again in the delete transaction.
const errorPGLookupBase=` FROM unnest($1::bigint[],$2::bigint[]) AS p(id,stamp)
 CROSS JOIN LATERAL (SELECT l.id,l.created_at,CASE WHEN l.type=5 AND octet_length(l.content)<=16000 THEN l.content ELSE NULL END AS content,
 coalesce(l.site,'') AS site,coalesce(l.source_id,0) AS source_id,l.ctid::text AS tid,l.tableoid AS relation
 FROM public.logs l WHERE l.id=p.id AND l.created_at=p.stamp`
const errorPGLookupRead=`SELECT q.id,q.created_at,q.content,q.site,q.source_id,q.tid,q.relation`+errorPGLookupBase+` LIMIT 2) q`
const errorPGLookupLock=`SELECT q.id,q.created_at,q.content,q.site,q.source_id,q.tid,q.relation`+errorPGLookupBase+` AND l.type=5 LIMIT 2 FOR UPDATE SKIP LOCKED) q`
type errorPGQuerier interface{
 Query(context.Context,string,...any)(pgx.Rows,error)
}
func lookupPGErrorRows(ctx context.Context,conn errorPGQuerier,keys []errorLocalKey,lock bool)(map[errorLocalKey][]errorPGRow,error){
 if len(keys)==0||len(keys)>1000{return nil,errors.New("ERROR_CLEANUP_INVALID_CONTROL")}
 ids,stamps:=errorKeyArrays(keys);q:=errorPGLookupRead;if lock{q=errorPGLookupLock}
 rows,e:=conn.Query(ctx,q,ids,stamps);if e!=nil{return nil,e};defer rows.Close()
 out:=make(map[errorLocalKey][]errorPGRow,len(keys))
 for rows.Next(){
  var v errorPGRow
  if e=rows.Scan(&v.Key.ID,&v.Key.Stamp,&v.Content,&v.Site,&v.SourceID,&v.TID,&v.Relation);e!=nil{return nil,e}
  out[v.Key]=append(out[v.Key],v)
  if len(out[v.Key])>2{return nil,errors.New("ERROR_CLEANUP_DUPLICATE_SOURCE_KEY")}
 }
 return out,rows.Err()
}
func(s *Server) backfillErrorShard(ctx context.Context,path string,shard int,conn **pgx.Conn)error{
 g:=s.errLogs
 for{
  if e:=g.awaitLocalErrorCluster(ctx);e!=nil{return e}
  pace:=g.clusterView()
  keys,e:=s.missingErrorKeys(ctx,path,shard,pace.BatchSize);if e!=nil{return e}
  if len(keys)==0{return nil}
  if *conn==nil{
   c,_,_,e:=errorCleanupConnect(ctx,s.opt.Source,false);if e!=nil{return e};*conn=c
  }
  if e=g.awaitErrorClusterHealth(ctx,*conn);e!=nil{return e}
  started:=time.Now()
  // De-duplicate physical keys before querying. Every local row hash is
  // independently verified against its normalized source identity.
  unique:=map[errorLocalKey]bool{};lookup:=[]errorLocalKey{}
  for _,k:=range keys{if !unique[k.errorLocalKey]{unique[k.errorLocalKey]=true;lookup=append(lookup,k.errorLocalKey)}}
  work,cancel:=context.WithTimeout(ctx,6*time.Second);found,e:=lookupPGErrorRows(work,*conn,lookup,false);cancel()
  if e!=nil{return errors.New("ERROR_CLUSTER_BACKFILL_FAILED")}
  values:=make([]errorBackfillValue,0,len(keys))
  for _,k:=range keys{
   v:=errorBackfillValue{Key:k}
   matches:=found[k.errorLocalKey]
   if len(matches)==1{
    row:=matches[0];site:=strings.TrimSpace(row.Site);sid:=row.SourceID
    if sid==0{sid=row.Key.ID;if site==""{site=s.opt.Source.LocalSite}}
    if site==k.Site&&sid==k.SourceID&&row.Content!=nil{v.Label,v.Cleanable=archivedErrorMetadata(*row.Content,true)}
   }
   // An absent/changed/oversized source row is explicitly unclassifiable.
   // Do not retry it on every local statistics click.
   values=append(values,v)
  }
  if e=s.cacheErrorBackfill(ctx,path,shard,values);e!=nil{return e}
  elapsed:=time.Since(started);delay:=time.Duration(pace.IntervalMS)*time.Millisecond
  if elapsed>time.Second&&delay<5*time.Second{delay=5*time.Second}
  g.updateCluster(func(v *errorClusterView){v.Backfilled+=int64(len(values));v.Batches++;v.LastMS=elapsed.Milliseconds();v.Rate=float64(len(values))/(elapsed.Seconds()+delay.Seconds())})
  if e=cleanupSleep(ctx,delay);e!=nil{return e}
 }
}

// Stream an exact deduplicated candidate key list from the pinned local job.
// Shard by physical ID/time, not event identity, to keep duplicates together.
// No PG work occurs while a DuckDB engine admission is held.
func(s *Server) exportLocalErrorKeys(ctx context.Context,path,job,fp string,f *os.File,estimate int64)(int64,error){
 if e:=checkFree(filepath.Dir(path));e!=nil{return 0,errors.New("ERROR_CATALOG_DISK_LIMIT")}
 parts:=segmentCount(estimate,50000);var total int64
 for bucket:=0;bucket<parts;bucket++{
  if e:=ctx.Err();e!=nil{return 0,e}
  e:=s.withErrorCatalog(ctx,path,false,func(work context.Context,db *sql.DB)error{
   if e:=verifyLocalErrorJob(work,db,job);e!=nil{return e}
   q:="SELECT DISTINCT id,stamp FROM errorgov.candidates_v1 WHERE cleanable AND fingerprint=? AND "+bucketPredicate("id,stamp",parts,bucket)
   rows,e:=db.QueryContext(work,q,fp);if e!=nil{return e};defer rows.Close()
   buf:=make([]byte,0,16*1000)
   for rows.Next(){
    var k errorLocalKey;if e=rows.Scan(&k.ID,&k.Stamp);e!=nil{return e}
    if k.ID<=0||k.Stamp<=0{return errors.New("ERROR_CLEANUP_PLAN_INVALID")}
    total++;if total>errorPlanLimit{return errors.New("ERROR_CLEANUP_PLAN_LIMIT")}
    buf=binary.BigEndian.AppendUint64(buf,uint64(k.ID));buf=binary.BigEndian.AppendUint64(buf,uint64(k.Stamp))
    if len(buf)>=16000{if _,e=f.Write(buf);e!=nil{return e};buf=buf[:0]}
   }
   if e=rows.Err();e!=nil{return e};if len(buf)>0{_,e=f.Write(buf)}
   return e
  })
  if e!=nil{return 0,e}
 }
 if _,e:=f.Seek(0,io.SeekStart);e!=nil{return 0,e}
 return total,nil
}

func readErrorKeys(r io.Reader,n int64)([]errorLocalKey,error){
 if n<1||n>1000{return nil,errors.New("ERROR_CLEANUP_PLAN_INVALID")}
 buf:=make([]byte,n*16);if _,e:=io.ReadFull(r,buf);e!=nil{return nil,e}
 out:=make([]errorLocalKey,0,n);seen:=map[errorLocalKey]bool{}
 for i:=int64(0);i<n;i++{
  k:=errorLocalKey{int64(binary.BigEndian.Uint64(buf[i*16:i*16+8])),int64(binary.BigEndian.Uint64(buf[i*16+8:i*16+16]))}
  if k.ID<=0||k.Stamp<=0||seen[k]{return nil,errors.New("ERROR_CLEANUP_PLAN_INVALID")}
  seen[k]=true;out=append(out,k)
 }
 return out,nil
}
func errorCatalogFailure(err error)error{
 if err==nil{return nil}
 switch{
 case errors.Is(err,context.Canceled),errors.Is(err,context.DeadlineExceeded),errors.Is(err,errErrorClusterCardinality):return err
 }
 if strings.HasPrefix(err.Error(),"ERROR_"){return err}
 // Driver/SQL messages can include local paths and source data.
 return errors.New("ERROR_LOCAL_CLUSTER_FAILED")
}
