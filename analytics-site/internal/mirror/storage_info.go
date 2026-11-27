package mirror

import (
 "os"
 "path/filepath"
 "time"
)

type StorageInfo struct {
 Path string `json:"path"`
 CapacityKnown bool `json:"capacity_known"`
 CapacityBytes uint64 `json:"capacity_bytes"`
 FreeBytes uint64 `json:"free_bytes"`
 ActiveSizeKnown bool `json:"active_size_known"`
 ActiveBytes int64 `json:"active_bytes"`
 SnapshotID string `json:"snapshot_id"`
 SampledAt int64 `json:"sampled_at"`
}

// The active manifest is bounded and immutable. Never recursively walk old
// snapshots or spill files on every two-second status poll.
func (s *Server) storageInfo(m Manifest) StorageInfo {
 s.storageMu.Lock()
 defer s.storageMu.Unlock()
 now:=time.Now().Unix()
 out:=s.lastStorage
 if out.SampledAt==0||now-out.SampledAt>=60 {
  out=StorageInfo{Path:s.store.Root,SnapshotID:m.ID,SampledAt:now,ActiveSizeKnown:true}
  for _,f:=range m.Files {
   info,err:=os.Stat(filepath.Join(s.store.Root,f.Path))
   if err!=nil||!info.Mode().IsRegular(){out.ActiveSizeKnown=false;break}
   out.ActiveBytes+=info.Size()
  }
  s.lastStorage=out
 }
 out.CapacityBytes,out.FreeBytes,out.CapacityKnown=storageCapacity(s.store.Root)
 return out
}
