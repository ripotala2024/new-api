package mirror

import (
 "bufio"
 "context"
 "crypto/sha256"
 "database/sql"
 "encoding/binary"
 "encoding/hex"
 "encoding/json"
 "errors"
 "fmt"
 "io"
 "os"
 "path/filepath"
 "time"

 "github.com/jackc/pgx/v5"
)

// The receipt index is derived local data. It never authorizes a DELETE.
// Scope changes (source, relation rewrite/recreation, PG restart, restored
// analytics root) invalidate reuse. An explicit full recheck resets it.
const errorReceiptFlushSize=20000
const errorReceiptChunkSize=20000

type errorReceiptIdentity struct{Scope string; PGStarted int64}
func(s *Server) errorReceiptIdentity(ctx context.Context,conn *pgx.Conn,rec errorCleanupRecord,db string,rel uint32)errorReceiptIdentity{
 if s.store==nil||!validPGMaintenanceSourceID(rec.Source)||rel==0{return errorReceiptIdentity{}}
 work,cancel:=context.WithTimeout(ctx,2*time.Second);defer cancel()
 var databaseOID,filenode,started int64
 var address string;var port int;var ordinary bool
 e:=conn.QueryRow(work,`SELECT d.oid::bigint,coalesce(pg_relation_filenode(c.oid),0)::bigint,
 (extract(epoch FROM pg_postmaster_start_time())*1000000)::bigint,
 coalesce(inet_server_addr()::text,'local'),coalesce(inet_server_port(),0),c.relkind='r' AND NOT EXISTS(SELECT 1 FROM pg_inherits WHERE inhparent=c.oid)
 FROM pg_database d CROSS JOIN pg_class c WHERE d.datname=current_database() AND c.oid=$1 AND c.oid=to_regclass('public.logs')`,rel).Scan(&databaseOID,&filenode,&started,&address,&port,&ordinary)
 if e!=nil||!ordinary||databaseOID<=0||filenode<=0||started<=0{return errorReceiptIdentity{}}
 m:=s.store.Current()
 raw,_:=json.Marshal([]any{"error-receipt-v1",rec.Source,db,rel,databaseOID,filenode,started,address,port,s.store.Root,m.RestoreFloorSequence,m.RestoreTrustedFrom,m.RestoreTrustedUntil})
 sum:=sha256.Sum256(raw)
 return errorReceiptIdentity{Scope:hex.EncodeToString(sum[:]),PGStarted:(started+999999)/1000000}
}
func errorReceiptPath(dir,source string)(string,error){
 if !validPGMaintenanceSourceID(source){return "",errors.New("ERROR_CLEANUP_SOURCE_CHANGED")}
 return filepath.Join(dir,"error-pg-receipts-"+source+".duckdb"),nil
}
func errorReceiptCSV(dir string,keys []errorLocalKey)(string,error){
 f,e:=os.CreateTemp(dir,".error-receipt-input-");if e!=nil{return "",e}
 name:=f.Name();ok:=false
 defer func(){f.Close();if !ok{_ = os.Remove(name)}}()
 w:=bufio.NewWriterSize(f,64*1024)
 for _,k:=range keys{
  if k.ID<=0||k.Stamp<=0{return "",errors.New("ERROR_CLEANUP_PLAN_INVALID")}
  if _,e=fmt.Fprintf(w,"%d,%d\n",k.ID,k.Stamp);e!=nil{return "",e}
 }
 if e=w.Flush();e!=nil{return "",e}
 if e=f.Close();e!=nil{return "",e}
 ok=true;return name,nil
}
func errorReceiptCSVRelation(path string)string{
 return "read_csv("+quote(path)+", header=false, auto_detect=false, columns={'id':'BIGINT','stamp':'BIGINT'})"
}
func(s *Server) appendErrorReceipts(ctx context.Context,path,scope string,keys []errorLocalKey)error{
 if len(keys)==0{return nil}
 if !validPGMaintenanceSourceID(scope)||len(keys)>errorReceiptFlushSize{return errors.New("ERROR_CLEANUP_PLAN_INVALID")}
 input,e:=errorReceiptCSV(filepath.Dir(path),keys);if e!=nil{return e};defer os.Remove(input)
 return s.withErrorCatalog(ctx,path,true,func(work context.Context,db *sql.DB)error{
  tx,e:=db.BeginTx(work,nil);if e!=nil{return e};defer tx.Rollback()
  if _,e=tx.ExecContext(work,"CREATE TABLE IF NOT EXISTS errorgov.receipt_v1(scope VARCHAR,id BIGINT,stamp BIGINT)");e!=nil{return e}
  // Only the current incarnation is useful. No ART index or full in-memory
  // ID map is needed; the existing DuckDB admission/budget applies.
  if _,e=tx.ExecContext(work,"DELETE FROM errorgov.receipt_v1 WHERE scope<>?",scope);e!=nil{return e}
  if _,e=tx.ExecContext(work,"INSERT INTO errorgov.receipt_v1 SELECT ?,id,stamp FROM "+errorReceiptCSVRelation(input)+" ORDER BY id,stamp",scope);e!=nil{return e}
  return tx.Commit()
 })
}
func(s *Server) resetErrorReceipts(ctx context.Context,path string)error{
 return s.withErrorCatalog(ctx,path,true,func(work context.Context,db *sql.DB)error{
  tx,e:=db.BeginTx(work,nil);if e!=nil{return e};defer tx.Rollback()
  if _,e=tx.ExecContext(work,"CREATE OR REPLACE TABLE errorgov.receipt_v1(scope VARCHAR,id BIGINT,stamp BIGINT)");e!=nil{return e}
  return tx.Commit()
 })
}
func(s *Server) findErrorReceipts(ctx context.Context,path,scope string,keys []errorLocalKey)(map[errorLocalKey]bool,error){
 found:=map[errorLocalKey]bool{}
 if len(keys)==0{return found,nil}
 input,e:=errorReceiptCSV(filepath.Dir(path),keys);if e!=nil{return nil,e};defer os.Remove(input)
 e=s.withErrorCatalog(ctx,path,false,func(work context.Context,db *sql.DB)error{
  var tables int
  if e:=db.QueryRowContext(work,"SELECT count(*) FROM information_schema.tables WHERE table_catalog='errorgov' AND table_schema='main' AND table_name='receipt_v1'").Scan(&tables);e!=nil{return e}
  if tables==0{return nil}
  q:="SELECT DISTINCT p.id,p.stamp FROM errorgov.receipt_v1 p JOIN "+errorReceiptCSVRelation(input)+" c ON p.id=c.id AND p.stamp=c.stamp WHERE p.scope=?"
  rows,e:=db.QueryContext(work,q,scope);if e!=nil{return e};defer rows.Close()
  for rows.Next(){var k errorLocalKey;if e=rows.Scan(&k.ID,&k.Stamp);e!=nil{return e};found[k]=true}
  return rows.Err()
 })
 return found,e
}

