package mirror

import (
 "context"
 "crypto/sha256"
 "database/sql"
 "encoding/hex"
 "encoding/json"
 "errors"
 "flag"
 "fmt"
 "io"
 "os"
 "path/filepath"
 "runtime"
 "strings"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
)

const bootstrapVersion=1
const incompleteBootstrap="BOOTSTRAP_INCOMPLETE"
const bootstrapMetaFile="bootstrap.json"
const bootstrapBindingFile="bootstrap-binding.json"

type BootstrapOptions struct {
 From,To int64
 BatchSize,MemoryMB,Threads,SpillMB,OverlapSeconds int
}
type BootstrapAnchor struct {
 Kind string `json:"kind"`
 Stamp int64 `json:"stamp"`
 ID int64 `json:"id"`
 Digest string `json:"digest"`
}
type BootstrapMeta struct {
 Version int `json:"version"`
 SnapshotID string `json:"snapshot_id"`
 ManifestSHA256 string `json:"manifest_sha256"`
 RuleVersion string `json:"rule_version"`
 SourceIdentity string `json:"source_identity"`
 LocalSite string `json:"local_site"`
 CoverageStart int64 `json:"coverage_start"`
 Cutoff int64 `json:"cutoff_exclusive"`
 OverlapSeconds int `json:"overlap_seconds"`
 SourceRows map[string]int64 `json:"source_rows"`
 LogicalRows map[string]int64 `json:"logical_rows"`
 Anchors []BootstrapAnchor `json:"anchors"`
 CreatedAt int64 `json:"created_at"`
 IncludeText bool `json:"include_text"`
}
type bootstrapBinding struct {
 SnapshotID string `json:"snapshot_id"`
 SourceIdentity string `json:"source_identity"`
 TargetIdentity string `json:"target_identity"`
 CheckedAnchors int `json:"checked_anchors"`
 BoundAt int64 `json:"bound_at"`
}
func bootstrapSource() Source {
 return Source{DSN:os.Getenv("ANALYTICS_MIRROR_PG_DSN"),LocalSite:os.Getenv("ANALYTICS_LOCAL_SITE"),IncludeText:os.Getenv("ANALYTICS_INCLUDE_LOG_TEXT")=="1"}
}
func bootstrapRoot() string { if v:=os.Getenv("ANALYTICS_DATA_DIR");v!=""{return v};return "/data" }
func parseBootstrapTime(raw string)(int64,error){
 for _,layout:=range []string{time.RFC3339,"2006-01-02 15:04:05","2006-01-02"} {
  if t,e:=time.ParseInLocation(layout,raw,tz);e==nil{return t.Unix(),nil}
 }
 return 0,errors.New("invalid time; use RFC3339 with offset or Shanghai YYYY-MM-DD[ HH:MM:SS]")
}
func (o BootstrapOptions) validate(now int64)error{
 if o.From<946684800||o.To>4102444800||!validBulkRange(o.From,o.To)||o.To>now{return errors.New("bootstrap range must be historical, nonempty, at most 365 days")}
 if o.BatchSize<1||o.BatchSize>MaxBatchRows||o.MemoryMB<128||o.MemoryMB>32768||o.Threads<1||o.Threads>16||o.SpillMB<256||o.SpillMB>262144||o.OverlapSeconds<300||o.OverlapSeconds>86400{return errors.New("invalid bootstrap resource or overlap options")}
 return nil
}
func BootstrapCLI(ctx context.Context,args []string,out io.Writer)error{
 if len(args)==0{return errors.New("usage: analytics-site bootstrap build|verify|rebind|source-id")}
 fs:=flag.NewFlagSet("bootstrap "+args[0],flag.ContinueOnError)
 fs.SetOutput(out)
 root:=fs.String("data-dir",bootstrapRoot(),"offline data directory (default /data)")
 source:=bootstrapSource()
 switch args[0]{
 case "source-id":
  if e:=fs.Parse(args[1:]);e!=nil{return e};if fs.NArg()!=0{return errors.New("unexpected arguments")}
  if e:=source.Validate();e!=nil{return e};id,e:=source.Identity();if e!=nil{return e}
  return json.NewEncoder(out).Encode(map[string]string{"source_identity":id,"local_site":source.LocalSite})
 case "build":
  from:=fs.String("from","","inclusive source time")
  to:=fs.String("to","","exclusive verified backup cutoff")
  batch:=fs.Int("batch-size",10000,"maximum source page rows")
  memory:=fs.Int("memory-mb",1024,"offline DuckDB memory limit")
  threads:=fs.Int("threads",2,"offline DuckDB threads")
  spill:=fs.Int("spill-mb",8192,"offline DuckDB spill limit")
  overlap:=fs.Int("overlap-seconds",3600,"handoff overlap before cutoff")
  ack:=fs.String("ack","","required: frozen-backup")
  if e:=fs.Parse(args[1:]);e!=nil{return e};if fs.NArg()!=0{return errors.New("unexpected arguments")}
  if *ack!="frozen-backup"{return errors.New("build requires --ack=frozen-backup: verified consistent, frozen backup and exact cutoff; never scan live production here")}
  start,e:=parseBootstrapTime(*from);if e!=nil{return e};end,e:=parseBootstrapTime(*to);if e!=nil{return e}
  opts:=BootstrapOptions{start,end,*batch,*memory,*threads,*spill,*overlap}
  if e=opts.validate(time.Now().Unix());e!=nil{return e}
  if e=source.Validate();e!=nil{return e};id,e:=source.Identity();if e!=nil{return e}
  runtime.GOMAXPROCS(opts.Threads)
  meta,e:=buildBootstrap(ctx,*root,source,id,source.LocalSite,source.IncludeText,opts,func(kind,d string,n int64){fmt.Fprintf(os.Stderr,"bootstrap %s %s: %d source rows\n",kind,d,n)})
  if e!=nil{return e};return json.NewEncoder(out).Encode(meta)
 case "verify":
  if e:=fs.Parse(args[1:]);e!=nil{return e};if fs.NArg()!=0{return errors.New("unexpected arguments")}
  meta,e:=verifyBootstrap(*root);if e!=nil{return e};return json.NewEncoder(out).Encode(meta)
 case "rebind":
  expected:=fs.String("expected-source","","source_identity from verified bootstrap.json")
  ack:=fs.String("ack","","required: same-source-lineage")
  if e:=fs.Parse(args[1:]);e!=nil{return e};if fs.NArg()!=0{return errors.New("unexpected arguments")}
  if *ack!="same-source-lineage"||*expected==""{return errors.New("rebind requires --expected-source and --ack=same-source-lineage; operator must verify original backup lineage")}
  if e:=source.Validate();e!=nil{return e};id,e:=source.Identity();if e!=nil{return e}
  result,e:=rebindBootstrap(ctx,*root,source,id,source.LocalSite,*expected)
  if e!=nil{return e};return json.NewEncoder(out).Encode(result)
 default:return errors.New("unsupported bootstrap command")
 }
}
func inventoryForBootstrap(ctx context.Context,source bulkSource)error{
 if e:=source.Validate();e!=nil{return e}
 inventory,e:=source.Inventory(ctx);if e!=nil{return e}
 for _,kind:=range append(append([]string{},kinds...),"channels","users"){if !inventory[kind]{return errors.New("missing required source relation: "+kind)}}
 return nil
}
func anchorFor(kind string,row Row,pos Cursor)BootstrapAnchor{
 // Stable event identity only: no mutable quota/status, credentials, or raw user information.
 data,_:=json.Marshal([]any{kind,row.ID,row.Site,row.SourceID,row.CreatedAt,row.RequestID,pos.Stamp,pos.ID})
 sum:=sha256.Sum256(data)
 return BootstrapAnchor{Kind:kind,Stamp:pos.Stamp,ID:pos.ID,Digest:hex.EncodeToString(sum[:])}
}
func verifyAnchors(ctx context.Context,source bulkSource,anchors []BootstrapAnchor)error{
 if len(anchors)==0{return errors.New("cannot rebind empty bootstrap across source identities")}
 for _,a:=range anchors {
  if !kindValid(a.Kind)||a.ID<=0||a.Stamp<=0{return errors.New("invalid bootstrap source anchor")}
  page,e:=source.Pull(ctx,a.Kind,"created",Cursor{Stamp:a.Stamp,ID:a.ID-1},a.Stamp+1,1)
  if e!=nil{return e}
  if len(page.Rows)!=1||len(page.Positions)!=1||anchorFor(a.Kind,page.Rows[0],page.Positions[0])!=a{return errors.New("target source anchor missing or identity mismatch: "+a.Kind)}
 }
 return nil
}
func writeBootstrapText(path,value string)error{
 dir:=filepath.Dir(path);f,e:=os.CreateTemp(dir,".bootstrap-");if e!=nil{return e}
 name:=f.Name();defer os.Remove(name);defer f.Close()
 if _,e=f.WriteString(value+"\n");e!=nil{return e}
 if e=f.Sync();e!=nil{return e};if e=f.Close();e!=nil{return e}
 if e=os.Rename(name,path);e!=nil{return e}
 return syncBootstrapDir(dir)
}
func syncBootstrapDir(dir string)error{d,e:=os.Open(dir);if e!=nil{return e};defer d.Close();return d.Sync()}
func readBootstrapText(path string)(string,error){data,e:=os.ReadFile(path);return strings.TrimSpace(string(data)),e}
func readBootstrapJSON(path string,v any)error{data,e:=os.ReadFile(path);if e!=nil{return e};return json.Unmarshal(data,v)}

