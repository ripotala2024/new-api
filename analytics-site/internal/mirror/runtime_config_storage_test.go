package mirror

import(
 "bytes"
 "encoding/base64"
 "errors"
 "os"
 "path/filepath"
 "strings"
 "testing"
)
func runtimeTestEnv(key string)map[string]string{
 return map[string]string{
  "ANALYTICS_MODE":"demo",
  "ANALYTICS_ADMIN_PASSWORD":"fixture-initial-password",
  "ANALYTICS_REDIS_URL":"redis://127.0.0.1:6379/0",
  "ANALYTICS_REDIS_NAMESPACE":"isolated-config-test",
  "ANALYTICS_DUCKDB_MEMORY_MB":"128",
  "ANALYTICS_CONFIG_MASTER_KEY":key,
 }
}
func runtimeTestLookup(m map[string]string)func(string)(string,bool){return func(k string)(string,bool){v,ok:=m[k];return v,ok}}
func TestRuntimeConfigStorageAndLocking(t *testing.T){
 dir:=t.TempDir()
 key:=base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{17},32))
 env:=runtimeTestEnv(key)
 c,e:=readRuntimeConfig(dir,runtimeTestLookup(env));if e!=nil{t.Fatal(e)}
 secret:="fixture-replacement-password"
 interval:="180"
 values,e:=c.candidate(0,map[string]*string{"ANALYTICS_ADMIN_PASSWORD":&secret,"ANALYTICS_SYNC_INTERVAL_SECONDS":&interval},nil);if e!=nil{t.Fatal(e)}
 if !c.pending(c.effective(values)){t.Fatal("password update not staged")}
 if e=c.persist(c.next(values));e!=nil{t.Fatal(e)}
 raw,e:=os.ReadFile(filepath.Join(dir,runtimeConfigName));if e!=nil{t.Fatal(e)}
 if bytes.Contains(raw,[]byte(secret))||bytes.Contains(raw,[]byte(key))||!bytes.Contains(raw,[]byte("encrypted")){t.Fatal("credential or master key stored in clear")}
 st,e:=os.Stat(filepath.Join(dir,runtimeConfigName));if e!=nil||st.Mode().Perm()!=0600{t.Fatal("unsafe file mode")}
 if _,e=c.candidate(0,map[string]*string{"ANALYTICS_SYNC_INTERVAL_SECONDS":&interval},nil);e==nil||e.Error()!="CONFIG_REVISION_CONFLICT"{t.Fatal("stale write accepted",e)}
 wrong:=runtimeTestEnv(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{18},32)))
 if _,e=readRuntimeConfig(dir,runtimeTestLookup(wrong));e==nil{t.Fatal("wrong key accepted")}
 if _,e=readRuntimeConfig(dir,runtimeTestLookup(runtimeTestEnv("")));e==nil{t.Fatal("missing key accepted")}
 reloaded,e:=readRuntimeConfig(dir,runtimeTestLookup(env));if e!=nil{t.Fatal(e)}
 if reloaded.active["ANALYTICS_ADMIN_PASSWORD"]!=secret||reloaded.activeVersion!=1||reloaded.active["ANALYTICS_SYNC_INTERVAL_SECONDS"]!="180"{t.Fatal("saved revision not loaded")}
 env["ANALYTICS_CONFIG_LOCKED"]="ANALYTICS_SYNC_INTERVAL_SECONDS"
 env["ANALYTICS_SYNC_INTERVAL_SECONDS"]="120"
 locked,e:=readRuntimeConfig(dir,runtimeTestLookup(env));if e!=nil{t.Fatal(e)}
 if locked.active["ANALYTICS_SYNC_INTERVAL_SECONDS"]!="120"{t.Fatal("deployment lock ignored")}
 if _,e=locked.candidate(1,map[string]*string{"ANALYTICS_SYNC_INTERVAL_SECONDS":&interval},nil);e==nil{t.Fatal("locked field accepted")}
 if _,e=locked.candidate(1,map[string]*string{"ANALYTICS_DATA_DIR":&interval},nil);e==nil{t.Fatal("deployment field accepted")}
 initial:=uint64(0)
 values,e=locked.candidate(1,nil,&initial);if e!=nil||len(values)!=0{t.Fatal("history rollback unavailable",e)}
 if e=locked.persist(locked.next(values));e!=nil{t.Fatal(e)}
 if locked.state.Current.Version!=2||locked.effective(locked.state.Current.Values)["ANALYTICS_ADMIN_PASSWORD"]!=env["ANALYTICS_ADMIN_PASSWORD"]{t.Fatal("rollback did not create a new version")}
 // A valid JSON envelope with altered authentication tag must fail closed.
 raw,e=os.ReadFile(filepath.Join(dir,runtimeConfigName));if e!=nil{t.Fatal(e)}
 at:=bytes.Index(raw,[]byte("encrypted"));if at<0{t.Fatal("no ciphertext")}
 for i:=at+len("encrypted");i<len(raw);i++{if raw[i]=='A'||raw[i]=='B'{if raw[i]=='A'{raw[i]='B'}else{raw[i]='A'};break}}
 if e=os.WriteFile(filepath.Join(dir,runtimeConfigName),raw,0600);e!=nil{t.Fatal(e)}
 if _,e=readRuntimeConfig(dir,runtimeTestLookup(env));e==nil{t.Fatal("tampered config accepted")}
}
func TestRuntimeConfigNoMasterKeyAndReset(t *testing.T){
 c,e:=readRuntimeConfig(t.TempDir(),runtimeTestLookup(runtimeTestEnv("")));if e!=nil{t.Fatal(e)}
 value:="fixture-secret"
 if _,e=c.candidate(0,map[string]*string{"ANALYTICS_BACKUP_S3_SECRET_KEY":&value},nil);e==nil||!strings.Contains(e.Error(),"CONFIG_MASTER_KEY_REQUIRED"){t.Fatal("secret edit accepted without master key",e)}
 interval:="240";values,e:=c.candidate(0,map[string]*string{"ANALYTICS_SYNC_INTERVAL_SECONDS":&interval},nil);if e!=nil{t.Fatal(e)}
 if e=c.persist(c.next(values));e!=nil{t.Fatal(e)}
 if c.pending(c.effective(values)){t.Fatal("pure hot edit marked restart")}
 values,e=c.candidate(1,map[string]*string{"ANALYTICS_SYNC_INTERVAL_SECONDS":nil},nil);if e!=nil{t.Fatal(e)}
 if c.effective(values)["ANALYTICS_SYNC_INTERVAL_SECONDS"]!="120"{t.Fatal("reset does not use deployment/default")}
 bad:="https://user:password@example.com"
 if _,e=c.candidate(1,map[string]*string{"ANALYTICS_BACKUP_S3_ENDPOINT":&bad},nil);e==nil{t.Fatal("URL credential accepted into public field")}
 if _,e=c.candidate(1,map[string]*string{"UNKNOWN":&bad},nil);e==nil{t.Fatal("unknown field accepted")}
 if e=os.Remove(filepath.Join(c.dir,runtimeConfigName));e!=nil&&!errors.Is(e,os.ErrNotExist){t.Fatal(e)}
}
