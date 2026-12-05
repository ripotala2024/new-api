package mirror

import (
 "context"
 "crypto/sha256"
 "encoding/hex"
 "encoding/json"
 "errors"
 "fmt"
 "io"
 "os"
 "path/filepath"
 "strconv"
 "strings"
)

const exportCheckpointMaxBytes int64=2<<20
var errExportCheckpoint=errors.New("invalid export scan checkpoint")

// Internal, trusted call sites only. The synchronous export and bill day
// retain their original ephemeral scan paths until explicitly opted in.
type exportCheckpointKey struct{}

type exportCheckpointNode struct {
 Split bool `json:"split,omitempty"`
 Rows int64 `json:"rows,omitempty"`
 Bytes int64 `json:"bytes,omitempty"`
 SHA256 string `json:"sha256,omitempty"`
}
type exportCheckpointJournal struct {
 Version int `json:"version"`
 Fingerprint string `json:"fingerprint"`
 Parts int `json:"parts"`
 Nodes map[string]exportCheckpointNode `json:"nodes"`
}
type exportCheckpoint struct {
 dir string
 journal exportCheckpointJournal
 held int64
}

func exportFingerprint(v any)(string,error){
 raw,e:=json.Marshal(v);if e!=nil{return "",e}
 return digestBytes(raw),nil
}
func validExportDigest(s string)bool{
 b,e:=hex.DecodeString(s);return e==nil&&len(b)==sha256.Size&&s==strings.ToLower(s)
}
func validExportPart(n,b int)bool{return n>=1&&n<=maxValidationSegments&&n&(n-1)==0&&b>=0&&b<n}
func exportLeafKey(n,b int)string{return fmt.Sprintf("%04d-%04d",n,b)}
func exportLeafFile(key string)string{return "leaf-"+key+".gob"}
func validExportLeafKey(key string)bool{
 if len(key)!=9||key[4]!='-'{return false}
 n,e:=strconv.Atoi(key[:4]);if e!=nil{return false}
 b,e:=strconv.Atoi(key[5:]);return e==nil&&validExportPart(n,b)&&key==exportLeafKey(n,b)
}

func readExportJSON(path string,limit int64,dst any)error{
 st,e:=os.Lstat(path);if e!=nil{return e}
 if !st.Mode().IsRegular()||st.Mode().Perm()&0077!=0||st.Size()>limit{return errExportCheckpoint}
 f,e:=os.Open(path);if e!=nil{return e};defer f.Close()
 raw,e:=io.ReadAll(io.LimitReader(f,limit+1));if e!=nil{return e}
 if int64(len(raw))>limit||json.Unmarshal(raw,dst)!=nil{return errExportCheckpoint}
 return nil
}