type errorReceiptBuffer struct{
 server *Server
 path,scope string
 pending []errorLocalKey
 failed bool
}
func(s *Server) newErrorReceiptBuffer(rec errorCleanupRecord,scope string)*errorReceiptBuffer{
 path,e:=errorReceiptPath(s.errLogs.dir,rec.Source)
 if e!=nil||scope==""{return &errorReceiptBuffer{server:s,failed:true}}
 return &errorReceiptBuffer{server:s,path:path,scope:scope}
}
func(b *errorReceiptBuffer) add(ctx context.Context,keys []errorLocalKey){
 if b.failed{return}
 for len(keys)>0{
  n:=min(len(keys),errorReceiptFlushSize-len(b.pending))
  b.pending=append(b.pending,keys[:n]...);keys=keys[n:]
  if len(b.pending)>=errorReceiptFlushSize{b.flush(ctx)}
  if b.failed{return}
 }
}
func(b *errorReceiptBuffer) flush(ctx context.Context){
 if b.failed||len(b.pending)==0{return}
 work,cancel:=context.WithTimeout(ctx,20*time.Second);defer cancel()
 if e:=b.server.appendErrorReceipts(work,b.path,b.scope,b.pending);e!=nil{b.failed=true}
 b.pending=nil
}
func(b *errorReceiptBuffer) finish(){
 // Flush verified observations even if the user canceled the task. No PG
 // transaction is open here. A lost/failed receipt only causes rechecking.
 ctx,cancel:=context.WithTimeout(context.Background(),20*time.Second);defer cancel()
 b.flush(ctx)
 if b.failed{_ = b.server.errLogs.update(func(r *errorCleanupRecord){r.ReceiptWarning="ERROR_CLEANUP_RECEIPT_UNAVAILABLE"})}
}

func readErrorReceiptKeys(r io.Reader,n int64)([]errorLocalKey,error){
 if n<0||n>errorReceiptChunkSize{return nil,errors.New("ERROR_CLEANUP_PLAN_INVALID")}
 keys:=make([]errorLocalKey,0,int(n))
 for n>0{
  size:=min(n,int64(1000));part,e:=readErrorKeys(r,size);if e!=nil{return nil,e}
  keys=append(keys,part...);n-=size
 }
 return keys,nil
}
func writeErrorReceiptKeys(w io.Writer,keys []errorLocalKey)error{
 buf:=make([]byte,0,len(keys)*16)
 for _,k:=range keys{buf=binary.BigEndian.AppendUint64(buf,uint64(k.ID));buf=binary.BigEndian.AppendUint64(buf,uint64(k.Stamp))}
 n,e:=w.Write(buf);if e!=nil{return e};if n!=len(buf){return io.ErrShortWrite};return nil
}

