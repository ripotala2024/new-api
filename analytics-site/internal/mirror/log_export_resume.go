package mirror

import (
 "context"
 "crypto/sha256"
 "encoding/hex"
 "errors"
 "io"
 "os"
 "path/filepath"
 "strings"

 "github.com/QuantumNous/new-api/analytics-site/internal/snapshotgc"
)

const logExportResumeVersion=1
const maxLogExportRestarts=3
var errLogExportSnapshot=errors.New("LOG_EXPORT_SNAPSHOT_UNAVAILABLE")

// A durable job may outlive the bounded Version cache. The fingerprint was
// accepted under a live GC scope. Never substitute CURRENT or admit this
// older manifest to general queries. Verify the common facts this job uses.
func (s *Store) loadPinnedLogManifest(ctx context.Context,job LogExportJob)(Manifest,error){
 return s.loadPinnedExportManifest(ctx,job.Query.SnapshotID,job.Query.Start,job.Query.End,job.SnapshotHash)
}
func (s *Store) loadPinnedExportManifest(ctx context.Context,id string,start,end int64,snapshotHash string)(Manifest,error){
 var m Manifest
 seq,ok:=snapshotgc.Sequence(id)
 current:=s.Current()
 if !ok||seq<=0||seq>current.Sequence||seq<current.RestoreFloorSequence||!validExportDigest(snapshotHash){return m,errLogExportSnapshot}
 path:=filepath.Join(s.Root,"manifests",id+".json")
 real,e:=filepath.EvalSymlinks(path);if e!=nil||real!=path{return m,errLogExportSnapshot}
 if e=readExportJSON(path,16<<20,&m);e!=nil{return m,errLogExportSnapshot}
 if m.ID!=id||m.Sequence!=seq||m.RuleVersion!=RuleVersion||m.SchemaVersion!=1||m.Timezone!="Asia/Shanghai"||len(m.Files)==0||m.Progress==nil{return m,errLogExportSnapshot}
 digest,e:=exportFingerprint(m)
 if e!=nil||digest!=snapshotHash{return m,errLogExportSnapshot}
 buf:=make([]byte,64<<10)
 for _,file:=range m.Files{
  if e=ctx.Err();e!=nil{return m,e}
  kind,date,ok:=pathKindDay(file.Path)
  if !ok||kind!="common"||date<day(start)||date>day(end-1){continue}
  if filepath.Clean(file.Path)!=file.Path||filepath.IsAbs(file.Path)||!strings.HasPrefix(file.Path,"immutable"+string(filepath.Separator)){return m,errLogExportSnapshot}
  full:=filepath.Join(s.Root,file.Path)
  real,e:=filepath.EvalSymlinks(full);if e!=nil||real!=full{return m,errLogExportSnapshot}
  st,e:=os.Lstat(full);if e!=nil||!st.Mode().IsRegular(){return m,errLogExportSnapshot}
  f,e:=os.Open(full);if e!=nil{return m,errLogExportSnapshot}
  h:=sha256.New()
  e=func()error{
   defer f.Close()
   for{
    if e:=ctx.Err();e!=nil{return e}
    n,e:=f.Read(buf);if n>0{_,_=h.Write(buf[:n])}
    if errors.Is(e,io.EOF){return nil}
    if e!=nil{return e}
   }
  }()
  if e!=nil{return m,e}
  if hex.EncodeToString(h.Sum(nil))!=file.SHA256{return m,errLogExportSnapshot}
 }
 return m,nil
}

// Only the private job directory is inspected. On restart, remove unfinished
// output and disposable merge runs but keep committed scan leaves. Success
// cleanup is allowed only after the terminal journal is durable.
func cleanLogExportAttempt(dir string,success bool)error{
 st,e:=os.Lstat(dir)
 if errors.Is(e,os.ErrNotExist){if success{return nil};return os.Mkdir(dir,0700)}
 if e!=nil{return e}
 if !st.IsDir()||st.Mode().Perm()&0077!=0{return errExportCheckpoint}
 entries,e:=os.ReadDir(dir);if e!=nil{return e}
 for _,entry:=range entries{
  name:=entry.Name();path:=filepath.Join(dir,name)
  switch{
  case name=="scan":
   if !entry.IsDir(){return errExportCheckpoint}
   if success{if e=os.RemoveAll(path);e!=nil{return e}}
  case isExportTempName(name,".export-runs-"):
   if !entry.IsDir(){return errExportCheckpoint}
   if e=os.RemoveAll(path);e!=nil{return e}
  case name=="output.tmp"||isExportTempName(name,"log-export-part-")||!success&&logExportFilename(name):
   if !entry.Type().IsRegular(){return errExportCheckpoint}
   if e=os.Remove(path);e!=nil{return e}
  case success&&logExportFilename(name):
   if !entry.Type().IsRegular(){return errExportCheckpoint}
  default:return errExportCheckpoint
  }
 }
 return syncBillDir(dir)
}