// The caller already owns the data-root writer lock and the export gate.
// Commit metadata only after each run file and its directory are durable.
func (cp *exportCheckpoint) save()error{
 data,e:=json.Marshal(cp.journal);if e!=nil{return e}
 if int64(len(data))>exportCheckpointMaxBytes{return errExportCheckpoint}
 temp:=filepath.Join(cp.dir,".checkpoint.tmp")
 f,e:=os.OpenFile(temp,os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600);if e!=nil{return e}
 defer os.Remove(temp);defer f.Close()
 if _,e=f.Write(data);e!=nil{return e}
 if e=f.Sync();e!=nil{return e}
 if e=f.Close();e!=nil{return e}
 if e=os.Rename(temp,filepath.Join(cp.dir,"checkpoint.json"));e!=nil{return e}
 return syncBillDir(cp.dir)
}
func (cp *exportCheckpoint) put(n,b int,node exportCheckpointNode)error{
 cp.journal.Nodes[exportLeafKey(n,b)]=node
 return cp.save()
}
func verifyExportRun(ctx context.Context,path string,node exportCheckpointNode)error{
 st,e:=os.Lstat(path);if e!=nil{return e}
 if !st.Mode().IsRegular()||st.Mode().Perm()&0077!=0||st.Size()!=node.Bytes||!validExportDigest(node.SHA256){return errExportCheckpoint}
 f,e:=os.Open(path);if e!=nil{return e};defer f.Close()
 hash:=sha256.New()
 buf:=make([]byte,64<<10)
 for{
  if e=ctx.Err();e!=nil{return e}
  n,e:=f.Read(buf)
  if n>0{_,_=hash.Write(buf[:n])}
  if errors.Is(e,io.EOF){break}
  if e!=nil{return e}
 }
 if hex.EncodeToString(hash.Sum(nil))!=node.SHA256{return errExportCheckpoint}
 return nil
}
func openExportCheckpoint(ctx context.Context,dir string,m Manifest,spec exportScanSpec,initial int,budget *analyticsBillBudget)(*exportCheckpoint,error){
 if !validExportPart(initial,0){return nil,errExportCheckpoint}
 fingerprint,e:=exportFingerprint(struct{
  Version int
  Manifest Manifest
  Start,End int64
  Predicate string
  Args []any
  Bill bool
 }{1,m,spec.start,spec.end,spec.predicate,spec.args,spec.bill})
 if e!=nil{return nil,e}
 if e=os.Mkdir(dir,0700);e!=nil&&!errors.Is(e,os.ErrExist){return nil,e}
 st,e:=os.Lstat(dir);if e!=nil{return nil,e}
 if !st.IsDir()||st.Mode().Perm()&0077!=0{return nil,errExportCheckpoint}
 if e=syncBillDir(filepath.Dir(dir));e!=nil{return nil,e}
 cp:=&exportCheckpoint{dir:dir,journal:exportCheckpointJournal{Version:1,Fingerprint:fingerprint,Parts:initial,Nodes:map[string]exportCheckpointNode{}}}
 e=readExportJSON(filepath.Join(dir,"checkpoint.json"),exportCheckpointMaxBytes,&cp.journal)
 fresh:=errors.Is(e,os.ErrNotExist)
 if e!=nil&&!fresh{return nil,e}
 j:=cp.journal
 if j.Version!=1||j.Fingerprint!=fingerprint||!validExportPart(j.Parts,0)||j.Nodes==nil||len(j.Nodes)>2*maxValidationSegments-1{return nil,errExportCheckpoint}
 // Validate the complete split tree. A finished parent and a descendant
 // cannot coexist; missing descendants of recorded splits are unfinished.
 seen:=0
 var validate func(int,int)error
 validate=func(n,b int)error{
  if e:=ctx.Err();e!=nil{return e}
  key:=exportLeafKey(n,b);node,ok:=j.Nodes[key];if !ok{return nil}
  seen++
  if node.Split{
   if n>=maxValidationSegments||node.Rows!=0||node.Bytes!=0||node.SHA256!=""{return errExportCheckpoint}
   if e:=validate(n*2,b);e!=nil{return e};return validate(n*2,b+n)
  }
  if node.Rows<0||node.Bytes<0||!validExportDigest(node.SHA256)||(node.Rows==0)!=(node.Bytes==0){return errExportCheckpoint}
  if e:=budget.reserve(node.Bytes);e!=nil{return e}
  cp.held+=node.Bytes
  return verifyExportRun(ctx,filepath.Join(dir,exportLeafFile(key)),node)
 }
 // Reserve all checkpoint bytes before new calculation, even if a saved
 // leaf lies later in traversal order. Budget both metadata generations.
 if e=budget.reserve(2*exportCheckpointMaxBytes);e!=nil{return nil,e}
 for b:=0;b<j.Parts;b++{if e=validate(j.Parts,b);e!=nil{return nil,e}}
 if seen!=len(j.Nodes){return nil,errExportCheckpoint}
 entries,e:=os.ReadDir(dir);if e!=nil{return nil,e}
 for _,entry:=range entries{
  name:=entry.Name()
  if name=="checkpoint.json"{continue}
  if name==".checkpoint.tmp"{
   if !entry.Type().IsRegular(){return nil,errExportCheckpoint}
   if e=os.Remove(filepath.Join(dir,name));e!=nil{return nil,e};continue
  }
  key,ok:=strings.CutPrefix(name,"leaf-")
  if !ok||!strings.HasSuffix(key,".gob")||!entry.Type().IsRegular(){return nil,errExportCheckpoint}
  key=strings.TrimSuffix(key,".gob")
  if !validExportLeafKey(key){return nil,errExportCheckpoint}
  if node,ok:=j.Nodes[key];ok&&!node.Split{continue}
  // Crash between writing the run and committing its receipt.
  if e=os.Remove(filepath.Join(dir,name));e!=nil{return nil,e}
 }
 if fresh{if e=cp.save();e!=nil{return nil,e}}
 return cp,nil
}

// Use the original partition plan regardless of a changed runtime budget.
// Recursive resource splits are persisted before processing either child.
func (cp *exportCheckpoint) scan(ctx context.Context,set *exportRunSet,produce func(int,int,string)(exportRun,error))([]exportRun,error){
 runs:=[]exportRun{}
 var visit func(int,int)error
 visit=func(n,b int)error{
  if e:=ctx.Err();e!=nil{return e}
  key:=exportLeafKey(n,b)
  path:=filepath.Join(cp.dir,exportLeafFile(key))
  if node,ok:=cp.journal.Nodes[key];ok{
   if node.Split{
    if e:=visit(n*2,b);e!=nil{return e};return visit(n*2,b+n)
   }
   if node.Rows>0{runs=append(runs,exportRun{path:path,rows:node.Rows,bytes:node.Bytes,digest:node.SHA256})}
   return nil
  }
  run,e:=produce(n,b,path)
  if e!=nil{
   if !resourceRetryable(e)||n>=maxValidationSegments{return fmt.Errorf("segment %d/%d: %w",b,n,e)}
   if e=cp.put(n,b,exportCheckpointNode{Split:true});e!=nil{return e}
   if e=visit(n*2,b);e!=nil{return e};return visit(n*2,b+n)
  }
  if e=syncBillDir(cp.dir);e!=nil{return e}
  if e=cp.put(n,b,exportCheckpointNode{Rows:run.rows,Bytes:run.bytes,SHA256:run.digest});e!=nil{return e}
  cp.held+=run.bytes
  if run.rows>0{runs=append(runs,run)}
  return nil
 }
 for b:=0;b<cp.journal.Parts;b++{if e:=visit(cp.journal.Parts,b);e!=nil{return nil,e}}
 return runs,nil
}
