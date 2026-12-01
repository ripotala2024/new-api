package mirror

import (
 "encoding/json"
 "errors"
 "fmt"
 "os"
 "path/filepath"
 "strings"
 "time"
)

const rootPromotionFile="PROMOTE_DATA_ROOT.json"
const previousDataDir=".restore-previous"

// Only warehouse-owned entries move. The mount itself, stable config,
// credentials, control journal, writer locks, and other local directories
// never move. Old and restored data trees are never merged.
var promotionEntries=[]string{
 "CURRENT","manifests","immutable","MODE","SOURCE_IDENTITY",sourceSiteFile,
 bootstrapMetaFile,bootstrapBindingFile,"restore-binding.json",
 restorePendingFile,incompleteBootstrap,
 "sync-runs.json",backupHistoryFile,consistencyCheckpointName,"bill-exports","exports",
}

type rootPromotion struct{
 Version int `json:"version"`
 Source string `json:"source"`
 Target string `json:"target"`
 Archive string `json:"archive"`
 Previous string `json:"previous"`
 Snapshot string `json:"snapshot"`
 Identity string `json:"identity"`
 Site string `json:"site"`
 Phase string `json:"phase"`
 OldEntries []string `json:"old_entries"`
 NewEntries []string `json:"new_entries"`
 RequestedAt int64 `json:"requested_at"`
}
func promotionPathInside(parent,child string)bool{
 rel,e:=filepath.Rel(parent,child)
 return e==nil&&(rel=="."||rel!=".."&&!strings.HasPrefix(rel,".."+string(filepath.Separator)))
}
func validPromotionTarget(rel string)bool{
 if rel=="."{return true}
 first:=strings.Split(rel,string(filepath.Separator))[0]
 return !strings.HasPrefix(first,".")&&first!="immutable"&&first!="manifests"
}
func promotionEntryAllowed(name string)bool{
 for _,x:=range promotionEntries{if name==x{return true}};return false
}
func validPromotionEntries(list []string)bool{
 seen:=map[string]bool{}
 for _,name:=range list{if !promotionEntryAllowed(name)||seen[name]{return false};seen[name]=true}
 return true
}
func validRootPromotion(base string,p rootPromotion)bool{
 if p.Version!=1||!validBackupSnapshotID(p.Snapshot)||p.Identity==""||p.Site==""||p.RequestedAt<=0||p.Phase!="archive"&&p.Phase!="install"||!validPromotionTarget(p.Target)||!validPromotionEntries(p.OldEntries)||!validPromotionEntries(p.NewEntries){return false}
 for _,name:=range []string{"CURRENT","manifests","immutable","MODE","SOURCE_IDENTITY"}{
  found:=false;for _,x:=range p.NewEntries{if x==name{found=true}};if !found{return false}
 }
 for _,rel:=range []string{p.Source,p.Target,p.Archive,p.Previous}{if _,e:=managedRootPath(base,rel,false);e!=nil{return false}}
 if !strings.HasPrefix(p.Archive,previousDataDir+string(filepath.Separator))||p.Source=="."||p.Source==p.Target||p.Source==p.Archive||p.Previous==p.Target||p.Previous==p.Source{return false}
 if promotionPathInside(filepath.Join(base,p.Source),filepath.Join(base,p.Target))||promotionPathInside(filepath.Join(base,p.Source),filepath.Join(base,p.Archive))||promotionPathInside(filepath.Join(base,p.Archive),filepath.Join(base,p.Source)){return false}
 if p.Target!="."&&(promotionPathInside(filepath.Join(base,p.Target),filepath.Join(base,p.Source))||promotionPathInside(filepath.Join(base,p.Target),filepath.Join(base,p.Archive))){return false}
 return true
}
func readRootPromotion(base string)(rootPromotion,bool,error){
 var p rootPromotion
 path:=filepath.Join(base,rootPromotionFile)
 raw,e:=readSmallBackupFile(path,64*1024)
 if errors.Is(e,os.ErrNotExist){return p,false,nil}
 if e!=nil{return p,false,e}
 if json.Unmarshal(raw,&p)!=nil||!validRootPromotion(base,p){return p,false,errors.New("invalid restore promotion journal")}
 return p,true,nil
}
func promotionEntryExists(root,name string)(bool,error){
 st,e:=os.Lstat(filepath.Join(root,name))
 if errors.Is(e,os.ErrNotExist){return false,nil}
 if e!=nil{return false,e}
 if !st.Mode().IsRegular()&&!st.IsDir(){return false,errors.New("unsafe warehouse entry during restore promotion")}
 return true,nil
}
func promotionInventory(root string)([]string,error){
 out:=[]string{}
 for _,name:=range promotionEntries{
  exists,e:=promotionEntryExists(root,name);if e!=nil{return nil,e}
  if exists{out=append(out,name)}
 }
 return out,nil
}
// Replay an interrupted rename without overwriting or discarding either
// side. Both parents are fsynced even when the rename already happened.
func movePromotionEntry(from,to,name string)error{
 a,e:=promotionEntryExists(from,name);if e!=nil{return e}
 b,e:=promotionEntryExists(to,name);if e!=nil{return e}
 if a==b{return fmt.Errorf("ambiguous restore promotion entry: %s",name)}
 if a{if e=os.Rename(filepath.Join(from,name),filepath.Join(to,name));e!=nil{return e}}
 if e=syncBootstrapDir(from);e!=nil{return e}
 return syncBootstrapDir(to)
}
func verifyPromotionWarehouse(root string,source Source,expected string)(string,error){
 identity,e:=source.Identity();if e!=nil{return "",e}
 if e=validateActivationRoot(root,identity,false);e!=nil{return "",e}
 if e=validateSourceSite(root,source.LocalSite);e!=nil{return "",e}
 store,e:=NewStore(root,400,0);if e!=nil{return "",e}
 m:=store.Current()
 if !validBackupSnapshotID(m.ID)||expected!=""&&m.ID!=expected{return "",errors.New("selected restore snapshot changed")}
 if e=validateBootstrapStartup(root,m);e!=nil{return "",e}
 return m.ID,nil
}
// Caller owns stable control and fixed-root locks. A selected legacy active
// staging root is promoted at its CURRENT (including already committed
// catchup); a newly scheduled restore must match its chosen snapshot exactly.
func promoteSelectedDataRoot(base,target string,source Source,automatic ...bool)error{
 a,found,e:=readDataActivation(base);if e!=nil{return e}
 p,pending,e:=readRootPromotion(base);if e!=nil{return e}
 if !pending&&!found{return nil}
 // Legacy off/empty deployments ignored old pointer records. Never replay
 // one simply because a new binary enables fixed-root restore by default.
 if len(automatic)>0&&automatic[0]&&found&&!a.FixedRoot{
  if pending{return errors.New("legacy restore promotion requires explicit control volume review")}
  return nil
 }
 fixed,e:=managedRootPath(base,target,true);if e!=nil{return e}
 if !pending&&a.Active==target{
  identity,e:=source.Identity();if e!=nil{return e}
  if e=validateActivationRoot(fixed,identity,false);e!=nil{return e}
  if e=validateSourceSite(fixed,source.LocalSite);e!=nil{return e}
  // A legacy rollback can already point to the configured root. Consume
  // its expected snapshot once, otherwise later successful sync would
  // look like corruption on the following restart.
  if a.ExpectedSnapshot!=""{
   if _,e=verifyPromotionWarehouse(fixed,source,a.ExpectedSnapshot);e!=nil{return e}
   a.ExpectedSnapshot=""
   return durableJSON(filepath.Join(base,activationFile),a)
  }
  // The ordinary startup loads and verifies CURRENT immediately after
  // this check; avoid hashing a large warehouse twice on every restart.
  return nil
 }
 if !found{return errors.New("restore promotion has no activation record")}
 identity,e:=source.Identity();if e!=nil{return e}
 selected:=a.Active
 if pending{
  if p.Target!=target||p.Identity!=identity||p.Site!=source.LocalSite||a.Active!=p.Source&&!(a.Active==p.Target&&a.Previous==p.Previous&&p.Phase=="install"){return errors.New("restore promotion journal does not match selected source or data root")}
  selected=p.Source
 }
 src,e:=managedRootPath(base,selected,true);if e!=nil{return e}
 if selected==target||promotionPathInside(src,fixed)||target!="."&&promotionPathInside(fixed,src){return errors.New("overlapping restore data directories")}
 u,e:=lockRoot(src);if e!=nil{return e};defer u()
 if !pending{
  id,e:=verifyPromotionWarehouse(src,source,a.ExpectedSnapshot);if e!=nil{return e}
  oldEntries,e:=promotionInventory(fixed);if e!=nil{return e}
  newEntries,e:=promotionInventory(src);if e!=nil{return e}
  parent:=filepath.Join(base,previousDataDir)
  if e=os.MkdirAll(parent,0700);e!=nil{return e}
  if _,e=managedRootPath(base,previousDataDir,true);e!=nil{return e}
  archiveRel:=filepath.Join(previousDataDir,fmt.Sprintf("activation-%019d",time.Now().UnixNano()))
  archive:=filepath.Join(base,archiveRel)
  if e=os.Mkdir(archive,0700);e!=nil{return e}
  if e=syncBootstrapDir(parent);e!=nil{return e}
  previous:=a.Previous
  if previous==target{previous=archiveRel}
  p=rootPromotion{Version:1,Source:selected,Target:target,Archive:archiveRel,Previous:previous,Snapshot:id,Identity:identity,Site:source.LocalSite,Phase:"archive",OldEntries:oldEntries,NewEntries:newEntries,RequestedAt:a.RequestedAt}
  if !validRootPromotion(base,p){return errors.New("unsafe restore promotion plan")}
  if e=durableJSON(filepath.Join(base,rootPromotionFile),p);e!=nil{return e}
 }
 return resumeRootPromotion(base,p,source)
}
func resumeRootPromotion(base string,p rootPromotion,source Source)error{
 if !validRootPromotion(base,p){return errors.New("invalid restore promotion plan")}
 src,e:=managedRootPath(base,p.Source,true);if e!=nil{return e}
 fixed,e:=managedRootPath(base,p.Target,true);if e!=nil{return e}
 archive,e:=managedRootPath(base,p.Archive,true);if e!=nil{return e}
 if p.Phase=="archive"{
  for _,name:=range p.OldEntries{if e=movePromotionEntry(fixed,archive,name);e!=nil{return e}}
  if names,e:=promotionInventory(fixed);e!=nil||len(names)!=0{return errors.New("fixed root is not empty after archiving")}
  p.Phase="install"
  if e=durableJSON(filepath.Join(base,rootPromotionFile),p);e!=nil{return e}
 }
 for _,name:=range p.NewEntries{if e=movePromotionEntry(src,fixed,name);e!=nil{return e}}
 if names,e:=promotionInventory(src);e!=nil||len(names)!=0{return errors.New("restore source still contains warehouse entries")}
 if _,e=verifyPromotionWarehouse(fixed,source,p.Snapshot);e!=nil{return e}
 // Publish the fixed root only once every warehouse entry is installed and
 // CURRENT is verified. The journal fences startup until this is durable.
 if _,e=managedRootPath(base,p.Previous,true);e!=nil{return e}
 if e=durableJSON(filepath.Join(base,activationFile),dataActivation{Version:1,Active:p.Target,Previous:p.Previous,RequestedAt:p.RequestedAt,FixedRoot:true});e!=nil{return e}
 if e=os.Remove(filepath.Join(base,rootPromotionFile));e!=nil{return e}
 return syncBootstrapDir(base)
}
