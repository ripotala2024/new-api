package mirror

import (
 "context"
 "errors"
 "io"
 "os"
 "path/filepath"
 "strings"
)

var errBackupDisk=errors.New("backup staging disk reserve or total budget exceeded")
var errBackupArchiveLimit=errors.New("backup archive size or expansion limit exceeded")
const backupMinimumReserve uint64=1024*1024*1024

func(s *Store) backupReserve()uint64{
 b:=s.Budget()
 s.engineMu.Lock();active:=s.engine.ActiveBudget;s.engineMu.Unlock()
 if active.SpillMB>b.SpillMB{b.SpillMB=active.SpillMB}
 reserve:=uint64(512*1024*1024)+uint64(b.SpillMB+s.reservedSpillMB)*1000000
 if reserve<backupMinimumReserve{return backupMinimumReserve};return reserve
}
func(s *Server) backupReserve()uint64{
 reserve:=s.store.backupReserve()
 st:=s.syncer.Status()
 if st.Running&&(st.Bulk.State=="running"||st.Bulk.State=="stopping"){
  bulk:=uint64(512*1024*1024)+uint64(st.Bulk.Budget.SpillMB+s.store.reservedSpillMB)*1000000
  if bulk>reserve{reserve=bulk}
 }
 return reserve
}
func(c BackupConfig) stagingLimit()int64{
 if c.StagingLimitMB==0{return maxBackupArchiveSize}
 return int64(c.StagingLimitMB)*1024*1024
}
func backupStageBudget(dir string,cfg BackupConfig)(int64,error){
 remaining:=cfg.stagingLimit()
 entries,e:=os.ReadDir(dir);if e!=nil{return 0,e}
 for _,entry:=range entries{
  // Local targets contain final archives, which are not temporary files.
  // S3 staging is a dedicated directory; include legacy/orphan files.
  if cfg.Target=="local"&&!strings.HasPrefix(entry.Name(),".analytics-backup-"){continue}
  info,e:=entry.Info();if e!=nil{return 0,e}
  if !info.Mode().IsRegular(){return 0,errBackupDisk}
  if info.Size()>remaining{return 0,errBackupDisk};remaining-=info.Size()
 }
 if remaining<=0{return 0,errBackupDisk}
 _,free,known:=storageCapacity(dir)
 reserve:=backupMinimumReserve;if cfg.reserveBytes!=nil{reserve=cfg.reserveBytes()}
 if !known||free<=reserve{return 0,errBackupDisk}
 if free-reserve<uint64(remaining){remaining=int64(free-reserve)}
 return remaining,nil
}
type backupBudgetWriter struct{
 ctx context.Context
 w io.Writer
 remaining int64
 free func()(uint64,bool)
 reserve func()uint64
}
func(w *backupBudgetWriter) Write(p []byte)(int,error){
 if e:=w.ctx.Err();e!=nil{return 0,e}
 if int64(len(p))>w.remaining{return 0,errBackupDisk}
 reserve:=backupMinimumReserve;if w.reserve!=nil{reserve=w.reserve()}
 free,known:=w.free()
 if !known||free<=reserve||uint64(len(p))>free-reserve{return 0,errBackupDisk}
 n,e:=w.w.Write(p);w.remaining-=int64(n);return n,e
}
// Reject staging configured to the entire data root, which would make the
// aggregate staging budget ambiguous and mix live data with temporary files.
func backupStagePath(root,dir string)error{
 if e:=os.MkdirAll(dir,0700);e!=nil{return e}
 realRoot,e:=filepath.EvalSymlinks(root);if e!=nil{return e}
 realDir,e:=filepath.EvalSymlinks(dir);if e!=nil{return e}
 if realRoot==realDir{return errBackupDisk}
 rel,e:=filepath.Rel(realRoot,realDir);if e!=nil{return e}
 for _,name:=range []string{"immutable","manifests","spill","exports","rank-work"}{
  if rel==name||strings.HasPrefix(rel,name+string(filepath.Separator)){return errBackupDisk}
 }
 return nil
}