// Build into an empty, exclusively locked directory. A failed or interrupted
// build leaves an explicit incomplete marker, never a bootable partial seed.
func buildBootstrap(ctx context.Context,root string,source bulkSource,identity,site string,includeText bool,o BootstrapOptions,onDay func(string,string,int64))(BootstrapMeta,error){
 var meta BootstrapMeta
 if e:=o.validate(time.Now().Unix());e!=nil{return meta,e}
 if identity==""||site==""{return meta,errors.New("source identity and local site required")}
 root,e:=filepath.Abs(root);if e!=nil{return meta,e}
 if e=os.MkdirAll(root,0700);e!=nil{return meta,e}
 unlock,e:=lockRoot(root);if e!=nil{return meta,e};defer unlock()
 entries,e:=os.ReadDir(root);if e!=nil{return meta,e}
 for _,entry:=range entries{if entry.Name()!="WRITER.lock"{return meta,errors.New("bootstrap build requires an empty directory; preserve failed/old data and choose a new directory")}}
 if e=inventoryForBootstrap(ctx,source);e!=nil{return meta,e}
 if e=writeBootstrapText(filepath.Join(root,incompleteBootstrap),"incomplete");e!=nil{return meta,e}
 s,e:=NewStore(root,o.MemoryMB,o.From);if e!=nil{return meta,e}
 db,e:=s.dbWithLimits(ctx,o.Threads,o.SpillMB);if e!=nil{return meta,e}
 defer db.Close()
 seq:=time.Now().UnixNano()
 candidate:=Manifest{Manifest:snapshot.Manifest{ID:newID(seq),SchemaVersion:1,RuleVersion:RuleVersion,Timezone:"Asia/Shanghai"},Sequence:seq,DataAsOf:o.To,CoverageStart:o.From,GeneratedAt:time.Now().Unix(),Progress:map[string]Progress{}}
 meta=BootstrapMeta{Version:bootstrapVersion,SnapshotID:candidate.ID,RuleVersion:RuleVersion,SourceIdentity:identity,LocalSite:site,CoverageStart:o.From,Cutoff:o.To,OverlapSeconds:o.OverlapSeconds,SourceRows:map[string]int64{},LogicalRows:map[string]int64{},Anchors:[]BootstrapAnchor{},IncludeText:includeText}
 overlap:=o.To-int64(o.OverlapSeconds);if overlap<o.From{overlap=o.From}
 for _,kind:=range kinds{
  scale:=specs[kind].Scale
  meta.SourceRows[kind]=0;meta.LogicalRows[kind]=0
  var first,last *BootstrapAnchor
  for start:=o.From;start<o.To;{
   end:=todayStart(time.Unix(start,0))+86400;if end>o.To{end=o.To}
   if e=ctx.Err();e!=nil{return meta,e}
   if e=checkFree(root);e!=nil{return meta,e}
   if _,e=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE bootstrap_incoming ("+schema+")");e!=nil{return meta,e}
   cursor:=Cursor{Stamp:start*scale}
   var read int64
   for {
    if e=ctx.Err();e!=nil{return meta,e}
    if e=checkFree(root);e!=nil{return meta,e}
    page,err:=source.Pull(ctx,kind,"created",cursor,end*scale,o.BatchSize);if err!=nil{return meta,err}
    if len(page.Positions)!=len(page.Rows){return meta,errors.New("bootstrap source missing native row positions")}
    if !page.Exhausted&&(len(page.Rows)==0||page.Next.Stamp<cursor.Stamp||(page.Next.Stamp==cursor.Stamp&&page.Next.ID<=cursor.ID)||page.Next.Stamp>=end*scale){return meta,errors.New("bootstrap source cursor did not advance")}
    for i,row:=range page.Rows{
     pos:=page.Positions[i]
     if row.CreatedAt<start||row.CreatedAt>=end||pos.Stamp<start*scale||pos.Stamp>=end*scale||pos.ID!=row.ID{return meta,errors.New("source row outside bootstrap day or invalid identity")}
    }
    if len(page.Rows)>0{
     if e=insertBootstrapPage(ctx,db,page.Rows,seq);e!=nil{return meta,e}
     a:=anchorFor(kind,page.Rows[0],page.Positions[0])
     b:=anchorFor(kind,page.Rows[len(page.Rows)-1],page.Positions[len(page.Rows)-1])
     if first==nil{first=&a};last=&b
     read+=int64(len(page.Rows))
    }
    if page.Exhausted{break};cursor=page.Next
   }
   if read>0{
    n,err:=writeBootstrapDay(ctx,s,db,&candidate,kind,day(start));if err!=nil{return meta,err}
    meta.SourceRows[kind]+=read;meta.LogicalRows[kind]+=n
   }
   if _,e=db.ExecContext(ctx,"DROP TABLE IF EXISTS bootstrap_incoming");e!=nil{return meta,e}
   if onDay!=nil{onDay(kind,day(start),read)}
   start=end
  }
  if first!=nil{meta.Anchors=append(meta.Anchors,*first);if *last!=*first{meta.Anchors=append(meta.Anchors,*last)}}
  candidate.Progress[kind]=Progress{New:Cursor{Stamp:o.To*scale},AsOf:o.To,HandoffFrom:overlap}
  // Cross-day duplicate identities cannot be reconciled safely with the
  // day-local rollup rule. Fail instead of silently certifying duplicate facts.
  if e=checkBootstrapIdentityDays(ctx,s,db,candidate,kind);e!=nil{return meta,e}
 }
 if len(candidate.Files)==0{
  if _,e=db.ExecContext(ctx,"CREATE TEMP TABLE bootstrap_incoming ("+schema+")");e!=nil{return meta,e}
  if _,e=writeBootstrapDay(ctx,s,db,&candidate,"common",day(o.From));e!=nil{return meta,e}
 }
 if e=ctx.Err();e!=nil{return meta,e}
 if e=db.Close();e!=nil{return meta,e}
 candidate.GeneratedAt=time.Now().Unix();meta.CreatedAt=candidate.GeneratedAt
 encoded,e:=json.Marshal(candidate);if e!=nil{return meta,e}
 if e=snapshot.PublishExtended(root,snapshot.Manifest{},candidate.Manifest,encoded);e!=nil{return meta,e}
 meta.ManifestSHA256,e=snapshot.Digest(filepath.Join(root,"manifests",candidate.ID+".json"));if e!=nil{return meta,e}
 if e=durableJSON(filepath.Join(root,bootstrapMetaFile),meta);e!=nil{return meta,e}
 if e=writeBootstrapText(filepath.Join(root,"MODE"),"mirror");e!=nil{return meta,e}
 if e=writeBootstrapText(filepath.Join(root,"SOURCE_IDENTITY"),identity);e!=nil{return meta,e}
 if e=persistSourceSite(root,site);e!=nil{return meta,e}
 if e=ctx.Err();e!=nil{return meta,e}
 if e=os.Remove(filepath.Join(root,incompleteBootstrap));e!=nil{return meta,e}
 if e=syncBootstrapDir(root);e!=nil{return meta,e}
 return meta,nil
}
func insertBootstrapPage(ctx context.Context,db *sql.DB,rows []Row,seq int64)error{
 tx,e:=db.BeginTx(ctx,nil);if e!=nil{return e};defer tx.Rollback()
 stmt,e:=tx.PrepareContext(ctx,"INSERT INTO bootstrap_incoming VALUES ("+strings.TrimSuffix(strings.Repeat("?,",38),",")+")");if e!=nil{return e}
 for _,row:=range rows{if _,e=stmt.ExecContext(ctx,rowArgs(row,seq)...);e!=nil{stmt.Close();return e}}
 if e=stmt.Close();e!=nil{return e};return tx.Commit()
}
func writeBootstrapDay(ctx context.Context,s *Store,db *sql.DB,m *Manifest,kind,d string)(int64,error){
 if e:=checkFree(s.Root);e!=nil{return 0,e}
 if _,e:=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE bootstrap_rows AS SELECT "+columns+" FROM bootstrap_incoming QUALIFY row_number() OVER(PARTITION BY site,source_id ORDER BY id DESC)=1");e!=nil{return 0,e}
 var n int64
 if e:=db.QueryRowContext(ctx,"SELECT count(*) FROM bootstrap_rows").Scan(&n);e!=nil{return 0,e}
 rel:=filepath.Join("immutable",m.ID,kind,d,"rows.parquet");path:=filepath.Join(s.Root,rel)
 if e:=os.MkdirAll(filepath.Dir(path),0700);e!=nil{return 0,e}
 if _,e:=db.ExecContext(ctx,"COPY (SELECT * FROM bootstrap_rows ORDER BY created_at,id) TO "+quote(path)+" (FORMAT PARQUET, COMPRESSION ZSTD, ROW_GROUP_SIZE 16384)");e!=nil{return 0,e}
 if e:=verifyParquet(ctx,db,"bootstrap_rows",path,columns,"site,source_id",n);e!=nil{return 0,fmt.Errorf("bootstrap %s %s Parquet readback: %w",kind,d,e)}
 hash,e:=snapshot.Digest(path);if e!=nil{return 0,e}
 m.Files=append(m.Files,snapshot.File{Path:rel,SHA256:hash,Rows:n})
 if _,e=db.ExecContext(ctx,"DROP TABLE bootstrap_rows");e!=nil{return 0,e}
 if _,e=db.ExecContext(ctx,"DROP TABLE IF EXISTS bootstrap_incoming");e!=nil{return 0,e}
 if kind=="common"{if e=s.buildDayState(ctx,db,m,d);e!=nil{return 0,e};if e=s.buildOverviewDay(ctx,db,m,d);e!=nil{return 0,e}}
 return n,nil
}
func checkBootstrapIdentityDays(ctx context.Context,s *Store,db *sql.DB,m Manifest,kind string)error{
 paths:=[]string{}
 for _,f:=range m.Files{k,_,ok:=pathKindDay(f.Path);if ok&&k==kind{paths=append(paths,quote(filepath.Join(s.Root,f.Path)))}}
 if len(paths)<2{return nil}
 var duplicates int64
 if e:=db.QueryRowContext(ctx,"SELECT count(*) FROM (SELECT site,source_id FROM read_parquet(["+strings.Join(paths,",")+"]) GROUP BY site,source_id HAVING count(*)>1 LIMIT 1)").Scan(&duplicates);e!=nil{return e}
 if duplicates!=0{return errors.New("bootstrap contains cross-day duplicate event identities: "+kind)}
 return nil
}
func checkBootstrapFiles(root string)error{
 if _,e:=os.Stat(filepath.Join(root,restorePendingFile));e==nil{return errors.New("staged restore requires backup prepare before startup")}else if !errors.Is(e,os.ErrNotExist){return e}
 if _,e:=os.Stat(filepath.Join(root,incompleteBootstrap));e==nil{return errors.New("incomplete bootstrap; do not start service; rebuild into an empty directory")}else if !errors.Is(e,os.ErrNotExist){return e}
 if _,e:=os.Stat(filepath.Join(root,bootstrapMetaFile));e==nil{
  for _,name:=range []string{"CURRENT","MODE","SOURCE_IDENTITY"}{if _,e=os.Stat(filepath.Join(root,name));e!=nil{return errors.New("bootstrap missing required file: "+name)}}
 }else if !errors.Is(e,os.ErrNotExist){return e}
 return nil
}
func validateBootstrapStartup(root string,m Manifest)error{
 var meta BootstrapMeta
 if e:=readBootstrapJSON(filepath.Join(root,bootstrapMetaFile),&meta);errors.Is(e,os.ErrNotExist){return nil}else if e!=nil{return e}
 if m.ID!=meta.SnapshotID{return nil} // ordinary sync has already advanced
 return validateBootstrapMeta(root,m,meta)
}
func validateBootstrapMeta(root string,m Manifest,meta BootstrapMeta)error{
 if meta.Version!=bootstrapVersion||meta.RuleVersion!=RuleVersion||meta.SnapshotID!=m.ID||meta.CoverageStart!=m.CoverageStart||meta.Cutoff!=m.DataAsOf||meta.LocalSite==""||meta.SourceIdentity==""||meta.OverlapSeconds<300||meta.OverlapSeconds>86400||!validBulkRange(meta.CoverageStart,meta.Cutoff)||meta.Cutoff>time.Now().Unix(){return errors.New("bootstrap metadata incompatible with CURRENT")}
 digest,e:=snapshot.Digest(filepath.Join(root,"manifests",m.ID+".json"));if e!=nil{return e};if digest!=meta.ManifestSHA256{return errors.New("bootstrap manifest checksum mismatch")}
 counts:=map[string]int64{}
 for _,f:=range m.Files{k,_,ok:=pathKindDay(f.Path);if !ok{return errors.New("invalid bootstrap partition")};if kindValid(k){counts[k]+=f.Rows}}
 overlap:=meta.Cutoff-int64(meta.OverlapSeconds);if overlap<meta.CoverageStart{overlap=meta.CoverageStart}
 for _,kind:=range kinds{
  p,ok:=m.Progress[kind];n,logicalOK:=meta.LogicalRows[kind];r,sourceOK:=meta.SourceRows[kind]
  if !ok||!logicalOK||!sourceOK||r<n||n!=counts[kind]||p.New!=(Cursor{Stamp:meta.Cutoff*specs[kind].Scale})||p.AsOf!=meta.Cutoff||p.HandoffFrom!=overlap{return errors.New("invalid bootstrap count or watermark: "+kind)}
 }
 mode,e:=readBootstrapText(filepath.Join(root,"MODE"));if e!=nil||mode!="mirror"{return errors.New("invalid bootstrap mode")}
 bound,e:=readBootstrapText(filepath.Join(root,"SOURCE_IDENTITY"));if e!=nil{return e}
 if bound!=meta.SourceIdentity {
  var b bootstrapBinding
  if e=readBootstrapJSON(filepath.Join(root,bootstrapBindingFile),&b);e!=nil||b.SourceIdentity!=meta.SourceIdentity||b.TargetIdentity!=bound||b.SnapshotID!=m.ID||b.CheckedAnchors!=len(meta.Anchors)||b.CheckedAnchors==0{return errors.New("invalid bootstrap source binding")}
 }
 return nil
}
func verifyBootstrapLocked(root string)(BootstrapMeta,error){
 var meta BootstrapMeta
 if e:=checkBootstrapFiles(root);e!=nil{return meta,e}
 if e:=readBootstrapJSON(filepath.Join(root,bootstrapMetaFile),&meta);e!=nil{return meta,e}
 s,e:=NewStore(root,400,0);if e!=nil{return meta,e}
 if e=validateBootstrapMeta(root,s.Current(),meta);e!=nil{return meta,e}
 return meta,nil
}
func verifyBootstrap(root string)(BootstrapMeta,error){
 root,e:=filepath.Abs(root);if e!=nil{return BootstrapMeta{},e}
 unlock,e:=lockRoot(root);if e!=nil{return BootstrapMeta{},e};defer unlock()
 return verifyBootstrapLocked(root)
}
func rebindBootstrap(ctx context.Context,root string,target bulkSource,targetID,site,expected string)(bootstrapBinding,error){
 var result bootstrapBinding
 root,e:=filepath.Abs(root);if e!=nil{return result,e}
 unlock,e:=lockRoot(root);if e!=nil{return result,e};defer unlock()
 meta,e:=verifyBootstrapLocked(root);if e!=nil{return result,e}
 if expected!=meta.SourceIdentity||site!=meta.LocalSite||targetID==""{return result,errors.New("expected original identity or stable local site mismatch")}
 bound,e:=readBootstrapText(filepath.Join(root,"SOURCE_IDENTITY"));if e!=nil{return result,e}
 if bound!=meta.SourceIdentity&&bound!=targetID{return result,errors.New("bootstrap already bound to a different target")}
 if e=inventoryForBootstrap(ctx,target);e!=nil{return result,e}
 if e=verifyAnchors(ctx,target,meta.Anchors);e!=nil{return result,e}
 result=bootstrapBinding{SnapshotID:meta.SnapshotID,SourceIdentity:meta.SourceIdentity,TargetIdentity:targetID,CheckedAnchors:len(meta.Anchors),BoundAt:time.Now().Unix()}
 if e=durableJSON(filepath.Join(root,bootstrapBindingFile),result);e!=nil{return result,e}
 if e=writeBootstrapText(filepath.Join(root,"SOURCE_IDENTITY"),targetID);e!=nil{return result,e}
 if e=persistSourceSite(root,site);e!=nil{return result,e}
 return result,nil
}
