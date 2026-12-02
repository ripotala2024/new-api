package mirror

import (
 "crypto/aes"
 "crypto/cipher"
 "crypto/rand"
 "encoding/base64"
 "encoding/json"
 "errors"
 "io"
 "os"
 "path/filepath"
 "strconv"
 "strings"
 "sync"
 "time"
)
const runtimeConfigName="runtime-config.json"
const runtimeConfigMax=4*1024*1024
const runtimeHistoryLimit=12
const runtimeConfigAAD="analytics-site/runtime-config/v1"

type runtimeRevision struct{
 Version uint64 `json:"version"`
 At int64 `json:"at"`
 Values map[string]string `json:"values"`
}
type runtimeState struct{
 Current runtimeRevision `json:"current"`
 History []runtimeRevision `json:"history"`
}
type runtimeEnvelope struct{
 Format int `json:"format"`
 Encrypted string `json:"encrypted,omitempty"`
 Plain *runtimeState `json:"plain,omitempty"`
}
type runtimeConfig struct{
 mu sync.Mutex
 dir string
 key []byte
 base map[string]string
 fromEnv map[string]bool
 locked map[string]bool
 fields map[string]runtimeField
 state runtimeState
 active map[string]string
 activeVersion uint64
 exists bool
 broken bool
}
func cloneValues(v map[string]string)map[string]string{out:=map[string]string{};for k,x:=range v{out[k]=x};return out}
func configDirFromEnv()(string,error){
 root:=os.Getenv("ANALYTICS_CONFIG_DIR")
 if root==""{
  base:=os.Getenv("ANALYTICS_RESTORE_CONTROL_DIR")
  if base==""||base=="off"{base=os.Getenv("ANALYTICS_DATA_DIR")}
  if base==""{base="/data"}
  root=filepath.Join(base,".runtime-config")
 }
 dir,e:=filepath.Abs(root);if e!=nil{return "",e}
 data:=os.Getenv("ANALYTICS_DATA_DIR");if data==""{data="/data"}
 for _,base:=range []string{data,os.Getenv("ANALYTICS_RESTORE_CONTROL_DIR")}{
  if base==""||base=="off"{continue}
  base,e=filepath.Abs(base);if e!=nil{return "",e}
  rel,e:=filepath.Rel(base,dir);if e!=nil{return "",e}
  if rel=="."||rel==".restore-staging"||strings.HasPrefix(rel,".restore-staging"+string(filepath.Separator))||rel=="immutable"||strings.HasPrefix(rel,"immutable"+string(filepath.Separator)){return "",errors.New("runtime configuration must be separate from active/restore snapshot directories")}
 }
 return dir,nil
}
func openRuntimeConfig()(*runtimeConfig,func(),error){
 dir,e:=configDirFromEnv();if e!=nil{return nil,nil,e}
 if e=os.MkdirAll(dir,0700);e!=nil{return nil,nil,e}
 real,e:=filepath.EvalSymlinks(dir);if e!=nil||real!=dir{return nil,nil,errors.New("configuration directory must be a stable non-symlink path")}
 st,e:=os.Stat(dir);if e!=nil||!st.IsDir()||st.Mode().Perm()&0077!=0{return nil,nil,errors.New("configuration directory must have mode 0700")}
 unlock,e:=lockRoot(dir);if e!=nil{return nil,nil,e}
 c,e:=readRuntimeConfig(dir,os.LookupEnv)
 if e!=nil{unlock();return nil,nil,e};return c,unlock,nil
}
func readRuntimeConfig(dir string,lookup func(string)(string,bool))(*runtimeConfig,error){
 c:=&runtimeConfig{dir:dir,fields:runtimeFieldMap(),base:map[string]string{},fromEnv:map[string]bool{},locked:map[string]bool{},state:runtimeState{Current:runtimeRevision{Values:map[string]string{}}}}
 for k,f:=range c.fields{
  c.base[k]=f.Default
  if v,ok:=lookup(k);ok&&(v!=""||f.Kind=="text"){c.base[k]=v;c.fromEnv[k]=true}
  if k=="ANALYTICS_BACKUP_S3_PATH_STYLE"{if v,e:=strconv.ParseBool(c.base[k]);e==nil{c.base[k]=strconv.FormatBool(v)}}
  if !runtimeEditable(f){c.locked[k]=true}
 }
 for k,f:=range c.fields{if c.base[k]==""&&f.Default!=""{c.base[k]=f.Default}}
 c.base["ANALYTICS_CONFIG_DIR"]=dir
 if raw:=c.base["ANALYTICS_CONFIG_MASTER_KEY"];raw!=""{
  key,e:=base64.StdEncoding.DecodeString(raw)
  if e!=nil||len(key)!=32{return nil,errors.New("ANALYTICS_CONFIG_MASTER_KEY must be base64-encoded 32 bytes")}
  c.key=key
 }
 // Never retain the key in the effective settings map.
 delete(c.base,"ANALYTICS_CONFIG_MASTER_KEY")
 for _,k:=range strings.Split(c.base["ANALYTICS_CONFIG_LOCKED"],","){
  k=strings.TrimSpace(k);if k==""{continue};if _,ok:=c.fields[k];!ok{return nil,errors.New("unknown ANALYTICS_CONFIG_LOCKED field")};c.locked[k]=true
  if shared:=sharedCustomerAPIKey(k);shared!=""{c.locked[shared]=true}
  // 旧历史回退也不得绕过显式锁定的共享字段。
  for legacy:=range c.fields{if sharedCustomerAPIKey(legacy)==k{c.locked[legacy]=true}}
 }
 c.locked[embedSecretKey]=true;c.locked[embedOriginKey]=true
 path:=filepath.Join(dir,runtimeConfigName)
 st,e:=os.Lstat(path)
 if errors.Is(e,os.ErrNotExist){c.active=c.effective(c.state.Current.Values);return c,nil}
 if e!=nil{return nil,e}
 if !st.Mode().IsRegular()||st.Mode().Perm()&0077!=0||st.Size()>runtimeConfigMax{return nil,errors.New("unsafe runtime configuration file")}
 f,e:=os.Open(path);if e!=nil{return nil,e};defer f.Close()
 b,e:=io.ReadAll(io.LimitReader(f,runtimeConfigMax+1));if e!=nil||len(b)>runtimeConfigMax{return nil,errors.New("runtime configuration exceeds size limit")}
 var envelope runtimeEnvelope
 if json.Unmarshal(b,&envelope)!=nil||envelope.Format!=1{return nil,errors.New("invalid runtime configuration envelope")}
 if envelope.Encrypted!=""{
  if envelope.Plain!=nil||len(c.key)!=32{return nil,errors.New("encrypted runtime configuration requires its original master key")}
  g,e:=runtimeCipher(c.key);if e!=nil{return nil,e}
  blob,e:=base64.StdEncoding.DecodeString(envelope.Encrypted);if e!=nil||len(blob)<g.NonceSize(){return nil,errors.New("invalid encrypted runtime configuration")}
  clear,e:=g.Open(nil,blob[:g.NonceSize()],blob[g.NonceSize():],[]byte(runtimeConfigAAD))
  if e!=nil||json.Unmarshal(clear,&c.state)!=nil{return nil,errors.New("runtime configuration decryption or integrity check failed")}
 }else{
  if envelope.Plain==nil{return nil,errors.New("invalid runtime configuration")}
  c.state=*envelope.Plain
  // Never accept persisted plaintext credentials, even when a key is
  // supplied later. Public settings may be migrated to encryption.
  for _,rev:=range append([]runtimeRevision{c.state.Current},c.state.History...){for k:=range rev.Values{if c.fields[k].Secret{return nil,errors.New("plaintext secret in runtime configuration")}}}
 }
 if e=c.validateState();e!=nil{return nil,e}
 c.exists=true;c.active=c.effective(c.state.Current.Values);c.activeVersion=c.state.Current.Version
 return c,nil
}
func runtimeCipher(key []byte)(cipher.AEAD,error){block,e:=aes.NewCipher(key);if e!=nil{return nil,e};return cipher.NewGCM(block)}
func(c *runtimeConfig) validateState()error{
 if len(c.state.History)>runtimeHistoryLimit||c.state.Current.Values==nil{return errors.New("invalid runtime configuration history")}
 last:=c.state.Current.Version
 for i,rev:=range append([]runtimeRevision{c.state.Current},c.state.History...){
  if i>0&&(rev.Version>=last||rev.Values==nil){return errors.New("invalid runtime configuration revision")};last=rev.Version
  for k,v:=range rev.Values{f,ok:=c.fields[k];if !ok||!runtimeEditable(f)||f.validate(v)!=nil{return errors.New("invalid persisted runtime setting")}}
 }
 return nil
}
func(c *runtimeConfig) effective(overrides map[string]string)map[string]string{
 out:=cloneValues(c.base);for k,v:=range overrides{if !c.locked[k]{out[k]=v}};ignoreRetiredEmbed(out);return out
}
func(c *runtimeConfig) persist(next runtimeState)error{
 var envelope runtimeEnvelope;envelope.Format=1
 if len(c.key)==32{
  clear,e:=json.Marshal(next);if e!=nil{return e}
  g,e:=runtimeCipher(c.key);if e!=nil{return e}
  nonce:=make([]byte,g.NonceSize());if _,e=rand.Read(nonce);e!=nil{return e}
  ciphertext:=g.Seal(nonce,nonce,clear,[]byte(runtimeConfigAAD));envelope.Encrypted=base64.StdEncoding.EncodeToString(ciphertext)
 }else{
  for _,rev:=range append([]runtimeRevision{next.Current},next.History...){for k:=range rev.Values{if c.fields[k].Secret{return errors.New("configure ANALYTICS_CONFIG_MASTER_KEY before saving secret settings")}}}
  envelope.Plain=&next
 }
 b,e:=json.Marshal(envelope);if e!=nil||len(b)>runtimeConfigMax/2{return errors.New("configuration history exceeds size budget")}
 if e=durableJSON(filepath.Join(c.dir,runtimeConfigName),envelope);e!=nil{c.broken=true;return errors.New("runtime configuration persist failed; check disk and restart to verify")}
 c.state=next;c.exists=true;return nil
}
func(c *runtimeConfig) next(values map[string]string)runtimeState{
 history:=append([]runtimeRevision{c.state.Current},c.state.History...)
 if len(history)>runtimeHistoryLimit{history=history[:runtimeHistoryLimit]}
 return runtimeState{Current:runtimeRevision{Version:c.state.Current.Version+1,At:time.Now().Unix(),Values:cloneValues(values)},History:history}
}
func(c *runtimeConfig) candidate(expected uint64,changes map[string]*string,restore *uint64)(map[string]string,error){
 if c.broken{return nil,errors.New("CONFIG_RESTART_REQUIRED")}
 if expected!=c.state.Current.Version{return nil,errors.New("CONFIG_REVISION_CONFLICT")}
 values:=cloneValues(c.state.Current.Values)
 if restore!=nil{
  if len(changes)>0{return nil,errors.New("rollback and edits cannot be combined")}
  found:=false
  for _,rev:=range c.state.History{if rev.Version==*restore{values=cloneValues(rev.Values);found=true;break}}
  if !found{return nil,errors.New("CONFIG_REVISION_NOT_FOUND")}
  // Current operator locks win over a previous Portal value.
  for k:=range values{if c.locked[k]{delete(values,k)}}
 }else{
  if len(changes)==0{return nil,errors.New("no configuration changes")}
  for k,v:=range changes{
   f,ok:=c.fields[k];if !ok||c.locked[k]{return nil,errors.New("CONFIG_FIELD_LOCKED_OR_UNKNOWN")}
   if v==nil{delete(values,k);continue}
   // 旧对客字段只允许清除旧版本留下的 Portal 值，新取值统一写共享字段。
   if sharedCustomerAPIKey(k)!=""{return nil,errors.New("CONFIG_FIELD_LEGACY_READONLY")}
   if k==customerAPIEnabled&&*v==""{return nil,errors.New("invalid "+k)}
   if f.Secret&&len(c.key)!=32{return nil,errors.New("CONFIG_MASTER_KEY_REQUIRED")}
   if e:=f.validate(*v);e!=nil{return nil,e}
   values[k]=*v
  }
 }
 // Drop retired overrides on the next ordinary save/rollback; historical
 // encrypted revisions remain readable and cannot reactivate them.
 delete(values,embedSecretKey);delete(values,embedOriginKey)
 return values,nil
}
func valueGetter(v map[string]string)func(string)string{return func(k string)string{return v[k]}}
func valueLookup(v map[string]string)func(string)(string,bool){return func(k string)(string,bool){x,ok:=v[k];return x,ok&&x!=""}}
func(c *runtimeConfig) pending(values map[string]string)bool{
 for k,f:=range c.fields{if (runtimeEditable(f)||kubeEditable(k))&&f.Apply!="hot"&&values[k]!=c.active[k]{return true}}
 return false
}
func(c *runtimeConfig) markActive(values map[string]string){
 c.active=cloneValues(values);c.activeVersion=c.state.Current.Version
}
func(c *runtimeConfig) findRevision(v uint64)(runtimeRevision,bool){for _,r:=range c.state.History{if r.Version==v{return r,true}};return runtimeRevision{},false}

