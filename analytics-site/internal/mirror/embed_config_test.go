package mirror

import (
 "bytes"
 "context"
 "encoding/base64"
 "encoding/json"
 "errors"
 "os"
 "path/filepath"
 "strings"
 "testing"
)

func TestEmbedConfigPairEncryptionAndDeploymentLock(t *testing.T){
 master:=base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9},32))
 env:=runtimeTestEnv(master)
 dir:=t.TempDir()
 c,e:=readRuntimeConfig(dir,runtimeTestLookup(env));if e!=nil{t.Fatal(e)}
 secret,origin:="fixture-signing-secret-not-for-production-123456","https://ops.example.test"
 enable:=map[string]*string{embedSecretKey:&secret,embedOriginKey:&origin}
 if _,e=c.candidate(0,map[string]*string{embedOriginKey:&origin},nil);e==nil{t.Fatal("half configured origin accepted")}
 if _,e=c.candidate(0,map[string]*string{embedSecretKey:&secret},nil);e==nil{t.Fatal("half configured secret accepted")}
 for _,invalid:=range []string{"http://ops.example.test","https://ops.example.test/path","https://user@ops.example.test","https://ops.example.test?q=x"}{
  if _,e=c.candidate(0,map[string]*string{embedOriginKey:&invalid,embedSecretKey:&secret},nil);e==nil{t.Fatalf("unsafe origin accepted: %s",invalid)}
 }
 values,e:=c.candidate(0,enable,nil);if e!=nil{t.Fatal(e)}
 if !c.pending(c.effective(values)){t.Fatal("embed configuration did not require restart")}
 if e=c.persist(c.next(values));e!=nil{t.Fatal(e)}
 raw,e:=os.ReadFile(filepath.Join(dir,runtimeConfigName));if e!=nil||bytes.Contains(raw,[]byte(secret))||!bytes.Contains(raw,[]byte("encrypted")){t.Fatal("secret was not encrypted",e)}
 view,e:=json.Marshal(c.view());if e!=nil||strings.Contains(string(view),secret){t.Fatal("saved secret exposed")}
 diff,e:=json.Marshal(c.diff(c.active,c.effective(values)));if e!=nil||strings.Contains(string(diff),secret){t.Fatal("preview exposed secret")}
 reloaded,e:=readRuntimeConfig(dir,runtimeTestLookup(env));if e!=nil{t.Fatal(e)}
 cfg,e:=readEmbedConfigFrom(valueGetter(reloaded.active),false);if e!=nil||cfg.Secret!=secret||cfg.ParentOrigin!=origin{t.Fatal("saved pair did not activate on reload")}
 blank:=""
 if _,e=reloaded.candidate(1,map[string]*string{embedSecretKey:&blank},nil);e==nil{t.Fatal("partial disable accepted")}
 values,e=reloaded.candidate(1,map[string]*string{embedOriginKey:&blank,embedSecretKey:&blank},nil);if e!=nil{t.Fatal(e)}
 if len(runtimeRequiredTests(reloaded.active,reloaded.effective(values)))!=0{t.Fatal("disable requires Redis probe")}
 if e=reloaded.persist(reloaded.next(values));e!=nil{t.Fatal(e)}
 disabled,e:=readRuntimeConfig(dir,runtimeTestLookup(env));if e!=nil{t.Fatal(e)}
 cfg,e=readEmbedConfigFrom(valueGetter(disabled.active),false);if e!=nil||cfg.Secret!=""||cfg.ParentOrigin!=""{t.Fatal("disable did not clear effective pair")}
 // An operator can lock either member; the whole pair is then protected.
 lockedEnv:=runtimeTestEnv(master);lockedEnv[embedSecretKey]=secret;lockedEnv[embedOriginKey]=origin;lockedEnv["ANALYTICS_CONFIG_LOCKED"]=embedSecretKey
 locked,e:=readRuntimeConfig(t.TempDir(),runtimeTestLookup(lockedEnv));if e!=nil{t.Fatal(e)}
 changed:="https://other.example.test"
 if _,e=locked.candidate(0,map[string]*string{embedOriginKey:&changed},nil);e==nil{t.Fatal("half-locked pair editable")}
 clearEnv:=runtimeTestEnv("");clearEnv[embedSecretKey]=secret;clearEnv[embedOriginKey]=origin
 unencrypted,e:=readRuntimeConfig(t.TempDir(),runtimeTestLookup(clearEnv));if e!=nil{t.Fatal(e)}
 if _,e=unencrypted.candidate(0,map[string]*string{embedOriginKey:&changed},nil);e==nil{t.Fatal("unencrypted embed edit accepted")}
 insecureEnv:=runtimeTestEnv(master);insecureEnv["ANALYTICS_INSECURE_HTTP"]="1"
 insecure,e:=readRuntimeConfig(t.TempDir(),runtimeTestLookup(insecureEnv));if e!=nil{t.Fatal(e)}
 if _,e=insecure.candidate(0,enable,nil);e==nil{t.Fatal("insecure cookie mode accepted")}
}

func TestEmbedLocalReplayProbe(t *testing.T){
 calls:=0;var nonce string
 if e:=checkEmbedReplay(context.Background(),func(_ context.Context,k string)(bool,error){
  calls++;if calls==1{nonce=k;return true,nil}
  if nonce!=k||!strings.HasPrefix(k,"probe-"){t.Fatal("probe did not reuse isolated nonce")}
  return false,nil
 });e!=nil||calls!=2{t.Fatal("NX probe failed",e,calls)}
 if e:=checkEmbedReplay(context.Background(),func(context.Context,string)(bool,error){return true,nil});e==nil{t.Fatal("replay accepted")}
 if e:=checkEmbedReplay(context.Background(),func(context.Context,string)(bool,error){return false,errors.New("redis unavailable")});e==nil{t.Fatal("Redis failure accepted")}
}

func TestEmbedStatusReportsShadowedOverrideWithoutSecret(t *testing.T){
 master:=base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{13},32))
 env:=runtimeTestEnv(master)
 dir:=t.TempDir()
 c,e:=readRuntimeConfig(dir,runtimeTestLookup(env));if e!=nil{t.Fatal(e)}
 secret,origin:="fixture-shadowed-signing-secret-1234567890","https://ops.example.test"
 v,e:=c.candidate(0,map[string]*string{embedSecretKey:&secret,embedOriginKey:&origin},nil);if e!=nil{t.Fatal(e)}
 if e=c.persist(c.next(v));e!=nil{t.Fatal(e)}
 env["ANALYTICS_CONFIG_LOCKED"]=embedSecretKey+","+embedOriginKey
 c,e=readRuntimeConfig(dir,runtimeTestLookup(env));if e!=nil{t.Fatal(e)}
 s:=&Server{}
 status:=s.embedConfigurationStatus(c)
 if !status.Locked||!status.ShadowedOverride||status.ActiveEnabled||status.SavedEnabled{t.Fatal("masked settings reported as enabled or not detected")}
 raw,e:=json.Marshal(status);if e!=nil||bytes.Contains(raw,[]byte(secret)){t.Fatal("diagnostic leaked secret")}
}