// Older versions discarded the frozen plan after completion. Only reuse a
// legacy audit when the current complete candidate byte stream has exactly
// the same SHA-256 as the fully deleted plan, under the same PG lifetime.
// Counts, similar text, or a time range alone are never enough.
func legacyErrorReceiptProof(records []errorCleanupRecord,rec errorCleanupRecord,count int64,digest string,pgStarted int64)bool{
 if count<=0||pgStarted<=0||!validPGMaintenanceSourceID(digest)||rec.Database==""||rec.Relation==0{return false}
 for _,old:=range records{
  if old.ID!=rec.ID&&old.State=="success"&&old.ReceiptScope==""&&!old.InFlight&&old.Source==rec.Source&&old.Database==rec.Database&&old.Relation==rec.Relation&&old.Fingerprint==rec.Fingerprint&&old.Start==rec.Start&&old.End==rec.End&&old.Started>=pgStarted&&old.Finished>=old.Started&&old.Count==count&&old.CandidateCount==count&&old.Scanned==count&&old.Processed==count&&old.Deleted==count&&old.Skipped==0&&old.PlanSHA256==digest{return true}
 }
 return false
}

// Return a separate filtered file or nil to use the original stream.
// On a cache read error discard the partial filtered result and rewind;
// never interpret an unreadable cache as proof of absence.
func(s *Server) filterErrorReceipts(ctx context.Context,rec errorCleanupRecord,identity errorReceiptIdentity,input io.ReadSeeker,count int64,writer *errorReceiptBuffer)(*os.File,int64,error){
 if _,e:=input.Seek(0,io.SeekStart);e!=nil{return nil,0,e}
 if rec.ForceRecheck||identity.Scope==""||count==0{return nil,0,nil}
 _,statErr:=os.Lstat(writer.path)
 if statErr!=nil&&!errors.Is(statErr,os.ErrNotExist){writer.failed=true;return nil,0,nil}
 h:=sha256.New()
 if n,e:=io.Copy(h,input);e!=nil||n!=count*16{return nil,0,errors.New("ERROR_CLEANUP_PLAN_INVALID")}
 if _,e:=input.Seek(0,io.SeekStart);e!=nil{return nil,0,e}
 s.errLogs.mu.Lock()
 legacy:=errors.Is(statErr,os.ErrNotExist)&&legacyErrorReceiptProof(s.errLogs.legacyCleanupProofRecordsLocked(time.Now().Unix()),rec,count,hex.EncodeToString(h.Sum(nil)),identity.PGStarted)
 s.errLogs.mu.Unlock()
 if legacy{
  // Reconstruct exact receipts from the verified legacy plan. No PG log
  // lookups or batch sleeps. The subsequent preview is still recheckable.
  for remaining:=count;remaining>0;{
   if e:=ctx.Err();e!=nil{return nil,0,e}
   n:=min(remaining,int64(errorReceiptChunkSize));keys,e:=readErrorReceiptKeys(input,n);if e!=nil{return nil,0,e}
   writer.add(ctx,keys);remaining-=n
  }
  if _,e:=input.Seek(0,io.SeekStart);e!=nil{return nil,0,e}
  return nil,count,nil
 }
 if errors.Is(statErr,os.ErrNotExist){return nil,0,nil}
 f,e:=os.CreateTemp(s.errLogs.dir,".error-receipt-filtered-");if e!=nil{writer.failed=true;return nil,0,nil}
 keep:=false
 defer func(){if !keep{f.Close();_ = os.Remove(f.Name())}}()
 var excluded int64
 for remaining:=count;remaining>0;{
  if e=ctx.Err();e!=nil{return nil,0,e}
  n:=min(remaining,int64(errorReceiptChunkSize));keys,e:=readErrorReceiptKeys(input,n);if e!=nil{return nil,0,e}
  found,e:=s.findErrorReceipts(ctx,writer.path,identity.Scope,keys)
  if e!=nil{
   if ctx.Err()!=nil{return nil,0,ctx.Err()}
   writer.failed=true
   if _,seekErr:=input.Seek(0,io.SeekStart);seekErr!=nil{return nil,0,seekErr}
   return nil,0,nil
  }
  pending:=keys[:0]
  for _,k:=range keys{if found[k]{excluded++}else{pending=append(pending,k)}}
  if e=writeErrorReceiptKeys(f,pending);e!=nil{return nil,0,e}
  remaining-=n
 }
 if _,e=f.Seek(0,io.SeekStart);e!=nil{return nil,0,e}
 if _,e=input.Seek(0,io.SeekStart);e!=nil{return nil,0,e}
 if excluded==0{return nil,0,nil}
 keep=true;return f,excluded,nil
}
