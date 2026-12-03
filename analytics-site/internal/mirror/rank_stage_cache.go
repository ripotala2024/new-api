package mirror

import (
 "crypto/sha256"
 "encoding/hex"
 "encoding/json"
 "errors"
 "fmt"
 "os"
 "path/filepath"
 "time"
)

type rankStageFile struct{path string;size int64;modified time.Time}
type rankStageEntry struct{
 root string
 paths [][]string
 files []rankStageFile
 bytes int64
}
func rankStageFingerprint(m Manifest,paths,digests []string)string{
 // Paths are immutable and their checksums bind the actual manifest version.
 // Include the exact projection and rule to prevent reuse after semantic change.
 b,_:=json.Marshal(struct{Schema int;Rule,Columns string;Paths,Digests []string}{m.SchemaVersion,m.RuleVersion,adminRankColumns,paths,digests})
 h:=sha256.Sum256(b);return hex.EncodeToString(h[:])
}
func rankStageKey(c rankInputChunk,coarse int)string{
 if c.fingerprint==""{return ""}
 return fmt.Sprintf("%d:%s",coarse,c.fingerprint)
}
func readRankStage(root,dir string,coarse int)(rankStageEntry,error){
 entry:=rankStageEntry{root:root,paths:make([][]string,coarse)}
 for b:=0;b<coarse;b++{
  folder:=filepath.Join(dir,fmt.Sprintf("rank_bucket=%d",b))
  files,e:=os.ReadDir(folder)
  if errors.Is(e,os.ErrNotExist){continue};if e!=nil{return entry,e}
  for _,file:=range files{
   if filepath.Ext(file.Name())!=".parquet"{continue}
   path:=filepath.Join(folder,file.Name())
   info,e:=os.Lstat(path);if e!=nil{return entry,e}
   if !info.Mode().IsRegular(){return entry,errors.New("invalid rank scratch file")}
   entry.bytes+=info.Size()
   entry.files=append(entry.files,rankStageFile{path,info.Size(),info.ModTime()})
   entry.paths[b]=append(entry.paths[b],quote(path))
  }
 }
 return entry,nil
}
func(e rankStageEntry)valid()bool{
 if e.root==""{return false}
 info,err:=os.Lstat(e.root);if err!=nil||!info.IsDir()||info.Mode()&os.ModeSymlink!=0{return false}
 for _,f:=range e.files{
  info,err:=os.Lstat(f.path)
  if err!=nil||!info.Mode().IsRegular()||info.Size()!=f.size||!info.ModTime().Equal(f.modified){return false}
 }
 return true
}
func(s *Store) pruneRankStage(chunks []rankInputChunk,coarse int,budget int64)error{
 wanted:=map[string]bool{}
 for _,c:=range chunks{if key:=rankStageKey(c,coarse);key!=""{wanted[key]=true}}
 var used int64
 for key,e:=range s.rankStage{
  if wanted[key]&&e.valid()&&e.bytes<=budget-used{used+=e.bytes;continue}
  if err:=os.RemoveAll(e.root);err!=nil{return err}
  delete(s.rankStage,key)
 }
 return nil
}
func(s *Store) clearRankStage(){
 for key,e:=range s.rankStage{
  if os.RemoveAll(e.root)==nil{delete(s.rankStage,key)}
 }
}
