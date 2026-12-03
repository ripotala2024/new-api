package mirror

import (
 "encoding/json"
 "errors"
 "os"
 "path/filepath"
)

const sourceSiteFile="source-site.json"
type sourceSiteMetadata struct{
 Version int `json:"version"`
 LocalSite string `json:"local_site"`
}

// New archives explicitly retain the stable site identifier. For older
// bootstrap packages the original bootstrap metadata supplies it. Other
// legacy backups still require the explicit same-lineage acknowledgement
// and the existing PG anchor comparison during cross-endpoint restore.
func validateSourceSite(root,site string)error{
 raw,e:=readSmallBackupFile(filepath.Join(root,sourceSiteFile),64*1024)
 if e==nil{
  var m sourceSiteMetadata
  if json.Unmarshal(raw,&m)!=nil||m.Version!=1||m.LocalSite==""||m.LocalSite!=site{return errors.New("stable source site does not match restored data")}
  return nil
 }
 if !errors.Is(e,os.ErrNotExist){return e}
 raw,e=readSmallBackupFile(filepath.Join(root,bootstrapMetaFile),maxBackupManifestSize)
 if errors.Is(e,os.ErrNotExist){return nil}
 if e!=nil{return e}
 var meta BootstrapMeta
 if json.Unmarshal(raw,&meta)!=nil||meta.LocalSite==""||meta.LocalSite!=site{return errors.New("stable source site differs from bootstrap")}
 return nil
}
func persistSourceSite(root,site string)error{
 if e:=validateSourceSite(root,site);e!=nil{return e}
 return durableJSON(filepath.Join(root,sourceSiteFile),sourceSiteMetadata{Version:1,LocalSite:site})
}
