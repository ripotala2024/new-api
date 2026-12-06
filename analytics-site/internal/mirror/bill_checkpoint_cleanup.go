package mirror

import (
 "os"
 "path/filepath"
)

// Terminal success has already been persisted. Delete only its private
// checkpoint, not the published CSV/ZIP or any neighboring bill.
func cleanupPublishedBillCheckpoint(root,id string)error{
 if !validAnalyticsBillID(id){return ErrAnalyticsBillInvalid}
 for _,path:=range []string{filepath.Join(root,"exports"),filepath.Join(root,"exports","bills"),filepath.Join(root,"exports","bills",id)}{
  exists,e:=realExportDir(path);if e!=nil||!exists{return e}
 }
 dir:=filepath.Join(root,"exports","bills",id,".resume")
 exists,e:=realExportDir(dir);if e!=nil||!exists{return e}
 if e=os.RemoveAll(dir);e!=nil{return e}
 return syncBillDir(filepath.Dir(dir))
}
